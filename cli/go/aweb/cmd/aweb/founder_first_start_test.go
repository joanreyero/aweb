//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/awebai/aw/aweb/awid"
	"github.com/awebai/aw/aweb/internal/orgcreate"
	"github.com/awebai/aw/aweb/internal/personlocal"
	"github.com/awebai/aw/aweb/internal/standinghome"
	"github.com/awebai/aw/aweb/internal/wakeservice"
)

const founderFirstStartScript = `
import { spawnSync } from "node:child_process";
const [pair, module, team, home, name, shortenWait, founderHome] = process.argv.slice(1);
const { enterFrameworkPair } = await import("file://" + pair + "/lib/framework-pair.mjs");
const { seatSettings } = await import("file://" + pair + "/lib/seat-settings.mjs");
const { HOOK_BUDGET_MS, startSeat } = await import(module);
enterFrameworkPair();
const { settings, person } = seatSettings({ slots: { messaging: "aweb.messaging" }, defaultTeam: { team } });
// A start asks the team's key holder. founderHome gives it the setting of an agent that the founder home on
// its machine admitted, as starts there did before.
if (founderHome === "true") { delete settings.team_key_holder; settings.team_founder_home = person.founder_home; }
const env = {
  OATS_SETTINGS: JSON.stringify(settings),
  OATS_SETTINGS_ORIGINS: JSON.stringify(Object.fromEntries(Object.keys(settings).map((key) => ["/" + key, { kind: "host" }]))),
  OATS_HARNESS: "claude", OATS_DEFAULT_TEAM_ID: team, OATS_INSTANCE: name, OATS_INSTANCE_HOME: home, OATS_SOUL_ID: "aweb/agent",
};
let elapsed = 0;
const commands = [];
let receipt;
const result = startSeat({ env, now: () => Date.now() + elapsed, publish: (current) => { receipt = current; }, run: ([client, ...args], { timeoutMs }) => {
  commands.push(args);
  const done = spawnSync(client, args, { encoding: "utf8", timeout: timeoutMs });
  if (done.error) throw done.error;
  const json = JSON.parse(done.stdout);
  // Check a genuine waiting response from the service, then exhaust the hook's budget without waiting out the clock.
  if (shortenWait === "true" && json.error?.code === "key_holder_waiting") elapsed = HOOK_BUDGET_MS;
  return { status: done.status, json, stdout: done.stdout };
} });
console.log(JSON.stringify({ result, receipt, raw: receipt, settings, commands }));
`

// founderRetireScript retires the seat a start left in home, as the kernel
// does: the receipt as OATS_META and the settings that the start's home
// records, with the real client. So a seat leaves the way it was admitted.
const founderRetireScript = `
import { spawnSync } from "node:child_process";
const [pair, module, home, receipt, settings] = process.argv.slice(1);
const { enterFrameworkPair } = await import("file://" + pair + "/lib/framework-pair.mjs");
const { retireSeat } = await import(module);
enterFrameworkPair();
const commands = [];
const answer = retireSeat({ OATS_SETTINGS: settings, OATS_INSTANCE_HOME: home, OATS_META: receipt }, ([client, ...args], { timeoutMs, maxBytes }) => {
  commands.push(args);
  const done = spawnSync(client, args, { encoding: "utf8", timeout: timeoutMs, maxBuffer: maxBytes });
  if (done.error) throw done.error;
  let json = null;
  try { json = JSON.parse(done.stdout); } catch { /* an answer that is not JSON */ }
  return { status: done.status, json, stdout: done.stdout };
});
console.log(JSON.stringify({ ...answer, commands }));
`

// Every start of a new agent asks the team's key holder, also on the founder's
// computer, where the team's key is.
func TestFoundersFirstOrganisationStartUsesTheHolder(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	founder, team, selection := foundedToStart(t, ctx)
	resolver := founder.stack.TXTResolver()
	start := founderSeatStart(t, ctx, founder, team, nil)

	// Keep the person's signer open across the holder's exclusive founder-home
	// operation, as a long-running mail command would.
	signer, err := orgcreate.OpenFounderPerson(ctx, selection.Home, selection.Domain)
	if err != nil {
		t.Fatal(err)
	}
	defer signer.Close()

	// The holder signs through the published service. The fixture exercises the
	// protocol with the founder, enrolled machine and holder under one test account.
	stop := holdTeamKeys(t, ctx, resolver)
	first := start("founder-first", "false", routeKeyHolder)
	if !first.Result.OK || first.Receipt.Steps["connect"].State != "done" || first.Receipt.Binding["person"] != selection.ID {
		t.Fatalf("first seat: %+v", first)
	}
	if did, _, err := signer.Sign([]byte("after the holder admitted the seat"), "check the retained founder signer"); err != nil || did != signer.DIDKey {
		t.Fatalf("founder signer after admission: %s, %v", did, err)
	}
	// Another has the name: the holder let nobody in, and the start's own
	// rollback clears its home.
	refused := start("founder-first", "false", routeKeyHolder)
	refused.requireUnconnected(t, nameTaken)
	if cleared := founderSeatRetire(t, ctx, founder, refused); !cleared.Meta.Retired || len(cleared.Commands) != 1 {
		t.Fatalf("the rollback of a start with a used name: %+v", cleared)
	}
	stop()
	waiting := start("founder-next", "true", routeKeyHolder)
	waiting.requireUnconnected(t, codeKeyHolderWaiting)
	if !strings.Contains(waiting.Result.Message, "Waiting for") {
		t.Fatalf("waiting diagnostic: %s", waiting.Result.Message)
	}

	// Retire, with the real client, asks the holder the same request again.
	// Unanswered, no client result settles it: the home is kept, so that a
	// certificate the holder signs later is not left without its seat.
	kept := founderSeatRetire(t, ctx, founder, waiting)
	if kept.Meta.Retired || kept.Meta.Reason != "seat_admission_unsettled" || !strings.Contains(kept.Warning, "Waiting for") {
		t.Fatalf("retire of an unanswered start: %+v", kept)
	}
	if _, err := os.Stat(filepath.Join(waiting.Home, ".aweb-seat-binding-v1")); err != nil {
		t.Fatalf("retire of an unanswered start kept no receipt: %v", err)
	}
	// Once the holder answers the same request, while it lasts, retire
	// settles: the admitted seat leaves through the holder.
	holdTeamKeys(t, ctx, resolver)
	var retired founderRetired
	for until := time.Now().Add(40 * time.Second); time.Now().Before(until); time.Sleep(time.Second) {
		if retired = founderSeatRetire(t, ctx, founder, waiting); retired.Meta.Retired || retired.Meta.Reason != "seat_admission_unsettled" {
			break
		}
	}
	if !retired.Meta.Retired {
		t.Fatalf("retire once the holder answers: %+v", retired)
	}
}

// foundedToStart is a new organisation whose founder added this machine and
// whose service knows its ordinary team, so that an agent can start here once
// a key holder runs (holdTeamKeys).
func foundedToStart(t *testing.T, ctx context.Context) (founder foundedWorld, team string, selection personlocal.Selection) {
	t.Helper()
	t.Setenv(standinghome.EnvVar, "")
	t.Setenv("AWEB_IDENTITY_HOME", "")
	founder = newFoundedWorld(t, ctx)
	resolver := founder.stack.TXTResolver()
	selection, _ = selectedFounder(t, founder)
	person := noKeychain(t, selection.ID, selection.Domain, &bytes.Buffer{})
	person.Terminal = func() error { return nil }
	confirmations := 0
	person.Confirm = func(string) (bool, error) { confirmations++; return true, nil }
	machine, err := executeMachineAdd(ctx, person, selection.Registry, resolver)
	if err != nil || machine.Status != "added" || machine.HumanID != selection.ID || confirmations != 1 {
		t.Fatalf("founder's enrollment: %+v, %v, %d confirmations", machine, err, confirmations)
	}
	team = awid.BuildTeamID(founder.domain, orgcreate.MainTeam)
	authority := founderTeamAuthority(founder.home, resolver)
	if _, err := registerTeamWithService(ctx, team, founder.stack.ServerURL, resolver, authority); err != nil {
		t.Fatal(err)
	}
	if _, err := setTeamServer(ctx, orgcreate.MainTeam, founder.domain, founder.stack.ServerURL, resolver, authority); err != nil {
		t.Fatal(err)
	}
	return founder, team, selection
}

// holdTeamKeys runs the key holder of this person's teams until the test ends,
// or until the returned stop.
func holdTeamKeys(t *testing.T, ctx context.Context, resolver awid.TXTResolver) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); newTeamKeyHolder(resolver, t.Logf).run(ctx) }()
	stop = func() { cancel(); <-done }
	t.Cleanup(stop)
	return stop
}

// The way a start's agent is let into its team: by the team's key holder, as
// every start's own settings say, or by the founder home on this computer, as
// starts there did before and a host's explicit setting still does.
const (
	routeKeyHolder   = "key_holder"
	routeFounderHome = "founder_home"
)

// An agent that the founder home on its machine let in, before every start
// asked the key holder, still leaves by that home, with no key holder running.
func TestAnAgentTheFounderHomeAdmittedRetiresByIt(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	founder, team, _ := foundedToStart(t, ctx)
	agent := founderSeatStart(t, ctx, founder, team, nil)("before", "false", routeFounderHome)
	if !agent.Result.OK || agent.Receipt.Steps["connect"].State != "done" {
		t.Fatalf("the agent that the founder home admits: %+v", agent)
	}
	retired := founderSeatRetire(t, ctx, founder, agent)
	if !retired.Meta.Retired || retired.Warning != "" {
		t.Fatalf("its retire: %+v", retired)
	}
	for _, command := range retired.Commands {
		if slices.Contains(command, "--key-holder") {
			t.Fatalf("its retire asked the key holder: %v", command)
		}
	}
	if !slices.ContainsFunc(retired.Commands, func(command []string) bool { return slices.Contains(command, "--founder-home") }) {
		t.Fatalf("its retire did not use the founder home: %v", retired.Commands)
	}
	if ended := certificatesNamed(t, ctx, founder, "before"); len(ended) != 1 || ended[0].RevokedAt == "" {
		t.Fatalf("the registry has %+v of it", ended)
	}
}

// certificatesNamed are the certificates that the founder's ordinary team has
// for the name, the revoked ones too.
func certificatesNamed(t *testing.T, ctx context.Context, founder foundedWorld, name string) []awid.RegistryCertificate {
	t.Helper()
	main, _, done, err := founderTeamController(founder.home, founder.stack.TXTResolver())(ctx, founder.domain, orgcreate.MainTeam)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	listed, err := main.registry.ListCertificates(ctx, main.pin, founder.domain, orgcreate.MainTeam, false, main.key)
	if err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(listed, func(certificate awid.RegistryCertificate) bool { return certificate.Alias != name })
}

func founderSeatStart(t *testing.T, ctx context.Context, founder foundedWorld, team string, prepare func(*exec.Cmd, ...string)) func(string, string, string) firstFounderStart {
	t.Helper()
	framework := filepath.Join(fixtureFrameworkPair(t), "framework")
	module, err := filepath.Abs("../../../../../framework/oats-package/capabilities/aweb-messaging/lib/seat-start.mjs")
	if err != nil {
		t.Fatal(err)
	}
	return func(name, shortenWait, route string) firstFounderStart {
		t.Helper()
		home := canonicalDir(t)
		if err := os.WriteFile(filepath.Join(home, "instance.json"), []byte(`{"resolutionRevision":"rev-1"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		node := exec.CommandContext(ctx, "node", "--input-type=module", "-e", founderFirstStartScript,
			framework, "file://"+module, team, home, name, shortenWait, strconv.FormatBool(route == routeFounderHome))
		node.Dir = founder.directory
		node.Env = append(os.Environ(), clientZoneEnv+"="+founder.stack.zoneAddress())
		node.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if prepare != nil {
			prepare(node, framework, founder.directory, home)
		}
		var stderr bytes.Buffer
		node.Stderr = &stderr
		raw, err := node.Output()
		var answer firstFounderStart
		if err != nil || json.Unmarshal(raw, &answer) != nil {
			t.Fatalf("spawn %s: %v\n%s\n%s", name, err, raw, stderr.String())
		}
		admitted := false
		for _, command := range answer.Commands {
			if !slices.Contains(command, "add-member") {
				if slices.Contains(command, "--founder-home") {
					t.Fatalf("unexpected admission route: %v", command)
				}
				continue
			}
			want, other := "--key-holder", "--founder-home"
			if route == routeFounderHome {
				want, other = other, want
			}
			if !slices.Contains(command, want) || slices.Contains(command, other) {
				t.Fatalf("unexpected admission route for %s: %v", route, command)
			}
			admitted = true
		}
		if answer.Result.OK && !admitted {
			t.Fatalf("no admission command for %s: %v", route, answer.Commands)
		}
		answer.Home = home
		return answer
	}

}

// founderSeatRetire retires the seat that start left, with the real client.
func founderSeatRetire(t *testing.T, ctx context.Context, founder foundedWorld, start firstFounderStart) founderRetired {
	t.Helper()
	framework := filepath.Join(fixtureFrameworkPair(t), "framework")
	module, err := filepath.Abs("../../../../../framework/oats-package/capabilities/aweb-messaging/lib/seat-retire.mjs")
	if err != nil {
		t.Fatal(err)
	}
	node := exec.CommandContext(ctx, "node", "--input-type=module", "-e", founderRetireScript,
		framework, "file://"+module, start.Home, string(start.Raw), string(start.Settings))
	node.Dir = founder.directory
	node.Env = append(os.Environ(), clientZoneEnv+"="+founder.stack.zoneAddress())
	node.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	var stderr bytes.Buffer
	node.Stderr = &stderr
	raw, err := node.Output()
	var answer founderRetired
	if err != nil || json.Unmarshal(raw, &answer) != nil {
		t.Fatalf("retire %s: %v\n%s\n%s", start.Home, err, raw, stderr.String())
	}
	return answer
}

type founderRetired struct {
	Meta struct {
		Retired bool
		Reason  string
	}
	Warning  string
	Commands [][]string
}

type firstFounderStart struct {
	Result struct {
		OK            bool
		Code, Message string
	}
	Receipt struct {
		Binding map[string]any
		Steps   map[string]struct{ State string }
	}
	Commands [][]string
	Raw      json.RawMessage
	// Settings are the ones the start ran with; its retire runs with them.
	Settings json.RawMessage
	Home     string `json:"-"`
}

func (s firstFounderStart) requireUnconnected(t *testing.T, code string) {
	t.Helper()
	if s.Result.OK || s.Result.Code != code || s.Receipt.Steps["admit"].State != "intended" || s.Receipt.Steps["connect"].State != "unstarted" {
		t.Fatalf("expected %s without connection: %+v", code, s)
	}
}

func TestFounderHolderSetupDiagnostic(t *testing.T) {
	const byHand = "aweb wake run --framework-node NODE"
	for _, c := range []struct {
		cannot      error
		says, never []string
	}{
		{errors.New("the service could not start"), []string{"including yours", "aweb wake service install", "aweb machine add"}, []string{"aweb wake run"}},
		// No service can be installed: only what the refusal itself says works.
		{refuse(wakeservice.CodeUnsupported, "no service manager, so run %s", byHand), []string{"including yours", byHand}, []string{"aweb wake service install", "aweb machine add"}},
	} {
		var said bytes.Buffer
		startKeyHolder(context.Background(), func() (wakeservice.Service, error) { return wakeservice.Service{}, c.cannot }, &said)
		for _, expected := range c.says {
			if !strings.Contains(said.String(), expected) {
				t.Fatalf("missing %q in %q", expected, said.String())
			}
		}
		for _, wrong := range c.never {
			if strings.Contains(said.String(), wrong) {
				t.Fatalf("%q does not work here: %q", wrong, said.String())
			}
		}
	}
}
