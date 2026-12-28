//go:build unix

package main

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/awebai/aw/aweb/awconfig"
	"github.com/awebai/aw/aweb/awid"
	"github.com/awebai/aw/aweb/internal/orgcreate"
	"github.com/awebai/aw/aweb/internal/personlocal"
	"github.com/awebai/aw/aweb/internal/registrysel"
	"github.com/awebai/aw/aweb/internal/standinghome"
)

// serviceTeamWorld is one computer with one person selected, the founder of an
// organisation at a domain of their own, who also joins a team of an
// organisation that a service made and whose keys the service holds.
type serviceTeamWorld struct {
	founded   foundedWorld
	service   *hostedSeatService
	made      madeOnSite
	selection personlocal.Selection
	// own is the team of the person's own domain, and theirs the service's.
	own, theirs string
	invitation  string
}

func newServiceTeamWorld(t *testing.T, ctx context.Context) serviceTeamWorld {
	t.Helper()
	noHomeSelected(t)
	service := newHostedSeatService(t)
	founded := newFoundedWorld(t, ctx, "AW_COMMAND_SERVER_PUBLIC_ORIGIN="+service.origin, "AWID_RATE_LIMITS=namespace_get=1000")
	service.inFrontOf(founded.stack.ServerListenerURL)
	resolver := founded.stack.TXTResolver()
	previousTeam, previousIdentity := teamServiceResolver, identityPinResolver
	teamServiceResolver, identityPinResolver = resolver, resolver
	t.Cleanup(func() { teamServiceResolver, identityPinResolver = previousTeam, previousIdentity })

	selection, _ := selectedFounder(t, founded)
	record, err := awconfig.LoadHumanRecord(selection.Domain, selection.ID)
	if err != nil {
		t.Fatal(err)
	}
	person := noKeychain(t, selection.ID, selection.Domain, &bytes.Buffer{})
	person.Terminal = func() error { return nil }
	person.Confirm = func(string) (bool, error) { return true, nil }
	machine, err := executeMachineAdd(ctx, person, selection.Registry, resolver)
	if err != nil {
		t.Fatalf("add the machine: %+v, %v", machine, err)
	}
	root, err := machineHomePath()
	if err != nil {
		t.Fatal(err)
	}
	self, err := loadStandingIdentity(resolvedHome(t, root), resolver)
	if err != nil {
		t.Fatal(err)
	}

	w := serviceTeamWorld{founded: founded, service: service, selection: selection, own: awid.BuildTeamID(founded.domain, orgcreate.MainTeam)}
	serve := func(team, domain string, authority teamAuthoritySource) {
		t.Helper()
		if _, err := registerTeamWithService(ctx, awid.BuildTeamID(domain, team), service.base, resolver, authority); err != nil {
			t.Fatalf("register %s of %s with its service: %v", team, domain, err)
		}
		if _, err := setTeamServer(ctx, team, domain, service.base, resolver, authority); err != nil {
			t.Fatalf("publish the server of %s of %s: %v", team, domain, err)
		}
	}
	serve(orgcreate.MainTeam, founded.domain, founderTeamAuthority(founded.home, resolver))

	w.made = makeOnSite(t, ctx, founded, siteMember{id: selection.ID, key: record.DIDKey, issuer: founded.person.Domain, pin: founded.pin,
		namespaceKey: founded.person.NamespaceKey, resolver: resolver}, "globex")
	w.theirs = awid.BuildTeamID(w.made.domain, orgcreate.MainTeam)
	registry, err := registrysel.Client(resolver, w.made.pin)
	if err != nil {
		t.Fatal(err)
	}
	teamKey := w.made.keys[orgcreate.MainTeam]
	serve(orgcreate.MainTeam, w.made.domain, func(_ context.Context, domain, name string) (teamAuthority, error) {
		return teamAuthority{
			team: controlledTeam{domain: domain, name: name, teamID: awid.BuildTeamID(domain, name), pin: w.made.pin, registry: registry}, key: teamKey,
			read: func(ctx context.Context, client *awid.RegistryClient, pin string) (*awid.RegistryTeam, error) {
				return client.GetTeam(ctx, pin, domain, name, teamKey)
			},
			close: func() {},
		}, nil
	})
	service.holds(w.theirs, machine.ID, self.record.DID, selection.ID, func(ctx context.Context, seatKey, name string) (*awid.TeamCertificate, error) {
		certificate, err := awid.SignTeamCertificate(teamKey, awid.TeamCertificateFields{Team: w.theirs, MemberDIDKey: seatKey, Alias: name, IdentityScope: awid.IdentityModeLocal})
		if err != nil {
			return nil, err
		}
		return certificate, w.made.registry.RegisterCertificate(ctx, w.made.pin, w.made.domain, orgcreate.MainTeam, certificate, teamKey)
	}, func(ctx context.Context, certificateID string) error {
		return w.made.registry.RevokeCertificate(ctx, w.made.pin, w.made.domain, orgcreate.MainTeam, certificateID, teamKey)
	})

	certificate, err := awid.DecodeTeamCertificateHeader(w.made.certificates[w.theirs])
	if err != nil {
		t.Fatal(err)
	}
	people := http.HandlerFunc((&hostedCloud{t: t, origin: service.origin, person: selection.ID, key: record.DIDKey, team: w.theirs,
		certificateID: certificate.CertificateID, name: certificate.Alias}).serve)
	service.people.Store(&people)
	w.invitation = hostedToken(t, service.base)
	return w
}

// recordsWhoHoldsTheKey requires the person's record of teamID to say that the
// team's service holds its key, or to say nothing.
func recordsWhoHoldsTheKey(t *testing.T, person personlocal.Selection, teamID string, service bool) {
	t.Helper()
	dir, err := awconfig.HumanRecordDir(person.Domain, person.ID)
	if err != nil {
		t.Fatal(err)
	}
	state, err := awconfig.LoadTeamStateFromIdentityHome(dir)
	if err != nil || state.Membership(teamID) == nil || state.Membership(teamID).ServiceHoldsKey != service {
		t.Fatalf("the person's record of %s: %+v, %v; want service_holds_key %v", teamID, state, err, service)
	}
}

// forgets takes what the person's record says of who holds teamID's key out of
// it: a membership that an aweb before this one recorded.
func (w serviceTeamWorld) forgets(t *testing.T, teamID string) {
	t.Helper()
	dir, err := awconfig.HumanRecordDir(w.selection.Domain, w.selection.ID)
	if err != nil {
		t.Fatal(err)
	}
	state, err := awconfig.LoadTeamStateFromIdentityHome(dir)
	if err != nil {
		t.Fatal(err)
	}
	state.Membership(teamID).ServiceHoldsKey = false
	if err := awconfig.SaveTeamStateToIdentityHome(dir, state); err != nil {
		t.Fatal(err)
	}
}

// startReads is what a start in teamID is told of whether its service holds
// its key.
func (w serviceTeamWorld) startReads(t *testing.T, ctx context.Context, teamID string) bool {
	t.Helper()
	domain, name, err := awid.ParseTeamID(teamID)
	if err != nil {
		t.Fatal(err)
	}
	_, person, err := selectedExport(ctx, noKeychain(t, "", "", &bytes.Buffer{}), domain, name, "")
	if err != nil {
		t.Fatal(err)
	}
	return person.HostedTeam
}

// joins has the person join the service's team with its invitation.
func (w serviceTeamWorld) joins(t *testing.T) string {
	t.Helper()
	atTerminal(t, nil)
	said, err := runJoin(t, w.invitation+"\n12345678\n", "--address", "bea@example.test")
	if err != nil {
		t.Fatalf("join the service's team: %v\n%s", err, said)
	}
	return said
}

// One computer and one person, who is in a team of a service and in a team of
// their own domain. A start in each goes to whoever holds that team's key, and
// not where the person's sign-in would say.
func TestAStartAsksWhoeverHoldsItsTeamsKey(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	w := newServiceTeamWorld(t, ctx)
	w.joins(t)
	recordsWhoHoldsTheKey(t, w.selection, w.theirs, true)
	recordsWhoHoldsTheKey(t, w.selection, w.own, false)
	releasedClientsReadTheTeam(t, w.selection, w.theirs)

	// A membership that an older aweb recorded says nothing of the key, and a
	// start in the team goes as it did. The same join again records it.
	w.forgets(t, w.theirs)
	if w.startReads(t, ctx, w.theirs) {
		t.Fatal("a start is told that a service holds the key, and nothing recorded it")
	}
	w.joins(t)
	recordsWhoHoldsTheKey(t, w.selection, w.theirs, true)
	if !w.startReads(t, ctx, w.theirs) || w.startReads(t, ctx, w.own) {
		t.Fatal("a start is not told which of the two teams' keys a service holds")
	}

	in := func(team, name, route string) firstFounderStart {
		t.Helper()
		started := founderSeatStart(t, ctx, w.founded, team, nil)(name, "false", route)
		if !started.Result.OK || started.Receipt.Steps["connect"].State != "done" || started.Receipt.Binding["person"] != w.selection.ID {
			t.Fatalf("a start in %s: %+v after %q", team, started.Result, started.Commands)
		}
		return started
	}

	in(w.theirs, "theirs", routeService)
	if seats := w.service.seats(); len(seats) != 1 || seats[0] != "theirs" {
		t.Fatalf("the service let in %q", seats)
	}
	in(w.own, "own-here", routeFounderHome)

	// The key of the person's own team is on another computer from here on,
	// whose key holder answers.
	elsewhere := filepath.Join(filepath.Dir(w.founded.home), "elsewhere")
	if out, err := exec.Command("cp", "-a", w.founded.home, elsewhere).CombinedOutput(); err != nil {
		t.Fatalf("copy the founder home: %v: %s", err, out)
	}
	if err := os.Remove(standinghome.TeamKeyPath(w.founded.home, w.founded.domain, orgcreate.MainTeam)); err != nil {
		t.Fatal(err)
	}
	holderCtx, stop := context.WithCancel(ctx)
	held := make(chan struct{})
	go func() { defer close(held); newTeamKeyHolder(w.founded.stack.TXTResolver(), t.Logf).run(holderCtx) }()
	defer func() { stop(); <-held }()
	in(w.own, "own-elsewhere", routeOwnKeyHolder)
	if seats := w.service.seats(); len(seats) != 1 {
		t.Fatalf("the service let in %q", seats)
	}
	// The starts wrote the person's record too, and kept what it says.
	recordsWhoHoldsTheKey(t, w.selection, w.theirs, true)
	recordsWhoHoldsTheKey(t, w.selection, w.own, false)
}
