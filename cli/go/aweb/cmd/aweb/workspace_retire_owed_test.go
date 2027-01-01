package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	aweb "github.com/awebai/aw/aweb"
	"github.com/awebai/aw/aweb/awid"
	"github.com/awebai/aw/aweb/internal/standinghome"
)

// inboxOf serves the unread mail of every thread as the inbox, in pages of one.
func (w *owedWorld) inboxOf(t *testing.T) {
	t.Helper()
	w.behind(t, func(next http.Handler) http.HandlerFunc {
		return func(out http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v1/messages/inbox" {
				next.ServeHTTP(out, r)
				return
			}
			if r.URL.Query().Get("unread_only") != "true" {
				t.Errorf("the inbox was read with %s", r.URL.RawQuery)
			}
			w.mu.Lock()
			defer w.mu.Unlock()
			var unread []awid.InboxMessage
			for _, mails := range w.mails {
				unread = append(unread, mails...)
			}
			unread = slices.DeleteFunc(unread, func(mail awid.InboxMessage) bool { return mail.ReadAt != nil || mail.FromDID == w.agent })
			slices.SortFunc(unread, func(a, b awid.InboxMessage) int { return strings.Compare(a.MessageID, b.MessageID) })
			page := awid.InboxResponse{Messages: []awid.InboxMessage{}}
			at := slices.IndexFunc(unread, func(mail awid.InboxMessage) bool { return mail.MessageID > r.URL.Query().Get("cursor") })
			if at >= 0 {
				page.Messages = unread[at : at+1]
				if at+1 < len(unread) {
					page.NextCursor = unread[at].MessageID
				}
			}
			out.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(out).Encode(page)
		}
	})
}

// The unread mail for the last look is the person's alone, and only what says
// something: no resolve, no rename and no check of the app. Their reopen does.
func TestUnreadOfPerson(t *testing.T) {
	w := newOwedWorld(t)
	w.inboxOf(t)
	w.say(t, 1, 0, w.person, "I start.")
	words := w.writes(t, 1, 1)
	w.put(t, 1, madeMail{after: 2 * time.Minute, fromPerson: true, to: w.person, body: "title: Another name"})
	w.put(t, 1, madeMail{after: 3 * time.Minute, fromPerson: true, to: w.person, body: "Resolved.", act: &awid.ThreadAct{Act: awid.ThreadResolve}})
	reopened := w.put(t, 1, madeMail{after: 4 * time.Minute, fromPerson: true, to: w.person, body: "Reopened.", act: &awid.ThreadAct{Act: awid.ThreadReopen}})
	w.put(t, 1, madeMail{after: 5 * time.Minute, fromPerson: true, to: w.person, body: checkMail + "\nA check."})
	unread, err := unreadOfPerson(t.Context(), w.client, w.person)
	var got []string
	for _, message := range unread {
		if message.ConversationID != threadID(1) || message.CreatedAt == "" {
			t.Errorf("%+v does not name its thread and its time", message)
		}
		got = append(got, message.MessageID)
	}
	want := []string{words, reopened}
	slices.Sort(got)
	slices.Sort(want)
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("unread: %v, %v; want %v", got, err, want)
	}
	if _, err := unreadOfPerson(t.Context(), w.client, ""); err == nil {
		t.Error("with no person known there is an answer")
	}
}

// What the read before the delete says, for a retirement that begins and for one
// that goes on: only "nothing is owed" lets it end the membership, and one that
// goes on also ends when the service says nothing of this member at all.
func TestNothingOwedBeforeTheEnd(t *testing.T) {
	down := func(path string) func(w *owedWorld, t *testing.T) {
		return func(w *owedWorld, t *testing.T) {
			w.behind(t, func(next http.Handler) http.HandlerFunc {
				return func(out http.ResponseWriter, r *http.Request) {
					if strings.HasPrefix(r.URL.Path, path) {
						http.Error(out, `{"detail":"no"}`, http.StatusForbidden)
						return
					}
					next.ServeHTTP(out, r)
				}
			})
		}
	}
	for name, tc := range map[string]struct {
		make  func(w *owedWorld, t *testing.T)
		not   []string
		begun bool
		exit  int
		facts bool
	}{
		"nothing is owed":                          {facts: true},
		"a message waits":                          {make: func(w *owedWorld, t *testing.T) { w.writes(t, 1, 1) }, exit: exitThreadsOwed},
		"a question is open":                       {make: func(w *owedWorld, t *testing.T) { w.asks(t, 1, 1) }, not: []string{owedAgent, owedThread, owedTask}, exit: exitThreadsOwed},
		"the inbox cannot be read":                 {make: down("/v1/messages/inbox"), exit: exitThreadsNotKnown},
		"the threads cannot be read":               {make: down("/v1/conversations"), exit: exitThreadsNotKnown},
		"a thread cannot be read":                  {make: down("/v1/messages/conversations/"), exit: exitThreadsNotKnown},
		"it goes on: nothing is owed":              {begun: true, facts: true},
		"it goes on: a message waits":              {begun: true, make: func(w *owedWorld, t *testing.T) { w.writes(t, 1, 1) }, exit: exitThreadsOwed},
		"it goes on: a thread cannot be read":      {begun: true, make: down("/v1/messages/conversations/"), exit: exitThreadsNotKnown},
		"it goes on: the service takes no request": {begun: true, make: down("/v1/")},
	} {
		t.Run(name, func(t *testing.T) {
			w := newOwedWorld(t)
			w.inboxOf(t)
			w.say(t, 1, 0, w.person, "I start.")
			if tc.make != nil {
				tc.make(w, t)
			}
			r := &retirement{ctx: t.Context(), home: w.home, reader: w.messaging(w.home), condition: &retireCondition{not: tc.not}, release: retireRelease{Effect: "retire_member"}}
			facts, err := r.nothingOwed(tc.begun)
			var refused *refusal
			if errors.As(err, &refused); tc.exit == 0 {
				if err != nil || (facts != nil) != tc.facts || facts != nil && facts.PersonID != w.person {
					t.Fatalf("%+v, %v", facts, err)
				}
				return
			}
			if refused == nil || refused.exit != tc.exit || facts != nil {
				t.Fatalf("%+v, %#v; want exit %d", facts, err, tc.exit)
			}
			answer, _ := refused.fields["owed"].(threadsOwed)
			release, _ := refused.fields["release"].(*retireRelease)
			if release == nil || release.Outcome != "refused" || release.Code != refused.code || map[string]int{somethingDue: exitThreadsOwed, owedNotKnown: exitThreadsNotKnown}[answer.Answer] != tc.exit {
				t.Fatalf("the refusal says %+v %+v", refused, release)
			}
		})
	}
}

// The condition is refused, before anything, with a kind that is none, with the
// question, and a --not with no condition.
func TestRetireConditionUsage(t *testing.T) {
	home := agentSeat(t, leadRecord())
	for _, args := range [][]string{
		{"--not", "task"},
		{"--only-if-nothing-owed", "--not", "task", "--not", "question"},
		{"--only-if-nothing-owed", "--not", "everything"},
	} {
		run := runCommandLine(t, nil, home.Root, append([]string{"workspace", "delete", threadID(1), "--retire-member", "--expect-certificate", "c"}, args...)...)
		if run.exit != 2 || !strings.Contains(string(run.stdout)+string(run.stderr), "--not") {
			t.Errorf("%v: exit %d: %s %s", args, run.exit, run.stdout, run.stderr)
		}
	}
}

// A retirement with the condition on the service, each with a seat of its own:
// what is owed keeps the agent a member; a message that comes after the read is
// found after the end; and a retirement that stopped half-way goes on.
func TestWorkspaceRetireOnlyIfNothingOwedOnTheService(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	h := newHelperWorld(t, ctx)
	resolver, person := h.w.op.stack.TXTResolver(), h.w.person.Person.StableID
	domain, team, err := awid.ParseTeamID(h.w.op.teamID)
	if err != nil {
		t.Fatal(err)
	}
	key, err := standinghome.LoadTeamKey(h.w.op.home, domain, team)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { retireDeleteWorkspace = deleteWorkspace })

	type seat struct {
		mail    func(...string) commandRun
		retire  func(exit int, args ...string) map[string]any
		receipt func() bool
	}
	newSeat := func(t *testing.T, name string) seat {
		t.Helper()
		home, mail := h.newSeat(name)
		keyPath := filepath.Join(home.Root, "team-keys", domain, team+".key")
		if err := os.MkdirAll(filepath.Dir(keyPath), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := awid.SaveSigningKey(keyPath, key); err != nil {
			t.Fatal(err)
		}
		signed, err := standinghome.LoadSignedService(home, "")
		if err != nil {
			t.Fatal(err)
		}
		workspace := signed.Workspace.Membership(h.w.op.teamID).WorkspaceID
		return seat{mail: mail,
			receipt: func() bool {
				_, err := os.Stat(filepath.Join(home.Root, "retirements", strings.ToLower(workspace)+".json"))
				return err == nil
			},
			retire: func(exit int, args ...string) map[string]any {
				t.Helper()
				run := runCommandLine(t, resolver, home.Root, append([]string{"workspace", "delete", workspace, "--retire-member", "--expect-certificate", signed.Certificate.CertificateID,
					"--only-if-nothing-owed", "--not", "agent", "--not", "thread", "--not", "task"}, args...)...)
				var answer map[string]any
				if err := json.Unmarshal(run.stdout, &answer); err != nil || run.exit != exit {
					t.Fatalf("exit %d, %v; want %d: %s %s", run.exit, err, exit, run.stdout, run.stderr)
				}
				t.Logf("exit %d: %s", run.exit, run.stdout)
				return answer
			}}
	}
	// late are the messages of the last look, and whether it was made.
	late := func(answer map[string]any) (ids []string, made bool) {
		look, _ := answer["last_look"].(map[string]any)
		messages, _ := look["messages"].([]any)
		for _, message := range messages {
			message := message.(map[string]any)
			ids = append(ids, message["message_id"].(string))
			if message["title"] != "The count" {
				t.Errorf("the last look names the thread %v", message)
			}
		}
		made, _ = look["made"].(bool)
		return ids, made
	}
	// toAgent is a mail of the person in the thread of the agent's first mail.
	toAgent := func(thread, words string) commandRun {
		return h.person("send", "--conversation-id", thread, "--body", words)
	}
	answered := func(t *testing.T, s seat) (thread string) {
		t.Helper()
		thread = s.mail("send", "--to-did", person, "--subject", "The count", "--body", "It is done.").thread(t).ConversationID
		theirs := toAgent(thread, "Thank you.").thread(t).MessageID
		s.mail("reply", theirs, "--body", "Good.").thread(t)
		return thread
	}

	t.Run("owed, and then nothing", func(t *testing.T) {
		s := newSeat(t, "owes")
		thread := answered(t, s)
		question := s.mail("ask", "--conversation-id", thread, "--choice", "Yes", "--body", "Go?").thread(t).MessageID
		answer := s.retire(exitThreadsOwed)
		if code := answer["error"].(map[string]any)["code"]; code != retireOwed || answer["owed"].(map[string]any)["answer"] != somethingDue || s.receipt() {
			t.Fatalf("%v, with a receipt: %v", answer, s.receipt())
		}
		// Nothing was ended: the agent still speaks.
		s.mail("withdraw", question).thread(t)
		if ids, made := late(s.retire(0)); !made || len(ids) != 0 {
			t.Fatalf("the last look: %v %v", ids, made)
		}
		if refused := toAgent(thread, "Are you there?"); refused.exit == 0 {
			t.Fatalf("the service took a mail for an agent that is gone: %s", refused.stdout)
		}
		if ids, made := late(s.retire(0)); !made || len(ids) != 0 {
			t.Fatalf("the same command again: the last look: %v %v", ids, made)
		}
	})

	t.Run("a message between the read and the delete", func(t *testing.T) {
		s := newSeat(t, "gap")
		thread, message := answered(t, s), ""
		retireDeleteWorkspace = func(ctx context.Context, c *aweb.Client, id string) (*aweb.DeleteWorkspaceResponse, error) {
			message = toAgent(thread, "One more thing.").thread(t).MessageID
			return c.WorkspaceDelete(ctx, id)
		}
		answer := s.retire(exitRetiredUnread)
		retireDeleteWorkspace = deleteWorkspace
		if ids, made := late(answer); !made || !slices.Equal(ids, []string{message}) || answer["alias_released"] != true {
			t.Fatalf("the last look: %v %v; want %s", ids, made, message)
		}
	})

	t.Run("a delete that did not come to the service", func(t *testing.T) {
		s := newSeat(t, "lost")
		thread := answered(t, s)
		retireDeleteWorkspace = func(context.Context, *aweb.Client, string) (*aweb.DeleteWorkspaceResponse, error) {
			return nil, errors.New("connection reset")
		}
		s.retire(1)
		retireDeleteWorkspace = deleteWorkspace
		theirs := toAgent(thread, "One more thing.").thread(t).MessageID
		if s.retire(exitThreadsOwed); s.receipt() {
			t.Fatal("a refused retirement keeps its receipt")
		}
		s.mail("reply", theirs, "--body", "Done.").thread(t)
		s.retire(0)
	})

	t.Run("a delete whose answer was lost", func(t *testing.T) {
		s := newSeat(t, "answer")
		thread, message := answered(t, s), ""
		retireDeleteWorkspace = func(ctx context.Context, c *aweb.Client, id string) (*aweb.DeleteWorkspaceResponse, error) {
			message = toAgent(thread, "One more thing.").thread(t).MessageID
			if _, err := c.WorkspaceDelete(ctx, id); err != nil {
				t.Fatal(err)
			}
			return nil, errors.New("the response was lost")
		}
		s.retire(1)
		retireDeleteWorkspace = deleteWorkspace
		if ids, made := late(s.retire(exitRetiredUnread)); !made || !slices.Equal(ids, []string{message}) {
			t.Fatalf("the last look: %v %v; want %s", ids, made, message)
		}
	})
}
