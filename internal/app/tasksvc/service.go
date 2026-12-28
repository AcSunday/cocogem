// Package tasksvc implements durable task state-machine, budget ledger,
// steering, question/wakeup, delegation, PR metadata, and workspace/member/
// thread/source/trash control-plane mutations over SQLite transactions.
package tasksvc

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/AcSunday/cocogem/internal/app/permissionsvc"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	dommem "github.com/AcSunday/cocogem/internal/domain/memory"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// Error re-exports the shared coded application error type.
type Error = permissionsvc.Error

func errorf(code, format string, args ...any) error {
	return permissionsvc.Errorf(code, format, args...)
}

// Digest returns the canonical SHA-256 hex digest of a JSON snapshot.
func Digest(value any) string { return permissionsvc.Digest(value) }

// ParseRevision parses HTTP If-Match as a positive revision integer.
func ParseRevision(value string) (int, error) { return permissionsvc.ParseRevision(value) }

// IsCode reports whether err carries the given stable contract error code.
func IsCode(err error, code string) bool { return permissionsvc.IsCode(err, code) }

// TaskActions derives the objective ceiling from the global execution mode.
func TaskActions(mode string, in domexec.RunInput) []string {
	return permissionsvc.TaskActions(mode, in)
}

// Service coordinates task invariants; every multi-object write uses one
// store transaction and performs no external call while that transaction is open.
type Service struct {
	store              *store.Store
	perms              *permissionsvc.Service
	now                func() string
	OnWorkspaceDeleted func(ctx context.Context, workspaceID string)
	OnAcceptanceFailed func(ctx context.Context, workspaceID, threadID, taskID, summary, note string)
}

// New constructs the task service with an injected permission service (or a
// fresh default one when perms is nil).
func New(db *store.Store, perms *permissionsvc.Service) *Service {
	if perms == nil {
		perms = permissionsvc.New(db)
	}
	return &Service{store: db, perms: perms, now: domid.Now}
}

// NewWithDefaults constructs the task service with explicit startup runtime defaults.
func NewWithDefaults(db *store.Store, runtime domws.RuntimePolicy) *Service {
	return New(db, permissionsvc.NewWithDefaults(db, runtime))
}

// Perms returns the permission service shared by this task service.
func (s *Service) Perms() *permissionsvc.Service { return s.perms }

// DefaultRuntimePolicy returns the server's startup/env runtime baseline.
func (s *Service) DefaultRuntimePolicy() domws.RuntimePolicy {
	return s.perms.DefaultRuntimePolicy()
}

// NormalizeSettings resolves an unset RuntimePolicy against startup defaults.
func (s *Service) NormalizeSettings(settings domws.Settings) domws.Settings {
	return s.perms.NormalizeSettings(settings)
}

// Settings returns the effective global settings merged with startup defaults.
func (s *Service) Settings(ctx context.Context) (domws.Settings, error) {
	return s.perms.Settings(ctx)
}

// CreateTaskInput is an accepted user/root or authorized owned-child objective.
type CreateTaskInput struct {
	RequestID       string                        `json:"request_id,omitempty"`
	Title           string                        `json:"title,omitempty"`
	WorkspaceID     string                        `json:"workspace_id,omitempty"`
	ParentID        string                        `json:"parent_id,omitempty"`
	ThreadID        string                        `json:"thread_id,omitempty"`
	OwnerMemberID   string                        `json:"owner_member_id,omitempty"`
	Goal            string                        `json:"goal"`
	Scope           []string                      `json:"scope,omitempty"`
	NonGoals        []string                      `json:"non_goals,omitempty"`
	ConstraintRefs  []string                      `json:"constraint_refs,omitempty"`
	Acceptance      []domtask.AcceptanceCriterion `json:"acceptance,omitempty"`
	InputRefs       []string                      `json:"input_refs,omitempty"`
	AllowedActions  []string                      `json:"allowed_actions,omitempty"`
	SourceMessageID string                        `json:"source_message_id,omitempty"`
	AcceptedBy      string                        `json:"accepted_by,omitempty"`
	Kind            string                        `json:"kind,omitempty"`
	Priority        int                           `json:"priority,omitempty"`
}

// TaskView joins the current objective with its exact acceptance projection.
type TaskView struct {
	Task          domtask.Task               `json:"task"`
	Revision      domtask.TaskRevision       `json:"revision"`
	Revisions     []domtask.TaskRevision     `json:"revisions,omitempty"`
	Budget        domtask.BudgetAccount      `json:"budget"`
	Completions   []domtask.CompletionRecord `json:"completions"`
	LastRunStatus string                     `json:"last_run_status,omitempty"`
	// LastRunFailureKind and LastRunError expose the latest run's failure
	// classification so the task board can explain a blocked task without a
	// second request.
	LastRunID          string `json:"last_run_id,omitempty"`
	LastRunFailureKind string `json:"last_run_failure_kind,omitempty"`
	LastRunError       string `json:"last_run_error,omitempty"`
	LastRunStartedAt   string `json:"last_run_started_at,omitempty"`
	LastRunFinishedAt  string `json:"last_run_finished_at,omitempty"`

	// The board projection below is assembled from one batch read, so the global
	// list never issues a per-task query.
	PendingPermissions    int                     `json:"pending_permissions,omitempty"`
	OpenQuestions         int                     `json:"open_questions,omitempty"`
	ActiveChildren        int                     `json:"active_children_count,omitempty"`
	AttentionChildren     int                     `json:"attention_children_count,omitempty"`
	CandidateVerification *CandidateSummary       `json:"candidate_verification,omitempty"`
	PRMode                bool                    `json:"pr_mode,omitempty"`
	EffectivePRPolicy     *domws.PRDeliveryPolicy `json:"effective_pr_policy,omitempty"`
}

// CandidateSummary is the task-board view of an unapplied candidate. The exact
// diff and test evidence live in the conversation verdict, because only the
// execution manager can compute them.
type CandidateSummary struct {
	ExecutionID string `json:"execution_id"`
	State       string `json:"state"`
	Path        string `json:"path,omitempty"`
	Reason      string `json:"reason,omitempty"`
}

// Overview is the two-page product's project-facing projection.
type Overview struct {
	Workspace      domws.Workspace    `json:"workspace"`
	Tasks          []TaskView         `json:"tasks"`
	NeedsAttention []domtask.Question `json:"needs_attention"`
}

// TaskBoardMember is a member's display identity exactly as Settings → Members
// shows it, so every owner chip on the board renders the same name and avatar.
type TaskBoardMember struct {
	DisplayName string `json:"display_name"`
	Avatar      string `json:"avatar,omitempty"`
	Executor    string `json:"executor,omitempty"`
}

// TaskBoard is the global task surface across workspaces. Workspace names are
// supplied once so every todo row can show its origin without N+1 requests.
// Members keeps the legacy id-to-name map; MemberProfiles adds the avatar and
// executor that the name-only map could not carry.
type TaskBoard struct {
	Tasks          []TaskView                 `json:"tasks"`
	Workspaces     map[string]string          `json:"workspaces"`
	NeedsAttention []domtask.Question         `json:"needs_attention"`
	Members        map[string]string          `json:"members,omitempty"`
	MemberProfiles map[string]TaskBoardMember `json:"member_profiles,omitempty"`
}

// CreateTask persists a root or owned child with its first revision and root ledger.
func (s *Service) CreateTask(ctx context.Context, in CreateTaskInput) (TaskView, error) {
	return s.createTask(ctx, in, false)
}

// CreateUserTask keeps manual conversion outside active execution. Native
// promotion binds its own running segment through CreateTaskInTx instead.
func (s *Service) CreateUserTask(ctx context.Context, in CreateTaskInput) (TaskView, error) {
	return s.createTask(ctx, in, true)
}

func (s *Service) createTask(ctx context.Context, in CreateTaskInput, requireIdle bool) (TaskView, error) {
	var view TaskView
	err := s.store.Write(ctx, func(tx *store.Tx) error {
		if in.RequestID != "" {
			id, hash, err := tx.TaskCreationReceipt(in.WorkspaceID, in.RequestID)
			if err == nil {
				if hash != Digest(in) {
					return domid.ErrConflict
				}
				view, err = s.taskInTx(tx, id)
				return err
			}
			if !errors.Is(err, store.ErrNotFound) {
				return err
			}
		}
		var err error
		if requireIdle && in.ThreadID != "" {
			active, err := tx.Active()
			if err != nil {
				return err
			}
			if slices.ContainsFunc(active, func(run domexec.Run) bool { return run.ThreadID == in.ThreadID }) {
				return domid.ErrConflict
			}
		}
		view, err = s.CreateTaskInTx(tx, in)
		if err == nil && in.RequestID != "" {
			err = tx.SaveTaskCreationReceipt(in.WorkspaceID, in.RequestID, Digest(in), view.Task.ID)
		}
		return err
	})
	return view, err
}

// CreateTaskInTx is also used by legacy Run submission to atomically uplift the
// new user input into a durable task without creating a second user message.
func (s *Service) CreateTaskInTx(tx *store.Tx, in CreateTaskInput) (TaskView, error) {
	var view TaskView
	if strings.TrimSpace(in.Goal) == "" || len([]rune(in.Goal)) > 16000 {
		return view, errorf("invalid_request", "goal must contain 1–16000 characters")
	}
	if in.AcceptedBy == "" {
		return view, errorf("acceptance_required", "an accepted user or authorized owner source is required")
	}
	ws, err := tx.Workspace(in.WorkspaceID)
	if err != nil {
		return view, err
	}
	var th domconv.Thread
	if in.ThreadID != "" {
		th, err = tx.Thread(in.ThreadID)
		if err != nil || th.WorkspaceID != ws.ID {
			return view, errorf("not_found", "task thread was not found in this workspace")
		}
		if th.TaskID != "" {
			return view, errorf("conflict", "thread already belongs to a durable task")
		}
		if in.OwnerMemberID == "" {
			in.OwnerMemberID = th.CoordinatorID
		}
	}
	if len([]rune(in.Title)) > 150 || len(in.RequestID) > 100 {
		return view, errorf("invalid_request", "task title or request id is too long")
	}
	if in.ThreadID == "" {
		members, err := tx.Agents(ws.ID)
		if err != nil {
			return view, err
		}
		if in.OwnerMemberID == "" {
			settings, err := tx.Settings()
			if err != nil {
				return view, err
			}
			enabled := make([]string, 0, len(members))
			for _, a := range members {
				if a.Disabled {
					continue
				}
				if a.ID == settings.DefaultCoordinatorID {
					in.OwnerMemberID = a.ID
					break
				}
				enabled = append(enabled, a.ID)
			}
			if in.OwnerMemberID == "" && len(enabled) > 0 {
				// Align with thread default coordinator selection: prefer the
				// third enabled member (default coordinator Orange) when
				// available, otherwise the last available enabled member.
				in.OwnerMemberID = enabled[min(2, len(enabled)-1)]
			}
		}
		if !slices.ContainsFunc(members, func(a domws.Agent) bool { return a.ID == in.OwnerMemberID && !a.Disabled }) {
			return view, errorf("invalid_request", "choose an enabled workspace member for this task")
		}
	}
	if in.AllowedActions == nil {
		policy, err := s.perms.CurrentPolicy(tx)
		if err != nil {
			return view, err
		}
		in.AllowedActions = TaskActions(policy.Mode, domexec.RunInput{})
	}
	now := s.now()
	taskID := domid.NewID()
	rootID, accountID, scopeID := taskID, domid.NewID(), domid.NewID()
	rootEpoch := 1
	account := domtask.BudgetAccount{}
	if in.ParentID == "" {
		settings, err := tx.Settings()
		if err != nil {
			return view, err
		}
		policy := domtask.NormalizeBudgetPolicy(settings.CollaborationBudget)
		policy.PolicyVersion = domtask.BudgetPolicyVersion
		if err := domtask.ValidateBudgetPolicy(policy); err != nil {
			return view, err
		}
		account = domtask.BudgetAccount{
			ID: accountID, RootTaskID: rootID, Policy: policy,
			Sources: globalBudgetSources(), Revision: 1,
			FixRoundsByIssue: map[string]int{}, NoProgressByBranch: map[string]int{}, UpdatedAt: now,
		}
	} else {
		parent, err := tx.Task(in.ParentID)
		if err != nil || parent.WorkspaceID != ws.ID {
			return view, errorf("not_found", "parent task was not found in this workspace")
		}
		if parent.Status == "paused" || parent.Status == "canceled" {
			return view, errorf("authority_revoked", "paused or canceled task trees cannot admit new work")
		}
		rootID, accountID, scopeID = parent.RootTaskID, parent.BudgetAccountID, parent.CollaborationScopeID
		rootEpoch = parent.RootControlEpoch
		account, err = tx.BudgetAccount(accountID)
		if err != nil {
			return view, err
		}
		parentRevision, err := tx.TaskRevision(parent.ID, parent.CurrentRevision)
		if err != nil {
			return view, err
		}
		in.AllowedActions = domperm.AuthorizedActions(in.AllowedActions, parentRevision.AllowedActions, parentRevision.AllowedActions, parentRevision.AllowedActions, parentRevision.AllowedActions)
	}
	acceptance, err := normalizeAcceptance(in.Acceptance, in.Goal)
	if err != nil {
		return view, err
	}
	revision := domtask.TaskRevision{
		TaskID: taskID, Revision: 1, Goal: strings.TrimSpace(in.Goal),
		Scope: nonNil(in.Scope), NonGoals: nonNil(in.NonGoals), ConstraintRefs: nonNil(in.ConstraintRefs),
		Acceptance: acceptance, InputRefs: nonNil(in.InputRefs), AllowedActions: nonNil(in.AllowedActions),
		SourceMessageID: in.SourceMessageID, AcceptedBy: in.AcceptedBy,
		AcceptanceEvidence: in.SourceMessageID, CreatedAt: now,
	}
	revision.Digest = Digest(revision)
	continuityScopeID := th.ContinuityScopeID
	if continuityScopeID == "" && th.ID != "" {
		continuityScopeID = tx.ResolveContinuityScope(th.ID, "")
		th.ContinuityScopeID = continuityScopeID
	}
	if continuityScopeID == "" {
		continuityScopeID = domid.NewID()
	}
	task := domtask.Task{
		ID: taskID, WorkspaceID: ws.ID, ParentID: in.ParentID, ThreadID: th.ID, ContinuityScopeID: continuityScopeID, Title: strings.TrimSpace(in.Title),
		CurrentRevision: 1, OwnerMemberID: in.OwnerMemberID, OwnerRevision: 1,
		RootTaskID: rootID, RootControlEpoch: rootEpoch, BudgetAccountID: accountID,
		CollaborationScopeID: scopeID, Status: "ready", Kind: in.Kind, Priority: in.Priority,
		EvaluationGeneration: 1, EvaluationStatus: "incomplete", CreatedAt: now, UpdatedAt: now,
	}
	if err := tx.InsertTask(task); err != nil {
		return view, err
	}
	if err := tx.InsertTaskRevision(revision); err != nil {
		return view, err
	}
	if in.ParentID == "" {
		if err := tx.InsertBudgetAccount(account); err != nil {
			return view, err
		}
	}
	if th.ID != "" {
		th.TaskID = taskID
		th.UpdatedAt = now
		th.Revision++
		if err := tx.SaveThread(th); err != nil {
			return view, err
		}
	}
	return TaskView{Task: task, Revision: revision, Revisions: []domtask.TaskRevision{revision}, Budget: account, Completions: []domtask.CompletionRecord{}}, nil
}

func runInputRefs(in domexec.RunInput) []string {
	refs := nonNil(in.SourceURLs)
	for _, id := range in.SourceIDs {
		refs = append(refs, "source:"+id)
	}
	return refs
}

// EnsureThreadTask preserves old chats until their first new task submission.
// Every later user submission is an accepted goal revision; pending steering is
// applied once to that new execution boundary rather than mutating an old Run.
func (s *Service) EnsureThreadTask(tx *store.Tx, th domconv.Thread, in domexec.RunInput, messageID, runID string) (TaskView, error) {
	if _, err := tx.Workspace(th.WorkspaceID); err != nil {
		return TaskView{}, err
	}
	policy, err := s.perms.CurrentPolicy(tx)
	if err != nil {
		return TaskView{}, err
	}
	actions := TaskActions(policy.Mode, in)
	if th.TaskID == "" {
		return s.CreateTaskInTx(tx, CreateTaskInput{
			WorkspaceID: th.WorkspaceID, ThreadID: th.ID, OwnerMemberID: th.CoordinatorID,
			Goal: in.Message, Acceptance: nil, InputRefs: runInputRefs(in),
			AllowedActions: actions, SourceMessageID: messageID, AcceptedBy: "user",
		})
	}
	view, err := s.taskInTx(tx, th.TaskID)
	if err != nil {
		return TaskView{}, err
	}
	items, err := tx.Inbox(th.TaskID)
	if err != nil {
		return TaskView{}, err
	}
	goal := strings.TrimSpace(in.Message)
	pending := []domtask.InboxItem{}
	for _, item := range items {
		if item.Status != "pending" {
			continue
		}
		if item.ApplicationPolicy == "follow_up" {
			now := s.now()
			followThread := domconv.Thread{
				ID: domid.NewID(), WorkspaceID: th.WorkspaceID, ContinuityScopeID: domid.NewID(), Title: "后续任务",
				AgentIDs: slices.Clone(th.AgentIDs), CoordinatorID: th.CoordinatorID,
				Internal: true, Revision: 1, UpdatedAt: now,
			}
			if err := tx.SaveThread(followThread); err != nil {
				return TaskView{}, err
			}
			follow, err := s.CreateTaskInTx(tx, CreateTaskInput{
				WorkspaceID: th.WorkspaceID, ThreadID: followThread.ID,
				OwnerMemberID: view.Task.OwnerMemberID, Goal: item.Body,
				AllowedActions:  slices.Clone(view.Revision.AllowedActions),
				SourceMessageID: item.SourceMessageID, AcceptedBy: "user",
			})
			if err != nil {
				return TaskView{}, err
			}
			item.Status = "applied"
			item.AppliedRevision = follow.Task.CurrentRevision
			item.RunID = ""
			item.FollowUpTaskID = follow.Task.ID
			item.UpdatedAt = now
			if err := tx.SaveInbox(item); err != nil {
				return TaskView{}, err
			}
			continue
		}
		if item.ExpectedRevision != view.Task.CurrentRevision {
			item.Status = "superseded"
			item.UpdatedAt = s.now()
			if err := tx.SaveInbox(item); err != nil {
				return TaskView{}, err
			}
			continue
		}
		goal += "\n\n补充要求：" + strings.TrimSpace(item.Body)
		pending = append(pending, item)
	}
	if len(view.Revision.AllowedActions) > 0 {
		actions = nonNil(view.Revision.AllowedActions)
		policy, err := s.perms.CurrentPolicy(tx)
		if err != nil {
			return TaskView{}, err
		}
		if policy.Mode == domperm.ExecutionFullAccess && !slices.Contains(actions, "execute") {
			actions = append(actions, "execute")
		}
		for _, action := range []string{"write", "run_test"} {
			if !slices.Contains(actions, action) {
				actions = append(actions, action)
			}
		}
	}
	// A new advancing user message always advances the accepted objective. That
	// includes a completed task: reviseTaskInTx moves it back to ready with a
	// new revision, so the follow-up activates instead of returning a conflict.
	view, err = s.reviseTaskInTx(tx, view.Task, ReviseTaskInput{
		Goal: goal, Scope: view.Revision.Scope, NonGoals: view.Revision.NonGoals,
		ConstraintRefs: view.Revision.ConstraintRefs, Acceptance: nil,
		InputRefs: runInputRefs(in), AllowedActions: actions,
		SourceMessageID: messageID, AcceptedBy: "user",
	})
	if err != nil {
		return TaskView{}, err
	}
	for _, item := range pending {
		item.Status = "applied"
		item.AppliedRevision = view.Task.CurrentRevision
		item.RunID = runID
		item.UpdatedAt = s.now()
		if err := tx.SaveInbox(item); err != nil {
			return TaskView{}, err
		}
	}
	return view, nil
}

// Task returns one exact current view.
func (s *Service) Task(ctx context.Context, id string) (TaskView, error) {
	var view TaskView
	err := s.store.Read(ctx, func(tx *store.Tx) error {
		var err error
		view, err = s.taskInTx(tx, id)
		return err
	})
	return view, err
}

// TaskInTx keeps a read authorized and projected against the same snapshot.
func (s *Service) TaskInTx(tx *store.Tx, id string) (TaskView, error) {
	return s.taskInTx(tx, id)
}

func (s *Service) taskInTx(tx *store.Tx, id string) (TaskView, error) {
	task, err := tx.Task(id)
	if err != nil {
		return TaskView{}, err
	}
	revision, err := tx.TaskRevision(id, task.CurrentRevision)
	if err != nil {
		return TaskView{}, err
	}
	revisions, err := tx.TaskRevisions(id)
	if err != nil {
		return TaskView{}, err
	}
	budget, err := tx.BudgetAccount(task.BudgetAccountID)
	if err != nil {
		return TaskView{}, err
	}
	completions, err := tx.Completions(id)
	if err != nil {
		return TaskView{}, err
	}
	view := TaskView{Task: task, Revision: revision, Revisions: revisions, Budget: budget, Completions: completions}
	if ws, wsErr := tx.Workspace(task.WorkspaceID); wsErr == nil && ws.DeliveryFor(task).PRModeConfigured() {
		view.PRMode = true
		if settings, setErr := tx.Settings(); setErr == nil {
			if resolved, resErr := domws.ResolvePRDeliveryPolicy(settings.EffectivePRDeliveryPolicy(), ws.DeliveryFor(task).PRDeliveryOverride); resErr == nil {
				view.EffectivePRPolicy = &resolved
			}
		}
	}
	if run, err := tx.LatestTaskRun(id); err == nil {
		view.LastRunID = run.ID
		view.LastRunStatus = run.Status
		view.LastRunFailureKind = run.FailureKind
		view.LastRunError = run.Error
		view.LastRunStartedAt = run.StartedAt
		view.LastRunFinishedAt = run.FinishedAt
	} else if !errors.Is(err, store.ErrNotFound) {
		return TaskView{}, err
	}
	children, err := tx.TaskChildren(task.ID)
	if err != nil {
		return TaskView{}, err
	}
	scopeTaskIDs := make([]string, 0, 1+len(children))
	scopeTaskIDs = append(scopeTaskIDs, task.ID)
	scopeThreadIDs := []string{}
	threadTask := map[string]string{}
	if task.ThreadID != "" {
		scopeThreadIDs = append(scopeThreadIDs, task.ThreadID)
		threadTask[task.ThreadID] = task.ID
	}
	for _, child := range children {
		if child.Status == "completed" || child.Status == "canceled" {
			continue
		}
		scopeTaskIDs = append(scopeTaskIDs, child.ID)
		if child.ThreadID != "" {
			scopeThreadIDs = append(scopeThreadIDs, child.ThreadID)
			threadTask[child.ThreadID] = child.ID
		}
	}
	questions, err := tx.OpenQuestionsForTasks(scopeTaskIDs)
	if err != nil {
		return TaskView{}, err
	}
	requests, err := tx.PendingPermissionRequestsForTaskScope(scopeTaskIDs, scopeThreadIDs)
	if err != nil {
		return TaskView{}, err
	}
	openByTask := map[string]int{}
	for _, q := range questions {
		openByTask[q.TaskID]++
	}
	pendingByTask := map[string]int{}
	for _, req := range requests {
		if tid := threadTask[req.ThreadID]; tid != "" {
			pendingByTask[tid]++
			continue
		}
		if run, runErr := tx.Run(req.RunID); runErr == nil && run.TaskID != "" {
			pendingByTask[run.TaskID]++
		}
	}
	view.OpenQuestions = openByTask[task.ID]
	view.PendingPermissions = pendingByTask[task.ID]
	if execution, execErr := tx.UnappliedExecutionForTask(task.ID); execErr == nil {
		view.CandidateVerification = &CandidateSummary{
			ExecutionID: execution.ID, State: "unapplied", Path: execution.Path,
			Reason: "候选变更尚未应用；精确验证状态见会话",
		}
	} else if !errors.Is(execErr, store.ErrNotFound) {
		return TaskView{}, execErr
	}
	for _, child := range children {
		if child.Status == "completed" || child.Status == "canceled" {
			continue
		}
		view.ActiveChildren++
		if openByTask[child.ID] > 0 || pendingByTask[child.ID] > 0 {
			view.AttentionChildren++
		}
	}
	return view, nil
}

// ReviseTaskInput fully replaces goal-scoped fields; omitted slices are empty,
// never an implicit deletion of required acceptance criteria.
type ReviseTaskInput struct {
	Goal            string                        `json:"goal"`
	Scope           []string                      `json:"scope"`
	NonGoals        []string                      `json:"non_goals"`
	ConstraintRefs  []string                      `json:"constraint_refs"`
	Acceptance      []domtask.AcceptanceCriterion `json:"acceptance"`
	InputRefs       []string                      `json:"input_refs"`
	AllowedActions  []string                      `json:"allowed_actions"`
	SourceMessageID string                        `json:"source_message_id"`
	AcceptedBy      string                        `json:"accepted_by"`
}

// ReviseTask applies If-Match semantics and advances the evaluation generation.
func (s *Service) ReviseTask(ctx context.Context, id string, expected int, in ReviseTaskInput) (TaskView, error) {
	var view TaskView
	err := s.store.Write(ctx, func(tx *store.Tx) error {
		task, err := tx.Task(id)
		if err != nil {
			return err
		}
		if task.CurrentRevision != expected {
			return errorf("revision_conflict", "task revision changed; reload before revising")
		}
		view, err = s.reviseTaskInTx(tx, task, in)
		return err
	})
	return view, err
}

// reviseTaskInTx is shared by explicit revisions and legacy Thread submissions.
// The caller's surrounding transaction also owns message, Run and inbox writes.
func (s *Service) reviseTaskInTx(tx *store.Tx, task domtask.Task, in ReviseTaskInput) (TaskView, error) {
	if in.AcceptedBy == "" || in.SourceMessageID == "" {
		return TaskView{}, errorf("acceptance_required", "goal revisions require a user source and acceptance basis")
	}
	acceptance, err := normalizeAcceptance(in.Acceptance, in.Goal)
	if err != nil {
		return TaskView{}, err
	}
	next := domtask.TaskRevision{
		TaskID: task.ID, Revision: task.CurrentRevision + 1, Goal: strings.TrimSpace(in.Goal),
		Scope: nonNil(in.Scope), NonGoals: nonNil(in.NonGoals), ConstraintRefs: nonNil(in.ConstraintRefs),
		Acceptance: acceptance, InputRefs: nonNil(in.InputRefs), AllowedActions: nonNil(in.AllowedActions),
		SourceMessageID: in.SourceMessageID, AcceptedBy: in.AcceptedBy,
		AcceptanceEvidence: in.SourceMessageID, CreatedAt: s.now(),
	}
	if next.Goal == "" {
		return TaskView{}, errorf("invalid_request", "goal must not be empty")
	}
	next.Digest = Digest(next)
	if err := tx.InsertTaskRevision(next); err != nil {
		return TaskView{}, err
	}
	expected := task.CurrentRevision
	task.CurrentRevision = next.Revision
	task.EvaluationGeneration++
	task.EvaluationStatus = "incomplete"
	task.Status = "ready"
	task.WaitingReason = ""
	task.UpdatedAt = s.now()
	if err := tx.SaveTask(task, expected); err != nil {
		return TaskView{}, err
	}
	if err := invalidateTrackCurrent(tx, task.ID); err != nil {
		return TaskView{}, err
	}
	return s.taskInTx(tx, task.ID)
}

// RecordCompletionInput is a candidate judgment; host fields are assigned by the service.
type RecordCompletionInput struct {
	EvaluationGeneration int                       `json:"evaluation_generation"`
	InputSnapshotDigest  string                    `json:"input_snapshot_digest"`
	SubjectDigest        string                    `json:"subject_digest"`
	CandidateRefs        []string                  `json:"candidate_refs"`
	Results              []domtask.CriterionResult `json:"results"`
	JudgeMemberID        string                    `json:"judge_member_id"`
	EvidenceProducer     string                    `json:"evidence_producer"`
	Unresolved           []string                  `json:"unresolved"`
	AcceptAction         string                    `json:"accept_action,omitempty"`
}

// ValidateCompletion performs the exact read-only validation of RecordCompletion
// and reports whether the submission will accept (complete) the task.
func (s *Service) ValidateCompletion(ctx context.Context, taskID string, in RecordCompletionInput) (bool, TaskView, error) {
	var view TaskView
	var accepted bool
	err := s.store.Read(ctx, func(tx *store.Tx) error {
		v, rec, err := s.validateCompletionInTx(tx, taskID, in, false, nil)
		if err != nil {
			return err
		}
		view = v
		accepted = rec.Accepted(v.Task, v.Revision)
		return nil
	})
	return accepted, view, err
}

// RecordCompletion records a user, runner, provider or model candidate judgment.
// Host-observed evidence cannot be asserted through this externally reachable path.
func (s *Service) RecordCompletion(ctx context.Context, taskID string, in RecordCompletionInput) (domtask.CompletionRecord, error) {
	return s.recordCompletion(ctx, taskID, in, false, nil)
}

// RecordCompletionWithDelivery records a completion judgment together with
// host-observed auto-apply / auto-commit delivery metadata.
func (s *Service) RecordCompletionWithDelivery(ctx context.Context, taskID string, in RecordCompletionInput, delivery *domtask.CompletionDelivery) (domtask.CompletionRecord, error) {
	return s.recordCompletion(ctx, taskID, in, false, delivery)
}

// RecordHostCompletion is reserved for a host observation made by the execution
// adapter itself, never for a producer label copied from an API or tool payload.
func (s *Service) RecordHostCompletion(ctx context.Context, taskID string, in RecordCompletionInput) (domtask.CompletionRecord, error) {
	if in.EvidenceProducer != "host_observed" {
		return domtask.CompletionRecord{}, errorf("invalid_request", "host completion requires a host observation")
	}
	return s.recordCompletion(ctx, taskID, in, true, nil)
}

func (s *Service) validateCompletionInTx(tx *store.Tx, taskID string, in RecordCompletionInput, allowHost bool, delivery *domtask.CompletionDelivery) (TaskView, domtask.CompletionRecord, error) {
	view, err := s.taskInTx(tx, taskID)
	if err != nil {
		return TaskView{}, domtask.CompletionRecord{}, err
	}
	if in.EvaluationGeneration != view.Task.EvaluationGeneration || in.InputSnapshotDigest != view.Revision.Digest {
		return TaskView{}, domtask.CompletionRecord{}, errorf("evidence_stale", "completion does not match the current task and evaluation generation")
	}
	if !slices.Contains([]string{"host_observed", "runner_reported", "provider_reported", "model_assessed", "human_confirmed"}, in.EvidenceProducer) {
		return TaskView{}, domtask.CompletionRecord{}, errorf("invalid_request", "unknown evidence producer")
	}
	if in.EvidenceProducer == "host_observed" && !allowHost {
		return TaskView{}, domtask.CompletionRecord{}, errorf("invalid_request", "host-observed evidence must be assigned by the host adapter")
	}
	if in.JudgeMemberID == "" {
		return TaskView{}, domtask.CompletionRecord{}, errorf("invalid_request", "completion requires a stable judge identity")
	}
	if in.AcceptAction != "" && !domws.ValidPROnAcceptAction(in.AcceptAction) {
		return TaskView{}, domtask.CompletionRecord{}, errorf("invalid_request", "accept_action must be mark_complete_only or merge_pr")
	}
	effects, err := tx.Effects(taskID)
	if err != nil {
		return TaskView{}, domtask.CompletionRecord{}, err
	}
	for _, effect := range effects {
		if slices.Contains([]string{"executing", "partial", "uncertain"}, effect.Status) {
			return TaskView{}, domtask.CompletionRecord{}, errorf("effect_outcome_uncertain", "pending effect %s prevents current completion", effect.ID)
		}
	}
	validCriteria := map[string]bool{}
	for _, criterion := range view.Revision.Acceptance {
		validCriteria[criterion.CriterionID] = true
	}
	seen := map[string]bool{}
	for _, result := range in.Results {
		if !validCriteria[result.CriterionID] || seen[result.CriterionID] {
			return TaskView{}, domtask.CompletionRecord{}, errorf("invalid_request", "completion contains an unknown or duplicate criterion")
		}
		seen[result.CriterionID] = true
		if !slices.Contains([]string{"passed", "failed", "not_run", "inconclusive", "not_applicable"}, result.Result) {
			return TaskView{}, domtask.CompletionRecord{}, errorf("invalid_request", "invalid criterion result")
		}
		if result.Result == "passed" && len(result.Evidence) == 0 {
			return TaskView{}, domtask.CompletionRecord{}, errorf("invalid_request", "a passed criterion requires exact evidence references")
		}
	}
	if !allowHost {
		digest, err := externalSubjectDigest(tx, view, in)
		if err != nil {
			return TaskView{}, domtask.CompletionRecord{}, err
		}
		in.SubjectDigest = digest
	}
	record := domtask.CompletionRecord{
		ID: domid.NewID(), TaskID: taskID, TaskRevision: view.Task.CurrentRevision,
		EvaluationGeneration: in.EvaluationGeneration, InputSnapshotDigest: in.InputSnapshotDigest,
		SubjectDigest: in.SubjectDigest, CandidateRefs: nonNil(in.CandidateRefs), Results: nonNil(in.Results),
		JudgeMemberID: in.JudgeMemberID, EvidenceProducer: in.EvidenceProducer,
		Validity: "current", Unresolved: nonNil(in.Unresolved), CreatedAt: s.now(),
		AutoDelivery: delivery,
	}
	if record.Accepted(view.Task, view.Revision) && (record.SubjectDigest == "" || len(record.CandidateRefs) == 0) {
		return TaskView{}, domtask.CompletionRecord{}, errorf("invalid_request", "accepted completion requires an exact candidate and subject digest")
	}
	return view, record, nil
}

// recordCompletion validates exact versions and pending effects before projecting
// task completion. Run success alone never calls this method.
func (s *Service) recordCompletion(ctx context.Context, taskID string, in RecordCompletionInput, allowHost bool, delivery *domtask.CompletionDelivery) (domtask.CompletionRecord, error) {
	var record domtask.CompletionRecord
	var failSignal *struct {
		wsID, threadID, taskID, summary, note string
	}
	err := s.store.Write(ctx, func(tx *store.Tx) error {
		view, validated, err := s.validateCompletionInTx(tx, taskID, in, allowHost, delivery)
		if err != nil {
			return err
		}
		record = validated
		if err := tx.InsertCompletion(record); err != nil {
			return err
		}
		task := view.Task
		if record.Accepted(task, view.Revision) {
			task.Status = "completed"
			task.EvaluationStatus = "current"
		} else {
			task.Status = "ready"
			task.EvaluationStatus = "incomplete"
		}
		task.UpdatedAt = s.now()
		if err := tx.SaveTask(task, view.Task.CurrentRevision); err != nil {
			return err
		}
		if task.Status == "completed" {
			if task.ParentID != "" {
				if _, err := s.onChildTaskSettledInTx(tx, task.ID, "completed:"+record.ID); err != nil {
					return err
				}
			}
			label := strings.TrimSpace(task.Title)
			if label == "" {
				label = strings.TrimSpace(view.Revision.Goal)
			}
			if err := tx.SaveNotification(domconv.Notification{
				ID:          domid.NewID(),
				Kind:        "gem",
				Title:       "任务验收已通过",
				Detail:      label,
				Source:      "任务",
				WorkspaceID: task.WorkspaceID,
				ThreadID:    task.ThreadID,
				TaskID:      task.ID,
				ActionLabel: "查看任务",
				Read:        false,
				CreatedAt:   task.UpdatedAt,
			}); err != nil {
				return err
			}
		}
		if in.EvidenceProducer == "human_confirmed" && !record.Accepted(task, view.Revision) {
			hasFailed := false
			var failedNotes []string
			for _, res := range in.Results {
				if res.Result == "failed" {
					hasFailed = true
					for _, note := range res.Limitations {
						if trimmed := strings.TrimSpace(note); trimmed != "" {
							failedNotes = append(failedNotes, trimmed)
						}
					}
				}
			}
			if hasFailed {
				label := strings.TrimSpace(task.Title)
				if label == "" {
					label = strings.TrimSpace(view.Revision.Goal)
				}
				summary := "任务验收未通过"
				if label != "" {
					summary += "：" + label
				}
				if s.OnAcceptanceFailed != nil {
					failSignal = &struct {
						wsID, threadID, taskID, summary, note string
					}{
						wsID: task.WorkspaceID, threadID: task.ThreadID, taskID: task.ID,
						summary: summary, note: strings.Join(failedNotes, "; "),
					}
				} else if enabled, err := tx.WorkspaceReflectionEnabled(task.WorkspaceID); err == nil && enabled {
					dedupe := Digest([]any{"user_correction", "task", task.ID, view.Task.CurrentRevision})
					_, _, _ = tx.EnqueueReflectionJob(task.WorkspaceID, dommem.TriggerUserCorrection, dedupe, dommem.ReflectionPayload{
						WorkspaceID:    task.WorkspaceID,
						ThreadID:       task.ThreadID,
						TaskID:         task.ID,
						TaskRevision:   view.Task.CurrentRevision,
						Summary:        summary,
						CorrectionNote: strings.Join(failedNotes, "; "),
						EvidenceRefs:   []string{"task:" + task.ID + "@r" + strconv.Itoa(view.Task.CurrentRevision)},
						ExpectedKind:   "preference",
					})
				}
			}
		}
		return nil
	})
	if err == nil && failSignal != nil && s.OnAcceptanceFailed != nil {
		s.OnAcceptanceFailed(context.WithoutCancel(ctx), failSignal.wsID, failSignal.threadID, failSignal.taskID, failSignal.summary, failSignal.note)
	}
	return record, err
}

// TaskAction applies control epochs to the selected task's owned descendants only.
func (s *Service) TaskAction(ctx context.Context, id, action, requestID string) (domtask.Task, error) {
	task, _, err := s.TaskActionWithReplay(ctx, id, action, requestID)
	return task, err
}

// TaskActionWithReplay distinguishes a committed control action from its replay,
// allowing the HTTP layer to avoid canceling newer work during request retries.
func (s *Service) TaskActionWithReplay(ctx context.Context, id, action, requestID string) (domtask.Task, bool, error) {
	if requestID == "" {
		return domtask.Task{}, false, errorf("invalid_request", "a stable request id is required")
	}
	if !slices.Contains([]string{"start", "pause", "resume", "cancel"}, action) {
		return domtask.Task{}, false, errorf("invalid_request", "unknown task action")
	}
	requestDigest := Digest(struct {
		TaskID string `json:"task_id"`
		Action string `json:"action"`
	}{TaskID: id, Action: action})
	var result domtask.Task
	replayed := false
	err := s.store.Write(ctx, func(tx *store.Tx) error {
		if previous, err := tx.TaskAction(id, requestID); err == nil {
			if previous.RequestDigest != requestDigest {
				return errorf("conflict", "the same action request id was reused for a different action")
			}
			result = previous.Task
			replayed = true
			return nil
		} else if !errors.Is(err, store.ErrNotFound) {
			return err
		}
		task, err := tx.Task(id)
		if err != nil {
			return err
		}
		tasks, err := tx.Tasks(task.WorkspaceID)
		if err != nil {
			return err
		}
		owned := map[string]bool{task.ID: true}
		for changed := true; changed; {
			changed = false
			for _, candidate := range tasks {
				if owned[candidate.ParentID] && !owned[candidate.ID] {
					owned[candidate.ID] = true
					changed = true
				}
			}
		}
		for _, candidate := range tasks {
			if !owned[candidate.ID] {
				continue
			}
			next := candidate
			switch action {
			case "pause":
				if candidate.Status != "completed" && candidate.Status != "canceled" {
					next.Status = "paused"
				}
			case "cancel":
				if candidate.Status != "completed" {
					next.Status = "canceled"
				}
			case "resume":
				if candidate.Status == "paused" {
					next.Status = "ready"
				}
			case "start":
				if candidate.ID == id && candidate.Status == "ready" {
					next.Status = "active"
				}
			}
			if action == "pause" || action == "cancel" {
				next.RootControlEpoch++
			}
			if next.Status != candidate.Status && !domtask.CanTransitionTask(candidate.Status, next.Status) {
				return errorf("conflict", "invalid task transition from %s to %s", candidate.Status, next.Status)
			}
			next.UpdatedAt = s.now()
			if err := tx.SaveTask(next, candidate.CurrentRevision); err != nil {
				return err
			}
			if candidate.ID == id {
				result = next
			}
		}
		if err := tx.InsertTaskAction(domtask.TaskActionReceipt{TaskID: id, RequestID: requestID, Action: action, RequestDigest: requestDigest, Task: result, CreatedAt: s.now()}); err != nil {
			return err
		}
		if action == "cancel" {
			for _, candidate := range tasks {
				if owned[candidate.ID] && candidate.ParentID != "" && !owned[candidate.ParentID] && candidate.Status != "completed" {
					if _, err := s.onChildTaskSettledInTx(tx, candidate.ID, "task_canceled:"+requestID); err != nil {
						return err
					}
				}
			}
		}
		return nil
	})
	return result, replayed, err
}

// AdjustBudget changes only the stable account, never started Run usage. Queued
// reservations are released and deterministically reassigned under the new cap.
func (s *Service) AdjustBudget(ctx context.Context, taskID string, expected int, policy domtask.BudgetPolicy) (domtask.BudgetAccount, error) {
	var account domtask.BudgetAccount
	err := s.store.Write(ctx, func(tx *store.Tx) error {
		task, err := tx.Task(taskID)
		if err != nil {
			return err
		}
		account, err = tx.BudgetAccount(task.BudgetAccountID)
		if err != nil {
			return err
		}
		if account.Revision != expected {
			return errorf("revision_conflict", "budget account changed; reload before adjusting")
		}
		policy.PolicyVersion = domtask.BudgetPolicyVersion
		if err := domtask.ValidateBudgetPolicy(policy); err != nil {
			return err
		}
		tasks, err := tx.Tasks(task.WorkspaceID)
		if err != nil {
			return err
		}
		byID := map[string]domtask.Task{}
		for _, candidate := range tasks {
			byID[candidate.ID] = candidate
		}
		runs, err := tx.WorkspaceRuns(task.WorkspaceID)
		if err != nil {
			return err
		}
		type queuedReservation struct {
			run  domexec.Run
			task domtask.Task
		}
		queued := []queuedReservation{}
		for _, run := range runs {
			owner, ok := byID[run.TaskID]
			if run.Status == "queued" && run.AutomaticContinuation && !run.BudgetStarted && ok && owner.BudgetAccountID == account.ID {
				queued = append(queued, queuedReservation{run: run, task: owner})
			}
		}
		slices.SortFunc(queued, func(a, b queuedReservation) int {
			if a.task.Priority != b.task.Priority {
				return b.task.Priority - a.task.Priority
			}
			if order := strings.Compare(a.run.CreatedAt, b.run.CreatedAt); order != 0 {
				return order
			}
			return strings.Compare(a.run.ID, b.run.ID)
		})
		released := 0
		for i := range queued {
			if !queued[i].run.BudgetReserved {
				continue
			}
			queued[i].run.BudgetReserved = false
			queued[i].run.ReservationReleaseReason = "reservation_released_due_to_policy"
			if err := tx.SaveRun(queued[i].run); err != nil {
				return err
			}
			if err := tx.AppendEvent(queued[i].run.ID, "", "", "reservation_released_due_to_policy", map[string]any{"budget_account_id": account.ID, "policy_revision": expected + 1}); err != nil {
				return err
			}
			released++
		}
		account.ReservedRuns = max(0, account.ReservedRuns-released)
		account.Policy = policy
		account.Sources = domtask.BudgetSources{
			ReworkRounds:       "task",
			MaxHandoffs:        "task",
			AutoContinuations:  "task",
			ParallelBranches:   "task",
			WriterBranches:     "task",
			FixRounds:          "task",
			NoProgressFailures: "task",
		}
		account.Revision++
		account.UpdatedAt = s.now()
		if err := tx.SaveBudgetAccount(account, expected); err != nil {
			return err
		}
		for _, candidate := range tasks {
			if candidate.BudgetAccountID != account.ID || candidate.Status != "waiting" {
				continue
			}
			issueID := ""
			for _, run := range runs {
				if run.TaskID == candidate.ID && run.BudgetIssueID != "" {
					issueID = run.BudgetIssueID
				}
			}
			allowed := false
			switch candidate.WaitingReason {
			case "fix_limit":
				allowed = policy.FixRounds == 0 || (issueID != "" && account.FixRoundsByIssue[issueID] < policy.FixRounds)
			case "no_progress":
				allowed = policy.NoProgressFailures == 0 || (issueID != "" && account.NoProgressByBranch[issueID] < policy.NoProgressFailures)
			}
			if !allowed {
				continue
			}
			candidate.Status = "ready"
			candidate.WaitingReason = ""
			candidate.UpdatedAt = s.now()
			if err := tx.SaveTask(candidate, candidate.CurrentRevision); err != nil {
				return err
			}
		}
		for _, item := range queued {
			currentTask, err := tx.Task(item.task.ID)
			if err != nil {
				return err
			}
			if currentTask.Status == "paused" || currentTask.Status == "canceled" {
				continue
			}
			if account.HasContinuationCapacity() {
				if err := tx.ReserveTaskRun(&item.run); err != nil {
					return err
				}
				if err := tx.SaveRun(item.run); err != nil {
					return err
				}
				account, err = tx.BudgetAccount(account.ID)
				if err != nil {
					return err
				}
				if currentTask.Status == "waiting" && currentTask.WaitingReason == "budget" {
					currentTask.Status = "ready"
					currentTask.WaitingReason = ""
					currentTask.UpdatedAt = s.now()
					if err := tx.SaveTask(currentTask, currentTask.CurrentRevision); err != nil {
						return err
					}
				}
			} else if currentTask.Status != "active" && currentTask.Status != "completed" {
				currentTask.Status = "waiting"
				currentTask.WaitingReason = "budget"
				currentTask.UpdatedAt = s.now()
				if err := tx.SaveTask(currentTask, currentTask.CurrentRevision); err != nil {
					return err
				}
			}
		}
		if account.HasContinuationCapacity() {
			for _, candidate := range tasks {
				if candidate.BudgetAccountID != account.ID || candidate.Status != "waiting" || candidate.WaitingReason != "budget" {
					continue
				}
				candidate.Status = "ready"
				candidate.WaitingReason = ""
				candidate.UpdatedAt = s.now()
				if err := tx.SaveTask(candidate, candidate.CurrentRevision); err != nil {
					return err
				}
			}
		}
		return nil
	})
	return account, err
}

// ReserveRun reserves one automatic continuation at dispatch. The first
// user-initiated root Run is free; idempotent replay must reuse its original Run.
func (s *Service) ReserveRun(ctx context.Context, taskID string, automatic bool) (domtask.BudgetAccount, error) {
	var account domtask.BudgetAccount
	exhausted := false
	err := s.store.Write(ctx, func(tx *store.Tx) error {
		task, err := tx.Task(taskID)
		if err != nil {
			return err
		}
		if task.Status == "paused" || task.Status == "canceled" {
			return errorf("authority_revoked", "task control state prevents dispatch")
		}
		account, err = tx.BudgetAccount(task.BudgetAccountID)
		if err != nil {
			return err
		}
		if automatic && !account.HasContinuationCapacity() {
			exhausted = true
			if task.Status != "waiting" || task.WaitingReason != "budget" {
				task.Status = "waiting"
				task.WaitingReason = "budget"
				task.UpdatedAt = s.now()
				return tx.SaveTask(task, task.CurrentRevision)
			}
			return nil
		}
		if automatic {
			account.ReservedRuns++
			account.Revision++
			account.UpdatedAt = s.now()
			return tx.SaveBudgetAccount(account, account.Revision-1)
		}
		return nil
	})
	if err == nil && exhausted {
		err = errorf("budget_exhausted", "automatic continuation budget is exhausted")
	}
	return account, err
}

// TaskBoard returns durable work from every workspace for the global todo view.
//
// Everything below is assembled from one read transaction with a constant
// number of queries: workspaces, members, tasks, latest revisions, ledgers,
// completions, latest runs, open questions, pending permission requests and
// unapplied candidates. No task issues its own per-row query.
func (s *Service) TaskBoard(ctx context.Context) (TaskBoard, error) {
	out := TaskBoard{Tasks: []TaskView{}, Workspaces: map[string]string{}, Members: map[string]string{}, MemberProfiles: map[string]TaskBoardMember{}}
	err := s.store.Read(ctx, func(tx *store.Tx) error {
		workspaces, err := tx.Workspaces()
		if err != nil {
			return err
		}
		names, members, profiles, err := batchWorkspaceMetadata(tx, workspaces)
		if err != nil {
			return err
		}
		out.Workspaces, out.Members, out.MemberProfiles = names, members, profiles
		views, questions, err := batchTaskViews(tx)
		if err != nil {
			return err
		}
		out.Tasks = views
		out.NeedsAttention = questions
		return nil
	})
	return out, err
}

// batchWorkspaceMetadata resolves workspace names and member identities in
// two queries instead of one per workspace. The profile map carries the same
// display name, avatar and executor that Settings → Members renders.
func batchWorkspaceMetadata(tx *store.Tx, workspaces []domws.Workspace) (map[string]string, map[string]string, map[string]TaskBoardMember, error) {
	names := make(map[string]string, len(workspaces))
	for _, ws := range workspaces {
		names[ws.ID] = ws.Name
	}
	all, err := tx.AllAgents()
	if err != nil {
		return nil, nil, nil, err
	}
	members := make(map[string]string, len(all))
	profiles := make(map[string]TaskBoardMember, len(all))
	for _, member := range all {
		members[member.ID] = member.DisplayName
		profiles[member.ID] = TaskBoardMember{
			DisplayName: member.DisplayName,
			Avatar:      member.Avatar,
			Executor:    member.Executor,
		}
	}
	return names, members, profiles, nil
}

// batchTaskViews builds every TaskView from bulk reads. Callers may reuse it in
// any read transaction; it never calls a per-task reader.
func batchTaskViews(tx *store.Tx) ([]TaskView, []domtask.Question, error) {
	tasks, err := tx.AllTasks()
	if err != nil {
		return nil, nil, err
	}
	revisions, err := tx.AllTaskRevisions()
	if err != nil {
		return nil, nil, err
	}
	ledgers, err := tx.AllBudgetAccounts()
	if err != nil {
		return nil, nil, err
	}
	completions, err := tx.AllCompletions()
	if err != nil {
		return nil, nil, err
	}
	runs, err := tx.LatestTaskRuns()
	if err != nil {
		return nil, nil, err
	}
	questions, err := tx.OpenQuestions()
	if err != nil {
		return nil, nil, err
	}
	requests, err := tx.PendingPermissionRequests()
	if err != nil {
		return nil, nil, err
	}
	executions, err := tx.UnappliedExecutions()
	if err != nil {
		return nil, nil, err
	}
	workspaces, err := tx.Workspaces()
	if err != nil {
		return nil, nil, err
	}
	settings, err := tx.Settings()
	if err != nil {
		return nil, nil, err
	}
	return assembleTaskViews(tasks, revisions, ledgers, completions, runs, questions, requests, executions, workspaces, settings)
}

func nonNilCompletion(values []domtask.CompletionRecord) []domtask.CompletionRecord {
	if values == nil {
		return []domtask.CompletionRecord{}
	}
	return values
}

func batchTaskViewsForWorkspace(tx *store.Tx, workspaceID string) ([]TaskView, []domtask.Question, error) {
	tasks, err := tx.Tasks(workspaceID)
	if err != nil {
		return nil, nil, err
	}
	revisions, err := tx.WorkspaceTaskRevisions(workspaceID)
	if err != nil {
		return nil, nil, err
	}
	ledgers, err := tx.WorkspaceBudgetAccounts(workspaceID)
	if err != nil {
		return nil, nil, err
	}
	completions, err := tx.WorkspaceCompletions(workspaceID)
	if err != nil {
		return nil, nil, err
	}
	runs, err := tx.WorkspaceLatestTaskRuns(workspaceID)
	if err != nil {
		return nil, nil, err
	}
	questions, err := tx.WorkspaceOpenQuestions(workspaceID)
	if err != nil {
		return nil, nil, err
	}
	requests, err := tx.WorkspacePendingPermissionRequests(workspaceID)
	if err != nil {
		return nil, nil, err
	}
	executions, err := tx.WorkspaceUnappliedExecutions(workspaceID)
	if err != nil {
		return nil, nil, err
	}
	ws, err := tx.Workspace(workspaceID)
	if err != nil {
		return nil, nil, err
	}
	settings, err := tx.Settings()
	if err != nil {
		return nil, nil, err
	}
	return assembleTaskViews(tasks, revisions, ledgers, completions, runs, questions, requests, executions, []domws.Workspace{ws}, settings)
}

func assembleTaskViews(
	tasks []domtask.Task,
	revisions []domtask.TaskRevision,
	ledgers []domtask.BudgetAccount,
	completions []domtask.CompletionRecord,
	runs []domexec.Run,
	questions []domtask.Question,
	requests []domperm.ToolPermissionRequest,
	executions []domexec.WorkspaceExecution,
	workspaces []domws.Workspace,
	settings domws.Settings,
) ([]TaskView, []domtask.Question, error) {
	globalPRPolicy := settings.EffectivePRDeliveryPolicy()
	workspaceByID := map[string]domws.Workspace{}
	for _, ws := range workspaces {
		workspaceByID[ws.ID] = ws
	}
	currentRevision := map[string]domtask.TaskRevision{}
	for _, revision := range revisions {
		if previous, ok := currentRevision[revision.TaskID]; !ok || revision.Revision > previous.Revision {
			currentRevision[revision.TaskID] = revision
		}
	}
	ledgerByID := map[string]domtask.BudgetAccount{}
	for _, ledger := range ledgers {
		ledgerByID[ledger.ID] = ledger
	}
	completionByTask := map[string][]domtask.CompletionRecord{}
	for _, completion := range completions {
		completionByTask[completion.TaskID] = append(completionByTask[completion.TaskID], completion)
	}
	runByTask := map[string]domexec.Run{}
	runByID := map[string]domexec.Run{}
	for _, run := range runs {
		runByTask[run.TaskID] = run
		runByID[run.ID] = run
	}
	openQuestions := map[string]int{}
	threadTasks := map[string]string{}
	for _, task := range tasks {
		if task.ThreadID != "" {
			threadTasks[task.ThreadID] = task.ID
		}
	}
	for _, question := range questions {
		openQuestions[question.TaskID]++
	}
	pendingByTask := map[string]int{}
	for _, request := range requests {
		if taskID := runByID[request.RunID].TaskID; taskID != "" {
			pendingByTask[taskID]++
			continue
		}
		if taskID := threadTasks[request.ThreadID]; taskID != "" {
			pendingByTask[taskID]++
		}
	}
	executionByTask := map[string]domexec.WorkspaceExecution{}
	executionByScope := map[string]domexec.WorkspaceExecution{}
	for _, execution := range executions {
		if execution.TaskID != "" {
			executionByTask[execution.TaskID] = execution
		}
		if execution.ContinuityScopeID != "" {
			executionByScope[execution.ContinuityScopeID] = execution
		}
	}
	children := map[string][]domtask.Task{}
	for _, task := range tasks {
		if task.ParentID != "" {
			children[task.ParentID] = append(children[task.ParentID], task)
		}
	}
	views := make([]TaskView, 0, len(tasks))
	for _, task := range tasks {
		revision, ok := currentRevision[task.ID]
		if !ok {
			return nil, nil, fmt.Errorf("task %s has no accepted revision", task.ID)
		}
		ledger, ok := ledgerByID[task.BudgetAccountID]
		if !ok {
			return nil, nil, fmt.Errorf("task %s has no budget ledger", task.ID)
		}
		view := TaskView{
			Task: task, Revision: revision, Budget: ledger,
			Completions:        nonNilCompletion(completionByTask[task.ID]),
			PendingPermissions: pendingByTask[task.ID],
			OpenQuestions:      openQuestions[task.ID],
		}
		if ws, ok := workspaceByID[task.WorkspaceID]; ok && ws.DeliveryFor(task).PRModeConfigured() {
			view.PRMode = true
			if resolved, resErr := domws.ResolvePRDeliveryPolicy(globalPRPolicy, ws.DeliveryFor(task).PRDeliveryOverride); resErr == nil {
				view.EffectivePRPolicy = &resolved
			}
		}
		if run, ok := runByTask[task.ID]; ok {
			view.LastRunID = run.ID
			view.LastRunStatus = run.Status
			view.LastRunFailureKind = run.FailureKind
			view.LastRunError = run.Error
			view.LastRunStartedAt = run.StartedAt
			view.LastRunFinishedAt = run.FinishedAt
		}
		execution, hasExecution := executionByTask[task.ID]
		if !hasExecution && task.ContinuityScopeID != "" {
			execution, hasExecution = executionByScope[task.ContinuityScopeID]
		}
		if hasExecution {
			view.CandidateVerification = &CandidateSummary{
				ExecutionID: execution.ID, State: "unapplied", Path: execution.Path,
				Reason: "候选变更尚未应用；精确验证状态见会话",
			}
		}
		for _, child := range children[task.ID] {
			if child.Status == "completed" || child.Status == "canceled" {
				continue
			}
			view.ActiveChildren++
			if openQuestions[child.ID] > 0 || pendingByTask[child.ID] > 0 {
				view.AttentionChildren++
			}
		}
		views = append(views, view)
	}
	return views, questions, nil
}

func (s *Service) ProjectOverview(ctx context.Context, workspaceID string) (Overview, error) {
	var out Overview
	err := s.store.Read(ctx, func(tx *store.Tx) error {
		ws, err := tx.Workspace(workspaceID)
		if err != nil {
			return err
		}
		views, questions, err := batchTaskViewsForWorkspace(tx, workspaceID)
		if err != nil {
			return err
		}
		out = Overview{Workspace: ws, Tasks: views, NeedsAttention: questions}
		return nil
	})
	return out, err
}

// AddDependency rejects self-links and cycles before committing an exact edge.
func (s *Service) AddDependency(ctx context.Context, in domtask.TaskDependency) (domtask.TaskDependency, error) {
	if in.Mode != "pinned" && in.Mode != "track_current" {
		return in, errorf("invalid_request", "dependency mode must be pinned or track_current")
	}
	if in.ProducerTaskID == in.ConsumerTaskID {
		return in, errorf("dependency_cycle", "a task cannot depend on itself")
	}
	err := s.store.Write(ctx, func(tx *store.Tx) error {
		consumer, err := tx.Task(in.ConsumerTaskID)
		if err != nil {
			return err
		}
		producer, err := tx.Task(in.ProducerTaskID)
		if err != nil || producer.WorkspaceID != consumer.WorkspaceID {
			return errorf("not_found", "producer task is outside the consumer workspace")
		}
		all, err := tx.Dependencies(consumer.WorkspaceID)
		if err != nil {
			return err
		}
		graph := map[string][]string{}
		for _, edge := range all {
			graph[edge.ConsumerTaskID] = append(graph[edge.ConsumerTaskID], edge.ProducerTaskID)
		}
		graph[consumer.ID] = append(graph[consumer.ID], producer.ID)
		seen, visiting := map[string]bool{}, map[string]bool{}
		var visit func(string) bool
		visit = func(id string) bool {
			if visiting[id] {
				return true
			}
			if seen[id] {
				return false
			}
			visiting[id] = true
			for _, parent := range graph[id] {
				if visit(parent) {
					return true
				}
			}
			visiting[id] = false
			seen[id] = true
			return false
		}
		if visit(consumer.ID) {
			return errorf("dependency_cycle", "dependency would create a cycle")
		}
		in.ID = domid.NewID()
		in.Valid = true
		in.CreatedAt = s.now()
		return tx.SaveDependency(in)
	})
	return in, err
}

func normalizeAcceptance(values []domtask.AcceptanceCriterion, goal string) ([]domtask.AcceptanceCriterion, error) {
	if len(values) == 0 {
		values = []domtask.AcceptanceCriterion{{
			CriterionID: "outcome", Statement: strings.TrimSpace(goal), Required: true,
			Kind: "outcome", EvidenceRequirements: []string{"exact_candidate", "current_inputs"},
			EvaluationPolicy: "all_required",
		}}
	}
	seen := map[string]bool{}
	for i := range values {
		values[i].CriterionID = strings.TrimSpace(values[i].CriterionID)
		values[i].Statement = strings.TrimSpace(values[i].Statement)
		if values[i].CriterionID == "" || values[i].Statement == "" || seen[values[i].CriterionID] {
			return nil, errorf("invalid_request", "acceptance criteria require unique ids and statements")
		}
		seen[values[i].CriterionID] = true
		values[i].EvidenceRequirements = nonNil(values[i].EvidenceRequirements)
	}
	return values, nil
}

func globalBudgetSources() domtask.BudgetSources {
	return domtask.BudgetSources{
		ReworkRounds:       "global",
		MaxHandoffs:        "global",
		AutoContinuations:  "global",
		ParallelBranches:   "global",
		WriterBranches:     "global",
		FixRounds:          "global",
		NoProgressFailures: "global",
	}
}

func invalidateTrackCurrent(tx *store.Tx, producerTaskID string) error {
	task, err := tx.Task(producerTaskID)
	if err != nil {
		return err
	}
	dependencies, err := tx.Dependencies(task.WorkspaceID)
	if err != nil {
		return err
	}
	for _, dependency := range dependencies {
		if dependency.ProducerTaskID != producerTaskID || dependency.Mode != "track_current" || !dependency.Valid {
			continue
		}
		dependency.Valid = false
		if err := tx.SaveDependencyValidity(dependency); err != nil {
			return err
		}
		consumer, err := tx.Task(dependency.ConsumerTaskID)
		if err != nil {
			return err
		}
		consumer.EvaluationGeneration++
		consumer.EvaluationStatus = "needs_revalidation"
		if consumer.Status == "completed" {
			consumer.Status = "ready"
		}
		consumer.UpdatedAt = domid.Now()
		if err := tx.SaveTask(consumer, consumer.CurrentRevision); err != nil {
			return err
		}
	}
	return nil
}

func nonNil[T any](values []T) []T {
	if values == nil {
		return []T{}
	}
	return slices.Clone(values)
}
