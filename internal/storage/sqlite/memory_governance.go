package sqlite

import (
	"database/sql"
	"errors"
	"time"

	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/domain/memory"
)

func (t *Tx) MemoryImpact(memoryID string) (int, int, error) {
	var threads, runs int
	err := t.tx.QueryRowContext(t.ctx, `SELECT count(distinct r.thread_id), count(distinct r.id)
      FROM memory_uses u JOIN attempts a ON a.id=u.attempt_id JOIN runs r ON r.id=a.run_id
      JOIN threads th ON th.id=r.thread_id WHERE u.memory_id=? AND th.deleted_at='' AND th.internal=0`, memoryID).Scan(&threads, &runs)
	return threads, runs, err
}

func (t *Tx) LastMemoryRevision(memoryID string) (int, error) {
	var n int
	err := t.tx.QueryRowContext(t.ctx, `SELECT coalesce(max(rev),0) FROM memory_revisions WHERE memory_id=?`, memoryID).Scan(&n)
	return n, err
}

func (t *Tx) SetMemoryCorrection(m MemoryRecord, creating bool) error {
	var result sql.Result
	var err error
	switch {
	case creating:
		if err := t.InsertMemoryRevision(m); err != nil {
			return err
		}
		result, err = t.tx.ExecContext(t.ctx, `UPDATE memories SET generation=?,pending_rev=?,pending_status='proposed',updated_ns=?
          WHERE id=? AND pending_rev IS NULL AND generation=? AND current_rev IS NOT NULL`, m.Generation, m.Revision, m.UpdatedNS, m.ID, m.Generation-1)
	case m.Status == "active":
		result, err = t.tx.ExecContext(t.ctx, `UPDATE memories SET generation=?,latest_rev=?,current_rev=?,pending_rev=NULL,pending_status=NULL,
          status='active',frozen=0,topic_key=?,condition_key=?,claim_key=?,expires_ns=?,updated_ns=?,approved_ns=?,approved_generation=?
          WHERE id=? AND pending_rev=? AND generation=?`, m.Generation, m.Revision, m.Revision, m.TopicKey, m.ConditionKey, m.ClaimKey, m.ExpiresNS, m.UpdatedNS, m.ApprovedNS, m.Generation, m.ID, m.Revision, m.Generation-1)
	case m.Status == "deferred":
		result, err = t.tx.ExecContext(t.ctx, `UPDATE memories SET generation=?,pending_status='deferred',updated_ns=?
          WHERE id=? AND pending_rev=? AND generation=?`, m.Generation, m.UpdatedNS, m.ID, m.Revision, m.Generation-1)
	case m.Status == "rejected":
		result, err = t.tx.ExecContext(t.ctx, `UPDATE memories SET generation=?,pending_rev=NULL,pending_status=NULL,updated_ns=?
          WHERE id=? AND pending_rev=? AND generation=?`, m.Generation, m.UpdatedNS, m.ID, m.Revision, m.Generation-1)
	default:
		return id.ErrConflict
	}
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return memory.ErrGeneration
	}
	return nil
}

// InvalidateMemory commits an owner-side loss of authority, seals any managed
// sessions that consumed the affected revision, and schedules live cancellation.
func (t *Tx) InvalidateMemory(memoryID string, throughRev int, action string) error {
	return t.ApplyMemoryInvalidation(memoryID, throughRev, action)
}

func (t *Tx) ApplyMemoryInvalidation(memoryID string, throughRev int, action string) error {
	if memoryID == "" || throughRev < 1 {
		return id.ErrConflict
	}
	t.InvalidateMemoryAfterCommit(memoryID, throughRev)
	if err := t.SealSessionsForMemory(memoryID, throughRev); err != nil {
		return err
	}
	switch action {
	case "forget", "delete":
		return t.eraseMemory(memoryID, throughRev)
	case "revoke", "suspend", "correct", "supersede":
		status := "revoked"
		if action == "suspend" {
			status = "suspended"
		}
		// A newly approved replacement is already beyond the cutoff. An
		// earlier snapshot may still point at the revoked revision.
		return t.exec(`UPDATE memories SET generation=generation+1,status=?,frozen=1,
            current_rev=CASE WHEN ?='suspended' THEN current_rev END, updated_ns=?,
            pending_rev=NULL,pending_status=NULL
          WHERE id=? AND latest_rev<=? AND status NOT IN ('revoked','rejected') AND status<>?`,
			status, status, time.Now().UnixNano(), memoryID, throughRev, status)
	default:
		return id.ErrConflict
	}
}

func (t *Tx) sourceKey(threadID, msgID string) (string, error) {
	return t.MemorySourceMAC(id.ContentDigestJSON([]string{"source-v1", "message", threadID, msgID}))
}

func (t *Tx) ForgottenMemorySource(threadID, msgID string) (bool, error) {
	key, err := t.sourceKey(threadID, msgID)
	if err != nil {
		return false, err
	}
	var forgotten bool
	err = t.tx.QueryRowContext(t.ctx, "SELECT EXISTS(SELECT 1 FROM forgotten_memory_sources WHERE source_mac=?)", key).Scan(&forgotten)
	return forgotten, err
}

func (t *Tx) ForgottenReceipt(memoryID string) (MemoryRecord, error) {
	var m MemoryRecord
	err := t.tx.QueryRowContext(t.ctx, `SELECT memory_id,scope_key,through_rev,generation,
      EXISTS(SELECT 1 FROM memory_cleanup WHERE memory_id=?) FROM forgotten_memories WHERE memory_id=?`, memoryID, memoryID).
		Scan(&m.ID, &m.ScopeKey, &m.Revision, &m.Generation, &m.CleanupPending)
	if errors.Is(err, sql.ErrNoRows) {
		return MemoryRecord{}, ErrNotFound
	}
	m.Status = "forgotten"
	return m, err
}

func (t *Tx) forgottenRequestKey(actor, scope, requestID string) (string, error) {
	return t.MemorySourceMAC(id.ContentDigestJSON([]string{"memory-request-v1", actor, scope, requestID}))
}

func (t *Tx) ForgottenRequest(actor, scope, requestID string) (MemoryReceipt, error) {
	var m MemoryReceipt
	key, err := t.forgottenRequestKey(actor, scope, requestID)
	if err != nil {
		return m, err
	}
	err = t.tx.QueryRowContext(t.ctx, `SELECT memory_id,request_digest,action FROM forgotten_requests WHERE request_mac=?`, key).
		Scan(&m.ID, &m.RequestDigest, &m.Action)
	if errors.Is(err, sql.ErrNoRows) {
		return m, ErrNotFound
	}
	return m, err
}

func (t *Tx) eraseMemory(memoryID string, throughRev int) error {
	m, err := t.MemoryRevision(memoryID, 0)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if m.Revision > throughRev {
		return id.ErrConflict
	}
	sourceRows, err := t.tx.QueryContext(t.ctx, `SELECT DISTINCT coalesce(json_extract(payload,'$.source_thread_id'),''), coalesce(json_extract(payload,'$.source_message_id'),'')
		FROM memory_revisions WHERE memory_id=? AND coalesce(json_extract(payload,'$.source_message_id'),'')<>''`, memoryID)
	if err != nil {
		return err
	}
	type sourcePair struct{ threadID, messageID string }
	var sources []sourcePair
	for sourceRows.Next() {
		var p sourcePair
		if err := sourceRows.Scan(&p.threadID, &p.messageID); err != nil {
			sourceRows.Close()
			return err
		}
		sources = append(sources, p)
	}
	if err := sourceRows.Close(); err != nil {
		return err
	}
	if err := sourceRows.Err(); err != nil {
		return err
	}
	for _, s := range sources {
		key, err := t.sourceKey(s.threadID, s.messageID)
		if err != nil {
			return err
		}
		if err := t.exec("INSERT OR IGNORE INTO forgotten_memory_sources(source_mac) VALUES(?)", key); err != nil {
			return err
		}
	}
	rows, err := t.tx.QueryContext(t.ctx, `SELECT actor,scope_key,request_id,request_digest,action FROM learning_decisions
      WHERE subject_type='memory' AND subject_id=?`, memoryID)
	if err != nil {
		return err
	}
	var requests []MemoryReceipt
	for rows.Next() {
		var d MemoryReceipt
		if err := rows.Scan(&d.Actor, &d.ScopeKey, &d.RequestID, &d.RequestDigest, &d.Action); err != nil {
			rows.Close()
			return err
		}
		requests = append(requests, d)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, d := range requests {
		key, err := t.forgottenRequestKey(d.Actor, d.ScopeKey, d.RequestID)
		if err != nil {
			return err
		}
		if err := t.exec("INSERT INTO forgotten_requests(request_mac,request_digest,memory_id,action) VALUES(?,?,?,?)", key, d.RequestDigest, memoryID, d.Action); err != nil {
			return err
		}
	}
	if err := t.exec("INSERT INTO forgotten_memories(memory_id,scope_key,through_rev,generation) VALUES(?,?,?,?)", memoryID, m.ScopeKey, throughRev, m.Generation+1); err != nil {
		return err
	}
	if err := t.exec("INSERT INTO memory_cleanup(memory_id,through_rev) VALUES(?,?)", memoryID, throughRev); err != nil {
		return err
	}
	return t.exec("DELETE FROM memories WHERE id=?", memoryID)
}

func (t *Tx) HasMemoryCleanup() (bool, error) {
	var ok bool
	err := t.tx.QueryRowContext(t.ctx, "SELECT EXISTS(SELECT 1 FROM memory_cleanup)").Scan(&ok)
	return ok, err
}

func (t *Tx) ProcessMemoryCleanup() (bool, error) {
	var memoryID string
	var rev int
	err := t.tx.QueryRowContext(t.ctx, "SELECT memory_id,through_rev FROM memory_cleanup ORDER BY rowid LIMIT 1").Scan(&memoryID, &rev)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	stillActive, err := t.ClearMemoryDerivatives(memoryID, rev)
	if err != nil {
		return false, err
	}
	if stillActive {
		return false, nil
	}
	return true, t.exec("DELETE FROM memory_cleanup WHERE memory_id=? AND through_rev=?", memoryID, rev)
}
