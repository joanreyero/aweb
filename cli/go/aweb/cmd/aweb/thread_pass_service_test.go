//go:build unix

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/awebai/aw/aweb/awconfig"
	"github.com/awebai/aw/aweb/awid"
	"github.com/awebai/aw/aweb/internal/standinghome"
)

// passWorld is the real service with a person and four agents of one
// organisation: dev, a developer that chief started; chief, a coordinator;
// expert, a lead; and friend, which holds threads of its own and is of no soul
// that the team keeps warm.
type passWorld struct {
	helperWorld
	t      *testing.T
	org    coordinatorsOrg
	agents map[string]passAgent
}

type passAgent struct {
	seat         standinghome.Home
	mail, thread func(...string) commandRun
}

func newPassWorld(t *testing.T, serviceEnv ...string) passWorld {
	t.Helper()
	return passWorldIn(t, newHelperWorld(t, t.Context(), serviceEnv...))
}

func passWorldIn(t *testing.T, h helperWorld) passWorld {
	t.Helper()
	o := newCoordinatorsOrg(t, "planner")
	w := passWorld{helperWorld: h, t: t, org: o, agents: map[string]passAgent{}}
	resolver := h.w.op.stack.TXTResolver()
	var rows []any
	for _, agent := range []struct {
		name, soul, parent, state string
		top                       any
	}{
		{"dev", "builder", "chief", "working", nil}, {"chief", "planner", "", "idle", true}, {"expert", "lead", "chief", "idle", false},
		{"friend", "assistant", "", "idle", true}, {"ended", "lead", "chief", "stopped", false},
	} {
		rows = append(rows, map[string]any{"instance": agent.name, "agent": agent.soul, "topLevelThreads": agent.top, "liveState": agent.state})
		seat, mail := h.newSeat(agent.name)
		record := map[string]any{"instance": agent.name, "agent": agent.soul, "parentInstance": agent.parent,
			"defaultTeam": map[string]any{"label": "main"}, "workspace": map[string]any{"deployment": o.folder}}
		if agent.top != nil {
			record["topLevelThreads"] = agent.top
		}
		writeAgentRecord(t, seat.Root, record)
		w.agents[agent.name] = passAgent{seat: seat, mail: mail, thread: func(args ...string) commandRun {
			return runCommandLine(t, resolver, seat.Root, append([]string{"thread"}, args...)...)
		}}
	}
	o.answer(t, "rows", rows)
	return w
}

// endingAgents are the settings of a service that soon sees that an agent ended:
// with member standing off, as the hosted service runs.
var endingAgents = []string{"AWEB_MEMBER_STANDING=false", shortEvidenceSetting}

// ends takes the agent name out of the team, as its retirement does, and waits
// until the service says so (endingAgents).
func (w passWorld) ends(name string) {
	w.t.Helper()
	op := w.w.op
	cert, err := awconfig.LoadTeamCertificateForTeamFromIdentityHome(w.agents[name].seat.Root, op.teamID)
	if err != nil {
		w.t.Fatal(err)
	}
	if err := op.registry(w.t).RevokeCertificate(w.t.Context(), op.stack.RegistryURL, op.domain, "crew", cert.CertificateID, op.teamKey(w.t)); err != nil {
		w.t.Fatal(err)
	}
	defer withTeamServiceResolver(op.stack.TXTResolver())()
	client, _, err := newTeamClient(w.t.Context(), w.agents["friend"].seat, op.teamID)
	if err != nil {
		w.t.Fatal(err)
	}
	for since := time.Now(); ; time.Sleep(200 * time.Millisecond) {
		_, member, err := client.TeamMemberByAlias(w.t.Context(), name)
		if err == nil && !member {
			return
		}
		if time.Since(since) > shortEvidence+slowMachine {
			w.t.Fatalf("a long time after its end, %s is a member: %v, %v", name, member, err)
		}
	}
}

// joins makes the agent name, which ended, a member again under its own key.
func (w passWorld) joins(name string) {
	w.t.Helper()
	ctx, op, seat := w.t.Context(), w.w.op, w.agents[name].seat
	resolver := op.stack.TXTResolver()
	added, err := executeTeamAddMember(ctx, resolvedHome(w.t, op.home), teamAddMemberRequest{
		Team: "crew", Namespace: op.domain, DID: didKeyOfHome(w.t, seat), Name: name, Local: true, Registry: op.pin(w.t),
	}, resolver)
	if err != nil {
		w.t.Fatal(err)
	}
	if _, err := executeTeamFetchCert(ctx, seat, op.domain, "crew", added.CertificateID, true, resolver); err != nil {
		w.t.Fatal(err)
	}
	if _, err := executeWorkspaceConnect(ctx, seat, op.base, op.teamID, resolver); err != nil {
		w.t.Fatal(err)
	}
}

// opens is a new thread of the agent name with the person.
func (w passWorld) opens(name, title string) string {
	w.t.Helper()
	var answer threadActAnswer
	w.read(w.agents[name].thread("open", "--title", title, "--parent", "none", "--task", "none", "--body", "I start."), &answer)
	return answer.ConversationID
}

func (w passWorld) read(run commandRun, into any) {
	w.t.Helper()
	if err := json.Unmarshal([]byte(run.ok(w.t)), into); err != nil {
		w.t.Fatalf("answer %s: %v", run.stdout, err)
	}
}

// says is a message of the person in thread.
func (w passWorld) says(thread, words string) string {
	w.t.Helper()
	return w.person("send", "--conversation-id", thread, "--body", words).thread(w.t).MessageID
}

func (w passWorld) passes(name string, args ...string) passAnswer {
	w.t.Helper()
	var answer passAnswer
	w.read(w.agents[name].thread(append([]string{"pass"}, args...)...), &answer)
	return answer
}

func (w passWorld) refused(name, code, says string, args ...string) {
	w.t.Helper()
	run := w.agents[name].thread(append([]string{"pass"}, args...)...)
	run.refused(w.t, code)
	if !strings.Contains(string(run.stdout), says) {
		w.t.Errorf("%s by %s: %s; want it to say %q", code, name, run.stdout, says)
	}
}

func (w passWorld) mails(name, thread string) []awid.InboxMessage {
	w.t.Helper()
	return w.agents[name].mail("show", "--conversation-id", thread).thread(w.t).Messages
}

// threads is how many threads the agent name has.
func (w passWorld) threads(name string) int {
	w.t.Helper()
	var page struct {
		Conversations []json.RawMessage `json:"conversations"`
	}
	w.read(w.agents[name].mail("threads"), &page)
	if len(page.Conversations) == 0 {
		w.t.Fatalf("%s has no threads", name)
	}
	return len(page.Conversations)
}

// owed is what the card of thread says, as the agent name reads it.
func (w passWorld) owed(name, thread string) string {
	w.t.Helper()
	var card threadCard
	w.read(w.agents[name].thread("card", "--conversation-id", thread), &card)
	return debtsSaid(card.Owed, card.CannotTell)
}

// lastLine is the newest mail of thread, which must be a receipt for message.
func (w passWorld) lastLine(name, thread, message string) string {
	w.t.Helper()
	all := w.mails(name, thread)
	last := all[len(all)-1]
	line := last.ThreadLine()
	if line == nil || line.Key != awid.LineState || line.Value == nil || *line.Value != awid.LineRead || line.Answers != message {
		w.t.Fatalf("the newest mail of thread %s is no receipt for %s: %+v", thread, message, last)
	}
	return last.Body
}

// shown is the mail messageID as the agent name reads it.
func (w passWorld) shown(name, messageID string) shownMail {
	w.t.Helper()
	var page struct {
		Messages []shownMail `json:"messages"`
	}
	w.read(w.agents[name].mail("show", "--message-id", messageID), &page)
	if len(page.Messages) != 1 {
		w.t.Fatalf("%s reads %d mails of the ID %s", name, len(page.Messages), messageID)
	}
	return page.Messages[0]
}

const qaWords = "QA: Counter, build 1a2b3c4, 390 px\nhttp://localhost:4173/count\n\n1. nav > banner \"The count\"\n   Route: /count\n   This banner is too big.\n" +
	"   ![1](attachment:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef.png)\n\n2. main > button \"Add\"\n   And this one is \"too\" small — sí.\n" +
	"   ![2](attachment:fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210.webp)\n"

// On the real service, with a test person: a message goes from an agent to its
// coordinator, and from there into a thread, and the three threads read right.
func TestAPassOfTwoHopsOnTheService(t *testing.T) {
	w := newPassWorld(t)
	first := w.opens("dev", "The count")
	// A QA mail, in the thread that the person chose for it.
	message := w.says(first, qaWords)
	sent := len(w.mails("dev", first))

	hop := w.passes("dev", message, "--note", "This is for another app.")
	if hop.Passed != message || hop.To != (waitOn{passedKindAgent, "chief"}) || hop.LineIn != first {
		t.Fatalf("passed to its coordinator: %+v", hop)
	}
	if got := w.lastLine("dev", first, message); got != "state: read\npassed: agent:chief" || len(w.mails("dev", first)) != sent+1 {
		t.Fatalf("the line of the first thread: %q", got)
	}
	if got := w.owed("dev", first); got != "?message" {
		t.Fatalf("owed in the first thread while the coordinator has it: %q", got)
	}
	// The person sees no unread mail for it, and the line is hidden from the text.
	if got := w.personText("show", "--conversation-id", first).ok(t); strings.Contains(got, "passed:") {
		t.Fatalf("the person's text shows the line: %s", got)
	}

	carried := w.shown("chief", hop.MessageID)
	var signed struct{ Timestamp time.Time }
	if err := json.Unmarshal(carried.ThreadAct.Original, &signed); err != nil || time.Since(signed.Timestamp) > time.Hour {
		t.Fatalf("when the person wrote it: %v, %v", signed.Timestamp, err)
	}
	if carried.Body != "Note of the agent that passed this on: This is for another app.\n\n"+qaWords || carried.Subject != "Passed on: The count" ||
		carried.Passed == nil || *carried.Passed != (passedWords{MessageID: message, ConversationID: first, ByPerson: byPersonVerified, WrittenAt: signed.Timestamp.Format(time.RFC3339),
		Text: "The first line is dev's own note. The rest was written by the person you answer to, verified, on " + signed.Timestamp.Format("2006-01-02 at 15:04 UTC") + ": message " + message + " of thread " + first + ". dev passed it on."}) {
		t.Fatalf("what the coordinator reads: %+v, %+v", carried.InboxMessage, carried.Passed)
	}

	// The same command again sends nothing, and another place is refused.
	again := w.passes("dev", message)
	if again.Result != resultSentBefore || again.MessageID != hop.MessageID || len(w.mails("dev", first)) != sent+1 {
		t.Fatalf("the same command again: %+v", again)
	}
	w.refused("dev", codeAlreadyPassed, "agent:chief", message, "--to", "expert")

	place := later(w.agents["chief"].thread, "pass", hop.MessageID, "--new-thread", "--title", "The banner of the counter", "--parent", "none", "--task", "none")
	var put passAnswer
	w.read(place(), &put)
	if put.Passed != message || put.To.Kind != passedKindThread || put.To.ID != put.ConversationID || put.LineIn != "" {
		t.Fatalf("put into a new thread: %+v", put)
	}
	second := put.ConversationID
	if got := w.owed("chief", second); got != "message "+put.MessageID {
		t.Fatalf("owed in the thread that has it: %q", got)
	}
	in := w.mails("chief", second)
	seen := w.person("show", "--conversation-id", second).thread(t).Messages
	if len(in) == 0 || len(in) != len(seen) {
		t.Fatalf("the new thread: %+v", in)
	}
	for _, row := range [][]awid.InboxMessage{in, seen} {
		var act *awid.SignedThreadAct
		for _, mail := range row {
			if mail.MessageID == put.MessageID {
				act = mail.ThreadAct()
			}
		}
		if act == nil || act.Message != message || act.Conversation != first || act.Passed() == nil || act.Passed().Body != qaWords {
			t.Fatalf("the mail in the new thread names %+v", act)
		}
	}
	w.read(place(), &again)
	if again.MessageID != put.MessageID || again.ConversationID != second || len(w.mails("chief", second)) != len(in) {
		t.Fatalf("the same place again: %+v", again)
	}
	w.refused("chief", codeAlreadyPassed, "thread:"+second, hop.MessageID, "--to", "expert")

	// The first agent's line stays: the app reads the last place from the mail.
	if got := w.lastLine("dev", first, message); got != "state: read\npassed: agent:chief" {
		t.Fatalf("the line of the first thread, at the end: %q", got)
	}
	w.agents["chief"].mail("send", "--conversation-id", second, "--body", "It is smaller now.").thread(t)
	if got := w.owed("chief", second); got != "" {
		t.Fatalf("owed after the answer: %q", got)
	}
}

// On the real service: an answer goes on with the question that it answers,
// through two hops.
func TestAPassOfAnAnswerOnTheService(t *testing.T) {
	w := newPassWorld(t)
	first := w.opens("dev", "The count")
	asked := w.agents["dev"].mail("ask", "--conversation-id", first, "--body", "The sum is off.\n\nWhich one is right?", "--choice", "Ours", "--choice", "Theirs").thread(t).MessageID
	answer := w.person("answer", asked, "2").thread(t).MessageID
	hop := w.passes("dev", answer, "--note", "This changes your part.")
	on := w.passes("chief", hop.MessageID, "--to", "expert")
	for _, c := range []struct{ reader, from, mail, body string }{
		{"chief", "dev", hop.MessageID, "Note of the agent that passed this on: This changes your part.\n\n2. Theirs"}, {"expert", "chief", on.MessageID, "2. Theirs"},
	} {
		got := w.shown(c.reader, c.mail)
		if want := ` ` + c.from + ` passed it on. It answers this question, as ` + c.from + ` gives it: "The sum is off. Which one is right? 1. Ours 2. Theirs"`; got.Body != c.body || got.Passed == nil || got.Passed.Answers != asked || !strings.HasSuffix(got.Passed.Text, want) {
			t.Fatalf("%s reads %+v, %+v", c.reader, got.InboxMessage, got.Passed)
		}
	}
}

// On the real service: when the agent that has a message ended, the message is
// again with the agent that passed it, which takes it back or gives it another
// place, by the same ID. While that agent is there, nobody else moves it.
func TestAPassToAnAgentThatEndedOnTheService(t *testing.T) {
	w := newPassWorld(t, endingAgents...)
	first := w.opens("dev", "The count")
	one, two, three := w.says(first, "Is the sum right?"), w.says(first, "And the table?"), w.says(first, "And the page?")
	hop := w.passes("dev", one)
	w.passes("dev", two, "--to", "expert")
	third := w.passes("dev", three)
	w.refused("dev", codeAlreadyPassed, "only expert can give it back", two, "--to-thread", first)
	w.refused("dev", codeAlreadyPassed, "expert has it, and has not ended", two)

	// It goes from an agent that ended to another place, and to that one only.
	w.ends("expert")
	on := w.passes("dev", two, "--to", "chief")
	if on.To != (waitOn{passedKindAgent, "chief"}) || on.LineIn != first || w.lastLine("dev", first, two) != "state: read\npassed: agent:chief" {
		t.Fatalf("passed on from an agent that ended: %+v", on)
	}
	if again := w.passes("dev", two); again.Result != resultSentBefore || again.MessageID != on.MessageID {
		t.Fatalf("the same place again: %+v", again)
	}
	w.refused("dev", codeAlreadyPassed, "only chief can give it back", two, "--to-thread", first)
	// The first agent is a member again: the message stays where it went since.
	w.joins("expert")
	if again := w.passes("dev", two); again.Result != resultSentBefore || again.MessageID != on.MessageID {
		t.Fatalf("the same place, when the first agent is there again: %+v", again)
	}

	// It is taken back, once, and its answer closes the thread. One came back
	// before its agent ended, and is still the agent's to answer.
	back := w.passes("chief", on.MessageID, "--back", "--note", "It is your table.")
	w.ends("chief")
	sent := len(w.mails("dev", first))
	for range 2 {
		if here := w.passes("dev", one, "--to-thread", first); here.MessageID != "" || here.To != (waitOn{passedKindThread, first}) || here.LineIn != first {
			t.Fatalf("taken back from an agent that ended: %+v", here)
		}
	}
	if got := w.lastLine("dev", first, one); got != "state: read\npassed: thread:"+first || len(w.mails("dev", first)) != sent+1 {
		t.Fatalf("the line of a message that was taken back: %q", got)
	}
	if got := w.owed("dev", first); got != "message "+one+", ?message, ?message" {
		t.Fatalf("owed when one of three is back: %q", got)
	}
	for _, id := range []string{two, back.MessageID} {
		if here := w.passes("dev", id, "--to-thread", first); here.To != (waitOn{passedKindThread, first}) {
			t.Fatalf("back in its thread by %s: %+v", id, here)
		}
	}
	w.passes("dev", three, "--to-thread", first)
	w.joins("chief")
	if here := w.passes("dev", one, "--to-thread", first); here.To != (waitOn{passedKindThread, first}) {
		t.Fatalf("taken back, and then its agent is there again: %+v", here)
	}
	if got := len(w.mails("dev", first)); got != sent+3 {
		t.Fatalf("three messages are back by %d lines", got-sent)
	}
	w.agents["dev"].mail("send", "--conversation-id", first, "--body", "All three are right now.").thread(t)
	if got := w.owed("dev", first); got != "" {
		t.Fatalf("owed after the answer: %q", got)
	}
	if hop.MessageID == third.MessageID {
		t.Fatal("two messages went in one mail")
	}
}

// On the real service: the words that an agent passed on before it ended still
// go on to their place.
func TestAPassFromAnAgentThatEndedOnTheService(t *testing.T) {
	w := newPassWorld(t, endingAgents...)
	first := w.opens("dev", "The count")
	hop := w.passes("dev", w.says(first, "Is the sum right?"), "--note", "Yours.")
	w.ends("dev")
	if got := w.shown("chief", hop.MessageID).VerificationStatus; got != awid.IdentityMismatch {
		t.Fatalf("a mail of an agent that ended is %s", got)
	}
	on := w.passes("chief", hop.MessageID, "--to", "expert")
	if got := w.shown("expert", on.MessageID); got.Body != "Is the sum right?" || got.Passed == nil || got.Passed.ByPerson != byPersonVerified {
		t.Fatalf("what the lead reads: %+v, %+v", got.InboxMessage, got.Passed)
	}
}

// On the real service: a message that comes back is owed in its thread again,
// until it is answered there or goes on.
func TestAPassThatComesBackOnTheService(t *testing.T) {
	w := newPassWorld(t)
	first := w.opens("dev", "The count")
	message := w.says(first, "Is the sum right?")
	hop := w.passes("dev", message)
	w.refused("chief", codePassUseBack, "--back --note", hop.MessageID, "--to", "dev")
	back := w.passes("chief", hop.MessageID, "--back", "--note", "It is your count: answer it there.")
	if back.To != (waitOn{passedKindAgent, "dev"}) || back.ConversationID != hop.ConversationID || back.LineIn != "" {
		t.Fatalf("given back: %+v", back)
	}
	if got := w.shown("dev", back.MessageID); got.Body != "Note of the agent that passed this on: It is your count: answer it there.\n\nIs the sum right?" || got.ThreadAct == nil || !got.ThreadAct.Back || got.Passed == nil || got.Passed.ByPerson != byPersonVerified ||
		!got.Passed.CameBack || !strings.HasSuffix(got.Passed.Text, " chief gave it back to you: answer it in that thread, or pass this mail to another place.") {
		t.Fatalf("what comes back: %+v, %+v", got.InboxMessage, got.Passed)
	}
	for range 2 {
		here := w.passes("dev", back.MessageID, "--to-thread", first)
		if here.MessageID != "" || here.To != (waitOn{passedKindThread, first}) || here.LineIn != first {
			t.Fatalf("back in its thread: %+v", here)
		}
	}
	if got := w.lastLine("dev", first, message); got != "state: read\npassed: thread:"+first {
		t.Fatalf("the line of a message that came back: %q", got)
	}
	if got := w.owed("dev", first); got != "message "+message {
		t.Fatalf("owed when it came back: %q", got)
	}
	// The person's own message says the same newest place as the mail that
	// brought it back.
	sent := len(w.mails("dev", first))
	w.refused("dev", codePassUseBack, "chief gave this message back to you: it is in thread "+first, message)
	if here := w.passes("dev", message, "--to-thread", first); here.To != (waitOn{passedKindThread, first}) || len(w.mails("dev", first)) != sent {
		t.Fatalf("back in its thread, by its own ID: %+v", here)
	}
	// It goes on to another place, by either ID, and only one time.
	on := w.passes("dev", message, "--to", "expert")
	if again := w.passes("dev", back.MessageID, "--to", "expert"); again.Result != resultSentBefore || again.MessageID != on.MessageID {
		t.Fatalf("passed on by the other ID: %+v", again)
	}
	w.refused("dev", codeAlreadyPassed, "agent:expert", back.MessageID, "--to-thread", first)
	w.refused("dev", codeAlreadyPassed, "agent:expert", message)
	if on.To != (waitOn{passedKindAgent, "expert"}) || w.lastLine("dev", first, message) != "state: read\npassed: agent:expert" || w.owed("dev", first) != "?message" {
		t.Fatalf("passed on after it came back: %+v, owed %q", on, w.owed("dev", first))
	}
	// The lead puts it into a thread of its own that exists.
	own := w.opens("expert", "The sum")
	put := w.passes("expert", on.MessageID, "--to-thread", own)
	if put.To != (waitOn{passedKindThread, own}) || w.owed("expert", own) != "message "+put.MessageID {
		t.Fatalf("put into a thread that exists: %+v, owed %q", put, w.owed("expert", own))
	}
	if got := w.shown("expert", put.MessageID); got.Body != "Is the sum right?" {
		t.Fatalf("the words, after four hops: %q", got.Body)
	}

	// A thread of the agent's own takes its other thread's message, with the line.
	other := w.opens("dev", "The table")
	next := w.says(first, "And the table?")
	moved := w.passes("dev", next, "--to-thread", other)
	if moved.LineIn != first || w.lastLine("dev", first, next) != "state: read\npassed: thread:"+other || w.owed("dev", other) != "message "+moved.MessageID {
		t.Fatalf("passed to a thread of its own: %+v, owed there %q", moved, w.owed("dev", other))
	}
}

// On the real service: a pass that is stopped between two of its mails, or
// that gets no answer, says that the same command goes on. It never names a
// mail by hand for the rest, which would lose the person's signature. The same
// command then completes the pass, and sends nothing twice.
func TestAPassThatIsStoppedOnTheService(t *testing.T) {
	proxy := &idProxy{mount: "/api"}
	origin := strings.Replace(eventsProxyServing(t, proxy.serve), "127.0.0.1", "localhost", 1)
	w := passWorldIn(t, newHelperWorldBehind(t, t.Context(), func(listener string) { proxy.backend = strings.TrimSuffix(listener, "/api") }, "AW_COMMAND_SERVER_PUBLIC_ORIGIN="+origin))
	first, top := w.opens("dev", "The count"), w.opens("dev", "Top")
	refuses := func(p *idProxy) { p.refusal, p.refusalStatus = noRegistryAnswer, http.StatusServiceUnavailable }
	under := func(parent string) []string {
		return []string{"--new-thread", "--title", "The banner", "--parent", parent, "--task", "a-task"}
	}
	parentLine, taskLine := parentLinePrefix+top, taskLinePrefix+"a-task"
	for name, c := range map[string]struct {
		args []string
		// after is how many mails go before the service refuses the next one. 0:
		// it stores the first one, and then answers nothing about it.
		after      int
		code, says string
		// holds is what the thread of the carrier has at the end.
		holds []string
		// then are the places of the second command, when they are others.
		then []string
	}{
		"a new thread, after its parent line":         {under(top), 1, codePassHalfSent, "the task line, the mail", []string{parentLine, taskLine, "WORDS"}, nil},
		"a new thread, before the message":            {under(top), 2, codePassHalfSent, "known to be sent: the mail", []string{parentLine, taskLine, "WORDS"}, nil},
		"a new thread under none, after the mail":     {under("none"), 1, codePassHalfSent, "the parent line, the task line", []string{"WORDS", parentLinePrefix + "none", taskLine}, nil},
		"a new thread under none, and then under one": {under("none"), 1, codePassHalfSent, "the parent line, the task line", []string{"WORDS", parentLine, taskLine}, under(top)},
		"a new thread under none, before its Task":    {under("none"), 2, codePassHalfSent, "the task line", []string{"WORDS", parentLinePrefix + "none", taskLine}, nil},
		"a new thread, no answer":                     {under(top), 0, unknownOutcomeCode, "", []string{parentLine, taskLine, "WORDS"}, nil},
		"a thread, no answer":                         {[]string{"--to-thread", top}, 0, unknownOutcomeCode, "", nil, nil},
		"the coordinator, no answer":                  {nil, 0, unknownOutcomeCode, "", []string{"WORDS"}, nil},
		"the coordinator, before the line":            {nil, 1, codePassLineNotSent, "agent:chief", []string{"WORDS"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			words := "What about " + name + "?"
			message := w.says(first, words)
			args, lines := append([]string{"pass", message}, c.args...), len(w.mails("dev", first))
			went := 0
			proxy.set(func(p *idProxy) {
				if c.after == 0 {
					p.lose = 1
				}
				p.hold = func() func() {
					if went++; went == c.after {
						proxy.set(refuses)
					} else if c.after == 0 {
						proxy.set(func(p *idProxy) { p.unanswered, p.failReads = true, true })
					}
					return func() {}
				}
			})
			run := w.agents["dev"].thread(args...)
			proxy.set(func(p *idProxy) {
				p.lose, p.hold, p.unanswered, p.failReads, p.refusal, p.refusalStatus = 0, nil, false, false, "", 0
			})
			run.refused(t, c.code)
			var failed cliErrorEnvelope
			if err := json.Unmarshal(run.stdout, &failed); err != nil {
				t.Fatal(err)
			}
			said := failed.Error.Message
			if run.exit != exitParentCheckUnavailable || went != max(c.after, 1) || !strings.Contains(said, c.says) || !strings.Contains(said, passRunAgain) ||
				strings.Contains(said, "aweb mail") || strings.Contains(said, "--message-id") || strings.Contains(strings.ToLower(said), "nothing was sent") {
				t.Fatalf("exit %d after %d mails: %q", run.exit, went, said)
			}

			if c.then != nil {
				args = append([]string{"pass", message}, c.then...)
			}
			// The first command opened the thread, if any was to be opened.
			threads := w.threads("dev")
			var done, again passAnswer
			w.read(w.agents["dev"].thread(args...), &done)
			w.read(w.agents["dev"].thread(args...), &again)
			if again.Result != resultSentBefore || again.MessageID != done.MessageID || again.ConversationID != done.ConversationID || again.To != done.To {
				t.Fatalf("the same command: %+v, then %+v", done, again)
			}
			if got := w.threads("dev"); got != threads {
				t.Fatalf("the second command opened %d threads more", got-threads)
			}
			if got := w.lastLine("dev", first, message); got != "state: read\npassed: "+done.To.String() || len(w.mails("dev", first)) != lines+1 {
				t.Fatalf("the line of the first thread: %q", got)
			}
			var holds []string
			carriers := 0
			for _, mail := range w.mails("dev", done.ConversationID) {
				holds = append(holds, strings.Replace(mail.Body, words, "WORDS", 1))
				if act := mail.ThreadAct(); act != nil && act.Act == awid.ThreadPass && act.Message == message {
					carriers++
				}
			}
			if carriers != 1 || c.holds != nil && !slices.Equal(holds, c.holds) {
				t.Fatalf("%d mails carry the message, and the thread holds %q", carriers, holds)
			}
		})
	}
}

// On the real service: each refusal names the right way, and sends nothing.
func TestThePassRefusalsOnTheService(t *testing.T) {
	w := newPassWorld(t)
	first := w.opens("dev", "The count")
	message := w.says(first, "Is the sum right?")
	mine := w.agents["dev"].mail("send", "--conversation-id", first, "--body", "I look.").thread(t).MessageID
	rename := w.says(first, "title: My count")
	from := w.agents["chief"].mail("send", "--to", "dev", "--subject", "Work", "--body", "Joan wants the sum.").thread(t).MessageID
	foreign, agents := w.opens("chief", "Top"), w.agents["dev"].mail("send", "--to", "chief", "--subject", "Help", "--body", "Hello.").thread(t).ConversationID
	top := w.says(foreign, "Do this.")
	person := w.agents["dev"].mail("show", "--message-id", message).thread(t).Messages[0].FromAlias
	// The person archived a thread, in an organisation whose threads do not
	// close by themselves. Another agent took the ID of a pass first.
	archived, taken := w.opens("dev", "The old count"), w.says(first, "And this?")
	w.person("resolve", archived).ok(t)
	w.agents["chief"].mail("send", "--to", "dev", "--subject", "First", "--body", "Hello.", "--message-id", lineMessageID(taken, passMessageIDName)).thread(t)
	before := len(w.mails("dev", first))
	for _, c := range []struct {
		by, code, says string
		args           []string
	}{
		{"dev", codePassNotThePersons, "aweb mail send --to", []string{from}},
		{"dev", codePassNotThePersons, "you wrote it", []string{mine}},
		{"dev", codePassNoWords, "a rename", []string{rename}},
		{"dev", "message_not_found", "Give the ID", []string{newMessageID(t)}},
		{"dev", "message_not_found", "Give the ID", []string{top}},
		{"dev", codePassToSelf, "--to-thread or --new-thread", []string{message, "--to", "dev"}},
		{"dev", codePassHereAlready, "answer it there", []string{message, "--to-thread", first}},
		{"dev", codePassNothingToBack, "no agent to give it back to", []string{message, "--back", "--note", "No."}},
		{"dev", codePassNotYourThread, "you are not in thread", []string{message, "--to-thread", foreign}},
		{"dev", codePassNotYourThread, "is not with the person", []string{message, "--to-thread", agents}},
		{"dev", codeThreadArchived, "--new-thread --title", []string{message, "--to-thread", archived}},
		{"dev", messageIDConflictCode, "another mail, which is not yours", []string{taken}},
		{"dev", codePassNoPlace, "aweb coordinators holds", []string{message, "--to", "friend"}},
		{"dev", codePassNoPlace, "friend is no coordinator and no lead", []string{message, "--to", "friend"}},
		{"dev", codePassAgentNotThere, "does not run now", []string{message, "--to", "ended"}},
		{"dev", codePassToPerson, "--new-thread", []string{message, "--to", person}},
		{"chief", codePassNeedsPlace, "aweb coordinators holds", []string{top}},
	} {
		w.refused(c.by, c.code, c.says, c.args...)
	}
	if got := len(w.mails("dev", first)); got != before {
		t.Fatalf("the refusals sent %d mails into the thread", got-before)
	}
	if got := w.agents["expert"].mail("inbox", "--count-only"); countOnly(t, got) != 0 {
		t.Fatalf("a refusal sent a mail to the lead: %s", got.stdout)
	}
}

// The stream bridge with this client, against the real server and registry: a
// message of the person that comes back to its agent. The suite is
// framework/test/aweb-messaging-stream-bridge-passed.stack.mjs.
func TestStreamBridgeOnAMessageThatCameBackOnTheRealStack(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	w := newPassWorld(t)
	first := w.opens("dev", "The count")
	message := w.says(first, "Is the sum right?")
	hop := w.passes("dev", message)
	back := w.passes("chief", hop.MessageID, "--back", "--note", "It is your count.")
	w.agents["dev"].mail("ack", message).ok(t)
	runBridgeSuite(t, ctx, w.helperWorld, w.org, w.agents["dev"].seat, "aweb-messaging-stream-bridge-passed.stack.mjs",
		map[string]any{"thread": first, "message": message, "back": back.MessageID})
	if got := w.owed("dev", first); got != "message "+message {
		t.Fatalf("owed after the turn on the mail that gave it back: %q", got)
	}
}
