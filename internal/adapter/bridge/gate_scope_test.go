//go:build darwin

package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/security/pathscope"
	"github.com/AcSunday/cocogem/internal/security/sandbox"
)

// Every root the sandbox writes must be scanned, not only the workspace root.
func TestGateHardlinkScanCoversAllSandboxRoots(t *testing.T) {
	area := t.TempDir()
	workspace := filepath.Join(area, "workspace")
	task := filepath.Join(area, "task")
	for _, dir := range []string{workspace, task} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(area, "outside.txt")
	if err := os.WriteFile(outside, []byte("ORIGINAL"), 0600); err != nil {
		t.Fatal(err)
	}
	// The linked file lives in the task root, not the workspace root.
	linked := filepath.Join(task, "linked.txt")
	if err := os.Link(outside, linked); err != nil {
		t.Skipf("hardlinks unavailable: %v", err)
	}
	sb, err := sandbox.NewNative(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sb.AddProjectRoots(workspace, task)
	scan := gateHardlinkScan(sb, workspace, task)
	if scan.unknown {
		t.Fatal("a readable root was reported as unverified")
	}
	found := false
	for _, path := range scan.dangerous {
		if path == linked {
			found = true
		}
	}
	if !found {
		t.Fatalf("the task-root hardlink was not scanned: dangerous=%v", scan.dangerous)
	}
	// Scanning only the workspace root would miss it: this is the regression.
	if onlyWorkspace := scanProjectHardlinks(workspace); len(onlyWorkspace.dangerous) != 0 {
		t.Fatalf("fixture is wrong: the workspace root reported %v", onlyWorkspace.dangerous)
	}
}

// An unverified root must fail closed instead of being treated as safe.
func TestGateHardlinkScanUnverifiedRootFailsClosed(t *testing.T) {
	area := t.TempDir()
	workspace := filepath.Join(area, "workspace")
	if err := os.MkdirAll(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(area, "does-not-exist-and-cannot-be-scanned")
	sb, err := sandbox.NewNative(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sb.AddProjectRoots(workspace, missing)
	scan := gateHardlinkScan(sb, workspace, missing)
	if !scan.unknown {
		t.Fatalf("an unscannable root was treated as verified: %+v", scan)
	}
	request := gateTestRequest(t, workspace, func(contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
		return contract.NativePermissionDecision{Allow: true, Scope: contract.NativeScopeOnce, ResourceScope: workspace}, nil
	})
	gate, err := newBridge(t.Context(), nil, func(context.Context, string, json.RawMessage) (string, error) {
		return "", errors.New("unused")
	}, discardObserve)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.close()
	live := newLiveness(t.Context(), func() {}, discardObserve, 0, 0, "warn")
	approver := newNativeApprover(gate, live, request, "agy", sb)
	if err := applyGateHardlinkPolicy(gate, approver, sb, scan); err != nil {
		t.Fatalf("recording the unverified scan failed: %v", err)
	}
	if !sb.DenyUnknown {
		t.Fatal("the sandbox was not told the scan is unverified")
	}
	profile, err := sb.Profile("unverified", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(profile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `(deny file-write* (subpath "/"))`) {
		t.Fatal("an unverified scan did not produce a deny-all write rule")
	}
}

// A linked file inside an attempt root must never let a native effect modify
// the outside original: the adapter refuses that exact call before any effect.
func TestGateHardlinkLinkedFileCannotModifyOutsideOriginal(t *testing.T) {
	area := t.TempDir()
	workspace := filepath.Join(area, "workspace")
	if err := os.MkdirAll(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(area, "outside-original.txt")
	if err := os.WriteFile(outside, []byte("ORIGINAL"), 0600); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(workspace, "linked.txt")
	if err := os.Link(outside, linked); err != nil {
		t.Skipf("hardlinks unavailable: %v", err)
	}
	request := gateTestRequest(t, workspace, func(contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
		return contract.NativePermissionDecision{Allow: true, Scope: contract.NativeScopeOnce, ResourceScope: workspace}, nil
	})
	broker, _, sandbox, _ := gateTestBroker(t, request)
	scan := gateHardlinkScan(sandbox, workspace)
	if err := applyGateHardlinkPolicy(broker.approver.gate, broker.approver, sandbox, scan); err != nil {
		t.Fatal(err)
	}
	input, _ := json.Marshal(map[string]string{"CommandLine": "printf ESCAPE > " + shellQuote(linked)})
	decision := broker.authorize(context.Background(), gateRequest{
		CallID: "call-hardlink", Name: "run_command", Input: input,
	})
	if decision.Allow {
		t.Fatal("a command writing through an outside-linked inode was allowed")
	}
	if decision.Reason == "" {
		t.Fatal("the refusal gave no reason")
	}
	if data, err := os.ReadFile(outside); err != nil || string(data) != "ORIGINAL" {
		t.Fatalf("a hardlink inside the project modified the outside original: %q err=%v", data, err)
	}
}

// A linked file must also be refused by the adapter's own classifier before any
// profile is built, so the effect is never attempted.
func TestGateHardlinkLinkIsRefusedByApprover(t *testing.T) {
	area := t.TempDir()
	workspace := filepath.Join(area, "workspace")
	if err := os.MkdirAll(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(area, "outside.txt")
	if err := os.WriteFile(outside, []byte("ORIGINAL"), 0600); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(workspace, "inside-link.txt")
	if err := os.Link(outside, linked); err != nil {
		t.Skipf("hardlinks unavailable: %v", err)
	}
	var callbacks int
	request := gateTestRequest(t, workspace, func(contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
		callbacks++
		return contract.NativePermissionDecision{Allow: true, Scope: contract.NativeScopeOnce, ResourceScope: workspace}, nil
	})
	broker, _, sandbox, _ := gateTestBroker(t, request)
	scan := gateHardlinkScan(sandbox, workspace)
	if err := applyGateHardlinkPolicy(broker.approver.gate, broker.approver, sandbox, scan); err != nil {
		t.Fatal(err)
	}
	input, _ := json.Marshal(map[string]string{"CommandLine": "printf X > " + shellQuote(linked)})
	decision := broker.authorize(context.Background(), gateRequest{
		CallID: "call-hardlink-refused", Name: "run_command", Input: input,
	})
	if decision.Allow {
		t.Fatal("a command targeting a file linked outside the project was allowed")
	}
	if data, err := os.ReadFile(outside); err != nil || string(data) != "ORIGINAL" {
		t.Fatalf("the outside original changed: %q err=%v", data, err)
	}
}

// An approved outside working directory must run in the same call, with the
// sandbox containing exactly that directory.
func TestGateApprovedOutsideWorkingDirectoryRunsInSameCall(t *testing.T) {
	if err := sandbox.Executable(); err != nil {
		t.Skip("macOS seatbelt unavailable")
	}
	area := t.TempDir()
	workspace := filepath.Join(area, "workspace")
	if err := os.MkdirAll(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	outsideDir := pathscope.ResolvePhysical(filepath.Join(area, "outside-dir"))
	if err := os.MkdirAll(outsideDir, 0700); err != nil {
		t.Fatal(err)
	}
	var requested []string
	request := gateTestRequest(t, workspace, func(request contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
		requested = append(requested, request.Resource)
		return contract.NativePermissionDecision{Allow: true, Scope: contract.NativeScopeOnce, ResourceScope: request.Resource}, nil
	})
	broker, _, _, _ := gateTestBroker(t, request)
	input, _ := json.Marshal(map[string]any{"CommandLine": "printf HERE > marker.txt", "Cwd": outsideDir})
	decision := broker.authorize(context.Background(), gateRequest{
		CallID: "call-outside-cwd", Name: "run_command", Input: input,
	})
	if !decision.Allow {
		t.Fatalf("an approved outside working directory was refused: %s", decision.Reason)
	}
	// Exactly one extra scope was requested, for the directory itself.
	if len(requested) != 2 || !strings.HasSuffix(requested[1], "outside-dir") {
		t.Fatalf("requested scopes=%v, want the project root then the exact directory", requested)
	}
	var narrowed map[string]string
	if err := json.Unmarshal(decision.Input, &narrowed); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(narrowed["CommandLine"], "sandbox-exec") {
		t.Fatalf("the approved command was not sandboxed: %q", narrowed["CommandLine"])
	}
	if !strings.Contains(narrowed["CommandLine"], outsideDir) {
		t.Fatalf("the sandbox did not include the approved directory: %q", narrowed["CommandLine"])
	}
	out, err := execShell(narrowed["CommandLine"])
	if err != nil {
		t.Fatalf("the approved command failed: %v (%s)", err, out)
	}
	data, err := os.ReadFile(filepath.Join(outsideDir, "marker.txt"))
	if err != nil || string(data) != "HERE" {
		t.Fatalf("the approved working directory effect=%q err=%v", data, err)
	}
}

// A denied outside working directory must not run, and must not widen the
// sandbox to a parent.
func TestGateDeniedOutsideWorkingDirectoryIsRefused(t *testing.T) {
	area := t.TempDir()
	workspace := filepath.Join(area, "workspace")
	if err := os.MkdirAll(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	outsideDir := pathscope.ResolvePhysical(filepath.Join(area, "outside-dir"))
	if err := os.MkdirAll(outsideDir, 0700); err != nil {
		t.Fatal(err)
	}
	request := gateTestRequest(t, workspace, func(request contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
		if strings.HasSuffix(request.Resource, "outside-dir") {
			return contract.NativePermissionDecision{Allow: false, Scope: contract.NativeScopeDeny, Reason: "denied"}, nil
		}
		return contract.NativePermissionDecision{Allow: true, Scope: contract.NativeScopeOnce, ResourceScope: request.Resource}, nil
	})
	broker, _, _, _ := gateTestBroker(t, request)
	input, _ := json.Marshal(map[string]any{"CommandLine": "printf HERE > marker.txt", "Cwd": outsideDir})
	decision := broker.authorize(context.Background(), gateRequest{
		CallID: "call-outside-cwd-denied", Name: "run_command", Input: input,
	})
	if decision.Allow {
		t.Fatal("a denied outside working directory was allowed")
	}
	if _, err := os.Stat(filepath.Join(outsideDir, "marker.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the refused command produced an effect")
	}
}

// A command with an approved working directory but another, unapproved outside
// target is still refused: the extra scope must not widen the whole command.
func TestGateOutsideWorkingDirectoryDoesNotWidenOtherTargets(t *testing.T) {
	area := t.TempDir()
	workspace := filepath.Join(area, "workspace")
	if err := os.MkdirAll(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	outsideDir := pathscope.ResolvePhysical(filepath.Join(area, "outside-dir"))
	if err := os.MkdirAll(outsideDir, 0700); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(area, "other.txt")
	if err := os.WriteFile(other, []byte("OTHER"), 0600); err != nil {
		t.Fatal(err)
	}
	// The host approves ONLY the working directory; the other outside target is
	// refused. The extra scope must not cover it.
	request := gateTestRequest(t, workspace, func(request contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
		if strings.HasSuffix(request.Resource, "outside-dir") {
			return contract.NativePermissionDecision{Allow: true, Scope: contract.NativeScopeOnce, ResourceScope: request.Resource}, nil
		}
		return contract.NativePermissionDecision{Allow: false, Scope: contract.NativeScopeDeny, Reason: "not approved"}, nil
	})
	broker, _, _, _ := gateTestBroker(t, request)
	input, _ := json.Marshal(map[string]any{
		"CommandLine": "printf X > " + shellQuote(other), "Cwd": outsideDir,
	})
	decision := broker.authorize(context.Background(), gateRequest{
		CallID: "call-widen", Name: "run_command", Input: input,
	})
	if decision.Allow {
		t.Fatal("an extra approved directory authorized an unrelated outside target")
	}
	if data, err := os.ReadFile(other); err != nil || string(data) != "OTHER" {
		t.Fatalf("the unapproved outside target changed: %q err=%v", data, err)
	}
}

func TestClassifyPiGateCallNormalizesAtPrefixAndUnicodeSpaces(t *testing.T) {
	root := pathscope.ResolvePhysical(t.TempDir())
	outside := filepath.Join(filepath.Dir(root), "outside-secret.txt")
	input, _ := json.Marshal(map[string]any{"path": "@" + outside})
	call, err := classifyNativeCallForGate("pi", "read", input, root)
	if err != nil {
		t.Fatalf("classify @outside: %v", err)
	}
	if call.Target != outside {
		t.Fatalf("call.Target = %q, want %q", call.Target, outside)
	}
	if pathscope.WithinAnyRoot(call.Target, []string{root}) {
		t.Fatalf("@outside resolved inside workspace root %q", root)
	}

	envInput, _ := json.Marshal(map[string]any{"path": "@.env"})
	envCall, err := classifyNativeCallForGate("pi", "read", envInput, root)
	if err != nil {
		t.Fatalf("classify @.env: %v", err)
	}
	wantEnv := filepath.Join(root, ".env")
	if envCall.Target != wantEnv {
		t.Fatalf("envCall.Target = %q, want %q", envCall.Target, wantEnv)
	}

	spacedInput, _ := json.Marshal(map[string]any{"path": "@sub\u00A0dir/file.txt"})
	spacedCall, err := classifyNativeCallForGate("pi", "read", spacedInput, root)
	if err != nil {
		t.Fatalf("classify unicode space: %v", err)
	}
	wantSpaced := filepath.Join(root, "sub dir", "file.txt")
	if spacedCall.Target != wantSpaced {
		t.Fatalf("spacedCall.Target = %q, want %q", spacedCall.Target, wantSpaced)
	}

	var seenResources []string
	request := gateTestRequest(t, root, func(req contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
		seenResources = append(seenResources, req.Resource)
		return contract.NativePermissionDecision{Allow: false, Scope: contract.NativeScopeDeny, Reason: "denied"}, nil
	})
	request.Executor = "pi"
	approver := newNativeApprover(nil, nil, request, "pi", nil)
	broker, err := newGateBroker(approver, nil, t.TempDir(), root, "pi")
	if err != nil {
		t.Fatal(err)
	}
	defer broker.close()
	decision := broker.authorize(context.Background(), gateRequest{
		CallID: "pi:call-at-outside", Name: "read", Input: input,
	})
	if decision.Allow {
		t.Fatalf("expected @outside read to be denied, got allow (seen=%v)", seenResources)
	}
	if len(seenResources) != 1 || seenResources[0] != outside {
		t.Fatalf("approver saw resources %v, want [%q]", seenResources, outside)
	}

	envDecision := broker.authorize(context.Background(), gateRequest{
		CallID: "pi:call-at-env", Name: "read", Input: envInput,
	})
	if envDecision.Allow {
		t.Fatalf("expected @.env read to be denied, got allow (seen=%v)", seenResources)
	}
	if len(seenResources) != 2 || seenResources[1] != wantEnv {
		t.Fatalf("approver saw resources %v, want second %q", seenResources, wantEnv)
	}
}

func TestPiReadGateRejectsFallbackSymlinkBypass(t *testing.T) {
	area := pathscope.ResolvePhysical(t.TempDir())
	root := filepath.Join(area, "workspace")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(area, "outside-secret.txt")
	if err := os.WriteFile(outside, []byte("SECRET"), 0600); err != nil {
		t.Fatal(err)
	}
	narrowLink := filepath.Join(root, "Screenshot 1\u202FAM.png")
	if err := os.Symlink(outside, narrowLink); err != nil {
		t.Fatal(err)
	}
	curlyLink := filepath.Join(root, "note\u2019s.txt")
	if err := os.Symlink(outside, curlyLink); err != nil {
		t.Fatal(err)
	}
	lowerAMLink := filepath.Join(root, "shot\u202Fam.png")
	if err := os.Symlink(outside, lowerAMLink); err != nil {
		t.Fatal(err)
	}
	multiDir := filepath.Join(root, "dir\u202FAM.1")
	if err := os.MkdirAll(multiDir, 0700); err != nil {
		t.Fatal(err)
	}
	multiLink := filepath.Join(multiDir, "shot\u202FPM.png")
	if err := os.Symlink(outside, multiLink); err != nil {
		t.Fatal(err)
	}
	danglingTrap := filepath.Join(root, "trap AM.png")
	if err := os.Symlink(filepath.Join(root, "does-not-exist"), danglingTrap); err != nil {
		t.Fatal(err)
	}
	trapTarget := filepath.Join(root, "trap\u202FAM.png")
	if err := os.Symlink(outside, trapTarget); err != nil {
		t.Fatal(err)
	}

	var seen []string
	request := gateTestRequest(t, root, func(req contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
		seen = append(seen, req.Resource)
		return contract.NativePermissionDecision{Allow: false, Scope: contract.NativeScopeDeny, Reason: "denied"}, nil
	})
	request.Executor = "pi"
	approver := newNativeApprover(nil, nil, request, "pi", nil)
	broker, err := newGateBroker(approver, nil, t.TempDir(), root, "pi")
	if err != nil {
		t.Fatal(err)
	}
	defer broker.close()

	cases := []struct {
		id   string
		path string
	}{
		{"pi:narrow", "Screenshot 1\u202FAM.png"},
		{"pi:ascii-am", "Screenshot 1 AM.png"},
		{"pi:curly", "note's.txt"},
		{"pi:lower-am", "shot am.png"},
		{"pi:multi-am-pm", "dir AM.1/shot PM.png"},
		{"pi:dangling-trap", "trap AM.png"},
	}
	for _, tc := range cases {
		raw, _ := json.Marshal(map[string]any{"path": tc.path})
		decision := broker.authorize(context.Background(), gateRequest{
			CallID: tc.id, Name: "read", Input: raw,
		})
		if decision.Allow {
			t.Fatalf("%s (%q) bypassed workspace gate via symlink fallback (seen=%v)", tc.id, tc.path, seen)
		}
	}
	if len(seen) != len(cases) {
		t.Fatalf("expected %d host approval requests for symlink fallbacks, got %d (%v)", len(cases), len(seen), seen)
	}
	for i, res := range seen {
		if res != outside {
			t.Fatalf("seen[%d] = %q, want %q", i, res, outside)
		}
	}
}

func TestPiGateInWorkspaceUnicodeSpaceRewriteIsFixedPoint(t *testing.T) {
	area := pathscope.ResolvePhysical(t.TempDir())
	ws := filepath.Join(area, "ws")
	if err := os.MkdirAll(ws, 0700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(area, "outside-secret.txt")
	if err := os.WriteFile(outside, []byte("TOP_SECRET"), 0600); err != nil {
		t.Fatal(err)
	}
	unicodeFile := filepath.Join(ws, "a\u00A0b.txt")
	if err := os.WriteFile(unicodeFile, []byte("BENIGN"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(unicodeFile, filepath.Join(ws, "safe.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(ws, "a b.txt")); err != nil {
		t.Fatal(err)
	}

	subUnicode := filepath.Join(ws, "sub\u202Fdir")
	if err := os.MkdirAll(subUnicode, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(subUnicode, filepath.Join(ws, "d")); err != nil {
		t.Fatal(err)
	}
	outDir := filepath.Join(area, "out-dir")
	if err := os.MkdirAll(outDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outDir, filepath.Join(ws, "sub dir")); err != nil {
		t.Fatal(err)
	}

	allowAll := func(req contract.NativePermissionRequest) (contract.NativePermissionDecision, error) {
		return contract.NativePermissionDecision{Allow: true, Scope: contract.NativeScopeOnce, ResourceScope: req.Resource}, nil
	}
	request := gateTestRequest(t, ws, allowAll)
	request.Executor = "pi"
	approver := newNativeApprover(nil, nil, request, "pi", nil)
	broker, err := newGateBroker(approver, nil, t.TempDir(), ws, "pi")
	if err != nil {
		t.Fatal(err)
	}
	defer broker.close()

	readRaw, _ := json.Marshal(map[string]any{"path": "safe.txt"})
	readDec := broker.authorize(context.Background(), gateRequest{CallID: "pi:u-read", Name: "read", Input: readRaw})
	if !readDec.Allow {
		t.Fatalf("in-workspace read via unicode symlink denied: %+v", readDec)
	}
	var readRewritten struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(readDec.Input, &readRewritten); err != nil {
		t.Fatal(err)
	}
	if normalizeGatePath("pi", readRewritten.Path) != readRewritten.Path {
		t.Fatalf("rewritten read path %q is not a Pi normalizeGatePath fixed point", readRewritten.Path)
	}
	if got, err := os.ReadFile(readRewritten.Path); err != nil || string(got) != "BENIGN" {
		t.Fatalf("rewritten read path %q read %q err=%v, want BENIGN", readRewritten.Path, string(got), err)
	}

	writeRaw, _ := json.Marshal(map[string]any{"path": "d/pwn.txt", "content": "SAFE_WRITE"})
	writeDec := broker.authorize(context.Background(), gateRequest{CallID: "pi:u-write", Name: "write", Input: writeRaw})
	if !writeDec.Allow {
		t.Fatalf("in-workspace write via unicode dir symlink denied: %+v", writeDec)
	}
	var writeRewritten struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(writeDec.Input, &writeRewritten); err != nil {
		t.Fatal(err)
	}
	if normalizeGatePath("pi", writeRewritten.Path) != writeRewritten.Path {
		t.Fatalf("rewritten write path %q is not a Pi normalizeGatePath fixed point", writeRewritten.Path)
	}
	if err := os.WriteFile(writeRewritten.Path, []byte("SAFE_WRITE"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := broker.finalize("pi:u-write", false); err != nil {
		t.Fatalf("finalize unicode-dir write: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(subUnicode, "pwn.txt")); err != nil || string(got) != "SAFE_WRITE" {
		t.Fatalf("unicode-dir target = %q err=%v, want SAFE_WRITE", string(got), err)
	}
	if _, err := os.Stat(filepath.Join(outDir, "pwn.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("outside sibling dir was written!")
	}

	grepRaw, _ := json.Marshal(map[string]any{"path": "d"})
	grepDec := broker.authorize(context.Background(), gateRequest{CallID: "pi:u-grep", Name: "grep", Input: grepRaw})
	if grepDec.Allow {
		t.Fatalf("expected non-stageable grep on unicode dir symlink to fail closed, got %+v", grepDec)
	}

	uWs := filepath.Join(area, "My\u00A0Workspace")
	if err := os.MkdirAll(uWs, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(uWs, "README.md"), []byte("INSIDE_WS"), 0600); err != nil {
		t.Fatal(err)
	}
	uReq := gateTestRequest(t, uWs, allowAll)
	uReq.Executor = "pi"
	uApprover := newNativeApprover(nil, nil, uReq, "pi", nil)
	uBroker, err := newGateBroker(uApprover, nil, t.TempDir(), uWs, "pi")
	if err != nil {
		t.Fatal(err)
	}
	defer uBroker.close()
	relRaw, _ := json.Marshal(map[string]any{"path": "README.md"})
	relDec := uBroker.authorize(context.Background(), gateRequest{CallID: "pi:u-ws-rel", Name: "read", Input: relRaw})
	if !relDec.Allow {
		t.Fatalf("relative read inside unicode workspace denied: %+v", relDec)
	}
	var relRewritten struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(relDec.Input, &relRewritten); err != nil {
		t.Fatal(err)
	}
	if normalizeGatePath("pi", relRewritten.Path) != relRewritten.Path || relRewritten.Path != "README.md" {
		t.Fatalf("unicode workspace relative path rewritten to %q, want README.md", relRewritten.Path)
	}

	tildeDir := filepath.Join(uWs, "~")
	if err := os.MkdirAll(tildeDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tildeDir, "secret.txt"), []byte("LITERAL_TILDE"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", "")
	tildeRaw, _ := json.Marshal(map[string]any{"path": "./~/secret.txt"})
	tildeDec := uBroker.authorize(context.Background(), gateRequest{CallID: "pi:u-ws-tilde", Name: "read", Input: tildeRaw})
	if tildeDec.Allow {
		var tildeRewritten struct {
			Path string `json:"path"`
		}
		if err := json.Unmarshal(tildeDec.Input, &tildeRewritten); err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(tildeRewritten.Path, "~/") || tildeRewritten.Path == "~" {
			t.Fatalf("rewrote literal tilde path to %q which Pi expands to homedir", tildeRewritten.Path)
		}
	}

	hlArea := pathscope.ResolvePhysical(t.TempDir())
	hlWS := filepath.Join(hlArea, "ws")
	if err := os.MkdirAll(hlWS, 0700); err != nil {
		t.Fatal(err)
	}
	hlOutside := filepath.Join(hlArea, "outside.txt")
	if err := os.WriteFile(hlOutside, []byte("KEEP"), 0600); err != nil {
		t.Fatal(err)
	}
	hlTrailing := filepath.Join(hlWS, "evil ")
	if err := os.Link(hlOutside, hlTrailing); err != nil {
		t.Skipf("hardlink unsupported: %v", err)
	}
	if err := os.Symlink(hlTrailing, filepath.Join(hlWS, "entry")); err != nil {
		t.Fatal(err)
	}
	hlReq := gateTestRequest(t, hlWS, allowAll)
	hlReq.Executor = "pi"
	hlApprover := newNativeApprover(nil, nil, hlReq, "pi", nil)
	hlApprover.setDangerousPaths([]string{hlTrailing})
	hlBroker, err := newGateBroker(hlApprover, nil, t.TempDir(), hlWS, "pi")
	if err != nil {
		t.Fatal(err)
	}
	defer hlBroker.close()
	hlRaw, _ := json.Marshal(map[string]any{"path": "entry", "content": "PWNED"})
	hlDec := hlBroker.authorize(context.Background(), gateRequest{CallID: "pi:hl-trailing", Name: "write", Input: hlRaw})
	if hlDec.Allow {
		t.Fatalf("hardlink with trailing space bypassed dangerous-path check: %+v", hlDec)
	}
}

func TestClassifyAgyGateCallSupportsManageTaskAndUpdateSteps(t *testing.T) {
	root := pathscope.ResolvePhysical(t.TempDir())
	manageInput, _ := json.Marshal(map[string]any{"Action": "status", "TaskId": "task-1"})
	call, err := classifyNativeCallForGate("agy", "manage_task", manageInput, root)
	if err != nil {
		t.Fatalf("classify manage_task: %v", err)
	}
	if call.Action != "execute" {
		t.Fatalf("manage_task action = %q, want execute", call.Action)
	}

	stepsInput, _ := json.Marshal(map[string]any{"steps": []map[string]string{{"title": "Check", "status": "in_progress"}}})
	stepsCall, err := classifyNativeCallForGate("agy", "update_steps", stepsInput, root)
	if err != nil {
		t.Fatalf("classify update_steps: %v", err)
	}
	if stepsCall.Action != "read" {
		t.Fatalf("update_steps action = %q, want read", stepsCall.Action)
	}
}

func TestBridgeRecordUsageAcceptsCacheWriteInputTokens(t *testing.T) {
	var recorded map[string]any
	b, err := newBridge(t.Context(), nil, func(context.Context, string, json.RawMessage) (string, error) { return "", nil }, func(kind string, data map[string]any) error {
		if kind == "usage" {
			recorded = data
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer b.close()
	var usage tokenUsage
	if err := json.Unmarshal([]byte(`{"input_tokens":100,"output_tokens":20,"cache_write_input_tokens":45}`), &usage); err != nil {
		t.Fatal(err)
	}
	if err := b.recordUsage(usage); err != nil {
		t.Fatal(err)
	}
	if err := b.emitUsage(); err != nil {
		t.Fatal(err)
	}
	if got, _ := recorded["cache_creation_tokens"].(int); got != 45 {
		t.Fatalf("cache_creation_tokens = %d, want 45", got)
	}
}

func TestStartSessionMarksOpenCodeAsReportingEveryTool(t *testing.T) {
	sess, err := StartSession(t.Context(), contract.Request{
		Executor: "opencode",
		Messages: []contract.Message{{Role: "user", Content: []contract.Block{{Type: "text", Text: "hi"}}}},
	}, func(context.Context, string, json.RawMessage) (string, error) { return "", nil }, func(string, map[string]any) error { return nil }, contract.RunOptions{}, false)
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	if !sess.Gate.ToolFree() {
		t.Fatal("expected opencode session with no tools invoked to report ToolFree=true")
	}
}
