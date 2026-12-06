package adapter

import (
	"context"
	"encoding/json"
	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestClaudeManagedSessionKeepsTheCLIsOwnStateAndResumes(t *testing.T) {
	workspace := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	request := contract.Request{
		ExecutionMode: "full_access", NativeTools: []string{"Write", "Bash"},
		SessionKey: "sess-author-1", SessionMode: "fresh",
	}
	args, env, cwd := runNativeFixture(t, request, workspace)
	if capturedArg(args, "--resume") != "" || strings.Contains(args, "--no-session-persistence") {
		t.Fatalf("fresh managed invocation did not enable persistence: %s", args)
	}
	if capturedArg(args, "--permission-mode") != "bypassPermissions" || capturedArg(args, "--tools") != "Write,Bash" {
		t.Fatalf("explicit full-access tools were not launched: %s", args)
	}
	if cwd != workspace && !strings.Contains(cwd, strings.TrimPrefix(workspace, "/private")) {
		t.Fatalf("native execution cwd=%q, want authorized workspace %q", cwd, workspace)
	}
	// A managed session stays in the CLI's own state directory so OAuth
	// refresh, prompt cache and the user's own history are preserved. SessionKey
	// is an opaque ledger identity, never a directory created on disk.
	if !strings.Contains(env, "CLAUDE_CONFIG_DIR="+filepath.Join(home, ".claude")+"\n") {
		t.Fatalf("managed Claude did not keep its native state: %s", env)
	}
	if capturedArg(args, "--settings") == "" {
		t.Fatalf("the scoped MCP settings argument was missing: %s", args)
	}

	request.SessionMode, request.SessionID = "resume", "11111111-1111-4111-8111-111111111111"
	args, _, _ = runNativeFixture(t, request, workspace)
	if capturedArg(args, "--resume") != request.SessionID || strings.Contains(args, "--no-session-persistence") {
		t.Fatalf("resume invocation lost its exact native identity: %s", args)
	}
}

func TestClaudeResumeAcknowledgementRejectsChangedIdentity(t *testing.T) {
	const expected = "11111111-1111-4111-8111-111111111111"
	for _, test := range []struct {
		name, observed, mode string
		wantFailure          bool
	}{
		{name: "exact identity", observed: expected, mode: "resume"},
		{name: "changed identity", observed: "22222222-2222-4222-8222-222222222222", mode: "resume", wantFailure: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			events := []capturedEvent{}
			observe := func(kind string, data map[string]any) error {
				events = append(events, capturedEvent{kind: kind, data: data})
				return nil
			}
			gate, err := bridge.New(ctx, nil, func(context.Context, string, json.RawMessage) (string, error) { return "", nil }, observe)
			if err != nil {
				t.Fatal(err)
			}
			defer gate.Close()
			gate.SetSession("resume", expected, true)
			live := bridge.NewLiveness(ctx, cancel, observe, time.Minute, time.Minute, "stop")
			live.Dispatched()
			stream := `{"type":"system","subtype":"init","session_id":"` + test.observed + `","tools":[]}` + "\n" +
				`{"type":"result","subtype":"success","session_id":"` + test.observed + `"}` + "\n"
			err = parseClaude(strings.NewReader(stream), gate, live)
			if test.wantFailure {
				if contract.FailureKindOf(err) != contract.FailureProtocol {
					t.Fatalf("changed resume was accepted: %v", err)
				}
				for _, event := range events {
					if event.kind == "native_session" {
						t.Fatalf("invalid resume emitted a runner acknowledgement: %+v", event.data)
					}
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, event := range events {
				if event.kind == "native_session" && event.data["session_id"] == expected && event.data["mode"] == test.mode {
					found = true
				}
			}
			if !found {
				t.Fatalf("valid resume was not acknowledged: %+v", events)
			}
		})
	}
}
