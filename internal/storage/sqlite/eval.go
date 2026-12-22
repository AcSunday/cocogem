package sqlite

import (
	"database/sql"
	"errors"

	"github.com/AcSunday/cocogem/internal/domain/eval"
	"github.com/AcSunday/cocogem/internal/domain/id"
)

// ErrEvalConflict indicates stale generation, active batch collision, or idempotency mismatch.
var ErrEvalConflict = errors.New("evaluation state or request conflict")

func (t *Tx) SaveEvalSuite(s eval.Suite) error {
	return t.exec(`INSERT INTO eval_suites(id,workspace_id,name,version,digest,created_at,updated_at,body)
		VALUES(?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET name=excluded.name,version=excluded.version,digest=excluded.digest,
		updated_at=excluded.updated_at,body=excluded.body WHERE eval_suites.workspace_id=excluded.workspace_id`,
		s.ID, s.WorkspaceID, s.Name, s.Version, s.Digest, s.CreatedAt, s.UpdatedAt, body(s))
}

func (t *Tx) EvalSuite(suiteID string) (eval.Suite, error) {
	return get[eval.Suite](t, `SELECT body FROM eval_suites WHERE id=?`, suiteID)
}

func (t *Tx) EvalSuites(workspaceID string) ([]eval.Suite, error) {
	items, err := list[eval.Suite](t, `SELECT body FROM eval_suites WHERE workspace_id=? ORDER BY updated_at DESC, id DESC`, workspaceID)
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []eval.Suite{}
	}
	return items, nil
}

func (t *Tx) EvalRequest(workspaceID, requestID, digest string) (string, error) {
	var batchID, stored string
	err := t.tx.QueryRowContext(t.ctx, `SELECT batch_id,request_digest FROM eval_requests WHERE workspace_id=? AND request_id=?`, workspaceID, requestID).Scan(&batchID, &stored)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if stored != digest {
		return "", ErrEvalConflict
	}
	return batchID, nil
}

func evalBatchBody(b eval.Batch) string {
	b.Assignments = nil
	b.Generation = 0
	return body(b)
}

func (t *Tx) InsertEvalBatch(b eval.Batch, requestID, requestDigest string) error {
	if b.WorkspaceID == "" || b.SuiteID == "" || len(b.Assignments) == 0 || b.Generation != 1 || b.State != "queued" {
		return ErrEvalConflict
	}
	if err := t.exec(`INSERT INTO eval_batches(id,workspace_id,suite_id,suite_digest,generation,state,created_at,updated_at,body)
		VALUES(?,?,?,?,?,?,?,?,?)`,
		b.ID, b.WorkspaceID, b.SuiteID, b.SuiteDigest, b.Generation, b.State, b.CreatedAt, b.UpdatedAt, evalBatchBody(b)); err != nil {
		return err
	}
	for i, a := range b.Assignments {
		if err := t.exec(`INSERT INTO eval_assignments(batch_id,case_id,position,body) VALUES(?,?,?,?)`,
			b.ID, a.CaseID, i, body(a)); err != nil {
			return err
		}
	}
	if requestID != "" {
		return t.exec(`INSERT INTO eval_requests(workspace_id,request_id,request_digest,batch_id) VALUES(?,?,?,?)`,
			b.WorkspaceID, requestID, requestDigest, b.ID)
	}
	return nil
}

func (t *Tx) EvalBatch(batchID string) (eval.Batch, error) {
	b, err := get[eval.Batch](t, `SELECT json_set(body,'$.generation',generation,'$.state',state) FROM eval_batches WHERE id=?`, batchID)
	if err != nil {
		return b, err
	}
	b.Assignments, err = list[eval.Assignment](t, `SELECT body FROM eval_assignments WHERE batch_id=? ORDER BY position ASC`, batchID)
	if err != nil {
		return b, err
	}
	if b.Assignments == nil {
		b.Assignments = []eval.Assignment{}
	}
	return b, nil
}

func (t *Tx) EvalBatches(workspaceID string) ([]eval.Batch, error) {
	ids, err := list[string](t, `SELECT json_quote(id) FROM eval_batches WHERE workspace_id=? ORDER BY created_at DESC, id DESC`, workspaceID)
	if err != nil {
		return nil, err
	}
	out := make([]eval.Batch, 0, len(ids))
	for _, batchID := range ids {
		b, err := t.EvalBatch(batchID)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, nil
}

func (t *Tx) SaveEvalBatch(b *eval.Batch) error {
	for i, a := range b.Assignments {
		res, err := t.tx.ExecContext(t.ctx, `UPDATE eval_assignments SET body=? WHERE batch_id=? AND case_id=? AND position=?`,
			body(a), b.ID, a.CaseID, i)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return ErrEvalConflict
		}
	}
	res, err := t.tx.ExecContext(t.ctx, `UPDATE eval_batches SET generation=generation+1,state=?,updated_at=?,body=? WHERE id=? AND generation=?`,
		b.State, b.UpdatedAt, evalBatchBody(*b), b.ID, b.Generation)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return ErrEvalConflict
	}
	b.Generation++
	return nil
}

func (t *Tx) ClaimNextEvalBatch() (eval.Batch, bool, error) {
	var batchID string
	err := t.tx.QueryRowContext(t.ctx, `SELECT id FROM eval_batches WHERE state='queued' ORDER BY created_at ASC, id ASC LIMIT 1`).Scan(&batchID)
	if errors.Is(err, sql.ErrNoRows) {
		return eval.Batch{}, false, nil
	}
	if err != nil {
		return eval.Batch{}, false, err
	}
	b, err := t.EvalBatch(batchID)
	if err != nil {
		return eval.Batch{}, false, err
	}
	b.State = "running"
	b.UpdatedAt = id.Now()
	if err := t.SaveEvalBatch(&b); err != nil {
		return eval.Batch{}, false, err
	}
	return b, true, nil
}

func (t *Tx) RecoverInterruptedEvalBatches() (int, error) {
	ids, err := list[string](t, `SELECT json_quote(id) FROM eval_batches WHERE state='running' ORDER BY created_at ASC, id ASC`)
	if err != nil {
		return 0, err
	}
	now := id.Now()
	for _, batchID := range ids {
		b, err := t.EvalBatch(batchID)
		if err != nil {
			return 0, err
		}
		for i := range b.Assignments {
			if b.Assignments[i].Status == "pending" || b.Assignments[i].Status == "running" {
				b.Assignments[i].Status = "interrupted"
				b.Assignments[i].Reason = "server_restarted"
			}
		}
		b.State = "incomplete"
		b.Error = "server restarted while batch was running"
		b.UpdatedAt = now
		b.FinishedAt = now
		if err := t.SaveEvalBatch(&b); err != nil {
			return 0, err
		}
	}
	return len(ids), nil
}
