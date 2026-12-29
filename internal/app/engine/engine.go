package engine

import (
	"context"
	"errors"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"slices"
	"sync"
	"time"

	"github.com/AcSunday/cocogem/internal/codehost"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"

	"github.com/AcSunday/cocogem/internal/app/learningsvc"
	"github.com/AcSunday/cocogem/internal/app/memorysvc"
	"github.com/AcSunday/cocogem/internal/app/permissionsvc"
	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	"github.com/AcSunday/cocogem/internal/proc"
	"github.com/AcSunday/cocogem/internal/skill"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/tool"
	"github.com/AcSunday/cocogem/internal/tool/registry"
	toolweb "github.com/AcSunday/cocogem/internal/tool/web"
	"github.com/AcSunday/cocogem/internal/worktree"

	// DefaultMaxParallelRuns bounds how many conversations execute at once. The
	// database keeps at most one active run per conversation, so this only controls
	// independent conversations; steps inside one plan already run in parallel.
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"

	builtinassets "github.com/AcSunday/cocogem/skills"
)

const DefaultMaxParallelRuns = 8

// maxParallelRunsCap matches workspace.ValidateRuntimePolicy's upper bound so
// the worker completion channel never blocks when concurrency is raised live.
const maxParallelRunsCap = 32

// Engine owns a bounded durable dispatcher and each run's cancellation context.
type Engine struct {
	Store       *store.Store
	Memory      *memorysvc.Service
	Learning    *learningsvc.Service
	Executions  *worktree.Manager
	Skills      *skill.Registry
	Tools       *registry.Registry
	Permissions *permissionsvc.Service
	Tasks       *tasksvc.Service
	Runners     map[string]contract.Runner
	Fallback    contract.Runner
	Adapters    contract.AdapterChecker
	Web         registry.WebClient
	// Egress forwards approved external publish/deploy requests. Nil means the
	// host has no external-write integration and the tool fails closed.
	Egress toolweb.Egress
	// PRProviderFactory optionally overrides cross-platform PR provider resolution
	// (used by tests to inject deterministic code-host stubs).
	PRProviderFactory func(ws domws.Workspace) codehost.ChangeRequestProvider
	NativeProxy       string
	AllowedRoots      []string
	AllowedModels     []string
	Limits            Limits
	// History bounds committed conversation history inlined per attempt. Zero
	// uses DefaultHistoryLimits; explicit member context_size scales it.
	History HistoryLimits
	// MaxParallelRuns bounds independent conversations executing at once.
	// Zero uses DefaultMaxParallelRuns.
	MaxParallelRuns int
	// RetryBackoff is the base delay for automatic transient retries. Tests
	// may lower it; production uses a bounded exponential backoff.
	RetryBackoff time.Duration
	InstanceID   string
	Owner        proc.Identity
	Errors       chan error

	deliveryLocks     sync.Map // task ID to completion channel, only while held
	deliveryWake      chan struct{}
	deliveryDone      chan struct{}
	runtimeMu         sync.RWMutex
	runtimeConfigured bool
	runtime           domws.RuntimePolicy
	runtimeWake       chan struct{}

	mu     sync.Mutex
	active map[string]context.CancelFunc
	done   chan struct{}
}

var (
	defaultSkillsOnce sync.Once
	defaultSkillsReg  *skill.Registry
)

func defaultSkillRegistry() *skill.Registry {
	defaultSkillsOnce.Do(func() {
		reg, err := skill.New(builtinassets.BuiltinFS)
		if err != nil {
			panic("load built-in skills: " + err.Error())
		}
		defaultSkillsReg = reg
	})
	return defaultSkillsReg
}

// SkillRegistry returns the injected skill registry, lazily loading the
// built-in skill assets when a test constructs Engine without setting Skills.
func (e *Engine) SkillRegistry() *skill.Registry {
	if e != nil && e.Skills != nil {
		return e.Skills
	}
	return defaultSkillRegistry()
}

func (e *Engine) tools() *registry.Registry {
	if e != nil && e.Tools != nil {
		return e.Tools
	}
	return tool.Default()
}

func (e *Engine) perms() *permissionsvc.Service {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.Permissions == nil {
		e.Permissions = permissionsvc.New(e.Store)
	}
	return e.Permissions
}

func (e *Engine) tasks() *tasksvc.Service {
	p := e.perms()
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.Tasks == nil {
		e.Tasks = tasksvc.New(e.Store, p)
	}
	return e.Tasks
}

// ApplyRuntimePolicy hot-reloads global runtime settings without restarting the
// server and wakes the scheduler immediately if concurrency increased.
func (e *Engine) ApplyRuntimePolicy(p domws.RuntimePolicy) {
	e.runtimeMu.Lock()
	e.runtime = p
	e.runtimeConfigured = true
	wake := e.runtimeWake
	e.runtimeMu.Unlock()
	if wake != nil {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
}

// EffectiveLimits returns the current timeout and liveness policy safely.
func (e *Engine) EffectiveLimits() Limits {
	e.runtimeMu.RLock()
	configured, p := e.runtimeConfigured, e.runtime
	e.runtimeMu.RUnlock()
	if configured {
		return Limits{
			RunTimeout:    time.Duration(p.RunTimeoutSeconds) * time.Second,
			StepTimeout:   time.Duration(p.StepTimeoutSeconds) * time.Second,
			FirstResponse: time.Duration(p.FirstResponseTimeoutSeconds) * time.Second,
			Stall:         time.Duration(p.StallTimeoutSeconds) * time.Second,
			StallAction:   p.StallAction,
		}
	}
	return e.Limits
}

// EffectiveHistoryLimits returns the current fallback inline-history budget.
func (e *Engine) EffectiveHistoryLimits() HistoryLimits {
	e.runtimeMu.RLock()
	configured, p := e.runtimeConfigured, e.runtime
	e.runtimeMu.RUnlock()
	if configured {
		return HistoryLimits{Messages: p.HistoryMessages, Tokens: p.HistoryTokens}.Normalized()
	}
	return e.History.Normalized()
}

// MaxParallelRunsLimit returns the live cross-conversation concurrency cap.
func (e *Engine) MaxParallelRunsLimit() int {
	e.runtimeMu.RLock()
	configured, p := e.runtimeConfigured, e.runtime
	e.runtimeMu.RUnlock()
	if configured && p.MaxParallelRuns > 0 {
		return p.MaxParallelRuns
	}
	if e.MaxParallelRuns > 0 {
		return e.MaxParallelRuns
	}
	return DefaultMaxParallelRuns
}

// TransientRetryLimitValue returns the live automatic transient retry count.
func (e *Engine) TransientRetryLimitValue() int {
	e.runtimeMu.RLock()
	configured, p := e.runtimeConfigured, e.runtime
	e.runtimeMu.RUnlock()
	if configured {
		return p.TransientRetryLimit
	}
	return autoRetryLimit
}

// MaxActiveRunsLimit scales the accepted queue ceiling with concurrency.
func (e *Engine) MaxActiveRunsLimit() int {
	return max(MaxActiveRuns, e.MaxParallelRunsLimit()*20)
}

// RuntimePolicySnapshot returns the engine's live runtime settings snapshot.
func (e *Engine) RuntimePolicySnapshot() domws.RuntimePolicy {
	e.runtimeMu.RLock()
	configured, p := e.runtimeConfigured, e.runtime
	e.runtimeMu.RUnlock()
	if configured {
		return p
	}
	limits := e.Limits
	stallAction := limits.StallAction
	if stallAction == "" {
		stallAction = "warn"
	}
	history := e.History.Normalized()
	return domws.RuntimePolicy{
		MaxParallelRuns:             e.MaxParallelRunsLimit(),
		TransientRetryLimit:         autoRetryLimit,
		FirstResponseTimeoutSeconds: int(limits.FirstResponse.Seconds()),
		StallTimeoutSeconds:         int(limits.Stall.Seconds()),
		StallAction:                 stallAction,
		RunTimeoutSeconds:           int(limits.RunTimeout.Seconds()),
		StepTimeoutSeconds:          int(limits.StepTimeout.Seconds()),
		HistoryMessages:             history.Messages,
		HistoryTokens:               history.Tokens,
	}
}

func (e *Engine) runtimeWakeChannel() <-chan struct{} {
	e.runtimeMu.Lock()
	defer e.runtimeMu.Unlock()
	if e.runtimeWake == nil {
		e.runtimeWake = make(chan struct{}, 1)
	}
	return e.runtimeWake
}

// Start recovers work owned by a dead server before accepting new work.
func (e *Engine) Start(ctx context.Context) error {
	e.active = map[string]context.CancelFunc{}
	e.done = make(chan struct{})
	e.deliveryDone = make(chan struct{})
	e.deliveryWake = make(chan struct{}, 1)
	e.Errors = make(chan error, 1)
	_ = e.runtimeWakeChannel()
	if e.InstanceID == "" {
		e.InstanceID = domid.NewID()
	}
	if e.Owner.PID == 0 {
		owner, err := proc.Self()
		if err != nil {
			return err
		}
		e.Owner = owner
	}
	// Orphaned candidate directories from a crash are reclaimed before any new
	// work derives another one.
	if err := e.PruneExecutions(ctx); err != nil {
		return err
	}
	if err := e.recoverActive(ctx); err != nil {
		return err
	}
	go e.deliveryWorker(ctx)
	go e.worker(ctx)
	return nil
}

// Wait joins the scheduler and releases only this instance's dispatch leases.
func (e *Engine) Wait() {
	if e.done != nil {
		<-e.done
	}
	if e.deliveryDone != nil {
		<-e.deliveryDone
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = e.Store.Write(ctx, func(tx *store.Tx) error { return tx.ReleaseClaims(e.InstanceID) })
}

// Cancel persists intent before signaling the exact live execution.
func (e *Engine) Cancel(ctx context.Context, id string) (domexec.Run, error) {
	var result domexec.Run
	err := e.Store.Write(ctx, func(tx *store.Tx) error {
		run, err := tx.Run(id)
		if err != nil {
			return err
		}
		result = run
		if domexec.Terminal(run.Status) {
			return nil
		}
		if run.Status == "queued" {
			run.Status = "canceled"
			run.FinishedAt = domid.Now()
			if err := settlePending(tx, run.ID, "canceled before dispatch"); err != nil {
				return err
			}
		} else {
			run.Status = "canceling"
		}
		if err := tx.SaveRun(run); err != nil {
			return err
		}
		if domexec.Terminal(run.Status) {
			if err := tx.TaskRunFinished(run); err != nil {
				return err
			}
		}
		kind := "run_canceling"
		if run.Status == "canceled" {
			kind = "run_finished"
		}
		if err := tx.AppendEvent(id, "", "", kind, run); err != nil {
			return err
		}
		result = run
		return nil
	})
	if err != nil {
		return result, err
	}
	e.mu.Lock()
	cancel := e.active[id]
	e.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if result.Status == "canceled" && result.TaskID != "" {
		if _, wakeErr := e.tasks().OnChildTaskSettled(ctx, result.TaskID, "run:"+result.ID+":canceled"); wakeErr != nil {
			e.report(wakeErr)
		}
	}
	return result, nil
}

// CancelMember stops live runs that are executing a step for a member whose
// grant was just revoked. Revocation is persisted before this call, so a
// queued step fails validation at dispatch; a running native process must be
// stopped now, not after its next MCP call.
func (e *Engine) CancelMember(ctx context.Context, workspaceID, agentID string) error {
	// The permission write is already committed; stopping the native process
	// must not depend on the browser connection that delivered the revocation.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	var ids []string
	err := e.Store.Read(ctx, func(tx *store.Tx) error {
		runs, err := tx.Active()
		if err != nil {
			return err
		}
		for _, run := range runs {
			if workspaceID != "" && run.WorkspaceID != workspaceID {
				continue
			}
			steps, err := tx.Steps(run.ID)
			if err != nil {
				return err
			}
			if slices.ContainsFunc(steps, func(step domexec.Step) bool { return step.AgentID == agentID && step.Status == "running" }) {
				ids = append(ids, run.ID)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return e.cancelRuns(ctx, ids)
}

// PauseTask stops executing work but preserves queued Runs for an explicit resume.
func (e *Engine) PauseTask(ctx context.Context, taskID string) error {
	return e.stopTask(ctx, taskID, false)
}

// CancelTask stops the selected task and its owned descendants after their
// control state has been committed. Referenced or subscribed tasks are excluded.
func (e *Engine) CancelTask(ctx context.Context, taskID string) error {
	return e.stopTask(ctx, taskID, true)
}

func (e *Engine) stopTask(ctx context.Context, taskID string, cancelQueued bool) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	var ids []string
	err := e.Store.Read(ctx, func(tx *store.Tx) error {
		root, err := tx.Task(taskID)
		if err != nil {
			return err
		}
		tasks, err := tx.Tasks(root.WorkspaceID)
		if err != nil {
			return err
		}
		owned := map[string]bool{root.ID: true}
		for changed := true; changed; {
			changed = false
			for _, candidate := range tasks {
				if owned[candidate.ParentID] && !owned[candidate.ID] {
					owned[candidate.ID] = true
					changed = true
				}
			}
		}
		runs, err := tx.Active()
		if err != nil {
			return err
		}
		for _, run := range runs {
			if owned[run.TaskID] && (cancelQueued || run.Status != "queued") {
				ids = append(ids, run.ID)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return e.cancelRuns(ctx, ids)
}

// CancelWorkspace stops in-flight work before an execution-policy change takes
// effect for later Runs. Existing Run authorization snapshots remain immutable.
func (e *Engine) CancelWorkspace(ctx context.Context, workspaceID string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	var ids []string
	err := e.Store.Read(ctx, func(tx *store.Tx) error {
		runs, err := tx.Active()
		if err != nil {
			return err
		}
		for _, run := range runs {
			if run.WorkspaceID == workspaceID {
				ids = append(ids, run.ID)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return e.cancelRuns(ctx, ids)
}

func (e *Engine) cancelRuns(ctx context.Context, ids []string) error {
	var cancelErr error
	for _, id := range ids {
		if _, err := e.Cancel(ctx, id); err != nil {
			cancelErr = errors.Join(cancelErr, err)
		}
	}
	return cancelErr
}

func (e *Engine) report(err error) {
	select {
	case e.Errors <- err:
	default:
	}
}

// CancelThread stops every active execution of one conversation. It is used when
// a conversation-scoped authorization is withdrawn.
func (e *Engine) CancelThread(ctx context.Context, threadID string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	var ids []string
	if err := e.Store.Read(ctx, func(tx *store.Tx) error {
		runs, err := tx.Active()
		if err != nil {
			return err
		}
		for _, run := range runs {
			if run.ThreadID == threadID {
				ids = append(ids, run.ID)
			}
		}
		return nil
	}); err != nil {
		return err
	}
	return e.cancelRuns(ctx, ids)
}

// ThreadStopUncertain reports whether a conversation still has an execution that
// cannot be confirmed stopped. A revocation must never claim a clean stop when
// this is true.
func (e *Engine) ThreadStopUncertain(ctx context.Context, threadID string) (bool, error) {
	uncertain := false
	err := e.Store.Read(ctx, func(tx *store.Tx) error {
		runs, err := tx.Active()
		if err != nil {
			return err
		}
		for _, run := range runs {
			if run.ThreadID != threadID {
				continue
			}
			steps, err := tx.Steps(run.ID)
			if err != nil {
				return err
			}
			for _, step := range steps {
				if step.Status == "running" {
					uncertain = true
				}
				attempts, err := tx.StepAttempts(step.ID)
				if err != nil {
					return err
				}
				for _, attempt := range attempts {
					if attempt.Process != nil && attempt.Process.PGID > 0 {
						uncertain = true
					}
				}
			}
			uncertain = true
		}
		return nil
	})
	return uncertain, err
}
