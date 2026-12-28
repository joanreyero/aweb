package awid

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"

	"github.com/awebai/aw/aweb/internal/canonicaljson"
)

// ThreadPass is the act of a mail that carries a message of the person on, from
// the thread where they wrote it to an agent or to another thread
// (docs/mail-and-chat.md, "A message that is passed on"). Its body is the note,
// when there is one, an empty line, and the person's words whole. The act has
// the rest of what the person signed, so a reader puts the words back in and
// checks the person's own signature: one changed word breaks it.
const ThreadPass = "pass"

const maxThreadNoteRunes = 500

// PassOf is the act that carries mail on, and its body. mail is a plain mail as
// its sender signed it. note is one line of the agent that passes it, or "".
// back says that it returns to the agent that passed it, and needs a note.
func PassOf(mail InboxMessage, note string, back bool) (*ThreadAct, string, error) {
	fields := mail.signedMailFields()
	if fields == nil || mail.Signature == "" {
		return nil, "", errors.New("awid: only a plain mail that its sender signed can be passed on")
	}
	words := fields.text("body")
	delete(fields, "body")
	act := &ThreadAct{Act: ThreadPass, Message: mail.MessageID, Conversation: mail.ConversationID,
		Note: note, Back: back, Original: json.RawMessage(fields.object()), Signature: mail.Signature}
	if !act.Valid() {
		return nil, "", errors.New("awid: not a pass")
	}
	if act.signedPayload(words) != mail.SignedPayload {
		return nil, "", errors.New("awid: the mail was not signed in the form that a pass can carry")
	}
	return act, act.passPrefix() + words, nil
}

// ValidPassNote reports whether note is a line that a pass can have before the
// words.
func ValidPassNote(note string) bool { return onePrintedLine(note, maxThreadNoteRunes) }

// pass is the act's signed object, and whether it is one.
func (a ThreadAct) pass() (map[string]any, bool) {
	original := canonicalMailFields(canonicalFields(string(a.Original)))
	if original == nil || original["body"] != nil || original.text("type") != "mail" || original.text("from_did") == "" ||
		original.text("message_id") != a.Message || original.text("conversation_id") != a.Conversation {
		return nil, false
	}
	fields := map[string]any{"act": a.Act, "conversation": a.Conversation, "message": a.Message,
		"original": a.Original, "signature": a.Signature}
	if a.Note != "" {
		fields["note"] = a.Note
	}
	if a.Back {
		fields["back"] = true
	}
	return fields, lineUUID.MatchString(a.Message) && lineUUID.MatchString(a.Conversation) && a.Signature != "" &&
		(a.Note == "" && !a.Back || ValidPassNote(a.Note))
}

// passPrefix is what the body of a pass has before the words.
func (a ThreadAct) passPrefix() string {
	if a.Note == "" {
		return ""
	}
	return a.Note + "\n\n"
}

// signedPayload is the payload that the person signed, with words as its body.
func (a ThreadAct) signedPayload(words string) string {
	fields := canonicalMailFields(canonicalFields(string(a.Original)))
	if fields == nil {
		return ""
	}
	fields["body"] = json.RawMessage(`"` + canonicaljson.EscapeString(words) + `"`)
	return fields.object()
}

// object is the fields as canonical JSON, as canonicalFields reads them.
func (f canonicalMailFields) object() string {
	names := make([]string, 0, len(f))
	for name := range f {
		names = append(names, name)
	}
	sort.Strings(names)
	parts := make([]string, len(names))
	for i, name := range names {
		parts[i] = `"` + canonicaljson.EscapeString(name) + `":` + string(f[name])
	}
	return "{" + strings.Join(parts, ",") + "}"
}

// PassedMail is the message that a pass carries, as its own sender signed it.
type PassedMail struct {
	MessageID, ConversationID string
	FromDID, FromStableID     string
	ToDID, ToStableID         string
	Subject, Timestamp        string
	Body                      string
	// SignedPayload and Signature are the sender's own, so that the message
	// can be passed on again.
	SignedPayload, Signature string
}

// Mail is the message as a pass takes it (PassOf). Its status is not known: who
// passes it on checks first whose it is.
func (p PassedMail) Mail() InboxMessage {
	return InboxMessage{MessageID: p.MessageID, ConversationID: p.ConversationID, FromDID: p.FromDID, FromStableID: p.FromStableID,
		ToDID: p.ToDID, ToStableID: p.ToStableID, Subject: p.Subject, Body: p.Body, SignedPayload: p.SignedPayload, Signature: p.Signature}
}

// Passed is the message that this act carries, or nil: the act is no pass, or
// the words in its mail are not what the key FromDID signed. Whose key that is,
// is the reader's to check.
func (s SignedThreadAct) Passed() *PassedMail {
	if s.Act != ThreadPass {
		return nil
	}
	words, ok := strings.CutPrefix(s.Body, s.passPrefix())
	if !ok {
		return nil
	}
	payload := s.signedPayload(words)
	fields := canonicalMailFields(canonicalFields(payload))
	if fields == nil {
		return nil
	}
	mail := &PassedMail{
		MessageID: s.Message, ConversationID: s.Conversation,
		FromDID: fields.text("from_did"), FromStableID: fields.text("from_stable_id"),
		ToDID: fields.text("to_did"), ToStableID: fields.text("to_stable_id"),
		Subject: fields.text("subject"), Timestamp: fields.text("timestamp"),
		Body: words, SignedPayload: payload, Signature: s.Signature,
	}
	if status, err := VerifySignedPayload(payload, s.Signature, mail.FromDID, ""); err != nil || status != Verified {
		return nil
	}
	return mail
}
