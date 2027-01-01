package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/awebai/aw/aweb/awid"
	"github.com/awebai/aw/aweb/internal/standinghome"
	"github.com/spf13/cobra"
)

// owedWorld is a keptWorld whose person signs too, with the agent's seat and its
// organisation.
type owedWorld struct {
	*keptWorld
	home standinghome.Home
	o    coordinatorsOrg
}

func newOwedWorld(t *testing.T) *owedWorld {
	t.Helper()
	w := &owedWorld{keptWorld: newKeptWorld(t), o: newCoordinatorsOrg(t, "")}
	w.newestFirst = true
	w.personKey = ed25519.NewKeyFromSeed([]byte(strings.Repeat("p", 32)))
	w.person = awid.ComputeDIDKey(w.personKey.Public().(ed25519.PublicKey))
	record := leadRecord()
	record["workspace"] = map[string]any{"deployment": w.o.folder}
	w.home = agentSeat(t, record)
	w.o.answer(t, "rows", []any{})
	return w
}

// behind puts handler before the service.
func (w *owedWorld) behind(t *testing.T, handler func(next http.Handler) http.HandlerFunc) {
	t.Helper()
	client, err := awid.NewWithIdentity(eventsProxyServing(t, handler(&w.threadService)), w.key, w.agent)
	if err != nil {
		t.Fatal(err)
	}
	client.SetResolver(&recordingResolver{})
	w.client = client
}

// asks puts a question of the agent into the thread n.
func (w *owedWorld) asks(t *testing.T, n, minute int) string {
	t.Helper()
	return w.put(t, n, madeMail{after: time.Duration(minute) * time.Minute, to: w.person, body: "Go?", act: &awid.ThreadAct{Act: awid.ThreadAsk, Choices: []string{"Yes", "No"}, V: awid.ThreadAskV2}})
}

// writes puts a message of the person into the thread n.
func (w *owedWorld) writes(t *testing.T, n, minute int) string {
	t.Helper()
	return w.put(t, n, madeMail{after: time.Duration(minute) * time.Minute, fromPerson: true, to: w.person, body: "And this?"})
}

// taskIs makes the organisation's Task reader run script, and gives the file
// that has a line for each read.
func (w *owedWorld) taskIs(t *testing.T, script string) (reads string) {
	t.Helper()
	reads = filepath.Join(t.TempDir(), "reads")
	w.o.nameTaskReader(t, taskReaderScript(t, "echo read >> '"+reads+"'\n"+script))
	return reads
}

const taskGoesOn = `echo '{"kind":"task","name":"The count","state":"in_progress","waitsForPerson":false,"reason":null}'`

// agentFor is an agent of the status that was started for the thread n, and with
// opens has a thread of its own under it.
func agentFor(name, state string, n int, opens bool) map[string]any {
	agent := row(name, state)
	agent["forThread"] = map[string]any{"conversationId": threadID(n), "opensThread": opens}
	return agent
}

// self is the agent, as a row of the list names it.
func (w *owedWorld) self() string { return w.messaging(w.home).identity().id() }

func (w *owedWorld) owed(t *testing.T, not ...string) threadsOwed {
	t.Helper()
	w.mu.Lock()
	w.whole = nil
	w.mu.Unlock()
	return readThreadsOwed(t.Context(), w.messaging(w.home), not)
}

// owedSaid is the answer in short: each thread by its number with what is owed,
// what was not counted ("-") and what is not known ("?"). A thread in which there
// is nothing of it is only its number.
func owedSaid(answer threadsOwed) string {
	said := []string{answer.Answer}
	for _, untold := range answer.NotKnown {
		said = append(said, "?"+untold.Kind)
	}
	threads := slices.Clone(answer.Threads)
	slices.SortFunc(threads, func(a, b threadOwed) int { return strings.Compare(a.ConversationID, b.ConversationID) })
	for _, thread := range threads {
		number := strings.TrimLeft(strings.SplitN(thread.ConversationID, "-", 2)[0], "0")
		var things []string
		for _, owed := range thread.Owed {
			things = append(things, owed.Kind)
		}
		for _, owed := range thread.NotCounted {
			things = append(things, "-"+owed.Kind)
		}
		for _, untold := range thread.NotKnown {
			things = append(things, "?"+untold.Kind)
		}
		said = append(said, strings.TrimSpace(number+" "+strings.Join(things, " ")))
	}
	return strings.Join(said, "; ")
}

func wantOwed(t *testing.T, name string, answer threadsOwed, want string) {
	t.Helper()
	if got := owedSaid(answer); got != want {
		t.Errorf("%s: %q; want %q\n%+v", name, got, want, answer)
	}
}

// Each kind of debt alone, in the thread 1, and then left out. The thread 2 owes
// nothing, and is named all the same.
func TestThreadsOwedOfEachKind(t *testing.T) {
	for kind, make := range map[string]func(w *owedWorld){
		owedQuestion: func(w *owedWorld) { w.asks(t, 1, 1) },
		owedMessage:  func(w *owedWorld) { w.writes(t, 1, 1) },
		owedTask: func(w *owedWorld) {
			w.say(t, 1, 1, w.person, "task: task-1")
			w.taskIs(t, taskGoesOn)
		},
		owedPoint: func(w *owedWorld) { w.say(t, 1, 1, w.person, points) },
		owedAgent: func(w *owedWorld) { w.o.answer(t, "rows", []any{agentFor("dev", "idle", 1, false)}) },
	} {
		t.Run(kind, func(t *testing.T) {
			w := newOwedWorld(t)
			w.say(t, 1, 0, w.person, "I start.")
			w.say(t, 2, 0, w.person, "Another matter.")
			wantOwed(t, "before it", w.owed(t), "nothing_owed; 1; 2")
			make(w)
			wantOwed(t, "owed", w.owed(t), "owed; 1 "+kind+"; 2")
			left := w.owed(t, kind)
			wantOwed(t, "left out", left, "nothing_owed; 1 -"+kind+"; 2")
			if !slices.Equal(left.NotCounted, []string{kind}) {
				t.Errorf("the kinds that were left out: %v", left.NotCounted)
			}
			for _, other := range owedKinds {
				if other != kind {
					wantOwed(t, "with --not "+other, w.owed(t, other), "owed; 1 "+kind+"; 2")
				}
			}
		})
	}
}

// A thread under another one makes that one owed while it is open, and not when
// only a kind that is left out holds it open.
func TestThreadsOwedUnderAThread(t *testing.T) {
	w := newOwedWorld(t)
	w.say(t, 1, 0, w.person, "I start.")
	w.say(t, 2, 1, w.person, "parent: "+threadID(1))
	w.say(t, 3, 2, w.person, "parent: "+threadID(2))
	question := w.asks(t, 3, 3)
	answer := w.owed(t)
	wantOwed(t, "a question two under it", answer, "owed; 1 thread; 2 thread; 3 question")
	if got := answer.Threads[len(answer.Threads)-1]; !reflect.DeepEqual(got.Owed, []owedThing{{Kind: owedThread, ID: threadID(2), Name: "Title 2"}}) {
		t.Errorf("what the thread 1 owes: %+v", got.Owed)
	}
	if got := answer.Threads[0].Owed; !reflect.DeepEqual(got, []owedThing{{Kind: owedQuestion, ID: question}}) {
		t.Errorf("what the thread 3 owes: %+v", got)
	}
	wantOwed(t, "with --not thread", w.owed(t, owedThread), "owed; 1; 2 -thread; 3 question")
	wantOwed(t, "with --not question", w.owed(t, owedQuestion), "nothing_owed; 1; 2; 3 -question")
	// A loop of parents makes each a top thread.
	w.say(t, 1, 4, w.person, "parent: "+threadID(3))
	wantOwed(t, "in a loop", w.owed(t), "owed; 1; 2; 3 question")
}

// --not task leaves out the Task's own state, and not the points of a thread: a
// Task is read only where it says whether they count.
func TestThreadsOwedWithoutTasks(t *testing.T) {
	const failed = "exit 1\n"
	for name, c := range map[string]struct {
		lines        []string
		script, want string
		reads        bool
	}{
		"a Task in progress":                         {[]string{"task: task-1"}, taskGoesOn, "nothing_owed; 1 -task", false},
		"a Task that cannot be read":                 {[]string{"task: task-1"}, failed, "nothing_owed; 1 -task", false},
		"a Task in progress, and open points":        {[]string{"task: task-1", points}, taskGoesOn, "nothing_owed; 1 -task", true},
		"a Task that is done, and open points":       {[]string{"task: task-1", points}, strings.Replace(taskGoesOn, "in_progress", "done", 1), "nothing_owed; 1", true},
		"no such Task, and open points":              {[]string{"task: task-1", points}, "exit 44\n", "owed; 1 point", true},
		"a Task that cannot be read, and points":     {[]string{"task: task-1", points}, failed, "not_known; 1 ?task", true},
		"no Task, and open points":                   {[]string{"task: none", points}, taskGoesOn, "owed; 1 point", false},
		"no word of a Task, and open points":         {[]string{points}, taskGoesOn, "owed; 1 point", false},
		"no Task reader, and open points":            {[]string{"task: task-1", points}, "", "owed; 1 point", false},
		"a Task in progress, and points all of them": {[]string{"task: task-1", strings.Replace(points, "<item>", "<item done>", 1)}, taskGoesOn, "nothing_owed; 1 -task", false},
	} {
		t.Run(name, func(t *testing.T) {
			w := newOwedWorld(t)
			w.say(t, 1, 0, w.person, "I start.")
			for i, line := range c.lines {
				w.say(t, 1, i+1, w.person, line)
			}
			reads := filepath.Join(t.TempDir(), "none")
			if c.script != "" {
				reads = w.taskIs(t, c.script)
			}
			answer := w.owed(t, owedTask)
			wantOwed(t, "the answer", answer, c.want)
			if _, err := os.Stat(reads); (err == nil) != c.reads {
				t.Errorf("the Task was read: %t; want %t", err == nil, c.reads)
			}
			if c.reads {
				return
			}
			for _, thing := range answer.Threads[0].NotCounted {
				if thing != (owedThing{Kind: owedTask, ID: "task-1"}) {
					t.Errorf("what was not counted: %+v; want the Task with no name, as it was not read", thing)
				}
			}
		})
	}
	w := newOwedWorld(t)
	w.say(t, 1, 0, w.person, "task: task-1")
	w.say(t, 1, 1, w.person, points)
	reads := w.taskIs(t, failed)
	wantOwed(t, "with the points left out too", w.owed(t, owedTask, owedPoint), "nothing_owed; 1 -task")
	if _, err := os.Stat(reads); err == nil {
		t.Error("with the points left out too, the Task was read")
	}
}

// A thread that another agent opened under one of these is not in the agent's
// list. While that agent is there, the answer says so.
func TestThreadsOwedWithAThreadOfAnotherAgent(t *testing.T) {
	w := newOwedWorld(t)
	w.say(t, 1, 0, w.person, "I start.")
	both := []string{owedAgent, owedThread}
	for name, c := range map[string]struct {
		rows []any
		not  []string
		want string
	}{
		"it stopped":                              {[]any{agentFor("dev", "stopped", 1, true)}, nil, "not_known; 1 ?thread"},
		"it failed":                               {[]any{agentFor("dev", "failed", 1, true)}, nil, "not_known; 1 ?thread"},
		"it runs":                                 {[]any{agentFor("dev", "working", 1, true)}, nil, "owed; 1 agent"},
		"it stopped, and opened none":             {[]any{agentFor("dev", "stopped", 1, false)}, nil, "nothing_owed; 1"},
		"it stopped, for another thread":          {[]any{agentFor("dev", "stopped", 2, true)}, nil, "nothing_owed; 1"},
		"it is retired":                           {[]any{}, nil, "nothing_owed; 1"},
		"it is the agent itself":                  {[]any{agentFor("luna-threads", "stopped", 1, true)}, nil, "nothing_owed; 1"},
		"it stopped, with --not agent":            {[]any{agentFor("dev", "stopped", 1, true)}, []string{owedAgent}, "not_known; 1 ?thread"},
		"it runs, with --not agent":               {[]any{agentFor("dev", "idle", 1, true)}, []string{owedAgent}, "not_known; 1 -agent ?thread"},
		"another runs, with --not agent":          {[]any{agentFor("dev", "idle", 1, false)}, []string{owedAgent}, "nothing_owed; 1 -agent"},
		"it stopped, with --not thread":           {[]any{agentFor("dev", "stopped", 1, true)}, []string{owedThread}, "not_known; 1 ?thread"},
		"it stopped, with --not agent and thread": {[]any{agentFor("dev", "stopped", 1, true)}, both, "nothing_owed; 1"},
	} {
		w.o.answer(t, "rows", c.rows)
		calls := filepath.Join(w.o.answers, "calls")
		_ = os.Remove(calls)
		answer := w.owed(t, c.not...)
		wantOwed(t, name, answer, c.want)
		if strings.Contains(c.want, "?thread") && !strings.Contains(answer.Threads[0].NotKnown[0].Why, "dev") {
			t.Errorf("%s: %+v; want the agent's name", name, answer.Threads[0].NotKnown)
		}
		if said, err := os.ReadFile(calls); (err == nil && bytes.Contains(said, []byte("status"))) == slices.Equal(c.not, both) {
			t.Errorf("%s: the calls of the framework: %s", name, said)
		}
	}
	w.o.answer(t, "status-fails", true)
	wantOwed(t, "the agents cannot be read", w.owed(t), "not_known; 1 ?agent")
	wantOwed(t, "the same, with --not agent", w.owed(t, owedAgent), "not_known; 1 ?agent")
	wantOwed(t, "the same, and they are not read", w.owed(t, both...), "nothing_owed; 1")
}

// Which threads are there: those of the agent and those that the person started,
// but none that the person archived, and none that they are not in.
func TestWhichThreadsAreOwed(t *testing.T) {
	w := newOwedWorld(t)
	w.say(t, 1, 0, w.person, "I start.")
	started := w.writes(t, 2, 1)
	w.asks(t, 3, 2)
	w.writes(t, 3, 3)
	w.put(t, 3, madeMail{after: 4 * time.Minute, fromPerson: true, body: "Resolved.", act: &awid.ThreadAct{Act: awid.ThreadResolve}})
	w.say(t, 4, 5, "did:aw:other", "To another agent.")
	w.say(t, 5, 6, w.person, "moved: "+threadID(1))
	answer := w.owed(t)
	wantOwed(t, "the threads", answer, "owed; 1; 2 message; 5")
	if i := slices.IndexFunc(answer.Threads, func(thread threadOwed) bool { return thread.ConversationID == threadID(2) }); answer.Threads[i].Owed[0].ID != started {
		t.Errorf("what the person's thread owes: %+v; want their message %s", answer.Threads[i].Owed, started)
	}
	w.say(t, 2, 7, w.person, "Done.")
	wantOwed(t, "after the answer", w.owed(t), "nothing_owed; 1; 2; 5")
	w.writes(t, 3, 8)
	wantOwed(t, "the person wrote in the archived thread", w.owed(t), "owed; 1; 2; 3 question message; 5")
}

// last_message_at is that of the newest message: no line moves it, typed or not,
// and it is the same when the thread's count was kept.
func TestThreadsOwedLastMessage(t *testing.T) {
	w := newOwedWorld(t)
	w.say(t, 1, 0, w.person, "I start.")
	word := w.writes(t, 1, 10)
	w.put(t, 1, madeMail{after: 11 * time.Minute, to: w.person, body: "state: read", line: readReceipt("state: read", word)})
	w.say(t, 1, 12, w.person, "title: The count")
	w.say(t, 1, 13, w.person, "state: working")
	w.say(t, 2, 14, w.person, "title: Only a line")
	w.say(t, 3, 90, w.person, "News.")
	at := func(minute int) string {
		return w.began.Add(time.Duration(minute) * time.Minute).Format(time.RFC3339Nano)
	}
	want := map[string]string{threadID(1): at(10), threadID(2): at(14), threadID(3): at(90)}
	for _, when := range []string{"at first", "with the kept counts"} {
		for _, thread := range w.owed(t).Threads {
			if thread.LastMessageAt != want[thread.ConversationID] {
				t.Errorf("%s: %s: %s; want %s", when, thread.ConversationID, thread.LastMessageAt, want[thread.ConversationID])
			}
		}
	}
	if reads := w.reads(t); len(reads) != 1 || reads[3] != 1 {
		t.Errorf("the whole reads of the second time: %v; want the newest thread only", reads)
	}
}

// What could not be read is never nothing owed, and --not changes none of it.
func TestThreadsOwedNotKnown(t *testing.T) {
	world := func(t *testing.T) *owedWorld {
		w := newOwedWorld(t)
		w.say(t, 1, 0, w.person, "I start.")
		w.say(t, 2, 1, w.person, "Another matter.")
		return w
	}
	fails := func(path string) func(next http.Handler) http.HandlerFunc {
		return func(next http.Handler) http.HandlerFunc {
			return func(out http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, path) {
					http.Error(out, "down", http.StatusInternalServerError)
					return
				}
				next.ServeHTTP(out, r)
			}
		}
	}
	for name, c := range map[string]struct {
		make func(t *testing.T, w *owedWorld)
		want string
	}{
		"a list that cannot be read":   {func(t *testing.T, w *owedWorld) { w.behind(t, fails("/v1/conversations")) }, "not_known; ?list"},
		"a thread that cannot be read": {func(t *testing.T, w *owedWorld) { w.behind(t, fails(threadID(2))) }, "not_known; 1; 2 ?thread"},
		"no person":                    {func(t *testing.T, w *owedWorld) { w.person = "" }, "not_known; ?person"},
		"a mail of the person that is not verified": {func(t *testing.T, w *owedWorld) {
			w.inactive = w.person
			w.writes(t, 2, 2)
		}, "not_known; 1; 2 ?message"},
		"a thread of such a mail only": {func(t *testing.T, w *owedWorld) {
			w.inactive = w.person
			w.writes(t, 3, 2)
		}, "not_known; 1; 2; 3 ?message ?question"},
		"such a mail after the person archived it": {func(t *testing.T, w *owedWorld) {
			w.put(t, 2, madeMail{after: 2 * time.Minute, fromPerson: true, body: "Resolved.", act: &awid.ThreadAct{Act: awid.ThreadResolve}})
			w.inactive = w.person
			w.writes(t, 2, 3)
		}, "not_known; 1; 2 ?message"},
		"a Task that cannot be read": {func(t *testing.T, w *owedWorld) {
			w.say(t, 2, 2, w.person, "task: task-1")
			w.taskIs(t, "exit 1\n")
		}, "not_known; 1; 2 ?task"},
		"a mail that is in no thread": {func(t *testing.T, w *owedWorld) {
			w.behind(t, withRow(mailInNoThread("old-1", w.self(), w.person)))
		}, "not_known; ?message; 1; 2"},
		"such a mail whose parties the row does not tell": {func(t *testing.T, w *owedWorld) {
			w.behind(t, withRow(mailInNoThread("old-1")))
		}, "not_known; ?message; 1; 2"},
		"such a mail with no ID": {func(t *testing.T, w *owedWorld) {
			w.behind(t, withRow(mailInNoThread("", w.self(), w.person)))
		}, "not_known; ?message; 1; 2"},
	} {
		t.Run(name, func(t *testing.T) {
			w := world(t)
			c.make(t, w)
			wantOwed(t, "the answer", w.owed(t), c.want)
			if !strings.Contains(c.want, "?task") {
				wantOwed(t, "with each kind left out", w.owed(t, owedKinds...), c.want)
			}
		})
	}
	// A mail from before the person archived the thread changes nothing any more.
	w := world(t)
	w.inactive = w.person
	w.writes(t, 2, 2)
	w.inactive = ""
	w.put(t, 2, madeMail{after: 3 * time.Minute, fromPerson: true, body: "Resolved.", act: &awid.ThreadAct{Act: awid.ThreadResolve}})
	wantOwed(t, "such a mail before the person archived it", w.owed(t), "nothing_owed; 1")
	// A mail in no thread is named, one time. One with another agent, as the row
	// says it, is not the person's.
	w = newOwedWorld(t)
	w.person = "did:aw:person"
	w.say(t, 1, 0, w.person, "I start.")
	old, other := mailInNoThread("old-1", w.self(), w.person), mailInNoThread("old-2", w.self(), "did:aw:other")
	w.behind(t, withRow(old, old, other))
	if said := w.owed(t).NotKnown; len(said) != 1 || !strings.Contains(said[0].Why, "message old-1 is in no thread") {
		t.Errorf("a mail in no thread: %+v; want message old-1, one time", said)
	}
	w.behind(t, withRow(other))
	wantOwed(t, "a mail in no thread with another agent", w.owed(t), "nothing_owed; 1")
	// What is owed wins in the whole answer, and each thread keeps its own.
	w = world(t)
	w.asks(t, 1, 2)
	w.behind(t, fails(threadID(2)))
	wantOwed(t, "owed beside a thread that cannot be read", w.owed(t), "owed; 1 question; 2 ?thread")
}

// mailInNoThread is the service's row of a mail from before threads, between
// parties.
func mailInNoThread(id string, parties ...string) map[string]any {
	details := []any{}
	for _, did := range parties {
		details = append(details, map[string]any{"participant_ref": map[string]any{"kind": "native", "did": did}})
	}
	return map[string]any{"conversation_type": "mail", "conversation_id": nil, "legacy_message_id": id, "status": "legacy", "participant_details": details, "unread_count": 1}
}

// withRow puts rows at the end of each page of the list.
func withRow(rows ...map[string]any) func(next http.Handler) http.HandlerFunc {
	return func(next http.Handler) http.HandlerFunc {
		return func(out http.ResponseWriter, r *http.Request) {
			if !strings.HasSuffix(r.URL.Path, "/v1/conversations") {
				next.ServeHTTP(out, r)
				return
			}
			recorded := httptest.NewRecorder()
			next.ServeHTTP(recorded, r)
			var page map[string]any
			if err := json.Unmarshal(recorded.Body.Bytes(), &page); err != nil {
				http.Error(out, err.Error(), http.StatusInternalServerError)
				return
			}
			listed, _ := page["conversations"].([]any)
			for _, row := range rows {
				listed = append(listed, row)
			}
			page["conversations"] = listed
			_ = json.NewEncoder(out).Encode(page)
		}
	}
}

// overTime is a context whose time is over when the test says so.
type overTime struct {
	context.Context
	over chan struct{}
}

func (c overTime) Done() <-chan struct{} { return c.over }

func (c overTime) Err() error {
	select {
	case <-c.over:
		return context.DeadlineExceeded
	default:
		return c.Context.Err()
	}
}

// When the time is over, what was not read is not known. What was kept is said.
func TestThreadsOwedInTime(t *testing.T) {
	w := newOwedWorld(t)
	w.say(t, 1, 0, w.person, "I start.")
	w.say(t, 2, 90, w.person, "News.")
	// until is the answer when the time is over at the first read of path, which
	// never ends. The agents are left out: their status takes a time of its own.
	until := func(path string) threadsOwed {
		t.Helper()
		ctx, held, first := overTime{t.Context(), make(chan struct{})}, make(chan struct{}), sync.Once{}
		defer close(held)
		w.behind(t, func(next http.Handler) http.HandlerFunc {
			return func(out http.ResponseWriter, r *http.Request) {
				if !strings.HasSuffix(r.URL.Path, path) {
					next.ServeHTTP(out, r)
					return
				}
				first.Do(func() { close(ctx.over) })
				select {
				case <-r.Context().Done():
				case <-held:
				}
			}
		})
		return readThreadsOwed(ctx, w.messaging(w.home), []string{owedAgent, owedThread})
	}
	wantOwed(t, "with time enough", w.owed(t), "nothing_owed; 1; 2")
	wantOwed(t, "a thread that does not come", until(threadID(2)), "not_known; ?list; ?time; 1; 2 ?thread")
	w.say(t, 1, 91, w.person, "More.")
	wantOwed(t, "a list that does not come", until("/v1/conversations"), "not_known; ?list; ?time")
	// A question whose count was kept is owed, whatever else did not come.
	w.behind(t, func(next http.Handler) http.HandlerFunc { return next.ServeHTTP })
	w.asks(t, 1, 92)
	w.say(t, 2, 200, w.person, "News.")
	w.owed(t)
	wantOwed(t, "a question that was kept", until(threadID(2)), "owed; ?list; ?time; 1 question; 2 ?thread")
}

// The walk of the list: each page one time, the newest again after more than
// one, and an error for each list that is not whole.
func TestWalkAllThreads(t *testing.T) {
	down := errors.New("down")
	page := func(id, next string) *awid.ConversationsResponse {
		return &awid.ConversationsResponse{Conversations: []awid.ConversationItem{{ConversationID: id}}, NextCursor: next}
	}
	for name, c := range map[string]struct {
		pages      map[string]*awid.ConversationsResponse
		again      error
		want, fail string
	}{
		"one page":                 {pages: map[string]*awid.ConversationsResponse{"": page("a", "")}, want: "a"},
		"two pages":                {pages: map[string]*awid.ConversationsResponse{"": page("a", "1"), "1": page("b", "")}, want: "a b new"},
		"a page that fails":        {pages: map[string]*awid.ConversationsResponse{"": page("a", "1")}, want: "a", fail: "could not be read whole: down"},
		"a list that goes round":   {pages: map[string]*awid.ConversationsResponse{"": page("a", "1"), "1": page("b", "1")}, want: "a b", fail: "invalid continuation"},
		"no second look":           {pages: map[string]*awid.ConversationsResponse{"": page("a", "1"), "1": page("b", "")}, again: down, want: "a b", fail: "read again: down"},
		"more than it may look at": {fail: "only the 2000 newest threads"},
	} {
		var read []string
		walked := 0
		err := walkAllThreads(func(cursor string) (*awid.ConversationsResponse, error) {
			if walked++; c.pages == nil {
				return page("x", fmt.Sprint(walked)), nil
			}
			if found := c.pages[cursor]; found != nil {
				return found, nil
			}
			return nil, down
		}, func() (*awid.ConversationsResponse, error) { return page("new", ""), c.again }, func(page *awid.ConversationsResponse) error {
			read = append(read, page.Conversations[0].ConversationID)
			return nil
		})
		if got := strings.Join(read, " "); c.pages != nil && got != c.want || c.pages == nil && len(read) != childPages {
			t.Errorf("%s: read %q; want %q", name, got, c.want)
		}
		if (err != nil) != (c.fail != "") || err != nil && !strings.Contains(err.Error(), c.fail) {
			t.Errorf("%s: %v; want %q", name, err, c.fail)
		}
	}
}

// Each answer has its own exit code, and is printed before it.
func TestThreadsOwedExitCodes(t *testing.T) {
	for _, c := range []struct {
		answer threadsOwed
		want   int
	}{
		{threadsOwed{Answer: nothingOwed}, 0},
		{threadsOwed{Answer: somethingDue}, 10},
		{threadsOwed{Answer: owedNotKnown}, 11},
		{threadsOwed{}, 11},
	} {
		var out, errOut bytes.Buffer
		root := newRootCommand(&out, &errOut)
		root.AddCommand(&cobra.Command{Use: "answers", RunE: func(cmd *cobra.Command, _ []string) error { return reportThreadsOwed(cmd, c.answer) }})
		root.SetArgs([]string{"answers", "--json"})
		exit := 0
		if err := root.ExecuteContext(t.Context()); err != nil {
			exit = reportCommandError(root, root.OutOrStdout().(*trackedWriter), err, true)
		}
		var said threadsOwed
		if exit != c.want || json.Unmarshal(out.Bytes(), &said) != nil || said.Answer != c.answer.Answer || errOut.Len() != 0 {
			t.Errorf("%q: exit %d, %s%s; want exit %d and the answer alone", c.answer.Answer, exit, out.String(), errOut.String(), c.want)
		}
	}
}

func TestThreadsOwedUsage(t *testing.T) {
	t.Setenv(standinghome.EnvVar, "")
	t.Setenv("AWEB_IDENTITY_HOME", "")
	for want, args := range map[string][]string{
		"question, message, task, point, agent, thread": {"--not", "tasks"},
		"--not \\\"\\\" is no kind":                     {"--not", "task", "--not", ""},
		"--within":                                      {"--within", "0s"},
	} {
		var out, errOut bytes.Buffer
		if exit := runCLI(append([]string{"thread", "owed", "--json"}, args...), &out, &errOut); exit != 2 || !strings.Contains(out.String(), want) {
			t.Errorf("%v: exit %d, %s%s; want exit 2, naming %s", args, exit, out.String(), errOut.String(), want)
		}
	}
	var out, errOut bytes.Buffer
	if exit := runCLI([]string{"--identity-home", t.TempDir(), "thread", "owed", "--json"}, &out, &errOut); exit == 0 || exit == exitThreadsOwed || exit == exitThreadsNotKnown {
		t.Errorf("a home with no identity: exit %d, %s%s; want an error of its own", exit, out.String(), errOut.String())
	}
}

func TestFormatThreadsOwed(t *testing.T) {
	answer := threadsOwed{Answer: nothingOwed, NotCounted: []string{owedTask, owedPoint}, Threads: []threadOwed{
		{ConversationID: "c1", Title: "Fix\x1b the count", LastMessageAt: "2026-12-19T10:00:00.5Z", Answer: nothingOwed, NotCounted: []owedThing{{Kind: owedTask, ID: "task-1"}}},
		{ConversationID: "c2", LastMessageAt: "2026-12-19T11:00:00Z", Answer: nothingOwed}}}
	want := `Nothing is owed; not counted: task (in 1 thread), point (in 0 threads).

Fix\x1b the count
  Conversation ID: c1
  Newest message: 2026-12-19T10:00:00Z
  Nothing is owed.
  - not counted: the Task task-1, whose state was not read

(untitled)
  Conversation ID: c2
  Newest message: 2026-12-19T11:00:00Z
  Nothing is owed.
`
	if got := formatThreadsOwed(answer); got != want {
		t.Errorf("nothing owed:\n%s\nwant:\n%s", got, want)
	}
	answer = threadsOwed{Answer: somethingDue, NotKnown: []untoldThing{{Kind: unknownList, Why: "it was\ncut"}}, Threads: []threadOwed{
		{ConversationID: "c1", Title: "The count", Answer: somethingDue, Owed: []owedThing{{Kind: owedPoint}, {Kind: owedTask, ID: "task-1", Name: "The count"}}, NotKnown: []untoldThing{{owedAgent, "no status"}}}}}
	want = `Something is owed.
  - not known: list: it was\x0acut

The count
  Conversation ID: c1
  Newest message: 
  - owed: an open point
  - owed: the Task task-1, which is in progress
  - not known: agent: no status
`
	if got := formatThreadsOwed(answer); got != want {
		t.Errorf("owed:\n%s\nwant:\n%s", got, want)
	}
	if got := formatThreadsOwed(threadsOwed{Answer: owedNotKnown}); got != "It is not known whether anything is owed.\n" {
		t.Errorf("not known: %s", got)
	}
	if got := formatThreadsOwed(threadsOwed{Answer: nothingOwed}); got != "Nothing is owed.\nThere is no thread with the person that they did not archive.\n" {
		t.Errorf("no thread: %s", got)
	}
}

// On the same made-up threads, this read says of each thread what its card says.
// It says more in one thing: a mail that is not verified is not known, where a
// card leaves it out.
func TestThreadsOwedSayWhatTheCardsSay(t *testing.T) {
	const worlds, steps = 6, 20
	said, saidLess, compared := map[string]int{}, map[string]int{}, 0
	for seed := range uint64(worlds) {
		w := newOwedWorld(t)
		m := &madeThreads{keptWorld: w.keptWorld, chance: rand.New(rand.NewPCG(seed, 9)), asks: map[int][]string{}, words: map[int][]string{}}
		m.put(t, 0, madeMail{to: m.person, body: "I start."})
		for range steps {
			m.passes(t, w.home, time.Duration(m.chance.IntN(900))*time.Second)
			m.happens(t, w.home)
			tasks, agents := map[string]string{}, []statusRow{}
			for i := range 3 {
				item := fmt.Sprintf("task-%d", i)
				tasks[item] = m.one([]string{taskGoesOn, strings.Replace(taskGoesOn, "in_progress", "done", 1), "exit 44", "exit 1"})
				agents = append(agents, statusRow{Instance: item, LiveState: m.one([]string{liveStateWorking, "stopped"}), ForThread: &rowTie{ConversationID: threadID(m.thread())}})
			}
			script := "case \"$2\" in\n"
			for item, answer := range tasks {
				script += item + ") " + answer + ";;\n"
			}
			definition := &orgDefinition{TaskReader: taskReaderScript(t, script+"esac\n")}
			reads := func(c messaging) cardReads {
				return cardReads{self: "luna-threads",
					organisation: func() (*orgDefinition, error) { return definition, nil },
					agents:       func() ([]statusRow, error) { return agents, nil },
					newest: func() (*awid.ConversationsResponse, error) {
						return listMailThreadRows(t.Context(), c, childPageSize, "")
					}}
			}
			c := m.messaging(w.home)
			answer := threadsOwedOf(t.Context(), c, nil, reads(c))
			at := map[string]threadOwed{}
			for _, thread := range answer.Threads {
				at[thread.ConversationID] = thread
			}
			owed, unknown, cards := false, false, []string(nil)
			for n := range m.listed {
				c, id := m.messaging(w.home), threadID(n)
				rows, state, err := checkThread(t.Context(), c, id, fetchConversation(t.Context(), c, id), nil)
				if err != nil {
					t.Fatal(err)
				}
				card := cardOf(t.Context(), c, id, rows, state, reads(c))
				thread, there := at[id]
				notTrusted := slices.ContainsFunc(rows, func(mail awid.InboxMessage) bool { return !mail.VerificationStatus.Trusted() })
				if !there {
					if !card.Archived {
						t.Fatalf("world %d: the thread %d is not in the answer, and its card is\n%+v\n%s", seed, n, card, strings.Join(m.said, "\n"))
					}
					continue
				}
				if card.Archived && !notTrusted {
					t.Fatalf("world %d: the archived thread %d is in the answer: %+v", seed, n, thread)
				}
				untold := thread.NotKnown
				if len(untold) > 0 && strings.Contains(untold[0].Why, "is not verified") {
					untold = untold[1:]
				}
				for i := range card.Owed {
					if card.Owed[i].Kind == owedPoint {
						card.Owed[i].Name = ""
					}
				}
				if !reflect.DeepEqual(thread.Owed, card.Owed) || len(untold)+len(card.CannotTell) > 0 && !reflect.DeepEqual(untold, card.CannotTell) {
					t.Fatalf("world %d: the thread %d owes %q; its card says %q\n%+v\n%+v\n%s", seed, n, debtsSaid(thread.Owed, untold), debtsSaid(card.Owed, card.CannotTell), thread, card, strings.Join(m.said, "\n"))
				}
				for _, thing := range card.Owed {
					cards = append(cards, thing.Kind)
				}
				for _, thing := range card.CannotTell {
					cards = append(cards, "?"+thing.Kind)
				}
				owed, unknown = owed || len(card.Owed) > 0, unknown || len(thread.NotKnown) > 0
				compared++
			}
			if want := owedAnswer(owed, unknown); answer.Answer != want {
				t.Fatalf("world %d: the answer %s; the cards say %s", seed, answer.Answer, want)
			}
			said[answer.Answer]++
			// With kinds left out, nothing is owed only when no card owes
			// another kind, or cannot tell one.
			not := []string{m.one(owedKinds), m.one(owedKinds), m.one(owedKinds)}
			less := threadsOwedOf(t.Context(), c, not, reads(c))
			saidLess[less.Answer]++
			for _, debt := range cards {
				if less.Answer == nothingOwed && debt != owedThread && !slices.Contains(not, strings.TrimPrefix(debt, "?")) {
					t.Fatalf("world %d: with %v left out nothing is owed, and a card says %q\n%+v\n%s", seed, not, debt, less, strings.Join(m.said, "\n"))
				}
			}
		}
	}
	t.Logf("%d threads compared with their cards; the answers: %v, and with kinds left out: %v", compared, said, saidLess)
	if said[somethingDue] == 0 || said[owedNotKnown] == 0 || said[nothingOwed] == 0 || saidLess[nothingOwed] <= said[nothingOwed] {
		t.Error("the threads show too little")
	}
}

// How many whole reads of threads one answer makes for 60 threads: each thread
// one time, and then only those that changed and the newest. It shares what is
// kept with the cards.
func TestThreadsOwedReadsAnUnchangedThreadOneTime(t *testing.T) {
	const threads = 60
	w := newOwedWorld(t)
	for n := 1; n <= threads; n++ {
		w.say(t, n, 10*n, w.person, "I start.")
		if n%3 == 0 {
			w.say(t, n, 10*n+1, w.person, "parent: "+threadID(n-1))
		}
	}
	whole := func(when string, want int) {
		t.Helper()
		answer := w.owed(t, owedTask)
		reads := 0
		for _, times := range w.reads(t) {
			reads += times
		}
		t.Logf("%s: %d whole reads for %d threads", when, reads, len(answer.Threads))
		if reads != want || len(answer.Threads) != threads {
			t.Errorf("%s: %d whole reads for %d threads; want %d", when, reads, len(answer.Threads), want)
		}
	}
	whole("the first time", threads)
	whole("again", 1)
	w.say(t, 7, 1000, w.person, "News.")
	whole("after a mail in one of them", 2)
	if _, reads := w.card(t, w.home, 1); len(reads) != 2 {
		t.Errorf("a card after it: the whole reads %v; want its own thread and the newest", reads)
	}
	w.home = agentSeat(t, leadRecord())
	w.card(t, w.home, 1)
	whole("after the first card of the oldest thread", 2)
}

// On the real service, as a script runs it: from outside the agent's home, one
// answer for all its threads, with its exit code. It marks nothing read.
func TestThreadsOwedOnTheService(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	h := newHelperWorld(t, ctx)
	person := h.w.person.Person.StableID
	seat, lead := h.newSeat("lead")
	o := newCoordinatorsOrg(t, "")
	o.answer(t, "rows", []any{})
	record := leadRecord()
	record["instance"], record["topLevelThreads"] = "lead", true
	record["workspace"] = map[string]any{"deployment": o.folder}
	writeAgentRecord(t, seat.Root, record)
	o.nameTaskReader(t, taskReaderScript(t, taskGoesOn))
	resolver := h.w.op.stack.TXTResolver()

	work := lead("send", "--to-did", person, "--subject", "Fix the count", "--task", "task-1", "--body", "I start.").thread(t).ConversationID
	first := lead("show", "--conversation-id", work).thread(t).Messages[0]
	review := lead("send", "--to-did", person, "--subject", "The review", "--parent", work, "--body", "It starts.").thread(t).ConversationID
	question := lead("ask", "--conversation-id", review, "--choice", "Yes", "--body", "Is it right?").thread(t).MessageID
	theirs := h.person("send", "--to-did", firstNonEmpty(first.FromStableID, first.FromDID), "--subject", "The list", "--body", "Is the list right?").thread(t)
	archived := lead("send", "--to-did", person, "--subject", "An old matter", "--body", "It is done.").thread(t).ConversationID
	h.person("resolve", archived).thread(t)

	// owed runs the command, and compares what it says of each thread with the
	// card of that thread. The run of a person, in text, is in the test's log.
	owed := func(when string, exit int, want map[string]string, args ...string) {
		t.Helper()
		run := runCommandLine(t, resolver, seat.Root, append([]string{"thread", "owed", "--within", "2m"}, args...)...)
		var answer threadsOwed
		if err := json.Unmarshal(run.stdout, &answer); err != nil || run.exit != exit {
			t.Fatalf("%s: exit %d, %v: %s %s; want exit %d", when, run.exit, err, run.stdout, run.stderr, exit)
		}
		got := map[string]string{}
		for _, thread := range answer.Threads {
			got[thread.ConversationID] = debtsSaid(append(slices.Clone(thread.Owed), thread.NotCounted...), thread.NotKnown)
			if len(args) > 0 {
				continue
			}
			var card threadCard
			if shown := runCommandLine(t, resolver, seat.Root, "thread", "card", "--conversation-id", thread.ConversationID); shown.exit != 0 || json.Unmarshal(shown.stdout, &card) != nil {
				t.Fatalf("%s: the card: %s %s", when, shown.stdout, shown.stderr)
			}
			if said := debtsSaid(card.Owed, card.CannotTell); said != debtsSaid(thread.Owed, nil) {
				t.Errorf("%s: %s owes %q; its card says %q", when, thread.Title, got[thread.ConversationID], said)
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v; want %v", when, got, want)
		}
		previous := teamServiceResolver
		teamServiceResolver = resolver
		defer func() { teamServiceResolver = previous }()
		var out, errOut bytes.Buffer
		code := runCLI(append([]string{"--identity-home", seat.Root, "thread", "owed", "--within", "2m"}, args...), &out, &errOut)
		t.Logf("%s:\n$ aweb --identity-home <seat> thread owed %s\n%s%sexit %d", when, strings.Join(args, " "), out.String(), errOut.String(), code)
	}

	owed("a Task, a question in a thread under it, and a message of the person", exitThreadsOwed,
		map[string]string{work: "task task-1, thread " + review, review: "question " + question, theirs.ConversationID: "message " + theirs.MessageID})
	if mails := lead("show", "--conversation-id", theirs.ConversationID).thread(t).Messages; len(mails) != 1 || mails[0].ReadAt != nil {
		t.Fatalf("the read changed the person's thread: %+v", mails)
	}

	lead("withdraw", question).thread(t)
	lead("reply", theirs.MessageID, "--body", "It is.").thread(t)
	owed("only the Task is left", exitThreadsOwed, map[string]string{work: "task task-1", review: "", theirs.ConversationID: ""})
	owed("only the Task is left, and it is left out", 0, map[string]string{work: "task task-1", review: "", theirs.ConversationID: ""}, "--not", "task")

	tied := row("dev", "stopped")
	tied["forThread"] = map[string]any{"conversationId": work, "opensThread": true}
	o.answer(t, "rows", []any{tied})
	owed("an agent with a thread of its own stopped", exitThreadsNotKnown, map[string]string{work: "task task-1, ?thread", review: "", theirs.ConversationID: ""}, "--not", "task")
	o.answer(t, "rows", []any{})
	o.nameTaskReader(t, taskReaderScript(t, strings.Replace(taskGoesOn, "in_progress", "done", 1)))
	owed("all is done", 0, map[string]string{work: "", review: "", theirs.ConversationID: ""})
}
