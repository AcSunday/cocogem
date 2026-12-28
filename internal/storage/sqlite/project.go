package sqlite

import (
	"fmt"
	"strings"

	"github.com/AcSunday/cocogem/internal/domain/execution"
	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/domain/permission"
	"github.com/AcSunday/cocogem/internal/domain/task"
)

// ResolveContinuityScope returns the immutable continuity scope identifier for
// a thread or task. A thread created first owns the scope and any task promoted
// from it inherits the exact same scope; a threadless task owns its scope until
// its first thread inherits it.
func (t *Tx) ResolveContinuityScope(threadID, taskID string) string {
	var scope string
	if threadID != "" {
		if err := t.tx.QueryRowContext(t.ctx, "SELECT continuity_scope_id FROM threads WHERE id=?", threadID).Scan(&scope); err == nil && scope != "" {
			return scope
		}
	}
	if taskID != "" {
		if err := t.tx.QueryRowContext(t.ctx, "SELECT continuity_scope_id FROM tasks WHERE id=?", taskID).Scan(&scope); err == nil && scope != "" {
			return scope
		}
		return taskID
	}
	return threadID
}

// InsertTask creates the durable identity; revisions and budget commit together.
func (t *Tx) InsertTask(v task.Task) error {
	if v.ContinuityScopeID == "" {
		if v.ThreadID != "" {
			var existing string
			if err := t.tx.QueryRowContext(t.ctx, "SELECT continuity_scope_id FROM threads WHERE id=?", v.ThreadID).Scan(&existing); err == nil && existing != "" {
				v.ContinuityScopeID = existing
			}
		}
		if v.ContinuityScopeID == "" {
			v.ContinuityScopeID = id.NewID()
		}
	}
	return t.exec(`INSERT INTO tasks(id,workspace_id,parent_id,thread_id,continuity_scope_id,title,waiting_reason,evaluation_generation,current_revision,root_task_id,budget_account_id,status,updated_at,body)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		v.ID, v.WorkspaceID, nullable(v.ParentID), nullable(v.ThreadID), v.ContinuityScopeID, v.Title, v.WaitingReason, v.EvaluationGeneration,
		v.CurrentRevision, v.RootTaskID, v.BudgetAccountID, v.Status, v.UpdatedAt, body(v))
}

// SaveTask advances mutable projections with CAS on the task revision.
func (t *Tx) SaveTask(v task.Task, expectedRevision int) error {
	if v.ResourceWait != nil && (v.Status != "waiting" || v.WaitingReason != v.ResourceWait.Reason) {
		v.ResourceWait = nil
	}
	if v.ContinuityScopeID == "" {
		var existing string
		if err := t.tx.QueryRowContext(t.ctx, "SELECT continuity_scope_id FROM tasks WHERE id=?", v.ID).Scan(&existing); err == nil && existing != "" {
			v.ContinuityScopeID = existing
		} else {
			v.ContinuityScopeID = t.ResolveContinuityScope(v.ThreadID, v.ID)
		}
	}
	result, err := t.tx.ExecContext(t.ctx, `UPDATE tasks
		SET parent_id=?,thread_id=?,continuity_scope_id=?,title=?,waiting_reason=?,evaluation_generation=?,current_revision=?,status=?,updated_at=?,body=?
		WHERE id=? AND current_revision=?`,
		nullable(v.ParentID), nullable(v.ThreadID), v.ContinuityScopeID, v.Title, v.WaitingReason, v.EvaluationGeneration,
		v.CurrentRevision, v.Status, v.UpdatedAt, body(v), v.ID, expectedRevision)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return id.ErrConflict
	}
	return nil
}

// Task reads the current task projection.
func (t *Tx) Task(taskID string) (task.Task, error) {
	return get[task.Task](t, "SELECT body FROM tasks WHERE id=?", taskID)
}

// Tasks lists root and child tasks for project navigation.
func (t *Tx) Tasks(workspaceID string) ([]task.Task, error) {
	return list[task.Task](t, "SELECT body FROM tasks WHERE workspace_id=? ORDER BY updated_at DESC,id", workspaceID)
}

// TaskChildren lists direct child tasks of parentID using the task_children index.
func (t *Tx) TaskChildren(parentID string) ([]task.Task, error) {
	return list[task.Task](t, "SELECT body FROM tasks WHERE parent_id=? ORDER BY updated_at DESC,id", parentID)
}

// TaskFamily reads the whole objective in one query, never unrelated work.
func (t *Tx) TaskFamily(rootID string) ([]task.Task, error) {
	return list[task.Task](t, "SELECT body FROM tasks WHERE root_task_id=? ORDER BY id", rootID)
}

// AllTasks returns the global task board across workspaces.
func (t *Tx) AllTasks() ([]task.Task, error) {
	return list[task.Task](t, "SELECT body FROM tasks ORDER BY updated_at DESC,id")
}

// LatestTaskRun exposes the most recent execution status for a single task.
func (t *Tx) LatestTaskRun(taskID string) (execution.Run, error) {
	return get[execution.Run](t, "SELECT body FROM runs WHERE task_id=? ORDER BY created_at DESC,id DESC LIMIT 1", taskID)
}

// InsertTaskRevision persists an immutable accepted goal version.
func (t *Tx) InsertTaskRevision(v task.TaskRevision) error {
	return t.exec("INSERT INTO task_revisions(task_id,revision,body) VALUES(?,?,?)", v.TaskID, v.Revision, body(v))
}

// TaskRevision reads an exact goal version.
func (t *Tx) TaskRevision(taskID string, revision int) (task.TaskRevision, error) {
	return get[task.TaskRevision](t, "SELECT body FROM task_revisions WHERE task_id=? AND revision=?", taskID, revision)
}

// TaskRevisions returns every historical goal, newest first.
func (t *Tx) TaskRevisions(taskID string) ([]task.TaskRevision, error) {
	return list[task.TaskRevision](t, "SELECT body FROM task_revisions WHERE task_id=? ORDER BY revision DESC", taskID)
}

// InsertBudgetAccount creates the one stable root ledger.
func (t *Tx) InsertBudgetAccount(v task.BudgetAccount) error {
	return t.exec("INSERT INTO budget_accounts(id,root_task_id,revision,body) VALUES(?,?,?,?)", v.ID, v.RootTaskID, v.Revision, body(v))
}

// BudgetAccount reads a root ledger and normalizes legacy v1 policy snapshots.
func (t *Tx) BudgetAccount(accountID string) (task.BudgetAccount, error) {
	account, err := get[task.BudgetAccount](t, "SELECT body FROM budget_accounts WHERE id=?", accountID)
	if err != nil {
		return account, err
	}
	account.Policy = task.NormalizeBudgetPolicy(account.Policy)
	return account, nil
}

// SaveBudgetAccount updates usage or policy with an explicit revision CAS.
func (t *Tx) SaveBudgetAccount(v task.BudgetAccount, expectedRevision int) error {
	result, err := t.tx.ExecContext(t.ctx, "UPDATE budget_accounts SET revision=?,body=? WHERE id=? AND revision=?", v.Revision, body(v), v.ID, expectedRevision)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return id.ErrConflict
	}
	return nil
}

// InsertCompletion appends an immutable completion judgment.
func (t *Tx) InsertCompletion(v task.CompletionRecord) error {
	return t.exec("INSERT INTO completion_records(id,task_id,task_revision,evaluation_generation,body) VALUES(?,?,?,?,?)", v.ID, v.TaskID, v.TaskRevision, v.EvaluationGeneration, body(v))
}

// Completions returns current and historical acceptance evidence.
func (t *Tx) Completions(taskID string) ([]task.CompletionRecord, error) {
	return list[task.CompletionRecord](t, "SELECT body FROM completion_records WHERE task_id=? ORDER BY rowid", taskID)
}

// TaskJudgment carries the current basis for checking a stored completion.
type TaskJudgment struct {
	Task       task.Task             `json:"task"`
	Revision   task.TaskRevision     `json:"revision"`
	Completion task.CompletionRecord `json:"completion"`
}

// WorkspaceCompletedTaskJudgments reads current judgments, newest first.
func (t *Tx) WorkspaceCompletedTaskJudgments(workspaceID string) ([]TaskJudgment, error) {
	return list[TaskJudgment](t, `
		SELECT json_object('task', json(t.body), 'revision', json(r.body), 'completion', json(c.body))
		FROM tasks t
		JOIN task_revisions r ON r.task_id = t.id AND r.revision = t.current_revision
		JOIN completion_records c ON c.task_id = t.id AND c.task_revision = r.revision
		WHERE t.workspace_id = ? AND t.status = 'completed'
		  AND c.evaluation_generation = t.evaluation_generation
		  AND json_extract(c.body, '$.validity') = 'current'
		  AND json_extract(c.body, '$.input_snapshot_digest') = json_extract(r.body, '$.digest')
		ORDER BY c.rowid DESC`, workspaceID)
}

// SaveDependency inserts one exact dependency edge.
func (t *Tx) SaveDependency(v task.TaskDependency) error {
	return t.exec("INSERT INTO task_dependencies(id,producer_task_id,consumer_task_id,completion_ref,artifact_ref,body) VALUES(?,?,?,?,?,?)", v.ID, v.ProducerTaskID, v.ConsumerTaskID, v.CompletionRef, v.ArtifactRef, body(v))
}

// Dependencies lists the workspace DAG.
func (t *Tx) Dependencies(workspaceID string) ([]task.TaskDependency, error) {
	return list[task.TaskDependency](t, "SELECT d.body FROM task_dependencies d JOIN tasks c ON c.id=d.consumer_task_id WHERE c.workspace_id=? ORDER BY d.rowid", workspaceID)
}

// SaveDependencyValidity marks revalidation without deleting the original edge.
func (t *Tx) SaveDependencyValidity(v task.TaskDependency) error {
	return t.exec("UPDATE task_dependencies SET body=? WHERE id=?", body(v), v.ID)
}

// SaveExecution creates or updates an execution directory projection.
func (t *Tx) SaveExecution(v execution.WorkspaceExecution) error {
	if v.ContinuityScopeID == "" {
		v.ContinuityScopeID = t.ResolveContinuityScope(v.ThreadID, v.TaskID)
	}
	return t.exec(`INSERT INTO workspace_executions(id,workspace_id,thread_id,task_id,continuity_scope_id,kind,canonical_root,lease_owner,lease_epoch,lease_expires_at,status,body)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET thread_id=excluded.thread_id,task_id=excluded.task_id,continuity_scope_id=CASE WHEN workspace_executions.continuity_scope_id<>'' THEN workspace_executions.continuity_scope_id ELSE excluded.continuity_scope_id END,kind=excluded.kind,lease_owner=excluded.lease_owner,lease_epoch=excluded.lease_epoch,lease_expires_at=excluded.lease_expires_at,status=excluded.status,body=excluded.body`,
		v.ID, v.WorkspaceID, nullable(v.ThreadID), nullable(v.TaskID), v.ContinuityScopeID, v.Kind, v.CanonicalRoot, v.LeaseOwner, v.LeaseEpoch, v.LeaseExpiresAt, v.Status, body(v))
}

// AcquireExecution atomically rejects a second live candidate for the same
// continuity scope and source root.
func (t *Tx) AcquireExecution(v execution.WorkspaceExecution) error {
	if v.ContinuityScopeID == "" {
		v.ContinuityScopeID = t.ResolveContinuityScope(v.ThreadID, v.TaskID)
	}
	result, err := t.tx.ExecContext(t.ctx, `INSERT INTO workspace_executions(id,workspace_id,thread_id,task_id,continuity_scope_id,kind,canonical_root,lease_owner,lease_epoch,lease_expires_at,status,body)
		SELECT ?,?,?,?,?,?,?,?,?,?,?,? WHERE NOT EXISTS (
			SELECT 1 FROM workspace_executions WHERE status IN ('active','quarantined','uncertain')
			AND continuity_scope_id=?
			AND canonical_root=?
		)`, v.ID, v.WorkspaceID, nullable(v.ThreadID), nullable(v.TaskID), v.ContinuityScopeID, v.Kind, v.CanonicalRoot, v.LeaseOwner, v.LeaseEpoch, v.LeaseExpiresAt, v.Status, body(v), v.ContinuityScopeID, v.CanonicalRoot)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count == 0 {
		return id.ErrConflict
	}
	return err
}

// SaveExecutionEpoch refuses stale lease owners from overwriting a newer epoch.
func (t *Tx) SaveExecutionEpoch(v execution.WorkspaceExecution, expectedEpoch int) error {
	result, err := t.tx.ExecContext(t.ctx, "UPDATE workspace_executions SET kind=?,lease_owner=?,lease_epoch=?,lease_expires_at=?,status=?,body=? WHERE id=? AND lease_epoch=? AND lease_owner=?",
		v.Kind, v.LeaseOwner, v.LeaseEpoch, v.LeaseExpiresAt, v.Status, body(v), v.ID, expectedEpoch, v.LeaseOwner)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count == 0 {
		return id.ErrConflict
	}
	return err
}

// TakeOverCompletedExecution moves a finished, unapplied candidate to a new lease owner and epoch.
func (t *Tx) TakeOverCompletedExecution(v execution.WorkspaceExecution, expectedEpoch int) error {
	result, err := t.tx.ExecContext(t.ctx, "UPDATE workspace_executions SET kind=?,lease_owner=?,lease_epoch=?,lease_expires_at=?,status=?,body=? WHERE id=? AND lease_epoch=? AND status='completed'",
		v.Kind, v.LeaseOwner, v.LeaseEpoch, v.LeaseExpiresAt, v.Status, body(v), v.ID, expectedEpoch)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count == 0 {
		return id.ErrConflict
	}
	return err
}

// Execution reads one execution directory.
func (t *Tx) Execution(execID string) (execution.WorkspaceExecution, error) {
	return get[execution.WorkspaceExecution](t, "SELECT body FROM workspace_executions WHERE id=?", execID)
}

// Executions lists task directories and leases.
func (t *Tx) Executions(workspaceID string) ([]execution.WorkspaceExecution, error) {
	return list[execution.WorkspaceExecution](t, "SELECT body FROM workspace_executions WHERE workspace_id=? ORDER BY rowid", workspaceID)
}

// SaveSession persists a disposable native execution cache and its exposure.
func (t *Tx) SaveSession(v execution.ExecutionSession) error {
	if v.ContinuityScopeID == "" {
		v.ContinuityScopeID = t.ResolveContinuityScope(v.ThreadID, v.TaskID)
	}
	return t.exec("INSERT INTO execution_sessions(id,thread_id,task_id,continuity_scope_id,member_id,fingerprint,visibility_epoch,status,body) VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET thread_id=excluded.thread_id,task_id=excluded.task_id,continuity_scope_id=CASE WHEN execution_sessions.continuity_scope_id<>'' THEN execution_sessions.continuity_scope_id ELSE excluded.continuity_scope_id END,visibility_epoch=excluded.visibility_epoch,status=excluded.status,body=excluded.body", v.ID, nullable(v.ThreadID), nullable(v.TaskID), v.ContinuityScopeID, v.MemberID, v.Fingerprint, v.VisibilityEpoch, v.Status, body(v))
}

// Session reads one managed native session.
func (t *Tx) Session(sessionID string) (execution.ExecutionSession, error) {
	return get[execution.ExecutionSession](t, "SELECT body FROM execution_sessions WHERE id=?", sessionID)
}

// Sessions lists the native sessions of one continuity scope.
func (t *Tx) Sessions(continuityScopeID string) ([]execution.ExecutionSession, error) {
	return list[execution.ExecutionSession](t, "SELECT body FROM execution_sessions WHERE continuity_scope_id=? ORDER BY rowid", continuityScopeID)
}

// ThreadExecutions lists one conversation's candidate directories.
func (t *Tx) ThreadExecutions(threadID string) ([]execution.WorkspaceExecution, error) {
	return list[execution.WorkspaceExecution](t, "SELECT body FROM workspace_executions WHERE thread_id=? ORDER BY rowid", threadID)
}

// ActiveExecutions lists every candidate directory the host must keep on disk.
func (t *Tx) ActiveExecutions() ([]execution.WorkspaceExecution, error) {
	return list[execution.WorkspaceExecution](t, "SELECT body FROM workspace_executions WHERE status IN ('active','completed','quarantined','uncertain') ORDER BY rowid")
}

// SaveEffect creates or reconciles a host-managed effect.
func (t *Tx) SaveEffect(v task.EffectRecord) error {
	return t.exec("INSERT INTO effect_records(id,task_id,idempotency_key,request_digest,status,body) VALUES(?,?,?,?,?,?) ON CONFLICT(task_id,idempotency_key) DO UPDATE SET status=excluded.status,body=excluded.body", v.ID, v.TaskID, v.IdempotencyKey, v.RequestDigest, v.Status, body(v))
}

// EffectByKey supports idempotent recovery and conflicting-digest rejection.
func (t *Tx) EffectByKey(taskID, key string) (task.EffectRecord, error) {
	return get[task.EffectRecord](t, "SELECT body FROM effect_records WHERE task_id=? AND idempotency_key=?", taskID, key)
}

// Effect reads one host-managed side-effect record by its durable identity.
func (t *Tx) Effect(effectID string) (task.EffectRecord, error) {
	return get[task.EffectRecord](t, "SELECT body FROM effect_records WHERE id=?", effectID)
}

// Effects lists all effects relevant to task completion and recovery.
func (t *Tx) Effects(taskID string) ([]task.EffectRecord, error) {
	return list[task.EffectRecord](t, "SELECT body FROM effect_records WHERE task_id=? ORDER BY rowid", taskID)
}

// SaveInbox inserts or advances a steering item.
func (t *Tx) SaveInbox(v task.InboxItem) error {
	return t.exec("INSERT INTO inbox_items(id,task_id,idempotency_key,expected_revision,status,body) VALUES(?,?,?,?,?,?) ON CONFLICT(task_id,idempotency_key) DO UPDATE SET status=excluded.status,body=excluded.body", v.ID, v.TaskID, v.IdempotencyKey, v.ExpectedRevision, v.Status, body(v))
}

// InboxByKey reads an idempotent steering submission.
func (t *Tx) InboxByKey(taskID, key string) (task.InboxItem, error) {
	return get[task.InboxItem](t, "SELECT body FROM inbox_items WHERE task_id=? AND idempotency_key=?", taskID, key)
}

// Inbox lists persistent steering state for one task.
func (t *Tx) Inbox(taskID string) ([]task.InboxItem, error) {
	return list[task.InboxItem](t, "SELECT body FROM inbox_items WHERE task_id=? ORDER BY rowid", taskID)
}

// TaskAction reads a durable control-plane idempotency receipt.
func (t *Tx) TaskAction(taskID, requestID string) (task.TaskActionReceipt, error) {
	return get[task.TaskActionReceipt](t, "SELECT body FROM task_action_receipts WHERE task_id=? AND request_id=?", taskID, requestID)
}

// InsertTaskAction writes one control receipt in the same transaction as its projection.
func (t *Tx) InsertTaskAction(v task.TaskActionReceipt) error {
	return t.exec("INSERT INTO task_action_receipts(task_id,request_id,request_digest,body) VALUES(?,?,?,?)", v.TaskID, v.RequestID, v.RequestDigest, body(v))
}

// SaveQuestion creates or resolves a revision-bound question.
func (t *Tx) SaveQuestion(v task.Question) error {
	return t.exec("INSERT INTO questions(id,task_id,task_revision,status,body) VALUES(?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET status=excluded.status,body=excluded.body", v.ID, v.TaskID, v.TaskRevision, v.Status, body(v))
}

// Question reads one exact question.
func (t *Tx) Question(questionID string) (task.Question, error) {
	return get[task.Question](t, "SELECT body FROM questions WHERE id=?", questionID)
}

// Questions lists open and historical questions.
func (t *Tx) Questions(taskID string) ([]task.Question, error) {
	return list[task.Question](t, "SELECT body FROM questions WHERE task_id=? ORDER BY rowid", taskID)
}

// SaveWakeup creates or settles one wait generation.
func (t *Tx) SaveWakeup(v task.Wakeup) error {
	return t.exec("INSERT INTO wakeups(id,task_id,task_revision,wait_generation,wake_source,event_id,status,body) VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET status=excluded.status,body=excluded.body", v.ID, v.TaskID, v.TaskRevision, v.WaitGeneration, v.WakeSource, v.EventID, v.Status, body(v))
}

// WakeupBySourceEvent reads one idempotent event generation.
func (t *Tx) WakeupBySourceEvent(source, eventID string) (task.Wakeup, error) {
	return get[task.Wakeup](t, "SELECT body FROM wakeups WHERE wake_source=? AND event_id=? ORDER BY rowid DESC LIMIT 1", source, eventID)
}

// Wakeups lists pending and historical wake registrations.
func (t *Tx) Wakeups(taskID string) ([]task.Wakeup, error) {
	return list[task.Wakeup](t, "SELECT body FROM wakeups WHERE task_id=? ORDER BY rowid", taskID)
}

func (t *Tx) Wakeup(wakeupID string) (task.Wakeup, error) {
	return get[task.Wakeup](t, "SELECT body FROM wakeups WHERE id=?", wakeupID)
}

func (t *Tx) PendingWakeups() ([]task.Wakeup, error) {
	return list[task.Wakeup](t, "SELECT body FROM wakeups WHERE status='pending' ORDER BY rowid")
}

func (t *Tx) SaveWakeEvent(v task.WakeEvent) error {
	return t.exec("INSERT INTO wake_events(wake_source,event_id,body) VALUES(?,?,?) ON CONFLICT(wake_source,event_id) DO NOTHING", v.WakeSource, v.EventID, body(v))
}

func (t *Tx) WakeEvent(source, eventID string) (task.WakeEvent, error) {
	return get[task.WakeEvent](t, "SELECT body FROM wake_events WHERE wake_source=? AND event_id=?", source, eventID)
}

// SaveDataset appends one immutable dataset manifest revision.
func (t *Tx) SaveDataset(v task.DatasetManifest) error {
	return t.exec("INSERT INTO dataset_manifests(id,workspace_id,task_id,revision,body) VALUES(?,?,?,?,?)", v.ID, v.WorkspaceID, v.TaskID, v.Revision, body(v))
}

// Dataset reads one exact manifest version.
func (t *Tx) Dataset(datasetID string, revision int) (task.DatasetManifest, error) {
	return get[task.DatasetManifest](t, "SELECT body FROM dataset_manifests WHERE id=? AND revision=?", datasetID, revision)
}

// Datasets lists exact data versions used by research runs.
func (t *Tx) Datasets(taskID string) ([]task.DatasetManifest, error) {
	return list[task.DatasetManifest](t, "SELECT body FROM dataset_manifests WHERE task_id=? ORDER BY id,revision", taskID)
}

// SaveContextManifest persists the exact host-computed startup scope and brief.
func (t *Tx) SaveContextManifest(v task.ContextManifest) error {
	return t.exec("INSERT INTO context_manifests(id,attempt_id,task_id,body) VALUES(?,?,?,?)", v.ID, nullable(v.AttemptID), v.TaskID, body(v))
}

// ContextManifest reads an immutable execution-segment input manifest.
func (t *Tx) ContextManifest(manifestID string) (task.ContextManifest, error) {
	return get[task.ContextManifest](t, "SELECT body FROM context_manifests WHERE id=?", manifestID)
}

// SaveReadReceipt records only bytes the host actually returned to an execution.
func (t *Tx) SaveReadReceipt(v task.ReadReceipt) error {
	return t.exec("INSERT INTO read_receipts(id,manifest_id,body) VALUES(?,?,?)", v.ID, v.ManifestID, body(v))
}

// ReadReceipts lists exact delivered pages for one startup manifest.
func (t *Tx) ReadReceipts(manifestID string) ([]task.ReadReceipt, error) {
	return list[task.ReadReceipt](t, "SELECT body FROM read_receipts WHERE manifest_id=? ORDER BY rowid", manifestID)
}

func nullable(value string) any {
	if value == "" {
		return nil
	}
	return value
}

// TaskRuns lists every run bound to one task in creation order.
func (t *Tx) TaskRuns(taskID string) ([]execution.Run, error) {
	return list[execution.Run](t, "SELECT body FROM runs WHERE task_id=? ORDER BY created_at,id", taskID)
}

// SealThreadSessions retires every managed native session of one conversation.
func (t *Tx) SealThreadSessions(threadID string) error {
	return t.exec("UPDATE execution_sessions SET status='sealed',body=json_set(body,'$.status','sealed','$.acknowledgement','sealed') WHERE thread_id=? OR continuity_scope_id=(SELECT continuity_scope_id FROM threads WHERE id=? AND continuity_scope_id<>'')", threadID, threadID)
}

// SessionsByMember lists every managed native session of one member in a workspace.
func (t *Tx) SessionsByMember(workspaceID, memberID string) ([]execution.ExecutionSession, error) {
	return list[execution.ExecutionSession](t, `SELECT body FROM execution_sessions WHERE member_id=? AND (
		thread_id IN (SELECT id FROM threads WHERE workspace_id=?)
		OR task_id IN (SELECT id FROM tasks WHERE workspace_id=?)
	) ORDER BY rowid`, memberID, workspaceID, workspaceID)
}

// ScopeExecutions lists every candidate directory of one continuity scope.
func (t *Tx) ScopeExecutions(continuityScopeID string) ([]execution.WorkspaceExecution, error) {
	return list[execution.WorkspaceExecution](t, "SELECT body FROM workspace_executions WHERE continuity_scope_id=? ORDER BY rowid", continuityScopeID)
}

// AllTaskRevisions lists current task revisions in one bounded query for the global board.
func (t *Tx) AllTaskRevisions() ([]task.TaskRevision, error) {
	return list[task.TaskRevision](t, `SELECT r.body FROM task_revisions r
		JOIN tasks t ON t.id = r.task_id AND t.current_revision = r.revision
		ORDER BY r.task_id, r.revision`)
}

// WorkspaceTaskRevisions lists current revisions only for tasks inside workspaceID.
func (t *Tx) WorkspaceTaskRevisions(workspaceID string) ([]task.TaskRevision, error) {
	return list[task.TaskRevision](t, `SELECT r.body FROM task_revisions r
		JOIN tasks t ON t.id = r.task_id AND t.current_revision = r.revision
		WHERE t.workspace_id = ?
		ORDER BY r.task_id, r.revision`, workspaceID)
}

// AllBudgetAccounts lists every root ledger in one query.
func (t *Tx) AllBudgetAccounts() ([]task.BudgetAccount, error) {
	items, err := list[task.BudgetAccount](t, "SELECT body FROM budget_accounts ORDER BY rowid")
	if err != nil {
		return nil, err
	}
	for i := range items {
		items[i].Policy = task.NormalizeBudgetPolicy(items[i].Policy)
	}
	return items, nil
}

// WorkspaceBudgetAccounts lists root ledgers scoped to workspaceID.
func (t *Tx) WorkspaceBudgetAccounts(workspaceID string) ([]task.BudgetAccount, error) {
	items, err := list[task.BudgetAccount](t, `SELECT b.body FROM budget_accounts b
		JOIN tasks t ON t.id = b.root_task_id
		WHERE t.workspace_id = ?
		ORDER BY b.rowid`, workspaceID)
	if err != nil {
		return nil, err
	}
	for i := range items {
		items[i].Policy = task.NormalizeBudgetPolicy(items[i].Policy)
	}
	return items, nil
}

// AllCompletions lists every acceptance judgment in one query.
func (t *Tx) AllCompletions() ([]task.CompletionRecord, error) {
	return list[task.CompletionRecord](t, "SELECT body FROM completion_records ORDER BY rowid")
}

// WorkspaceCompletions lists acceptance judgments scoped to workspaceID.
func (t *Tx) WorkspaceCompletions(workspaceID string) ([]task.CompletionRecord, error) {
	return list[task.CompletionRecord](t, `SELECT c.body FROM completion_records c
		JOIN tasks t ON t.id = c.task_id
		WHERE t.workspace_id = ?
		ORDER BY c.rowid`, workspaceID)
}

// LatestTaskRuns returns exactly one newest run per task across workspaces.
func (t *Tx) LatestTaskRuns() ([]execution.Run, error) {
	return list[execution.Run](t, `SELECT body FROM runs r1 WHERE r1.task_id<>'' AND NOT EXISTS (
		SELECT 1 FROM runs r2 WHERE r2.task_id=r1.task_id AND (
			r2.created_at > r1.created_at OR (r2.created_at = r1.created_at AND r2.id > r1.id)
		)
	) ORDER BY r1.task_id`)
}

// WorkspaceLatestTaskRuns returns the newest run per task scoped to workspaceID.
func (t *Tx) WorkspaceLatestTaskRuns(workspaceID string) ([]execution.Run, error) {
	return list[execution.Run](t, `SELECT body FROM runs r1 WHERE r1.workspace_id=? AND r1.task_id<>'' AND NOT EXISTS (
		SELECT 1 FROM runs r2 WHERE r2.task_id=r1.task_id AND (
			r2.created_at > r1.created_at OR (r2.created_at = r1.created_at AND r2.id > r1.id)
		)
	) ORDER BY r1.task_id`, workspaceID)
}

// OpenQuestions lists every unresolved question in one query.
func (t *Tx) OpenQuestions() ([]task.Question, error) {
	return list[task.Question](t, "SELECT body FROM questions WHERE status='open' ORDER BY task_id,rowid")
}

// WorkspaceOpenQuestions lists unresolved questions scoped to workspaceID.
func (t *Tx) WorkspaceOpenQuestions(workspaceID string) ([]task.Question, error) {
	return list[task.Question](t, `SELECT q.body FROM questions q
		JOIN tasks t ON t.id = q.task_id
		WHERE t.workspace_id = ? AND q.status = 'open'
		ORDER BY q.task_id, q.rowid`, workspaceID)
}

// OpenQuestionsForTask lists one task's unresolved questions in a bounded query.
func (t *Tx) OpenQuestionsForTask(taskID string) ([]task.Question, error) {
	return list[task.Question](t, "SELECT body FROM questions WHERE task_id=? AND status='open' ORDER BY rowid", taskID)
}

// OpenQuestionsForTasks lists unresolved questions for a bounded set of task IDs.
func (t *Tx) OpenQuestionsForTasks(taskIDs []string) ([]task.Question, error) {
	if len(taskIDs) == 0 {
		return []task.Question{}, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(taskIDs)), ",")
	args := make([]any, len(taskIDs))
	for i, idVal := range taskIDs {
		args[i] = idVal
	}
	return list[task.Question](t, fmt.Sprintf("SELECT body FROM questions WHERE status='open' AND task_id IN (%s) ORDER BY task_id,rowid", placeholders), args...)
}

// PendingPermissionRequests lists every unsettled permission request across workspaces.
func (t *Tx) PendingPermissionRequests() ([]permission.ToolPermissionRequest, error) {
	return list[permission.ToolPermissionRequest](t, "SELECT body FROM tool_permission_requests WHERE status='pending' ORDER BY thread_id,created_at")
}

// WorkspacePendingPermissionRequests lists unsettled permission requests scoped to workspaceID.
func (t *Tx) WorkspacePendingPermissionRequests(workspaceID string) ([]permission.ToolPermissionRequest, error) {
	return list[permission.ToolPermissionRequest](t, "SELECT body FROM tool_permission_requests WHERE workspace_id=? AND status='pending' ORDER BY thread_id,created_at", workspaceID)
}

// PendingPermissionRequestsForTaskScope lists pending permission requests matching
// any of the given task IDs (via run.task_id) or thread IDs.
func (t *Tx) PendingPermissionRequestsForTaskScope(taskIDs, threadIDs []string) ([]permission.ToolPermissionRequest, error) {
	var conds []string
	var args []any
	if len(taskIDs) > 0 {
		ph := strings.TrimSuffix(strings.Repeat("?,", len(taskIDs)), ",")
		conds = append(conds, fmt.Sprintf("run_id IN (SELECT id FROM runs WHERE task_id IN (%s))", ph))
		for _, idVal := range taskIDs {
			args = append(args, idVal)
		}
	}
	if len(threadIDs) > 0 {
		ph := strings.TrimSuffix(strings.Repeat("?,", len(threadIDs)), ",")
		conds = append(conds, fmt.Sprintf("thread_id IN (%s)", ph))
		for _, idVal := range threadIDs {
			args = append(args, idVal)
		}
	}
	if len(conds) == 0 {
		return []permission.ToolPermissionRequest{}, nil
	}
	query := "SELECT body FROM tool_permission_requests WHERE status='pending' AND (" + strings.Join(conds, " OR ") + ") ORDER BY thread_id,created_at"
	return list[permission.ToolPermissionRequest](t, query, args...)
}

// UnappliedExecutions lists live candidate directories across tasks (excluding verify_dir).
func (t *Tx) UnappliedExecutions() ([]execution.WorkspaceExecution, error) {
	return list[execution.WorkspaceExecution](t, "SELECT body FROM workspace_executions WHERE (task_id IS NOT NULL OR continuity_scope_id IN (SELECT continuity_scope_id FROM tasks WHERE continuity_scope_id<>'')) AND status IN ('active','completed','uncertain') AND kind<>'verify_dir' ORDER BY rowid")
}

// WorkspaceUnappliedExecutions lists live candidate directories scoped to workspaceID.
func (t *Tx) WorkspaceUnappliedExecutions(workspaceID string) ([]execution.WorkspaceExecution, error) {
	return list[execution.WorkspaceExecution](t, "SELECT body FROM workspace_executions WHERE workspace_id=? AND (task_id IS NOT NULL OR continuity_scope_id IN (SELECT continuity_scope_id FROM tasks WHERE workspace_id=? AND continuity_scope_id<>'')) AND status IN ('active','completed','uncertain') AND kind<>'verify_dir' ORDER BY rowid", workspaceID, workspaceID)
}

// UnappliedExecutionForTask returns the single live candidate directory for taskID, if any.
func (t *Tx) UnappliedExecutionForTask(taskID string) (execution.WorkspaceExecution, error) {
	return get[execution.WorkspaceExecution](t, "SELECT body FROM workspace_executions WHERE (task_id=? OR continuity_scope_id=(SELECT continuity_scope_id FROM tasks WHERE id=? AND continuity_scope_id<>'')) AND status IN ('active','completed','uncertain') AND kind<>'verify_dir' ORDER BY rowid DESC LIMIT 1", taskID, taskID)
}
