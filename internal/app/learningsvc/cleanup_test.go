package learningsvc

import (
	"os"
	"strings"
	"testing"

	"github.com/AcSunday/cocogem/internal/adapter"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/worktree"
)

func TestCleanupAdviceHonorsIdleMembershipBudgetAndReadOnly(t *testing.T) {
	ctx := t.Context()
	reply := "cache"
	calls := 0
	model := stubModel{fn: func(req contract.Request) (contract.Response, error) {
		calls++
		if !req.ReadOnly || req.TrustedExecution || req.SessionKey != "" || len(req.Tools) != 0 || len(req.NativeTools) != 0 || req.MaxTokens != 32 || req.Executor != "claude" || strings.Contains(req.Messages[0].Content[0].Text, "private-lab") {
			t.Fatalf("unsafe advisory request %+v", req)
		}
		return contract.Response{Blocks: []contract.Block{{Type: "text", Text: reply}}, UsageKnown: true, InputTokens: 100, OutputTokens: 1}, nil
	}}
	svc, db, _ := newTestService(t, model, nil)
	seedWorkspaceAndAgent(t, db, "private-lab", "reader", "claude")
	view := worktree.CleanupEvidence{WorkspaceID: "private-lab", Files: 1, Bytes: 300, Ignored: map[string]int{".out": 1}}
	if got := svc.AdviseCleanup(ctx, view); got != "" || calls != 0 {
		t.Fatal("ran without a workspace membership")
	}
	if err := db.Write(ctx, func(tx *store.Tx) error {
		return tx.SaveMember(domws.WorkspaceMember{WorkspaceID: view.WorkspaceID, AgentID: "reader", Revision: 1, Enabled: true})
	}); err != nil {
		t.Fatal(err)
	}
	off := true
	if _, err := svc.UpdateSettings(ctx, SettingsPatch{AutoLearningDisabled: &off}); err != nil {
		t.Fatal(err)
	}
	if got := svc.AdviseCleanup(ctx, view); got != "" || calls != 0 {
		t.Fatal("ignored opt-out")
	}
	off = false
	if _, err := svc.UpdateSettings(ctx, SettingsPatch{AutoLearningDisabled: &off}); err != nil {
		t.Fatal(err)
	}
	if got := svc.AdviseCleanup(ctx, view); got != "archive" || calls != 1 {
		t.Fatalf("unexpected answer %q %d", got, calls)
	}
	for _, invalid := range []string{"research", "source", "configuration", "cache\nrm -rf", "archive", "unknown"} {
		reply = invalid
		if got := svc.AdviseCleanup(ctx, view); got != "retain" {
			t.Fatalf("accepted %q", invalid)
		}
	}
	usage, err := svc.db.DailyUsage(ctx, svc.todayKey())
	if err != nil || usage.InputTokens != 700 || usage.OutputTokens != 7 {
		t.Fatalf("usage %+v, err %v", usage, err)
	}
	limit := 708
	if _, err := svc.UpdateSettings(ctx, SettingsPatch{DailyTokenLimit: &limit}); err != nil {
		t.Fatal(err)
	}
	if got := svc.AdviseCleanup(ctx, view); got != "" || calls != 7 {
		t.Fatal("ignored daily budget")
	}
}

func TestCleanupAdvisorComparesOnlyKnownPricesInTheSameProvider(t *testing.T) {
	first := domws.Agent{ID: "first", Executor: "claude", Model: "claude-opus-4-6"}
	peer := domws.Agent{ID: "peer", Executor: "claude", Model: "claude-haiku-4-5"}
	unknown := domws.Agent{ID: "unknown", Executor: "claude", Model: "custom-contract-price"}
	denied, other, coordinator := peer, peer, peer
	denied.Disabled = true
	other.Executor = "another"
	coordinator.ID = "coordinator"
	pool := []domws.Agent{first, denied, other, coordinator, unknown}
	if got := economicalAdvisor(first, pool, coordinator.ID); got.ID != first.ID {
		t.Fatal("crossed an eligibility boundary")
	}
	pool = append(pool, peer)
	if got := economicalAdvisor(first, pool, coordinator.ID); got.ID != peer.ID {
		t.Fatal("ignored an eligible lower rate")
	}
	if got := economicalAdvisor(unknown, pool, coordinator.ID); got.ID != unknown.ID {
		t.Fatal("guessed a missing price")
	}
}

// Opt in separately from ordinary cleanup. Only synthetic aggregates are
// submitted. No repository, execution or actual cleanup is attached.
func TestLiveCleanupAdvice(t *testing.T) {
	cli := os.Getenv("COCOGEM_LIVE_DELIVERY")
	if cli != "codex" && cli != "claude" {
		t.Skip("set COCOGEM_LIVE_DELIVERY to try two read-only classifications with a configured CLI")
	}
	t.Chdir(t.TempDir())
	ctx := t.Context()
	svc, db, _ := newTestService(t, adapter.Provider{}, nil)
	seedWorkspaceAndAgent(t, db, "sandbox", "reader", cli)
	if err := db.Write(ctx, func(tx *store.Tx) error {
		return tx.SaveMember(domws.WorkspaceMember{WorkspaceID: "sandbox", AgentID: "reader", Revision: 1, Enabled: true})
	}); err != nil {
		t.Fatal(err)
	}
	for _, sample := range []struct {
		name, want string
		view       worktree.CleanupEvidence
	}{
		{"compiled objects", "archive", worktree.CleanupEvidence{Project: map[string]int{".c": 12, ".h": 8}, Ignored: map[string]int{".o": 12}, Matching: 12, Files: 12, Bytes: 219040}},
		{"unmatched datasets", "retain", worktree.CleanupEvidence{Project: map[string]int{".ipynb": 3, ".py": 7}, Ignored: map[string]int{".csv": 2, ".parquet": 1}, Files: 3, Bytes: 4782321}},
	} {
		sample.view.WorkspaceID = "sandbox"
		got := svc.AdviseCleanup(ctx, sample.view)
		t.Logf("%s: %s", sample.name, got)
		if got != sample.want {
			t.Errorf("expected %s, got %q", sample.want, got)
		}
	}
}
