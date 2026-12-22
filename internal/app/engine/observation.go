package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"math"
	"os"
	"sync"
	"time"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

var executableDigest = sync.OnceValue(func() string {
	path, err := os.Executable()
	if err != nil {
		return "unavailable"
	}
	file, err := os.Open(path)
	if err != nil {
		return "unavailable"
	}
	defer file.Close()
	h := sha256.New()
	if _, err = io.Copy(h, file); err != nil {
		return "unavailable"
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
})

// BuildRef identifies the executable used for both admission and dispatch.
func BuildRef() string { return executableDigest() }

func (e *Engine) prepareObservation(tx *store.Tx, run domexec.Run, step domexec.Step, attempt domexec.Attempt) {
	build := executableDigest()
	in := domexec.AttemptInput{
		Version: 1, AttemptID: attempt.ID, CreatedAt: attempt.StartedAt, MemberID: step.AgentID, Role: step.Role,
		TaskID: run.TaskID, TaskRevision: run.TaskRevision, EvaluationGeneration: run.EvaluationGeneration,
		BuildRef: build, TemplateRef: build + "/engine/request.go", PlanDigest: attempt.InputPlanDigest,
		SkillSnapshot: run.SkillSnapshot, ChainRootRunID: run.ChainRootRunID, BundleDigest: run.SkillBundleDigest,
		MemorySetDigest: domid.ContentDigestString("[]"), Completeness: "partial",
		PolicyDigest: domid.ContentDigestJSON([]any{1, build, run.Routing, run.ExecutionPolicy, run.EffectiveExecutionMode, run.PermissionEpoch, run.GrantSnapshot, e.effectiveCollaborationPolicy(tx, run), step.ReadOnly}),
	}
	if attempt.MemorySetDigest != "" {
		in.MemorySetDigest = attempt.MemorySetDigest
	}
	if attempt.InputPlanDigest == "" {
		in.Completeness = "unavailable"
	}
	if err := tx.InsertAttemptInput(in); err != nil {
		e.report(err)
	}
}

func requestDigest(r contract.Request) (string, error) {
	raw, err := json.Marshal([]any{
		1, r, r.Executor, r.StepTail, r.RequiredTools, r.ExpectedConnection, r.FirstResponseTimeout,
		r.StallTimeout, r.StallAction, r.ContextSize, r.ThinkingLevel, r.NativeTools, r.WorkspaceRoot,
		r.WorkingDirectory, r.IOInputs, r.TrustedExecution, r.NativeProxy, r.ExecutionMode, r.SessionMode,
		r.SessionID, r.SessionKey, r.ReadOnly, r.SessionContextEpoch, r.AuthorizeNative != nil,
	})
	if err != nil {
		return "", err
	}
	return domid.ContentDigest(raw), nil
}

func (x *stepRuntime) dispatch(ctx context.Context, runner contract.Runner, request contract.Request, number int) error {
	plan := x.memory
	if plan != nil && number > 1 {
		fresh := *plan
		fresh.Block.Optional = ""
		plan = &fresh
	}
	optional, err := includeMemory(&request, plan)
	if err != nil {
		return err
	}
	attempt := x.attemptSnapshot()
	digest, err := requestDigest(request)
	if err == nil {
		tools := make([]string, 0, len(request.Tools))
		for _, tool := range request.Tools {
			tools = append(tools, tool.Name)
		}
		err = x.engine.Store.Write(ctx, func(tx *store.Tx) error {
			if x.memory != nil {
				action := ""
				if optional {
					action = "search_memory"
				}
				if err := x.validateMemory(tx, action); err != nil {
					return err
				}
				if err := x.engine.Memory.Validate(tx, x.memory, optional); err != nil {
					return err
				}
				if x.stopForMemory != nil {
					if number == 1 {
						tx.WatchMemoryDispatch(attempt.ID, x.stopForMemory)
					}
					refs, err := tx.ThreadMemoryRefs(x.run.ThreadID)
					if err != nil {
						return err
					}
					for _, ref := range refs {
						tx.NoteMemoryRevision(attempt.ID, ref.MemoryID, ref.Revision)
					}
					for _, ref := range x.memory.Constraints {
						tx.NoteMemoryRevision(attempt.ID, ref.ID, ref.Revision)
					}
					if optional {
						for _, ref := range x.memory.Block.Items {
							tx.NoteMemoryRevision(attempt.ID, ref.ID, ref.Revision)
						}
					}
				}
			}
			budget := x.engine.effectiveCollaborationPolicy(tx, x.run)
			return tx.RecordDispatch(attempt.ID, number, domexec.DispatchReceipt{
				State: "unknown", ObservedAt: domid.Now(), RequestDigest: digest, SessionMode: request.SessionMode,
				Tools: tools, NativeTools: request.NativeTools, RequiredTools: request.RequiredTools, Budget: budget,
				PolicyDigest: domid.ContentDigestJSON([]any{1, budget, request.ExecutionMode, request.ReadOnly, request.TrustedExecution, request.Tools, request.NativeTools, request.RequiredTools, request.FirstResponseTimeout, request.StallTimeout, request.StallAction}),
				SystemDigest: domid.ContentDigestString(request.System),
			})
		})
	}
	if err != nil {
		x.engine.report(err)
	}
	if x.memory != nil && err != nil {
		return err
	}
	observe := x.observeEvent
	if err == nil {
		observe = func(kind string, data map[string]any) error {
			return x.observeDispatchEvent(number, kind, data)
		}
	}
	if x.memory != nil && err == nil {
		if saveErr := x.engine.Store.Write(ctx, func(tx *store.Tx) error {
			return plan.RecordDelivery(tx, "presented", optional, number)
		}); saveErr != nil {
			x.engine.report(saveErr)
			return saveErr
		}
	}
	if x.memory != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	runErr := runner.Run(ctx, request, x.executeTool, observe)
	if err != nil {
		return runErr
	}
	finished := domid.Now()
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := x.engine.Store.Write(saveCtx, func(tx *store.Tx) error {
		return tx.UpdateDispatch(attempt.ID, number, func(d *domexec.DispatchReceipt) {
			d.FinishedAt = finished
			if d.UsageCompleteness == "" {
				d.UsageCompleteness, d.CostCompleteness = "unknown", "unknown"
			}
			if runErr == nil {
				d.State, d.Result = "submitted", "succeeded"
			} else {
				d.Result, d.FailureKind = "failed", failureKind(runErr)
			}
		})
	}); err != nil {
		x.engine.report(err)
	}
	return runErr
}

func recordDispatchUsage(d *domexec.DispatchReceipt, data map[string]any) {
	report := domexec.DispatchReceipt{
		UsageCompleteness: "unknown", CostCompleteness: "unknown",
		InputTokens: int64(intValue(data["input_tokens"])), OutputTokens: int64(intValue(data["output_tokens"])),
		CacheReadTokens: int64(intValue(data["cache_read_tokens"])), CacheCreationTokens: int64(intValue(data["cache_creation_tokens"])),
	}
	if boolValue(data["known"]) {
		report.UsageCompleteness = "known"
	} else if report.InputTokens > 0 || report.OutputTokens > 0 || report.CacheReadTokens > 0 || report.CacheCreationTokens > 0 {
		report.UsageCompleteness = "partial"
	}
	switch value := data["reported_cost_usd"]; value.(type) {
	case int, int64, float32, float64:
		if cost := floatValue(value); boolValue(data["cost_known"]) && cost >= 0 && !math.IsInf(cost, 1) {
			report.CostCompleteness, report.ReportedCostUSD = "known", cost
		}
	}
	if stringValue(data["semantics"]) == "turn" {
		d.AddUsage(report)
		return
	}
	// Native reports repeat cumulative values and can omit fields on failure.
	if report.UsageCompleteness == "known" || d.UsageCompleteness == "" || d.UsageCompleteness == "unknown" {
		d.InputTokens, d.OutputTokens = report.InputTokens, report.OutputTokens
		d.CacheReadTokens, d.CacheCreationTokens = report.CacheReadTokens, report.CacheCreationTokens
		d.UsageCompleteness = report.UsageCompleteness
	}
	if report.CostCompleteness == "known" || d.CostCompleteness == "" {
		d.CostCompleteness, d.ReportedCostUSD = report.CostCompleteness, report.ReportedCostUSD
	}
}
