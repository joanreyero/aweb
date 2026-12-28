//go:build !windows

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// A program that gives up on a send and tries it again, with the same words
// under the same message ID, while the first try still runs: every way ends as
// one mail in the thread, and the later try says that it was sent.
func TestTwoTriesOfOneSyncSendMakeOneMail(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	proxy, thread, asBob, asFounder, run := syncBehindIDProxy(t, ctx)
	client, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	line := func(id, body, messageID string) string {
		out, err := json.Marshal(map[string]string{"op": "send", "id": id, "conversation_id": thread, "body": body, "message_id": messageID})
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	answerTo := func(sync *syncRun, id string) map[string]any {
		t.Helper()
		lines := sync.until("the line of "+id, func(line map[string]any) bool {
			return (line["type"] == "sent" || line["type"] == "error") && line["id"] == id
		})
		return lines[len(lines)-1]
	}
	is := func(line map[string]any, kind, result, messageID string) {
		t.Helper()
		t.Logf("%v: %v %v", line["id"], line["type"], line["result"])
		if line["type"] != kind || line["result"] != result || line["message_id"] != messageID {
			t.Fatalf("the line %v; want a %s line, %s, for %s", line, kind, result, messageID)
		}
	}
	// once checks that Bob has one mail with these words, under messageID.
	once := func(body, messageID string) {
		t.Helper()
		byWords, byID := 0, 0
		for _, mail := range run(append([]string{"mail", "inbox"}, asBob...)...).inbox(t).Messages {
			if mail.Body == body {
				byWords++
			}
			if mail.MessageID == messageID {
				byID++
			}
		}
		if byWords != 1 || byID != 1 {
			t.Fatalf("Bob has %d mails with the words %q, and %d with the ID %s; want one", byWords, body, byID, messageID)
		}
	}
	// theServiceAnswered waits until the service itself has answered n sends
	// since the proxy's list was emptied, and gives their statuses in order. So
	// a late request that is lost on its way does not pass for a refused one.
	theServiceAnswered := func(n int) []int {
		t.Helper()
		limit := time.After(30 * time.Second)
		for {
			var answers []int
			proxy.set(func(p *idProxy) { answers = slices.Clone(p.answers) })
			if len(answers) >= n {
				return answers
			}
			select {
			case <-limit:
				t.Fatalf("the service answered %v; want %d answers", answers, n)
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	forgetAnswers := func() { proxy.set(func(p *idProxy) { p.answers = nil }) }
	storedThenTaken := []int{http.StatusOK, http.StatusConflict}
	// holdFirstSend keeps the next send away from the service until the
	// function that it gives is called. The send goes on to the service then,
	// also when its client is gone: a request that was on its way.
	holdFirstSend := func() (arrived chan struct{}, release func()) {
		arrived = make(chan struct{}, 1)
		gate := make(chan struct{})
		first := make(chan struct{}, 1)
		first <- struct{}{}
		proxy.set(func(p *idProxy) {
			p.before = func(r *http.Request, path string) {
				if r.Method != http.MethodPost || path != "/v1/messages" {
					return
				}
				select {
				case <-first:
				default:
					return
				}
				*r = *r.WithContext(context.WithoutCancel(r.Context()))
				arrived <- struct{}{}
				<-gate
			}
		})
		return arrived, func() { close(gate) }
	}

	// The service cannot check the caller yet: the client asks again by itself.
	// The program tries again on the same stream meanwhile.
	t.Run("the same stream", func(t *testing.T) {
		sync := startMailSync(t, asFounder...)
		sync.until("synced line", lineIs("synced"))
		m, body := newMessageID(t), "On the same stream"
		proxy.set(func(p *idProxy) { p.unchecked = 3 })
		before := len(proxy.sent())
		sync.write(line("s-1", body, m))
		time.Sleep(1500 * time.Millisecond)
		sync.write(line("s-2", body, m))
		is(answerTo(sync, "s-1"), "sent", resultSent, m)
		is(answerTo(sync, "s-2"), "sent", resultSentBefore, m)
		t.Logf("%d requests to send reached the proxy", len(proxy.sent())-before)
		once(body, m)
	})

	// The program starts another stream, and the first one's request is still
	// on its way; its process lives.
	t.Run("another process, and the first one lives", func(t *testing.T) {
		old, fresh := startMailSync(t, asFounder...), startMailSync(t, asFounder...)
		old.until("synced line", lineIs("synced"))
		fresh.until("synced line", lineIs("synced"))
		m, body := newMessageID(t), "On two streams"
		forgetAnswers()
		arrived, release := holdFirstSend()
		defer proxy.set(func(p *idProxy) { p.before = nil })
		old.write(line("s-1", body, m))
		<-arrived
		time.Sleep(1100 * time.Millisecond)
		fresh.write(line("s-1", body, m))
		is(answerTo(fresh, "s-1"), "sent", resultSent, m)
		release()
		is(answerTo(old, "s-1"), "sent", resultSentBefore, m)
		if got := theServiceAnswered(2); !slices.Equal(got, storedThenTaken) {
			t.Fatalf("the service answered %v; want %v", got, storedThenTaken)
		}
		once(body, m)
	})

	// The first process is killed while its request is on its way, and the
	// request arrives after the second try was stored.
	t.Run("another process, and the first one is killed", func(t *testing.T) {
		m, body := newMessageID(t), "From a killed process"
		old := exec.CommandContext(ctx, client, append([]string{"mail", "sync", "--json"}, asFounder...)...)
		old.Env = append(callerEnvironment(), proxy.clientEnv...)
		old.Dir = canonicalDir(t)
		in, err := old.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		out, err := old.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := old.Start(); err != nil {
			t.Fatal(err)
		}
		lines := bufio.NewScanner(out)
		lines.Buffer(nil, 1<<20)
		for lines.Scan() {
			var got map[string]any
			if json.Unmarshal(lines.Bytes(), &got) == nil && got["type"] == "synced" {
				break
			}
		}
		forgetAnswers()
		arrived, release := holdFirstSend()
		defer proxy.set(func(p *idProxy) { p.before = nil })
		if _, err := io.WriteString(in, line("s-1", body, m)+"\n"); err != nil {
			t.Fatal(err)
		}
		<-arrived
		if err := old.Process.Kill(); err != nil {
			t.Fatal(err)
		}
		_ = old.Wait()
		time.Sleep(1100 * time.Millisecond)
		fresh := startMailSync(t, asFounder...)
		fresh.until("synced line", lineIs("synced"))
		fresh.write(line("s-1", body, m))
		is(answerTo(fresh, "s-1"), "sent", resultSent, m)
		release()
		if got := theServiceAnswered(2); !slices.Equal(got, storedThenTaken) {
			t.Fatalf("the service answered %v; want %v", got, storedThenTaken)
		}
		once(body, m)
		// A try that is signed in the same second as the stored one is the same
		// signed message: the service gives the first answer again, and the
		// client says sent. A real later try is signed in a later second.
		time.Sleep(1100 * time.Millisecond)
		fresh.write(line("s-2", body, m))
		is(answerTo(fresh, "s-2"), "sent", resultSentBefore, m)
	})

	// Both requests reach the service together. The two are signed in different
	// seconds, as a real second try is, so the service sees two different signed
	// messages under one ID.
	t.Run("both at one time", func(t *testing.T) {
		one, two := startMailSync(t, asFounder...), startMailSync(t, asFounder...)
		one.until("synced line", lineIs("synced"))
		two.until("synced line", lineIs("synced"))
		defer proxy.set(func(p *idProxy) { p.before = nil })
		for round := range 8 {
			m, body, id := newMessageID(t), fmt.Sprintf("At one time, %d", round), fmt.Sprintf("s-%d", round)
			forgetAnswers()
			arrived, gate := make(chan struct{}, 2), make(chan struct{})
			proxy.set(func(p *idProxy) {
				p.before = func(r *http.Request, path string) {
					if r.Method == http.MethodPost && path == "/v1/messages" {
						arrived <- struct{}{}
						<-gate
					}
				}
			})
			one.write(line(id, body, m))
			<-arrived
			time.Sleep(1100 * time.Millisecond)
			two.write(line(id, body, m))
			<-arrived
			close(gate)
			results := []any{answerTo(one, id)["result"], answerTo(two, id)["result"]}
			answers := theServiceAnswered(2)
			slices.Sort(answers)
			t.Logf("round %d: %v, the service's answers %v", round, results, answers)
			if len(answers) != 2 || answers[0] != http.StatusOK || answers[1] == http.StatusOK {
				t.Errorf("round %d: the service answered %v; want one 200 and one refusal", round, answers)
			}
			if !slices.Contains(results, any(resultSent)) || !slices.Contains(results, any(resultSentBefore)) {
				t.Errorf("round %d: %v; want one sent and one sent_before", round, results)
			}
			once(body, m)
		}
	})

	// The app's other way, when no stream is ready: the command, with the
	// words in a file. It leaves out one new line at the file's end, and the
	// stream does not. So words that end with one are other words to it: it
	// says conflict of a mail that was sent.
	for _, c := range []struct{ name, body, want string }{
		{"the command after the stream", "One line", resultSentBefore},
		{"the command after the stream, words that end with a new line", "One line, and its end\n", resultConflict},
	} {
		t.Run(c.name, func(t *testing.T) {
			sync := startMailSync(t, asFounder...)
			sync.until("synced line", lineIs("synced"))
			m := newMessageID(t)
			sync.write(line("s-1", c.body, m))
			is(answerTo(sync, "s-1"), "sent", resultSent, m)
			time.Sleep(1100 * time.Millisecond)
			file := filepath.Join(t.TempDir(), "body")
			if err := os.WriteFile(file, []byte(c.body), 0o600); err != nil {
				t.Fatal(err)
			}
			again := run(append([]string{"mail", "send", "--conversation-id", thread, "--body-file", file, "--message-id", m}, asFounder...)...)
			if got := idAnswer(t, again); got["result"] != c.want {
				t.Fatalf("the command: exit %d, %s; want %s", again.exit, again.stdout, c.want)
			}
			once(c.body, m)
		})
	}
}
