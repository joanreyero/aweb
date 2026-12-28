package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/awebai/aw/aweb/awid"
	"github.com/awebai/aw/aweb/internal/termtext"
)

// Whose words a pass carries (docs/mail-and-chat.md, "A message that is passed
// on"). The mail is the agent's that passes it, and its act has the person's
// own signature over the words. A reader checks that signature itself, and that
// the key is their person's now: so no agent can put words in the person's
// mouth. It stays a mail of that agent.

// What a reader can say of the words.
const (
	byPersonVerified = "verified"
	byPersonNo       = "no"
	byPersonUnknown  = "unknown"
)

// passedWords is what the reader's client says of a message that a pass
// carries: which one it is, and whether the person whom the reader answers to
// wrote these words. Why is there for each answer but verified.
type passedWords struct {
	MessageID      string `json:"message_id"`
	ConversationID string `json:"conversation_id"`
	ByPerson       string `json:"by_person"`
	Why            string `json:"why,omitempty"`
	// CameBack: the person wrote it to this reader, who passed it on, and the
	// mail gives it back. It is owed in ConversationID again.
	CameBack bool `json:"came_back,omitempty"`
	// Text is all that in one line, for the reader.
	Text string `json:"text"`
}

// passedWords checks the words that act, a pass in a mail whose own sender is
// checked, carries.
func (m messaging) passedWords(ctx context.Context, act *awid.SignedThreadAct) passedWords {
	words := passedWords{MessageID: act.Message, ConversationID: act.Conversation}
	say := func(by, why string) passedWords {
		words.ByPerson, words.Why = by, why
		return words
	}
	original := act.Passed()
	if original == nil {
		return say(byPersonNo, "the words are not the ones that were signed")
	}
	person := m.threadPersonID(ctx)
	switch {
	case person == "":
		return say(byPersonUnknown, "the person you answer to is not known now")
	case original.FromStableID != person && original.FromDID != person:
		return say(byPersonNo, "another one than the person you answer to signed them")
	}
	key, err := m.personKeyNow(ctx, person)
	var refused *refusal
	switch {
	case errors.As(err, &refused) && refused.code == "person_not_in_team":
		return say(byPersonUnknown, "the person you answer to is not in your team")
	case err != nil:
		return say(byPersonUnknown, "the person's key cannot be read now: "+oneLineError(err))
	case key != original.FromDID:
		return say(byPersonUnknown, "the key that signed them is not the person's current one")
	}
	return say(byPersonVerified, "")
}

// personKeyNow is the current key of person, read one time for one command.
func (m messaging) personKeyNow(ctx context.Context, person string) (string, error) {
	if m.readsAsPerson() {
		return m.DID(), nil
	}
	read := func() (string, error) { return personKey(ctx, m, person, "the message") }
	if m.personCache == nil {
		return read()
	}
	m.personCache.lock.Lock()
	if m.personCache.key == nil {
		m.personCache.key = sync.OnceValues(read)
	}
	key := m.personCache.key
	m.personCache.lock.Unlock()
	return key()
}

// passedWordsOf is passedWords of mail, or nil when it carries no message, or
// its own sender is not proved: then nothing is said for it.
func (m messaging) passedWordsOf(ctx context.Context, mail awid.InboxMessage) *passedWords {
	if act := checkedAct(mail); act == nil || act.Act != awid.ThreadPass {
		return nil
	}
	act, self := mail.ThreadAct(), m.identity()
	words := m.passedWords(ctx, act)
	if original := act.Passed(); act.Back && words.ByPerson == byPersonVerified && !isMessageFrom(mail, self) {
		words.CameBack = self.is(threadIdentity{original.ToDID, original.ToStableID})
	}
	words.Text = words.said(senderLabel(mail.SenderName(), mail.FromAddress, mail.FromStableID, mail.FromDID))
	return &words
}

// said is what a reader is told under a mail of from that carries a message.
func (w passedWords) said(from string) string {
	from = termtext.Line(strings.TrimSpace(from))
	if from == "" {
		from = "Its sender"
	}
	message := fmt.Sprintf("message %s of thread %s", termtext.Line(w.MessageID), termtext.Line(w.ConversationID))
	switch w.ByPerson {
	case byPersonVerified:
		if w.CameBack {
			return "Written by the person you answer to, verified: " + message + ". " + from + " gave it back to you: answer it in that thread, or pass this mail to another place."
		}
		return "Written by the person you answer to, verified: " + message + ". " + from + " passed it on."
	case byPersonNo:
		return "NOT written by the person you answer to, though " + from + " says so of " + message + ": " + termtext.Line(w.Why) + "."
	}
	return from + " says that the person you answer to wrote this, " + message + ". That cannot be checked now: " + termtext.Line(w.Why) + "."
}
