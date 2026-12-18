package pi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/AcSunday/cocogem/internal/adapter/bridge"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/security/pathscope"
	"github.com/AcSunday/cocogem/internal/security/sandbox"
)

func postPiGate(t *testing.T, broker *bridge.GateBroker, path string, body any) (*http.Response, []byte) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, broker.URL()+path, bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+broker.Token())
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, data
}

func TestPiGateFinalizeCommitsStagedWriteAndReleasesLock(t *testing.T) {
	area := t.TempDir()
	root := filepath.Join(area, "workspace")
	staging := filepath.Join(area, "staged")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(staging, 0700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(area, "outside.txt")
	gate := newTestGate(t, nil, discardObserve)
	req := contract.Request{
		WorkspaceRoot: root,
		ExecutionMode: "workspace_autonomous",
		AuthorizeNative: func(_ context.Context, perm contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
			return contract.NativePermissionDecision{
				Allow:         true,
				Scope:         contract.NativeScopeOnce,
				ResourceScope: perm.Resource,
			}, nil
		},
	}
	approver := bridge.NewNativeApprover(gate, nil, req, "pi", nil)
	broker, err := bridge.NewGateBroker(approver, nil, staging, root, "pi")
	if err != nil {
		t.Fatal(err)
	}
	defer broker.Close()
	mountPiGateHandler(broker)

	resp, body := postPiGate(t, broker, "/gate/pi/tool_call", map[string]any{
		"call_id": "call_w1",
		"name":    "write",
		"input":   map[string]any{"path": outside, "content": "FIRST"},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("tool_call status=%d body=%q", resp.StatusCode, string(body))
	}
	var decision bridge.GateDecision
	if err := json.Unmarshal(body, &decision); err != nil || !decision.Allow {
		t.Fatalf("first write denied: decision=%+v err=%v", decision, err)
	}
	var rewritten struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(decision.Input, &rewritten); err != nil || rewritten.Path == "" || rewritten.Path == outside {
		t.Fatalf("expected staged path rewrite, got %s", string(decision.Input))
	}
	if err := os.WriteFile(rewritten.Path, []byte("FIRST"), 0600); err != nil {
		t.Fatal(err)
	}
	finResp, finBody := postPiGate(t, broker, "/gate/pi/finalize", map[string]any{
		"call_id":  "call_w1",
		"is_error": false,
	})
	if finResp.StatusCode != http.StatusOK {
		t.Fatalf("finalize status=%d want=200 body=%q", finResp.StatusCode, string(finBody))
	}
	var finResult struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(finBody, &finResult); err != nil || !finResult.OK {
		t.Fatalf("finalize body=%q want ok=true", string(finBody))
	}
	if got, err := os.ReadFile(outside); err != nil || string(got) != "FIRST" {
		t.Fatalf("outside file after first finalize=%q err=%v, want FIRST", string(got), err)
	}

	respFail, bodyFail := postPiGate(t, broker, "/gate/pi/tool_call", map[string]any{
		"call_id": "call_w_fail",
		"name":    "write",
		"input":   map[string]any{"path": outside, "content": "BROKEN"},
	})
	if respFail.StatusCode != http.StatusOK {
		t.Fatalf("fail write tool_call status=%d body=%q", respFail.StatusCode, string(bodyFail))
	}
	var failDec bridge.GateDecision
	if err := json.Unmarshal(bodyFail, &failDec); err != nil || !failDec.Allow {
		t.Fatalf("fail write denied: %+v", failDec)
	}
	var failRewritten struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(failDec.Input, &failRewritten); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(failRewritten.Path); err != nil {
		t.Fatal(err)
	}
	failFinResp, failFinBody := postPiGate(t, broker, "/gate/pi/finalize", map[string]any{
		"call_id":  "call_w_fail",
		"is_error": false,
	})
	if failFinResp.StatusCode != http.StatusConflict {
		t.Fatalf("failed finalize status=%d want=409 body=%q", failFinResp.StatusCode, string(failFinBody))
	}
	var failFinResult struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(failFinBody, &failFinResult); err != nil || failFinResult.OK || failFinResult.Error == "" {
		t.Fatalf("failed finalize body=%q want JSON {ok:false,error:...}", string(failFinBody))
	}
	extSrc := piGateExtensionSource("http://127.0.0.1:1", "tok")
	if !strings.Contains(extSrc, "isError: true") {
		t.Fatalf("piGateExtensionSource does not propagate finalize failures as tool_result isError")
	}

	resp2, body2 := postPiGate(t, broker, "/gate/pi/tool_call", map[string]any{
		"call_id": "call_w2",
		"name":    "write",
		"input":   map[string]any{"path": outside, "content": "SECOND"},
	})
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("second tool_call status=%d body=%q", resp2.StatusCode, string(body2))
	}
	var decision2 bridge.GateDecision
	if err := json.Unmarshal(body2, &decision2); err != nil || !decision2.Allow {
		t.Fatalf("second write to same outside file refused: decision=%+v err=%v", decision2, err)
	}
	var rewritten2 struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(decision2.Input, &rewritten2); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rewritten2.Path, []byte("DISCARDED"), 0600); err != nil {
		t.Fatal(err)
	}
	errResp, errBody := postPiGate(t, broker, "/gate/pi/finalize", map[string]any{
		"call_id":  "call_w2",
		"is_error": true,
	})
	if errResp.StatusCode != http.StatusOK {
		t.Fatalf("error finalize status=%d body=%q", errResp.StatusCode, string(errBody))
	}
	if got, err := os.ReadFile(outside); err != nil || string(got) != "FIRST" {
		t.Fatalf("is_error finalize mutated outside file: %q err=%v", string(got), err)
	}

	resp3, body3 := postPiGate(t, broker, "/gate/pi/tool_call", map[string]any{
		"call_id": "call_w3",
		"name":    "write",
		"input":   map[string]any{"path": outside, "content": "THIRD"},
	})
	if resp3.StatusCode != http.StatusOK {
		t.Fatalf("third tool_call status=%d body=%q", resp3.StatusCode, string(body3))
	}
	var decision3 bridge.GateDecision
	if err := json.Unmarshal(body3, &decision3); err != nil || !decision3.Allow {
		t.Fatalf("third write refused: %+v err=%v", decision3, err)
	}
	var rewritten3 struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(decision3.Input, &rewritten3); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(rewritten3.Path); err != nil {
		t.Fatal(err)
	}
	conflictResp, conflictBody := postPiGate(t, broker, "/gate/pi/finalize", map[string]any{
		"call_id":  "call_w3",
		"is_error": false,
	})
	if conflictResp.StatusCode != http.StatusConflict {
		t.Fatalf("missing staged file finalize status=%d want=409 body=%q", conflictResp.StatusCode, string(conflictBody))
	}
}

func TestPiGateToolNamesReadOnly(t *testing.T) {
	gotReadOnly := piGateToolNames(contract.Request{ReadOnly: true})
	if !slices.Equal(gotReadOnly, []string{"read"}) {
		t.Fatalf("piGateToolNames(ReadOnly=true) = %v, want [read]", gotReadOnly)
	}
	gotWrite := piGateToolNames(contract.Request{ReadOnly: false})
	if !slices.Equal(gotWrite, []string{"read", "bash", "edit", "write"}) {
		t.Fatalf("piGateToolNames(ReadOnly=false) = %v, want [read bash edit write]", gotWrite)
	}
}

func TestPiPrepareAndNativeThinkingFlags(t *testing.T) {
	gate := newTestGate(t, nil, discardObserve)
	broker, err := bridge.NewGateBroker(nil, nil, t.TempDir(), t.TempDir(), "pi")
	if err != nil {
		t.Fatal(err)
	}
	defer broker.Close()

	emptyThinkingPlan := &Plan{Model: "fixture/model", Thinking: "", Settings: []byte(`{}`)}

	args, _, err := preparePi(contract.Request{Executor: "pi"}, t.TempDir(), gate, "", emptyThinkingPlan)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(args, "--thinking") {
		t.Fatalf("preparePi emitted --thinking for empty thinking level: %v", args)
	}

	nativeArgsEmpty, _, err := preparePiNative(contract.Request{Executor: "pi"}, t.TempDir(), gate, emptyThinkingPlan, broker, "")
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(nativeArgsEmpty, "--thinking") {
		t.Fatalf("preparePiNative emitted --thinking when both plan.Thinking and request.ThinkingLevel are empty: %v", nativeArgsEmpty)
	}

	nativeArgsForward, _, err := preparePiNative(contract.Request{Executor: "pi", ThinkingLevel: "high"}, t.TempDir(), gate, emptyThinkingPlan, broker, "")
	if err != nil {
		t.Fatal(err)
	}
	idx := slices.Index(nativeArgsForward, "--thinking")
	if idx < 0 || idx+1 >= len(nativeArgsForward) || nativeArgsForward[idx+1] != "high" {
		t.Fatalf("preparePiNative did not forward request.ThinkingLevel=high: %v", nativeArgsForward)
	}

	planWithThinking := &Plan{Model: "fixture/model", Thinking: "low", Settings: []byte(`{}`)}
	nativeArgsOverride, _, err := preparePiNative(contract.Request{Executor: "pi", ThinkingLevel: "max"}, t.TempDir(), gate, planWithThinking, broker, "")
	if err != nil {
		t.Fatal(err)
	}
	lastThinking := ""
	for i := 0; i < len(nativeArgsOverride)-1; i++ {
		if nativeArgsOverride[i] == "--thinking" {
			lastThinking = nativeArgsOverride[i+1]
		}
	}
	if lastThinking != "max" {
		t.Fatalf("preparePiNative did not override plan.Thinking with request.ThinkingLevel=max: %v", nativeArgsOverride)
	}
}

func TestPiRunNativeValidatesExecutionOptions(t *testing.T) {
	d := New(func(name string, args ...string) *exec.Cmd {
		t.Fatalf("unexpected process spawn %s %v", name, args)
		return nil
	})
	baseReq := contract.Request{
		Executor:      "pi",
		WorkspaceRoot: t.TempDir(),
		ExecutionMode: "workspace_autonomous",
		AuthorizeNative: func(context.Context, contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
			return contract.NativePermissionDecision{Scope: contract.NativeScopeDeny}, nil
		},
	}
	invalidThinking := baseReq
	invalidThinking.ThinkingLevel = "invalid-level"
	if err := d.RunNative(t.Context(), invalidThinking, func(context.Context, string, json.RawMessage) (string, error) { return "{}", nil }, discardObserve, contract.RunOptions{}); err == nil || !strings.Contains(err.Error(), "thinking_level") {
		t.Fatalf("invalid ThinkingLevel error = %v, want thinking_level validation error", err)
	}
	invalidCtx := baseReq
	invalidCtx.ContextSize = 10
	if err := d.RunNative(t.Context(), invalidCtx, func(context.Context, string, json.RawMessage) (string, error) { return "{}", nil }, discardObserve, contract.RunOptions{}); err == nil || !strings.Contains(err.Error(), "context_size") {
		t.Fatalf("invalid ContextSize error = %v, want context_size validation error", err)
	}
}

func TestPiRunNativeParityHelper(t *testing.T) {
	if os.Getenv("COCOGEM_PI_NATIVE_PARITY_HELPER") != "1" {
		return
	}
	args := os.Args[slices.Index(os.Args, "--")+1:]
	if slices.Contains(args, "--no-mcp") && slices.Contains(args, "--no-tools") {
		input, _ := io.ReadAll(os.Stdin)
		if strings.Contains(string(input), `"cocogem-connection"`) {
			resp := map[string]any{
				"type": "response", "command": "get_state", "id": "cocogem-connection", "success": true,
				"data": map[string]any{
					"model":         map[string]any{"id": "fixture-model", "provider": "fixture", "api": "openai-completions", "baseUrl": "http://127.0.0.1:1/v1"},
					"thinkingLevel": "",
				},
			}
			_ = json.NewEncoder(os.Stdout).Encode(resp)
			os.Exit(0)
		}
		os.Exit(2)
	}
	if dump := os.Getenv("COCOGEM_PI_NATIVE_DUMP"); dump != "" {
		raw, _ := json.Marshal(map[string]any{"args": args, "env": os.Environ()})
		_ = os.WriteFile(dump, raw, 0600)
	}
	dec := json.NewDecoder(os.Stdin)
	for {
		var msg map[string]any
		if err := dec.Decode(&msg); err != nil {
			os.Exit(0)
		}
		switch msg["type"] {
		case "get_state":
			fmt.Printf(`{"id":"cocogem-state","type":"response","command":"get_state","success":true,"data":{"sessionId":"%s"}}`+"\n", piSession)
		case "prompt":
			fmt.Println(`{"id":"cocogem-prompt","type":"response","command":"prompt","success":true,"data":{"disposition":"started"}}`)
			fmt.Println(`{"type":"message_start","message":{"role":"assistant"}}`)
			fmt.Println(`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":"ok"}}`)
			fmt.Println(`{"type":"message_update","assistantMessageEvent":{"type":"text_end","contentIndex":0,"content":"ok"}}`)
			fmt.Println(`{"type":"message_end","message":{"role":"assistant","stopReason":"stop"}}`)
			fmt.Println(`{"type":"agent_settled","aborted":false}`)
		}
	}
}

func TestPiRunNativeSetsIOEnvAndFallsBackToInspectConnection(t *testing.T) {
	agentDir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", agentDir)
	t.Setenv("NO_PROXY", "corp.internal")
	t.Setenv("no_proxy", "")
	if err := os.WriteFile(filepath.Join(agentDir, "settings.json"), []byte(`{"defaultProvider":"fixture","defaultModel":"fixture-model"}`), 0600); err != nil {
		t.Fatal(err)
	}
	dump := filepath.Join(t.TempDir(), "dump.json")
	t.Setenv("COCOGEM_PI_NATIVE_DUMP", dump)

	root := t.TempDir()
	ioDir := filepath.Join(t.TempDir(), "io-work")
	if err := os.MkdirAll(ioDir, 0700); err != nil {
		t.Fatal(err)
	}

	d := New(func(_ string, args ...string) *exec.Cmd {
		cmd := exec.Command(os.Args[0], append([]string{"-test.run=TestPiRunNativeParityHelper", "--"}, args...)...)
		cmd.Env = append(os.Environ(), "COCOGEM_PI_NATIVE_PARITY_HELPER=1", "GORACE=atexit_sleep_ms=0")
		return cmd
	})

	var nativeTools []string
	req := contract.Request{
		Executor:         "pi",
		Model:            "default",
		ThinkingLevel:    "medium",
		ReadOnly:         true,
		ExecutionMode:    "workspace_autonomous",
		WorkspaceRoot:    root,
		WorkingDirectory: ioDir,
		AuthorizeNative: func(context.Context, contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
			return contract.NativePermissionDecision{Scope: contract.NativeScopeDeny}, nil
		},
	}
	plan, err := d.resolveLaunchPlan(t.Context(), req)
	if err != nil {
		t.Fatalf("resolveLaunchPlan with empty ExpectedConnection failed: %v", err)
	}
	if plan == nil || plan.Model != "fixture/fixture-model" {
		t.Fatalf("resolveLaunchPlan = %+v, want fixture/fixture-model", plan)
	}
	if _, err := sandbox.NewNative(t.TempDir()); err != nil {
		t.Skipf("native sandbox unavailable on this host: %v", err)
	}
	err = d.RunNative(t.Context(), req, func(context.Context, string, json.RawMessage) (string, error) {
		return "{}", nil
	}, func(kind string, data map[string]any) error {
		if kind == "native_adapter" {
			if list, ok := data["native_tools"].([]string); ok {
				nativeTools = append([]string{}, list...)
			}
		}
		return nil
	}, contract.RunOptions{})
	if err != nil {
		t.Fatalf("RunNative with empty ExpectedConnection failed: %v", err)
	}
	if !slices.Equal(nativeTools, []string{"read"}) {
		t.Fatalf("native_adapter native_tools = %v, want [read]", nativeTools)
	}
	raw, err := os.ReadFile(dump)
	if err != nil {
		t.Fatalf("read helper dump: %v", err)
	}
	var launched struct {
		Args []string `json:"args"`
		Env  []string `json:"env"`
	}
	if err := json.Unmarshal(raw, &launched); err != nil {
		t.Fatal(err)
	}
	idx := slices.Index(launched.Args, "--thinking")
	if idx < 0 || idx+1 >= len(launched.Args) || launched.Args[idx+1] != "medium" {
		t.Fatalf("RunNative args missing --thinking medium: %v", launched.Args)
	}
	envMap := map[string]string{}
	for _, entry := range launched.Env {
		k, v, _ := strings.Cut(entry, "=")
		envMap[k] = v
	}
	wantIORoot := pathscope.ResolvePhysical(ioDir)
	if envMap["COCOGEM_IO_DIR"] != wantIORoot ||
		envMap["COCOGEM_IO_INPUTS"] != filepath.Join(wantIORoot, "inputs") ||
		envMap["COCOGEM_IO_OUTPUTS"] != filepath.Join(wantIORoot, "outputs") {
		t.Fatalf("COCOGEM_IO env mismatch: DIR=%q INPUTS=%q OUTPUTS=%q, want root %q",
			envMap["COCOGEM_IO_DIR"], envMap["COCOGEM_IO_INPUTS"], envMap["COCOGEM_IO_OUTPUTS"], wantIORoot)
	}
	for _, key := range []string{"NO_PROXY", "no_proxy"} {
		for _, host := range []string{"127.0.0.1", "localhost", "::1", "corp.internal"} {
			if !strings.Contains(envMap[key], host) {
				t.Fatalf("%s=%q missing %q", key, envMap[key], host)
			}
		}
	}
}
