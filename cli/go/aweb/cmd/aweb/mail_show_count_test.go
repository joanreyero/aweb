package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

var (
	countTraced = regexp.MustCompile(`(?m)^AW TRACE request: GET \S*?(/v1/(?:messages|conversations)\S*)`)
	countThread = regexp.MustCompile(`conversations/([0-9a-f-]{36})`)
	countID     = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	countAsker  = regexp.MustCompile(`participant_did=[^&]+`)
)

// What one `aweb mail show` of a person asks of the real service: how many
// requests, and how many of them read a thread whole (limit=500). It checks no
// number, it prints them; scripts/count-mail-show runs it for any commit of the
// client. It reads the client's own trace, and stands on no other change.
func TestCountTheRequestsOfAMailShow(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	w := newSyncAgentWorld(t, ctx)

	names := map[string]string{}
	open := func(name, parent string) string {
		args := []string{"send", "--to-did", w.founderID, "--subject", name, "--body", name + " starts."}
		if parent != "" {
			args = append(args, "--parent", parent)
		}
		id := w.agent(args...).thread(t).ConversationID
		names[id] = name
		w.agent("send", "--conversation-id", id, "--body", "One more step.").thread(t)
		return id
	}
	parent := open("the parent", "")
	child := open("the child", parent)
	second := open("a second child", parent)
	grandchild := open("the grandchild", child)
	plain := open("a thread with no parent", "")

	show := func(what string, threads []string, flags ...string) {
		t.Helper()
		t.Setenv("AW_TRACE", "1")
		trace := tracedErrors(t, func() {
			for _, id := range threads {
				var stdout, stderr bytes.Buffer
				args := append(append([]string{"mail", "show", "--conversation-id", id}, w.asFounder...), flags...)
				if exit := runCLI(args, &stdout, &stderr); exit != 0 {
					t.Fatalf("aweb %v: exit %d: %s%s", args, exit, stdout.String(), stderr.String())
				}
			}
		})
		t.Setenv("AW_TRACE", "")
		requests := countTraced.FindAllStringSubmatch(trace, -1)
		if len(requests) == 0 {
			t.Fatalf("%s: the client's trace names no request", what)
		}
		whole := 0
		lines := map[string]int{}
		for _, request := range requests {
			line := countAsker.ReplaceAllString(request[1], "participant_did=…")
			if strings.Contains(line, "limit=500") {
				whole++
			}
			if thread := countThread.FindStringSubmatch(line); thread != nil && names[thread[1]] != "" {
				line += "  (" + names[thread[1]] + ")"
			}
			lines[countID.ReplaceAllString(line, "{id}")]++
		}
		t.Logf("%s: %d requests, whole reads: %d", what, len(requests), whole)
		var sorted []string
		for line := range lines {
			sorted = append(sorted, line)
		}
		slices.Sort(sorted)
		for _, line := range sorted {
			t.Logf("  %d  %s", lines[line], line)
		}
	}

	show("no parent, --limit 500", []string{plain}, "--limit", "500", "--json")
	show("a child, --limit 500", []string{child}, "--limit", "500", "--json")
	show("a grandchild, --limit 500", []string{grandchild}, "--limit", "500", "--json")
	show("two children of one parent, one after the other, --limit 500", []string{child, second}, "--limit", "500", "--json")
	show("a child, --newest 1", []string{child}, "--newest", "1", "--json")
	show("a child, --newest 1, as text", []string{child}, "--newest", "1")
}

// tracedErrors is what do writes on the process's standard error, where the
// client's trace goes.
func tracedErrors(t *testing.T, do func()) string {
	t.Helper()
	file, err := os.Create(filepath.Join(t.TempDir(), "trace"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	before := os.Stderr
	os.Stderr = file
	defer func() { os.Stderr = before }()
	do()
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	trace, err := io.ReadAll(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(trace)
}
