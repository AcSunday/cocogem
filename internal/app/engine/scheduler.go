package engine

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

type dispatchedRun struct {
	id       string
	threadID string
}

func (e *Engine) maxParallelRuns() int {
	return e.MaxParallelRunsLimit()
}

// worker dispatches queued runs from independent conversations concurrently.
// A reservation map prevents two local workers from renewing the same run
// claim, and running thread ids keep a conversation serial even if legacy data
// contains more than one active run.
func (e *Engine) worker(ctx context.Context) {
	defer close(e.done)
	runtimeWake := e.runtimeWakeChannel()
	deferred := map[string]time.Time{}
	reserved := map[string]bool{}
	running := map[string]string{}
	finished := make(chan dispatchedRun, maxParallelRunsCap)
	var executing sync.WaitGroup
	revocations := time.NewTicker(2 * time.Second)
	defer revocations.Stop()
	drain := func() {
		for {
			select {
			case done := <-finished:
				delete(reserved, done.id)
				delete(running, done.threadID)
			default:
				return
			}
		}
	}
	for {
		drain()
		now := time.Now()
		for id, until := range deferred {
			if !now.Before(until) {
				delete(deferred, id)
			}
		}
		wake := e.Store.Changed()
		if ctx.Err() != nil {
			break
		}
		limit := e.maxParallelRuns()
		var next *domexec.Run
		err := e.Store.Read(ctx, func(tx *store.Tx) error {
			runs, err := tx.Active()
			if err != nil {
				return err
			}
			now := time.Now()
			for _, r := range runs {
				if r.Status != "queued" || reserved[r.ID] {
					continue
				}
				// An exhausted automatic allowance parks only what the host queued
				// by itself. A run the user asked for (a message or a member
				// retry) is dispatched and lifts the task out of that wait.
				if r.TaskID != "" && r.AutomaticContinuation {
					task, err := tx.Task(r.TaskID)
					if err != nil {
						return err
					}
					if task.Status == "waiting" && slices.Contains([]string{"budget", "fix_limit", "no_progress"}, task.WaitingReason) {
						continue
					}
				}
				if _, busy := running[r.ThreadID]; busy {
					continue
				}
				if until, ok := deferred[r.ID]; ok && now.Before(until) {
					continue
				}
				copy := r
				next = &copy
				break
			}
			return nil
		})
		if err != nil {
			if ctx.Err() == nil {
				e.report(err)
			}
			break
		}
		if next == nil || len(running) >= limit {
			var retry <-chan time.Time
			if len(deferred) > 0 {
				retry = time.After(250 * time.Millisecond)
			}
			select {
			case <-ctx.Done():
			case <-wake:
			case <-runtimeWake:
			case done := <-finished:
				delete(reserved, done.id)
				delete(running, done.threadID)
			case <-revocations.C:
				if _, err := e.tasks().WakeDue(ctx, domid.Now()); err != nil && ctx.Err() == nil {
					e.report(err)
				}
			case <-retry:
				for id, until := range deferred {
					if time.Now().After(until) {
						delete(deferred, id)
					}
				}
			}
			continue
		}
		// Reserve locally before the durable claim: claim treats a repeated
		// owner as a renewable lease, so two workers must never race one run.
		reserved[next.ID] = true
		claimed, err := e.claim(ctx, next.ID)
		if err != nil {
			delete(reserved, next.ID)
			if ctx.Err() == nil {
				e.report(err)
			}
			break
		}
		if !claimed {
			// Another live server owns this run; try a later queued run first.
			delete(reserved, next.ID)
			deferred[next.ID] = time.Now().Add(2 * time.Second)
			select {
			case <-ctx.Done():
			case <-time.After(250 * time.Millisecond):
			}
			continue
		}
		delete(deferred, next.ID)
		running[next.ThreadID] = next.ID
		executing.Add(1)
		go func(run domexec.Run) {
			defer executing.Done()
			e.executeRun(ctx, run)
			select {
			case e.deliveryWake <- struct{}{}:
			default:
			}
			e.release(context.WithoutCancel(ctx), run.ID)
			finished <- dispatchedRun{id: run.ID, threadID: run.ThreadID}
		}(*next)
	}
	executing.Wait()
}

func (e *Engine) executeRun(parent context.Context, run domexec.Run) {
	// Queue time is excluded: the policy and absolute clock start only when a
	// worker actually dispatches this run.
	if err := e.Store.Read(parent, func(tx *store.Tx) error {
		current, err := tx.Run(run.ID)
		if err != nil {
			return err
		}
		// A worker that wakes for a deleted conversation must not dispatch it.
		if _, err := tx.Thread(current.ThreadID); err != nil {
			return err
		}
		run = current
		return nil
	}); err != nil {
		if parent.Err() == nil {
			e.finish(parent, run, "failed", err)
		}
		return
	}
	if run.Status == "canceling" {
		e.finish(parent, run, "canceled", nil)
		return
	}
	if run.Status != "queued" {
		return
	}
	var history []domconv.Message
	var steps []domexec.Step
	admission, err := e.admitRun(parent, run)
	run, history, steps = admission.run, admission.history, admission.steps
	if errors.Is(err, domid.ErrBudgetExhausted) || errors.Is(err, domid.ErrRepairLimit) {
		// The queued ID and waiting intent survive; a later account adjustment
		// makes the task ready and admits this same Run with a fresh reservation.
		return
	}
	if errors.Is(err, domid.ErrExecutionBusy) {
		select {
		case <-parent.Done():
		case <-time.After(100 * time.Millisecond):
		}
		return
	}
	if errors.Is(err, domid.ErrConflict) {
		if current, readErr := e.currentRun(parent, run.ID); readErr == nil && current.Status == "canceling" {
			e.finish(parent, run, "canceled", nil)
		}
		return
	}
	if err != nil {
		if parent.Err() != nil {
			e.suspend(parent, run)
		} else {
			e.finish(parent, run, "failed", err)
		}
		return
	}
	prepared, err := e.prepareExecution(parent, run)
	if err != nil {
		e.finish(parent, run, "failed", err)
		return
	}
	run = prepared
	activeExecRef := run.ExecutionRef
	var stopHeartbeat func()
	defer func() {
		if stopHeartbeat != nil {
			stopHeartbeat()
		}
		if activeExecRef != "" && e.Executions != nil {
			finishCtx, stop := context.WithTimeout(context.WithoutCancel(parent), 30*time.Second)
			defer stop()
			if err := e.Executions.Finish(finishCtx, activeExecRef); err != nil {
				e.report(err)
			}
		}
	}()
	if activeExecRef != "" {
		var hbErr error
		stopHeartbeat, hbErr = e.Executions.Heartbeat(parent, activeExecRef, e.report)
		if hbErr != nil {
			e.finish(parent, run, "failed", hbErr)
			return
		}
	}
	if parent.Err() != nil {
		e.suspend(parent, run)
		return
	}
	deadline := runDeadline(run)
	var ctx context.Context
	var cancel context.CancelFunc
	if !deadline.IsZero() {
		ctx, cancel = context.WithDeadline(parent, deadline)
	} else {
		ctx, cancel = context.WithCancel(parent)
	}
	defer cancel()
	e.mu.Lock()
	e.active[run.ID] = cancel
	e.mu.Unlock()
	defer func() { e.mu.Lock(); delete(e.active, run.ID); e.mu.Unlock() }()
	if expired(deadline, time.Now()) {
		e.finish(parent, run, "failed", errors.New("run_timeout: the frozen run deadline elapsed before dispatch"))
		return
	}
	slog.Info("run started", "workspace_id", run.WorkspaceID, "thread_id", run.ThreadID, "run_id", run.ID)
	waiting := map[string]bool{}
	var loopErr error
	for {
		var current domexec.Run
		if err = e.Store.Read(ctx, func(tx *store.Tx) error {
			var readErr error
			if current, readErr = tx.Run(run.ID); readErr != nil {
				return readErr
			}
			steps, readErr = tx.Steps(run.ID)
			return readErr
		}); err != nil {
			loopErr = err
			break
		}
		// A planning step may have selected a workflow and persisted it while
		// this loop was running; later steps must see the effective plan input.
		run = current
		if current.Status == "yielded" {
			break
		}
		// If promote_to_task upgraded this run mid-flight into a durable code task,
		// materialize its Candidate worktree immediately for the continuation step.
		if run.TaskID != "" && (run.TaskDirectory == "" || (run.WriteBranch && run.ExecutionRef == "")) && e.Executions != nil {
			run, err = e.prepareExecution(ctx, run)
			if err != nil {
				loopErr = err
				break
			}
			if run.ExecutionRef != "" && activeExecRef == "" {
				activeExecRef = run.ExecutionRef
				if hb, hbErr := e.Executions.Heartbeat(parent, activeExecRef, e.report); hbErr == nil {
					stopHeartbeat = hb
				} else {
					loopErr = hbErr
					break
				}
			}
		}
		ready := []int{}
		pending := false
		skipped := false
		waitingNow := []domexec.Step{}
		for i, step := range steps {
			if step.Status != "pending" {
				continue
			}
			pending = true
			depsOK := true
			failed := false
			for _, id := range step.DependsOn {
				j := slices.IndexFunc(steps, func(s domexec.Step) bool { return s.ID == id })
				if j < 0 {
					failed, depsOK = true, false
					continue
				}
				dependency := steps[j]
				// Never let a public continuation run early on a partially failed,
				// still-sealed parallel blind batch when another sibling in the same
				// batch already succeeded (which would leak the sealed sibling's reply).
				sealedPeerLeak := dependency.Audience == domconv.AudienceBlind && dependency.UnsealedAt == "" && dependency.BlindBatchID != "" &&
					slices.ContainsFunc(steps, func(other domexec.Step) bool {
						return other.ID != dependency.ID &&
							other.BlindBatchID == dependency.BlindBatchID &&
							other.Status == "succeeded" &&
							other.UnsealedAt == "" &&
							slices.Contains(step.DependsOn, other.ID)
					})
				allowFailure := step.Kind == "continuation" && id != step.FromStepID && !sealedPeerLeak
				switch dependency.Status {
				case "succeeded":
				case "skipped":
					if dependency.Converged || allowFailure {
						continue
					}
					failed, depsOK = true, false
				case "failed":
					if allowFailure {
						continue
					}
					failed, depsOK = true, false
				default:
					// An interrupted or canceled dependency keeps the dependent
					// pending for explicit resume; it is not a true failure.
					depsOK = false
				}
			}
			if failed {
				skipped = true
				steps[i].Status = "skipped"
				steps[i].Error = "upstream step did not succeed"
				if saveErr := e.saveStep(ctx, steps[i], "step_finished"); saveErr != nil {
					loopErr = saveErr
					cancel()
					break
				}
			} else if depsOK {
				ready = append(ready, i)
			} else {
				waitingNow = append(waitingNow, step)
			}
		}
		for _, step := range waitingNow {
			if waiting[step.ID] {
				continue
			}
			waiting[step.ID] = true
			if waitErr := e.Store.Write(ctx, func(tx *store.Tx) error {
				return tx.AppendEvent(run.ID, step.ID, step.AgentID, "step_waiting", map[string]any{"reason": "dependency", "depends_on": step.DependsOn})
			}); waitErr != nil && ctx.Err() == nil {
				e.report(waitErr)
			}
		}
		if !pending || ctx.Err() != nil {
			break
		}
		if len(ready) == 0 {
			if skipped {
				continue
			}
			break
		}
		// Every group receives the same committed snapshot; siblings cannot read half replies.
		var groupHistory []domconv.Message
		var groupSources []domconv.Source
		err = e.Store.Read(ctx, func(tx *store.Tx) error {
			var readErr error
			groupHistory, readErr = tx.MessagePreviews(run.ThreadID, e.historyPreviewBytes(run))
			if readErr != nil {
				return readErr
			}
			groupSources, readErr = taskChainSources(tx, run)
			return readErr
		})
		if err != nil {
			loopErr = err
			cancel()
			break
		}
		branches, branchErr := e.acquireStepBranches(ctx, run, ready, steps)
		if branchErr != nil {
			loopErr = branchErr
			cancel()
			break
		}
		dispatchCtx, stopDispatch := context.WithCancel(ctx)
		checkpoint := newCheckpointState(stopDispatch)
		var wg sync.WaitGroup
		for _, branch := range branches {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				steps[i] = e.executeStepWith(dispatchCtx, run, steps[i], history, groupHistory, groupSources, checkpoint)
			}(branch.index)
		}
		wg.Wait()
		stopDispatch()
		if releaseErr := e.releaseStepBranches(context.WithoutCancel(ctx), run, branches); releaseErr != nil {
			loopErr = releaseErr
			cancel()
			break
		}
		if unsealErr := e.maybeUnsealBlindBatches(context.WithoutCancel(ctx), run); unsealErr != nil {
			loopErr = unsealErr
			cancel()
			break
		}
		if checkpoint.triggered() {
			break
		}
	}
	if parent.Err() != nil {
		e.suspend(parent, run)
		return
	}
	current, currentErr := e.currentRun(context.WithoutCancel(parent), run.ID)
	if currentErr == nil && current.Status == "yielded" {
		return
	}
	runTimedOut := ctx.Err() == context.DeadlineExceeded
	for _, step := range steps {
		if step.Status == "failed" && step.FailureKind == failureRunTimeout {
			runTimedOut = true
		}
	}
	if loopErr != nil && !runTimedOut && !errors.Is(loopErr, context.Canceled) {
		slog.Error("run scheduler failed before settling remaining steps", "run_id", run.ID, "error", loopErr)
		e.finish(parent, run, "failed", loopErr)
		return
	}
	status, cause, kind := aggregateSteps(steps, runTimedOut)
	if kind != "" {
		run.FailureKind = kind
	}
	if status == "succeeded" && run.TaskID != "" && run.ExecutionRef != "" && run.Workspace.PRModeConfigured() {
		prCtx, stopPR := context.WithTimeout(context.WithoutCancel(parent), 60*time.Second)
		e.finalizePRDelivery(prCtx, run)
		stopPR()
	}
	e.finish(parent, run, status, errorFrom(cause))
}

func (e *Engine) currentRun(ctx context.Context, id string) (domexec.Run, error) {
	var run domexec.Run
	err := e.Store.Read(ctx, func(tx *store.Tx) error {
		var readErr error
		run, readErr = tx.Run(id)
		return readErr
	})
	return run, err
}
