package main

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/awebai/aw/aweb/awconfig"
	"github.com/awebai/aw/aweb/internal/standinghome"
)

// TestMachineCheckSaysWhoAMachineAnswersTo: at a real registry, only the
// machine's own key names its person.
func TestMachineCheckSaysWhoAMachineAnswersTo(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	w := newPersonWorld(t, ctx)
	machine, machineID, _ := w.machineUnderPerson(t, ctx)
	record, err := awconfig.LoadWorktreeIdentityFrom(filepath.Join(machine.Root, standinghome.IdentityFile))
	if err != nil {
		t.Fatal(err)
	}
	previous := teamServiceResolver
	teamServiceResolver = w.Resolver
	t.Cleanup(func() { teamServiceResolver = previous })
	check := func(id, key, domain string) (answer whoAnswer, exit int) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		exit = runCLI([]string{"machine", "check", "--id", id, "--key", key, "--domain", domain, "--json"}, &stdout, &stderr)
		if err := json.NewDecoder(&stdout).Decode(&answer); err != nil {
			t.Fatalf("exit %d, %v: %s%s", exit, err, stdout.String(), stderr.String())
		}
		return answer, exit
	}
	valid := func(answer whoAnswer) bool { return answer.IdentityValid != nil && *answer.IdentityValid }

	answer, exit := check(machineID, record.DID, w.Domain)
	if exit != 0 || !valid(answer) || answer.HumanID == nil || *answer.HumanID != w.Person.StableID || answer.Kind == nil || *answer.Kind != "agent" || answer.Domain != w.Domain {
		t.Errorf("the machine: exit %d, %+v; want it to answer to %s in %s", exit, answer, w.Person.StableID, w.Domain)
	}
	if answer, exit := check(machineID, didOf(newKey(t)), w.Domain); exit != 0 || valid(answer) || answer.HumanID != nil {
		t.Errorf("another key: exit %d, %+v", exit, answer)
	}
	if answer, exit := check(machineID, record.DID, "nowhere.test"); exit != 2 || valid(answer) || answer.HumanID != nil {
		t.Errorf("a domain that nobody can look up: exit %d, %+v; want 2", exit, answer)
	}
}
