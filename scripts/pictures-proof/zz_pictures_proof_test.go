package main

// The proof of the pictures with two homes: not a test of the repository (it needs the app's server from
// another one). Copied into cli/go/aweb/cmd/aweb for one run, and removed.
//
// Real: the registry and the mail service (throwaway PostgreSQL and Redis), a person, two machines of that
// person and a seat on each, the client's own code, `aweb mail pictures`, `aweb verify` (told the registry, which is on localhost), and the
// app's server (node main.ts). Stand-ins: the framework's list of agents, and for the server `aweb who` (its
// person has no sign-in here) and `aweb machine check` (it takes no registry on localhost).

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/awebai/aw/aweb/awconfig"
	"github.com/awebai/aw/aweb/awid"
	"github.com/awebai/aw/aweb/internal/frameworkbundle/frameworktest"
	"github.com/awebai/aw/aweb/internal/standinghome"
)

func proofFreePort(t *testing.T) int {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// proofJoin makes the seat a member of the team, bound to its service.
func proofJoin(t *testing.T, ctx context.Context, w *teamWorld, home standinghome.Home, alias string) ed25519.PrivateKey {
	t.Helper()
	key, err := awid.LoadSigningKey(filepath.Join(home.Root, "signing.key"))
	if err != nil {
		t.Fatal(err)
	}
	cert := w.admit(t, ctx, alias, key)
	path, err := awconfig.SaveTeamCertificateForTeamToIdentityHome(home.Root, w.teamID, cert)
	if err != nil {
		t.Fatal(err)
	}
	if err := awconfig.SaveTeamStateToIdentityHome(home.Root, &awconfig.TeamState{ActiveTeam: w.teamID, Memberships: []awconfig.TeamMembership{{
		TeamID: w.teamID, Alias: alias, CertPath: path, RegistryURL: w.stack.RegistryURL, JoinedAt: "2026-12-22T00:00:00Z",
	}}}); err != nil {
		t.Fatal(err)
	}
	connectMember(t, ctx, w.stack.ServerURL, key, cert)
	bindHome(t, home.Root, w.teamID, alias, w.stack.ServerURL)
	return key
}

func TestProofPicturesTwoHomes(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	t.Setenv("HOME", canonicalDir(t))
	began := time.Now()
	say := func(format string, args ...any) {
		fmt.Printf("%6.1f s  %s\n", time.Since(began).Seconds(), fmt.Sprintf(format, args...))
	}
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	w := newTeamWorld(t, ctx)
	resolver := w.stack.TXTResolver()
	previousTeam, previousIdentity := teamServiceResolver, identityPinResolver
	teamServiceResolver, identityPinResolver = resolver, resolver
	t.Cleanup(func() { teamServiceResolver, identityPinResolver = previousTeam, previousIdentity })
	person := registeredPerson(t, ctx, w.stack, w.stack.RegistryURL, w.domain, w.namespaceKey)

	// The office has the app's server and the coordinator; the laptop has the helper.
	office, laptop, laptopHome := canonicalDir(t), canonicalDir(t), canonicalDir(t)
	for _, dir := range []string{office, laptop} {
		writeFileMode(t, filepath.Join(dir, orgDefinitionFile), "organization: "+w.domain+"\nteams: {}\n", 0o644)
	}
	officeMachine, officeID, _ := person.machineUnderPerson(t, ctx)
	laptopMachine, laptopID, _ := person.machineUnderPerson(t, ctx)
	coordinator := person.seatUnderMachineAt(t, ctx, officeMachine, officeID, filepath.Join(office, "agents", "coordinator-1", standinghome.SeatDirName))
	helper := person.seatUnderMachineAt(t, ctx, laptopMachine, laptopID, filepath.Join(laptop, "agents", "helper-1", standinghome.SeatDirName))
	proofJoin(t, ctx, w, coordinator, "coordinator-1")
	helperKey := proofJoin(t, ctx, w, helper, "helper-1")
	_, _, stranger := member(t, ctx, w, "stranger") // a member that answers to no person
	say("a person has two machines, office and laptop, with one agent on each")

	clientEnv := []string{clientZoneEnv + "=" + w.stack.zoneAddress(), "SSL_CERT_FILE=" + w.stack.RegistryCAFile}
	run := func(dir, seat string, args ...string) string {
		t.Helper()
		r := runAweb(t, ctx, bin, dir, w.stack.ServerURL, clientEnv, append([]string{"--identity-home", seat, "--team", w.teamID}, args...)...)
		if r.exit != 0 {
			t.Fatalf("aweb %v exited %d: %s%s", args, r.exit, r.stdout, r.stderr)
		}
		return strings.TrimSpace(string(r.stdout))
	}

	// The picture is beside the app's server only.
	picture := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte("an invented picture "), 40_000)...)
	name := pictureNamed(picture, "png")
	if err := os.MkdirAll(filepath.Join(office, ".aweb-attachments"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFileMode(t, filepath.Join(office, ".aweb-attachments", name), string(picture), 0o600)
	const words = "Example words that no log may have"
	body := filepath.Join(canonicalDir(t), "body.md")
	writeFileMode(t, body, words+"\n\n![example](attachment:"+name+")\n", 0o600)
	var sent struct {
		MessageID      string `json:"message_id"`
		ConversationID string `json:"conversation_id"`
	}
	if err := json.Unmarshal([]byte(run(canonicalDir(t), coordinator.Root, "mail", "send", "--to", "helper-1", "--subject", "Example", "--body-file", body, "--json")), &sent); err != nil {
		t.Fatal(err)
	}
	say("office: coordinator-1 mails helper-1 a picture of %d bytes", len(picture))

	// The app's server, as it runs, with the client's real `machine check` and `verify`.
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	port := proofFreePort(t)
	app := fmt.Sprintf("http://127.0.0.1:%d", port)
	client := filepath.Join(canonicalDir(t), "aweb")
	writeFileMode(t, client, fmt.Sprintf(`#!/bin/sh
case "$1 $2" in
  "who --json") printf '%%s\n' '{"id":%q,"domain":%q}' ;;
  "machine check") printf '%%s\n' '{"id":%q,"domain":%q,"outcome":"nearest_human","human_id":%q,"identity_valid":true,"kind":"agent","reason":"verified"}' ;;
  "verify --json") exec env HOME=%q %s=%q SSL_CERT_FILE=%q HTTPS_PROXY=%q GODEBUG=%q %q "$@" --registry %q 2>>%q ;;
  *) echo "not here: $*" >&2; exit 1 ;;
esac
`, person.Person.StableID, w.domain, laptopID, w.domain, person.Person.StableID, canonicalDir(t), clientZoneEnv, w.stack.zoneAddress(), w.stack.RegistryCAFile, os.Getenv("HTTPS_PROXY"), os.Getenv("GODEBUG"), bin, w.stack.RegistryURL, client+".err"), 0o755)
	state := canonicalDir(t)
	log := &bytes.Buffer{}
	startServer := func(more ...string) func() {
		t.Helper()
		server := exec.Command(node, append([]string{os.Getenv("PROOF_APP_SERVER"), "--dir", office, "--aweb", client, "--port", fmt.Sprint(port), "--state-dir", state, "--dist", office}, more...)...)
		server.Env = append(os.Environ(), "HOME="+canonicalDir(t))
		server.Stdout, server.Stderr = log, log
		if err := server.Start(); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "server", func() bool {
			c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), time.Second)
			if err == nil {
				c.Close()
			}
			return err == nil
		})
		return func() { _ = server.Process.Signal(os.Interrupt); _ = server.Wait() }
	}
	stopServer := startServer()
	defer func() { stopServer() }()

	// The laptop's service: the client's own code, with a stand-in for the framework's list.
	framework := frameworktest.WriteLauncher(t, frameworktest.Dir(t), linkFramework)
	list := &linkMachine{dir: laptop}
	list.lists(t, linkRow("helper-1", filepath.Dir(helper.Root), "idle"))
	taken := make(chan struct{}, 10)
	link := &appLink{root: laptopMachine.Root, name: "laptop", resolver: resolver, times: shortLinkTimes,
		logf: func(format string, args ...any) {
			say("laptop: "+format, args...)
			if strings.Contains(format, "takes this machine's reports") {
				taken <- struct{}{}
			}
		},
		watch: func(ctx context.Context, say func([]linkedAgent)) error {
			return watchLinkedAgents(ctx, framework, laptop, say)
		}}
	link.times.withinLeast, link.times.withinMost, link.times.apart = 2*time.Second, 2*time.Second, 1200*time.Millisecond
	pictures := func(what, want string) {
		t.Helper()
		at := time.Now()
		got := run(laptopHome, helper.Root, "mail", "pictures", sent.MessageID)
		say("laptop: aweb mail pictures, %s: %s (%.1f s)", what, got[:8]+"…"+got[64:], time.Since(at).Seconds())
		if !strings.HasSuffix(got, want) {
			t.Errorf("%s: want %s", what, want)
		}
	}
	pictures("with no service on the laptop", "missing (no_app_link)")
	release, err := holdAppLinkRecord(filepath.Join(laptopHome, ".config", "aw", "machine"), laptop, []string{app})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	linkCtx, stopLink := context.WithCancel(ctx)
	linkEnded := make(chan struct{})
	go func() { defer close(linkEnded); link.run(linkCtx, []string{app}) }()
	defer func() { stopLink(); <-linkEnded }()
	select {
	case <-taken:
	case <-time.After(15 * time.Second):
		by, direct := exec.Command(client, "machine", "check", "--id", laptopID, "--key", didOf(mustKey(t, laptopMachine.Root)), "--domain", w.domain, "--json").CombinedOutput()
		t.Logf("directly: %s %v", by, direct)
		said, _ := os.ReadFile(client + ".err")
		t.Fatalf("no report was taken; the server:\n%s\nthe client:\n%s", log, said)
	}
	pictures("the server without --machine-pictures", "missing (pictures_off)")

	stopServer()
	stopServer = startServer("--machine-pictures")
	pictures("the server with --machine-pictures", "fetched")
	path := filepath.Join(laptop, ".aweb-attachments", name)
	got, err := os.ReadFile(path)
	info, statErr := os.Stat(path)
	if err != nil || statErr != nil || !bytes.Equal(got, picture) || info.Mode().Perm() != 0o600 {
		t.Fatalf("the file on the laptop: %v %v", err, statErr)
	}
	say("laptop: the file is there, the same %d bytes, mode %04o", len(got), info.Mode().Perm())
	pictures("again", "here")

	// The next mail of the same thread, with another picture.
	second := append([]byte("\xff\xd8\xff\xe0"), []byte("another invented picture")...)
	secondName := pictureNamed(second, "jpg")
	writeFileMode(t, filepath.Join(office, ".aweb-attachments", secondName), string(second), 0o600)
	writeFileMode(t, body, "And this one: ![example](attachment:"+secondName+")\n", 0o600)
	first := sent.MessageID
	if err := json.Unmarshal([]byte(run(canonicalDir(t), coordinator.Root, "mail", "send", "--conversation-id", sent.ConversationID, "--body-file", body, "--json")), &sent); err != nil {
		t.Fatal(err)
	}
	pictures("the next mail of the thread", "fetched")
	sent.MessageID = first

	// Asks that must be refused, each made by the client's own code.
	envelope := run(laptopHome, helper.Root, "mail", "show", "--message-id", sent.MessageID, "--envelope")
	strangers, err := stranger.SendMessage(ctx, &awid.SendMessageRequest{ToDID: didOf(helperKey), Subject: "Example", Body: "attachment:" + name})
	if err != nil {
		t.Fatal(err)
	}
	fromStranger := run(laptopHome, helper.Root, "mail", "show", "--message-id", strangers.MessageID, "--envelope")
	other := newKey(t)
	ask := func(what, want string, fetch pictureFetch, name string) {
		t.Helper()
		_, code := fetch.ask(ctx, app, name)
		say("asked %s: %s", what, code)
		if code != want {
			t.Errorf("%s: %q, want %q", what, code, want)
		}
	}
	ask("by an agent that is in no report", "refused", pictureFetch{agent: didOf(other), key: other, mail: envelope}, name)
	ask("with another key's signature", "refused", pictureFetch{agent: didOf(helperKey), key: other, mail: envelope}, name)
	ask("with a mail of a sender that answers to no person", "refused", pictureFetch{agent: didOf(helperKey), key: helperKey, mail: fromStranger}, name)
	ask("with one letter of the mail changed", "refused", pictureFetch{agent: didOf(helperKey), key: helperKey, mail: strings.Replace(envelope, "Example words", "Exbmple words", 1)}, name)
	ask("for a picture that the mail does not name", "refused", pictureFetch{agent: didOf(helperKey), key: helperKey, mail: envelope}, pictureNamed([]byte("another"), "png"))
	signed, err := (&pictureFetch{agent: didOf(helperKey), key: helperKey, mail: envelope}).signedAsk(app, name, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	statuses := []int{}
	for range 2 {
		resp, err := http.Post(app+picturesPath, "application/json", bytes.NewReader(signed))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		statuses = append(statuses, resp.StatusCode)
	}
	say("the same ask sent two times: HTTP %v", statuses)
	if statuses[0] != 200 || statuses[1] != 403 {
		t.Errorf("the second use of an ask: %v", statuses)
	}

	// The server's log and state folder hold no text of a mail and no picture's name.
	stopServer()
	stopServer = func() {}
	held := log.String()
	_ = filepath.WalkDir(state, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && entry.Type().IsRegular() {
			data, _ := os.ReadFile(path)
			held += string(data)
		}
		return nil
	})
	for _, text := range []string{words, name[:64]} {
		if strings.Contains(held, text) {
			t.Errorf("the server kept %q", text)
		}
	}
	say("office: the server's log and state folder have no text of the mail and no picture's name")
	for _, line := range strings.Split(log.String(), "\n") {
		if strings.Contains(line, "picture") {
			fmt.Println("           server: " + line)
		}
	}
}

func mustKey(t *testing.T, root string) ed25519.PrivateKey {
	t.Helper()
	key, err := awid.LoadSigningKey(filepath.Join(root, "signing.key"))
	if err != nil {
		t.Fatal(err)
	}
	return key
}
