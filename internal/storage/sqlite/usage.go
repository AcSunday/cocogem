package sqlite

import (
	"strings"

	"github.com/AcSunday/cocogem/internal/domain/task"
)

// QuotaWaits returns persisted ResourceWait payloads for active waiting tasks
// in one query without per-task lookups.
func (t *Tx) QuotaWaits(workspaceID string) ([]task.ResourceWait, error) {
	return list[task.ResourceWait](t, `SELECT json_extract(t.body,'$.resource_wait')
		FROM tasks t JOIN threads th ON th.id=t.thread_id
		WHERE t.status='waiting' AND t.waiting_reason IN ('quota','quota_exhausted')
		AND COALESCE(th.deleted_at,'')='' AND (?='' OR t.workspace_id=?)
		AND json_type(t.body,'$.resource_wait')='object' ORDER BY t.updated_at DESC, t.id`, workspaceID, workspaceID)
}

// UsageAttemptRow is a lightweight projection of one attempt joined with its
// run, step, thread and task metadata for usage reporting, read purely from
// indexed SQL columns without JSON extraction.
type UsageAttemptRow struct {
	RootTaskID          string
	AttemptID           string
	RunID               string
	StepID              string
	Status              string
	Executor            string
	Model               string
	ResolvedModel       string
	UsageKnown          bool
	UsageCompleteness   string
	InputTokens         int64
	OutputTokens        int64
	CacheReadTokens     int64
	CacheCreationTokens int64
	ReportedCostUSD     float64
	CostKnown           bool
	StartedAt           string
	FinishedAt          string
	WorkspaceID         string
	ThreadID            string
	TaskID              string
	AgentID             string
	AgentName           string
	ThreadTitle         string
	ThreadDeletedAt     string
	TaskTitle           string
}

// UsageAttemptFilter pushes workspace, executor, agent and lower-bound time
// filters directly into SQL indexes.
type UsageAttemptFilter struct {
	WorkspaceID string
	Executor    string
	AgentID     string
	Since       string
}

// UsageCatalog carries the filter dropdown metadata (workspaces, global
// members, distinct executors) retrieved in one bounded SQL query.
type UsageCatalog struct {
	HasTaskRuns bool
	Workspaces  map[string]string
	Members     map[string]string
	Executors   []string
}

// UsageMetadata reads workspace names, global agent display names and distinct
// recorded attempt executors in one SQL round-trip.
func (t *Tx) UsageMetadata(workspaceID string) (UsageCatalog, error) {
	if t.queries != nil {
		t.queries.Add(1)
	}
	out := UsageCatalog{
		Workspaces: map[string]string{},
		Members:    map[string]string{},
		Executors:  []string{},
	}
	const query = `
		SELECT 'workspace', id, name FROM workspaces
		UNION ALL
		SELECT 'agent', id, display_name FROM global_agents
		UNION ALL
		SELECT 'executor', executor, '' FROM (SELECT DISTINCT executor FROM attempts WHERE executor <> '' ORDER BY executor)
		UNION ALL
		SELECT 'started', '', '' WHERE EXISTS (
			SELECT 1 FROM runs WHERE task_id > '' AND (?='' OR workspace_id=?)
		)
	`
	rows, err := t.tx.QueryContext(t.ctx, query, workspaceID, workspaceID)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, key, label string
		if err := rows.Scan(&kind, &key, &label); err != nil {
			return out, err
		}
		switch kind {
		case "started":
			out.HasTaskRuns = true
		case "workspace":
			out.Workspaces[key] = label
		case "agent":
			out.Members[key] = label
		case "executor":
			out.Executors = append(out.Executors, key)
		}
	}
	return out, rows.Err()
}

// UsageAttempts reads persisted attempts matching filter using indexed SQL
// columns directly (no per-row json_extract scans).
func (t *Tx) UsageAttempts(filter UsageAttemptFilter) ([]UsageAttemptRow, error) {
	if t.queries != nil {
		t.queries.Add(1)
	}
	var conds []string
	var args []any
	if filter.WorkspaceID != "" {
		conds = append(conds, "r.workspace_id = ?")
		args = append(args, filter.WorkspaceID)
	}
	if filter.Executor != "" {
		conds = append(conds, "a.executor = ?")
		args = append(args, filter.Executor)
	}
	if filter.AgentID != "" {
		conds = append(conds, "s.agent_id = ?")
		args = append(args, filter.AgentID)
	}
	if filter.Since != "" {
		conds = append(conds, "COALESCE(NULLIF(a.started_at,''), r.created_at) >= ?")
		args = append(args, filter.Since)
	}
	query := `SELECT
		a.id,
		a.run_id,
		a.step_id,
		a.status,
		a.executor,
		a.model,
		a.resolved_model,
		a.usage_known,
		a.usage_completeness,
		a.input_tokens,
		a.output_tokens,
		a.cache_read_tokens,
		a.cache_creation_tokens,
		a.reported_cost_usd,
		a.cost_known,
		COALESCE(NULLIF(a.started_at,''), r.created_at),
		a.finished_at,
		r.workspace_id,
		r.thread_id,
		r.task_id,
		s.agent_id,
		s.agent_name,
		COALESCE(th.title, ''),
		COALESCE(th.deleted_at, ''),
		COALESCE(tk.title, ''), COALESCE(tk.root_task_id, '')
	FROM attempts a
	JOIN runs r ON r.id = a.run_id
	JOIN steps s ON s.id = a.step_id
	LEFT JOIN threads th ON th.id = r.thread_id
	LEFT JOIN tasks tk ON tk.id = r.task_id AND r.task_id <> ''`
	if len(conds) > 0 {
		query += " WHERE " + strings.Join(conds, " AND ")
	}
	query += " ORDER BY COALESCE(NULLIF(a.started_at,''), r.created_at) DESC, a.id DESC"
	rows, err := t.tx.QueryContext(t.ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []UsageAttemptRow{}
	for rows.Next() {
		var row UsageAttemptRow
		var knownInt, costKnownInt int
		if err := rows.Scan(
			&row.AttemptID,
			&row.RunID,
			&row.StepID,
			&row.Status,
			&row.Executor,
			&row.Model,
			&row.ResolvedModel,
			&knownInt,
			&row.UsageCompleteness,
			&row.InputTokens,
			&row.OutputTokens,
			&row.CacheReadTokens,
			&row.CacheCreationTokens,
			&row.ReportedCostUSD,
			&costKnownInt,
			&row.StartedAt,
			&row.FinishedAt,
			&row.WorkspaceID,
			&row.ThreadID,
			&row.TaskID,
			&row.AgentID,
			&row.AgentName,
			&row.ThreadTitle,
			&row.ThreadDeletedAt,
			&row.TaskTitle,
			&row.RootTaskID,
		); err != nil {
			return nil, err
		}
		row.UsageKnown = knownInt != 0
		row.CostKnown = costKnownInt != 0
		out = append(out, row)
	}
	return out, rows.Err()
}
