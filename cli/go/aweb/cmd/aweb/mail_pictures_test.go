package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/awebai/aw/aweb/awconfig"
	"github.com/awebai/aw/aweb/awid"
	"github.com/awebai/aw/aweb/internal/standinghome"
)

// Invented pictures: the first bytes of each type, and words.
var (
	examplePNG  = []byte("\x89PNG\r\n\x1a\nan example picture")
	exampleJPEG = []byte("\xff\xd8\xff\xe0an example picture")
	exampleWebP = []byte("RIFF\x10\x00\x00\x00WEBPan example picture")
)

func pictureNamed(data []byte, kind string) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]) + "." + kind
}

type pictureAsk struct {
	Agent      string    `json:"agent"`
	Picture    string    `json:"picture"`
	ServiceURL string    `json:"service_url"`
	MadeAt     time.Time `json:"made_at"`
	Mail       string    `json:"mail"`
}

// pictureDesk is a stand-in for the app's server: it checks the signature of
// each ask, keeps them all, and answers as the test says.
type pictureDesk struct {
	t      *testing.T
	server *httptest.Server
	mu     sync.Mutex
	asks   []pictureAsk
	answer func(w http.ResponseWriter, ask pictureAsk, before int)
}

func newPictureDesk(t *testing.T, answer func(w http.ResponseWriter, ask pictureAsk, before int)) *pictureDesk {
	d := &pictureDesk{t: t, answer: answer}
	d.server = httptest.NewServer(http.HandlerFunc(d.serve))
	t.Cleanup(d.server.Close)
	return d
}

func (d *pictureDesk) serve(w http.ResponseWriter, req *http.Request) {
	body, _ := io.ReadAll(req.Body)
	var signed struct{ Ask, Signature string }
	var ask pictureAsk
	if err := json.Unmarshal(body, &signed); err != nil {
		d.t.Errorf("not an ask: %s", body)
	}
	strict := json.NewDecoder(strings.NewReader(signed.Ask))
	strict.DisallowUnknownFields()
	if err := strict.Decode(&ask); err != nil || req.Method != http.MethodPost || req.URL.Path != "/machines/v1/pictures/get" ||
		req.Header.Get("Content-Type") != "application/json" || req.Header.Get("Origin") != "" {
		d.t.Errorf("not an ask: %v: %s %s %v %s", err, req.Method, req.URL.Path, req.Header, body)
		return
	}
	public, err := awid.ExtractPublicKey(ask.Agent)
	signature, decoded := base64.RawStdEncoding.DecodeString(signed.Signature)
	if err != nil || decoded != nil || !ed25519.Verify(public, []byte("aweb.machine-link.picture-get/1\n"+signed.Ask), signature) {
		d.t.Errorf("the ask is not signed by the agent it names: %s", body)
	}
	if ask.ServiceURL != d.server.URL {
		d.t.Errorf("the ask is for %s, and came to %s", ask.ServiceURL, d.server.URL)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.answer(w, ask, len(d.asks))
	d.asks = append(d.asks, ask)
}

func (d *pictureDesk) asked() []pictureAsk {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.asks)
}

func gives(data []byte) func(http.ResponseWriter, pictureAsk, int) {
	return func(w http.ResponseWriter, _ pictureAsk, _ int) { _, _ = w.Write(data) }
}

func refuses(status int, code string) func(http.ResponseWriter, pictureAsk, int) {
	return func(w http.ResponseWriter, _ pictureAsk, _ int) { refusePicture(w, status, code) }
}

func refusePicture(w http.ResponseWriter, status int, code string) {
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `{"detail": {"code": %q}}`, code)
}

// fetchFrom asks desks for the pictures names, for an agent of dir.
func fetchFrom(t *testing.T, dir string, within time.Duration, names []string, desks ...*pictureDesk) []mailPicture {
	t.Helper()
	key := newKey(t)
	fetch := &pictureFetch{dir: dir, agent: didOf(key), key: key, mail: `{"example": "mail"}`, again: 5 * time.Millisecond}
	for _, desk := range desks {
		fetch.apps = append(fetch.apps, desk.server.URL)
	}
	pictures := []mailPicture{}
	for _, name := range names {
		pictures = append(pictures, mailPicture{Name: name, State: pictureMissing})
	}
	ctx, stop := context.WithTimeout(context.Background(), within)
	defer stop()
	fetch.fetch(ctx, pictures)
	return pictures
}

// picturesIn is the names in dir's folder of pictures, none when there is no
// folder.
func picturesIn(t *testing.T, dir string) (names []string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(dir, ".aweb-attachments"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func TestThePictureNamesOfAMail(t *testing.T) {
	png, webp := strings.Repeat("a", 64)+".png", strings.Repeat("b", 64)+".webp"
	if got := pictureNamesIn("![one](attachment:" + png + ")\nbefore: attachment:" + webp + "\n" + png); !slices.Equal(got, []string{png, webp}) {
		t.Errorf("the names are %v", got)
	}
	for _, none := range []string{strings.Repeat("a", 65) + ".png", strings.Repeat("a", 64) + ".gif", strings.Repeat("A", 64) + ".png", "../" + strings.Repeat("a", 63) + ".png", strings.Repeat("a", 64) + ".pngx"} {
		if got := pictureNamesIn(none); len(got) != 0 {
			t.Errorf("%s has the names %v", none, got)
		}
	}
	var many []string
	for i := range 30 {
		many = append(many, fmt.Sprintf("%064d.jpg", i))
	}
	if got := pictureNamesIn(strings.Join(many, "\n")); !slices.Equal(got, many[:24]) {
		t.Errorf("of 30 names it reads %d", len(got))
	}
}

func TestAPictureIsFetchedForThisUserAlone(t *testing.T) {
	dir := canonicalDir(t)
	files := map[string][]byte{pictureNamed(examplePNG, "png"): examplePNG, pictureNamed(exampleJPEG, "jpg"): exampleJPEG, pictureNamed(exampleWebP, "webp"): exampleWebP}
	desk := newPictureDesk(t, func(w http.ResponseWriter, ask pictureAsk, _ int) { _, _ = w.Write(files[ask.Picture]) })
	var names []string
	for name := range files {
		names = append(names, name)
	}
	for _, picture := range fetchFrom(t, dir, 10*time.Second, names, desk) {
		if picture.State != "fetched" || picture.Reason != "" {
			t.Errorf("%+v", picture)
		}
		path := filepath.Join(dir, ".aweb-attachments", picture.Name)
		data, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(data, files[picture.Name]) {
			t.Errorf("%s holds %q: %v", picture.Name, data, err)
		}
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", picture.Name, info.Mode(), err)
		}
	}
	if info, err := os.Stat(filepath.Join(dir, ".aweb-attachments")); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("the folder: %v %v", info.Mode(), err)
	}
	for _, ask := range desk.asked() {
		if ask.Mail != `{"example": "mail"}` || time.Since(ask.MadeAt) > time.Minute {
			t.Errorf("the ask is %+v", ask)
		}
	}
}

func TestAServerThatCannotAnswerNowIsAskedAgainWithANewAsk(t *testing.T) {
	dir, name := canonicalDir(t), pictureNamed(examplePNG, "png")
	desk := newPictureDesk(t, func(w http.ResponseWriter, _ pictureAsk, before int) {
		switch before {
		case 0:
			refusePicture(w, http.StatusConflict, "machine_off")
		case 1:
			refusePicture(w, http.StatusServiceUnavailable, "cannot_check")
		case 2:
			w.WriteHeader(http.StatusBadGateway)
		default:
			_, _ = w.Write(examplePNG)
		}
	})
	if got := fetchFrom(t, dir, 10*time.Second, []string{name}, desk); got[0].State != "fetched" {
		t.Errorf("%+v", got)
	}
	var times []time.Time
	for _, ask := range desk.asked() {
		times = append(times, ask.MadeAt)
	}
	if len(slices.Compact(times)) != 4 {
		t.Errorf("the asks were made at %v: one that is used twice is refused", times)
	}
}

func TestWhatKeepsAPictureAwayIsACodeAndNothingIsWritten(t *testing.T) {
	name := pictureNamed(examplePNG, "png")
	for what, c := range map[string]struct {
		name   string
		answer func(http.ResponseWriter, pictureAsk, int)
		reason string
	}{
		"a refusal":                      {name, refuses(403, "refused"), "refused"},
		"a picture that is gone":         {name, refuses(404, "picture_gone"), "picture_gone"},
		"a server without the switch":    {name, refuses(404, "pictures_off"), "pictures_off"},
		"a server from before the call":  {name, refuses(404, "not_found"), "pictures_off"},
		"other bytes":                    {name, gives(append([]byte(nil), append(examplePNG, '!')...)), "not_the_picture"},
		"bytes of another type":          {pictureNamed(exampleJPEG, "png"), gives(exampleJPEG), "not_the_picture"},
		"a text with its own name":       {pictureNamed([]byte("#!/bin/sh"), "png"), gives([]byte("#!/bin/sh")), "not_the_picture"},
		"more bytes than a picture has":  {name, gives(make([]byte, 5<<20+1)), "not_the_picture"},
		"a redirect":                     {name, func(w http.ResponseWriter, _ pictureAsk, _ int) { w.Header().Set("Location", "/"); w.WriteHeader(307) }, "not_reached"},
		"a code that the contract lacks": {name, refuses(400, "run this command"), "not_reached"},
	} {
		dir := canonicalDir(t)
		desk := newPictureDesk(t, c.answer)
		within := 10 * time.Second
		if c.reason == "not_reached" { // which is asked again until the time is over
			within = 60 * time.Millisecond
		}
		got := fetchFrom(t, dir, within, []string{c.name}, desk)
		if want := (mailPicture{Name: c.name, State: "missing", Reason: c.reason}); got[0] != want {
			t.Errorf("%s: %+v, want %+v", what, got[0], want)
		}
		if files := picturesIn(t, dir); len(files) != 0 {
			t.Errorf("%s: it wrote %v", what, files)
		}
		if asks := len(desk.asked()); c.reason != "not_reached" && asks != 1 {
			t.Errorf("%s: it asked %d times", what, asks)
		}
	}
}

func TestTheTimeOfAMailIsForAllItsPictures(t *testing.T) {
	desk := newPictureDesk(t, refuses(409, "machine_off"))
	names := []string{pictureNamed(examplePNG, "png"), pictureNamed(exampleJPEG, "jpg")}
	began := time.Now()
	got := fetchFrom(t, canonicalDir(t), 200*time.Millisecond, names, desk)
	if took := time.Since(began); took > 5*time.Second {
		t.Errorf("it took %s", took)
	}
	for _, picture := range got {
		// An ask that the end of the time cut says only that nothing came.
		if picture.State != "missing" || picture.Reason != "machine_off" && picture.Reason != "not_reached" {
			t.Errorf("%+v", picture)
		}
	}
	for _, ask := range desk.asked() {
		if ask.Picture != names[0] {
			t.Errorf("the second picture was asked for after the time: %+v", ask)
		}
	}
}

func TestTheNextServerIsAskedWhenOneGivesNoPicture(t *testing.T) {
	dir, name := canonicalDir(t), pictureNamed(examplePNG, "png")
	off, on := newPictureDesk(t, refuses(404, "pictures_off")), newPictureDesk(t, gives(examplePNG))
	if got := fetchFrom(t, dir, 10*time.Second, []string{name}, off, on); got[0].State != "fetched" || len(off.asked()) != 1 {
		t.Errorf("%+v", got)
	}
}

func TestThePicturesFolderKeepsAPicture30DaysAndIsNoLink(t *testing.T) {
	dir, name := canonicalDir(t), pictureNamed(examplePNG, "png")
	folder := filepath.Join(dir, ".aweb-attachments")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	old, young := strings.Repeat("a", 64)+".png", strings.Repeat("b", 64)+".png"
	for file, days := range map[string]int{old: 31, young: 29, "notes.txt": 31} {
		writeFileMode(t, filepath.Join(folder, file), "example", 0o600)
		at := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
		if err := os.Chtimes(filepath.Join(folder, file), at, at); err != nil {
			t.Fatal(err)
		}
	}
	desk := newPictureDesk(t, gives(examplePNG))
	for range 2 { // the second finds the file there
		if got := fetchFrom(t, dir, 10*time.Second, []string{name}, desk); got[0].State != "fetched" {
			t.Errorf("%+v", got)
		}
	}
	want := []string{name, young, "notes.txt"}
	slices.Sort(want)
	if got := picturesIn(t, dir); !slices.Equal(got, want) {
		t.Errorf("the folder holds %v, want %v", got, want)
	}

	linked, elsewhere := canonicalDir(t), canonicalDir(t)
	if err := os.Symlink(elsewhere, filepath.Join(linked, ".aweb-attachments")); err != nil {
		t.Skip(err)
	}
	if got := fetchFrom(t, linked, 10*time.Second, []string{name}, desk); got[0].Reason != "not_written" {
		t.Errorf("%+v", got)
	}
	if entries, err := os.ReadDir(elsewhere); err != nil || len(entries) != 0 {
		t.Errorf("it wrote through the link: %v %v", entries, err)
	}
}

func TestOnlyALinkThatRunsSaysItsServers(t *testing.T) {
	root, dir, other := filepath.Join(canonicalDir(t), "machine"), canonicalDir(t), canonicalDir(t)
	says := func(what, of string, want ...string) {
		t.Helper()
		if got, err := linkedApps(root, of); err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: %v %v, want %v", what, got, err, want)
		}
	}
	says("no link yet", dir)
	if _, err := os.Stat(filepath.Join(filepath.Dir(root), "app-link")); !os.IsNotExist(err) {
		t.Errorf("a look made a folder: %v", err)
	}
	apps := []string{"https://app.example.com:4445", "http://127.0.0.1:4292"}
	release, err := holdAppLinkRecord(root, dir, apps)
	if err != nil {
		t.Fatal(err)
	}
	says("a link that runs", dir, apps...)
	says("another directory", other)
	if _, err := holdAppLinkRecord(root, dir, apps[:1]); err != errAppLinkRuns {
		t.Errorf("a second link of the directory: %v", err)
	}
	says("after the second", dir, apps...)
	record, err := appLinkRecord(root, dir)
	if err != nil {
		t.Fatal(err)
	}
	left, err := os.ReadFile(record + ".json")
	if err != nil {
		t.Fatal(err)
	}
	release()
	says("a link that ended", dir)
	writeFileMode(t, record+".json", string(left), 0o600)
	says("what a killed link left", dir)
}

func TestAMailsPicturesAreAskedForWithTheMailItself(t *testing.T) {
	t.Setenv("HOME", canonicalDir(t))
	png, jpg := pictureNamed(examplePNG, "png"), pictureNamed(exampleJPEG, "jpg")
	desk := newPictureDesk(t, gives(examplePNG))
	organization := canonicalDir(t)
	writeFileMode(t, filepath.Join(organization, orgDefinitionFile), "organization: example.com\n", 0o644)
	agent, key := filepath.Join(organization, "agents", "reviewer-1"), newKey(t)
	seat := filepath.Join(agent, standinghome.SeatDirName)
	if err := os.MkdirAll(seat, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := awid.SaveSigningKey(filepath.Join(seat, "signing.key"), key); err != nil {
		t.Fatal(err)
	}
	writeIdentity(t, seat, awconfig.WorktreeIdentity{DID: didOf(key)})
	home := standinghome.Home{Root: seat, State: standinghome.StateStanding}
	message := awid.InboxMessage{MessageID: "example-1", Body: "See ![one](attachment:" + png + ") and ![two](attachment:" + jpg + ")",
		SignedPayload: `{"type":"mail","body":"<example>"}`, Signature: "example-signature"}
	says := func(what string, home standinghome.Home, message awid.InboxMessage, want ...mailPicture) {
		t.Helper()
		got, err := picturesOf(context.Background(), home, message)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: %+v %v, want %+v", what, got, err, want)
		}
	}
	missing := func(name, reason string) mailPicture {
		return mailPicture{Name: name, State: "missing", Reason: reason}
	}

	says("no link", home, message, missing(png, "no_app_link"), missing(jpg, "no_app_link"))
	root, err := machineHomePath()
	if err != nil {
		t.Fatal(err)
	}
	release, err := holdAppLinkRecord(root, organization, []string{desk.server.URL})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	says("a permanent agent", standinghome.Home{Root: seat, State: standinghome.StateGrantSeat}, message, missing(png, "permanent_agent"), missing(jpg, "permanent_agent"))
	encrypted := message
	encrypted.Encrypted = &awid.E2EEMessageEnvelope{}
	says("an encrypted mail", home, encrypted, missing(png, "encrypted_mail"), missing(jpg, "encrypted_mail"))
	says("no organization", standinghome.Home{Root: filepath.Join(canonicalDir(t), standinghome.SeatDirName), State: home.State}, message, missing(png, "no_organization_directory"), missing(jpg, "no_organization_directory"))
	says("a mail with no picture", home, awid.InboxMessage{Body: "Nothing to see"})
	if asks := desk.asked(); len(asks) != 0 {
		t.Fatalf("it asked: %+v", asks)
	}

	says("the first", home, message, mailPicture{Name: png, State: "fetched"}, missing(jpg, "not_the_picture"))
	says("the second", home, message, mailPicture{Name: png, State: "here"}, missing(jpg, "not_the_picture"))
	asks := desk.asked()
	if len(asks) != 3 {
		t.Fatalf("it asked %d times: one that is here is not asked for", len(asks))
	}
	var mail messageExport
	if err := json.Unmarshal([]byte(asks[0].Mail), &mail); err != nil || asks[0].Agent != didOf(key) ||
		mail.Type != "aweb.message-envelope" || mail.SignedPayload != message.SignedPayload || mail.Signature != message.Signature {
		t.Errorf("%v: the ask is %+v", err, asks[0])
	}
}

// The vector is what the app's server tests its check of an ask with.
func TestTheSignedAskForAPictureIsTheVectors(t *testing.T) {
	data, err := os.ReadFile("../../../../../docs/vectors/machine-link-picture-get-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	var vector struct {
		Seed       string          `json:"seed_hex"`
		Agent      string          `json:"agent"`
		Picture    string          `json:"picture"`
		ServiceURL string          `json:"service_url"`
		MadeAt     time.Time       `json:"made_at"`
		Mail       string          `json:"mail"`
		Body       json.RawMessage `json:"body"`
	}
	if err := json.Unmarshal(data, &vector); err != nil {
		t.Fatal(err)
	}
	seed, err := hex.DecodeString(vector.Seed)
	if err != nil {
		t.Fatal(err)
	}
	key := ed25519.NewKeyFromSeed(seed)
	body, err := (&pictureFetch{agent: vector.Agent, key: key, mail: vector.Mail}).signedAsk(vector.ServiceURL, vector.Picture, vector.MadeAt)
	if err != nil {
		t.Fatal(err)
	}
	var want bytes.Buffer
	if err := json.Compact(&want, vector.Body); err != nil {
		t.Fatal(err)
	}
	if vector.Agent != didOf(key) || string(body) != want.String() {
		t.Errorf("agent %s signs\n%s\nwant\n%s", didOf(key), body, want.String())
	}
}

// The command itself, with the real service: it reads the mail as the agent and
// asks the app's server with that mail's own signed envelope.
func TestMailPicturesAsksWithTheMailOfTheService(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	bin := buildAweb(t, ctx)
	w := newTeamWorld(t, ctx)
	alice, key, _ := member(t, ctx, w, "alice")
	_, _, bob := member(t, ctx, w, "bob")
	organization, home := filepath.Dir(alice.Root), canonicalDir(t)
	writeFileMode(t, filepath.Join(organization, orgDefinitionFile), "organization: example.com\n", 0o644)
	name := pictureNamed(examplePNG, "png")
	sent, err := bob.SendMessage(ctx, &awid.SendMessageRequest{ToAlias: "alice", Subject: "a picture", Body: "See ![example](attachment:" + name + ")"})
	if err != nil {
		t.Fatal(err)
	}
	desk := newPictureDesk(t, gives(examplePNG))
	run := func(args ...string) string {
		t.Helper()
		r := runAweb(t, ctx, bin, home, "http://127.0.0.1:1", nil, append([]string{"--identity-home", alice.Root, "--team", w.teamID, "mail"}, args...)...)
		if r.exit != 0 {
			t.Fatalf("mail %v exited %d: %s%s", args, r.exit, r.stdout, r.stderr)
		}
		return strings.TrimSpace(string(r.stdout))
	}
	says := func(want string) {
		t.Helper()
		want = fmt.Sprintf(`{"message_id":%q,"pictures":[{"name":%q,%s}]}`, sent.MessageID, name, want)
		if got := run("pictures", sent.MessageID, "--json"); got != want {
			t.Errorf("it says %s, want %s", got, want)
		}
	}
	says(`"state":"missing","reason":"no_app_link"`)
	release, err := holdAppLinkRecord(filepath.Join(home, ".config", "aw", "machine"), organization, []string{desk.server.URL})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	says(`"state":"fetched"`)
	says(`"state":"here"`)
	if data, err := os.ReadFile(filepath.Join(organization, ".aweb-attachments", name)); err != nil || !bytes.Equal(data, examplePNG) {
		t.Errorf("the file holds %q: %v", data, err)
	}
	asks := desk.asked()
	if len(asks) != 1 || asks[0].Agent != didOf(key) || asks[0].Mail != run("show", "--message-id", sent.MessageID, "--envelope") {
		t.Errorf("the asks are %+v", asks)
	}
	if got := run("inbox", "--count-only", "--json"); !strings.Contains(got, `"unread_count":1`) {
		t.Errorf("the mail is not unread any more: %s", got)
	}
}
