package tasksvc

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/AcSunday/cocogem/internal/app/permissionsvc"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// ValidateThreadTitle enforces the bounded thread title contract.
func ValidateThreadTitle(title string) error {
	if strings.TrimSpace(title) == "" || len([]rune(title)) > 150 {
		return errors.New("会话标题无效")
	}
	return nil
}

// ValidateThread verifies thread title, member count, coordinator membership,
// and active status against workspace agents.
func ValidateThread(th domconv.Thread, agents []domws.Agent) error {
	if err := ValidateThreadTitle(th.Title); err != nil {
		return err
	}
	if len(th.AgentIDs) < 1 || len(th.AgentIDs) > domws.MaxThreadMembers {
		return errors.New("会话成员数量无效")
	}
	if !slices.Contains(th.AgentIDs, th.CoordinatorID) {
		return errors.New("协调者必须是会话成员")
	}
	seen := map[string]bool{}
	for _, id := range th.AgentIDs {
		if seen[id] || !slices.ContainsFunc(agents, func(a domws.Agent) bool { return a.ID == id && !a.Disabled }) {
			return errors.New("成员重复或不可用")
		}
		seen[id] = true
	}
	return nil
}

// ApplyThreadDefaults fills missing AgentIDs and CoordinatorID using enabled
// workspace members and global settings defaults.
func ApplyThreadDefaults(th *domconv.Thread, agents []domws.Agent, settings domws.Settings) {
	enabled := map[string]bool{}
	for _, agent := range agents {
		if !agent.Disabled {
			enabled[agent.ID] = true
		}
	}
	if len(th.AgentIDs) == 0 {
		if enabled[settings.DefaultCoordinatorID] {
			th.AgentIDs = append(th.AgentIDs, settings.DefaultCoordinatorID)
		}
		for _, agent := range agents {
			if !agent.Disabled && !slices.Contains(th.AgentIDs, agent.ID) {
				th.AgentIDs = append(th.AgentIDs, agent.ID)
			}
		}
		if len(th.AgentIDs) > domws.MaxThreadMembers {
			th.AgentIDs = th.AgentIDs[:domws.MaxThreadMembers]
		}
	}
	if th.CoordinatorID != "" {
		return
	}
	if slices.Contains(th.AgentIDs, settings.DefaultCoordinatorID) && enabled[settings.DefaultCoordinatorID] {
		th.CoordinatorID = settings.DefaultCoordinatorID
		return
	}
	if len(th.AgentIDs) > 0 {
		preferred := th.AgentIDs[min(2, len(th.AgentIDs)-1)]
		if enabled[preferred] {
			th.CoordinatorID = preferred
			return
		}
		for _, id := range th.AgentIDs {
			if enabled[id] {
				th.CoordinatorID = id
				break
			}
		}
	}
}

// CreateThread assigns a fixed ContinuityScopeID and saves a new thread.
func (s *Service) CreateThread(ctx context.Context, workspaceID string, th domconv.Thread) (domconv.Thread, error) {
	th.ID = domid.NewID()
	th.WorkspaceID = workspaceID
	th.ContinuityScopeID = domid.NewID()
	th.Revision = 1
	th.UpdatedAt = domid.Now()
	th.DeletedAt, th.PurgeAt = "", ""
	th.LastRunID, th.LastRunStatus, th.ActiveRunID, th.ActiveRunStatus = "", "", "", ""
	err := s.store.Write(ctx, func(tx *store.Tx) error {
		agents, err := tx.Agents(th.WorkspaceID)
		if err != nil {
			return err
		}
		settings, err := tx.Settings()
		if err != nil {
			return err
		}
		ApplyThreadDefaults(&th, agents, settings)
		if err := ValidateThread(th, agents); err != nil {
			return err
		}
		return tx.SaveThread(th)
	})
	return th, err
}

// UpdateThread edits thread title and optional roster/coordinator under CAS.
func (s *Service) UpdateThread(ctx context.Context, id, ifMatch, title string, agentIDs *[]string, coordinatorID *string) (domconv.Thread, error) {
	var th domconv.Thread
	err := s.store.Write(ctx, func(tx *store.Tx) error {
		var err error
		th, err = tx.Thread(id)
		if err != nil {
			return err
		}
		if err := checkIfMatch(ifMatch, th.Revision); err != nil {
			return err
		}
		th.Title = title
		if agentIDs == nil && coordinatorID == nil {
			if err := ValidateThreadTitle(th.Title); err != nil {
				return err
			}
		} else {
			if agentIDs != nil {
				th.AgentIDs = *agentIDs
			}
			if coordinatorID != nil {
				th.CoordinatorID = *coordinatorID
			}
			agents, err := tx.Agents(th.WorkspaceID)
			if err != nil {
				return err
			}
			if err := ValidateThread(th, agents); err != nil {
				return err
			}
		}
		th.Revision++
		th.UpdatedAt = domid.Now()
		return tx.SaveThread(th)
	})
	return th, err
}

// SaveSourceImport persists a pre-parsed uploaded source attached to a thread.
func (s *Service) SaveSourceImport(ctx context.Context, imported domconv.SourceImport) (domconv.SourceImport, error) {
	err := s.store.Write(ctx, func(tx *store.Tx) error {
		thread, err := tx.Thread(imported.ThreadID)
		if err != nil {
			return err
		}
		imported.WorkspaceID = thread.WorkspaceID
		if err := ctx.Err(); err != nil {
			return err
		}
		return tx.SaveSourceImport(imported)
	})
	return imported, err
}

// DeleteSourceImport removes an uploaded source if it is not referenced as task evidence.
func (s *Service) DeleteSourceImport(ctx context.Context, id string) error {
	return s.store.Write(ctx, func(tx *store.Tx) error {
		imported, err := tx.SourceImport(id)
		if err != nil {
			return err
		}
		if _, err := tx.Thread(imported.ThreadID); err != nil {
			return err
		}
		if _, err := tx.Source(imported.ID); err == nil {
			return errorf("source_in_use", "该资料已进入任务证据链，不能删除；历史原件和解析记录会继续保留")
		} else if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		return tx.DeleteSourceImport(imported.ID)
	})
}

// SetArtifactFeedback records user acceptance/dismissal on an artifact version under CAS.
func (s *Service) SetArtifactFeedback(ctx context.Context, id string, version int, ifMatch, feedback string) (domconv.Artifact, error) {
	var a domconv.Artifact
	err := s.store.Write(ctx, func(tx *store.Tx) error {
		var err error
		a, err = tx.Artifact(id, version)
		if err != nil {
			return err
		}
		if _, err := tx.Thread(a.ThreadID); err != nil {
			return err
		}
		if err := checkIfMatch(ifMatch, a.Revision); err != nil {
			return err
		}
		if !slices.Contains([]string{"unreviewed", "accepted", "dismissed"}, feedback) {
			return errors.New("无效的人工标记")
		}
		a.Feedback = feedback
		a.FeedbackAt = domid.Now()
		a.Revision++
		return tx.SaveArtifact(a)
	})
	return a, err
}

// SoftDeleteThread moves a thread to the trash, revokes conversation grants,
// cancels pending permission requests, and notifies waiting permission channels.
func (s *Service) SoftDeleteThread(ctx context.Context, id string) (string, error) {
	var purgeAt string
	err := s.store.Write(ctx, func(tx *store.Tx) error {
		thread, err := tx.ThreadAny(id)
		if err != nil {
			return err
		}
		if thread.DeletedAt != "" {
			return store.ErrNotFound
		}
		active, err := tx.Active()
		if err != nil {
			return err
		}
		if slices.ContainsFunc(active, func(run domexec.Run) bool { return run.ThreadID == id }) {
			return errorf("run_active", "有协作正在进行，请先停止再删除")
		}
		settings, err := tx.Settings()
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		nowStr := now.Format(time.RFC3339Nano)
		thread.DeletedAt = nowStr
		thread.PurgeAt = now.AddDate(0, 0, domws.EffectiveRetentionDays(settings.RetentionDays)).Format(time.RFC3339Nano)
		thread.Revision++
		if err := tx.RevokeConversationGrantsForThread(id, nowStr); err != nil {
			return err
		}
		if err := tx.CancelThreadPendingRequests(id, nowStr); err != nil {
			return err
		}
		purgeAt = thread.PurgeAt
		return tx.SaveThread(thread)
	})
	if err == nil {
		s.perms.Notify()
	}
	return purgeAt, err
}

// RestoreThread restores a soft-deleted thread under CAS.
func (s *Service) RestoreThread(ctx context.Context, id, ifMatch string) (domconv.Thread, error) {
	var restored domconv.Thread
	err := s.store.Write(ctx, func(tx *store.Tx) error {
		thread, err := tx.ThreadAny(id)
		if err != nil {
			return err
		}
		if thread.DeletedAt == "" {
			return store.ErrNotFound
		}
		if err := checkIfMatch(ifMatch, thread.Revision); err != nil {
			return err
		}
		if _, err := tx.Workspace(thread.WorkspaceID); err != nil {
			return err
		}
		thread.DeletedAt, thread.PurgeAt = "", ""
		thread.Revision++
		thread.UpdatedAt = domid.Now()
		restored = thread
		return tx.SaveThread(thread)
	})
	return restored, err
}

// PermanentDeleteThread deletes a trashed thread under CAS after confirming
// no owned process remains alive, returning disk/git cleanup targets.
func (s *Service) PermanentDeleteThread(ctx context.Context, id, ifMatch string, ownedProcessAlive func(context.Context, string) (bool, error)) (ExecutionCleanup, error) {
	expectedFP := ""
	if ownedProcessAlive != nil {
		if err := s.store.Read(ctx, func(tx *store.Tx) error {
			var err error
			expectedFP, err = threadExecutionFingerprint(tx, id)
			return err
		}); err != nil {
			return ExecutionCleanup{}, err
		}
		live, err := ownedProcessAlive(ctx, id)
		if err != nil || live {
			return ExecutionCleanup{}, errorf("conflict", "会话关联的进程仍在运行或状态未核实，暂时不能删除")
		}
	}
	var out ExecutionCleanup
	out.ThreadID = id
	err := s.store.Write(ctx, func(tx *store.Tx) error {
		thread, err := tx.ThreadAny(id)
		if err != nil {
			return err
		}
		if thread.DeletedAt == "" {
			return store.ErrNotFound
		}
		if err := checkIfMatch(ifMatch, thread.Revision); err != nil {
			return err
		}
		if ownedProcessAlive != nil {
			actualFP, err := threadExecutionFingerprint(tx, id)
			if err != nil {
				return err
			}
			if actualFP != expectedFP {
				return errorf("conflict", "会话关联的执行记录已变化，请重试删除")
			}
		}
		var captureErr error
		out.Candidates, out.IOScopes, out.Roots, captureErr = captureThreadCleanup(tx, thread)
		if captureErr != nil {
			return captureErr
		}
		return tx.DeleteThread(id)
	})
	return out, err
}

// PurgeExpiredThreads sweeps retention-expired trashed threads whose owned
// processes are confirmed stopped, returning captured cleanup targets.
func (s *Service) PurgeExpiredThreads(ctx context.Context, ownedProcessAlive func(context.Context, string) (bool, error)) ([]ExecutionCleanup, error) {
	if err := s.store.Write(ctx, func(tx *store.Tx) error {
		settings, err := tx.Settings()
		if err != nil {
			return err
		}
		return permissionsvc.RescheduleTrashInTx(tx, settings.RetentionDays)
	}); err != nil {
		return nil, err
	}
	cutoff := time.Now().UTC()
	var expired []domconv.Thread
	expectedFPs := map[string]string{}
	if err := s.store.Read(ctx, func(tx *store.Tx) error {
		var err error
		expired, err = tx.ExpiredThreads(domid.Now())
		if err != nil {
			return err
		}
		if ownedProcessAlive != nil {
			for _, thread := range expired {
				fp, fpErr := threadExecutionFingerprint(tx, thread.ID)
				if fpErr != nil {
					return fpErr
				}
				expectedFPs[thread.ID] = fp
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	candidates := make([]domconv.Thread, 0, len(expired))
	for _, thread := range expired {
		if ownedProcessAlive != nil {
			live, err := ownedProcessAlive(ctx, thread.ID)
			if err != nil {
				return nil, err
			}
			if live {
				continue
			}
		}
		candidates = append(candidates, thread)
	}
	purged := []ExecutionCleanup{}
	err := s.store.Write(ctx, func(tx *store.Tx) error {
		active, err := tx.Active()
		if err != nil {
			return err
		}
		activeThreads := map[string]bool{}
		for _, run := range active {
			activeThreads[run.ThreadID] = true
		}
		for _, candidate := range candidates {
			if activeThreads[candidate.ID] {
				continue
			}
			thread, err := tx.ThreadAny(candidate.ID)
			if err != nil {
				if errors.Is(err, store.ErrNotFound) {
					continue
				}
				return err
			}
			if thread.DeletedAt == "" || thread.PurgeAt == "" {
				continue
			}
			purgeAt, err := time.Parse(time.RFC3339Nano, thread.PurgeAt)
			if err != nil || purgeAt.After(cutoff) {
				continue
			}
			if ownedProcessAlive != nil {
				actualFP, fpErr := threadExecutionFingerprint(tx, thread.ID)
				if fpErr != nil {
					return fpErr
				}
				if actualFP != expectedFPs[thread.ID] {
					continue
				}
			}
			execs, ioScopes, roots, err := captureThreadCleanup(tx, thread)
			if err != nil {
				return err
			}
			if err := tx.DeleteThread(thread.ID); err != nil {
				return err
			}
			purged = append(purged, ExecutionCleanup{
				ThreadID:   thread.ID,
				Candidates: execs,
				IOScopes:   ioScopes,
				Roots:      roots,
			})
		}
		return nil
	})
	return purged, err
}

func captureThreadCleanup(tx *store.Tx, thread domconv.Thread) ([]domexec.WorkspaceExecution, []string, []string, error) {
	items, err := tx.ThreadExecutions(thread.ID)
	if err != nil {
		return nil, nil, nil, err
	}
	seenExec := make(map[string]bool, len(items))
	for _, item := range items {
		seenExec[item.ID] = true
	}
	ioScopes := []string{thread.ID}
	if thread.TaskID != "" {
		ioScopes = append(ioScopes, thread.TaskID)
	}
	scopeID := thread.ContinuityScopeID
	if scopeID == "" {
		scopeID = tx.ResolveContinuityScope(thread.ID, thread.TaskID)
	}
	if scopeID != "" {
		scopeItems, err := tx.ScopeExecutions(scopeID)
		if err != nil {
			return nil, nil, nil, err
		}
		for _, item := range scopeItems {
			if !seenExec[item.ID] {
				seenExec[item.ID] = true
				items = append(items, item)
			}
		}
	}
	seenRoot := map[string]bool{}
	roots := []string{}
	addRoot := func(root string) {
		if root != "" && !seenRoot[root] {
			seenRoot[root] = true
			roots = append(roots, root)
		}
	}
	for _, item := range items {
		addRoot(item.CanonicalRoot)
	}
	if thread.WorkspaceID != "" {
		if ws, err := tx.Workspace(thread.WorkspaceID); err == nil {
			addRoot(ws.Root)
		}
	}
	return items, ioScopes, roots, nil
}
