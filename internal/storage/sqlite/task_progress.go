package sqlite

import (
	"github.com/AcSunday/cocogem/internal/domain/execution"
	"github.com/AcSunday/cocogem/internal/domain/task"
)

// TaskTree returns the selected objective first, followed by its descendants.
func (t *Tx) TaskTree(id string) ([]task.Task, error) {
	return list[task.Task](t, `WITH RECURSIVE tree(id,workspace_id) AS (
		SELECT id,workspace_id FROM tasks WHERE id=?
		UNION
		SELECT c.id,c.workspace_id FROM tree p JOIN tasks c ON c.parent_id=p.id AND c.workspace_id=p.workspace_id
	) SELECT t.body FROM tree JOIN tasks t USING(id) ORDER BY t.id<>?,t.id`, id, id)
}

type TaskSettlement struct {
	Status               string `json:"status"`
	CurrentRevision      int    `json:"current_revision"`
	EvaluationGeneration int    `json:"evaluation_generation"`
	Running              int    `json:"running"`
	RunStatus            string `json:"run_status"`
	RunRevision          int    `json:"run_revision"`
	RunGeneration        int    `json:"run_generation"`
}

type TaskSnapshot struct {
	CapturedSources   int               `json:"captured_sources"`
	Settlement        TaskSettlement    `json:"settlement"`
	ExpectedArtifacts int               `json:"expected_artifacts"`
	ExpectedReplies   int               `json:"expected_replies"`
	Revision          task.TaskRevision `json:"revision"`
	Run               execution.Run     `json:"run"`
	Replies           int               `json:"replies"`
	BaseOID           string            `json:"base_oid"`
}

type TaskStep struct {
	TaskID     string         `json:"task_id"`
	Revision   int            `json:"revision"`
	Generation int            `json:"generation"`
	Step       execution.Step `json:"step"`
}

type TaskArtifact struct {
	TaskID     string `json:"task_id"`
	RunID      string `json:"run_id"`
	ID         string `json:"id"`
	Version    int    `json:"version"`
	Type       string `json:"type"`
	Title      string `json:"title"`
	Status     string `json:"status"`
	Finding    string `json:"finding"`
	Limitation string `json:"limitation"`
}

type TaskPermission struct {
	TaskID    string `json:"task_id"`
	CreatedAt string `json:"created_at"`
}

type TaskBoardData struct {
	Snapshots   []TaskSnapshot
	Budgets     []task.BudgetAccount
	Completions []task.CompletionRecord
	Questions   []task.Question
	Requests    []TaskPermission
	Executions  []execution.WorkspaceExecution
	Steps       []TaskStep
	Artifacts   []TaskArtifact
}

// TaskBoardData scopes every read to the same IDs, without SQLite's host parameter limit.
func (t *Tx) TaskBoardData(tasks []task.Task, history bool) (TaskBoardData, error) {
	var data TaskBoardData
	ids := make([]string, len(tasks))
	for i, row := range tasks {
		ids[i] = row.ID
	}
	scope := body(ids)
	var err error
	origins, err := t.deliveryOrigins(scope)
	if err != nil {
		return data, err
	}
	data.Snapshots, err = list[TaskSnapshot](t, taskSnapshotQuery, origins, scope)
	if err != nil {
		return data, err
	}
	data.Budgets, err = list[task.BudgetAccount](t, `SELECT body FROM budget_accounts WHERE id IN (
		SELECT budget_account_id FROM tasks WHERE id IN (SELECT value FROM json_each(?)))`, scope)
	if err != nil {
		return data, err
	}
	for i := range data.Budgets {
		data.Budgets[i].Policy = task.NormalizeBudgetPolicy(data.Budgets[i].Policy)
	}
	data.Completions, err = list[task.CompletionRecord](t, `SELECT body FROM completion_records
		WHERE task_id IN (SELECT value FROM json_each(?)) ORDER BY rowid`, scope)
	if err != nil {
		return data, err
	}
	data.Questions, err = list[task.Question](t, `SELECT q.body FROM questions q JOIN tasks t ON t.id=q.task_id
		WHERE q.status='open' AND q.task_revision=t.current_revision AND t.status NOT IN ('completed','canceled')
		AND t.id IN (SELECT value FROM json_each(?)) ORDER BY q.rowid`, scope)
	if err != nil {
		return data, err
	}
	data.Requests, err = list[TaskPermission](t, `SELECT json_object('task_id',t.id,'created_at',p.created_at) FROM tool_permission_requests p
		JOIN runs r ON r.id=p.run_id JOIN tasks t ON t.id=r.task_id OR (r.task_id='' AND t.thread_id=p.thread_id)
		WHERE p.status='pending' AND t.id IN (SELECT value FROM json_each(?))
		AND p.thread_id=t.thread_id AND r.thread_id=t.thread_id
		AND coalesce(json_extract(r.body,'$.task_revision'),t.current_revision)=t.current_revision
		AND coalesce(json_extract(r.body,'$.evaluation_generation'),t.evaluation_generation)=t.evaluation_generation
		AND t.status NOT IN ('completed','canceled') ORDER BY rtrim(p.created_at,'Z'),p.id`, scope)
	if err != nil {
		return data, err
	}
	data.Executions, err = list[execution.WorkspaceExecution](t, `WITH scope AS (
		SELECT id,continuity_scope_id FROM tasks WHERE id IN (SELECT value FROM json_each(?))
	) SELECT json_object('id',id,'task_id',task_id,'continuity_scope_id',continuity_scope_id,'path',json_extract(body,'$.path'))
		FROM workspace_executions WHERE (task_id IN (SELECT id FROM scope)
			OR continuity_scope_id IN (SELECT continuity_scope_id FROM scope WHERE continuity_scope_id<>''))
		AND status IN ('active','completed','uncertain') AND kind<>'verify_dir' ORDER BY rowid`, scope)
	if err != nil {
		return data, err
	}
	data.Steps, err = list[TaskStep](t, taskStepsQuery, scope, history)
	if err != nil {
		return data, err
	}
	data.Artifacts, err = list[TaskArtifact](t, taskArtifactsQuery, origins, scope)
	return data, err
}

const settlementFields = `json_object('status',t.status,'current_revision',t.current_revision,'evaluation_generation',t.evaluation_generation,
	'running',coalesce(json_extract(t.body,'$.automation.phase'),'')='verifying' OR coalesce(json_extract(t.body,'$.current_run_id'),'')<>'' OR EXISTS(
		SELECT 1 FROM runs a WHERE a.task_id=t.id AND a.status IN ('queued','running','canceling')),
	'run_status',r.status,'run_revision',json_extract(r.body,'$.task_revision'),'run_generation',json_extract(r.body,'$.evaluation_generation'))`

// A queued check withdrawn before its first step has no outcome and must
// not hide the original delivery or prevent the user accepting it.
// UTC timestamps use variable fractional precision. Strip Z so .77 sorts before .771.
const latestTaskResult = `(SELECT id FROM runs WHERE task_id=t.id
	AND NOT (status='canceled' AND coalesce(json_extract(body,'$.reservation_release_reason'),'')='review_withdrawn')
	ORDER BY rtrim(created_at,'Z') DESC,id DESC LIMIT 1)`

func (t *Tx) TaskSettlements(ids []string) ([]TaskSettlement, error) {
	return list[TaskSettlement](t, `SELECT `+settlementFields+` FROM tasks t
		LEFT JOIN runs r ON r.id=`+latestTaskResult+`
		WHERE t.id IN (SELECT value FROM json_each(?))`, body(ids))
}

// Keep the delivered IDs on the outside of the join. Otherwise SQLite
// can walk the entire thread once per task, even for an empty delivery.
const taskSnapshotQuery = `WITH ` + deliveryOriginsCTE + `
SELECT json_object(
	'revision',json(v.body),'settlement',` + settlementFields + `,
	'run',json_object('id',r.id,'task_id',r.task_id,'thread_id',r.thread_id,'status',r.status,'created_at',r.created_at,
		'task_revision',json_extract(r.body,'$.task_revision'),'evaluation_generation',json_extract(r.body,'$.evaluation_generation'),
		'automatic_continuation',json(CASE WHEN coalesce(json_extract(r.body,'$.automatic_continuation'),0) THEN 'true' ELSE 'false' END),'input',json_object('artifact_refs',json_extract(r.body,'$.input.artifact_refs')),
		'failure_kind',json_extract(r.body,'$.failure_kind'),'error',json_extract(r.body,'$.error'),
		'started_at',json_extract(r.body,'$.started_at'),'finished_at',json_extract(r.body,'$.finished_at'),
		'execution_ref',json_extract(r.body,'$.execution_ref'),'structured_delivery',json_extract(r.body,'$.structured_delivery')),
	'base_oid',json_extract(e.body,'$.base_revision'),
	'captured_sources',CASE WHEN r.status='running' AND json_extract(t.body,'$.change_target') IS NULL
	AND (json_extract(r.body,'$.input.research_scope') IN ('given_sources','web_discovery')
		OR EXISTS (SELECT 1 FROM steps step WHERE step.run_id=r.id AND step.status='running'
			AND json_extract(step.body,'$.role')='researcher')) THEN (
		SELECT count(DISTINCT nullif(json_extract(s.body,'$.content_digest'),''))
		FROM sources s WHERE s.run_id=r.id AND s.thread_id=t.thread_id AND s.workspace_id=t.workspace_id
		AND json_extract(s.body,'$.kind') IN ('web','html','csv','tsv','pdf','docx','xlsx','pptx','doc','rtf','odt','wordml','webarchive','file','native_file')
		AND coalesce(json_extract(s.body,'$.audience'),'') IN ('','public')
		AND NOT coalesce(json_extract(s.body,'$.timed_out'),0) AND NOT coalesce(json_extract(s.body,'$.truncated'),0)
		AND coalesce(json_extract(s.body,'$.parse_error'),'')='' AND trim(json_extract(s.body,'$.content'))<>''
	) END,
	'expected_replies',json_array_length(r.body,'$.delivery.message_ids'),
	'expected_artifacts',json_array_length(r.body,'$.delivery.artifact_refs'),
	'replies',(
		SELECT count(*) FROM json_each(r.body,'$.delivery.message_ids') d CROSS JOIN messages m ON m.id=d.value
		WHERE m.thread_id=t.thread_id AND ` + deliveryReplyOrigin + ` AND json_extract(m.body,'$.status')='completed'
		AND json_extract(m.body,'$.role')='assistant'
	))
FROM tasks t
JOIN task_revisions v ON v.task_id=t.id AND v.revision=t.current_revision
LEFT JOIN runs r ON r.id=` + latestTaskResult + `
LEFT JOIN workspace_executions e ON e.id=json_extract(r.body,'$.execution_ref') AND e.task_id=t.id
WHERE t.id IN (SELECT value FROM json_each(?))`

const taskStepsQuery = `
SELECT json_object(
	'task_id',r.task_id,'revision',json_extract(r.body,'$.task_revision'),
	'generation',json_extract(r.body,'$.evaluation_generation'),
	'step',json_remove(s.body,'$.instruction','$.context_refs','$.depends_on','$.resource_wait','$.error','$.reassignment','$.visible_to'))
FROM tasks t JOIN runs r ON r.task_id=t.id AND r.thread_id=t.thread_id JOIN steps s ON s.run_id=r.id
WHERE t.id IN (SELECT value FROM json_each(?))
AND (? OR (json_extract(r.body,'$.task_revision')=t.current_revision AND json_extract(r.body,'$.evaluation_generation')=t.evaluation_generation))
AND (s.status='running' OR json_extract(s.body,'$.role') IN ('qa','reviewer','critic')
	OR (s.status='succeeded' AND NOT coalesce(json_extract(s.body,'$.read_only'),0)))
ORDER BY t.id,rtrim(r.created_at,'Z'),r.id,s.position`

const taskArtifactsQuery = `
WITH ` + deliveryOriginsCTE + `, current_runs AS (
	SELECT r.id,r.task_id,r.thread_id,r.status,r.created_at,r.body
	FROM tasks t JOIN runs r ON r.task_id=t.id AND r.thread_id=t.thread_id
	WHERE t.id IN (SELECT value FROM json_each(?)) AND r.status IN ('running','succeeded')
	AND json_extract(r.body,'$.task_revision')=t.current_revision
	AND json_extract(r.body,'$.evaluation_generation')=t.evaluation_generation
), results AS (
	SELECT r.task_id,r.id AS run_id,r.created_at,a.id,a.version,a.body,'delivered' AS state,a.thread_id
	FROM current_runs r JOIN json_each(r.body,'$.delivery.artifact_refs') d
	JOIN artifacts a ON a.id=json_extract(d.value,'$.id') AND a.version=json_extract(d.value,'$.version')
	WHERE r.status='succeeded' AND ` + deliveryArtifactOrigin + ` AND a.thread_id=r.thread_id
	UNION ALL
	SELECT r.task_id,r.id,r.created_at,a.id,a.version,a.body,'draft',a.thread_id
	FROM current_runs r JOIN artifacts a ON a.run_id=r.id AND a.thread_id=r.thread_id
	WHERE r.status='running'
)
SELECT json_object('task_id',task_id,'run_id',run_id,'id',id,'version',version,'status',state,
	'type',json_extract(body,'$.type'),'title',json_extract(body,'$.title'),
	'limitation',CASE WHEN state='delivered' AND json_extract(body,'$.type')='research_report'
		THEN substr(json_extract(body,'$.limitations[0]'),1,200) END,
	'finding',CASE WHEN state='delivered' AND json_extract(body,'$.findings[0].status') IN ('supported','confirmed')
		AND json_array_length(body,'$.findings[0].source_ids')>0
		AND NOT EXISTS (
			SELECT 1 FROM json_each(results.body,'$.findings[0].source_ids') ref
			LEFT JOIN sources s ON s.id=ref.value AND s.thread_id=results.thread_id
			WHERE s.id IS NULL OR json_extract(s.body,'$.kind') IN ('search_snippet','native_web')
				OR coalesce(json_extract(s.body,'$.parse_error'),'')<>'' OR coalesce(json_extract(s.body,'$.timed_out'),0)
				OR trim(coalesce(json_extract(s.body,'$.content'),''))=''
		) THEN substr(json_extract(body,'$.findings[0].title'),1,200) END)
FROM results ORDER BY task_id,rtrim(created_at,'Z') DESC,run_id DESC,version DESC,id`
