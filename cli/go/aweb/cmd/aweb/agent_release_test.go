//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/awebai/aw/aweb/awid"
	"github.com/awebai/aw/aweb/internal/standinghome"
)

// releaseScript runs the release hook of aweb.messaging on the seat of an agent,
// as the kernel does in a retire on a condition, with the real client. The
// receipt is one of a start whose agent is connected. The seat of this world
// holds the team's key itself, so the client is not told of another home for it.
const releaseScript = `
import { createHash } from "node:crypto";
import { mkdirSync, writeFileSync } from "node:fs";
const [lib, given, phase, ...not] = process.argv.slice(1);
const { SEAT_HOME, STEPS, artifactRefs, initialReceipt, withStep } = await import("file://" + lib + "/receipt.mjs");
const { runNative } = await import("file://" + lib + "/native.mjs");
const { releaseSeat } = await import("file://" + lib + "/seat-release.mjs");
const { home, client, team, certificate, did, workspace } = JSON.parse(given);
let receipt = initialReceipt({ binding_id: "0b6f0f5e-6a0e-4c4b-9a52-2c3a4f1b7d10", instance_home: home, seat_home: home + "/" + SEAT_HOME, client: { path: client }, team });
mkdirSync(artifactRefs(home).dir, { recursive: true });
for (const step of STEPS.slice(0, STEPS.indexOf("connect") + 1)) {
  const bytes = JSON.stringify(step === "connect" ? { status: "connected", team_id: team.id, aweb_url: team.api_base, workspace_id: workspace }
    : { admission: { team_id: team.id, certificate_id: certificate, member_did_key: did } });
  const path = artifactRefs(home).result(step);
  writeFileSync(path, bytes);
  receipt = withStep(receipt, step, { state: "done", attempt_key: "k", intent: { path, sha256: "0" }, result: { path, sha256: createHash("sha256").update(bytes).digest("hex") } });
}
console.log(JSON.stringify(releaseSeat({ ...process.env, OATS_INSTANCE_HOME: home, OATS_META: JSON.stringify(receipt), OATS_SETTINGS: JSON.stringify({ team_key_holder: true }),
  OATS_RELEASE_PHASE: phase, OATS_RELEASE_CONDITION: JSON.stringify({ onlyIfNothingOwed: true, not }) }, (argv, limits) => runNative(argv.filter((arg) => arg !== "--key-holder"), limits))));
`

// The release of an agent's seat on the condition that nothing is owed, from the
// hook of the messaging capability to the team's service: each asks the other
// in words that the tests of the two stand in for.
func TestReleaseOfASeatOnlyIfNothingIsOwed(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	// (The world changes the folder that the test runs in.)
	lib, err := filepath.Abs("../../../../../framework/oats-package/capabilities/aweb-messaging/lib")
	if err != nil {
		t.Fatal(err)
	}
	// With clientZoneEnv this binary is the client.
	client, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	h := newHelperWorld(t, ctx)
	stack := h.w.op.stack
	seat, mail := h.newSeat("quiet")
	signed, err := standinghome.LoadSignedService(seat, "")
	if err != nil {
		t.Fatal(err)
	}
	domain, team, err := awid.ParseTeamID(h.w.op.teamID)
	if err != nil {
		t.Fatal(err)
	}
	key, err := standinghome.LoadTeamKey(h.w.op.home, domain, team)
	if err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(seat.Root, "team-keys", domain, team+".key")
	if err := os.MkdirAll(filepath.Dir(keyPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := awid.SaveSigningKey(keyPath, key); err != nil {
		t.Fatal(err)
	}
	given, err := json.Marshal(map[string]any{
		"home": filepath.Dir(seat.Root), "client": client, "certificate": signed.Certificate.CertificateID, "did": signed.Certificate.MemberDIDKey,
		"workspace": signed.Workspace.Membership(h.w.op.teamID).WorkspaceID,
		"team":      map[string]string{"id": h.w.op.teamID, "name": team, "namespace": domain, "api_base": stack.ServerURL},
	})
	if err != nil {
		t.Fatal(err)
	}
	type lastLook struct {
		Made     bool
		Messages []struct{ ConversationID, Title, MessageID string }
	}
	release := func(args ...string) (answer struct {
		Meta struct {
			Retired  bool
			Reason   string
			LastLook *lastLook
		}
		Refused struct{ Kind, Message string }
		Warning string
	}) {
		t.Helper()
		cmd := exec.CommandContext(ctx, "node", append([]string{"--input-type=module", "-e", releaseScript, lib, string(given)}, args...)...)
		cmd.Env = append(os.Environ(), "HOME="+t.TempDir(), clientZoneEnv+"="+stack.zoneAddress(), "SSL_CERT_FILE="+stack.RegistryCAFile)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		raw, err := cmd.Output()
		if err != nil {
			t.Fatalf("%v: %s %s", err, raw, stderr.String())
		}
		t.Logf("%v: %s", args, raw)
		if err := json.Unmarshal(raw, &answer); err != nil {
			t.Fatal(err)
		}
		return answer
	}

	thread := mail("send", "--to-did", h.w.person.Person.StableID, "--subject", "The count", "--body", "It is done.").thread(t).ConversationID
	// (No organisation's folder is here, so the agents of this machine are left out of the check too.)
	check := []string{"check", "task", "agent", "thread"}
	if checked := release(check...); checked.Refused.Kind != "" || checked.Meta.Retired {
		t.Fatalf("the check of an agent that owes nothing: %+v", checked)
	}
	// A message of the person that comes while the agent stops.
	theirs := h.person("send", "--conversation-id", thread, "--body", "One more thing.").thread(t).MessageID
	for _, asked := range [][]string{{"end", "task"}, check} {
		refused := release(asked...)
		if want := `something is owed in its threads with the person: "The count" (` + thread + `): a message of the person waits`; refused.Refused.Kind != "owed" || refused.Refused.Message != want {
			t.Fatalf("%v: %+v; want %q", asked, refused, want)
		}
	}
	// Nothing was ended: the agent runs again, and answers.
	mail("reply", theirs, "--body", "Done.").thread(t)
	ended := release("end", "task")
	if !ended.Meta.Retired || ended.Meta.LastLook == nil || !ended.Meta.LastLook.Made || len(ended.Meta.LastLook.Messages) != 0 {
		t.Fatalf("the end of an agent that owes nothing: %+v", ended)
	}
	if late := h.person("send", "--conversation-id", thread, "--body", "Are you there?"); late.exit == 0 {
		t.Fatalf("the service took a mail for an agent that is gone: %s", late.stdout)
	}
}
