package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/awebai/aw/aweb/awconfig"
	"github.com/awebai/aw/aweb/awid"
	"github.com/awebai/aw/aweb/internal/standinghome"
)

// The stream bridge (framework/oats-package/capabilities/aweb-messaging/lib/
// stream-bridge.mjs, sendReply) sends a turn's reply with the drafts' ID as
// both --draft-message-id and --message-id. It runs the same command again
// when the outcome is unknown, and when the drafts' ID is refused for a reply
// that would be encrypted, it sends the reply under --message-id alone. It
// runs each with --json, as w.mail does, and reads a failure's code and words
// in the envelope on stdout.
func bridgeReply(source, file, id string) []string {
	return []string{"reply", source, "--body-file", file, "--draft-message-id", id, "--message-id", id}
}

// The first try arrived and its answer was lost; then an encrypted mail
// arrived in the conversation. The second try is refused before it is sent,
// and the reply under its message ID alone finds the first one: the reader
// has one reply.
func TestTheBridgesReplyStaysOneMailWhenItsConversationTurnsEncryptedBetweenTwoTries(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	w := newIDWorld(t, ctx)
	alice, _, _ := keyedMember(t, ctx, w.teamWorld, "alice")
	bobHome, _, bob := keyedMember(t, ctx, w.teamWorld, "bob")
	question, err := bob.SendMessage(ctx, &awid.SendMessageRequest{ToAlias: "alice", Subject: "question", Body: "how?"})
	if err != nil {
		t.Fatal(err)
	}
	id, file := newMessageID(t), bodyFile(t, "the answer")

	// Every answer: the transport sends once more on a connection it reused.
	w.proxy.set(func(p *idProxy) { p.lose = 100 })
	failure(t, w.mail(t, alice, bridgeReply(question.MessageID, file, id)...), resultUnknown, id)
	w.proxy.set(func(p *idProxy) { p.lose = 0 })
	if run := w.mail(t, bobHome, "send", "--conversation-id", question.ConversationID, "--e2ee", "--body", "a secret"); run.exit != 0 {
		t.Fatalf("bob's encrypted mail: exit %d; stdout=%s stderr=%s", run.exit, run.stdout, run.stderr)
	}
	sends := len(w.proxy.sent())
	second := w.mail(t, alice, bridgeReply(question.MessageID, file, id)...)
	if code, message := envelope(t, second); second.exit == 0 || second.exit == exitUnknownOutcome || code == codeNeedsKey ||
		!strings.Contains(message, "Live drafts are plaintext") || !strings.Contains(message, "nothing was sent") {
		t.Fatalf("the second try: exit %d; stdout=%s stderr=%s", second.exit, second.stdout, second.stderr)
	}
	if got := len(w.proxy.sent()); got != sends {
		t.Fatalf("the refused reply made %d sends", got-sends)
	}
	result(t, w.mail(t, alice, "reply", question.MessageID, "--body-file", file, "--message-id", id), awid.SendResultSentBefore, id)
	holdsOnce(t, ctx, bob, question.ConversationID, id, 3)
}

// A seat with no encryption key, as an agent's seat has none, answers in a
// conversation that is too long to tell whether it is encrypted (a long
// thread with a person). Its reply, under the drafts' ID, and its thinking
// line are sent, in plaintext, with the notice on stderr: never refused.
func TestTheBridgesReplyInALongConversationIsSentInPlaintext(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	w := newIDWorld(t, ctx)
	alice, _, _ := member(t, ctx, w.teamWorld, "alice")
	_, _, bob := member(t, ctx, w.teamWorld, "bob")
	question, err := bob.SendMessage(ctx, &awid.SendMessageRequest{ToAlias: "alice", Subject: "long", Body: "how?"})
	if err != nil {
		t.Fatal(err)
	}
	w.proxy.set(func(p *idProxy) { p.long = true })
	id := newMessageID(t)
	line := w.mail(t, alice, "reply", question.MessageID, "--body-file", bodyFile(t, "thinking: I look."))
	reply := w.mail(t, alice, bridgeReply(question.MessageID, bodyFile(t, "the answer"), id)...)
	for _, run := range []commandRun{line, reply} {
		if run.exit != 0 || !strings.Contains(string(run.stderr), "cannot tell whether this conversation is end-to-end encrypted") {
			t.Fatalf("exit %d; stdout=%s stderr=%s", run.exit, run.stdout, run.stderr)
		}
	}
	result(t, reply, awid.SendResultSent, id)
	for messageID, body := range map[string]string{decodeSend(t, awebRun(line)).MessageID: "thinking: I look.", id: "the answer"} {
		if got := received(t, ctx, bob, messageID); got.ContentMode == awid.ContentModeEncryptedV2 || got.Body != body {
			t.Fatalf("%s reached bob as %+v", messageID, got)
		}
	}
}

// codeNeedsKey is the code that the bridge matches (stream-bridge.mjs,
// NEEDS_KEY). The words beside it are free to change.
const codeNeedsKey = "encrypted_conversation_needs_key"

// envelope is the code and the words of a failed run's --json envelope.
func envelope(t *testing.T, run commandRun) (code, message string) {
	t.Helper()
	refused, _ := idAnswer(t, run)["error"].(map[string]any)
	code, _ = refused["code"].(string)
	message, _ = refused["message"].(string)
	return code, message
}

// The four cases of a seat that cannot encrypt, with the command as the bridge
// runs it. In an encrypted conversation the reply is refused with the code
// that the bridge matches, exit 2, and nothing is sent; with --plaintext,
// which only the agent adds, it goes. In a plaintext conversation it goes with
// no notice, and where the conversation's encryption cannot be told (the read
// is refused, or an older service has a full page) it goes with the notice.
func TestTheBridgesReplyFromASeatThatCannotEncrypt(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	w := newIDWorld(t, ctx)
	alice, _, _ := keyedMember(t, ctx, w.teamWorld, "alice")
	_, _, bob := keyedMember(t, ctx, w.teamWorld, "bob")
	ask := func(request awid.SendMessageRequest) *awid.SendMessageResponse {
		t.Helper()
		sent, err := bob.SendMessage(ctx, &request)
		if err != nil {
			t.Fatal(err)
		}
		return sent
	}
	sealed := ask(awid.SendMessageRequest{ToAlias: "alice", Subject: "sealed", Body: "secret", EncryptE2EE: true})
	inSealed := ask(awid.SendMessageRequest{ConversationID: sealed.ConversationID, Body: "and this?", Priority: awid.PriorityNormal})
	open := ask(awid.SendMessageRequest{ToAlias: "alice", Subject: "open", Body: "hello"})
	// Alice keeps her old key and has none active to encrypt with.
	keyring := filepath.Join(alice.Root, standinghome.KeyringFile)
	state, err := awconfig.LoadEncryptionKeyStateFrom(keyring)
	if err != nil {
		t.Fatal(err)
	}
	state.ActiveKeyID = ""
	if err := awconfig.SaveEncryptionKeyStateTo(keyring, state); err != nil {
		t.Fatal(err)
	}

	id, sends := newMessageID(t), len(w.proxy.sent())
	refused := w.mail(t, alice, bridgeReply(inSealed.MessageID, bodyFile(t, "the answer"), id)...)
	if code, message := envelope(t, refused); refused.exit != 2 || code != codeNeedsKey || message == "" {
		t.Fatalf("in an encrypted conversation: exit %d; stdout=%s stderr=%s", refused.exit, refused.stdout, refused.stderr)
	}
	if got := len(w.proxy.sent()); got != sends {
		t.Fatalf("the refused reply made %d sends", got-sends)
	}

	const cannotTell = "Note: cannot tell whether this conversation is end-to-end encrypted"
	for _, c := range []struct {
		name, source string
		flags        []string
		service      func(p *idProxy)
		note         string // the notice on stderr, or none
	}{
		{name: "--plaintext in an encrypted conversation", source: inSealed.MessageID, flags: []string{"--plaintext"}, note: "Note: " + awid.PlaintextIntoEncryptedNotice},
		{name: "a plaintext conversation", source: open.MessageID},
		{name: "a read that is refused", source: open.MessageID, service: func(p *idProxy) { p.hidden = true }, note: cannotTell},
		{name: "an older service with a full page", source: open.MessageID, service: func(p *idProxy) { p.hidden, p.long = false, true }, note: cannotTell},
	} {
		if c.service != nil {
			w.proxy.set(c.service)
		}
		id := newMessageID(t)
		run := w.mail(t, alice, append(bridgeReply(c.source, bodyFile(t, c.name), id), c.flags...)...)
		stderr := string(run.stderr)
		if run.exit != 0 || !strings.Contains(stderr, c.note) || strings.Contains(stderr, "Note:") != (c.note != "") {
			t.Fatalf("%s: exit %d; stdout=%s stderr=%s", c.name, run.exit, run.stdout, run.stderr)
		}
		result(t, run, awid.SendResultSent, id)
		if got := received(t, ctx, bob, id); got.ContentMode == awid.ContentModeEncryptedV2 || got.Body != c.name {
			t.Fatalf("%s: the reply reached bob as %+v", c.name, got)
		}
	}
}
