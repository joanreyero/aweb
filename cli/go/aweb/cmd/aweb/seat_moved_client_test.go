package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/awebai/aw/aweb/awid"
)

// After `aweb refresh` moves an agent's client (framework/docs/upgrading.md),
// the agent runs a client other than the one its seat binding names: a move
// never writes the binding again, and the binding keeps the client of the
// start. Here the seat is made by the guards, with a binding that names
// another client (another path, another digest), and every command after its
// start runs the client that runs this test, as a moved agent's commands run
// the build it moved to: the seat sends mail and replies to it, its wake
// registration (which names no client) is the one its start made, and a
// retire's commands remove the registration and the membership. (The wake's
// delivery worker runs the broker's own executable, never a client that a
// registration or a binding names: internal/wake, selfExecutable.)
func TestAMovedClientRunsTheSeatThatItsBindingNamesAnotherClientFor(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	w := newSeatBindingMembershipWorldWith(t, ctx, "AW_COMMAND_STANDING=true")
	binding, key, receipt, admitted := w.connectedByGuard(t, ctx, "d4e5f6a7-b8c9-4d0e-9fab-c1d2e3f4a5b6")
	seat := binding["seat_home"].(string)
	teamID := w.binding.Team.ID
	bound := binding["client"].(map[string]any)
	running, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if bound["path"] == running || bound["sha256"] == fileSHA256(t, running) {
		t.Fatalf("the binding must name another client than the one that runs: %v", bound)
	}

	// The start's last step: the guarded wake registration.
	registration := wakeRegistrationFile(t, binding, nil)
	if run := guardedWake(t, registration, w.wakeEffect(t, binding, key, receipt, admitted, registration)); run.exit != 0 {
		t.Fatalf("wake register: exit %d; %s %s", run.exit, run.stdout, run.stderr)
	}
	_, saved := storedRegistration(t, binding)
	if bytes.Contains(saved, []byte(bound["path"].(string))) {
		t.Fatalf("the wake registration names the client: %s", saved)
	}

	// Another member of the team, to write to.
	tw := w.op.teamWorld(t)
	readerKey := newKey(t)
	readerCert := tw.admit(t, ctx, "reader", readerKey)
	connectMember(t, ctx, w.op.base, readerKey, readerCert)
	readerHome := boundMember(t, tw, "reader", readerKey, readerCert, w.op.base)
	// Each command as the agent runs it: its identity home, the team, --json.
	run := func(home string, args ...string) commandRun {
		return runCommandLine(t, w.op.stack.TXTResolver(), home, append([]string{"--team", teamID}, args...)...)
	}
	sentBy := func(r commandRun) sendAnswer {
		t.Helper()
		var answer sendAnswer
		if r.exit != 0 || json.Unmarshal(r.stdout, &answer) != nil || answer.MessageID == "" {
			t.Fatalf("exit %d; stdout=%s stderr=%s", r.exit, r.stdout, r.stderr)
		}
		return answer
	}
	type message struct{ Subject, Body, VerificationStatus string }
	shown := func(home, id string) message {
		t.Helper()
		r := run(home, "mail", "show", "--message-id", id)
		var answer mailShowAnswer
		if r.exit != 0 || json.Unmarshal(r.stdout, &answer) != nil || len(answer.Messages) != 1 {
			t.Fatalf("mail show %s: exit %d; stdout=%s stderr=%s", id, r.exit, r.stdout, r.stderr)
		}
		m := answer.Messages[0]
		return message{m.Subject, m.Body, m.VerificationStatus}
	}
	seatKey, err := awid.LoadSigningKey(filepath.Join(seat, "signing.key"))
	if err != nil {
		t.Fatal(err)
	}

	// A mail send from the seat.
	sent := sentBy(run(seat, "mail", "send", "--to-did", didOf(readerKey), "--subject", "after the move", "--body-file", bodyFile(t, "sent by the moved client")))
	if got := shown(readerHome.Root, sent.MessageID); got.Body != "sent by the moved client" || got.VerificationStatus != "verified" {
		t.Fatalf("the reader received %+v", got)
	}

	// A mail reply from the seat.
	asked := sentBy(run(readerHome.Root, "mail", "send", "--to-did", didOf(seatKey), "--subject", "a question", "--body-file", bodyFile(t, "can you read me?")))
	replied := sentBy(run(seat, "mail", "reply", asked.MessageID, "--body-file", bodyFile(t, "yes, with the moved client")))
	if replied.ConversationID != asked.ConversationID {
		t.Fatalf("the reply went to conversation %s, not %s", replied.ConversationID, asked.ConversationID)
	}
	if got := shown(readerHome.Root, replied.MessageID); got.Subject != "Re: a question" || got.Body != "yes, with the moved client" || got.VerificationStatus != "verified" {
		t.Fatalf("the reader received %+v", got)
	}

	// A retire's commands, as aweb.messaging's retire runs them with the moved
	// client: the wake registration goes, then the membership, by the route this
	// team has (the home that holds the team's key removes the certificate).
	var stdout, stderr bytes.Buffer
	if exit := runCLI([]string{"wake", "deregister", "--home", binding["instance_home"].(string), "--json"}, &stdout, &stderr); exit != 0 {
		t.Fatalf("wake deregister: exit %d; %s %s", exit, stdout.String(), stderr.String())
	}
	for name := range wakeStoreTree(t) {
		if strings.HasPrefix(name, "registry.d/") {
			t.Fatalf("the wake store still holds a registration: %s", name)
		}
	}
	certificateID := admitted["admission"].(map[string]any)["certificate_id"].(string)
	if out, err := tw.removeMember(ctx, t, w.op.home, certificateID, w.op.pin(t)); err != nil || out.Status != "revoked" {
		t.Fatalf("remove-member: %+v, %v", out, err)
	}
	if status := certificateStatus(t, ctx, tw, certificateID); status != "revoked" {
		t.Fatalf("the seat's certificate is %s, want revoked", status)
	}
}
