//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/awebai/aw/aweb/internal/orgcreate"
	"github.com/awebai/aw/aweb/internal/standinghome"
)

// The founder's home let these agents in, with the team's key that it held.
// The key is then on another computer, whose key holder ends each agent that
// asks with its own key; while nobody answers, the agent's home is kept.
func TestRetireAgentsOnceTheTeamsKeyMovedToAnotherComputer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	t.Setenv(standinghome.EnvVar, "")
	t.Setenv("AWEB_IDENTITY_HOME", "")
	const presenceTTL = 40 * time.Second
	founder, team := founderInTheirTeam(t, ctx, "AWEB_PRESENCE_TTL_SECONDS=40")
	resolver := founder.stack.TXTResolver()
	start := founderSeatStart(t, ctx, founder, team, nil)
	agent := func(name string) firstFounderStart {
		t.Helper()
		started := start(name, "false", routeFounderHome)
		if !started.Result.OK || started.Receipt.Steps["connect"].State != "done" {
			t.Fatalf("the start of %s: %+v", name, started)
		}
		return started
	}
	first, second, keyless := agent("first"), agent("second"), agent("keyless")
	connected := time.Now()
	settings := recordedSettings(t, ctx, founder, team)
	var recorded struct {
		FounderHome string `json:"team_founder_home"`
	}
	if err := json.Unmarshal([]byte(settings), &recorded); err != nil || recorded.FounderHome != founder.home {
		t.Fatalf("the settings of a start by the founder's home: %s, %v", settings, err)
	}
	status := teamStatusOf(t, ctx, founder)
	seat := func(s firstFounderStart) string { return s.Receipt.Binding["seat_home"].(string) }

	// Another founder home stands for the one on the other computer.
	elsewhere := filepath.Join(filepath.Dir(founder.home), "another-computer")
	if out, err := exec.CommandContext(ctx, "cp", "-a", founder.home, elsewhere).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if err := os.Remove(standinghome.TeamKeyPath(founder.home, founder.domain, orgcreate.MainTeam)); err != nil {
		t.Fatal(err)
	}

	// The other computer is off.
	if kept := recordedSeatRetire(t, ctx, founder, settings, first); kept.Meta.Retired || kept.Meta.Reason != "seat_workspace_unsettled" ||
		!strings.Contains(kept.Warning, "home and its retirement evidence are kept") || status(admittedCertificate(t, first)) != "active" {
		t.Fatalf("retire while no key holder answers: %+v", kept)
	}

	// What a retire of an earlier version asks is refused before it ends
	// anything, so the next retire can end the agent.
	refused := func(run commandRun, code, says string) {
		t.Helper()
		var answer struct {
			Error struct{ Code, Message string }
		}
		if err := json.Unmarshal(run.stdout, &answer); err != nil || run.exit == 0 || answer.Error.Code != code || !strings.Contains(answer.Error.Message, says) {
			t.Fatalf("exit %d, want %s with %q: %s%s", run.exit, code, says, run.stdout, run.stderr)
		}
	}
	retireBy := func(as, of firstFounderStart, controller ...string) commandRun {
		return runCommandLine(t, resolver, seat(as), append([]string{"workspace", "delete", connectedWorkspace(t, of), "--retire-member", "--expect-certificate", admittedCertificate(t, of)}, controller...)...)
	}
	refused(retireBy(second, second, "--founder-home", founder.home), "controller_key_missing", "holds no key for team "+team)

	holdTeamKeys(t, ctx, founder)

	// With its own key an agent ends itself, and nobody else. What `first`
	// asked still waits, so the key holder can end it from now on.
	refused(retireBy(second, keyless, "--key-holder"), "not_own_workspace", "is not this home's own workspace")
	refused(runCommandLine(t, resolver, seat(second), "id", "team", "leave", "--team", orgcreate.MainTeam, "--namespace", founder.domain,
		"--cert-id", admittedCertificate(t, keyless), "--service", founder.stack.ServerURL, "--key-holder"), codeSeatBindingUnavailable, "not readable by this DID")
	for _, s := range []firstFounderStart{second, keyless} {
		if held := status(admittedCertificate(t, s)); held != "active" {
			t.Fatalf("a membership that nobody ended: %s", held)
		}
	}

	for _, s := range []firstFounderStart{first, second} {
		if retired := recordedSeatRetire(t, ctx, founder, settings, s); !retired.Meta.Retired || status(admittedCertificate(t, s)) != "revoked" {
			t.Fatalf("retire through the key holder: %+v", retired)
		}
	}

	// An agent whose own key is lost can ask nobody: the answer names what
	// the team's key ends it with, and the next retire does the rest.
	certificate := admittedCertificate(t, keyless)
	if err := os.Remove(filepath.Join(seat(keyless), "signing.key")); err != nil {
		t.Fatal(err)
	}
	command := "aweb id team remove-member --team " + orgcreate.MainTeam + " --namespace " + founder.domain + " --cert-id " + certificate + " --founder-home "
	if kept := recordedSeatRetire(t, ctx, founder, settings, keyless); kept.Meta.Retired || status(certificate) != "active" ||
		!strings.Contains(kept.Refusal, "its key is gone from the home") || !strings.Contains(kept.Refusal, "`"+command+"<the home with the team's key>`") {
		t.Fatalf("retire of an agent without its key: %+v", kept)
	}
	var stdout, stderr bytes.Buffer
	if exit := runCLI(append(append(strings.Fields(command)[1:], elsewhere), "--json"), &stdout, &stderr); exit != 0 || status(certificate) != "revoked" {
		t.Fatalf("exit %d of the command that the retire named: %s%s", exit, stdout.Bytes(), stderr.Bytes())
	}
	time.Sleep(time.Until(connected.Add(presenceTTL + 3*time.Second)))
	if retired := recordedSeatRetire(t, ctx, founder, settings, keyless); !retired.Meta.Retired {
		t.Fatalf("retire once its membership has ended: %+v", retired)
	}
}

// connectedWorkspace is the workspace that a seat start's connect recorded,
// read from the result file its receipt pins.
func connectedWorkspace(t *testing.T, start firstFounderStart) string {
	t.Helper()
	var receipt struct {
		Steps struct {
			Connect struct {
				Result struct{ Path string }
			}
		}
	}
	if err := json.Unmarshal(start.Raw, &receipt); err != nil || receipt.Steps.Connect.Result.Path == "" {
		t.Fatalf("the receipt pins no connect result: %v", err)
	}
	raw, err := os.ReadFile(receipt.Steps.Connect.Result.Path)
	var result struct {
		WorkspaceID string `json:"workspace_id"`
	}
	if err != nil || json.Unmarshal(raw, &result) != nil || result.WorkspaceID == "" {
		t.Fatalf("connect result %s: %v", raw, err)
	}
	return result.WorkspaceID
}
