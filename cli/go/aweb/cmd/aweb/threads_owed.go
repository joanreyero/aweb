package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/awebai/aw/aweb/awid"
	"github.com/awebai/aw/aweb/internal/termtext"
	"github.com/spf13/cobra"
)

// What is owed in all threads of an agent with its person
// (docs/mail-and-chat.md, "What is owed in all threads of an agent"): one
// answer, for a script that ends a quiet agent, and an end is for good. It
// counts as a card does (threadCounts, threadTree.debts), with no rule of its
// own. It only reads.
//
// What could not be read is never nothing owed: the answer is then not known.

// The exit codes of the two answers that are not "nothing is owed". `aweb
// refresh` has 3 and 4.
const (
	exitThreadsOwed     = 10
	exitThreadsNotKnown = 11
)

const (
	nothingOwed  = "nothing_owed"
	somethingDue = "owed"
	owedNotKnown = "not_known"
)

// The kinds of what is not known, and is of no single thread.
const (
	unknownList   = "list"
	unknownTime   = "time"
	unknownPerson = "person"
)

// owedKinds are the kinds of debts, in the order of the rule.
var owedKinds = []string{owedQuestion, owedMessage, owedTask, owedPoint, owedAgent, owedThread}

// threadsOwed is the answer. NotCounted are the kinds that the reader left out,
// and NotKnown what could not be told and is of no single thread.
type threadsOwed struct {
	Answer     string        `json:"answer"`
	NotCounted []string      `json:"not_counted"`
	NotKnown   []untoldThing `json:"not_known"`
	Threads    []threadOwed  `json:"threads"`
}

// threadOwed is one thread with the person that they did not archive. Owed is
// what counts, and NotCounted what is owed of the kinds that the reader left
// out.
type threadOwed struct {
	ConversationID string `json:"conversation_id"`
	// Title is that of `mail threads`.
	Title string `json:"title"`
	// LastMessageAt is the time of its newest mail that is no line. Of a thread
	// that was not read, and of one with lines only, it is the time that the
	// service's list gives.
	LastMessageAt string        `json:"last_message_at"`
	Answer        string        `json:"answer"`
	Owed          []owedThing   `json:"owed"`
	NotCounted    []owedThing   `json:"not_counted"`
	NotKnown      []untoldThing `json:"not_known"`
}

func newThreadOwedCommand() *cobra.Command {
	var not []string
	var within time.Duration
	command := &cobra.Command{
		Use:   "owed",
		Short: "What is owed in all your threads with the person",
		Long: "What is owed in all threads that an agent has with the person it answers to, whoever started\n" +
			"them, but not in those that the person archived. One answer, for a script that may end the\n" +
			"agent only when nothing is owed. Run it from outside the agent's home:\n\n" +
			"  aweb --identity-home <the agent's seat> thread owed --json --not task\n\n" +
			"It counts each thread as `aweb thread card` does. Owed is an open question to the person\n" +
			"(question), a message of the person until the agent's turn on it ends (message), a Task in\n" +
			"progress (task) or, where no Task is read, an open point (point), an agent started for the\n" +
			"thread that runs (agent), and a thread under it in which something is owed (thread).\n\n" +
			"Exit codes:\n" +
			"  0   nothing is owed in any thread\n" +
			"  10  something is owed\n" +
			"  11  not known: something could not be read, and nothing that was read is owed\n" +
			"  Every other code is an error, and says nothing of what is owed.\n\n" +
			"Not known is the answer when the list of threads was cut, when a thread, a Task or the agents\n" +
			"could not be read, when a mail is not verified or is in no thread, when the time was over, and\n" +
			"when the agent has no person. It is never \"nothing is owed\".\n\n" +
			"--not <kind> leaves a kind out of the answer and of the exit code. The answer names the kinds\n" +
			"that were left out, and each thread lists what it has of them as not counted: so 0 is then not\n" +
			"the whole truth. What is not read for --not cannot be \"not known\" either: with --not task that\n" +
			"is a Task, and with both --not agent and --not thread the agents. All else that could not be\n" +
			"read stays \"not known\", whatever is left out.\n" +
			"With --not task, a thread that names a Task is listed with it. Only in a thread that names a\n" +
			"Task and has open points of its own is the Task read all the same: with no such Task, its\n" +
			"points count.\n\n" +
			"last_message_at is the time of the thread's newest message, of the person or of the agent. A\n" +
			"line (a title, a state, a list of points, a receipt) is no message.\n\n" +
			"What it cannot see: a thread that another agent has with the person under a thread of this one.\n" +
			"When that agent was started for the thread with --thread-title, is on this machine and does not\n" +
			"run, the answer is \"not known\", and names it: end that one first. When it is retired, or on\n" +
			"another machine, or was started with --doing or for no thread, nothing here says that its\n" +
			"thread is there, and the answer does not say so either.\n\n" +
			"It only reads: it sends nothing, and marks nothing read.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			for _, kind := range not {
				if !slices.Contains(owedKinds, kind) {
					return usage("--not %q is no kind of what is owed. The kinds: %s", kind, strings.Join(owedKinds, ", "))
				}
			}
			if within <= 0 {
				return usage("--within is the longest that the read may take, as 30s")
			}
			ctx, cancel := context.WithTimeout(commandContext(cmd), within)
			defer cancel()
			c, err := newMessagingClient(ctx, cmd, keysForReading)
			if err != nil {
				if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
					return err
				}
				return reportThreadsOwed(cmd, newThreadsOwed(not).ended(ctx))
			}
			defer c.Close()
			if self, person := c.identity(), c.threadPersonID(ctx); c.person != nil || person != "" && (self.stableID == person || self.did == person) {
				return usage("this is a person's identity: thread owed is for an agent's, --identity-home <the agent's seat>")
			}
			return reportThreadsOwed(cmd, readThreadsOwed(ctx, c, not))
		},
	}
	command.Flags().StringArrayVar(&not, "not", nil, "Leave this kind out of the answer and of the exit code: "+strings.Join(owedKinds, ", ")+" (several times)")
	command.Flags().DurationVar(&within, "within", 30*time.Second, "The longest that the read may take: what was not read by then is not known")
	return command
}

// reportThreadsOwed prints the answer, and ends with its exit code.
func reportThreadsOwed(cmd *cobra.Command, answer threadsOwed) error {
	if err := printOutput(cmd, answer, formatThreadsOwed); err != nil {
		return err
	}
	switch answer.Answer {
	case nothingOwed:
		return nil
	case somethingDue:
		return &retainedResult{exit: exitThreadsOwed, message: "something is owed"}
	}
	return &retainedResult{exit: exitThreadsNotKnown, message: "what is owed is not known"}
}

// newThreadsOwed is an answer with nothing read yet, where the kinds not are
// left out.
func newThreadsOwed(not []string) threadsOwed {
	answer := threadsOwed{NotCounted: []string{}, NotKnown: []untoldThing{}, Threads: []threadOwed{}}
	for _, kind := range owedKinds {
		if slices.Contains(not, kind) {
			answer.NotCounted = append(answer.NotCounted, kind)
		}
	}
	return answer
}

// ended is the answer when all reads have ended. It says that the time was over
// when something was not read and ctx's time ended.
func (a threadsOwed) ended(ctx context.Context) threadsOwed {
	owed, unknown := false, len(a.NotKnown) > 0
	for _, thread := range a.Threads {
		owed, unknown = owed || len(thread.Owed) > 0, unknown || len(thread.NotKnown) > 0
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) && (unknown || len(a.Threads) == 0) {
		unknown, a.NotKnown = true, append(a.NotKnown, untoldThing{Kind: unknownTime, Why: "the time limit (--within) was over before all was read"})
	}
	a.Answer = owedAnswer(owed, unknown)
	return a
}

// owedAnswer is the answer of a thread, and of all: what is owed wins over what
// is not known.
func owedAnswer(owed, unknown bool) string {
	switch {
	case owed:
		return somethingDue
	case unknown:
		return owedNotKnown
	}
	return nothingOwed
}

// readThreadsOwed reads what is owed in each thread of c's agent with its
// person, where the kinds not are left out.
func readThreadsOwed(ctx context.Context, c messaging, not []string) threadsOwed {
	// The agents say two things: whether one runs, and which has a thread of its
	// own under one of these.
	withAgents := !slices.Contains(not, owedAgent) || !slices.Contains(not, owedThread)
	return threadsOwedOf(ctx, c, not, startReads(ctx, c, withAgents))
}

// threadsOwedOf is readThreadsOwed with the reads that need no thread.
func threadsOwedOf(ctx context.Context, c messaging, not []string, reads cardReads) threadsOwed {
	answer, tree := newThreadsOwed(not), &threadTree{self: reads.self, leftOut: map[string]bool{}}
	for _, kind := range not {
		tree.leftOut[kind] = true
	}
	person := c.threadPersonID(ctx)
	if person == "" {
		answer.NotKnown = append(answer.NotKnown, untoldThing{Kind: unknownPerson, Why: "no person is known that this agent answers to: it has none, or they could not be read now"})
		return answer.ended(ctx)
	}
	threads, untold := readThreadsWithPerson(ctx, c, person, reads.newest)
	answer.NotKnown = append(answer.NotKnown, untold...)
	for _, thread := range threads {
		if thread.counted != nil {
			tree.threads = append(tree.threads, thread.counted)
		}
	}
	tree.readAllTasks(func(item string) cardTask { return readCardTask(ctx, reads.organisation, item) })
	tree.agents, tree.agentsErr = reads.agents()
	for _, thread := range threads {
		if said := thread.owed(tree); said != nil {
			answer.Threads = append(answer.Threads, *said)
		}
	}
	return answer.ended(ctx)
}

// readAllTasks reads the Task of each thread that holds one, but where the
// reader left the Tasks out. There it reads one only for a thread with open
// points, which count when there is no such Task.
func (t *threadTree) readAllTasks(read func(item string) cardTask) {
	var items, left []string
	for _, thread := range t.threads {
		switch {
		case thread.task == "" || thread.movedTo() != "" || thread.archived || t.holder(thread.task) != thread.id:
		case t.leftOut[owedTask] && (len(thread.points) == 0 || t.leftOut[owedPoint]):
			left = append(left, thread.task)
		default:
			items = append(items, thread.task)
		}
	}
	t.readTasks(items, read)
	for _, item := range left {
		t.tasks[item] = cardTask{Item: item, Read: taskLeftOut}
	}
}

// seenThread is a thread of the agent with its person, as the service lists it
// and as it was read.
type seenThread struct {
	row awid.ConversationItem
	// counted is its count, or nil when it could not be read.
	counted *countedThread
	// unknown says what its count does not tell, if anything.
	unknown *untoldThing
}

// readThreadsWithPerson reads the agent's list of threads to its end, and counts
// each thread that the person is in (threadCounts). What it did not see of the
// list is the second answer. newest is the first page of the list.
//
// A thread whose parent line cannot be checked now is not said: what is owed in
// it is known, and it is in the list beside the thread that it may be under.
//
// A mail from before threads is a row with no conversation ID. No thread can be
// read for it, so what it owes is not known.
func readThreadsWithPerson(ctx context.Context, c messaging, person string, newest func() (*awid.ConversationsResponse, error)) ([]seenThread, []untoldThing) {
	counts := newThreadCounts(c, person, "", "")
	defer counts.save()
	var threads []seenThread
	var untold []untoldThing
	self, listed, alone := c.identity().id(), map[string]bool{"": true}, map[string]bool{}
	read := func(page *awid.ConversationsResponse) error {
		page = rowsWithPerson(page, person, self)
		for _, row := range page.Conversations {
			if row.ConversationID == "" && !alone[row.LegacyMessageID] {
				alone[row.LegacyMessageID] = true
				untold = append(untold, untoldThing{Kind: owedMessage, Why: "message " + cmp.Or(row.LegacyMessageID, "with no ID") + " is in no thread: whether it is the person's, and waits, is not known"})
			}
		}
		page.Conversations = slices.DeleteFunc(page.Conversations, func(row awid.ConversationItem) bool { return listed[row.ConversationID] })
		answer, err := counts.count(ctx, page)
		for i, row := range page.Conversations {
			listed[row.ConversationID] = true
			if thread, theirs := seenThreadOf(row, answer.Conversations[i], person); theirs {
				threads = append(threads, thread)
			}
		}
		return err
	}
	err := walkAllThreads(counts.pages(ctx, newest), func() (*awid.ConversationsResponse, error) { return listMailThreads(ctx, c, childPageSize, "") }, read)
	own := map[string]bool{}
	for _, thread := range threads {
		own[thread.row.ConversationID] = thread.counted != nil
	}
	for _, thread := range threads {
		if thread.counted != nil && own[thread.counted.parent] && counts.loops(ctx, thread.counted.id, thread.counted.parent) {
			thread.counted.parent = ""
		}
	}
	if err != nil {
		untold = append(untold, untoldThing{Kind: unknownList, Why: untoldWhy(err)})
	}
	return threads, untold
}

// walkAllThreads reads each page of the list, in at most childPages pages. A
// thread with a new mail goes to the start of the list, and a walk that is past
// it does not see it: so after more than one page the newest is read again.
func walkAllThreads(list func(cursor string) (*awid.ConversationsResponse, error), again func() (*awid.ConversationsResponse, error), read func(*awid.ConversationsResponse) error) error {
	cursor, cursors := "", map[string]bool{"": true}
	for walked := 1; ; walked++ {
		page, err := list(cursor)
		if err != nil {
			return fmt.Errorf("the list of the threads could not be read whole: %w", err)
		}
		if err := read(page); err != nil {
			return err
		}
		if cursor = strings.TrimSpace(page.NextCursor); cursor == "" {
			if walked == 1 {
				return nil
			}
			if page, err = again(); err != nil {
				return fmt.Errorf("the list of the threads could not be read again: %w", err)
			}
			return read(page)
		}
		if walked == childPages {
			return fmt.Errorf("only the %d newest threads were looked at", childPages*childPageSize)
		}
		if cursors[cursor] {
			return fmt.Errorf("the list of the threads could not be read whole: %w", errInvalidContinuation)
		}
		cursors[cursor] = true
	}
}

// seenThreadOf is the thread of row, which was read as item. theirs is false when
// the person is not in it. An item with no conversation was not read in time.
func seenThreadOf(row awid.ConversationItem, item mailThreadItem, person string) (thread seenThread, theirs bool) {
	thread.row = row
	switch {
	case item.ConversationID == "":
		thread.unknown = &untoldThing{Kind: owedThread, Why: "it was not read in time"}
	case item.Thread.unread || item.counted == nil:
		thread.unknown = &untoldThing{Kind: owedThread, Why: "it could not be read: " + cmp.Or(strings.Join(strings.Fields(item.Thread.Unknown), " "), "no reason was given")}
	default:
		// A mail that only says that it is the person's puts them in the thread
		// too: whether they wrote it is what is not known.
		if !item.withPerson && !rowNames(row, person) && !slices.ContainsFunc(item.mail, func(mail awid.InboxMessage) bool { return namesPersonSender(mail, person) }) {
			return thread, false
		}
		thread.counted = item.counted
		if why := mailNotTrusted(item.mail, person, item.counted.archived); why != "" {
			thread.unknown = &untoldThing{Kind: owedMessage, Why: why}
		}
	}
	return thread, true
}

// rowNames reports whether person is a party of the row's thread.
func rowNames(row awid.ConversationItem, person string) bool {
	return slices.ContainsFunc(row.ParticipantDetails, func(part awid.ConversationParticipant) bool {
		return part.ParticipantRef != nil && part.ParticipantRef.DID == person
	})
}

// mailNotTrusted says which of a thread's mails is not verified or not decrypted
// now, or "": the count leaves it out, or takes it as it is, and either can be
// wrong. Of an archived thread only the mail after the person's resolve can
// change what is owed.
func mailNotTrusted(rows []awid.InboxMessage, person string, archived bool) string {
	why := ""
	for _, row := range rows {
		act := row.ThreadAct()
		switch trusted := row.DecryptError == "" && row.VerificationStatus.Trusted(); {
		case trusted && archived && act != nil && act.Act == awid.ThreadResolve && isPersonSender(row, person):
			why = ""
		case trusted || why != "":
		case row.DecryptError != "":
			why = "message " + row.MessageID + " cannot be decrypted"
		default:
			why = "message " + row.MessageID + " is not verified (" + cmp.Or(string(row.VerificationStatus), "not checked") + ")"
		}
	}
	return why
}

// owed is what the answer says of the thread, or nil when the person archived
// it.
func (s seenThread) owed(tree *threadTree) *threadOwed {
	said := &threadOwed{ConversationID: s.row.ConversationID, Title: s.row.Title, LastMessageAt: s.row.LastMessageAt, Owed: []owedThing{}, NotCounted: []owedThing{}, NotKnown: []untoldThing{}}
	if s.unknown != nil {
		said.NotKnown = append(said.NotKnown, *s.unknown)
	}
	if thread := s.counted; thread != nil {
		if thread.archived && s.unknown == nil {
			return nil
		}
		said.LastMessageAt = cmp.Or(thread.said, said.LastMessageAt)
		// No name of a point: a thread whose count was kept has none.
		owed, untold := tree.debts(countedUnder(*thread))
		said.Owed, said.NotCounted = tree.split(owed)
		said.NotKnown = append(append(said.NotKnown, untold...), tree.threadsOfAgents(thread)...)
	}
	said.Answer = owedAnswer(len(said.Owed) > 0, len(said.NotKnown) > 0)
	return said
}

// threadsOfAgents is each agent that was started for thread and opened a thread
// of its own under it: that one is not in this agent's list, so whether it is
// open is not known. An agent that runs, and counts, is owed itself.
func (t *threadTree) threadsOfAgents(thread *countedThread) []untoldThing {
	if thread.movedTo() != "" || thread.archived {
		return nil
	}
	var untold []untoldThing
	agents, _ := t.agentsFor(thread.id)
	for _, agent := range agents {
		opened := slices.ContainsFunc(t.agents, func(row statusRow) bool {
			return row.Instance == agent.Name && row.ForThread != nil && row.ForThread.OpensThread
		})
		if !opened || agent.Runs != nil && *agent.Runs && !t.leftOut[owedAgent] {
			continue
		}
		untold = append(untold, untoldThing{Kind: owedThread, Why: "whether the thread that " + agent.Name + " (" + stateWord(agent.State) + ") opened under this one is open is not known: only that agent sees it"})
	}
	return untold
}

func formatThreadsOwed(v any) string {
	answer := v.(threadsOwed)
	var text strings.Builder
	text.WriteString(map[string]string{nothingOwed: "Nothing is owed", somethingDue: "Something is owed", owedNotKnown: "It is not known whether anything is owed"}[answer.Answer])
	if len(answer.NotCounted) > 0 {
		var left []string
		for _, kind := range answer.NotCounted {
			there := 0
			for _, thread := range answer.Threads {
				if slices.ContainsFunc(thread.NotCounted, func(thing owedThing) bool { return thing.Kind == kind }) {
					there++
				}
			}
			left = append(left, fmt.Sprintf("%s (in %d %s)", kind, there, plural(there, "thread", "threads")))
		}
		text.WriteString("; not counted: " + strings.Join(left, ", "))
	}
	text.WriteString(".\n")
	for _, untold := range answer.NotKnown {
		fmt.Fprintf(&text, "  - not known: %s: %s\n", untold.Kind, termtext.Line(untold.Why))
	}
	if len(answer.Threads) == 0 && answer.Answer == nothingOwed {
		text.WriteString("There is no thread with the person that they did not archive.\n")
	}
	for _, thread := range answer.Threads {
		fmt.Fprintf(&text, "\n%s\n  Conversation ID: %s\n  Newest message: %s\n", cmp.Or(termtext.Line(strings.TrimSpace(thread.Title)), "(untitled)"), termtext.Line(thread.ConversationID), termtext.Line(threadActivityTime(thread.LastMessageAt)))
		if thread.Answer == nothingOwed {
			text.WriteString("  Nothing is owed.\n")
		}
		for _, owed := range thread.Owed {
			text.WriteString("  - owed: " + owed.saidOfAll() + "\n")
		}
		for _, owed := range thread.NotCounted {
			text.WriteString("  - not counted: " + owed.saidOfAll() + "\n")
		}
		for _, untold := range thread.NotKnown {
			fmt.Fprintf(&text, "  - not known: %s: %s\n", untold.Kind, termtext.Line(untold.Why))
		}
	}
	return text.String()
}

// saidOfAll is said, for a Task that was not read and a point with no name.
func (o owedThing) saidOfAll() string {
	switch {
	case o.Kind == owedTask && o.Name == "":
		return "the Task " + termtext.Line(o.ID) + ", whose state was not read"
	case o.Kind == owedPoint && o.Name == "":
		return "an open point"
	}
	return o.said()
}
