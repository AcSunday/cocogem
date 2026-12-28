package sqlite

import (
	"slices"

	"github.com/AcSunday/cocogem/internal/domain/conversation"
	"github.com/AcSunday/cocogem/internal/domain/execution"
	"github.com/AcSunday/cocogem/internal/domain/task"
)

// Only a successful read-only sibling from an explicit retry may supply
// another run's result. Fetch their ancestry once without loading any prompts.
func (t *Tx) deliveryOrigins(scope string) (string, error) {
	type retryContext struct {
		Run   execution.Run    `json:"run"`
		Steps []execution.Step `json:"steps"`
	}
	rows, err := list[retryContext](t, `
	WITH retried AS (
		SELECT DISTINCT task_id FROM runs WHERE task_id IN (SELECT value FROM json_each(?))
		AND status='succeeded' AND json_extract(body,'$.retry_of_step_id')<>''
		AND json_array_length(body,'$.input.targets')>1
	)
	SELECT json_object(
	'run',json_object('id',r.id,'task_id',r.task_id,'thread_id',r.thread_id,'status',r.status,
		'workspace_id',json_extract(r.body,'$.workspace_id'),'budget_account_id',json_extract(r.body,'$.budget_account_id'),
		'task_revision',json_extract(r.body,'$.task_revision'),'evaluation_generation',json_extract(r.body,'$.evaluation_generation'),
		'retry_of_step_id',json_extract(r.body,'$.retry_of_step_id'),
		'input', json_object('targets',json_extract(r.body,'$.input.targets'),'retry_of_run_id',json_extract(r.body,'$.input.retry_of_run_id'))),
	'steps',(SELECT json_group_array(json_object(
		'id',s.id,'run_id',s.run_id,'status',s.status,'read_only',json(case when json_extract(s.body,'$.read_only') then 'true' else 'false' end),
		'retry_of_step_id',json_extract(s.body,'$.retry_of_step_id'),'resource_wait',json_extract(s.body,'$.resource_wait')))
		FROM steps s WHERE s.run_id=r.id))
	FROM runs r JOIN retried ON r.task_id=retried.task_id`, scope)
	if err != nil {
		return "", err
	}
	runs := map[string][]execution.Run{}
	steps := map[string][]execution.Step{}
	retries := map[string][]execution.Step{}
	generation := map[string]int{}
	for _, row := range rows {
		r := row.Run
		runs[r.TaskID] = append(runs[r.TaskID], r)
		steps[r.ID] = row.Steps
		generation[r.ID] = r.EvaluationGeneration
		for _, s := range row.Steps {
			if s.RetryOfStepID != "" {
				retries[r.TaskID] = append(retries[r.TaskID], s)
			}
		}
	}
	var origins [][2]string
	for _, row := range rows {
		r := row.Run
		if r.Status != "succeeded" || r.RetryOfStepID == "" || r.Input.RetryOfRunID == "" || len(r.Input.Targets) < 2 {
			continue
		}
		peers, err := resolveRetryPeers(r, runs[r.TaskID], func(root string) ([]execution.Step, error) {
			return slices.Clone(steps[root]), nil
		}, func() ([]execution.Step, error) { return retries[r.TaskID], nil })
		if err != nil {
			continue
		}
		for _, peer := range peers {
			if peer.Status == "succeeded" && peer.ReadOnly && peer.RunID != r.ID && generation[peer.RunID] == r.EvaluationGeneration {
				origins = append(origins, [2]string{r.ID, peer.RunID})
			}
		}
	}
	return body(origins), nil
}

const deliveryOriginsCTE = `origins(run_id,source_id) AS (
	SELECT json_extract(value,'$[0]'),json_extract(value,'$[1]') FROM json_each(?)
	WHERE value IS NOT NULL)`
const deliveryReplyOrigin = `(m.run_id=r.id OR EXISTS (SELECT 1 FROM origins WHERE run_id=r.id AND source_id=m.run_id))`
const deliveryArtifactOrigin = `(a.run_id=r.id OR EXISTS (SELECT 1 FROM origins WHERE run_id=r.id AND source_id=a.run_id))`

func (t *Tx) TaskDeliveryEvidence(row task.Task) ([]conversation.Artifact, []conversation.Message, error) {
	origins, err := t.deliveryOrigins(body([]string{row.ID}))
	if err != nil {
		return nil, nil, err
	}
	artifacts, err := list[conversation.Artifact](t, `WITH `+deliveryOriginsCTE+`
	SELECT a.body FROM runs r JOIN json_each(r.body,'$.delivery.artifact_refs') d
	JOIN artifacts a ON a.id=json_extract(d.value,'$.id') AND a.version=json_extract(d.value,'$.version')
	WHERE r.task_id=? AND r.status='succeeded' AND a.thread_id=? AND a.thread_id=r.thread_id AND `+deliveryArtifactOrigin+`
	GROUP BY a.id,a.version ORDER BY min(rtrim(r.created_at,'Z')),r.id,d.key`, origins, row.ID, row.ThreadID)
	if err != nil {
		return nil, nil, err
	}
	messages, err := list[conversation.Message](t, `WITH `+deliveryOriginsCTE+`
	SELECT m.body FROM runs r JOIN json_each(r.body,'$.delivery.message_ids') d CROSS JOIN messages m ON m.id=d.value
	WHERE r.task_id=? AND r.status='succeeded' AND m.thread_id=? AND m.thread_id=r.thread_id AND `+deliveryReplyOrigin+`
	GROUP BY m.id ORDER BY min(rtrim(r.created_at,'Z')),r.id,d.key`, origins, row.ID, row.ThreadID)
	return artifacts, messages, err
}
