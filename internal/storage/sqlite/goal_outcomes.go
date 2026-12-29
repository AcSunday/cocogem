package sqlite

// GoalFact rolls up historical interventions across the full task tree while
// keeping the current root judgment separate from superseded decisions.
type GoalFact struct {
	TaskJudgment
	StartedAt       string `json:"started_at"`
	Manual          int    `json:"manual"`
	Rework          int    `json:"rework"`
	AutoAttempt     int    `json:"auto_attempt"`
	MergeAttempt    int    `json:"merge_attempt"`
	Checked         int    `json:"checked"`
	Missed          int    `json:"missed"`
	Decisions       int    `json:"decisions"`
	DecisionSamples int    `json:"decision_samples"`
	DecisionMS      int64  `json:"decision_ms"`
}

// GoalFacts uses the first root run, not the most recent update or a
// descendant's run, for cohort membership. No per-goal or per-child queries.
func (tx *Tx) GoalFacts(workspaceID, since string) ([]GoalFact, error) {
	return list[GoalFact](tx, `
 WITH roots AS (
   SELECT t.id, min(r.created_at) started
   FROM tasks t JOIN runs r ON r.task_id=t.id
   WHERE t.id=t.root_task_id AND (?='' OR t.workspace_id=?)
   GROUP BY t.id HAVING min(r.created_at)>=?
 ), members AS (
   SELECT t.id,t.root_task_id root FROM tasks t JOIN roots g ON t.root_task_id=g.id
 ), flow AS (
   SELECT m.root,r.id,r.task_id,coalesce(json_extract(r.body,'$.automatic_continuation'),0) automatic
   FROM members m JOIN runs r ON r.task_id=m.id
 ), signals(root,kind,ms) AS (
   SELECT m.root,'decision',json_extract(q.body,'$.decision_active_ms')
     FROM members m JOIN questions q ON q.task_id=m.id WHERE q.status='resolved'
   UNION ALL SELECT f.root,'decision',json_extract(p.body,'$.decision_active_ms')
     FROM flow f JOIN tool_permission_requests p ON p.run_id=f.id
     WHERE p.status IN ('allowed_once','allowed_conversation','denied') AND json_extract(p.body,'$.request_id')<>''
   UNION ALL SELECT m.root,'decision',json_extract(c.body,'$.decision_active_ms')
     FROM members m JOIN completion_records c ON c.task_id=m.id
     WHERE json_extract(c.body,'$.evidence_producer')='human_confirmed'
       AND coalesce(json_extract(c.body,'$.via_parent'),0)=0
   UNION ALL SELECT m.root,'manual',NULL FROM members m JOIN completion_records c ON c.task_id=m.id
     WHERE json_extract(c.body,'$.auto_delivery.user_retried')=1
   UNION ALL SELECT m.root,'manual',NULL FROM members m JOIN task_action_receipts a ON a.task_id=m.id
     WHERE json_extract(a.body,'$.action') IN ('pause','resume','cancel')
   UNION ALL SELECT m.root,'manual',NULL FROM members m JOIN inbox_items i ON i.task_id=m.id
   UNION ALL SELECT m.root,'manual',NULL FROM members m JOIN tasks t ON t.id=m.id WHERE json_extract(t.body,'$.pr.draft.user_edited')=1 OR json_extract(t.body,'$.pr.user_pushed')=1
   UNION ALL SELECT g.id,'manual',NULL FROM roots g JOIN budget_accounts b ON b.root_task_id=g.id WHERE json_extract(b.body,'$.sources.max_handoffs')='task'
   UNION ALL SELECT root,'manual',NULL FROM flow WHERE automatic=0 GROUP BY root HAVING count(*)>1 OR max(task_id<>root)
   UNION ALL SELECT f.root,'rework',NULL FROM flow f JOIN steps s ON s.run_id=f.id
     WHERE json_extract(s.body,'$.review_verdict')='changes_requested'
   UNION ALL SELECT m.root,'rework',NULL FROM members m JOIN completion_records c ON c.task_id=m.id
     WHERE json_extract(c.body,'$.evidence_producer')='human_confirmed'
       AND EXISTS (SELECT 1 FROM json_each(c.body,'$.results') WHERE json_extract(value,'$.result')='failed')
   UNION ALL SELECT g.id,json_extract(c.body,'$.follow_up.outcome'),NULL
     FROM roots g JOIN completion_records c ON c.task_id=g.id
     WHERE json_extract(c.body,'$.follow_up.outcome') IN ('ok','missed')
   UNION ALL SELECT g.id,CASE WHEN EXISTS (SELECT 1 FROM json_each(c.body,'$.auto_delivery.targets') WHERE json_extract(value,'$.action')='merge_pr') THEN 'merge' ELSE 'auto' END,NULL
     FROM roots g JOIN completion_records c ON c.task_id=g.id
     WHERE json_extract(c.body,'$.auto_delivery.automatic')=1 AND json_extract(c.body,'$.evidence_producer')='host_observed'
 ), summary AS (
   SELECT root,max(kind IN ('manual','decision')) manual,max(kind='rework') rework,
     max(kind IN ('auto','merge')) auto,max(kind='merge') merge_attempt,
     max(kind IN ('ok','missed')) checked,max(kind='missed') missed,sum(kind='decision') decisions,
     count(*) FILTER (WHERE ms>0) samples,sum(ms) active_ms
   FROM signals GROUP BY root
 ), latest AS (
   SELECT c.task_id,max(c.rowid) record FROM completion_records c JOIN roots g ON g.id=c.task_id GROUP BY c.task_id
 )
 SELECT json_object('task',json(t.body),'revision',json(v.body),'completion',json(c.body),
   'started_at',g.started,'manual',s.manual,'rework',s.rework,'auto_attempt',s.auto,'merge_attempt',s.merge_attempt,
   'checked',s.checked,'missed',s.missed,'decisions',s.decisions,
   'decision_samples',s.samples,'decision_ms',s.active_ms)
 FROM roots g JOIN tasks t ON t.id=g.id
 LEFT JOIN summary s ON s.root=g.id
 LEFT JOIN latest l ON l.task_id=g.id
 LEFT JOIN completion_records c ON c.rowid=l.record
 LEFT JOIN task_revisions v ON v.task_id=g.id AND v.revision=t.current_revision
 `, workspaceID, workspaceID, since)
}
