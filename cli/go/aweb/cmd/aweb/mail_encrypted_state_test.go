package main

import (
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/awebai/aw/aweb/awid"
)

// sealedMailOf is an encrypted mail of the thread as this client shows it once
// it verified the envelope and opened the mail.
func sealedMailOf(id string, from, to threadIdentity, body string) awid.InboxMessage {
	return awid.InboxMessage{
		MessageID: id, ConversationID: "thread", FromDID: from.did, FromStableID: from.stableID, ToDID: to.did, ToStableID: to.stableID,
		Body: body, ContentMode: awid.ContentModeEncryptedV2, MessageVersion: awid.E2EEMessageVersion, VerificationStatus: awid.Verified,
		Encrypted: &awid.E2EEMessageEnvelope{
			Kind: "mail", MessageID: id, ConversationID: "thread",
			From:       awid.E2EEIdentityRef{DID: from.did, StableID: from.stableID},
			Recipients: []awid.E2EERecipientRef{{DID: to.did, StableID: to.stableID}},
		},
	}
}

// The parties of an encrypted mail are its verified envelope's. They agree
// with the index's pair, or contradict it, as those of a plain mail do; what
// else the mail says names nobody.
func TestStateOfAThreadOfOnlyEncryptedMail(t *testing.T) {
	person, agent, other := threadIdentity{"did:key:person", "did:aw:person"}, threadIdentity{"did:key:agent", ""}, threadIdentity{"did:key:other", "did:aw:other"}
	pair := [2]string{person.id(), agent.id()}
	sealed := sealedMailOf("m", agent, person, "Sealed words.")
	with := func(change func(*awid.InboxMessage)) awid.InboxMessage {
		row := sealed
		envelope := *sealed.Encrypted
		envelope.Recipients = append([]awid.E2EERecipientRef(nil), envelope.Recipients...)
		row.Encrypted = &envelope
		change(&row)
		return row
	}
	status := func(status awid.VerificationStatus) awid.InboxMessage {
		return with(func(row *awid.InboxMessage) { row.VerificationStatus = status })
	}
	for _, c := range []struct {
		name  string
		mails []awid.InboxMessage
		pair  [2]string
		known bool
	}{
		{"a verified mail of the agent", []awid.InboxMessage{sealed}, pair, true},
		{"a verified mail of the person", []awid.InboxMessage{sealedMailOf("p", person, agent, "Mine.")}, pair, true},
		{"a sender's key with a space before it, in the envelope and in the row", []awid.InboxMessage{with(func(row *awid.InboxMessage) {
			row.FromDID, row.Encrypted.From.DID = " "+agent.did, " "+agent.did
		})}, pair, true},
		{"verified by the service that holds the sender's key", []awid.InboxMessage{status(awid.VerifiedCustodial)}, pair, true},
		{"a verified mail after one that cannot be opened", []awid.InboxMessage{with(func(row *awid.InboxMessage) {
			row.MessageID, row.VerificationStatus, row.DecryptError, row.Body = "u", awid.Failed, "decrypt_failed", ""
		}), sealed}, pair, true},

		{"not verified: failed", []awid.InboxMessage{status(awid.Failed)}, pair, false},
		{"not verified: no signature", []awid.InboxMessage{status(awid.Unverified)}, pair, false},
		{"not verified: another identity", []awid.InboxMessage{status(awid.IdentityMismatch)}, pair, false},
		{"not verified: cannot be checked now", []awid.InboxMessage{status(awid.VerificationStale)}, pair, false},
		{"not verified: no status", []awid.InboxMessage{status("")}, pair, false},
		{"cannot be opened", []awid.InboxMessage{with(func(row *awid.InboxMessage) {
			row.VerificationStatus, row.DecryptError, row.Body = awid.Failed, "encryption_key_missing", ""
		})}, pair, false},
		{"cannot be opened, whatever its status says", []awid.InboxMessage{with(func(row *awid.InboxMessage) { row.DecryptError = "decrypt_failed" })}, pair, false},

		{"the envelope of another message", []awid.InboxMessage{with(func(row *awid.InboxMessage) { row.Encrypted.MessageID = "else" })}, pair, false},
		{"the envelope of another conversation", []awid.InboxMessage{with(func(row *awid.InboxMessage) { row.Encrypted.ConversationID = "else" })}, pair, false},
		{"the envelope of a chat", []awid.InboxMessage{with(func(row *awid.InboxMessage) { row.Encrypted.Kind = "chat" })}, pair, false},
		{"the envelope of another sender's key", []awid.InboxMessage{with(func(row *awid.InboxMessage) { row.Encrypted.From.DID = other.did })}, pair, false},
		{"the envelope of another sender's ID", []awid.InboxMessage{with(func(row *awid.InboxMessage) { row.Encrypted.From.StableID = other.stableID })}, pair, false},
		{"a row that names another sender's key than its envelope", []awid.InboxMessage{with(func(row *awid.InboxMessage) { row.FromDID = other.did })}, pair, false},
		{"a row that names another sender's ID than its envelope", []awid.InboxMessage{with(func(row *awid.InboxMessage) { row.FromStableID = other.stableID })}, pair, false},
		{"an envelope to nobody", []awid.InboxMessage{with(func(row *awid.InboxMessage) { row.Encrypted.Recipients = nil })}, pair, false},
		{"an envelope to two", []awid.InboxMessage{with(func(row *awid.InboxMessage) {
			row.Encrypted.Recipients = append(row.Encrypted.Recipients, awid.E2EERecipientRef{DID: other.did, StableID: other.stableID})
		})}, pair, false},

		// The mail's own claims, beside no envelope or against it.
		{"a row that says who it is from and to, with no envelope", []awid.InboxMessage{with(func(row *awid.InboxMessage) { row.Encrypted = nil })}, pair, false},
		{"a signed payload beside the envelope", []awid.InboxMessage{with(func(row *awid.InboxMessage) {
			row.SignedPayload, row.Encrypted.Recipients = plainMailOf("m", agent, person, "Sealed words.").SignedPayload, nil
		})}, pair, false},
		{"a recipient that only the row names", []awid.InboxMessage{with(func(row *awid.InboxMessage) {
			row.Encrypted.Recipients[0] = awid.E2EERecipientRef{DID: other.did, StableID: other.stableID}
		})}, pair, false},
		{"a body that names the parties", []awid.InboxMessage{with(func(row *awid.InboxMessage) {
			row.VerificationStatus, row.Body = awid.Failed, `{"from_did":"did:key:agent","to_stable_id":"did:aw:person"}`
		})}, pair, false},

		// The index gives the pair; a mail agrees with it, or contradicts it.
		{"no pair in the index", []awid.InboxMessage{sealed}, [2]string{}, false},
		{"another pair in the index", []awid.InboxMessage{sealed}, [2]string{person.id(), other.id()}, false},
		{"a verified mail of another pair after it", []awid.InboxMessage{sealed, sealedMailOf("o", other, person, "Hello.")}, pair, false},
		{"a verified mail of another pair in a thread of plain mail", []awid.InboxMessage{plainMailOf("a", agent, person, "Hello."), sealedMailOf("o", other, person, "Hello.")}, pair, false},
		{"a mail of another pair that is not verified", []awid.InboxMessage{sealed, with(func(row *awid.InboxMessage) {
			*row = sealedMailOf("o", other, person, "Hello.")
			row.VerificationStatus = awid.Failed
		})}, pair, true},
	} {
		state := threadStateOf("thread", c.mails, c.pair)
		if known := state.Unknown == ""; known != c.known {
			t.Errorf("%s: known %v (%q), want %v", c.name, known, state.Unknown, c.known)
		}
		if want := ([2]string{}); !c.known && len(c.mails) == 1 && state.partyPair() != want {
			t.Errorf("%s: the parties are %v, want none", c.name, state.partyPair())
		}
		if state.Resolved || len(state.Questions) != 0 {
			t.Errorf("%s: an encrypted mail made an act: %+v", c.name, state)
		}
	}
}

// sealer is an identity that signs and opens encrypted mail.
type sealer struct {
	threadIdentity
	signing   ed25519.PrivateKey
	assertion *awid.EncryptionKeyAssertion
	opens     *ecdh.PrivateKey
}

func newSealer(t *testing.T, permanent bool) sealer {
	t.Helper()
	key := newKey(t)
	s := sealer{threadIdentity: threadIdentity{did: didOf(key)}, signing: key}
	if permanent {
		s.stableID = awid.ComputeStableID(key.Public().(ed25519.PublicKey))
	}
	return s.withKey(t)
}

// withKey is s with a new encryption key.
func (s sealer) withKey(t *testing.T) sealer {
	t.Helper()
	private, public, err := awid.GenerateX25519Keypair()
	if err != nil {
		t.Fatal(err)
	}
	s.opens = private
	if s.assertion, err = awid.BuildEncryptionKeyAssertion(s.signing, s.did, s.stableID, public, "", time.Now().UTC().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	return s
}

// The one mail of the threads that the tests with real keys read.
const sealedConversation, sealedID = "11111111-2222-4333-8444-555555555555", "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee"

// seal is the envelope of a mail that from signed for to.
func seal(t *testing.T, from, to sealer) *awid.E2EEMessageEnvelope {
	t.Helper()
	envelope, err := awid.EncryptE2EEMail(awid.E2EEEncryptMailParams{
		Sender:     awid.E2EESenderKey{DID: from.did, StableID: from.stableID, EncryptionKey: from.assertion, SigningKey: from.signing},
		Recipients: []awid.E2EERecipientKey{{DID: to.did, StableID: to.stableID, EncryptionKey: to.assertion}},
		Subject:    "Sealed", Body: "Sealed words.", MessageID: sealedID, ConversationID: sealedConversation, CreatedAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return envelope
}

// sealedRow is the service's row of a mail with this envelope.
func sealedRow(from, to sealer, envelope *awid.E2EEMessageEnvelope) map[string]any {
	return map[string]any{"message_id": sealedID, "conversation_id": sealedConversation, "from_did": from.did, "from_stable_id": from.stableID,
		"to_did": to.did, "to_stable_id": to.stableID, "created_at": time.Now().UTC().Format(time.RFC3339),
		"content_mode": awid.ContentModeEncryptedV2, "message_version": awid.E2EEMessageVersion, "encrypted_envelope": envelope,
		"sender_membership": awid.SenderMembership{TeamID: "crew:test.local", State: "active", MemberDIDKey: from.did, MemberAlias: "helper"}}
}

// reads is the mail of row as the client of s reads it from a service.
func (s sealer) reads(t *testing.T, row map[string]any) awid.InboxMessage {
	t.Helper()
	answer, err := json.Marshal(map[string]any{"messages": []any{row}})
	if err != nil {
		t.Fatal(err)
	}
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(answer)
	}))
	defer service.Close()
	client, err := awid.NewWithIdentity(service.URL, s.signing, s.did)
	if err != nil {
		t.Fatal(err)
	}
	client.SetStableID(s.stableID)
	client.SetE2EEKey(s.assertion, s.opens)
	read, err := client.MailConversationWithParams(context.Background(), awid.MailConversationParams{ConversationID: sealedConversation, KeepUndecryptable: true})
	if err != nil || len(read.Messages) != 1 {
		t.Fatalf("read: %+v, %v", read, err)
	}
	return read.Messages[0]
}

// The signed form of an envelope has each ID trimmed, and in the letters that
// it was written in. The thread's parties are read in the same form.
func TestAnEnvelopesPartiesAreReadInItsSignedForm(t *testing.T) {
	agent := newSealer(t, false)
	for reader, person := range map[string]sealer{"a reader with a stable ID": newSealer(t, true), "a reader with a key alone": newSealer(t, false)} {
		for _, c := range []struct {
			name  string
			write func(id string) string
			same  bool
		}{
			{"as it was signed", func(id string) string { return id }, true},
			{"a space before", func(id string) string { return " " + id }, true},
			{"a space after", func(id string) string { return id + " " }, true},
			{"a tab before", func(id string) string { return "\t" + id }, true},
			{"a newline after", func(id string) string { return id + "\n" }, true},
			{"in capitals", strings.ToUpper, false},
		} {
			t.Run(reader+"/"+c.name, func(t *testing.T) {
				envelope := seal(t, agent, person)
				id := &envelope.Recipients[0].DID
				if person.stableID != "" {
					id = &envelope.Recipients[0].StableID
				}
				*id = c.write(*id)
				got := person.reads(t, sealedRow(agent, person, envelope))
				if (got.VerificationStatus == awid.Verified && got.DecryptError == "") != c.same {
					t.Fatalf("the client read the mail as %q with error %q, want verified %v", got.VerificationStatus, got.DecryptError, c.same)
				}
				want := [2]string{}
				if c.same {
					want = [2]string{agent.id(), person.id()}
				}
				if sender, recipient := threadWitness(got); [2]string{sender, recipient} != want {
					t.Fatalf("the parties are %q and %q, want %q", sender, recipient, want)
				}
				if state := threadStateOf(sealedConversation, []awid.InboxMessage{got}, [2]string{person.id(), agent.id()}); (state.Unknown == "") != c.same {
					t.Fatalf("the state is unknown for %q, want known %v", state.Unknown, c.same)
				}
			})
		}
	}
}

// With real signatures, from the service's answer to the state: only an
// envelope that the client verified and opened gives a thread its parties. An
// envelope that was changed after it was signed gives none, and neither does
// one whose signature is good and whose mail this reader cannot open.
func TestOnlyAVerifiedEnvelopeGivesAThreadItsParties(t *testing.T) {
	person, agent, other := newSealer(t, true), newSealer(t, false), newSealer(t, false)
	row := func(from sealer, envelope *awid.E2EEMessageEnvelope) map[string]any {
		return sealedRow(from, person, envelope)
	}
	for _, c := range []struct {
		name  string
		row   func(t *testing.T) map[string]any
		error string
		known bool
	}{
		{"verified", func(t *testing.T) map[string]any { return row(agent, seal(t, agent, person)) }, "", true},
		{"a signature that is changed", func(t *testing.T) map[string]any {
			envelope := seal(t, agent, person)
			envelope.Signature = seal(t, agent, person).Signature
			return row(agent, envelope)
		}, "decrypt_failed", false},
		{"no signature", func(t *testing.T) map[string]any {
			envelope := seal(t, agent, person)
			envelope.Signature = ""
			return row(agent, envelope)
		}, "decrypt_failed", false},
		{"another sender written in after it was signed", func(t *testing.T) map[string]any {
			envelope := seal(t, other, person)
			envelope.From.DID, envelope.SigningKeyID = agent.did, agent.did
			return row(agent, envelope)
		}, "decrypt_failed", false},
		{"the reader written in as the recipient after it was signed", func(t *testing.T) map[string]any {
			envelope := seal(t, agent, other)
			envelope.Recipients[0].DID, envelope.Recipients[0].StableID = person.did, person.stableID
			return row(agent, envelope)
		}, "decrypt_failed", false},
		{"signed by another, in a row that names the agent", func(t *testing.T) map[string]any {
			return row(agent, seal(t, other, person))
		}, "", false},
		{"a good signature of a sender that cannot be confirmed now", func(t *testing.T) map[string]any {
			r := row(agent, seal(t, agent, person))
			delete(r, "sender_membership")
			return r
		}, "", false},
		{"a good signature on a mail to a key that the reader does not have", func(t *testing.T) map[string]any {
			return row(agent, seal(t, agent, person.withKey(t)))
		}, "encryption_key_missing", false},
		{"a good signature on a mail to another", func(t *testing.T) map[string]any {
			return row(agent, seal(t, agent, other))
		}, "decrypt_failed", false},
		{"a good signature with a changed text", func(t *testing.T) map[string]any {
			envelope := seal(t, agent, person)
			envelope.Ciphertext = seal(t, agent, person).Ciphertext
			return row(agent, envelope)
		}, "decrypt_failed", false},
		{"a signed payload of its own beside the envelope", func(t *testing.T) map[string]any {
			r := row(agent, seal(t, agent, person))
			r["signed_payload"], r["signature"] = plainMailOf(sealedID, agent.threadIdentity, person.threadIdentity, "Sealed words.").SignedPayload, "c2lnbmF0dXJl"
			return r
		}, "decrypt_failed", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := person.reads(t, c.row(t))
			if got.DecryptError != c.error || (got.VerificationStatus == awid.Verified) != c.known {
				t.Fatalf("the client read the mail as %q with error %q, want verified %v with %q", got.VerificationStatus, got.DecryptError, c.known, c.error)
			}
			state := threadStateOf(sealedConversation, []awid.InboxMessage{got}, [2]string{person.id(), agent.id()})
			if known := state.Unknown == ""; known != c.known {
				t.Fatalf("known %v (%q), want %v", known, state.Unknown, c.known)
			}
			if sender, recipient := threadWitness(got); (sender != "" || recipient != "") != c.known {
				t.Fatalf("the mail names %q and %q", sender, recipient)
			}
		})
	}
}
