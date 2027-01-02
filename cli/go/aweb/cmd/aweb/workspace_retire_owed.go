package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/awebai/aw/aweb/awid"
	"github.com/awebai/aw/aweb/internal/termtext"
	"github.com/spf13/cobra"
)

// workspace delete --retire-member --only-if-nothing-owed: the retirement of an
// agent that stopped, and only when nothing is owed in its threads with its
// person (readThreadsOwed). The read is the last thing before the delete, so
// that a message which came while the agent was stopped keeps it. What comes
// between the read and the delete is found after the end, by one last look with
// the agent's own key: the service takes no mail for it any more then, and its
// key still reads what it has.
//
// Only the service could close that gap whole, with the condition in its own
// delete.

// exitRetiredUnread is the exit code of a retirement that is done, where the
// last look found a message of the person or could not be made.
const exitRetiredUnread = 12

// The codes of the two refusals with exitThreadsOwed and exitThreadsNotKnown.
const (
	retireOwed         = "something_owed"
	retireOwedNotKnown = "owed_not_known"
)

const (
	// owedWithin is the longest that a read of what is owed takes, where
	// nobody says another.
	owedWithin = 30 * time.Second
	// lastLookWithin is the longest that the last look takes.
	lastLookWithin = 15 * time.Second
)

// Of the unread mail of an agent at most unreadPages pages of unreadPageSize are
// read: one with more is not known. The service gives at most unreadPageSize in
// a page.
const (
	unreadPageSize = 200
	unreadPages    = 20
)

// retireCondition is --only-if-nothing-owed: the kinds that its read leaves out,
// and the client that reads.
type retireCondition struct {
	not  []string
	open func(ctx context.Context) (messaging, error)
}

func (c *retireCondition) flags() []string {
	flags := []string{"--only-if-nothing-owed"}
	for _, kind := range c.not {
		flags = append(flags, "--not", kind)
	}
	return flags
}

// retireConditionOf is the condition that the flags of cmd give, or nil for
// none. An open question to the person cannot be left out: an agent that waits
// for their answer is never retired by this flag.
func retireConditionOf(cmd *cobra.Command, only bool, not []string) (*retireCondition, error) {
	if !only {
		if len(not) > 0 {
			return nil, usage("--not belongs to --only-if-nothing-owed")
		}
		return nil, nil
	}
	if err := checkOwedKinds(not); err != nil {
		return nil, err
	}
	if slices.Contains(not, owedQuestion) {
		return nil, usage("--not question is not taken with --only-if-nothing-owed: an agent with an open question to the person is not retired by this flag")
	}
	return &retireCondition{not: not, open: func(ctx context.Context) (messaging, error) {
		return newMessagingClient(ctx, cmd, keysForReading)
	}}, nil
}

// checkOwedKinds refuses a --not that is no kind of what is owed.
func checkOwedKinds(not []string) error {
	for _, kind := range not {
		if !slices.Contains(owedKinds, kind) {
			return usage("--not %q is no kind of what is owed. The kinds: %s", kind, strings.Join(owedKinds, ", "))
		}
	}
	return nil
}

// lastLook is what the last look found.
type lastLook struct {
	Made bool `json:"made"`
	// Why says why it could not be made.
	Why      string        `json:"why,omitempty"`
	Messages []lateMessage `json:"messages"`
}

// lateMessage is a message of the person that nobody reads any more. Its words
// are not here: the person has them, and this answer is for a log.
type lateMessage struct {
	ConversationID string `json:"conversation_id"`
	Title          string `json:"title"`
	MessageID      string `json:"message_id"`
	CreatedAt      string `json:"created_at"`
}

// lookFacts is what the last look needs from before the end. The receipt keeps
// it, so that a retirement that goes on can make the look too.
type lookFacts struct {
	PersonID string `json:"person_id"`
	// Unread are the person's unread messages before the end, which the read
	// saw and found not owed (their thread is archived).
	Unread []string `json:"unread,omitempty"`
	// Titles are the titles of the threads by their conversation IDs: a mail
	// has none of its own.
	Titles map[string]string `json:"titles,omitempty"`
}

// stillMember reports whether the service still takes this agent for a member,
// for a retirement whose earlier run may have sent the delete. Its refusal (403)
// is that of a member whose workspace was deleted, or whose certificate was
// revoked; the service then takes nothing of it but the same delete again. Every
// other failure says nothing of it: the person's message may wait behind it.
func (r *retirement) stillMember() (bool, error) {
	ctx, cancel := context.WithTimeout(r.ctx, owedWithin)
	defer cancel()
	_, err := r.reader.Client.Client.Inbox(ctx, awid.InboxParams{UnreadOnly: true, Limit: 1, KeepUndecryptable: true})
	var refused *awid.APIError
	if errors.As(err, &refused) && refused.StatusCode == http.StatusForbidden && refused.CfMitigated == "" {
		return false, nil
	}
	return err == nil, err
}

// sayUntouched adds to the failure err of a retirement with the condition that
// nothing was ended, where that is certain.
func (r *retirement) sayUntouched(err error) error {
	var ref *refusal
	if r.condition == nil || !r.untouched || !errors.As(err, &ref) {
		return err
	}
	rel := r.release
	if said, ok := ref.release.(*retireRelease); ok {
		rel = *said
	}
	rel.NothingEnded = true
	ref.release = &rel
	if ref.fields["release"] != nil {
		ref.fields["release"] = &rel
	}
	return err
}

// nothingOwed reads what is owed, and refuses the retirement unless it is
// nothing. Nothing may come between it and the delete.
func (r *retirement) nothingOwed() (*lookFacts, error) {
	// The person's unread messages are read first: what comes after this read
	// is seen by the next one, or is new to the last look.
	ctx, cancel := context.WithTimeout(r.ctx, owedWithin)
	defer cancel()
	facts := &lookFacts{PersonID: r.reader.threadPersonID(ctx)}
	unread, err := unreadOfPerson(ctx, r.reader.Client.Client, facts.PersonID)
	for _, message := range unread {
		facts.Unread = append(facts.Unread, message.MessageID)
	}
	var answer threadsOwed
	if err != nil {
		answer = newThreadsOwed(r.condition.not)
		answer.NotKnown = append(answer.NotKnown, untoldThing{Kind: owedMessage, Why: "the unread mail could not be read: " + untoldWhy(err)})
		answer = answer.ended(ctx)
	} else {
		answer = readThreadsOwed(ctx, r.reader, r.condition.not)
	}
	switch {
	case answer.Answer == nothingOwed:
		facts.Titles = map[string]string{}
		for _, thread := range answer.Threads {
			facts.Titles[thread.ConversationID] = thread.Title
		}
		return facts, nil
	case answer.Answer == somethingDue:
		return nil, r.notNow(exitThreadsOwed, retireOwed, answer, "nothing was ended: something is owed in the threads with the person")
	}
	return nil, r.notNow(exitThreadsNotKnown, retireOwedNotKnown, answer, "nothing was ended: what is owed in the threads with the person is not known")
}

// cannotReadOwed is the refusal of a retirement whose read could not begin.
func (r *retirement) cannotReadOwed(err error) error {
	answer := newThreadsOwed(r.condition.not)
	answer.Answer = owedNotKnown
	answer.NotKnown = append(answer.NotKnown, untoldThing{Kind: unknownList, Why: untoldWhy(err)})
	return r.notNow(exitThreadsNotKnown, retireOwedNotKnown, answer, "nothing was ended: what is owed in the threads with the person could not be read")
}

// notNow is the refusal of a retirement that ended nothing for what is owed.
func (r *retirement) notNow(exit int, code string, answer threadsOwed, message string) error {
	ref := refuse(code, "%s", message)
	ref.exit = exit
	rel := r.release
	rel.Outcome, rel.Code = "refused", code
	ref.release, ref.fields = &rel, map[string]any{"release": &rel, "owed": answer}
	return ref
}

// unreadOfPerson is the unread mail of the person that says something to the
// agent, newest first as the service gives it. It marks nothing read.
func unreadOfPerson(ctx context.Context, c *awid.Client, person string) ([]lateMessage, error) {
	if person == "" {
		return nil, errors.New("no person is known that this agent answers to")
	}
	var found []lateMessage
	for page, cursor := 0, ""; page < unreadPages; page++ {
		read, err := c.Inbox(ctx, awid.InboxParams{UnreadOnly: true, Limit: unreadPageSize, Cursor: cursor, KeepUndecryptable: true})
		if err != nil {
			return nil, err
		}
		for _, row := range read.Messages {
			if namesPersonSender(row, person) && !isPersonArchive(row) && !saysNoWord(row) {
				found = append(found, lateMessage{ConversationID: row.ConversationID, Title: row.Subject, MessageID: row.MessageID, CreatedAt: row.CreatedAt})
			}
		}
		if cursor = strings.TrimSpace(read.NextCursor); cursor == "" {
			return found, nil
		}
	}
	return nil, fmt.Errorf("more than %d messages are unread", unreadPages*unreadPageSize)
}

// isPersonArchive reports whether row is the person's own end of the thread.
func isPersonArchive(row awid.InboxMessage) bool {
	act := row.ThreadAct()
	return act != nil && act.Act == awid.ThreadResolve
}

// look is the last look: the person's messages that came after facts, read with
// the agent's key alone, as its membership has ended.
func (r *retirement) look(facts *lookFacts) *lastLook {
	ctx, cancel := context.WithTimeout(r.ctx, lastLookWithin)
	defer cancel()
	not := func(err error) *lastLook { return &lastLook{Why: untoldWhy(err), Messages: []lateMessage{}} }
	signed, err := r.loadMember()
	if err != nil {
		return not(err)
	}
	if r.keyGone {
		return not(errors.New("this agent's key is gone"))
	}
	if facts == nil {
		// An earlier run without the condition ended the membership.
		facts = &lookFacts{PersonID: (messaging{Home: r.home}).threadPersonID(ctx)}
	}
	client, err := awid.NewWithIdentity(signed.Base, signed.SigningKey, signed.Certificate.MemberDIDKey)
	if err != nil {
		return not(err)
	}
	unread, err := unreadOfPerson(ctx, client, facts.PersonID)
	if err != nil {
		return not(err)
	}
	look := &lastLook{Made: true, Messages: []lateMessage{}}
	for _, message := range unread {
		if !slices.Contains(facts.Unread, message.MessageID) {
			message.Title = cmp.Or(facts.Titles[message.ConversationID], message.Title)
			look.Messages = append(look.Messages, message)
		}
	}
	return look
}

// afterLook is the end of a confirmed retirement that began with the condition.
func (r *retirement) afterLook(out workspaceRetireOutput) (workspaceRetireOutput, error) {
	out.LastLook = r.look(r.facts)
	switch {
	case !out.LastLook.Made:
		return out, &retainedResult{exit: exitRetiredUnread, message: "retired, but whether the person wrote meanwhile could not be read: " + out.LastLook.Why}
	case len(out.LastLook.Messages) > 0:
		return out, &retainedResult{exit: exitRetiredUnread, message: "retired, and the person wrote meanwhile: nobody reads that message"}
	}
	return out, nil
}

func formatLastLook(look *lastLook) string {
	if !look.Made {
		return "The last look for a message of the person could not be made: " + termtext.Line(look.Why) + "\n"
	}
	var text strings.Builder
	for _, message := range look.Messages {
		fmt.Fprintf(&text, "Not read by anybody: message %s of the person (%s) in the thread %s, %s\n", termtext.Line(message.MessageID), termtext.Line(message.CreatedAt), termtext.Line(message.ConversationID), cmp.Or(termtext.Line(strings.TrimSpace(message.Title)), "(untitled)"))
	}
	return text.String()
}
