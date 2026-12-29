package usagesvc

import (
	"path/filepath"
	"testing"

	"github.com/AcSunday/cocogem/internal/domain/conversation"
	"github.com/AcSunday/cocogem/internal/domain/execution"
	"github.com/AcSunday/cocogem/internal/domain/permission"
	"github.com/AcSunday/cocogem/internal/domain/task"
	"github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// Real SQLite receipts exercise the same projection as Insights, including
// the incomplete and superseded outcomes the user would otherwise never see.
func TestGoalOutcomesUseWholeStartedGoals(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "goals.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const start = "2026-11-10T21:00:00Z" // 05:00 local, November 11
	const later = "2026-11-10T22:00:00Z"
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(workspace.Workspace{ID: "ws", Name: "Demo", Revision: 1, CreatedAt: start}); err != nil {
			return err
		}
		if err := tx.SaveThread(conversation.Thread{ID: "thread", WorkspaceID: "ws", Revision: 1, UpdatedAt: start}); err != nil {
			return err
		}
		for _, id := range []string{"report", "services", "partial", "retry", "waiting", "manual", "orders", "stock", "earlier", "draft", "stale"} {
			root := id
			status := "completed"
			if id == "orders" || id == "stock" {
				root = "services"
			}
			if id == "waiting" {
				status = "waiting"
			}
			if id == "draft" {
				status = "draft"
			}
			item := task.Task{ID: id, WorkspaceID: "ws", ThreadID: "thread", RootTaskID: root, CurrentRevision: 1, EvaluationGeneration: 1, EvaluationStatus: "current", Status: status, AutoAcceptanceScheduled: id == "waiting"}
			if id != root {
				item.ParentID = root
			}
			if err := tx.InsertTask(item); err != nil {
				return err
			}
			if err := tx.InsertTaskRevision(task.TaskRevision{TaskID: id, Revision: 1, Digest: id, Acceptance: []task.AcceptanceCriterion{{CriterionID: "quality", Required: true}}}); err != nil {
				return err
			}
			if id == "draft" {
				continue
			}
			run := execution.Run{ID: id, TaskID: id, WorkspaceID: "ws", ThreadID: "thread", CreatedAt: start, Status: "succeeded", AutomaticContinuation: root != id}
			if id == "earlier" {
				run.CreatedAt = "2026-11-10T15:59:59Z"
			}
			if err := tx.InsertRun(run, id, id); err != nil {
				return err
			}
			if id == "earlier" {
				run.ID = "resumed"
				run.CreatedAt = start
				run.AutomaticContinuation = true
				if err := tx.InsertRun(run, run.ID, run.ID); err != nil {
					return err
				}
			}
			if id == "waiting" {
				continue
			}
			c := task.CompletionRecord{ID: id, TaskID: id, TaskRevision: 1, EvaluationGeneration: 1, InputSnapshotDigest: id, Validity: "current", EvidenceProducer: "host_observed", CreatedAt: later, Results: []task.CriterionResult{{CriterionID: "quality", Result: "passed"}}, AutoDelivery: &task.CompletionDelivery{Automatic: true}}
			switch id {
			case "report":
				c.FollowUp = &task.DeliveryFollowUp{Outcome: "ok"}
			case "manual":
				c.EvidenceProducer = "human_confirmed"
				c.DecisionActiveMS = 1600
				c.AutoDelivery = nil
				c.FollowUp = &task.DeliveryFollowUp{Outcome: "missed"}
			case "stale":
				c.EvaluationGeneration = 0
				c.FollowUp = &task.DeliveryFollowUp{Outcome: "missed"} // keeps prior quality feedback across a revision
			case "services", "partial", "retry":
				target := task.DeliveryTarget{Action: "merge_pr", Status: task.DeliveryConfirmed, PRMerged: true}
				d := c.AutoDelivery
				d.Targets = []task.DeliveryTarget{target, target}
				d.FinishedAt = "2026-11-11T01:00:00Z"
				if id == "partial" {
					d.Targets[1].Status = task.DeliveryFailed
					d.Targets[1].PRMerged = false
				}
				if id == "retry" {
					d.UserRetried = true
					d.FinishedAt = "" // legacy receipt lacking an end timestamp
				}
			}
			if err := tx.InsertCompletion(c); err != nil {
				return err
			}
		}
		for _, id := range []string{"orders", "stock"} {
			if err := tx.SaveStep(execution.Step{ID: id, RunID: id, AgentID: "qa", Status: "succeeded", ReviewVerdict: "changes_requested"}); err != nil {
				return err
			}
			if err := tx.SaveQuestion(task.Question{ID: id, TaskID: id, TaskRevision: 1, Status: "resolved", DecisionActiveMS: 200}); err != nil {
				return err
			}
			a := execution.Attempt{ID: id, RunID: id, StepID: id, Number: 1, Status: "failed", StartedAt: start, Executor: "codex", UsageCompleteness: "unknown"}
			if id == "orders" {
				a.UsageKnown, a.CostKnown, a.UsageCompleteness = true, true, "known"
				a.InputTokens, a.OutputTokens, a.ReportedCostUSD = 120, 30, 0.05
			}
			if err := tx.SaveAttempt(a); err != nil {
				return err
			}
		}
		if err := tx.SaveAttempt(execution.Attempt{ID: "orders-retry", RunID: "orders", StepID: "orders", Number: 2, Status: "succeeded",
			StartedAt: later, Executor: "claude", Model: "claude-sonnet-4-6", InputTokens: 1000, UsageCompleteness: "known", UsageKnown: true}); err != nil {
			return err
		}
		if err := tx.SavePermissionRequest(permission.ToolPermissionRequest{ID: "perm", WorkspaceID: "ws", ThreadID: "thread", RunID: "stock", Status: permission.PermissionAllowedOnce, PermissionEpoch: 1, RequestID: "explicit", Revision: 2, CreatedAt: start, DecisionActiveMS: 3000}); err != nil {
			return err
		}
		if err := tx.InsertCompletion(task.CompletionRecord{ID: "child-confirmed", TaskID: "stock", EvidenceProducer: "human_confirmed", CreatedAt: later}); err != nil {
			return err
		}
		if err := tx.SaveQuestion(task.Question{ID: "untimed", TaskID: "orders", TaskRevision: 1, Status: "resolved"}); err != nil {
			return err
		}
		// A matching shared grant can settle a sibling without another decision.
		return tx.SavePermissionRequest(permission.ToolPermissionRequest{ID: "adopted", WorkspaceID: "ws", ThreadID: "thread", RunID: "report", Status: permission.PermissionAllowedConversation, PermissionEpoch: 1, Revision: 2, CreatedAt: start})
	}); err != nil {
		t.Fatal(err)
	}

	svc := New(db)
	svc.now = func() string { return "2026-11-11T02:00:00Z" }
	q := UsageQuery{Range: "today", TZOffsetMinutes: 480, WorkspaceID: "ws"}
	report, err := svc.UsageReport(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	estimate, ok := EstimateCostUSD("claude", "claude-sonnet-4-6", 1000, 0, 0, 0)
	if !ok || estimate <= 0 {
		t.Fatal("expected model price for estimate fixture")
	}
	want := task.GoalOutcomes{
		Started: 7, Delivered: 4, Autonomous: 1, Intervened: 3, Reworked: 1,
		AutoAcceptanceScheduled: 6, AutoAccepted: 4, AutoMergeGoals: 3, AutoMerged: 1,
		Decisions: 6, DecisionSamples: 4, DecisionActiveMS: 5000, Checked: 3, Missed: 2,
		DurationSamples: 3, MedianDurationMS: 3600000,
		AttemptsTotal: 3, AttemptsKnown: 2, TotalTokens: 1150, AttemptsEstimated: 1, EstimatedCostUSD: estimate, AttemptsWithCost: 1, ReportedCostUSD: 0.05,
	}
	if report.TaskOutcomes == nil || *report.TaskOutcomes != want {
		t.Fatalf("outcomes = %+v, want %+v", report.TaskOutcomes, want)
	}
	for _, filter := range []UsageQuery{{AgentID: "qa"}, {Executor: "codex"}} {
		filtered, err := svc.UsageReport(t.Context(), filter)
		if err != nil || filtered.TaskOutcomes != nil {
			t.Fatalf("member/executor slicing produced partial goals %+v: %v", filtered.TaskOutcomes, err)
		}
	}
	q.WorkspaceID = "another"
	other, err := svc.UsageReport(t.Context(), q)
	if err != nil || other.TaskOutcomes == nil || other.TaskOutcomes.Started != 0 {
		t.Fatalf("workspace isolation failed %+v: %v", other.TaskOutcomes, err)
	}
}
