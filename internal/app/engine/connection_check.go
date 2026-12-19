package engine

import (
	"context"
	"errors"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"time"

	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	"github.com/AcSunday/cocogem/internal/proc"
)

func attemptProcessTree(ref *domexec.ProcessRef) (proc.Identity, []proc.Identity) {
	if ref == nil {
		return proc.Identity{}, nil
	}
	root := proc.Identity{PID: ref.PID, PGID: ref.PGID, Start: ref.Start, Executable: ref.Executable}
	if len(ref.Descendants) == 0 {
		return root, nil
	}
	tracked := make([]proc.Identity, 0, len(ref.Descendants))
	for _, d := range ref.Descendants {
		if d.PID <= 1 || d.Start == "" {
			continue
		}
		tracked = append(tracked, proc.Identity{PID: d.PID, PPID: d.PPID, PGID: d.PGID, Start: d.Start})
	}
	return root, tracked
}

// reconcileAttempt proves process ownership before any resume decision.
func (e *Engine) reconcileAttempt(attempt domexec.Attempt) attemptVerdict {
	if attempt.Process == nil || attempt.Process.PID <= 0 || attempt.Process.Start == "" {
		return attemptVerdict{status: "uncertain", reason: "service restarted without recorded process ownership; no process was signaled and manual confirmation is required", recovery: "manual", uncertain: true}
	}
	if attempt.Process.PGID <= 0 || attempt.Process.PGID != attempt.Process.PID {
		return attemptVerdict{status: "uncertain", reason: "owned process group cannot be verified; no process was signaled", recovery: "manual", uncertain: true}
	}
	root, tracked := attemptProcessTree(attempt.Process)
	alive, err := proc.TreeAlive(root, tracked)
	if err != nil {
		if errors.Is(err, proc.ErrIdentityMismatch) {
			return attemptVerdict{status: "uncertain", reason: "owned process identity no longer matches; no process was signaled", recovery: "manual", uncertain: true}
		}
		if errors.Is(err, proc.ErrOwnershipUnverified) {
			return attemptVerdict{status: "uncertain", reason: "remaining processes in historical group cannot be proven owned; no process was signaled", recovery: "manual", uncertain: true}
		}
		return attemptVerdict{status: "uncertain", reason: "owned process tree state could not be verified: " + err.Error() + "; no process was signaled", recovery: "manual", uncertain: true}
	}
	if !alive {
		if attempt.Process.DescendantsTruncated {
			return attemptVerdict{status: "uncertain", reason: "persisted descendant list was truncated; manual confirmation is required", recovery: "manual", uncertain: true}
		}
		if attempt.Process.UntrackedUncertain {
			return attemptVerdict{status: "uncertain", reason: "untracked escaped process may still be running; manual confirmation is required", recovery: "manual", uncertain: true}
		}
		return attemptVerdict{status: "interrupted", reason: "service restarted after the owned process group exited without a committed result; continuing from saved context", recovery: "new_attempt_from_context"}
	}
	if err := proc.TerminateTree(root, tracked, 3*time.Second); err != nil {
		return attemptVerdict{status: "uncertain", reason: "owned process group could not be stopped: " + err.Error(), recovery: "manual", uncertain: true}
	}
	if alive, err := proc.TreeAlive(root, tracked); err != nil || alive {
		return attemptVerdict{status: "uncertain", reason: "owned process group cleanup could not be verified; no new attempt was started", recovery: "manual", uncertain: true}
	}
	if attempt.Process.DescendantsTruncated {
		return attemptVerdict{status: "uncertain", reason: "persisted descendant list was truncated; stopped known processes but manual confirmation is required", recovery: "manual", uncertain: true}
	}
	if attempt.Process.UntrackedUncertain {
		return attemptVerdict{status: "uncertain", reason: "untracked escaped process may still be running; stopped known processes but manual confirmation is required", recovery: "manual", uncertain: true}
	}
	return attemptVerdict{status: "interrupted", reason: "service restarted; the owned process group was stopped and its result is unknown; continuing from saved context", recovery: "owned_process_reclaimed"}
}

func (e *Engine) connectionInfo(ctx context.Context, executor, model, thinking string) (contract.ConnectionInfo, bool, error) {
	if e.Adapters == nil {
		return contract.ConnectionInfo{}, false, nil
	}
	if inspector, ok := e.Adapters.(contract.ExecutionConnectionInspector); ok {
		info, err := inspector.InspectExecutionConnection(ctx, executor, model, thinking)
		return info, true, err
	}
	if inspector, ok := e.Adapters.(contract.ConnectionInspector); ok {
		info, err := inspector.InspectConnection(ctx, executor, model)
		return info, true, err
	}
	if checker, ok := e.Adapters.(contract.ConnectionChecker); ok {
		return contract.ConnectionInfo{}, true, checker.CheckConnection(ctx, executor, model)
	}
	return contract.ConnectionInfo{}, false, nil
}

func connectionChanged(previous domexec.Attempt, current contract.ConnectionInfo, known bool) string {
	if !known || previous.Status == "blocked" {
		return ""
	}
	if previous.ConnectionID == "" {
		return connectionChangedPrefix + " previous attempt did not record the resolved model/upstream connection; start a new run or explicitly confirm the connection"
	}
	if current.Identity == "" {
		return connectionChangedPrefix + " current connection identity could not be verified; start a new run"
	}
	if previous.ConnectionID != current.Identity {
		was := previous.ResolvedModel
		if was == "" {
			was = previous.Model
		}
		return connectionChangedPrefix + " resolved model/upstream changed from " + was + " to " + current.ResolvedModel + "; start a new run or explicitly confirm the new connection"
	}
	return ""
}

// checkAdapters rechecks every executor used by unfinished work.
func (e *Engine) checkAdapters(ctx context.Context, run domexec.Run, steps []domexec.Step, attempts []domexec.Attempt) (string, []string) {
	if e.Adapters == nil {
		return "", nil
	}
	latest := map[string]domexec.Attempt{}
	for _, attempt := range attempts {
		if attempt.Status == "blocked" {
			continue
		}
		if old, ok := latest[attempt.StepID]; !ok || attempt.Number > old.Number {
			latest[attempt.StepID] = attempt
		}
	}
	changes := []string{}
	checkedAdapter := map[string]contract.AdapterInfo{}
	checkedConnection := map[string]bool{}
	connections := map[string]contract.ConnectionInfo{}
	connectionKnown := map[string]bool{}
	for _, step := range steps {
		if step.Status == "succeeded" || step.Status == "failed" || step.Status == "skipped" {
			continue
		}
		i := -1
		for index, member := range run.Agents {
			if member.ID == step.AgentID {
				i = index
				break
			}
		}
		if i < 0 || run.Agents[i].Executor == "" {
			continue
		}
		member := run.Agents[i]
		info, checked := checkedAdapter[member.Executor]
		if !checked {
			var err error
			info, err = e.Adapters.Check(ctx, member.Executor)
			if err != nil {
				reason := info.Reason
				if reason == "" {
					reason = err.Error()
				}
				return capabilityBlockedPrefix + " " + member.Executor + ": " + reason, changes
			}
			checkedAdapter[member.Executor] = info
		}
		key := member.Executor + "\x00" + member.Model
		if !checkedConnection[key] {
			connection, known, err := e.connectionInfo(ctx, member.Executor, member.Model, member.ThinkingLevel)
			if err != nil {
				return connectionBlockedPrefix + " " + member.Executor + ": 连接配置不可用: " + err.Error(), changes
			}
			connections[key], connectionKnown[key] = connection, known
			checkedConnection[key] = true
		}
		if previous, ok := latest[step.ID]; ok {
			if reason := connectionChanged(previous, connections[key], connectionKnown[key]); reason != "" {
				return reason, changes
			}
		}
		if previous, ok := latest[step.ID]; ok && previous.CLIIdentity != "" && info.Identity != "" && previous.CLIIdentity != info.Identity {
			changes = append(changes, member.Executor)
		}
	}
	return "", changes
}
