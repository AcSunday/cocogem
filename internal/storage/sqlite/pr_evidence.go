package sqlite

import (
	"github.com/AcSunday/cocogem/internal/domain/conversation"
	"github.com/AcSunday/cocogem/internal/domain/execution"
)

// TaskEvaluationSteps includes failed runs and pending reviewers across
// retries of the same inputs. A dependency update can leave the revision intact.
func (t *Tx) TaskEvaluationSteps(run execution.Run) ([]execution.Step, error) {
	return list[execution.Step](t, `SELECT s.body FROM runs r JOIN steps s ON s.run_id=r.id
		WHERE r.task_id=? AND COALESCE(json_extract(r.body,'$.task_revision'),0)=?
			AND COALESCE(json_extract(r.body,'$.evaluation_generation'),0)=?
		ORDER BY r.rowid,s.position`, run.TaskID, run.TaskRevision, run.EvaluationGeneration)
}

type PRTestFact struct {
	Receipt       *conversation.TestReceipt
	Command       string
	Target        string
	Outcome       execution.Outcome
	AttemptNumber int
	AttemptStatus string
}

// PRTestFacts starts from captured tests so a missing outcome cannot mask a
// failed rerun. Leave command output in the immutable source.
func (t *Tx) PRTestFacts(run execution.Run) ([]PRTestFact, error) {
	return list[PRTestFact](t, `SELECT json_object(
			'Command',json_extract(s.body,'$.title'), 'Target',json_extract(s.body,'$.path'),
			'Receipt',json_extract(s.body,'$.test_receipt'),
			'Outcome',json(o.body), 'AttemptNumber',a.number, 'AttemptStatus',a.status)
		FROM runs r JOIN sources s ON s.run_id=r.id
		LEFT JOIN outcome_facts o ON o.run_id=r.id AND o.kind='test' AND o.source_id=s.id
		LEFT JOIN attempts a ON a.run_id=r.id AND a.id=json_extract(o.body,'$.attempt_id')
			AND a.step_id=json_extract(s.body,'$.capture_step_id')
		WHERE r.task_id=? AND COALESCE(json_extract(r.body,'$.task_revision'),0)=?
			AND COALESCE(json_extract(r.body,'$.evaluation_generation'),0)=?
			AND json_extract(r.body,'$.execution_ref')=? AND json_extract(s.body,'$.kind')='test'
		ORDER BY s.rowid`, run.TaskID, run.TaskRevision, run.EvaluationGeneration, run.ExecutionRef)
}

// NonIndependentPRMembers keeps observed writers and uncertain attribution
// across retries and input changes for as long as the same candidate is reused.
// A command without a subsequent review snapshot has no before/after proof.
func (t *Tx) NonIndependentPRMembers(run execution.Run) ([]string, error) {
	return list[string](t, `WITH candidate AS (
		SELECT id FROM runs WHERE task_id=? AND json_extract(body,'$.execution_ref')=?
	)
	SELECT json_quote(step.agent_id)
		FROM candidate r JOIN sources s ON s.run_id=r.id
		JOIN steps step ON step.run_id=r.id AND step.id=json_extract(s.body,'$.capture_step_id')
		WHERE json_extract(s.body,'$.kind')='diff' OR (
			json_extract(s.body,'$.kind')='command' AND
			rtrim(coalesce(json_extract(s.body,'$.captured_at'),''),'Z') >=
				rtrim(coalesce(json_extract(step.body,'$.review_evidence.recorded_at'),''),'Z')
		)
	UNION
	SELECT json_quote(json_extract(o.body,'$.judge_id'))
		FROM candidate r JOIN outcome_facts o ON o.run_id=r.id
		WHERE o.kind IN ('qa','review') AND json_extract(o.body,'$.reason')=?`,
		run.TaskID, run.ExecutionRef, execution.ReviewCandidateUnverified)
}
