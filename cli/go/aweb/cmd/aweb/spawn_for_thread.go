package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"unicode/utf8"
)

const startingLinePrefix = "starting: "
const maxStartingTitleRunes = 60

// spawnValueFlags are the framework's `spawn` flags that take one value argument.
var spawnValueFlags = map[string]bool{
	"--agents-root": true, "--backend": true, "--base": true, "--branch": true,
	"--dir": true, "--expect-decision": true, "--harness": true, "--herdr-socket": true,
	"--idempotency-key": true, "--instance": true, "--launch-choice": true,
	"--launch-config": true, "--made-by-automation": true, "--max-age": true,
	"--model": true, "--name": true, "--parent": true, "--purpose": true,
	"--relation": true, "--relative-root": true, "--relative-to": true,
	"--repo": true, "--runtime": true, "--server": true, "--task": true,
	"--task-file": true, "--team": true, "--trigger-event": true,
	"--wake-cron": true, "--wake-every": true, "--wake-file": true,
	"--wake-json": true, "--wake-message": true, "--wake-message-file": true,
	"--wake-tz": true, "--work": true, "--work-dir": true,
}

// sendStartingLine sends the `starting: ` quiet line into the parent thread.
// When nil, defaultSendStartingLine is used; tests may set this hook.
var sendStartingLine func(ctx context.Context, conversationID, body string) error

func defaultSendStartingLine(_ context.Context, conversationID, body string) error {
	var out, errOut bytes.Buffer
	code := runCLI([]string{"mail", "send", "--conversation-id", conversationID, "--body", body}, &out, &errOut)
	if code != 0 {
		msg := strings.TrimSpace(errOut.String())
		if msg == "" {
			msg = strings.TrimSpace(out.String())
		}
		return fmt.Errorf("send starting line to %s: %s", conversationID, msg)
	}
	return nil
}

type forThreadParsed struct {
	present        bool
	conversationID string
	preview        bool
	jsonOutput     bool
	soul           string
	purpose        string
	name           string
	taskText       string
	hasTaskText    bool
	taskFile       string
	forwardedArgs  []string
}

// parseForThreadArgs scans spawn args for --for-thread <conversation_id>.
// When --for-thread is absent, present is false and the caller takes the
// untouched syscall.Exec handoff path.
func parseForThreadArgs(args []string, globalJSON bool) (forThreadParsed, error) {
	var p forThreadParsed
	p.jsonOutput = globalJSON

	// First pass: check whether --for-thread is present at all.
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			break
		}
		if a == "--for-thread" || strings.HasPrefix(a, "--for-thread=") {
			p.present = true
			break
		}
	}
	if !p.present {
		return p, nil
	}

	positionals := 0
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--for-thread" {
			if i+1 >= len(args) {
				return p, usage("--for-thread requires a conversation UUID")
			}
			i++
			p.conversationID = strings.TrimSpace(args[i])
			continue
		}
		if val, ok := strings.CutPrefix(a, "--for-thread="); ok {
			p.conversationID = strings.TrimSpace(val)
			continue
		}
		if a == "--preview" {
			p.preview = true
			p.forwardedArgs = append(p.forwardedArgs, a)
			continue
		}
		if a == "--json" || a == "--json=true" {
			p.jsonOutput = true
			p.forwardedArgs = append(p.forwardedArgs, a)
			continue
		}
		if a == "--provider" {
			p.forwardedArgs = append(p.forwardedArgs, a)
			for k := 0; k < 2 && i+1 < len(args); k++ {
				i++
				p.forwardedArgs = append(p.forwardedArgs, args[i])
			}
			continue
		}
		if a == "--task" {
			if i+1 >= len(args) {
				return p, usage("--task requires a value")
			}
			i++
			p.taskText = args[i]
			p.hasTaskText = true
			continue
		}
		if val, ok := strings.CutPrefix(a, "--task="); ok {
			p.taskText = val
			p.hasTaskText = true
			continue
		}
		if a == "--task-file" {
			if i+1 >= len(args) {
				return p, usage("--task-file requires a path")
			}
			i++
			p.taskFile = args[i]
			continue
		}
		if val, ok := strings.CutPrefix(a, "--task-file="); ok {
			p.taskFile = val
			continue
		}
		if a == "--purpose" && i+1 < len(args) {
			p.purpose = args[i+1]
			p.forwardedArgs = append(p.forwardedArgs, a, args[i+1])
			i++
			continue
		}
		if val, ok := strings.CutPrefix(a, "--purpose="); ok {
			p.purpose = val
			p.forwardedArgs = append(p.forwardedArgs, a)
			continue
		}
		if a == "--name" && i+1 < len(args) {
			p.name = args[i+1]
			p.forwardedArgs = append(p.forwardedArgs, a, args[i+1])
			i++
			continue
		}
		if val, ok := strings.CutPrefix(a, "--name="); ok {
			p.name = val
			p.forwardedArgs = append(p.forwardedArgs, a)
			continue
		}
		if spawnValueFlags[a] {
			p.forwardedArgs = append(p.forwardedArgs, a)
			if i+1 < len(args) {
				i++
				p.forwardedArgs = append(p.forwardedArgs, args[i])
			}
			continue
		}
		if strings.HasPrefix(a, "-") {
			p.forwardedArgs = append(p.forwardedArgs, a)
			continue
		}
		positionals++
		if positionals == 1 {
			p.soul = a
			p.forwardedArgs = append(p.forwardedArgs, a)
			continue
		}
		if positionals == 2 {
			p.taskText = a
			p.hasTaskText = true
			continue
		}
		p.forwardedArgs = append(p.forwardedArgs, a)
	}

	if !conversationUUID.MatchString(p.conversationID) {
		return p, usage("--for-thread must be a lowercase conversation UUID, got %q", p.conversationID)
	}
	if p.hasTaskText && p.taskFile != "" {
		return p, usage("choose one of --task or --task-file, not both")
	}
	return p, nil
}

// forThreadTaskBlock builds the header block prepended to the spawned agent's
// task when --for-thread <conversation_id> is given.
func forThreadTaskBlock(conversationID string) string {
	return fmt.Sprintf(
		"## Parent thread\n"+
			"You work for thread `%s`.\n"+
			"When you open a thread with the person, make it a child of that thread:\n"+
			"  aweb mail send --to <person> --subject \"<title>\" --parent %s --body-file <file>\n"+
			"Do not open a thread with the person without `--parent %s`.",
		conversationID, conversationID, conversationID,
	)
}

// formatStartingLine formats the wire body for the `starting: ` quiet line:
// `starting: <agentName> | <title>` with title trimmed, single-line, and cut
// at 60 Unicode code points.
func formatStartingLine(agentName, rawTitle string) string {
	name := strings.TrimSpace(agentName)
	title := strings.Join(strings.Fields(strings.TrimLeft(strings.TrimSpace(rawTitle), "#")), " ")
	title = strings.ReplaceAll(title, " | ", " - ")
	if title == "" {
		title = name
	}
	if utf8.RuneCountInString(title) > maxStartingTitleRunes {
		runes := []rune(title)
		title = strings.TrimSpace(string(runes[:maxStartingTitleRunes]))
	}
	return startingLinePrefix + name + " | " + title
}

func deriveStartingTitle(p forThreadParsed, originalTask, spawnedAgent string) string {
	if strings.TrimSpace(p.purpose) != "" {
		return p.purpose
	}
	for _, line := range strings.Split(strings.ReplaceAll(originalTask, "\r\n", "\n"), "\n") {
		cleaned := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "#"))
		if cleaned != "" {
			return cleaned
		}
	}
	if strings.TrimSpace(p.soul) != "" {
		return p.soul
	}
	return spawnedAgent
}

type spawnFrameworkEnvelope struct {
	OK     bool                 `json:"ok"`
	Result json.RawMessage      `json:"result"`
	Error  *spawnFrameworkError `json:"error"`
}

type spawnFrameworkError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type spawnJSONResult struct {
	Instance string `json:"instance"`
	Agent    string `json:"agent"`
	Home     string `json:"home"`
}

func runSpawnForThread(ctx context.Context, out, errOut io.Writer, p forThreadParsed) error {
	framework, err := foregroundFramework()
	if err != nil {
		return refuse(codeFrameworkRefused, "%v", err)
	}
	proof, interpreter, err := framework.Prove()
	if err != nil {
		return refuse(codeFrameworkRefused, "%v", err)
	}

	originalTask := p.taskText
	if p.taskFile != "" {
		data, err := os.ReadFile(p.taskFile)
		if err != nil {
			return fmt.Errorf("read --task-file %s: %w", p.taskFile, err)
		}
		originalTask = string(data)
	}

	block := forThreadTaskBlock(p.conversationID)
	combinedTask := block + "\n"
	if strings.TrimSpace(originalTask) != "" {
		combinedTask = block + "\n\n" + originalTask
	}

	tmpFile, err := os.CreateTemp("", "aweb-spawn-for-thread-*.md")
	if err != nil {
		return fmt.Errorf("create task file: %w", err)
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)
	if err := os.Chmod(tmpPath, 0o600); err != nil {
		tmpFile.Close()
		return fmt.Errorf("chmod task file: %w", err)
	}
	if _, err := tmpFile.WriteString(combinedTask); err != nil {
		tmpFile.Close()
		return fmt.Errorf("write task file: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("close task file: %w", err)
	}

	fwArgs := append([]string{"spawn"}, p.forwardedArgs...)
	fwArgs = append(fwArgs, "--task-file", tmpPath)
	hasJSON := false
	for _, a := range fwArgs {
		if a == "--json" || a == "--json=true" {
			hasJSON = true
			break
		}
	}
	if !hasJSON {
		fwArgs = append(fwArgs, "--json")
	}

	if ctx == nil {
		ctx = context.Background()
	}
	cmd := exec.CommandContext(ctx, interpreter.Path, append([]string{proof.Launcher}, fwArgs...)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()

	trimmed := bytes.TrimSpace(stdout.Bytes())
	var env spawnFrameworkEnvelope
	parsedOK := len(trimmed) > 0 && json.Unmarshal(trimmed, &env) == nil

	if runErr != nil || !parsedOK || !env.OK {
		if parsedOK && env.Error != nil {
			return refuse(env.Error.Code, "%s", env.Error.Message)
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		if msg == "" && runErr != nil {
			msg = runErr.Error()
		}
		return fmt.Errorf("spawn failed: %s", msg)
	}

	var spawned spawnJSONResult
	_ = json.Unmarshal(env.Result, &spawned)
	instanceName := spawned.Instance
	if instanceName == "" {
		instanceName = p.name
	}
	if instanceName == "" {
		instanceName = p.soul
	}
	title := deriveStartingTitle(p, originalTask, spawned.Agent)
	startingLine := formatStartingLine(instanceName, title)

	if p.preview {
		if p.jsonOutput {
			return json.NewEncoder(out).Encode(map[string]any{
				"preview":       env.Result,
				"for_thread":    p.conversationID,
				"task_block":    block,
				"starting_line": startingLine,
				"sent":          false,
			})
		}
		fmt.Fprintf(out, "preview %s → %s (for thread %s; nothing was created)\n", spawned.Agent, instanceName, p.conversationID)
		fmt.Fprintf(out, "\n%s\n\n", block)
		fmt.Fprintf(out, "would send to thread %s: %s\n", p.conversationID, startingLine)
		return nil
	}

	sent := true
	sender := sendStartingLine
	if sender == nil {
		sender = defaultSendStartingLine
	}
	if sendErr := sender(ctx, p.conversationID, startingLine); sendErr != nil {
		sent = false
		fmt.Fprintf(errOut, "warning: spawned %s, but could not send starting line: %v\n", instanceName, sendErr)
	}

	if p.jsonOutput {
		return json.NewEncoder(out).Encode(map[string]any{
			"spawn":         env.Result,
			"for_thread":    p.conversationID,
			"starting_line": startingLine,
			"starting_sent": sent,
		})
	}
	fmt.Fprintf(out, "spawned %s (%s)\n", instanceName, spawned.Home)
	if sent {
		fmt.Fprintf(out, "sent to thread %s: %s\n", p.conversationID, startingLine)
	}
	return nil
}
