package claude

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
)

func TestClaudeAppendSystemArgsAndOptionalCapabilities(t *testing.T) {
	req := contract.Request{
		Executor: "claude",
		System:   "Static persona and core rules.",
	}
	base := ExecutionArgs("/tmp/mcp.json", "/tmp/settings.json", nil, req)
	idx := slices.Index(base, "--append-system-prompt")
	if idx < 0 || idx+1 >= len(base) || base[idx+1] != req.System {
		t.Fatalf("missing --append-system-prompt in ExecutionArgs: %v", base)
	}
	if slices.Contains(base, "--exclude-dynamic-system-prompt-sections") || slices.Contains(base, "--system-prompt-snapshot") {
		t.Fatalf("optional cache flags emitted without capability probe: %v", base)
	}

	withCaps := appendClaudeCapabilityArgs(base, []string{
		"claude_exclude_dynamic_system=supported",
		"claude_system_prompt_snapshot=supported",
	})
	if !slices.Contains(withCaps, "--exclude-dynamic-system-prompt-sections") {
		t.Fatalf("missing --exclude-dynamic-system-prompt-sections: %v", withCaps)
	}
	snapIdx := slices.Index(withCaps, "--system-prompt-snapshot")
	if snapIdx < 0 || snapIdx+1 >= len(withCaps) || withCaps[snapIdx+1] != "on" {
		t.Fatalf("missing --system-prompt-snapshot on: %v", withCaps)
	}
	count := 0
	for _, arg := range withCaps {
		if arg == "--append-system-prompt" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("--append-system-prompt duplicated %d times: %v", count, withCaps)
	}

	bidi := BidirectionalArgs("/tmp/mcp.json", "/tmp/settings.json", nil, req)
	bidiIdx := slices.Index(bidi, "--append-system-prompt")
	if bidiIdx < 0 || bidiIdx+1 >= len(bidi) || bidi[bidiIdx+1] != req.System {
		t.Fatalf("missing --append-system-prompt in BidirectionalArgs: %v", bidi)
	}
}

func TestClaudeDisallowedToolsBlocks21352OrchestrationSchedulingAndWorktree(t *testing.T) {
	wantBlocked := []string{
		"Agent", "Task", "TeamCreate", "SendMessage",
		"CronCreate", "CronDelete", "CronList",
		"EnterWorktree", "ExitWorktree",
		"ListAgents", "Monitor", "ReportFindings",
		"ScheduleWakeup", "TaskStop", "Workflow",
	}
	req := contract.Request{
		Executor:         "claude",
		ExecutionMode:    "full_access",
		TrustedExecution: true,
	}
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"BidirectionalArgs", BidirectionalArgs("/tmp/mcp.json", "/tmp/settings.json", nil, req)},
		{"ExecutionArgs", ExecutionArgs("/tmp/mcp.json", "/tmp/settings.json", nil, req)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			idx := slices.Index(tc.args, "--disallowedTools")
			if idx < 0 || idx+1 >= len(tc.args) {
				t.Fatalf("%s missing --disallowedTools: %v", tc.name, tc.args)
			}
			got := strings.Split(tc.args[idx+1], ",")
			for _, tool := range wantBlocked {
				if !slices.Contains(got, tool) {
					t.Fatalf("%s --disallowedTools missing %q: %v", tc.name, tool, got)
				}
			}
			if slices.Contains(got, "ToolSearch") {
				t.Fatalf("%s unexpectedly disallowed ToolSearch (needed for deferred tools): %v", tc.name, got)
			}
		})
	}
}

type nopWriteCloser struct{ bytes.Buffer }

func (*nopWriteCloser) Close() error { return nil }

func TestClaudePreToolUseMatcherIncludesNotebookEdit(t *testing.T) {
	var buf nopWriteCloser
	ctrl := newClaudeControl(&buf, nil, nil, nil, nil, "", "hi")
	if err := ctrl.begin(); err != nil {
		t.Fatal(err)
	}
	var payload struct {
		Request struct {
			Hooks struct {
				PreToolUse []struct {
					Matcher string `json:"matcher"`
				} `json:"PreToolUse"`
			} `json:"hooks"`
		} `json:"request"`
	}
	if err := json.Unmarshal(buf.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal initialize frame: %v", err)
	}
	if len(payload.Request.Hooks.PreToolUse) == 0 {
		t.Fatal("missing PreToolUse hook registration")
	}
	matcher := payload.Request.Hooks.PreToolUse[0].Matcher
	if !slices.Contains(strings.Split(matcher, "|"), "NotebookEdit") {
		t.Fatalf("PreToolUse matcher %q does not include NotebookEdit", matcher)
	}
}

func TestClaudeTrustedFullAccessAuditsNotebookEditAndToolSearch(t *testing.T) {
	ws := t.TempDir()
	stream := claudeFrames(
		`{"type":"system","subtype":"init","session_id":"`+nativeSession+`","tools":["Read","Write","Edit","NotebookEdit","ToolSearch"]}`,
		`{"type":"assistant","message":{"id":"m1","content":[{"type":"tool_use","id":"ts_1","name":"ToolSearch","input":{"query":"select:NotebookEdit"}}]}}`,
		`{"type":"user","message":{"id":"u1","content":[{"type":"tool_result","tool_use_id":"ts_1","content":"loaded NotebookEdit"}]}}`,
		`{"type":"assistant","message":{"id":"m2","content":[{"type":"tool_use","id":"nb_1","name":"NotebookEdit","input":{"notebook_path":"`+ws+`/demo.ipynb","new_source":"x=2"}}]}}`,
		`{"type":"user","message":{"id":"u2","content":[{"type":"tool_result","tool_use_id":"nb_1","content":"updated cell"}]}}`,
		`{"type":"assistant","message":{"id":"m3","content":[{"type":"text","text":"done"}]}}`,
		claudeResultFrame(),
	)

	var seenArgs []string
	var started, finished []string
	opts := contract.RunOptions{
		SkipCheck: true,
		Adapter:   contract.AdapterInfo{ID: "claude", Version: "2.1.352", Supported: true, Adapter: "claude-stream-json"},
		Settings:  map[string]any{"env": map[string]string{"ANTHROPIC_AUTH_TOKEN": "fixture"}},
		Command: func(_ string, args ...string) *exec.Cmd {
			seenArgs = append([]string{}, args...)
			return exec.Command("sh", "-c", "cat >/dev/null; printf '%s' \"$FIXTURE_STREAM\"")
		},
		ExtraEnv: map[string]string{"FIXTURE_STREAM": stream},
	}
	req := contract.Request{
		Executor:         "claude",
		ExecutionMode:    "full_access",
		TrustedExecution: true,
		WorkspaceRoot:    ws,
		WorkingDirectory: ws,
		Messages:         []contract.Message{{Role: "user", Content: []contract.Block{{Type: "text", Text: "edit notebook"}}}},
	}
	err := New().Run(t.Context(), req, func(context.Context, string, json.RawMessage) (string, error) {
		return "", io.EOF
	}, func(kind string, data map[string]any) error {
		switch kind {
		case "tool_started":
			if data["origin"] == "native" {
				started = append(started, data["name"].(string))
			}
		case "tool_finished":
			if data["origin"] == "native" {
				finished = append(finished, data["name"].(string))
			}
		}
		return nil
	}, opts)
	if err != nil {
		t.Fatalf("Driver.Run failed: %v", err)
	}
	for _, want := range []string{"NotebookEdit", "ToolSearch"} {
		if !slices.Contains(started, want) {
			t.Errorf("native tool_started missing %q: got %v", want, started)
		}
		if !slices.Contains(finished, want) {
			t.Errorf("native tool_finished missing %q: got %v", want, finished)
		}
	}
	disIdx := slices.Index(seenArgs, "--disallowedTools")
	if disIdx < 0 || disIdx+1 >= len(seenArgs) || !strings.Contains(seenArgs[disIdx+1], "Workflow") {
		t.Errorf("launched args missing expanded --disallowedTools: %v", seenArgs)
	}
}

func TestDiscoveryAllowsOnlyHostToolsWithoutEnteringPlanMode(t *testing.T) {
	for _, launch := range []func(string, string, []string, contract.Request) []string{ExecutionArgs, BidirectionalArgs} {
		for _, discovery := range []bool{false, true} {
			req := contract.Request{ReadOnly: true, ProjectDiscovery: discovery, ExecutionMode: "workspace_autonomous"}
			args := launch("mcp.json", "settings.json", []string{"Read", "Bash", "Edit", "Write"}, req)
			mode := args[slices.Index(args, "--permission-mode")+1]
			tools := args[slices.Index(args, "--tools")+1]
			allowed := args[slices.Index(args, "--allowedTools")+1]
			if (mode == "plan") == discovery || mode == "bypassPermissions" || tools != "Read" || !strings.Contains(allowed, "mcp__cocogem__*") || strings.Contains(allowed, "Write") {
				t.Fatalf("native tool boundary changed: %v", args)
			}
		}
	}
}
