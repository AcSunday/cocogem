package sqlite

import (
	"encoding/json"
	"errors"

	"github.com/AcSunday/cocogem/internal/domain/execution"
)

// InsertAttemptInput belongs to the same transaction as the initial attempt.
func (t *Tx) InsertAttemptInput(in execution.AttemptInput) error {
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	return t.exec(`INSERT INTO attempt_inputs(attempt_id,plan_digest,template_ref,policy_digest,dispatch_state,body)
 VALUES(?,?,?,?,'prepared',?)`, in.AttemptID, in.PlanDigest, in.TemplateRef, in.PolicyDigest, string(b))
}

// RecordDispatch appends in call order. A crash before acknowledgement leaves
// an unknown submission, never grounds for replay.
func (t *Tx) RecordDispatch(attemptID string, number int, receipt execution.DispatchReceipt) error {
	in, err := get[execution.AttemptInput](t, "SELECT body FROM attempt_inputs WHERE attempt_id=?", attemptID)
	if err != nil {
		return err
	}
	if number != len(in.Dispatches)+1 {
		return errors.New("unexpected dispatch number")
	}
	in.Dispatches = append(in.Dispatches, receipt)
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	return t.exec("UPDATE attempt_inputs SET dispatch_state=?,body=? WHERE attempt_id=?", receipt.State, string(body), attemptID)
}

// UpdateDispatch accepts events only for the current, unfinished invocation.
func (t *Tx) UpdateDispatch(attemptID string, number int, update func(*execution.DispatchReceipt)) error {
	d, err := get[execution.DispatchReceipt](t, `SELECT json_extract(body,'$.dispatches[#-1]') FROM attempt_inputs
 WHERE attempt_id=? AND json_array_length(body,'$.dispatches')=? AND dispatch_state='unknown'`, attemptID, number)
	if err != nil {
		return err
	}
	if d.FinishedAt != "" {
		return errors.New("dispatch already finished")
	}
	update(&d)
	body, err := json.Marshal(d)
	if err != nil {
		return err
	}
	return t.exec(`UPDATE attempt_inputs SET dispatch_state=?,body=json_set(body,'$.dispatches[#-1]',json(?))
 WHERE attempt_id=?`, d.State, string(body), attemptID)
}

func (t *Tx) AttemptInputs(runID string) ([]execution.AttemptInput, error) {
	return list[execution.AttemptInput](t, `SELECT i.body FROM attempts a JOIN attempt_inputs i ON a.id=i.attempt_id WHERE a.run_id=?`, runID)
}

func (t *Tx) InsertOutcome(runID string, fact execution.Outcome) error {
	if fact.Evidence == nil || fact.Evidence.ID == "" {
		return errors.New("missing outcome source")
	}
	body, err := json.Marshal(fact)
	if err != nil {
		return err
	}
	return t.exec(`INSERT INTO outcome_facts(run_id,kind,source_id,subject_digest,body) VALUES(?,?,?,?,?)
 ON CONFLICT(run_id,kind,source_id,subject_digest) DO NOTHING`, runID, fact.Kind, fact.Evidence.ID, fact.SubjectDigest, string(body))
}

func (t *Tx) Outcomes(runID string) ([]execution.Outcome, error) {
	return list[execution.Outcome](t, "SELECT body FROM outcome_facts WHERE run_id=? ORDER BY rowid", runID)
}

func (t *Tx) InstructionID(runID string) (string, error) {
	var id string
	err := t.tx.QueryRowContext(t.ctx, `SELECT COALESCE((SELECT id FROM messages WHERE run_id=? AND json_extract(body,'$.role')='user' ORDER BY position LIMIT 1),'')`, runID).Scan(&id)
	return id, err
}
