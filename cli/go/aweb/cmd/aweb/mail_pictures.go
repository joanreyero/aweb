package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/awebai/aw/aweb/awid"
	"github.com/awebai/aw/aweb/internal/atomicfile"
	"github.com/awebai/aw/aweb/internal/signaturewire"
	"github.com/awebai/aw/aweb/internal/standinghome"
	"github.com/spf13/cobra"
)

// A mail names a picture, and the picture's file is beside the app's server. An
// agent on another machine asks that server for it (docs/machine-link.md, "A
// picture of a mail"): signed with its own key, and with the signed mail that
// names the picture. What comes back is a file or a code, and nothing that this
// machine carries out.

const (
	picturesPath   = "/machines/v1/pictures/get"
	picturesPrefix = "aweb.machine-link.picture-get/1\n"

	// picturesDir is the folder of an organization's directory that holds the
	// pictures of its mail: the app's server keeps them there too.
	picturesDir = ".aweb-attachments"

	mostPictures     = 24
	mostPictureBytes = 5 << 20
	mostPictureAsk   = 262144
	pictureKeptFor   = 30 * 24 * time.Hour
)

// pictureName is a picture's name in a mail: the SHA-256 of its bytes and its
// type. It is never a path.
var pictureName = regexp.MustCompile(`\b[0-9a-f]{64}\.(?:png|jpg|webp)\b`)

// pictureNamesIn is the pictures that a mail's text names, each one time.
func pictureNamesIn(text string) (names []string) {
	for _, name := range pictureName.FindAllString(text, -1) {
		if len(names) == mostPictures {
			break
		}
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

// mailPicture is what became of one picture of a mail.
type mailPicture struct {
	Name string `json:"name"`
	// State is here, fetched or missing.
	State string `json:"state"`
	// Reason says why it is missing: a code of docs/machine-link.md.
	Reason string `json:"reason,omitempty"`
}

const (
	pictureHere    = "here"
	pictureFetched = "fetched"
	pictureMissing = "missing"

	// The codes of the server that this client reads.
	pictureOff         = "pictures_off"
	pictureRefused     = "refused"
	pictureGone        = "picture_gone"
	pictureCannotCheck = "cannot_check"
	pictureMachineOff  = "machine_off"
	pictureTooLarge    = "too_large"
	pictureMalformed   = "malformed"

	// And its own.
	pictureNoDirectory    = "no_organization_directory"
	pictureNoLink         = "no_app_link"
	picturePermanentAgent = "permanent_agent"
	pictureEncrypted      = "encrypted_mail"
	pictureNotReached     = "not_reached"
	pictureNotThePicture  = "not_the_picture"
	pictureNotWritten     = "not_written"
)

// pictureFetch asks for the pictures of one mail.
type pictureFetch struct {
	// dir is the organization's directory, and apps the servers to ask.
	dir  string
	apps []string
	// agent is the public key that the mail is addressed to, and key its own.
	agent string
	key   ed25519.PrivateKey
	// mail is the mail as `mail show --envelope` exports it.
	mail string
	// again is the wait before a server that could not answer is asked again.
	again time.Duration
}

// fetch gets each of pictures that is missing, until ctx ends.
func (f *pictureFetch) fetch(ctx context.Context, pictures []mailPicture) {
	why := pictureNotReached
	for i := range pictures {
		if pictures[i].State == pictureHere {
			continue
		}
		if ctx.Err() == nil {
			reason := f.fetchOne(ctx, pictures[i].Name)
			if reason == "" {
				pictures[i].State = pictureFetched
				continue
			}
			why = reason
		}
		// When the time is over, what kept the one before keeps this one too.
		pictures[i].Reason = why
	}
}

// fetchOne gets the picture name from the first server that gives it, and says
// why when none does. One that only cannot answer now is asked again.
func (f *pictureFetch) fetchOne(ctx context.Context, name string) (reason string) {
	for {
		reason = pictureOff
		again := false
		for _, app := range f.apps {
			data, code := f.ask(ctx, app, name)
			if code == "" {
				if err := keepPicture(f.dir, name, data); err != nil {
					return pictureNotWritten
				}
				return ""
			}
			again = again || code == pictureCannotCheck || code == pictureMachineOff || code == pictureNotReached
			if code != pictureOff {
				reason = code
			}
		}
		if !again || !sleepUntil(ctx, f.again) {
			return reason
		}
	}
}

// pictureCodes are the refusals that the contract names.
var pictureCodes = []string{pictureOff, pictureRefused, pictureGone, pictureCannotCheck, pictureMachineOff, pictureTooLarge, pictureMalformed}

// ask gives the bytes of the picture name when the server at app has them, else
// a code. It repeats nothing else that the server wrote.
func (f *pictureFetch) ask(ctx context.Context, app, name string) (data []byte, code string) {
	body, err := f.signedAsk(app, name, time.Now())
	if err != nil {
		return nil, pictureMalformed
	}
	if len(body) > mostPictureAsk {
		return nil, pictureTooLarge
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, app+picturesPath, bytes.NewReader(body))
	if err != nil {
		return nil, pictureNotReached
	}
	req.Header.Set("Content-Type", "application/json")
	// A connection of its own: one kept over the machine's sleep is dead.
	req.Close = true
	resp, err := awid.DoNoRedirect(&http.Client{Transport: awid.NewAPITransport()}, req)
	if err != nil {
		return nil, pictureNotReached
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		said, _ := awid.ReadAllBounded(resp.Body, awid.MaxErrorResponseSize)
		if code := awid.RefusalCode(&awid.APIError{StatusCode: resp.StatusCode, Body: string(said)}); slices.Contains(pictureCodes, code) {
			return nil, code
		}
		if resp.StatusCode == http.StatusNotFound {
			// A server from before this call.
			return nil, pictureOff
		}
		return nil, pictureNotReached
	}
	data, err = awid.ReadAllBounded(resp.Body, mostPictureBytes)
	switch {
	case errors.Is(err, awid.ErrResponseTooLarge):
		return nil, pictureNotThePicture
	case err != nil:
		return nil, pictureNotReached
	case !isPictureOf(name, data):
		return nil, pictureNotThePicture
	}
	return data, ""
}

// signedAsk is the call's body: the ask's exact text, and the agent's
// signature over it.
func (f *pictureFetch) signedAsk(app, name string, madeAt time.Time) ([]byte, error) {
	ask, err := json.Marshal(struct {
		Agent      string `json:"agent"`
		Picture    string `json:"picture"`
		ServiceURL string `json:"service_url"`
		MadeAt     string `json:"made_at"`
		Mail       string `json:"mail"`
	}{f.agent, name, app, madeAt.UTC().Format("2006-01-02T15:04:05.000Z"), f.mail})
	if err != nil {
		return nil, err
	}
	return json.Marshal(struct {
		Ask       string `json:"ask"`
		Signature string `json:"signature"`
	}{string(ask), signaturewire.SignStd(f.key, append([]byte(picturesPrefix), ask...))})
}

// isPictureOf says whether data is the picture name: its SHA-256 is the name,
// and its first bytes are those of the name's type.
func isPictureOf(name string, data []byte) bool {
	digest, kind, _ := strings.Cut(name, ".")
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != digest {
		return false
	}
	switch kind {
	case "png":
		return bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n"))
	case "jpg":
		return bytes.HasPrefix(data, []byte("\xff\xd8\xff"))
	case "webp":
		return len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP"
	}
	return false
}

// hasPicture says whether the picture name is in dir already.
func hasPicture(dir, name string) bool {
	info, err := os.Lstat(filepath.Join(dir, picturesDir, name))
	return err == nil && info.Mode().IsRegular()
}

// keepPicture writes the picture name into dir's folder of pictures, for this
// user alone, and drops what is there longer than it is kept.
func keepPicture(dir, name string, data []byte) error {
	folder := filepath.Join(dir, picturesDir)
	if err := os.Mkdir(folder, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	if info, err := os.Lstat(folder); err != nil {
		return err
	} else if !info.IsDir() {
		return fmt.Errorf("%s is not a folder", folder)
	}
	dropOldPictures(folder, time.Now().Add(-pictureKeptFor))
	err := atomicfile.WriteExclusive(filepath.Join(folder, name), data, 0o600)
	if errors.Is(err, fs.ErrExist) && hasPicture(dir, name) {
		return nil // another agent's client was first
	}
	return err
}

func dropOldPictures(folder string, before time.Time) {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if pictureName.FindString(entry.Name()) != entry.Name() || !entry.Type().IsRegular() {
			continue
		}
		if info, err := entry.Info(); err == nil && info.ModTime().Before(before) {
			_ = os.Remove(filepath.Join(folder, entry.Name()))
		}
	}
}

// picturesOf gets the pictures of message, a mail to the agent whose seat is at
// home, and says what became of each.
func picturesOf(ctx context.Context, home standinghome.Home, message awid.InboxMessage) ([]mailPicture, error) {
	pictures := []mailPicture{}
	dir, in := organizationDirectoryOf(filepath.Dir(home.Root))
	missing := false
	for _, name := range pictureNamesIn(message.Body) {
		state := pictureMissing
		if in && hasPicture(dir, name) {
			state = pictureHere
		}
		missing = missing || state == pictureMissing
		pictures = append(pictures, mailPicture{Name: name, State: state})
	}
	if !missing {
		return pictures, nil
	}
	fetch, reason, err := pictureFetchOf(home, message, dir)
	if err != nil {
		return nil, err
	}
	if reason == "" {
		fetch.fetch(ctx, pictures)
		return pictures, nil
	}
	for i := range pictures {
		if pictures[i].State == pictureMissing {
			pictures[i].Reason = reason
		}
	}
	return pictures, nil
}

// pictureFetchOf is what the pictures of a mail are asked for with, or the
// reason why nobody is asked. dir is the organization's directory, or empty.
func pictureFetchOf(home standinghome.Home, message awid.InboxMessage, dir string) (*pictureFetch, string, error) {
	switch {
	case dir == "":
		return nil, pictureNoDirectory, nil
	case home.State == standinghome.StateGrantSeat:
		// Its run holds no key of the agent that the mail is addressed to.
		return nil, picturePermanentAgent, nil
	case message.Encrypted != nil:
		// The server cannot read which picture it names.
		return nil, pictureEncrypted, nil
	}
	root, err := machineHomePath()
	if err != nil {
		return nil, "", err
	}
	apps, err := linkedApps(root, dir)
	if err != nil {
		return nil, "", err
	}
	if len(apps) == 0 {
		return nil, pictureNoLink, nil
	}
	self, err := loadStandingIdentity(home, teamServiceResolver)
	if err != nil {
		return nil, "", err
	}
	export, err := exportMailEnvelope([]awid.InboxMessage{message}, message.MessageID)
	if err != nil {
		return nil, "", err
	}
	mail, err := json.Marshal(export)
	if err != nil {
		return nil, "", err
	}
	return &pictureFetch{dir: dir, apps: apps, agent: self.record.DID, key: self.key, mail: string(mail), again: time.Second}, "", nil
}

type mailPictures struct {
	MessageID string        `json:"message_id"`
	Pictures  []mailPicture `json:"pictures"`
}

// newMailPicturesCmd is `aweb mail pictures`: the stream bridge runs it before
// the turn on a mail whose pictures are not on this machine.
func newMailPicturesCmd() *cobra.Command {
	var within time.Duration
	cmd := &cobra.Command{
		Use:   "pictures MESSAGE_ID",
		Short: "Get the pictures of a mail to you that are not on this machine",
		Long: "Get the pictures of a mail to you that are not on this machine.\n\n" +
			"A mail names its pictures, and their files are beside your person's app. This\n" +
			"asks the app's server for each one that is not here, through the link of this\n" +
			"machine (aweb machine app-link), and writes it into " + picturesDir + " of the\n" +
			"organization's directory. It says what became of each picture, and ends with 0\n" +
			"also when one is missing.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, stop := context.WithTimeout(commandContext(cmd), within)
			defer stop()
			c, err := newMessagingClient(ctx, cmd, keysForReading)
			if err != nil {
				return err
			}
			defer c.Close()
			if c.readsAsPerson() {
				return usage("mail pictures is an agent's: a person sees the pictures in the app")
			}
			resp, err := c.Message(ctx, args[0])
			if err != nil {
				return fmt.Errorf("show message %s: %w", args[0], err)
			}
			if len(resp.Messages) != 1 {
				return fmt.Errorf("message %s is not here", args[0])
			}
			pictures, err := picturesOf(ctx, c.Home, resp.Messages[0])
			if err != nil {
				return err
			}
			out := mailPictures{MessageID: resp.Messages[0].MessageID, Pictures: pictures}
			return printOutput(cmd, out, func(any) string { return formatMailPictures(out) })
		},
	}
	cmd.Flags().DurationVar(&within, "within", 10*time.Second, "The most time for all of it")
	return cmd
}

func formatMailPictures(out mailPictures) string {
	if len(out.Pictures) == 0 {
		return "This mail names no picture.\n"
	}
	var text strings.Builder
	for _, picture := range out.Pictures {
		fmt.Fprintf(&text, "%s  %s", picture.Name, picture.State)
		if picture.Reason != "" {
			fmt.Fprintf(&text, " (%s)", picture.Reason)
		}
		text.WriteString("\n")
	}
	return text.String()
}
