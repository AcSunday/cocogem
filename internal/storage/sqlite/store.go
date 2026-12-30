// Package sqlite owns SQLite WAL persistence, dual read/write pools and
// replay notification. It depends solely on pure internal/domain/* models.
package sqlite

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"github.com/AcSunday/cocogem/internal/domain/conversation"
	"github.com/AcSunday/cocogem/internal/domain/execution"
	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/domain/workspace"
	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

// ErrNotFound is returned when a requested object does not exist.
var ErrNotFound = errors.New("store: not found")

// Store separates serialized writes (writerDB, 1 conn) from concurrent WAL
// reads (readerDB). Any read inside a Write/WriteTx closure executes on the
// exact uncommitted write transaction, never across connections on readerDB.
type Store struct {
	memoryDispatches map[string]*memoryDispatch
	path             string
	archiveDir       string
	archiveMu        sync.Mutex
	writerDB         *sql.DB
	readerDB         *sql.DB
	writeMu          sync.Mutex
	notifyMu         sync.Mutex
	changed          chan struct{}
	queries          atomic.Int64
}

// QueryCount returns the total number of SQL queries executed through Store
// helpers, allowing tests to assert bounded query counts on list surfaces.
func (s *Store) QueryCount() int64 { return s.queries.Load() }

// Tx exposes operations bound to one SQLite transaction.
type Tx struct {
	writer        *Store
	archiveDir    string
	memoryEffects []func()
	ctx           context.Context
	tx            *sql.Tx
	queries       *atomic.Int64
}

// Open initializes a private SQLite database in WAL mode with separated
// writer and concurrent reader pools.
func Open(path string) (*Store, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: path}
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return nil, err
	case !info.Mode().IsRegular():
		return nil, errors.New("database must be a regular file")
	case info.Size() != 0:
		if err := preflightSchema(u); err != nil {
			return nil, fmt.Errorf("check database compatibility: %w", err)
		}
	}
	if info == nil || info.Size() == 0 {
		for _, suffix := range []string{"-wal", "-shm", "-journal"} {
			if _, err := os.Lstat(path + suffix); err == nil {
				return nil, fmt.Errorf("incomplete database: primary file missing or empty with %s present", suffix)
			} else if !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
		}
	}
	flags := os.O_RDWR
	if info == nil {
		flags |= os.O_CREATE | os.O_EXCL
	}
	f, err := os.OpenFile(path, flags, 0600)
	if err != nil {
		return nil, err
	}
	if err = f.Chmod(0600); err != nil {
		f.Close()
		return nil, err
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	baseDSN := u.String() + "?mode=rw&_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)"
	if info == nil || info.Size() == 0 {
		// auto_vacuum must be set before SQLite initializes page 1 (e.g. via
		// journal_mode=WAL), using a one-shot connection so readerDB/writerDB
		// never run write-oriented pragmas on subsequent opens.
		initDSN := u.String() + "?mode=rw&_pragma=auto_vacuum(INCREMENTAL)&_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)"
		initDB, err := sql.Open("sqlite", initDSN)
		if err != nil {
			return nil, err
		}
		initDB.SetMaxOpenConns(1)
		initErr := initializeSchema(initDB)
		closeErr := initDB.Close()
		if initErr != nil {
			return nil, fmt.Errorf("initialize schema: %w", initErr)
		}
		if closeErr != nil {
			return nil, closeErr
		}
	}
	writerDB, err := sql.Open("sqlite", baseDSN)
	if err != nil {
		return nil, err
	}
	writerDB.SetMaxOpenConns(1)
	writerDB.SetMaxIdleConns(1)
	if info != nil && info.Size() > 0 {
		if err = initializeSchema(writerDB); err != nil {
			writerDB.Close()
			return nil, fmt.Errorf("initialize schema: %w", err)
		}
	}
	readerDB, err := sql.Open("sqlite", baseDSN+"&_pragma=query_only(1)")
	if err != nil {
		writerDB.Close()
		return nil, err
	}
	readConns := max(4, runtime.NumCPU())
	readerDB.SetMaxOpenConns(readConns)
	readerDB.SetMaxIdleConns(readConns)
	return &Store{path: path, archiveDir: filepath.Join(filepath.Dir(path), "archives"), writerDB: writerDB, readerDB: readerDB, changed: make(chan struct{})}, nil
}

// Close releases both SQLite connection pools after the scheduler has stopped.
func (s *Store) Close() error {
	return errors.Join(s.readerDB.Close(), s.writerDB.Close())
}

// Changed returns a notification channel closed on the next committed write.
func (s *Store) Changed() <-chan struct{} {
	s.notifyMu.Lock()
	defer s.notifyMu.Unlock()
	return s.changed
}

// Read obtains a consistent WAL read snapshot concurrently without taking writeMu.
func (s *Store) Read(ctx context.Context, fn func(*Tx) error) error {
	tx, err := s.readerDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = fn(&Tx{ctx: ctx, tx: tx, queries: &s.queries, archiveDir: s.archiveDir}); err != nil {
		return err
	}
	return tx.Rollback()
}

// Write atomically persists state and events on writerDB, then wakes subscribers.
// All reads performed via tx inside fn observe uncommitted writes on the same
// write connection (never readerDB).
func (s *Store) Write(ctx context.Context, fn func(*Tx) error) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	tx, err := s.writerDB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	unit := &Tx{ctx: ctx, tx: tx, queries: &s.queries, writer: s, archiveDir: s.archiveDir}
	if err = fn(unit); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	for _, effect := range unit.memoryEffects {
		effect()
	}
	s.notifyMu.Lock()
	close(s.changed)
	s.changed = make(chan struct{})
	s.notifyMu.Unlock()
	return nil
}

// WriteTx is an alias for Write matching the transactional write contract.
func (s *Store) WriteTx(ctx context.Context, fn func(*Tx) error) error {
	return s.Write(ctx, fn)
}

func get[T any](t *Tx, q string, args ...any) (T, error) {
	if t.queries != nil {
		t.queries.Add(1)
	}
	var value T
	var body string
	err := t.tx.QueryRowContext(t.ctx, q, args...).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return value, ErrNotFound
	}
	if err != nil {
		return value, err
	}
	err = json.Unmarshal([]byte(body), &value)
	return value, err
}

func list[T any](t *Tx, q string, args ...any) ([]T, error) {
	if t.queries != nil {
		t.queries.Add(1)
	}
	values := []T{}
	rows, err := t.tx.QueryContext(t.ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var b string
		var v T
		if err := rows.Scan(&b); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(b), &v); err != nil {
			return nil, err
		}
		values = append(values, v)
	}
	return values, rows.Err()
}

func (t *Tx) exec(q string, args ...any) error {
	_, err := t.tx.ExecContext(t.ctx, q, args...)
	return err
}

func body(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

// Workspaces lists workspaces in creation order.
func (t *Tx) Workspaces() ([]workspace.Workspace, error) {
	return list[workspace.Workspace](t, "SELECT body FROM workspaces ORDER BY rowid")
}

// Workspace reads one workspace.
func (t *Tx) Workspace(id string) (workspace.Workspace, error) {
	return get[workspace.Workspace](t, "SELECT body FROM workspaces WHERE id=?", id)
}

// SaveWorkspace creates or replaces a workspace in the current transaction.
func (t *Tx) SaveWorkspace(v workspace.Workspace) error {
	if err := t.checkMemoryBinding(v); err != nil {
		return err
	}
	return t.exec("INSERT INTO workspaces(id,name,revision,body) VALUES(?,?,?,?) ON CONFLICT(id) DO UPDATE SET name=excluded.name,revision=excluded.revision,body=excluded.body", v.ID, v.Name, v.Revision, body(v))
}

// Threads lists visible conversations with one bounded latest/active run
// projection. Soft-deleted conversations never appear in normal navigation.
func (t *Tx) Threads(workspaceID string) ([]conversation.Thread, error) {
	return t.threads(workspaceID, false)
}

// ThreadsAny includes soft-deleted conversations for workspace destruction.
func (t *Tx) ThreadsAny(workspaceID string) ([]conversation.Thread, error) {
	return t.threads(workspaceID, true)
}

func (t *Tx) threads(workspaceID string, includeDeleted bool) ([]conversation.Thread, error) {
	if t.queries != nil {
		t.queries.Add(1)
	}
	where := "WHERE th.workspace_id=?"
	if !includeDeleted {
		where += " AND th.deleted_at='' AND th.internal=0"
	}
	query := `SELECT th.body,
		COALESCE((SELECT r.status FROM runs r WHERE r.thread_id=th.id ORDER BY r.created_at DESC,r.id DESC LIMIT 1),''),
		COALESCE((SELECT r.id FROM runs r WHERE r.thread_id=th.id ORDER BY r.created_at DESC,r.id DESC LIMIT 1),''),
		COALESCE((SELECT r.status FROM runs r WHERE r.thread_id=th.id AND r.status IN ('queued','running','canceling') ORDER BY r.created_at DESC,r.id DESC LIMIT 1),''),
		COALESCE((SELECT r.id FROM runs r WHERE r.thread_id=th.id AND r.status IN ('queued','running','canceling') ORDER BY r.created_at DESC,r.id DESC LIMIT 1),''),
		(SELECT COUNT(*) FROM tool_permission_requests p WHERE p.thread_id=th.id AND p.status='pending'),
		COALESCE((SELECT COUNT(*) FROM questions q WHERE q.task_id=th.task_id AND th.task_id<>'' AND q.status='open'),0),
		COALESCE((SELECT t.status FROM tasks t WHERE t.id=th.task_id LIMIT 1),''),
		COALESCE((SELECT t.waiting_reason FROM tasks t WHERE t.id=th.task_id LIMIT 1),''),
		COALESCE((SELECT rs.unread FROM thread_read_state rs WHERE rs.thread_id=th.id),0)
		FROM threads th ` + where + ` ORDER BY th.updated_at DESC,th.id DESC`
	rows, err := t.tx.QueryContext(t.ctx, query, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []conversation.Thread{}
	for rows.Next() {
		var body string
		var lastStatus, lastID, activeStatus, activeID string
		var pendingPermissions, openQuestions, unread int
		var taskStatus, taskWaitingReason string
		if err := rows.Scan(&body, &lastStatus, &lastID, &activeStatus, &activeID, &pendingPermissions, &openQuestions, &taskStatus, &taskWaitingReason, &unread); err != nil {
			return nil, err
		}
		var value conversation.Thread
		if err := json.Unmarshal([]byte(body), &value); err != nil {
			return nil, err
		}
		value.LastRunID, value.LastRunStatus = lastID, lastStatus
		value.ActiveRunID, value.ActiveRunStatus = activeID, activeStatus
		value.PendingPermissions, value.OpenQuestions = pendingPermissions, openQuestions
		value.TaskStatus, value.TaskWaitingReason = taskStatus, taskWaitingReason
		value.Unread = unread != 0
		values = append(values, value)
	}
	return values, rows.Err()
}

// Thread reads a visible conversation.
func (t *Tx) Thread(id string) (conversation.Thread, error) {
	value, err := t.ThreadAny(id)
	if err != nil {
		return value, err
	}
	if value.DeletedAt != "" {
		return conversation.Thread{}, ErrNotFound
	}
	return value, nil
}

// ThreadAny reads a conversation regardless of trash state.
func (t *Tx) ThreadAny(id string) (conversation.Thread, error) {
	var body string
	var unread int
	err := t.tx.QueryRowContext(t.ctx, `SELECT th.body, COALESCE(rs.unread, 0)
		FROM threads th LEFT JOIN thread_read_state rs ON rs.thread_id = th.id
		WHERE th.id = ?`, id).Scan(&body, &unread)
	if errors.Is(err, sql.ErrNoRows) {
		return conversation.Thread{}, ErrNotFound
	}
	if err != nil {
		return conversation.Thread{}, err
	}
	var value conversation.Thread
	if err := json.Unmarshal([]byte(body), &value); err != nil {
		return conversation.Thread{}, err
	}
	value.Unread = unread != 0
	return value, nil
}

// DeletedThreads lists the trash in purge order.
func (t *Tx) DeletedThreads() ([]conversation.Thread, error) {
	return list[conversation.Thread](t, "SELECT body FROM threads WHERE deleted_at<>'' ORDER BY purge_at,id")
}

// ExpiredThreads lists soft-deleted conversations whose retention has elapsed.
func (t *Tx) ExpiredThreads(now string) ([]conversation.Thread, error) {
	return list[conversation.Thread](t, "SELECT body FROM threads WHERE deleted_at<>'' AND purge_at<>'' AND purge_at<=? ORDER BY purge_at,id", now)
}

// SaveThread persists configuration and activity order, preserving or
// generating an immutable ContinuityScopeID.
func (t *Tx) SaveThread(v conversation.Thread) error {
	if v.DeletedAt != "" {
		if err := t.withdrawMemorySource(v.ID); err != nil {
			return err
		}
	}
	v.LastRunID, v.LastRunStatus, v.ActiveRunID, v.ActiveRunStatus = "", "", "", ""
	v.PendingPermissions, v.OpenQuestions, v.TaskStatus, v.TaskWaitingReason = 0, 0, "", ""
	v.Unread = false
	if v.ContinuityScopeID == "" {
		var existing string
		if err := t.tx.QueryRowContext(t.ctx, "SELECT continuity_scope_id FROM threads WHERE id=?", v.ID).Scan(&existing); err == nil && existing != "" {
			v.ContinuityScopeID = existing
		} else if v.TaskID != "" {
			if err := t.tx.QueryRowContext(t.ctx, "SELECT continuity_scope_id FROM tasks WHERE id=?", v.TaskID).Scan(&existing); err == nil && existing != "" {
				v.ContinuityScopeID = existing
			}
		}
		if v.ContinuityScopeID == "" {
			v.ContinuityScopeID = id.NewID()
		}
	}
	return t.exec(`INSERT INTO threads(id,workspace_id,task_id,continuity_scope_id,title,internal,deleted_at,purge_at,updated_at,revision,body)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET task_id=excluded.task_id,continuity_scope_id=CASE WHEN threads.continuity_scope_id<>'' THEN threads.continuity_scope_id ELSE excluded.continuity_scope_id END,title=excluded.title,internal=excluded.internal,deleted_at=excluded.deleted_at,purge_at=excluded.purge_at,updated_at=excluded.updated_at,revision=excluded.revision,body=excluded.body`,
		v.ID, v.WorkspaceID, v.TaskID, v.ContinuityScopeID, v.Title, boolInt(v.Internal), v.DeletedAt, v.PurgeAt, v.UpdatedAt, v.Revision, body(v))
}

// Run reads a run snapshot.
func (t *Tx) Run(id string) (execution.Run, error) {
	return get[execution.Run](t, "SELECT body FROM runs WHERE id=?", id)
}

// Runs lists a conversation's runs in creation order.
func (t *Tx) Runs(threadID string) ([]execution.Run, error) {
	return list[execution.Run](t, "SELECT body FROM runs WHERE thread_id=? ORDER BY created_at,id", threadID)
}

// WorkspaceRuns lists all execution history used for process reconciliation.
func (t *Tx) WorkspaceRuns(workspaceID string) ([]execution.Run, error) {
	return list[execution.Run](t, "SELECT body FROM runs WHERE workspace_id=? ORDER BY created_at,id", workspaceID)
}

// Active returns queued or executing runs in FIFO order.
func (t *Tx) Active() ([]execution.Run, error) {
	return list[execution.Run](t, "SELECT body FROM runs WHERE status IN ('queued','running','canceling') ORDER BY created_at,id")
}

// Idempotent reads the original run and normalized request digest.
func (t *Tx) Idempotent(threadID, key string) (execution.Run, string, error) {
	var r execution.Run
	var b, hash string
	err := t.tx.QueryRowContext(t.ctx, "SELECT body,request_hash FROM runs WHERE thread_id=? AND idempotency_key=?", threadID, key).Scan(&b, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return r, "", ErrNotFound
	}
	if err != nil {
		return r, "", err
	}
	err = json.Unmarshal([]byte(b), &r)
	return r, hash, err
}

// InsertRun relies on unique constraints for idempotency and active-run exclusion.
func (t *Tx) InsertRun(v execution.Run, key, hash string) error {
	return t.exec("INSERT INTO runs(id,workspace_id,thread_id,task_id,status,idempotency_key,request_hash,created_at,body) VALUES(?,?,?,?,?,?,?,?,?)", v.ID, v.WorkspaceID, v.ThreadID, v.TaskID, v.Status, key, hash, v.CreatedAt, body(v))
}

// SaveRun updates a non-terminal run snapshot without side effects on tasks or budgets.
// Callers transitioning a run to a terminal state must explicitly invoke TaskRunFinished.
func (t *Tx) SaveRun(v execution.Run) error {
	old, err := t.Run(v.ID)
	if err != nil {
		return err
	}
	if execution.Terminal(old.Status) {
		return id.ErrConflict
	}
	return t.exec("UPDATE runs SET task_id=?,status=?,body=? WHERE id=?", v.TaskID, v.Status, body(v), v.ID)
}

// Steps reads a run's deterministic plan.
func (t *Tx) Steps(runID string) ([]execution.Step, error) {
	return list[execution.Step](t, "SELECT body FROM steps WHERE run_id=? ORDER BY position", runID)
}

// SaveStep persists a planned step or its state without changing its position.
func (t *Tx) SaveStep(v execution.Step) error {
	return t.exec(`INSERT INTO steps(id,run_id,agent_id,agent_name,status,position,body)
		VALUES(?,?,?,?,?,COALESCE((SELECT MAX(position)+1 FROM steps WHERE run_id=?),0),?)
		ON CONFLICT(id) DO UPDATE SET agent_id=excluded.agent_id,agent_name=excluded.agent_name,status=excluded.status,body=excluded.body`,
		v.ID, v.RunID, v.AgentID, v.AgentName, v.Status, v.RunID, body(v))
}

// DeletePendingStep removes an unstarted pending step that was superseded in place.
func (t *Tx) DeletePendingStep(id string) error {
	return t.exec("DELETE FROM steps WHERE id=? AND status='pending'", id)
}

// Attempts lists every execution try for a run in stable order.
func (t *Tx) Attempts(runID string) ([]execution.Attempt, error) {
	return list[execution.Attempt](t, "SELECT body FROM attempts WHERE run_id=? ORDER BY rowid", runID)
}

// StepAttempts lists one logical step's tries, oldest first.
func (t *Tx) StepAttempts(stepID string) ([]execution.Attempt, error) {
	return list[execution.Attempt](t, "SELECT body FROM attempts WHERE step_id=? ORDER BY number", stepID)
}

// Attempt reads one persisted try.
func (t *Tx) Attempt(id string) (execution.Attempt, error) {
	return get[execution.Attempt](t, "SELECT body FROM attempts WHERE id=?", id)
}

// SaveAttempt creates a try or advances its lifecycle; terminal bodies stay fixed.
func (t *Tx) SaveAttempt(v execution.Attempt) error {
	old, err := t.Attempt(v.ID)
	if err == nil {
		if attemptTerminal(old.Status) && old.Status != v.Status {
			if !(old.Status == "canceled" && v.Status == "interrupted") {
				return id.ErrConflict
			}
		}
	} else if !errors.Is(err, ErrNotFound) {
		return err
	}
	return t.exec(`INSERT INTO attempts(
			id,run_id,step_id,number,status,
			executor,model,resolved_model,usage_known,usage_completeness,
			input_tokens,output_tokens,cache_read_tokens,cache_creation_tokens,
			reported_cost_usd,cost_known,started_at,finished_at,body
		) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET
			status=excluded.status,
			executor=excluded.executor,
			model=excluded.model,
			resolved_model=excluded.resolved_model,
			usage_known=excluded.usage_known,
			usage_completeness=excluded.usage_completeness,
			input_tokens=excluded.input_tokens,
			output_tokens=excluded.output_tokens,
			cache_read_tokens=excluded.cache_read_tokens,
			cache_creation_tokens=excluded.cache_creation_tokens,
			reported_cost_usd=excluded.reported_cost_usd,
			cost_known=excluded.cost_known,
			started_at=excluded.started_at,
			finished_at=excluded.finished_at,
			body=excluded.body`,
		v.ID, v.RunID, v.StepID, v.Number, v.Status,
		v.Executor, v.Model, v.ResolvedModel, boolInt(v.UsageKnown), v.UsageCompleteness,
		v.InputTokens, v.OutputTokens, v.CacheReadTokens, v.CacheCreationTokens,
		v.ReportedCostUSD, boolInt(v.CostKnown), v.StartedAt, v.FinishedAt, body(v))
}

func attemptTerminal(status string) bool {
	return status == "succeeded" || status == "failed" || status == "canceled" || status == "interrupted" || status == "yielded" || status == "uncertain" || status == "blocked"
}

// RunClaim reads the current dispatch lease.
func (t *Tx) RunClaim(runID string) (execution.RunClaim, error) {
	return get[execution.RunClaim](t, "SELECT body FROM run_claims WHERE run_id=?", runID)
}

// InsertRunClaim succeeds only when no server holds the run.
func (t *Tx) InsertRunClaim(v execution.RunClaim) (bool, error) {
	result, err := t.tx.ExecContext(t.ctx, "INSERT OR IGNORE INTO run_claims(run_id,owner_id,owner_pid,owner_start,claimed_at,body) VALUES(?,?,?,?,?,?)", v.RunID, v.OwnerID, v.OwnerPID, v.OwnerStart, v.ClaimedAt, body(v))
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

// TakeRunClaim replaces exactly the observed stale lease.
func (t *Tx) TakeRunClaim(old, next execution.RunClaim) (bool, error) {
	result, err := t.tx.ExecContext(t.ctx, "UPDATE run_claims SET owner_id=?,owner_pid=?,owner_start=?,claimed_at=?,body=? WHERE run_id=? AND owner_id=? AND owner_pid=? AND owner_start=? AND claimed_at=?", next.OwnerID, next.OwnerPID, next.OwnerStart, next.ClaimedAt, body(next), old.RunID, old.OwnerID, old.OwnerPID, old.OwnerStart, old.ClaimedAt)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

// ReleaseRunClaim drops a lease only for its recorded owner.
func (t *Tx) ReleaseRunClaim(runID, ownerID string) error {
	return t.exec("DELETE FROM run_claims WHERE run_id=? AND owner_id=?", runID, ownerID)
}

// ReleaseClaims drops every lease held by this server instance.
func (t *Tx) ReleaseClaims(ownerID string) error {
	return t.exec("DELETE FROM run_claims WHERE owner_id=?", ownerID)
}

// ReopenRun is the only allowed transition out of an interrupted checkpoint.
func (t *Tx) ReopenRun(v execution.Run) error {
	result, err := t.tx.ExecContext(t.ctx, "UPDATE runs SET status=?,body=? WHERE id=? AND status='interrupted'", v.Status, body(v), v.ID)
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

// Messages returns stable timeline order, including unfinished bubbles.
func (t *Tx) Messages(threadID string) ([]conversation.Message, error) {
	return list[conversation.Message](t, "SELECT body FROM messages WHERE thread_id=? ORDER BY position", threadID)
}

// Message reads one timeline item, including its bounded preview.
func (t *Tx) Message(id string) (conversation.Message, error) {
	return get[conversation.Message](t, "SELECT body FROM messages WHERE id=?", id)
}

// SaveMessage updates one bubble rather than appending streaming duplicates.
func (t *Tx) SaveMessage(v conversation.Message) error {
	if !utf8.ValidString(v.Content) {
		return errors.New("message content must be valid UTF-8")
	}
	switch v.ContentFormat {
	case "", id.ContentFormatInline:
	case id.ContentFormatChunksV1:
		if len(v.Content) > id.MaxMessagePreviewBytes {
			return fmt.Errorf("message preview exceeds %d bytes", id.MaxMessagePreviewBytes)
		}
		if v.ContentBytes < len(v.Content) {
			return errors.New("message content_bytes is smaller than its preview")
		}
	default:
		return fmt.Errorf("unsupported message content format %q", v.ContentFormat)
	}
	return t.exec("INSERT INTO messages(id,thread_id,run_id,position,body) VALUES(?,?,?,(SELECT COALESCE(MAX(position),0)+1 FROM messages),?) ON CONFLICT(id) DO UPDATE SET body=excluded.body", v.ID, v.ThreadID, v.RunID, body(v))
}

// AppendEvent allocates a per-run sequence inside the state transaction.
func (t *Tx) AppendEvent(runID, stepID, agentID, kind string, data any) error {
	var seq int64
	if err := t.tx.QueryRowContext(t.ctx, "SELECT COALESCE(MAX(seq),0)+1 FROM events WHERE run_id=?", runID).Scan(&seq); err != nil {
		return err
	}
	e := conversation.Event{SchemaVersion: 1, RunID: runID, Seq: seq, Type: kind, OccurredAt: id.Now(), StepID: stepID, AgentID: agentID, Data: json.RawMessage(body(data))}
	return t.exec("INSERT INTO events(run_id,seq,type,body) VALUES(?,?,?,?)", runID, seq, kind, body(e))
}

// Events returns bounded replay batches after an exclusive sequence cursor.
func (t *Tx) Events(runID string, after int64) ([]conversation.Event, error) {
	events, err := list[conversation.Event](t, "SELECT body FROM events WHERE run_id=? AND seq>? ORDER BY seq LIMIT 500", runID, after)
	if err != nil {
		return nil, err
	}
	if len(events) == 0 {
		if archived, ok := t.archivedEvents(runID, after, 500); ok {
			return archived, nil
		}
	}
	return events, nil
}

// EventsByType lists all events of one type for a run in sequence order.
func (t *Tx) EventsByType(runID, kind string) ([]conversation.Event, error) {
	events, err := list[conversation.Event](t, "SELECT body FROM events WHERE run_id=? AND type=? ORDER BY seq", runID, kind)
	if err != nil {
		return nil, err
	}
	if len(events) == 0 {
		if archived, ok := t.archivedEventsByType(runID, kind); ok {
			return archived, nil
		}
	}
	return events, nil
}

// Cursor reads the latest committed event sequence.
func (t *Tx) Cursor(runID string) (int64, error) {
	var v int64
	err := t.tx.QueryRowContext(t.ctx, "SELECT COALESCE(MAX(seq),0) FROM events WHERE run_id=?", runID).Scan(&v)
	if err != nil {
		return 0, err
	}
	if v == 0 {
		if archived, ok := t.archivedCursor(runID); ok {
			return archived, nil
		}
	}
	return v, nil
}

// SaveSource creates an immutable evidence capture.
func (t *Tx) SaveSource(v conversation.Source) error {
	if err := t.exec("INSERT INTO sources(id,workspace_id,thread_id,run_id,body) VALUES(?,?,?,?,?)", v.ID, v.WorkspaceID, v.ThreadID, v.RunID, body(v)); err != nil {
		return err
	}
	return t.appendSourceContext(v)
}

// Source reads captured evidence, never the current file or web page.
func (t *Tx) Source(id string) (conversation.Source, error) {
	return get[conversation.Source](t, "SELECT body FROM sources WHERE id=?", id)
}

// Sources returns the evidence available in one conversation.
func (t *Tx) Sources(threadID string) ([]conversation.Source, error) {
	return list[conversation.Source](t, "SELECT body FROM sources WHERE thread_id=? ORDER BY rowid", threadID)
}

// Artifacts returns all immutable versions for a conversation.
func (t *Tx) Artifacts(threadID string) ([]conversation.Artifact, error) {
	return list[conversation.Artifact](t, "SELECT body FROM artifacts WHERE thread_id=? ORDER BY rowid", threadID)
}

// Artifact reads an exact artifact version.
func (t *Tx) Artifact(id string, version int) (conversation.Artifact, error) {
	return get[conversation.Artifact](t, "SELECT body FROM artifacts WHERE id=? AND version=?", id, version)
}

// SaveArtifact creates a version or updates its separate feedback metadata.
func (t *Tx) SaveArtifact(v conversation.Artifact) error {
	old, err := t.Artifact(v.ID, v.Version)
	if err == nil {
		if v.Revision != old.Revision+1 {
			return id.ErrConflict
		}
		old.Revision = v.Revision
		old.Feedback = v.Feedback
		old.FeedbackAt = v.FeedbackAt
		if body(old) != body(v) {
			return errors.New("artifact content versions are immutable")
		}
	} else if !errors.Is(err, ErrNotFound) {
		return err
	}
	return t.exec("INSERT INTO artifacts(id,version,thread_id,run_id,revision,body) VALUES(?,?,?,?,?,?) ON CONFLICT(id,version) DO UPDATE SET revision=excluded.revision,body=excluded.body", v.ID, v.Version, v.ThreadID, v.RunID, v.Revision, body(v))
}

// DeleteThread removes a conversation and everything recorded under it, children first.
func (t *Tx) DeleteThread(threadID string) error {
	if err := t.withdrawMemorySource(threadID); err != nil {
		return err
	}
	var active int
	if err := t.tx.QueryRowContext(t.ctx, "SELECT COUNT(*) FROM tasks WHERE thread_id=? AND status='active'", threadID).Scan(&active); err != nil {
		return err
	}
	if active != 0 {
		return id.ErrConflict
	}
	var pending int
	if err := t.tx.QueryRowContext(t.ctx, "SELECT COUNT(*) FROM effect_records WHERE task_id IN (SELECT id FROM tasks WHERE thread_id=?) AND status IN ('executing','partial','uncertain')", threadID).Scan(&pending); err != nil {
		return err
	}
	if pending != 0 {
		return id.ErrConflict
	}
	monthToRuns := map[string][]string{}
	if rows, err := t.tx.QueryContext(t.ctx, `SELECT id, created_at, COALESCE(json_extract(body,'$.finished_at'),'') FROM runs WHERE thread_id=?`, threadID); err == nil {
		for rows.Next() {
			var rid, createdAt, finishedAt string
			if rows.Scan(&rid, &createdAt, &finishedAt) == nil {
				if month, ok := archiveMonthKey(finishedAt, createdAt); ok {
					monthToRuns[month] = append(monthToRuns[month], rid)
				}
			}
		}
		_ = rows.Close()
	}
	for _, q := range []string{
		"DELETE FROM tool_invocation_admissions WHERE run_id IN (SELECT id FROM runs WHERE thread_id=?)",
		"DELETE FROM tool_permission_requests WHERE thread_id=?",
		"DELETE FROM conversation_grants WHERE thread_id=?",
		"DELETE FROM wakeups WHERE task_id IN (SELECT id FROM tasks WHERE thread_id=?)",
		"DELETE FROM inbox_items WHERE task_id IN (SELECT id FROM tasks WHERE thread_id=?)",
		"DELETE FROM task_action_receipts WHERE task_id IN (SELECT id FROM tasks WHERE thread_id=?)",
		"DELETE FROM task_creation_receipts WHERE task_id IN (SELECT id FROM tasks WHERE thread_id=?)",
		"DELETE FROM questions WHERE task_id IN (SELECT id FROM tasks WHERE thread_id=?)",
		"DELETE FROM effect_records WHERE task_id IN (SELECT id FROM tasks WHERE thread_id=?)",
		"DELETE FROM execution_sessions WHERE thread_id=? OR task_id IN (SELECT id FROM tasks WHERE thread_id=?)",
		"DELETE FROM workspace_executions WHERE thread_id=? OR task_id IN (SELECT id FROM tasks WHERE thread_id=?)",
		"DELETE FROM completion_records WHERE task_id IN (SELECT id FROM tasks WHERE thread_id=?)",
		"DELETE FROM task_dependencies WHERE producer_task_id IN (SELECT id FROM tasks WHERE thread_id=?) OR consumer_task_id IN (SELECT id FROM tasks WHERE thread_id=?)",
		"DELETE FROM read_receipts WHERE manifest_id IN (SELECT id FROM context_manifests WHERE task_id IN (SELECT id FROM tasks WHERE thread_id=?))",
		"DELETE FROM context_scope_entries WHERE manifest_id IN (SELECT id FROM context_manifests WHERE task_id IN (SELECT id FROM tasks WHERE thread_id=?))",
		"DELETE FROM context_manifests WHERE task_id IN (SELECT id FROM tasks WHERE thread_id=?)",
		"DELETE FROM dataset_manifests WHERE task_id IN (SELECT id FROM tasks WHERE thread_id=?)",
		"DELETE FROM task_revisions WHERE task_id IN (SELECT id FROM tasks WHERE thread_id=?)",
		"DELETE FROM budget_accounts WHERE root_task_id IN (SELECT id FROM tasks WHERE thread_id=?)",
		"DELETE FROM tasks WHERE thread_id=?",
		"DELETE FROM events WHERE run_id IN (SELECT id FROM runs WHERE thread_id=?)",
		"DELETE FROM attempts WHERE run_id IN (SELECT id FROM runs WHERE thread_id=?)",
		"DELETE FROM run_claims WHERE run_id IN (SELECT id FROM runs WHERE thread_id=?)",
		"DELETE FROM steps WHERE run_id IN (SELECT id FROM runs WHERE thread_id=?)",
		"DELETE FROM message_chunks WHERE message_id IN (SELECT id FROM messages WHERE thread_id=?)",
		"DELETE FROM messages WHERE thread_id=?",
		"DELETE FROM sources WHERE thread_id=?",
		"DELETE FROM source_imports WHERE thread_id=?",
		"DELETE FROM artifacts WHERE thread_id=?",
		"DELETE FROM runs WHERE thread_id=?",
		"DELETE FROM bootstrap_receipts WHERE thread_id=?",
		"DELETE FROM notifications WHERE thread_id=?",
		"DELETE FROM threads WHERE id=?",
	} {
		args := []any{threadID}
		for range strings.Count(q, "?") - 1 {
			args = append(args, threadID)
		}
		if err := t.exec(q, args...); err != nil {
			return err
		}
	}
	if len(monthToRuns) > 0 && t.writer != nil {
		t.memoryEffects = append(t.memoryEffects, func() {
			t.writer.purgeArchivedRuns(monthToRuns)
		})
	}
	return nil
}

// DeleteWorkspace removes its links and conversations, preserving global members.
func (t *Tx) DeleteWorkspace(workspaceID string) error {
	if err := t.invalidateMemories("revoke", `m.workspace_id=? OR m.id IN (SELECT memory_id FROM memory_recipients WHERE workspace_id=?)`, workspaceID, workspaceID); err != nil {
		return err
	}
	threads, err := t.ThreadsAny(workspaceID)
	if err != nil {
		return err
	}
	for _, th := range threads {
		if err := t.DeleteThread(th.ID); err != nil {
			return err
		}
	}
	for _, q := range []string{
		"DELETE FROM bootstrap_receipts WHERE workspace_id=?",
		"DELETE FROM task_creation_receipts WHERE workspace_id=?",
		"DELETE FROM task_dependencies WHERE consumer_task_id IN (SELECT id FROM tasks WHERE workspace_id=?)",
		"DELETE FROM task_revisions WHERE task_id IN (SELECT id FROM tasks WHERE workspace_id=?)",
		"DELETE FROM budget_accounts WHERE root_task_id IN (SELECT id FROM tasks WHERE workspace_id=?)",
		"DELETE FROM tasks WHERE workspace_id=?",
		"DELETE FROM workspace_members WHERE workspace_id=?",
	} {
		if err := t.exec(q, workspaceID); err != nil {
			return err
		}
	}
	return t.exec("DELETE FROM workspaces WHERE id=?", workspaceID)
}
