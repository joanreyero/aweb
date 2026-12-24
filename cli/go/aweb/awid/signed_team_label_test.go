package awid

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// A local team member with no address signs its team label, <team
// domain>/<alias>, in `from` when a mail leaves the team's namespace: by the
// recipient's address, or by an address that the continued conversation shows.
// Inside the namespace, and for every other sender, `from` is as it was
// (docs/identity-messaging-contract.md, "Received cross-team local senders").
func TestMailThatLeavesTheNamespaceSignsTheTeamLabel(t *testing.T) {
	t.Parallel()
	const conversationID = "22222222-2222-4222-8222-222222222251"
	const label, theirs = "acme.com/ann", "other.example/bob"
	theirDID := newE2EETestLocalIdentity(t).did
	listed := func(addresses ...string) *ConversationItem {
		return &ConversationItem{ConversationType: "mail", ConversationID: conversationID, ParticipantDIDs: []string{theirDID}, ParticipantAddresses: addresses}
	}
	ownDID := func(did string) string { return did }
	signs := func(name string) func(string) string { return func(string) string { return name } }
	reply := SendMessageRequest{ConversationID: conversationID}
	for name, c := range map[string]struct {
		cert   TeamCertificateFields
		req    SendMessageRequest
		listed *ConversationItem // the conversation in the list
		stored []InboxMessage    // its mails, which are read when the list lacks it
		from   func(did string) string
	}{
		"an address outside":                     {req: SendMessageRequest{ToAddress: theirs}, from: signs(label)},
		"an address outside, in a conversation":  {req: SendMessageRequest{ToAddress: theirs, ConversationID: conversationID}, from: signs(label)},
		"a reply to an address outside":          {req: reply, listed: listed(label, theirs), from: signs(label)},
		"a reply that the list lacks":            {req: reply, stored: []InboxMessage{{FromDID: theirDID, FromAddress: theirs, ToAddress: label}}, from: signs(label)},
		"the team's domain in another spelling":  {cert: TeamCertificateFields{Team: "Ops:ACME.com."}, req: SendMessageRequest{ToAddress: theirs}, from: signs(label)},
		"an alias":                               {req: SendMessageRequest{ToAlias: "bea"}, from: signs("ann")},
		"an address inside":                      {req: SendMessageRequest{ToAddress: "ACME.com./bea"}, from: ownDID},
		"a team member reference":                {req: SendMessageRequest{ToAddress: "backend:acme.com/bea"}, from: ownDID},
		"a did:key":                              {req: SendMessageRequest{ToDID: theirDID}, from: ownDID},
		"a reply inside":                         {req: reply, listed: listed(label, "acme.com/bea"), from: ownDID},
		"a reply to one that shows no address":   {req: reply, listed: listed(label), from: ownDID},
		"a sender with an address":               {cert: TeamCertificateFields{MemberAddress: "acme.com/ann-public"}, req: SendMessageRequest{ToAddress: theirs}, from: signs("acme.com/ann-public")},
		"a sender with a did:aw and no address":  {cert: TeamCertificateFields{MemberDIDAW: "did:aw:ann", IdentityScope: IdentityModeGlobal}, req: SendMessageRequest{ToAddress: theirs}, from: ownDID},
		"a reply of a sender with only a did:aw": {cert: TeamCertificateFields{MemberDIDAW: "did:aw:ann", IdentityScope: IdentityModeGlobal}, req: reply, listed: listed(theirs), from: ownDID},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var posted SendMessageRequest
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/conversations":
					var out ConversationsResponse
					if c.listed != nil {
						out.Conversations = append(out.Conversations, *c.listed)
					}
					_ = json.NewEncoder(w).Encode(out)
				case "/v1/messages/conversations/" + conversationID:
					_ = json.NewEncoder(w).Encode(InboxResponse{Messages: c.stored})
				case "/v1/messages":
					if err := json.NewDecoder(r.Body).Decode(&posted); err != nil {
						t.Error(err)
					}
					_ = json.NewEncoder(w).Encode(SendMessageResponse{MessageID: posted.MessageID, ConversationID: conversationID, Status: "delivered"})
				default:
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(server.Close)
			_, key, err := ed25519.GenerateKey(nil)
			if err != nil {
				t.Fatal(err)
			}
			_, teamKey, err := ed25519.GenerateKey(nil)
			if err != nil {
				t.Fatal(err)
			}
			did := ComputeDIDKey(key.Public().(ed25519.PublicKey))
			fields := c.cert
			fields.MemberDIDKey, fields.Alias = did, "ann"
			fields.Team = firstNonEmpty(fields.Team, "backend:acme.com")
			fields.IdentityScope = firstNonEmpty(fields.IdentityScope, IdentityModeLocal)
			cert, err := SignTeamCertificate(teamKey, fields)
			if err != nil {
				t.Fatal(err)
			}
			client, err := NewWithCertificate(server.URL, key, cert)
			if err != nil {
				t.Fatal(err)
			}
			client.SetAddress(fields.MemberAddress)
			client.SetStableID(fields.MemberDIDAW)
			client.SetRequireRecipientBindingForDirectAddresses(false)
			req := c.req
			req.Body = "body"
			send := client.SendMessageByIdentity
			if req.ToAlias != "" {
				send = client.SendMessage
			}
			if _, err := send(context.Background(), &req); err != nil {
				t.Fatal(err)
			}
			var signed MessageEnvelope
			if err := json.Unmarshal([]byte(posted.SignedPayload), &signed); err != nil {
				t.Fatalf("signed payload %q: %v", posted.SignedPayload, err)
			}
			if want := c.from(did); signed.From != want || signed.FromDID != did {
				t.Fatalf("signed from=%q from_did=%q; want %q of %q", signed.From, signed.FromDID, want, did)
			}
			if status, err := VerifySignedPayload(posted.SignedPayload, posted.Signature, posted.FromDID, posted.FromDID); err != nil || status != Verified {
				t.Fatalf("the signature: %v, %v", status, err)
			}
		})
	}
}
