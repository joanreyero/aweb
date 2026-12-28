package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/awebai/aw/aweb/awid"
	"github.com/awebai/aw/aweb/internal/termtext"
	"github.com/spf13/cobra"
)

// `aweb thread pass` sends a message of the person on, whole and by code, to
// the place where it is answered (docs/mail-and-chat.md, "A message that is
// passed on"). Two mails say so: the carrier, whose signed act has the person's
// own signature over their words (awid.ThreadPass), and a quiet line in the
// thread where the person wrote, of the agent that they wrote to.

const (
	codePassNotThePersons  = "pass_not_the_persons"
	codePassNoWords        = "pass_no_words"
	codePassEncrypted      = "pass_encrypted"
	codePassSenderUnknown  = "pass_sender_unknown"
	codePassNeedsPlace     = "pass_needs_place"
	codePassToSelf         = "pass_to_self"
	codePassHereAlready    = "pass_here_already"
	codePassUseBack        = "pass_use_back"
	codePassNothingToBack  = "pass_nothing_to_give_back"
	codePassToPerson       = "pass_to_person"
	codePassNoPlace        = "pass_not_a_place"
	codePassAgentNotThere  = "pass_agent_not_running"
	codePassNotYourThread  = "pass_not_your_thread"
	codeAlreadyPassed      = "already_passed"
	codePassLineNotSent    = "pass_line_not_sent"
	codePassHalfSent       = "pass_half_sent"
	passedLinePrefix       = "passed: "
	passedKindThread       = "thread"
	passedKindAgent        = "agent"
	passMessageIDName      = "pass"
	passedLineMessageID    = "passed"
	returnedLineMessageID  = "returned"
	passedSubjectPrefix    = "Passed on: "
	passPlacesNamedBy      = "aweb coordinators holds and aweb coordinators warm name the agents that take one"
	passRunAgain           = "run the same command again: it sends nothing twice"
	passPlaceFlags         = "--to <agent>, --to-thread <conversation_id>, --new-thread or --back"
	passNewThreadFlagsText = "--title \"<title>\" --parent <conversation_id|none> --task <slug|none>"
)

// passedLine is the body of the quiet line that says where a message went: the
// receipt of the message (`state: read`), and where it is now, an agent that
// has it or the thread that it is answered in. The signed field names the
// message, as for each receipt (readReceipt).
func passedLine(to waitOn) string {
	return stateLinePrefix + "read\n" + passedLinePrefix + to.String()
}

// passedTo is where body, a mail whose line is a receipt, says that its message
// went, or false for a receipt that says no more. A thread is the one that has
// the message: the receipt's own thread, when it came back.
func passedTo(body string) (waitOn, bool) {
	_, more, ok := stateLineText(body)
	if !ok {
		return waitOn{}, false
	}
	second, _, _ := strings.Cut(more, "\n")
	value, ok := strings.CutPrefix(strings.TrimSpace(second), passedLinePrefix)
	if !ok {
		return waitOn{}, false
	}
	to, ok := parseWaitOn(value)
	return to, ok && (to.Kind == passedKindThread || to.Kind == passedKindAgent)
}

// passFlags are the places of `aweb thread pass`, at most one, and the agent's
// line.
type passFlags struct {
	to, toThread, note      string
	title, parent, taskSlug string
	newThread, back         bool
}

// check refuses flags that name no one place, and reads the ones of a new
// thread.
func (f *passFlags) check(changed func(string) bool) error {
	places := 0
	for _, given := range []bool{changed("to"), changed("to-thread"), f.newThread, f.back} {
		if given {
			places++
		}
	}
	if places > 1 {
		return usage("a message has one place: give one of %s", passPlaceFlags)
	}
	f.to, f.toThread, f.note = strings.TrimSpace(f.to), strings.TrimSpace(f.toThread), strings.TrimSpace(f.note)
	var err error
	switch {
	case changed("to") && f.to == "":
		return usage("give the agent: --to <agent>")
	case changed("to") && !waitOnForms[passedKindAgent].MatchString(f.to):
		return usage("--to is the name of an agent of your team, not %q", f.to)
	case changed("to-thread") && !conversationUUID.MatchString(f.toThread):
		return notConversationID(f.toThread)
	case f.back && f.note == "":
		return usage("say in one line why it goes back: --back --note \"<why>\"")
	case !f.newThread && (changed("title") || changed("parent") || changed("task")):
		return usage("--title, --parent and --task are for a new thread: --new-thread %s", passNewThreadFlagsText)
	case f.newThread:
		if f.title, err = threadTitleOf(f.title); err != nil {
			return err
		}
		if f.parent == "" || f.taskSlug == "" {
			return usage("say where the new thread belongs: --parent <conversation_id|none> and --task <slug|none>")
		}
		if f.parent, err = parentFlag(f.parent); err != nil {
			return err
		}
		if f.taskSlug, err = taskFlag(f.taskSlug); err != nil {
			return err
		}
	}
	if f.note == "" {
		return nil
	}
	if !awid.ValidPassNote(f.note) {
		return usage("--note is one line of plain text, at most %d characters", awid.MaxPassNoteRunes)
	}
	return checkMessageText(f.note)
}

func newThreadPassCommand() *cobra.Command {
	var f passFlags
	command := &cobra.Command{
		Use:   "pass <message-id> [--to <agent> | --to-thread <id> | --new-thread ... | --back] [--note \"<one line>\"]",
		Short: "Pass a message of the person on, whole, to the place where it is answered",
		Long: "Pass a message of the person on, whole, to the place where it is answered.\n\n" +
			"<message-id> is the person's message, or the mail that brought it to you. The words, with\n" +
			"their pictures, are sent as the person wrote them: copy nothing. Add at most one line of your\n" +
			"own, --note. The thread where the person wrote says where the message went.\n\n" +
			"  (no place)             to your own coordinator\n" +
			"  --to <agent>           to a coordinator, or to the lead whose work it is\n" +
			"  --to-thread <id>       into a thread of yours with the person: you answer it there\n" +
			"  --new-thread " + passNewThreadFlagsText + "\n" +
			"                         into a new thread with the person: you answer it there\n" +
			"  --back --note \"<why>\"  to the agent that passed it to you\n\n" +
			"A message has one place: a second one is refused, and the refusal names the first. The same\n" +
			"command again sends nothing twice.\n\n" +
			"When a message came back to you, answer it in its thread, or pass it to another place. When the\n" +
			"agent that you passed it to has ended, the message is yours again in the same way. --to-thread\n" +
			"with the thread where the person wrote it takes it back, and says so there; the stream bridge\n" +
			"does that for its agent when a message comes back.",
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) != 1 {
				return usage("give the person's message, or the mail that brought it to you: aweb thread pass <message-id>")
			}
			if !conversationUUID.MatchString(args[0]) {
				return usage("%q is not a message ID", args[0])
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := f.check(cmd.Flags().Changed); err != nil {
				return err
			}
			answer, err := passOn(cmd, args[0], f)
			if err != nil {
				return err
			}
			return printOutput(cmd, answer, formatPass)
		},
	}
	command.Flags().StringVar(&f.to, "to", "", "The agent that takes it: a coordinator or a lead")
	command.Flags().StringVar(&f.toThread, "to-thread", "", "A thread of yours with the person, in which you answer it")
	command.Flags().BoolVar(&f.newThread, "new-thread", false, "A new thread with the person, in which you answer it; it needs --title, --parent and --task")
	command.Flags().StringVar(&f.title, "title", "", "The new thread's title, one line of at most 60 characters")
	command.Flags().StringVar(&f.parent, "parent", "", "The conversation ID of the thread that the new one is under, or none")
	command.Flags().StringVar(&f.taskSlug, "task", "", "The slug of the new thread's Task, or none")
	command.Flags().BoolVar(&f.back, "back", false, "Back to the agent that passed it to you; it needs --note")
	command.Flags().StringVar(&f.note, "note", "", "One line of your own, before the person's words")
	return command
}

// passAnswer is the answer of `aweb thread pass`: the mail that carries the
// message, and where the message is now. For a message that is only said to be
// back in its thread (--to-thread with that thread) no mail carries it.
type passAnswer struct {
	MessageID      string `json:"message_id,omitempty"`
	ConversationID string `json:"conversation_id"`
	Result         string `json:"result,omitempty"`
	// Passed is the person's message, and To where it is now.
	Passed string `json:"passed"`
	To     waitOn `json:"to"`
	// LineIn is the thread that says so: the one where the person wrote, when
	// they wrote to this agent; else "".
	LineIn string `json:"line_in,omitempty"`
}

func formatPass(v any) string {
	answer := v.(passAnswer)
	said := fmt.Sprintf("Passed the person's message %s to %s", answer.Passed, termtext.Line(answer.To.String()))
	switch {
	case answer.MessageID == "":
		return fmt.Sprintf("The person's message %s is back in its thread %s: answer it there.\n", answer.Passed, answer.LineIn)
	case answer.Result == resultSentBefore:
		said = fmt.Sprintf("Sent before: the person's message %s is with %s already", answer.Passed, termtext.Line(answer.To.String()))
	}
	said += fmt.Sprintf(" (message_id=%s, conversation_id=%s).", termtext.Line(answer.MessageID), termtext.Line(answer.ConversationID))
	if answer.LineIn != "" {
		said += " The thread where they wrote it, " + answer.LineIn + ", says so."
	}
	if answer.To.Kind == passedKindThread {
		said += " Answer it in " + answer.To.String() + "."
	}
	return said + "\n"
}

// passedMail is a message of the person that an agent passes on: the message
// itself, as the person signed it, and the mail that the agent has it from.
type passedMail struct {
	// original is the person's message, and given the mail that the agent
	// gave: the same one, or the mail that carries it.
	original, given awid.InboxMessage
	// carried: given carries it, from the agent sender.
	carried bool
	sender  threadIdentity
	// mine: the person wrote it to this agent.
	mine bool
	// carrier is the mail of this agent that took the message to the place where
	// it is now, or nil: then this agent has it (follow).
	carrier *awid.InboxMessage
	// next is the ID that the ID of its next carrier comes from, and returned
	// that of the line which says in its thread that it is back, or "" for a
	// message that never left.
	next, returned string
}

// broughtBy is the message as row, a mail that carries it to this agent, brings
// it.
func (m passedMail) broughtBy(row awid.InboxMessage) passedMail {
	m.given, m.carried, m.sender = row, true, threadIdentity{row.FromDID, row.FromStableID}
	m.next, m.returned = row.MessageID, lineMessageID(row.MessageID, returnedLineMessageID)
	return m
}

// thread is where the person wrote the message.
func (m passedMail) thread() string { return m.original.ConversationID }

// passer is the agent that passes a message on.
type passer struct {
	c      messaging
	who    whoAnswer
	person string
	record *agentRecord
	// mailbox is the one that the command was given.
	mailbox mailSelection
}

func passOn(cmd *cobra.Command, messageID string, f passFlags) (passAnswer, error) {
	fail := func(err error) (passAnswer, error) { return passAnswer{}, err }
	ctx := commandContext(cmd)
	c, who, err := agentsPerson(ctx, cmd, personMail{act: &awid.ThreadAct{Act: awid.ThreadPass, Message: messageID}, what: "the message", parent: f.parent})
	if err != nil {
		return fail(err)
	}
	defer c.Close()
	p := passer{c: c, who: who, person: *who.HumanID, mailbox: mailSelectionOf(cmd)}
	if self := c.identity(); self.stableID == p.person || self.did == p.person {
		return fail(refuse(codeNotAnAgent, "aweb thread pass is for an agent: you are the person, and write where you want; nothing was sent"))
	}
	if p.record, err = agentRecordOf(c.Home); err != nil {
		return fail(err)
	}
	message, err := p.message(ctx, messageID)
	if err != nil {
		return fail(err)
	}
	if message, err = p.follow(ctx, message); err != nil {
		return fail(err)
	}
	if message.mine && f.toThread == message.thread() && message.carrier == nil && message.returned != "" {
		return p.takeBack(ctx, message)
	}
	place, err := p.place(message, f)
	if err != nil {
		return fail(err)
	}
	return p.pass(ctx, message, place, f)
}

// mailByID is the mail messageID, or nil when this agent has none of that ID.
func (p passer) mailByID(ctx context.Context, messageID string) (*awid.InboxMessage, error) {
	found, err := p.c.Message(ctx, messageID)
	var locked *awid.DecryptionError
	if errors.As(err, &locked) {
		return nil, passEncryptedRefusal(messageID)
	}
	if code, _ := awid.HTTPStatusCode(err); code == http.StatusNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read message %s: %w", messageID, err)
	}
	if len(found.Messages) == 0 {
		return nil, nil
	}
	return &found.Messages[0], nil
}

func passEncryptedRefusal(messageID string) error {
	return refuse(codePassEncrypted, "message %s is end-to-end encrypted: its words are for you alone, and the person's signature is not over the plain words, so it cannot be passed on. Answer it in its thread, and say there where the work goes on; nothing was sent", messageID)
}

// message is the message of the person that messageID names (messageIn).
func (p passer) message(ctx context.Context, messageID string) (passedMail, error) {
	row, err := p.mailByID(ctx, messageID)
	if err != nil {
		return passedMail{}, err
	}
	if row == nil {
		return passedMail{}, refuse("message_not_found", "you have no message %s. Give the ID of the person's message, or of the mail that brought it to you; nothing was sent", messageID)
	}
	return p.messageIn(ctx, row)
}

// messageIn is the message of the person that row is, or that it carries. It is
// refused when the person's own signature does not say that they wrote it.
func (p passer) messageIn(ctx context.Context, row *awid.InboxMessage) (passedMail, error) {
	fail := func(err error) (passedMail, error) { return passedMail{}, err }
	messageID := row.MessageID
	if awid.StoredRowEncrypted(row.ContentMode, row.MessageVersion, row.Encrypted) {
		return fail(passEncryptedRefusal(messageID))
	}
	self := p.c.identity()
	act := row.ThreadAct()
	carries := act != nil && act.Act == awid.ThreadPass
	if isMessageFrom(*row, self) {
		if carries {
			return fail(refuse(codeAlreadyPassed, "you sent message %s yourself, and it carries the person's message %s to its place already; nothing was sent", messageID, act.Message))
		}
		return fail(notThePersonsRefusal(messageID, "you wrote it"))
	}
	// The mail of an agent that ended reads as an identity mismatch. The words
	// that it carries have the person's own signature all the same.
	if !carries || row.VerificationStatus != awid.IdentityMismatch {
		if err := passSender(*row, messageID); err != nil {
			return fail(err)
		}
	}
	if !carries {
		if !isPersonSender(*row, p.person) {
			return fail(notThePersonsRefusal(messageID, "another one wrote it"))
		}
		if noWords(*row, act) {
			return fail(refuse(codePassNoWords, "message %s says no words of the person: it is a rename, a resolve or a check of the app; nothing was sent", messageID))
		}
		return passedMail{original: *row, given: *row, mine: true, next: row.MessageID}, nil
	}
	words := p.c.passedWords(ctx, act)
	switch words.ByPerson {
	case byPersonUnknown:
		return fail(&refusal{code: codePassSenderUnknown, exit: exitParentCheckUnavailable,
			message: "whether the person wrote the words that message " + messageID + " carries cannot be told now (" + words.Why + "); nothing was sent; run the command again"})
	case byPersonNo:
		return fail(notThePersonsRefusal(messageID, words.Why))
	}
	original := act.Passed()
	to := threadIdentity{original.ToDID, original.ToStableID}
	return passedMail{original: original.Mail(), mine: self.is(to)}.broughtBy(*row), nil
}

// follow finds who has message now, by the mails of this agent: the carrier
// that it sent, then the mail that gave the message back, or the end of the
// agent that got it. Each of these two makes it this agent's again, and the
// next carrier follows. So each ID that ever named the message to this agent,
// the person's own first, says the same newest place.
func (p passer) follow(ctx context.Context, message passedMail) (passedMail, error) {
	var err error
	message.carrier, err = p.carrierOf(ctx, message)
	for err == nil && message.carrier != nil && p.placeOf(*message.carrier).Kind == passedKindAgent {
		var next passedMail
		back, err := p.givenBack(ctx, message)
		switch {
		case err != nil:
			return message, err
		case back != nil:
			next = message.broughtBy(*back)
			next.carrier, err = p.carrierOf(ctx, next)
		default:
			var again bool
			if next, again, err = p.withoutHolder(ctx, message); err == nil && !again {
				return message, nil
			}
		}
		if err != nil {
			return message, err
		}
		message = next
	}
	return message, err
}

// withoutHolder is message as this agent has it again without a mail of the
// agent that got it, and whether it has: that agent ended. What this agent did
// with the message since says so first, and holds also when that agent is a
// member of the team again: the next carrier, or the line that took it back.
func (p passer) withoutHolder(ctx context.Context, message passedMail) (passedMail, bool, error) {
	got := *message.carrier
	message.next = lineMessageID(got.MessageID, returnedLineMessageID)
	message.returned = message.next
	var err error
	if message.carrier, err = p.carrierOf(ctx, message); err != nil || message.carrier != nil {
		return message, true, err
	}
	if message.mine {
		line, err := p.mailByID(ctx, message.returned)
		if err != nil || line != nil && isMessageFrom(*line, p.c.identity()) {
			return message, true, err
		}
	}
	ended, err := p.ended(ctx, got)
	return message, ended, err
}

// carrierOf is this agent's own mail that took message on from where it has it,
// or nil when there is none.
func (p passer) carrierOf(ctx context.Context, message passedMail) (*awid.InboxMessage, error) {
	id := lineMessageID(message.next, passMessageIDName)
	row, err := p.mailByID(ctx, id)
	if err != nil || row == nil {
		return nil, err
	}
	if act := row.ThreadAct(); act != nil && act.Act == awid.ThreadPass && act.Message == message.original.MessageID && isMessageFrom(*row, p.c.identity()) {
		return row, nil
	}
	return nil, refuse(messageIDConflictCode, "message %s cannot be passed on: another mail, which is not yours, has the ID %s that the pass would have. Answer the message where it is, and say there where the work goes on; nothing was sent", message.original.MessageID, id)
}

// givenBack is the mail with which the agent that got message by its carrier
// gave it back, or nil. It counts by the key that signed it, also when that
// agent ended since.
func (p passer) givenBack(ctx context.Context, message passedMail) (*awid.InboxMessage, error) {
	rows, _, err := readThread(ctx, p.c, message.carrier.ConversationID, nil)
	if err != nil {
		return nil, fmt.Errorf("read the thread in which the message went to %s: %w; nothing was sent", message.carrier.ToAlias, err)
	}
	return givenBackIn(rows, *message.carrier, message.original.MessageID), nil
}

func givenBackIn(rows []awid.InboxMessage, carrier awid.InboxMessage, message string) *awid.InboxMessage {
	got, after := threadIdentity{carrier.ToDID, carrier.ToStableID}, false
	for i, row := range rows {
		if row.MessageID == carrier.MessageID {
			after = true
			continue
		}
		act := row.ThreadAct()
		if after && act != nil && act.Act == awid.ThreadPass && act.Back && act.Message == message &&
			row.VerificationStatus != awid.Failed && isMessageFrom(row, got) && act.Passed() != nil {
			return &rows[i]
		}
	}
	return nil
}

// ended tells whether the agent that got carrier is no member of the team any
// more: awid.Client.TeamMemberByDID, the client's one read for that, on whatever
// machine the agent was. One that only stopped still is a member: it has the
// message, and can be started again.
func (p passer) ended(ctx context.Context, carrier awid.InboxMessage) (bool, error) {
	_, member, err := p.c.Client.Client.TeamMemberByDID(ctx, cmp.Or(carrier.ToStableID, carrier.ToDID))
	if err != nil {
		return false, &refusal{code: codeAgentsCheckUnavailable, exit: exitParentCheckUnavailable,
			message: "whether " + carrier.ToAlias + ", which has the message, has ended could not be read now (" + oneLineError(err) + "); nothing was sent; run the command again"}
	}
	return !member, nil
}

// notThePersonsRefusal refuses a mail with no words of the person, and says
// why it has none.
func notThePersonsRefusal(messageID, why string) error {
	return refuse(codePassNotThePersons, "message %s is not the person's (%s), and only the person's own words are passed on. Give the ID of their message, or of the mail that brought it to you. To write to an agent yourself: aweb mail send --to <agent>; nothing was sent", messageID, why)
}

// passSender refuses a mail whose sender is not proved: for now, or for good.
func passSender(row awid.InboxMessage, messageID string) error {
	switch row.VerificationStatus {
	case awid.Verified, awid.VerifiedCustodial:
		return nil
	case awid.VerificationStale:
		return &refusal{code: codePassSenderUnknown, exit: exitParentCheckUnavailable,
			message: "who wrote message " + messageID + " cannot be checked now; nothing was sent; run the command again"}
	}
	return notThePersonsRefusal(messageID, "who wrote it is not proved: "+string(row.VerificationStatus))
}

// noWords reports whether row, a mail of the person with the act act, is one
// that says no word of theirs (personSideOf).
func noWords(row awid.InboxMessage, act *awid.SignedThreadAct) bool {
	if act != nil {
		return act.Act == awid.ThreadResolve || act.Act == awid.ThreadReopen
	}
	return isPersonRename(row.Body) || firstLine(row.Body) == checkMail
}

// passPlace is where a message goes: to an agent, into a thread of the agent
// with the person, or into a new one (thread and agent are then "").
type passPlace struct {
	agent, thread string
	// own: agent is the coordinator that the agent's record names, and not one
	// that it gave. back: agent has no name here, it is the carrier's sender.
	own, back bool
}

// place is the place that f gives message.
func (p passer) place(message passedMail, f passFlags) (passPlace, error) {
	fail := func(err error) (passPlace, error) { return passPlace{}, err }
	switch {
	case f.newThread:
		return passPlace{}, nil
	case f.toThread != "":
		if f.toThread == message.given.ConversationID && message.carrier == nil {
			return fail(refuse(codePassHereAlready, "message %s is in thread %s already: answer it there; nothing was sent", message.given.MessageID, f.toThread))
		}
		return passPlace{thread: f.toThread}, nil
	case f.back:
		if !message.carried {
			return fail(refuse(codePassNothingToBack, "the person wrote message %s to you, so there is no agent to give it back to. Answer it, or pass it on: %s; nothing was sent", message.given.MessageID, passPlaceFlags))
		}
		return passPlace{back: true}, nil
	case f.to != "":
		if p.record != nil && f.to == p.record.Instance {
			return fail(refuse(codePassToSelf, "%s is you: answer the message, or put it in a thread of yours with --to-thread or --new-thread; nothing was sent", f.to))
		}
		return passPlace{agent: f.to}, nil
	}
	own := p.record.ownCoordinator()
	if p.record != nil && p.record.TopLevelThreads != nil && *p.record.TopLevelThreads {
		return fail(refuse(codePassNeedsPlace, "you are a coordinator, so the message needs its place from you: %s; %s; nothing was sent", passPlaceFlags, passPlacesNamedBy))
	}
	if own == "" {
		return fail(refuse(codePassNeedsPlace, "you have no coordinator of your own: no agent started you, and you work under none. Give the message its place: %s; %s; nothing was sent", passPlaceFlags, passPlacesNamedBy))
	}
	return passPlace{agent: own, own: true}, nil
}

// pass sends the message to its place, and then the line that says so in the
// thread where the person wrote to this agent. Both have an ID that comes from
// the message's: a message has one place, and the same command again sends
// nothing twice.
func (p passer) pass(ctx context.Context, message passedMail, place passPlace, f passFlags) (passAnswer, error) {
	fail := func(err error) (passAnswer, error) { return passAnswer{}, err }
	carrierID := lineMessageID(message.next, passMessageIDName)
	answer := passAnswer{Passed: message.original.MessageID}
	if stored := message.carrier; stored != nil {
		answer.To = p.placeOf(*stored)
		if !place.is(*stored, answer.To, message, f) {
			return fail(alreadyPassed(message, answer.To))
		}
		answer.MessageID, answer.ConversationID, answer.Result = stored.MessageID, stored.ConversationID, resultSentBefore
		if f.newThread {
			if err := p.completeLines(ctx, *stored, f); err != nil {
				return fail(err)
			}
		}
	}
	title := message.given.Subject
	var first personThread
	var line *awid.SendMessageRequest
	if message.mine {
		// The thread takes the line, or nothing is sent.
		var err error
		if first, line, err = p.firstThread(ctx, message); err != nil {
			return fail(err)
		}
		title = threadTitle(first.rows, threadLines(p.person, first.state.partyPair(), p.c.identity()))
	}
	if message.carrier == nil {
		act, body, err := awid.PassOf(message.original, awid.PassSays{Note: f.note, Asked: askedOf(message, first.rows, p.c.identity()), Back: f.back})
		if err != nil {
			return fail(refuse(codePassNotThePersons, "message %s cannot be passed on: %v; nothing was sent", message.given.MessageID, err))
		}
		switch {
		case place.agent != "":
			answer, err = p.toAgent(ctx, message, place, passedSubject(title), act, body, carrierID)
		case place.back:
			answer, err = p.toSender(ctx, message, act, body, carrierID)
		default:
			answer, err = p.toThread(ctx, message, place, f, act, body, carrierID)
		}
		if err != nil {
			return fail(err)
		}
	}
	if message.mine {
		if err := p.sayWhere(ctx, line, message, answer.To, lineMessageID(carrierID, passedLineMessageID)); err != nil {
			return fail(&refusal{code: codePassLineNotSent, exit: exitParentCheckUnavailable, fields: map[string]any{"to": answer.To, "message_id": answer.MessageID, "conversation_id": answer.ConversationID},
				message: fmt.Sprintf("the message went to %s (message %s), but the line that says so in thread %s did not (%s); %s", answer.To, answer.MessageID, message.thread(), passStopped(err), passRunAgain)})
		}
		answer.LineIn = message.thread()
	}
	return answer, nil
}

// completeLines sends the lines of the new thread that carrier opened, its
// parent and its Task, which are not there: the command stopped before them.
// They go into that thread, also when f names another parent now.
func (p passer) completeLines(ctx context.Context, carrier awid.InboxMessage, f passFlags) error {
	for _, line := range threadLinesOf(f.parent, f.taskSlug, carrier.MessageID, true) {
		row, err := p.mailByID(ctx, line.messageID)
		if err != nil {
			return err
		}
		if row != nil {
			continue
		}
		if line.name == "parent" {
			if err := checkThreadParent(ctx, p.c, carrier.ConversationID, f.parent); err != nil {
				return err
			}
		}
		req, err := threadMail(carrier.ConversationID, []awid.InboxMessage{carrier}, nil, line.body)
		if err != nil {
			return err
		}
		chooseMessageID(req, line.messageID)
		if _, err := p.c.SendMessageByIdentity(ctx, req); err != nil {
			return &refusal{code: codePassHalfSent, exit: exitParentCheckUnavailable, fields: map[string]any{"conversation_id": carrier.ConversationID},
				message: fmt.Sprintf("the message is in thread %s; not sent, or not known to be sent: the %s line (%s); %s", carrier.ConversationID, line.name, passStopped(err), passRunAgain)}
		}
	}
	return nil
}

// alreadyPassed refuses a second place for message, which is at to, and says who
// can change that.
func alreadyPassed(message passedMail, to waitOn) error {
	stored, more := message.carrier, "Answer it there"
	if to.Kind == passedKindAgent {
		more = fmt.Sprintf("%s has it, and has not ended, so only %s can give it back: aweb thread pass %s --back --note \"<why>\"", to.ID, to.ID, stored.MessageID)
	}
	r := refuse(codeAlreadyPassed, "the person's message %s has its place already: %s (message %s). A message has one place. %s; nothing was sent", message.original.MessageID, to, stored.MessageID, more)
	r.fields = map[string]any{"to": to, "message_id": stored.MessageID, "conversation_id": stored.ConversationID}
	return r
}

// askedOf is the question that message answers, or "": self's own one in rows,
// the thread where the person wrote the message, or else what the agent that
// passed the message said of it.
func askedOf(message passedMail, rows []awid.InboxMessage, self threadIdentity) string {
	act := message.original.ThreadAct()
	if act == nil || act.Act != awid.ThreadAnswer {
		return ""
	}
	for _, row := range rows {
		if row.MessageID == act.Question && isMessageFrom(row, self) {
			return awid.PassAsked(row.Body)
		}
	}
	if passed := message.given.ThreadAct(); passed != nil {
		return passed.Asked
	}
	return ""
}

// placeOf is where carrier, a mail of this agent that carries a message, took
// it: the thread, when that is with the person, or the agent.
func (p passer) placeOf(carrier awid.InboxMessage) waitOn {
	if isPersonRecipient(carrier, p.person) {
		return waitOn{Kind: passedKindThread, ID: carrier.ConversationID}
	}
	return waitOn{Kind: passedKindAgent, ID: carrier.ToAlias}
}

// is tells whether place is the one that carrier took message to.
func (place passPlace) is(carrier awid.InboxMessage, to waitOn, message passedMail, f passFlags) bool {
	switch {
	case place.back:
		return carrier.ConversationID == message.given.ConversationID
	case place.agent != "":
		return to == waitOn{Kind: passedKindAgent, ID: place.agent} && carrier.ConversationID != message.given.ConversationID
	case place.thread != "":
		return to == waitOn{Kind: passedKindThread, ID: place.thread}
	}
	return to.Kind == passedKindThread && replySubject("", carrier.Subject) == replySubject("", f.title)
}

// firstThread is the thread where the person wrote message, and the mail that
// the line about it is there, with no body yet.
func (p passer) firstThread(ctx context.Context, message passedMail) (personThread, *awid.SendMessageRequest, error) {
	thread, err := readPersonThread(ctx, p.c, p.person, message.thread())
	if err != nil {
		return thread, nil, fmt.Errorf("read the thread where the person wrote the message: %w; nothing was sent", err)
	}
	line, err := threadMail(message.thread(), thread.rows, nil, "")
	return thread, line, err
}

// passedSubject is the title of the thread between two agents in which one
// passes a message of the person to the other: title is the one of the thread
// that it comes from.
func passedSubject(title string) string {
	title = strings.TrimSpace(title)
	if len(title) >= 3 && strings.EqualFold(title[:3], "re:") {
		title = strings.TrimSpace(title[3:])
	}
	title = strings.TrimPrefix(title, passedSubjectPrefix)
	if title == "" {
		title = "a message of the person"
	}
	return passedSubjectPrefix + title
}

// passStopped is what stopped a pass of which a mail went, in one line, with
// nothing of an error that says that nothing was sent (halfSentCause).
func passStopped(err error) string { return oneLineError(errors.New(halfSentCause(err))) }

// passSendError is err, of a send of a pass, as the command reports it. What
// did not go, or may not have gone, goes by the same command again, since each
// of its mails has the same ID then. The errors of other mails name a mail by
// hand for it, which would lose the person's signature.
func passSendError(err error) error {
	var half *halfSentError
	if errors.As(err, &half) {
		return &refusal{code: codePassHalfSent, exit: exitParentCheckUnavailable, fields: map[string]any{"conversation_id": half.conversationID},
			message: fmt.Sprintf("%s; not sent, or not known to be sent: %s (%s); %s", firstNonEmpty(half.went, "thread "+half.conversationID), half.what(), passStopped(half.err), passRunAgain)}
	}
	err = chosenSendError(err)
	var told *refusal
	if errors.As(err, &told) && told.code == unknownOutcomeCode {
		return &refusal{code: told.code, exit: told.exit, outcome: told.outcome, message: "whether the message was passed on cannot be told now; " + passRunAgain}
	}
	return err
}

// toAgent sends the message to an agent, in a new thread between the two.
func (p passer) toAgent(ctx context.Context, message passedMail, place passPlace, subject string, act *awid.ThreadAct, body, messageID string) (passAnswer, error) {
	fail := func(err error) (passAnswer, error) { return passAnswer{}, err }
	req := &awid.SendMessageRequest{Subject: subject, Body: body, ThreadAct: act}
	chooseMessageID(req, messageID)
	if err := startNewThread(req); err != nil {
		return fail(err)
	}
	kind, _, err := nameMailRecipient(ctx, p.c, req, "alias", place.agent, true, false)
	if err != nil {
		return fail(err)
	}
	to := threadIdentity{req.ToDID, req.ToStableID}
	if req.ConfirmedRecipient != nil {
		to = threadIdentity{req.ConfirmedRecipient.DID, req.ConfirmedRecipient.StableID}
	}
	switch {
	case to.is(p.c.identity()):
		return fail(refuse(codePassToSelf, "%s is you: answer the message, or put it in a thread of yours with --to-thread or --new-thread; nothing was sent", place.agent))
	case to.stableID == p.person:
		return fail(refuse(codePassToPerson, "%s is the person who wrote the message. To answer it in another thread with them: --to-thread <conversation_id>, or --new-thread %s; nothing was sent", place.agent, passNewThreadFlagsText))
	case message.mine && message.carried && to.is(message.sender):
		return fail(refuse(codePassUseBack, "%s gave this message back to you: it is in thread %s, where the person wrote it. Answer it there, or pass it to another place. To send it to %s again, say why in one line: --back --note \"<why>\"; nothing was sent", place.agent, message.thread(), place.agent))
	case message.carried && to.is(message.sender):
		return fail(refuse(codePassUseBack, "%s passed this message to you. To give it back, say why in one line: --back --note \"<why>\"; nothing was sent", place.agent))
	}
	takers, err := readPassTakers(ctx, p.record)
	if err != nil {
		return fail(err)
	}
	if err := takers.check(place.agent, place.own); err != nil {
		return fail(err)
	}
	send := p.c.SendMessageByIdentity
	if kind == "alias" {
		send = p.c.SendMessage
	}
	resp, err := send(ctx, req)
	if err != nil {
		return fail(networkError(passSendError(err), place.agent))
	}
	if err := newThreadAnswered(req, resp); err != nil {
		return fail(err)
	}
	return p.carried(message, resp, waitOn{Kind: passedKindAgent, ID: place.agent}), nil
}

// toSender gives the message back to the agent that passed it, in the thread
// between the two.
func (p passer) toSender(ctx context.Context, message passedMail, act *awid.ThreadAct, body, messageID string) (passAnswer, error) {
	req, err := threadMail(message.given.ConversationID, []awid.InboxMessage{message.given}, act, body)
	if err != nil {
		return passAnswer{}, err
	}
	chooseMessageID(req, messageID)
	resp, err := p.c.SendMessageByIdentity(ctx, req)
	if err != nil {
		return passAnswer{}, networkError(passSendError(err), message.given.FromAlias)
	}
	return p.carried(message, resp, waitOn{Kind: passedKindAgent, ID: message.given.FromAlias}), nil
}

// toThread puts the message into a thread of the agent with the person, one
// that exists or a new one.
func (p passer) toThread(ctx context.Context, message passedMail, place passPlace, f passFlags, act *awid.ThreadAct, body, messageID string) (passAnswer, error) {
	mail := personMail{act: act, what: "the message", after: body, messageID: messageID, conversationID: place.thread,
		subject: f.title, parent: f.parent, task: f.taskSlug,
		check: func(ctx context.Context, thread personThread) error {
			if !personInThread(thread.rows, thread.person) {
				return refuse(codePassNotYourThread, "thread %s is not with the person, so they would not see the answer there. To pass the message to an agent: --to <agent>; nothing was sent", thread.conversationID)
			}
			return thread.checkTakesMessage(ctx)
		}}
	sent, err := mail.send(ctx, p.c, p.who, p.mailbox)
	if code, _ := awid.HTTPStatusCode(err); place.thread != "" && code == http.StatusNotFound {
		return passAnswer{}, refuse(codePassNotYourThread, "you are not in thread %s. Pass the message to the agent whose thread it is: --to <agent>; nothing was sent", place.thread)
	}
	if err != nil {
		return passAnswer{}, passSendError(err)
	}
	return p.carried(message, &awid.SendMessageResponse{MessageID: sent.MessageID, ConversationID: sent.ConversationID, Result: sent.Result},
		waitOn{Kind: passedKindThread, ID: sent.ConversationID}), nil
}

func (p passer) carried(message passedMail, resp *awid.SendMessageResponse, to waitOn) passAnswer {
	return passAnswer{MessageID: resp.MessageID, ConversationID: resp.ConversationID, Result: resp.Result, Passed: message.original.MessageID, To: to}
}

// takeBack says, in the thread where the person wrote the message, that it is
// back there: it is owed there again until this agent answers it. The agent
// that had it gave it back, or ended.
func (p passer) takeBack(ctx context.Context, message passedMail) (passAnswer, error) {
	here := waitOn{Kind: passedKindThread, ID: message.thread()}
	thread, line, err := p.firstThread(ctx, message)
	if err != nil {
		return passAnswer{}, err
	}
	if !inThread(thread.rows, message.returned) {
		if err := thread.checkTakesMessage(ctx); err != nil {
			return passAnswer{}, err
		}
		if err := p.sayWhere(ctx, line, message, here, message.returned); err != nil {
			return passAnswer{}, err
		}
	}
	return passAnswer{ConversationID: here.ID, Passed: message.original.MessageID, To: here, LineIn: here.ID}, nil
}

// sayWhere sends line, the mail of the thread where the person wrote message
// (firstThread), as the quiet line that says where the message is.
func (p passer) sayWhere(ctx context.Context, line *awid.SendMessageRequest, message passedMail, to waitOn, messageID string) error {
	line.Body = passedLine(to)
	if line.ThreadLine = readReceipt(line.Body, message.original.MessageID); line.ThreadLine == nil {
		return fmt.Errorf("no line can say that the message is at %s", to)
	}
	chooseMessageID(line, messageID)
	_, err := p.c.SendMessageByIdentity(ctx, line)
	return chosenSendError(err)
}

// passTakers says which agents take a message of the person: a coordinator, or
// a lead. Their souls say it (`threads.topLevel` in soul.yaml, and the
// warm-coordinator of the team in aweb-org.yaml).
type passTakers struct {
	rows []statusRow
	// soul is that of the warm coordinators that the agent's team has for it,
	// or "".
	soul string
	// told: something in the organisation says who coordinates.
	told bool
}

// readPassTakers reads them for the agent of record. An agent of no
// organisation knows none: nothing is then refused.
func readPassTakers(ctx context.Context, record *agentRecord) (passTakers, error) {
	folder := record.folder()
	if folder == "" {
		return passTakers{}, nil
	}
	unknown := func(err error) (passTakers, error) {
		return passTakers{}, &refusal{code: codeAgentsCheckUnavailable, exit: exitParentCheckUnavailable,
			message: "which agents take a message of the person could not be read now (" + oneLineError(err) + "); nothing was sent; run the command again"}
	}
	definition, err := organisationOf(ctx, folder)
	if err != nil {
		return unknown(err)
	}
	takers := passTakers{}
	if definition != nil {
		ch, err := (&coordinator{record: record, team: strings.TrimSpace(record.DefaultTeam.Label), folder: folder}).channelIn(definition)
		if err != nil {
			return unknown(err)
		}
		takers.soul = ch.soul
	}
	if takers.rows, err = agentsNow(ctx, folder); err != nil {
		return unknown(err)
	}
	takers.told = takers.soul != "" || slices.ContainsFunc(takers.rows, func(row statusRow) bool { return row.TopLevelThreads != nil })
	return takers, nil
}

// takes tells whether the agent of row is a coordinator or a lead. A lead is
// known by a soul that says that it holds no top-level thread; so is an agent
// that leads nothing and says the same. A coordinator holds
// them, and is of the soul that the team keeps warm, where it names one: another
// soul that holds them works for no team's threads.
func (t passTakers) takes(row statusRow) bool {
	switch {
	case !t.told:
		return true
	case row.TopLevelThreads != nil && !*row.TopLevelThreads:
		return true
	case t.soul != "":
		return isNameOf(row.Agent, t.soul)
	}
	return row.TopLevelThreads != nil
}

// check refuses the agent name when it takes no message of the person, or does
// not run. own: it is the agent's own coordinator. An agent that this machine
// does not know may run on another one: only the own coordinator, which started
// this agent here, must be known.
func (t passTakers) check(name string, own bool) error {
	whose := name
	if own {
		whose = "your coordinator, " + name + ","
	}
	i := slices.IndexFunc(t.rows, func(row statusRow) bool { return row.Instance == name })
	if i < 0 {
		if own && t.told {
			return refuse(codePassAgentNotThere, "%s is no agent any more. Pass the message to one that runs: --to <agent>; %s; nothing was sent", whose, passPlacesNamedBy)
		}
		return nil
	}
	row := t.rows[i]
	if !t.takes(row) {
		return refuse(codePassNoPlace, "%s is no coordinator and no lead, so a message of the person has no place there. Pass it to one that is: --to <agent>; %s; nothing was sent", whose, passPlacesNamedBy)
	}
	if state := liveStateSaid(row); row.retiring() || state != nil && (*state == liveStateStopped || *state == liveStateFailed) {
		return refuse(codePassAgentNotThere, "%s does not run now, so the message would wait there with nobody. Pass it to one that runs: --to <agent>; %s; nothing was sent", whose, passPlacesNamedBy)
	}
	return nil
}
