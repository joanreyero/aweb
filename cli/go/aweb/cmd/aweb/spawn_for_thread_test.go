//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/awebai/aw/aweb/internal/frameworkbundle/frameworktest"
)

const testParentConvID = "0d3f6c1e-8a57-4b0e-9a36-5f2f1f0c7b12"

func fakeSpawnOats(t *testing.T, body string) (oats, taskCopyPath string) {
	t.Helper()
	dir := t.TempDir()
	taskCopyPath = filepath.Join(dir, "captured-task.md")
	oats = filepath.Join(dir, "oats")
	// Copy the --task-file content before exiting so tests can assert what the framework received.
	script := "#!/bin/sh\n" +
		"prev=\"\"\n" +
		"for arg in \"$@\"; do\n" +
		"  if [ \"$prev\" = \"--task-file\" ]; then cp \"$arg\" '" + taskCopyPath + "'; fi\n" +
		"  prev=\"$arg\"\n" +
		"done\n" +
		body + "\n"
	if err := os.WriteFile(oats, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return oats, taskCopyPath
}

func TestSpawnForThreadPrependsBlockAndSendsStartingLine(t *testing.T) {
	oats, taskCopy := fakeSpawnOats(t, `
echo '{"ok":true,"result":{"instance":"weasley-auth","agent":"weasley","home":"/tmp/agents/weasley/instances/weasley-auth"}}'
`)
	useFramework(t, frameworktest.Write(t, oats))

	var sentConv, sentBody string
	prevSend := sendStartingLine
	sendStartingLine = func(_ context.Context, convID, body string) error {
		sentConv = convID
		sentBody = body
		return nil
	}
	t.Cleanup(func() { sendStartingLine = prevSend })

	var out, errOut bytes.Buffer
	code := runCLI([]string{
		"spawn", "weasley", "--team", "main", "--name", "weasley-auth",
		"--for-thread", testParentConvID,
		"--task", "Fix login flow",
	}, &out, &errOut)
	if code != 0 {
		t.Fatalf("exit=%d stderr=%q stdout=%q", code, errOut.String(), out.String())
	}

	taskBytes, err := os.ReadFile(taskCopy)
	if err != nil {
		t.Fatalf("task file was not passed to framework: %v", err)
	}
	task := string(taskBytes)
	if !strings.HasPrefix(task, "## Parent thread\n") {
		t.Fatalf("task does not start with parent thread block:\n%s", task)
	}
	if !strings.Contains(task, testParentConvID) || !strings.Contains(task, "--parent "+testParentConvID) {
		t.Fatalf("task missing parent id or command:\n%s", task)
	}
	if !strings.Contains(task, "Do not open a thread with the person without `--parent "+testParentConvID+"`.") {
		t.Fatalf("task missing no-thread-without-parent rule:\n%s", task)
	}
	if !strings.Contains(task, "Fix login flow") {
		t.Fatalf("task missing original task body:\n%s", task)
	}

	if sentConv != testParentConvID {
		t.Fatalf("sentConv = %q, want %q", sentConv, testParentConvID)
	}
	if sentBody != "starting: weasley-auth | Fix login flow" {
		t.Fatalf("sentBody = %q, want %q", sentBody, "starting: weasley-auth | Fix login flow")
	}
}

func TestSpawnForThreadPreviewShowsBlockAndSendsNothing(t *testing.T) {
	oats, taskCopy := fakeSpawnOats(t, `
echo '{"ok":true,"result":{"instance":"weasley-auth","agent":"weasley"}}'
`)
	useFramework(t, frameworktest.Write(t, oats))

	sent := false
	prevSend := sendStartingLine
	sendStartingLine = func(_ context.Context, _, _ string) error {
		sent = true
		return nil
	}
	t.Cleanup(func() { sendStartingLine = prevSend })

	var out, errOut bytes.Buffer
	code := runCLI([]string{
		"spawn", "weasley", "--team", "main", "--purpose", "Login page",
		"--for-thread", testParentConvID, "--preview",
	}, &out, &errOut)
	if code != 0 {
		t.Fatalf("exit=%d stderr=%q stdout=%q", code, errOut.String(), out.String())
	}
	if sent {
		t.Fatalf("preview must not send starting line")
	}
	if _, err := os.ReadFile(taskCopy); err != nil {
		t.Fatalf("preview did not pass combined task file: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, "## Parent thread") ||
		!strings.Contains(got, "would send to thread "+testParentConvID+": starting: weasley-auth | Login page") {
		t.Fatalf("preview output = %q, want block and would-send line", got)
	}

	// Also verify --json preview output.
	out.Reset()
	errOut.Reset()
	code = runCLI([]string{
		"--json", "spawn", "weasley", "--team", "main", "--purpose", "Login page",
		"--for-thread", testParentConvID, "--preview",
	}, &out, &errOut)
	if code != 0 {
		t.Fatalf("json preview exit=%d stderr=%q", code, errOut.String())
	}
	var doc map[string]any
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatalf("parse json preview: %v", err)
	}
	if doc["for_thread"] != testParentConvID || doc["sent"] != false || doc["starting_line"] != "starting: weasley-auth | Login page" {
		t.Fatalf("unexpected json preview: %+v", doc)
	}
}

func TestSpawnForThreadFailureSendsNothing(t *testing.T) {
	oats, _ := fakeSpawnOats(t, `
echo '{"ok":false,"error":{"code":"E_SOUL_UNKNOWN","message":"unknown soul nope"}}'
exit 1
`)
	useFramework(t, frameworktest.Write(t, oats))

	sent := false
	prevSend := sendStartingLine
	sendStartingLine = func(_ context.Context, _, _ string) error {
		sent = true
		return nil
	}
	t.Cleanup(func() { sendStartingLine = prevSend })

	var out, errOut bytes.Buffer
	code := runCLI([]string{
		"spawn", "nope", "--team", "main", "--for-thread", testParentConvID, "--task", "Do work",
	}, &out, &errOut)
	if code == 0 {
		t.Fatalf("expected non-zero exit on spawn failure")
	}
	if sent {
		t.Fatalf("failed spawn must not send starting line")
	}
	if !strings.Contains(errOut.String(), "unknown soul nope") {
		t.Fatalf("stderr = %q, want framework error", errOut.String())
	}
}

func TestSpawnForThreadRejectsInvalidUUIDAndTruncatesTitle(t *testing.T) {
	var out, errOut bytes.Buffer
	code := runCLI([]string{"spawn", "weasley", "--for-thread", "not-a-uuid"}, &out, &errOut)
	if code == 0 {
		t.Fatalf("expected non-zero exit for invalid --for-thread UUID")
	}
	if !strings.Contains(errOut.String(), "--for-thread must be a lowercase conversation UUID") {
		t.Fatalf("stderr = %q", errOut.String())
	}

	longTitle := strings.Repeat("a", 80)
	line := formatStartingLine("weasley-1", longTitle)
	rest := strings.TrimPrefix(line, "starting: weasley-1 | ")
	if len(rest) != 60 {
		t.Fatalf("title len = %d, want 60 (%q)", len(rest), line)
	}
}
