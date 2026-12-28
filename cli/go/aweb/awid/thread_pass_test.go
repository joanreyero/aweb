package awid

import (
	"crypto/ed25519"
	"encoding/json"
	"strings"
	"testing"
)

const (
	passThread, passMessage   = "11111111-2222-4333-8444-555555555555", "21111111-2222-4333-8444-555555555555"
	placeThread, placeMessage = "31111111-2222-4333-8444-555555555555", "41111111-2222-4333-8444-555555555555"
)

// signedMail is a plain mail that key signed, as its reader has it.
func signedMail(t *testing.T, key ed25519.PrivateKey, env MessageEnvelope) InboxMessage {
	t.Helper()
	env.Type, env.FromDID, env.Timestamp = "mail", ComputeDIDKey(key.Public().(ed25519.PublicKey)), "2026-12-28T01:00:00Z"
	signature, err := SignMessage(key, &env)
	if err != nil {
		t.Fatal(err)
	}
	return InboxMessage{MessageID: env.MessageID, ConversationID: env.ConversationID, Subject: env.Subject, Body: env.Body,
		FromDID: env.FromDID, FromStableID: env.FromStableID, SignedPayload: CanonicalJSON(&env), Signature: signature,
		VerificationStatus: Verified}
}

func newKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// A pass carries the words whole, with the person's own signature, through two
// hops, and no word of them can change on the way.
func TestAPassCarriesTheWordsAndTheirSignature(t *testing.T) {
	person, first, second := newKey(t), newKey(t), newKey(t)
	words := "title: is this a \"title\"?\r\n\n![a <b>](attachment:" + strings.Repeat("a", 64) + ".png)\n\tDos líneas \u2028 y \\ más.\n"
	said := signedMail(t, person, MessageEnvelope{MessageID: passMessage, ConversationID: passThread, Body: words,
		FromStableID: "did:aw:person", ToStableID: "did:aw:first", Subject: "Re: The count"})

	carry := func(key ed25519.PrivateKey, mail InboxMessage, note string, back bool) InboxMessage {
		act, body, err := PassOf(mail, PassSays{Note: note, Back: back})
		if err != nil {
			t.Fatal(err)
		}
		return signedMail(t, key, MessageEnvelope{MessageID: placeMessage, ConversationID: placeThread, Body: body, ThreadAct: act})
	}
	check := func(mail InboxMessage, note string, back bool) *PassedMail {
		t.Helper()
		act := mail.ThreadAct()
		if act == nil || act.Message != passMessage || act.Conversation != passThread || act.Note != note || act.Back != back {
			t.Fatalf("read as %+v", act)
		}
		passed := act.Passed()
		if passed == nil || passed.Body != words || passed.FromStableID != "did:aw:person" || passed.ToStableID != "did:aw:first" ||
			passed.SignedPayload != said.SignedPayload || passed.Timestamp != "2026-12-28T01:00:00Z" {
			t.Fatalf("carries %+v", passed)
		}
		return passed
	}

	hop := carry(first, said, "Yours, I think.", false)
	if hop.Body != "Note of the agent that passed this on: Yours, I think.\n\n"+words {
		t.Fatalf("the body is %q", hop.Body)
	}
	passed := check(hop, "Yours, I think.", false)
	check(carry(second, passed.Mail(), "", false), "", false)
	check(carry(second, passed.Mail(), "It is not mine.", true), "It is not mine.", true)

	for name, body := range map[string]string{
		"a word changed":      strings.Replace(hop.Body, "más", "menos", 1),
		"cut":                 hop.Body[:len(hop.Body)-1],
		"more after it":       hop.Body + "And more.",
		"another note before": "Note of the agent that passed this on: Not the note.\n\n" + words,
		"a note as no note":   "Yours, I think.\n\n" + words,
	} {
		act := *hop.ThreadAct()
		act.Body = body
		if act.Passed() != nil {
			t.Errorf("%s: it still counts as what the person signed", name)
		}
	}
	other := *hop.ThreadAct()
	other.Original = json.RawMessage(strings.Replace(string(other.Original), "did:aw:person", "did:aw:other_", 1))
	if other.Passed() != nil {
		t.Error("another sender's name still counts as signed")
	}
}

// What is no pass is ordinary mail, and what nobody signed is not passed on.
func TestWhatIsNoPass(t *testing.T) {
	said := signedMail(t, newKey(t), MessageEnvelope{MessageID: passMessage, ConversationID: passThread, Body: "Go."})
	good, _, err := PassOf(said, PassSays{})
	if err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*ThreadAct){
		"another message":       func(a *ThreadAct) { a.Message = placeMessage },
		"another thread":        func(a *ThreadAct) { a.Conversation = placeThread },
		"no signature":          func(a *ThreadAct) { a.Signature = "" },
		"nothing signed":        func(a *ThreadAct) { a.Original = nil },
		"the words in it twice": func(a *ThreadAct) { a.Original = json.RawMessage(said.SignedPayload) },
		"not canonical":         func(a *ThreadAct) { a.Original = append(json.RawMessage(" "), a.Original...) },
		"back with no reason":   func(a *ThreadAct) { a.Back = true },
		"a note of two lines":   func(a *ThreadAct) { a.Note = "One\ntwo" },
		"a long note":           func(a *ThreadAct) { a.Note = strings.Repeat("a", MaxPassNoteRunes+1) },
		"a question, no answer": func(a *ThreadAct) { a.Asked = "Go?" },
	} {
		act := *good
		change(&act)
		if act.Valid() {
			t.Errorf("%s: it is a pass", name)
		}
	}
	unsigned := said
	unsigned.Signature = ""
	encrypted := said
	encrypted.ContentMode = ContentModeEncryptedV2
	for name, mail := range map[string]InboxMessage{"unsigned": unsigned, "encrypted": encrypted} {
		if _, _, err := PassOf(mail, PassSays{}); err == nil {
			t.Errorf("%s: it was passed on", name)
		}
	}
}

// The words that answer a question carry it: its ID by the person's signature,
// and what it asked by the agent's.
func TestAPassSaysWhatTheWordsAnswer(t *testing.T) {
	answer := signedMail(t, newKey(t), MessageEnvelope{MessageID: passMessage, ConversationID: passThread, Body: "2. Later",
		ThreadAct: &ThreadAct{Act: ThreadAnswer, Question: placeMessage, Choice: 2, Text: "Later"}})
	asked := PassAsked("The page is ready.\n\nShall it go out?\n\n1. Now\n2. Later\n")
	if asked != "The page is ready. Shall it go out? 1. Now 2. Later" {
		t.Fatalf("the question on one line: %q", asked)
	}
	act, body, err := PassOf(answer, PassSays{Asked: asked})
	if err != nil {
		t.Fatal(err)
	}
	read := signedMail(t, newKey(t), MessageEnvelope{MessageID: placeMessage, ConversationID: placeThread, Body: body, ThreadAct: act}).ThreadAct()
	if read == nil || read.Asked != asked || read.Passed() == nil || read.Passed().Answers != placeMessage || read.Passed().Body != "2. Later" {
		t.Fatalf("read as %+v", read)
	}
	// A long question keeps its end, and is still one that a pass can have.
	long := PassAsked(strings.Repeat("Because of this. ", 200) + "\u200b\n\nShall it go out?")
	if got := []rune(long); len(got) != maxPassAskedRunes || got[0] != '…' || !strings.HasSuffix(long, "this. Shall it go out?") {
		t.Fatalf("a long question: %d, %q", len(got), long)
	}
	if _, _, err := PassOf(answer, PassSays{Asked: long}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"Two\nlines", long + "?"} {
		if _, _, err := PassOf(answer, PassSays{Asked: bad}); err == nil {
			t.Errorf("a pass has the question %q", bad)
		}
	}
}
