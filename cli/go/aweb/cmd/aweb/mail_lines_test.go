package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	aweb "github.com/awebai/aw/aweb"
	"github.com/awebai/aw/aweb/awid"
	"github.com/awebai/aw/aweb/internal/standinghome"
)

// plainMailOf is a signed plain mail of a thread, as threadMailOf is an act.
func plainMailOf(id string, from, to threadIdentity, body string) awid.InboxMessage {
	payload := awid.CanonicalJSON(&awid.MessageEnvelope{
		FromDID: from.did, FromStableID: from.stableID,
		ToDID: to.did, ToStableID: to.stableID,
		Type: "mail", MessageID: id, ConversationID: "thread", Body: body,
	})
	return awid.InboxMessage{
		MessageID: id, ConversationID: "thread",
		FromDID: from.did, FromStableID: from.stableID,
		Body: body, SignedPayload: payload, VerificationStatus: awid.Verified,
		CreatedAt: "2026-12-19T10:00:00Z",
	}
}

// One line of each key, as an agent writes it.
func everyLine(conversation string) []string {
	return []string{
		"parent: " + conversation,
		"thinking: Let me look at the thread.",
		"points: Two to go\n<items boxes>\n  <item>One</item>\n  <item done>Two</item>\n</items>",
		"state: waiting for the review",
		"starting: scratch-one | A better title",
		"title: A better title",
		"moved: " + conversation,
		"agent: scratch-two | Review of the fix",
		"task: task-d13-21",
	}
}

func TestThreadLineKey(t *testing.T) {
	for body, want := range map[string]string{
		"parent: " + testParentUUID1:               "parent",
		"thinking: Let me look.":                   "thinking",
		"points: Two to go\n<items boxes></items>": "points",
		"state: working":                           "state",
		"starting: scratch-a | A title":            "starting",
		"title: A better title":                    "title",
		"moved: " + testParentUUID2:                "moved",
		"agent: scratch-b | Review":                "agent",
		"task: task-d13-21":                        "task",
		" \r\n\tthinking: after white space":       "thinking",
		"thinking: ":                               "thinking",
		"thinking:no space":                        "",
		"thinking:":                                "",
		"Thinking: a capital":                      "",
		"thinkings: more letters":                  "",
		"I am thinking: about it":                  "",
		"A message.\nthinking: on its second line": "",
		"": "",
	} {
		if got := threadLineKey(body); got != want {
			t.Errorf("threadLineKey(%q) = %q, want %q", body, got, want)
		}
	}
	keys := map[string]bool{}
	for _, line := range everyLine(testParentUUID1) {
		keys[threadLineKey(line)] = true
	}
	if len(keys) != len(threadLineKeys) || keys[""] {
		t.Fatalf("everyLine covers %v; want one line of each of %v", keys, threadLineKeys)
	}
}

func TestIsThreadLine(t *testing.T) {
	agent := threadIdentity{"did:key:agent", "did:aw:agent"}
	person := threadIdentity{"did:key:person", "did:aw:person"}
	for _, line := range everyLine(testParentUUID1) {
		if !isThreadLine(plainMailOf("m", agent, person, line), person.id()) {
			t.Errorf("an agent's %q is a message; want a line", line)
		}
		if isThreadLine(plainMailOf("m", agent, person, line), "") {
			t.Errorf("with no person known, %q is hidden; want it shown", line)
		}
		fromPerson := plainMailOf("m", person, agent, line)
		if want := threadLineKey(line) == "title"; isThreadLine(fromPerson, person.id()) != want {
			t.Errorf("the person's %q: line=%v, want %v", line, !want, want)
		}
	}
	for body, want := range map[string]bool{
		"title: New name":             true,
		"  title: New name \r\n":      true,
		"title: New name\nand more":   false,
		"title: New name\r\nand more": false,
		"title: ":                     false,
		"thinking: a person's words":  false,
		"Hello":                       false,
	} {
		if got := isThreadLine(plainMailOf("m", person, agent, body), person.id()); got != want {
			t.Errorf("the person's %q: line=%v, want %v", body, got, want)
		}
	}
	unreadable := plainMailOf("m", agent, person, "thinking: secret")
	unreadable.DecryptError = "cannot decrypt"
	if isThreadLine(unreadable, person.id()) {
		t.Error("a mail that cannot be read is hidden; want it shown")
	}
	ask := threadMailOf("q", agent, person, awid.ThreadAct{Act: awid.ThreadAsk, Choices: []string{"Yes"}})
	ask.Body = "thinking: a question's body"
	if isThreadLine(ask, person.id()) {
		t.Error("a question is hidden as a line; want it shown")
	}
}

func TestThreadStateReadsLines(t *testing.T) {
	agent := threadIdentity{"did:key:agent", "did:aw:agent"}
	person := threadIdentity{"did:key:person", "did:aw:person"}
	binding := [2]string{person.id(), agent.id()}
	ask := func() awid.InboxMessage {
		return threadMailOf("q", agent, person, awid.ThreadAct{Act: awid.ThreadAsk, Choices: []string{"Yes", "No"}})
	}

	t.Run("an agent's lines answer no question", func(t *testing.T) {
		messages := []awid.InboxMessage{ask()}
		for i, line := range everyLine(testParentUUID1) {
			messages = append(messages, plainMailOf("l"+string(rune('a'+i)), agent, person, line))
		}
		state := threadStateOfForPerson("thread", messages, binding, person.id())
		if q := state.open(); q == nil || q.MessageID != "q" {
			t.Fatalf("the lines closed the question: %+v", state.Questions)
		}
	})

	t.Run("the person's rename is their next mail, and closes the question", func(t *testing.T) {
		// What happens today, kept as it is: the client does not decide it.
		rename := plainMailOf("r", person, agent, "title: A new name")
		state := threadStateOfForPerson("thread", []awid.InboxMessage{ask(), rename}, binding, person.id())
		if len(state.Questions) != 1 || state.Questions[0].State != questionAnswered || state.Questions[0].ClosedBy != "r" {
			t.Fatalf("after the rename: %+v; want the question closed by r", state.Questions)
		}
	})

	t.Run("the person's words that start with a key answer the question", func(t *testing.T) {
		words := plainMailOf("w", person, agent, "thinking: yes, the first one")
		state := threadStateOfForPerson("thread", []awid.InboxMessage{ask(), words}, binding, person.id())
		if len(state.Questions) != 1 || state.Questions[0].State != questionAnswered || state.Questions[0].ClosedBy != "w" {
			t.Fatalf("the person's words: %+v; want the question answered by w", state.Questions)
		}
	})

	t.Run("a parent line that names the thread itself gives no parent", func(t *testing.T) {
		// The newest line names the thread itself: the older one no longer holds.
		p1 := plainMailOf("p1", agent, person, "parent: "+testParentUUID1)
		self := plainMailOf("p2", agent, person, "parent: "+testParentUUID2)
		p1.ConversationID, self.ConversationID = testParentUUID2, testParentUUID2
		state := threadStateOfForPerson(testParentUUID2, []awid.InboxMessage{p1, self}, binding, person.id())
		if state.ParentConversationID != "" {
			t.Fatalf("a thread that names itself reads parent %q; want none", state.ParentConversationID)
		}
	})
}

// Every reader leaves out each line as it leaves out the parent line: the text
// of show and inbox, the unread counts, and a thread's last line.
func TestEveryLineHiddenFromReaders(t *testing.T) {
	agent := threadIdentity{"did:key:agent", "did:aw:agent"}
	person := threadIdentity{"did:key:person", "did:aw:person"}
	message := plainMailOf("m1", agent, person, "The one message.")
	all := []awid.InboxMessage{message}
	for i, line := range everyLine(testParentUUID1) {
		m := plainMailOf("l"+string(rune('a'+i)), agent, person, line)
		m.CreatedAt = "2026-12-19T10:00:0" + string(rune('1'+i)) + "Z"
		all = append(all, m)
	}
	personWords := plainMailOf("m2", person, agent, "thinking: the person's own words")
	all = append(all, personWords)

	visible := filterVisibleMessages(all, person.id())
	if len(visible) != 2 || visible[0].MessageID != "m1" || visible[1].MessageID != "m2" {
		t.Fatalf("visible %+v; want m1 and m2", visible)
	}
	show := formatMailShowResponse(&awid.InboxResponse{Messages: visible}, "")
	inbox := formatMailInbox(&awid.InboxResponse{Messages: visible}, inboxContinuation{limit: 50})
	for _, text := range []string{show, inbox} {
		for _, line := range everyLine(testParentUUID1) {
			if first, _, _ := strings.Cut(line, "\n"); strings.Contains(text, first) {
				t.Fatalf("the text shows the line %q:\n%s", first, text)
			}
		}
		if !strings.Contains(text, "The one message.") || !strings.Contains(text, "the person's own words") {
			t.Fatalf("the text lost a message:\n%s", text)
		}
	}

	// The person reads: every line of the agent is unread, and none counts.
	lines := all[1 : len(all)-1]
	item := awid.ConversationItem{ConversationID: "thread", UnreadCount: 1 + len(lines),
		LastMessageAt: lines[len(lines)-1].CreatedAt, LastMessagePreview: lines[len(lines)-1].Body}
	applyVisibleThreadSummary(&item, all[:len(all)-1], person.id(), person)
	if item.UnreadCount != 1 || item.LastMessagePreview != "The one message." {
		t.Fatalf("the thread's summary: unread %d, last %q; want 1, %q", item.UnreadCount, item.LastMessagePreview, "The one message.")
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(awid.InboxResponse{Messages: all})
	}))
	defer srv.Close()
	raw, err := awid.New(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	count, err := countUnreadMail(context.Background(), &aweb.Client{Client: raw}, func() string { return person.id() })
	if err != nil || count != 2 {
		t.Fatalf("countUnreadMail = (%d, %v); want 2: the message and the person's words", count, err)
	}
}

// helperWorld is personAndHelper's world, with each side's commands also in
// text, as a reader sees them.
type helperWorld struct {
	w                     personTeamWorld
	agent, person         func(...string) commandRun
	agentText, personText func(...string) commandRun
	// newAgent joins one more agent of the person to the team, under the
	// same machine, and gives its mail command.
	newAgent func(name string) func(...string) commandRun
}

func newHelperWorld(t *testing.T, ctx context.Context) helperWorld {
	t.Helper()
	w := newPersonTeamWorld(t, ctx).connected(t, ctx)
	prompts := new(int)
	w.asPerson(t, prompts)
	t.Chdir(canonicalDir(t))
	machine, machineID, _ := w.person.machineUnderPerson(t, ctx)
	seat := w.person.seatUnderMachine(t, ctx, machine, machineID)
	joined(t, ctx, w.op, seat, "helper")
	resolver := w.op.stack.TXTResolver()
	text := func(args ...string) commandRun {
		var stdout, stderr bytes.Buffer
		exit := runCLI(args, &stdout, &stderr)
		return commandRun{stdout: stdout.Bytes(), stderr: stderr.Bytes(), exit: exit}
	}
	mailOf := func(seat standinghome.Home) func(...string) commandRun {
		return func(args ...string) commandRun {
			return runCommandLine(t, resolver, seat.Root, append([]string{"mail"}, args...)...)
		}
	}
	return helperWorld{
		w:     w,
		agent: mailOf(seat),
		newAgent: func(name string) func(...string) commandRun {
			t.Helper()
			other := w.person.seatUnderMachine(t, ctx, machine, machineID)
			joined(t, ctx, w.op, other, name)
			return mailOf(other)
		},
		person: func(args ...string) commandRun {
			return w.personRun(t, prompts, append([]string{"mail"}, args...)...)
		},
		agentText: func(args ...string) commandRun {
			t.Helper()
			previous := teamServiceResolver
			teamServiceResolver = resolver
			defer func() { teamServiceResolver = previous }()
			return text(append([]string{"--identity-home", seat.Root, "mail"}, args...)...)
		},
		personText: func(args ...string) commandRun {
			t.Helper()
			return text(append(append([]string{"mail"}, args...), "--human", w.person.Person.StableID, "--human-domain", w.person.Domain)...)
		},
	}
}

func (r commandRun) ok(t *testing.T) string {
	t.Helper()
	if r.exit != 0 {
		t.Fatalf("exit %d: %s %s", r.exit, r.stdout, r.stderr)
	}
	return string(r.stdout)
}

func countOnly(t *testing.T, run commandRun) int {
	t.Helper()
	var out struct {
		UnreadCount int `json:"unread_count"`
	}
	if run.exit != 0 || json.Unmarshal(run.stdout, &out) != nil {
		t.Fatalf("inbox --count-only: exit %d: %s %s", run.exit, run.stdout, run.stderr)
	}
	return out.UnreadCount
}

// threadItem is a thread of `mail threads --state --json`.
func threadItem(t *testing.T, run commandRun, conversation string) mailThreadItem {
	t.Helper()
	var page mailThreadsAnswer
	if run.exit != 0 || json.Unmarshal(run.stdout, &page) != nil {
		t.Fatalf("threads: exit %d: %s %s", run.exit, run.stdout, run.stderr)
	}
	for _, item := range page.Conversations {
		if item.ConversationID == conversation {
			return item
		}
	}
	t.Fatalf("thread %s is not listed: %s", conversation, run.stdout)
	return mailThreadItem{}
}

// Scenario 5 of scripts/thread-scenarios.sh: a parent that cannot be is
// refused before any mail goes out.
func TestParentIsCheckedBeforeItIsSent(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	h := newHelperWorld(t, ctx)
	to := h.w.person.Person.StableID
	open := func(subject string, parent ...string) string {
		args := []string{"send", "--to-did", to, "--subject", subject, "--body", subject + " starts."}
		if len(parent) > 0 {
			args = append(args, "--parent", parent[0])
		}
		return h.agent(args...).thread(t).ConversationID
	}
	mails := func(conversation string) int {
		return len(h.agent("show", "--conversation-id", conversation).thread(t).Messages)
	}
	threads := func() int {
		var page awid.ConversationsResponse
		if r := h.agent("threads", "--limit", "100"); r.exit != 0 || json.Unmarshal(r.stdout, &page) != nil {
			t.Fatalf("threads: exit %d: %s", r.exit, r.stdout)
		}
		return len(page.Conversations)
	}
	x := open("X")
	y := open("Y", x)
	z := open("Z", y)
	nX, nThreads := mails(x), threads()

	// The thread itself.
	h.agent("send", "--conversation-id", x, "--parent", x).refused(t, "parent_is_thread")
	h.agent("send", "--conversation-id", x, "--body", "Moved.", "--parent", x).refused(t, "parent_is_thread")
	h.agent("ask", "--conversation-id", x, "--body", "Here?", "--choice", "Yes", "--parent", x).refused(t, "parent_is_thread")
	// A loop: Y's parent is X, and Z's parent is Y.
	h.agent("send", "--conversation-id", x, "--parent", y).refused(t, "parent_loop")
	h.agent("send", "--conversation-id", x, "--parent", z).refused(t, "parent_loop")
	h.agent("ask", "--conversation-id", x, "--body", "Here?", "--choice", "Yes", "--parent", z).refused(t, "parent_loop")
	// A value that is no conversation ID.
	h.agent("send", "--conversation-id", x, "--parent", "not-a-thread").refused(t, "error")
	h.agent("send", "--to-did", to, "--subject", "Orphan", "--body", "No parent.", "--parent", "not-a-thread").refused(t, "error")
	if got := mails(x); got != nX {
		t.Fatalf("a refused parent sent mail: thread X has %d mails, had %d", got, nX)
	}
	if got := threads(); got != nThreads {
		t.Fatalf("a refused parent opened a thread: %d threads, had %d", got, nThreads)
	}
	// A conversation that this identity cannot read is sent: the service
	// does not say whether it exists (TestChildUnderAnotherAgentsThread).
	missing := "0f0f0f0f-1111-4222-8333-444444444444"
	orphan := open("Orphan", missing)
	if got := h.agent("show", "--conversation-id", orphan).thread(t).Thread.ParentConversationID; got != missing {
		t.Fatalf("the agent reads the parent of a thread under an unread one as %q; want %s", got, missing)
	}

	// "none" stays allowed, and once Y has no parent, Z may be X's parent.
	h.agent("send", "--conversation-id", y, "--parent", "none").thread(t)
	h.agent("send", "--conversation-id", x, "--parent", z).thread(t)
	for who, run := range map[string]commandRun{"agent": h.agent("show", "--conversation-id", x), "person": h.person("show", "--conversation-id", x)} {
		if got := run.thread(t).Thread.ParentConversationID; got != z {
			t.Fatalf("the %s reads X's parent %q; want Z %s", who, got, z)
		}
	}
}

// A lead's thread hangs under the coordinator's thread with the person, and
// the lead is not in that thread: the service answers it 404. The parent is
// sent all the same, by send and by ask, also to an existing thread, and the
// person reads it. A loop that only the person can see (the coordinator
// sets the lead's thread as the parent of its own) is dropped on read.
func TestChildUnderAnotherAgentsThread(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	h := newHelperWorld(t, ctx)
	to := h.w.person.Person.StableID
	coordinator, lead := h.agent, h.newAgent("lead")
	top := coordinator("send", "--to-did", to, "--subject", "Top", "--body", "Top starts.").thread(t).ConversationID
	if r := lead("show", "--conversation-id", top); r.exit == 0 {
		t.Fatalf("the lead reads the coordinator's thread: %s", r.stdout)
	}

	sent := lead("send", "--to-did", to, "--subject", "Child", "--body", "Child starts.", "--parent", top).thread(t).ConversationID
	asked := lead("ask", "--subject", "Asked child", "--body", "Go?", "--choice", "Yes", "--parent", top).thread(t).ConversationID
	moved := lead("send", "--to-did", to, "--subject", "Moved child", "--body", "No parent yet.").thread(t).ConversationID
	lead("send", "--conversation-id", moved, "--parent", top).thread(t)
	for _, child := range []string{sent, asked, moved} {
		for who, run := range map[string]commandRun{"lead": lead("show", "--conversation-id", child), "person": h.person("show", "--conversation-id", child)} {
			if got := run.thread(t).Thread.ParentConversationID; got != top {
				t.Fatalf("the %s reads the parent of %s as %q; want the coordinator's thread %s", who, child, got, top)
			}
		}
		if got := threadItem(t, h.person("threads", "--state"), child).Thread.ParentConversationID; got != top {
			t.Fatalf("the person's threads --state read the parent of %s as %q; want %s", child, got, top)
		}
	}

	// The coordinator cannot read the lead's thread either, so it can make
	// a loop; the person, who reads both, drops it on each side.
	coordinator("send", "--conversation-id", top, "--parent", sent).thread(t)
	for _, conversation := range []string{top, sent} {
		if got := h.person("show", "--conversation-id", conversation).thread(t).Thread.ParentConversationID; got != "" {
			t.Fatalf("the person reads the parent of %s in a loop as %q; want none", conversation, got)
		}
	}
}

// A parent line that an older client stored, which names the thread itself
// or makes a loop, gives no parent: such a thread reads as a top thread. A
// thread that only points into a loop keeps its parent.
func TestStoredParentThatCannotBeReadsAsNone(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	h := newHelperWorld(t, ctx)
	to := h.w.person.Person.StableID
	open := func(subject string) string {
		return h.agent("send", "--to-did", to, "--subject", subject, "--body", subject+" starts.").thread(t).ConversationID
	}
	// The lines go as bodies, as a client with no check sends them.
	line := func(conversation, parent string) {
		h.agent("send", "--conversation-id", conversation, "--body", "parent: "+parent).thread(t)
	}
	self, a, b := open("Self"), open("A"), open("B")
	line(self, self)
	line(a, b)
	line(b, a)
	c := h.agent("send", "--to-did", to, "--subject", "C", "--body", "C starts.", "--parent", a).thread(t).ConversationID

	want := map[string]string{self: "", a: "", b: "", c: a}
	for conversation, parent := range want {
		for who, run := range map[string]commandRun{"agent": h.agent("show", "--conversation-id", conversation), "person": h.person("show", "--conversation-id", conversation)} {
			if got := run.thread(t).Thread.ParentConversationID; got != parent {
				t.Fatalf("the %s reads the parent of %s as %q; want %q", who, conversation, got, parent)
			}
		}
		for who, run := range map[string]commandRun{"agent": h.agent("threads", "--state"), "person": h.person("threads", "--state")} {
			if got := threadItem(t, run, conversation).Thread.ParentConversationID; got != parent {
				t.Fatalf("the %s's threads --state read the parent of %s as %q; want %q", who, conversation, got, parent)
			}
		}
	}
}

// Scenario 8 of scripts/thread-scenarios.sh: an agent's lines are no messages
// for a reader: not in the text of show, inbox and threads, not in any unread
// count, and never a thread's last line; --json keeps them. The person's own
// words stay messages, and the person's rename is a line.
func TestLinesAreNotMessages(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	h := newHelperWorld(t, ctx)
	to := h.w.person.Person.StableID
	other := h.agent("send", "--to-did", to, "--subject", "Other", "--body", "Another thread.").thread(t).ConversationID
	thread := h.agent("send", "--to-did", to, "--subject", "Lines", "--body", "The first message.").thread(t).ConversationID
	lines := everyLine(other)
	for _, line := range lines {
		h.agent("send", "--conversation-id", thread, "--body", line).thread(t)
	}
	second := h.agent("send", "--conversation-id", thread, "--body", "The second message.").thread(t).MessageID
	h.agent("send", "--conversation-id", thread, "--body", "thinking: One more line, last.").thread(t)
	lines = append(lines, "thinking: One more line, last.")

	hidden := func(text string) {
		t.Helper()
		for _, line := range lines {
			if first, _, _ := strings.Cut(line, "\n"); strings.Contains(text, first) {
				t.Fatalf("the text shows the line %q:\n%s", first, text)
			}
		}
	}
	// Nothing below marks mail read before the inbox.
	if got := countOnly(t, h.person("inbox", "--count-only")); got != 3 {
		t.Fatalf("the person's unread mail: %d; want 3 (the two threads' messages)", got)
	}
	item := threadItem(t, h.person("threads", "--state"), thread)
	if item.UnreadCount != 2 || item.LastMessagePreview != "The second message." {
		t.Fatalf("threads --state: unread %d, last %q; want 2, %q", item.UnreadCount, item.LastMessagePreview, "The second message.")
	}
	var plain awid.ConversationsResponse
	if r := h.person("threads"); r.exit != 0 || json.Unmarshal(r.stdout, &plain) != nil {
		t.Fatalf("threads: exit %d: %s", r.exit, r.stdout)
	}
	for _, it := range plain.Conversations {
		if it.ConversationID == thread && (it.UnreadCount != 2 || it.LastMessagePreview != "The second message.") {
			t.Fatalf("threads: unread %d, last %q; want 2, %q", it.UnreadCount, it.LastMessagePreview, "The second message.")
		}
	}
	threadsText := h.personText("threads").ok(t)
	hidden(threadsText)
	if !strings.Contains(threadsText, "2 unread") {
		t.Fatalf("the threads text does not count 2 unread:\n%s", threadsText)
	}
	if got := h.person("show", "--conversation-id", thread).thread(t).Messages; len(got) != 2+len(lines) {
		t.Fatalf("show --json keeps %d mails; want every one, %d", len(got), 2+len(lines))
	}
	showText := h.personText("show", "--conversation-id", thread).ok(t)
	hidden(showText)
	if !strings.Contains(showText, "The first message.") || !strings.Contains(showText, "The second message.") {
		t.Fatalf("the show text lost a message:\n%s", showText)
	}
	inboxText := h.personText("inbox").ok(t)
	hidden(inboxText)
	if !strings.Contains(inboxText, "MAILS: 3") {
		t.Fatalf("the inbox text does not list 3 mails:\n%s", inboxText)
	}

	// The person's words that start with a key are a message; the person's
	// one-line rename is a line.
	_ = h.agent("inbox")
	h.person("reply", second, "--body", "thinking: this is what I think").thread(t)
	h.person("reply", second, "--body", "title: The person's name for it").thread(t)
	if got := countOnly(t, h.agent("inbox", "--count-only")); got != 1 {
		t.Fatalf("the agent's unread mail: %d; want 1, the person's words", got)
	}
	agentShow := h.agentText("show", "--conversation-id", thread).ok(t)
	if !strings.Contains(agentShow, "thinking: this is what I think") || strings.Contains(agentShow, "The person's name for it") {
		t.Fatalf("the agent's show text: want the person's words and not the rename:\n%s", agentShow)
	}
}

// The person's side of a thread that `mail ask --subject --parent` opened:
// its parent, its open question, and one unread mail, the question.
func TestPersonReadsAThreadAskedWithAParent(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	h := newHelperWorld(t, ctx)
	parent := h.agent("send", "--to-did", h.w.person.Person.StableID, "--subject", "Plan", "--body", "The plan.").thread(t).ConversationID
	_ = h.person("inbox")

	asked := h.agent("ask", "--subject", "Sign off", "--body", "Sign off the plan?", "--choice", "Sign off", "--choice", "Change it", "--parent", parent).thread(t)
	shown := h.person("show", "--conversation-id", asked.ConversationID).thread(t)
	if shown.Thread.ParentConversationID != parent {
		t.Fatalf("the person reads the parent %q; want %q", shown.Thread.ParentConversationID, parent)
	}
	if q := shown.Thread.open(); q == nil || q.MessageID != asked.MessageID || q.To != h.w.person.Person.StableID {
		t.Fatalf("the person reads the questions %+v; want %s open", shown.Thread.Questions, asked.MessageID)
	}
	item := threadItem(t, h.person("threads", "--state"), asked.ConversationID)
	if item.Thread.ParentConversationID != parent || item.Thread.open() == nil || item.UnreadCount != 1 {
		t.Fatalf("the person's threads --state: parent %q, questions %+v, unread %d; want %q, open, 1",
			item.Thread.ParentConversationID, item.Thread.Questions, item.UnreadCount, parent)
	}
	if got := countOnly(t, h.person("inbox", "--count-only")); got != 1 {
		t.Fatalf("the person's unread mail after the ask: %d; want 1, the question", got)
	}
}

// An open question outlives the agent's stop, `start --continue` and refresh.
// Those verbs end and start the agent's session and change its soul's files,
// not its identity home: the question lives in the thread's signed mail, and
// a new run from the same home reads it as before. Each command below is such
// a run; the framework's verbs themselves are not run here.
func TestOpenQuestionOutlivesARestart(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	h := newHelperWorld(t, ctx)
	parent := h.agent("send", "--to-did", h.w.person.Person.StableID, "--subject", "Plan", "--body", "The plan.").thread(t).ConversationID
	asked := h.agent("ask", "--subject", "Sign off", "--body", "Sign off?", "--choice", "Yes", "--choice", "No", "--parent", parent).thread(t)
	conversation := asked.ConversationID

	for _, after := range []string{"the stop and start --continue", "the refresh"} {
		for who, run := range map[string]commandRun{"agent": h.agent("show", "--conversation-id", conversation), "person": h.person("show", "--conversation-id", conversation)} {
			state := run.thread(t).Thread
			if q := state.open(); q == nil || q.MessageID != asked.MessageID || state.ParentConversationID != parent {
				t.Fatalf("after %s the %s reads %+v; want %s open, parent %s", after, who, state, asked.MessageID, parent)
			}
		}
		h.agent("ask", "--conversation-id", conversation, "--body", "And?", "--choice", "Yes").refused(t, "question_open")
	}
	answered := h.person("answer", asked.MessageID, "1").thread(t)
	state := h.agent("show", "--conversation-id", conversation).thread(t).Thread
	if len(state.Questions) != 1 || state.Questions[0].State != questionAnswered || state.Questions[0].ClosedBy != answered.MessageID {
		t.Fatalf("the agent reads %+v; want the question answered by %s", state.Questions, answered.MessageID)
	}
}

// The person renames a thread while a question of the agent is open in it.
// The rename is a line in the text and the unread count, and, as any next
// mail of the person, it closes the question today: both sides read the
// question answered, closed by the rename. This test shows that behaviour; the
// client does not decide it (Task task-d13-21).
func TestPersonRenameWhileAQuestionIsOpen(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	h := newHelperWorld(t, ctx)
	asked := h.agent("ask", "--subject", "Colour", "--body", "Which one?", "--choice", "Red", "--choice", "Blue").thread(t)
	_ = h.agent("inbox")
	rename := h.person("reply", asked.MessageID, "--body", "title: Colour of the page").thread(t)
	if got := countOnly(t, h.agent("inbox", "--count-only")); got != 0 {
		t.Fatalf("the agent's unread mail after the rename: %d; want 0", got)
	}
	if text := h.agentText("show", "--conversation-id", asked.ConversationID).ok(t); strings.Contains(text, "Colour of the page") {
		t.Fatalf("the agent's show text shows the rename:\n%s", text)
	}
	for who, run := range map[string]commandRun{"agent": h.agent("show", "--conversation-id", asked.ConversationID), "person": h.person("show", "--conversation-id", asked.ConversationID)} {
		questions := run.thread(t).Thread.Questions
		if len(questions) != 1 || questions[0].State != questionAnswered || questions[0].ClosedBy != rename.MessageID {
			t.Fatalf("the %s reads %+v; today the rename %s closes the question", who, questions, rename.MessageID)
		}
	}
}

// Plain `mail threads` reads a thread only when it has unread mail or its
// preview looks like a parent line, as before the other lines were hidden: a
// read thread whose last mail is another line costs no read, and the person's
// run asks nobody who its person is.
func TestThreadSummariesAddNoRead(t *testing.T) {
	const (
		unread     = "a1111111-2222-4333-8444-555555555555"
		parentLast = "b1111111-2222-4333-8444-555555555555"
		lineLast   = "c1111111-2222-4333-8444-555555555555"
		plain      = "d1111111-2222-4333-8444-555555555555"
	)
	person := "did:aw:person"
	reads := map[string]int{}
	other := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		for _, id := range []string{unread, parentLast, lineLast, plain} {
			if strings.Contains(r.URL.Path, id) {
				reads[id]++
				mail := func(n, body string) awid.InboxMessage {
					return awid.InboxMessage{MessageID: n + id, ConversationID: id, FromStableID: "did:aw:agent", ToStableID: person,
						Body: body, VerificationStatus: awid.Verified}
				}
				_ = json.NewEncoder(w).Encode(awid.InboxResponse{Messages: []awid.InboxMessage{
					mail("m-", "Work starts."), mail("l-", "thinking: on it"),
				}})
				return
			}
		}
		other++
		http.NotFound(w, r)
	}))
	defer srv.Close()
	raw, err := awid.New(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	c := messaging{Client: &aweb.Client{Client: raw}, personCache: &personIDCache{done: true, id: person}}
	c.Client.SetStableID(person)
	resp := &awid.ConversationsResponse{Conversations: []awid.ConversationItem{
		{ConversationID: unread, LastMessagePreview: "thinking: on it", UnreadCount: 2},
		{ConversationID: parentLast, LastMessagePreview: "parent: " + testParentUUID1},
		{ConversationID: lineLast, LastMessagePreview: "thinking: on it"},
		{ConversationID: plain, LastMessagePreview: "Work starts."},
	}}
	adjustVisibleThreadSummaries(context.Background(), c, resp)
	if reads[unread] != 1 || reads[parentLast] != 1 || reads[lineLast] != 0 || reads[plain] != 0 || other != 0 {
		t.Fatalf("reads %v and %d other requests; want one read of the unread thread and one of the thread whose last line is a parent line, and nothing else", reads, other)
	}
	if got := resp.Conversations[0]; got.UnreadCount != 1 || got.LastMessagePreview != "Work starts." {
		t.Fatalf("the unread thread: unread %d, last %q; want 1, %q", got.UnreadCount, got.LastMessagePreview, "Work starts.")
	}
}
