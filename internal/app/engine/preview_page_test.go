package engine

import (
	"encoding/json"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"os"
	"path/filepath"
	"strings"
	"testing"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	toolfs "github.com/AcSunday/cocogem/internal/tool/fs"

	// TestPreviewPageCapturesAnImageSourceWithoutTouchingTheTree is the A14
	// regression: a rendered page becomes an immutable image source, and the
	// candidate tree digest is unchanged because the host writes nothing there.
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
)

func TestPreviewPageCapturesAnImageSourceWithoutTouchingTheTree(t *testing.T) {
	if _, err := os.Stat("/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"); err != nil {
		if _, err := os.Stat("/usr/bin/google-chrome"); err != nil {
			t.Skip("no Chromium-family browser is installed")
		}
	}
	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	root := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	site := filepath.Join(root, "site")
	if err := os.MkdirAll(site, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(site, "index.html"), []byte("<!doctype html><title>Workflow Probe</title><body><h1>OK</h1></body>"), 0600); err != nil {
		t.Fatal(err)
	}
	ws := domws.Workspace{ID: "ws", Root: root, Revision: 1, CreatedAt: domid.Now()}
	// A host-tool step needs no CLI; the executor stays empty so the fixture
	// exercises only the preview tool boundary.
	member := domws.Agent{ID: "member", WorkspaceID: ws.ID, DisplayName: "复核", Handle: "review", Model: "default", Revision: 1}
	th := domconv.Thread{ID: "th", WorkspaceID: ws.ID, CoordinatorID: member.ID, AgentIDs: []string{member.ID}, Revision: 1, UpdatedAt: domid.Now()}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		if err := tx.SaveAgent(member); err != nil {
			return err
		}
		if err := tx.SaveMember(domws.WorkspaceMember{WorkspaceID: ws.ID, AgentID: member.ID, Enabled: true, Revision: 1}); err != nil {
			return err
		}
		if err := tx.SaveThread(th); err != nil {
			return err
		}
		// A captured source needs the run and attempt rows, exactly like
		// production: the source capture also records attempt exposure.
		if err := tx.InsertRun(domexec.Run{ID: "run", WorkspaceID: ws.ID, ThreadID: th.ID, Status: "running", CreatedAt: domid.Now()}, "key", "hash"); err != nil {
			return err
		}
		if err := tx.SaveStep(domexec.Step{ID: "step", RunID: "run", AgentID: member.ID, Status: "running"}); err != nil {
			return err
		}
		return tx.SaveAttempt(domexec.Attempt{ID: "attempt", RunID: "run", StepID: "step", Number: 1, Status: "running", StartedAt: domid.Now()})
	}); err != nil {
		t.Fatal(err)
	}
	before, err := workspaceTreeDigest(root)
	if err != nil {
		t.Fatal(err)
	}
	engine := Engine{Store: db, AllowedRoots: []string{root}, AllowedModels: []string{"default"}}
	runtime := &stepRuntime{
		ctx: t.Context(), engine: &engine, allowed: []string{"preview_page"},
		run: domexec.Run{
			ID: "run", WorkspaceID: ws.ID, ThreadID: th.ID, Workspace: ws,
			Agents: []domws.Agent{member}, GrantSnapshot: "snapshot", GrantActions: []string{"read", "preview_page"},
			RequestedExecutionMode: domperm.ExecutionWorkspaceAutonomous, EffectiveExecutionMode: domperm.ExecutionWorkspaceAutonomous,
			PermissionEpoch: 1,
		},
		step: domexec.Step{ID: "step", RunID: "run", AgentID: member.ID, Role: "reviewer", Status: "running"}, attempt: domexec.Attempt{ID: "attempt", Status: "running"},
		nativeCaptured: map[string]bool{},
	}
	var captured domconv.Source
	raw, _ := json.Marshal(map[string]any{"mode": "static", "entry": "site/index.html", "timeout_seconds": 30})
	output, err := runtime.executeTool(contract.WithToolCall(t.Context(), "preview-call"), "preview_page", raw)
	if err != nil {
		t.Fatalf("preview_page failed: %v", err)
	}
	if !strings.Contains(output, `"rendered":true`) {
		t.Fatalf("preview observation = %s", output)
	}
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		sources, err := tx.Sources(th.ID)
		if err != nil {
			return err
		}
		for _, source := range sources {
			if source.Kind == "image" {
				captured = source
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("read captured sources: %v", err)
	}
	if captured.Kind != "image" || captured.SHA256 == "" || captured.OriginalContent == "" {
		t.Fatalf("captured source = %+v", captured)
	}
	after, err := workspaceTreeDigest(root)
	if err != nil {
		t.Fatal(err)
	}
	if before != after {
		t.Fatalf("preview_page changed the project tree: %s -> %s", before, after)
	}
}

// workspaceTreeDigest is the same stable content digest the host uses for
// candidate evidence, kept local so this test never calls an unexported path.
func workspaceTreeDigest(root string) (string, error) {
	return toolfs.WorkspaceDigest(root)
}
