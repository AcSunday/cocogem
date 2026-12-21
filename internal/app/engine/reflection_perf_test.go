package engine

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/AcSunday/cocogem/internal/app/memorysvc"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	dommem "github.com/AcSunday/cocogem/internal/domain/memory"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func TestReflectionSettlementOverhead(t *testing.T) {
	measure := func(reflectionEnabled bool) (p50, p95 time.Duration) {
		t.Helper()
		db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		ctx := t.Context()
		now := domid.Now()
		wsID := "ws-perf"
		thID := "th-perf"
		agentID := "agent-perf"
		if err := db.Write(ctx, func(tx *store.Tx) error {
			if err := tx.SaveWorkspace(domws.Workspace{ID: wsID, Name: "Perf", Revision: 1, CreatedAt: now}); err != nil {
				return err
			}
			if err := tx.SaveAgent(domws.Agent{ID: agentID, WorkspaceID: wsID, DisplayName: "Cat", Handle: "cat", Executor: "codex", Model: "m1", Revision: 1}); err != nil {
				return err
			}
			if err := tx.SaveThread(domconv.Thread{ID: thID, WorkspaceID: wsID, Title: "Perf", AgentIDs: []string{agentID}, Revision: 1, UpdatedAt: now}); err != nil {
				return err
			}
			if err := tx.SetWorkspaceLearningSettings(wsID, dommem.LearningSettings{
				MemoryEnabled:         reflectionEnabled,
				ReflectionEnabled:     reflectionEnabled,
				ReflectionDailyBudget: 100,
			}); err != nil {
				return err
			}
			// Seed two distinct root tasks with prior failures so the enqueue path executes when enabled.
			for _, tkID := range []string{"tk-root-a", "tk-root-b"} {
				if err := tx.InsertTask(domtask.Task{
					ID: tkID, WorkspaceID: wsID, ThreadID: thID, Title: tkID,
					CurrentRevision: 1, RootTaskID: tkID, BudgetAccountID: "b-" + tkID,
					Status: "active", EvaluationStatus: "incomplete", CreatedAt: now, UpdatedAt: now,
				}); err != nil {
					return err
				}
				rID := "run-seed-" + tkID
				sID := "step-seed-" + tkID
				if err := tx.InsertRun(domexec.Run{ID: rID, WorkspaceID: wsID, ThreadID: thID, TaskID: tkID, TaskRevision: 1, Status: "failed", CreatedAt: now}, rID, rID); err != nil {
					return err
				}
				if err := tx.SaveStep(domexec.Step{ID: sID, RunID: rID, AgentID: agentID, AgentName: "Cat", Role: "researcher", Status: "failed", FailureKind: "protocol"}); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		e := &Engine{Store: db, Memory: memorysvc.New(db)}
		const rounds = 60
		durations := make([]time.Duration, 0, rounds)
		for i := range rounds {
			runID := fmt.Sprintf("run-%03d", i)
			stepID := fmt.Sprintf("step-%03d", i)
			attID := fmt.Sprintf("att-%03d", i)
			msgID := fmt.Sprintf("msg-%03d", i)
			tkID := fmt.Sprintf("tk-%03d", i)
			roundThID := fmt.Sprintf("th-%03d", i)
			run := domexec.Run{ID: runID, WorkspaceID: wsID, ThreadID: roundThID, TaskID: tkID, TaskRevision: 1, Status: "running", CreatedAt: now}
			step := domexec.Step{ID: stepID, RunID: runID, AgentID: agentID, AgentName: "Cat", Role: "researcher", Status: "running"}
			att := domexec.Attempt{ID: attID, RunID: runID, StepID: stepID, Number: 1, Status: "running", StartedAt: now}
			msg := domconv.Message{ID: msgID, RunID: runID, ThreadID: roundThID, StepID: stepID, AgentID: agentID, Role: "assistant", Status: "streaming", Content: "partial", CreatedAt: now}
			if err := db.Write(ctx, func(tx *store.Tx) error {
				if err := tx.SaveThread(domconv.Thread{ID: roundThID, WorkspaceID: wsID, Title: tkID, AgentIDs: []string{agentID}, Revision: 1, UpdatedAt: now}); err != nil {
					return err
				}
				if err := tx.InsertTask(domtask.Task{
					ID: tkID, WorkspaceID: wsID, ThreadID: roundThID, Title: tkID,
					CurrentRevision: 1, RootTaskID: "tk-root-a", BudgetAccountID: "b-" + tkID,
					Status: "active", EvaluationStatus: "incomplete", CreatedAt: now, UpdatedAt: now,
				}); err != nil {
					return err
				}
				if err := tx.InsertRun(run, runID, runID); err != nil {
					return err
				}
				if err := tx.SaveStep(step); err != nil {
					return err
				}
				if err := tx.SaveAttempt(att); err != nil {
					return err
				}
				return tx.SaveMessage(msg)
			}); err != nil {
				t.Fatal(err)
			}
			step.Status = "failed"
			step.FailureKind = "protocol"
			att.Status = "failed"
			att.FailureKind = "protocol"
			att.FinishedAt = domid.Now()
			msg.Status = "failed"

			start := time.Now()
			if _, err := e.persistStepCompletion(ctx, stepCompletion{
				run: run, step: step, attempt: att, message: msg, agentID: agentID,
			}); err != nil {
				t.Fatal(err)
			}
			durations = append(durations, time.Since(start))
		}
		slices.Sort(durations)
		return durations[rounds/2], durations[(rounds*95)/100]
	}
	baseP50, baseP95 := measure(false)
	onP50, onP95 := measure(true)
	deltaP50 := onP50 - baseP50
	deltaP95 := onP95 - baseP95
	t.Logf("reflection settlement (60 rounds): off -> p50=%v p95=%v | on -> p50=%v p95=%v | delta_p50=%v delta_p95=%v",
		baseP50, baseP95, onP50, onP95, deltaP50, deltaP95)
	if deltaP50 > 10*time.Millisecond {
		t.Fatalf("reflection settlement p50 delta %v > 10ms budget", deltaP50)
	}
}
