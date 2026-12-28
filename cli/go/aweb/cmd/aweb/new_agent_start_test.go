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
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/awebai/aw/aweb/awid"
	"github.com/awebai/aw/aweb/internal/frameworkbundle"
	"github.com/awebai/aw/aweb/internal/standinghome"
)

// newAgentWorld is an organisation on the computer of its founder, where whole
// starts and retires of agents of the team product run: the framework's own
// `spawn` and `retire`, with the real client, registry and service. No key
// holder runs until a test starts one (holdTeamKeys).
type newAgentWorld struct {
	founder foundedWorld
	team    *teamWorld
	pair    string
	env     []string
}

func newAgentsHere(t *testing.T, ctx context.Context) newAgentWorld {
	t.Helper()
	t.Setenv(standinghome.EnvVar, "")
	t.Setenv("AWEB_IDENTITY_HOME", "")
	source, err := filepath.Abs("../../../../../framework")
	if err != nil {
		t.Fatal(err)
	}
	pair := fixtureFrameworkPair(t)
	devPairCatalog(t, filepath.Join(pair, "framework"), source)
	useFramework(t, newOrgClient(t).framework)
	founder := newFoundedWorld(t, ctx)
	world := scheduleIn(t, ctx, founder, source, filepath.Join(pair, "framework"))
	selection, _ := selectedFounder(t, founder)
	person := noKeychain(t, selection.ID, selection.Domain, &bytes.Buffer{})
	person.Terminal = func() error { return nil }
	person.Confirm = func(string) (bool, error) { return true, nil }
	if out, err := executeMachineAdd(ctx, person, selection.Registry, founder.stack.TXTResolver()); err != nil {
		t.Fatalf("add the machine: %+v, %v", out, err)
	}
	key, err := standinghome.LoadTeamKey(founder.home, founder.domain, "product")
	if err != nil {
		t.Fatal(err)
	}
	stack := founder.stack
	stack.RegistryURL = founder.pin
	registry := awid.NewAWIDRegistryClient(stack.RegistryHTTPClient(t), stack.TXTResolver())
	if err := registry.Resolver.TrustRegistryOrigin(stack.RegistryURL); err != nil {
		t.Fatal(err)
	}
	harness := canonicalDir(t)
	writeFileMode(t, filepath.Join(harness, "claude"), "#!/bin/sh\nexec sleep 30\n", 0o755)
	env := append(os.Environ(), clientZoneEnv+"="+stack.zoneAddress(), "OATS_HOME_DIR="+canonicalDir(t), "PATH="+harness+":"+os.Getenv("PATH"))
	return newAgentWorld{founder: founder, pair: pair, env: append(env, world.mirror...),
		team: &teamWorld{stack: stack, registry: registry, domain: founder.domain, team: "product", teamID: awid.BuildTeamID(founder.domain, "product"), teamKey: key}}
}

// frameworkRun is one run of the framework's command. OK is how it ended: not
// each command's answer says it.
type frameworkRun struct {
	OK             bool
	Error          struct{ Code, Message string }
	stdout, stderr string
}

func (w newAgentWorld) run(t *testing.T, ctx context.Context, args ...string) frameworkRun {
	t.Helper()
	command := exec.CommandContext(ctx, "node", append([]string{filepath.Join(w.pair, "framework", frameworkbundle.LauncherName)}, append(args, "--json")...)...)
	command.Env, command.Dir = w.env, w.founder.directory
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	err := command.Run()
	var exited *exec.ExitError
	if err != nil && !errors.As(err, &exited) {
		t.Fatalf("run %v: %v", args, err)
	}
	run := frameworkRun{stdout: stdout.String(), stderr: stderr.String()}
	if json.Unmarshal(stdout.Bytes(), &run) != nil {
		t.Fatalf("%v answered, %v: %s\n%s", args, err, stdout.String(), stderr.String())
	}
	run.OK = err == nil
	return run
}

// spawn starts a new agent called name and launches nothing.
func (w newAgentWorld) spawn(t *testing.T, ctx context.Context, name string) frameworkRun {
	t.Helper()
	return w.run(t, ctx, "spawn", "reviewer", "--team", "product", "--name", name, "--no-launch")
}

func (w newAgentWorld) home(name string) string {
	return filepath.Join(w.founder.directory, "agents", "reviewer", "instances", name)
}

// memberships are the certificates that the registry has for the name: how
// many are active, and how many ended.
func (w newAgentWorld) memberships(t *testing.T, ctx context.Context, name string) (active, ended int) {
	t.Helper()
	listed, err := w.team.registry.ListCertificates(ctx, w.team.stack.RegistryURL, w.team.domain, w.team.team, false, w.team.teamKey)
	if err != nil {
		t.Fatal(err)
	}
	for _, certificate := range listed {
		switch {
		case certificate.Alias != name:
		case certificate.RevokedAt == "":
			active++
		default:
			ended++
		}
	}
	return active, ended
}

// A start that fails with a clear no leaves nothing: no home, and no member
// that nobody can use, also when the key holder comes later. The name is free
// for the next start.
func TestAStartOfANewAgentThatIsRefusedLeavesNothing(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	w := newAgentsHere(t, ctx)
	refused := func(name, says string) {
		t.Helper()
		run := w.spawn(t, ctx, name)
		if run.OK || !strings.Contains(run.Error.Message, says) {
			t.Fatalf("the start of %s: %+v", name, run)
		}
		if strings.Contains(run.Error.Message, "INCOMPLETE") {
			t.Errorf("the start of %s is not undone: %s", name, run.Error.Message)
		}
		requireNoFile(t, w.home(name))
	}

	// No key holder has ever asked for this team's requests.
	refused("early", "No key holder has ever asked for the requests of product")
	holdTeamKeys(t, ctx, w.founder.stack.TXTResolver())
	// The holder admits this one, so it has asked: it was not given the request
	// of the start that gave up.
	if run := w.spawn(t, ctx, "one"); !run.OK {
		t.Fatalf("a start with a key holder: %+v", run)
	}
	if active, ended := w.memberships(t, ctx, "one"); active != 1 || ended != 0 {
		t.Fatalf("%d active members named one, %d that ended", active, ended)
	}
	if active, ended := w.memberships(t, ctx, "early"); active+ended != 0 {
		t.Fatalf("the start that gave up: %d active members, %d that ended", active, ended)
	}
	if run := w.spawn(t, ctx, "early"); !run.OK {
		t.Fatalf("its name, started again: %+v", run)
	}

	// An agent on another computer has the name.
	member(t, ctx, w.team, "elsewhere")
	for range 2 {
		refused("elsewhere", "is already called elsewhere")
	}
	if active, ended := w.memberships(t, ctx, "elsewhere"); active != 1 || ended != 0 {
		t.Fatalf("%d active members named elsewhere, %d that ended", active, ended)
	}

	for _, name := range []string{"one", "early"} {
		if run := w.run(t, ctx, "retire", name); !run.OK {
			t.Fatalf("retire %s: %+v", name, run)
		}
		requireNoFile(t, w.home(name))
		if active, ended := w.memberships(t, ctx, name); active != 0 || ended != 1 {
			t.Fatalf("after its retire: %d active members named %s, %d that ended", active, name, ended)
		}
	}
}
