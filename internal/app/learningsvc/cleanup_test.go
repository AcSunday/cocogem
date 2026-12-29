package learningsvc

import (
	"strings"
	"testing"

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
