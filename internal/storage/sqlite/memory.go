package sqlite

import (
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/AcSunday/cocogem/internal/domain/memory"
)

// MemoryRecord joins immutable revision data to the mutable owner pointer.
type MemoryRecord struct {
	memory.Entry
	ScopeKey, TopicKey, ConditionKey, ClaimKey string
	SearchHints, DedupeKey, SourceDigest       string
	Bindings                                   map[string]string
	UpdatedNS, ApprovedNS, ExpiresNS           int64
	CurrentRev                                 int
	PendingRev                                 int
	Approved, Frozen                           bool
}

func (t *Tx) InsertMemory(m MemoryRecord) error {
	if err := t.exec(`INSERT INTO memories
        (id,workspace_id,scope_key,kind,topic_key,condition_key,claim_key,generation,status,hard,expires_ns,updated_ns)
        VALUES(?,nullif(?,''),?,?,?,?,?,?,?,?,?,?)`,
		m.ID, m.WorkspaceID, m.ScopeKey, m.Kind, m.TopicKey, m.ConditionKey, m.ClaimKey, m.Generation, m.Status, m.Hard, m.ExpiresNS, m.UpdatedNS); err != nil {
		return err
	}
	return t.InsertMemoryRevision(m)
}

func (t *Tx) InsertMemoryRevision(m MemoryRecord) error {
	if err := t.exec(`INSERT INTO memory_revisions
        (memory_id,rev,parent_rev,evidence_grade,payload,search_hints,digest,dedupe_key,expires_at,author_ref,source_digest,bindings)
        VALUES(?,?,nullif(?,0),?,?,?,?,?,?,?,?,?)`,
		m.ID, m.Revision, m.Revision-1, m.EvidenceGrade, body(m.Entry), m.SearchHints, m.Digest, m.DedupeKey, m.ExpiresAt, m.AuthorID, m.SourceDigest, body(m.Bindings)); err != nil {
		return err
	}
	for w := range m.Bindings {
		for _, a := range m.RecipientIDs {
			if err := t.exec("INSERT INTO memory_recipients(workspace_id,member_id,memory_id,rev) VALUES(?,?,?,?)", w, a, m.ID, m.Revision); err != nil {
				return err
			}
		}
	}
	if m.SourceMessageID != "" {
		return t.exec(`INSERT INTO learning_refs(child_type,child_id,child_rev,relation,source_type,source_id,source_rev,digest,scope_key)
            VALUES('memory',?,?,'evidence','message',?,1,?,?)`, m.ID, m.Revision, m.SourceMessageID, m.SourceDigest, m.ScopeKey)
	}
	return nil
}

func (t *Tx) SetMemoryState(m MemoryRecord) error {
	result, err := t.tx.ExecContext(t.ctx, `UPDATE memories SET generation=?,current_rev=nullif(?,0),
		status=?,frozen=?,updated_ns=?,approved_ns=?,approved_generation=CASE WHEN ?='active' THEN ? ELSE approved_generation END
		WHERE id=? AND latest_rev=? AND generation=?`,
		m.Generation, m.CurrentRev, m.Status, m.Frozen, m.UpdatedNS, m.ApprovedNS, m.Status, m.Generation, m.ID, m.Revision, m.Generation-1)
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

type MemoryReceipt struct {
	Actor, ScopeKey, RequestID, RequestDigest string
	ID, Action, Reason, Status                string
	Expected, Revision, Generation            int
	DecidedNS                                 int64
}

func (t *Tx) RecordMemoryDecision(d MemoryReceipt) error {
	return t.exec(`INSERT INTO learning_decisions
        (subject_type,subject_id,action,actor,scope_key,request_id,request_digest,expected_generation,result_rev,result_generation,result_status,reason_code,decided_ns)
        VALUES('memory',?,?,?,?,?,?,?,?,?,?,?,?)`, d.ID, d.Action, d.Actor, d.ScopeKey, d.RequestID, d.RequestDigest, d.Expected, d.Revision, d.Generation, d.Status, d.Reason, d.DecidedNS)
}

func (t *Tx) MemoryDecision(actor, scope, key string) (MemoryReceipt, error) {
	var d MemoryReceipt
	err := t.tx.QueryRowContext(t.ctx, `SELECT subject_id,request_digest,result_rev,result_generation,result_status FROM learning_decisions
        WHERE actor=? AND scope_key=? AND request_id=? AND subject_type='memory'`, actor, scope, key).
		Scan(&d.ID, &d.RequestDigest, &d.Revision, &d.Generation, &d.Status)
	if errors.Is(err, sql.ErrNoRows) {
		return d, ErrNotFound
	}
	return d, err
}

const memoryColumns = `r.payload,r.bindings,r.source_digest,m.scope_key,m.topic_key,m.condition_key,m.claim_key,m.generation,
 CASE WHEN r.rev=m.pending_rev THEN m.pending_status WHEN r.rev=m.latest_rev THEN m.status
 WHEN EXISTS(SELECT 1 FROM learning_decisions d WHERE d.subject_type='memory' AND d.subject_id=m.id
    AND d.result_rev=r.rev AND d.result_status='rejected') THEN 'rejected' ELSE 'superseded' END,
 m.frozen,coalesce(m.current_rev,0),coalesce(m.pending_rev,0),m.updated_ns,m.approved_ns,m.expires_ns,
 EXISTS(SELECT 1 FROM learning_decisions d WHERE d.subject_type='memory' AND d.subject_id=m.id
     AND d.result_rev=r.rev AND d.result_generation=m.approved_generation AND d.action IN ('approve','resume')
     AND d.actor='user' AND d.result_status='active' AND d.decided_ns=m.approved_ns)`

func scanMemory(row interface{ Scan(...any) error }) (MemoryRecord, error) {
	var r MemoryRecord
	var payload, bindings, status string
	var generation int
	err := row.Scan(&payload, &bindings, &r.SourceDigest, &r.ScopeKey, &r.TopicKey, &r.ConditionKey, &r.ClaimKey, &generation, &status,
		&r.Frozen, &r.CurrentRev, &r.PendingRev, &r.UpdatedNS, &r.ApprovedNS, &r.ExpiresNS, &r.Approved)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	if err = json.Unmarshal([]byte(payload), &r.Entry); err != nil {
		return r, err
	}
	if err = json.Unmarshal([]byte(bindings), &r.Bindings); err != nil {
		return r, err
	}
	r.Generation, r.Status = generation, status
	r.CurrentRevision = r.CurrentRev
	return r, nil
}

func (t *Tx) MemoryRevision(memoryID string, rev int) (MemoryRecord, error) {
	return scanMemory(t.tx.QueryRowContext(t.ctx, `SELECT `+memoryColumns+`
        FROM memories m JOIN memory_revisions r ON r.memory_id=m.id
        WHERE m.id=? AND r.rev=coalesce(nullif(?,0),m.pending_rev,m.latest_rev)`, memoryID, rev))
}

func (t *Tx) DuplicateMemory(key string, now int64) (MemoryRecord, error) {
	return scanMemory(t.tx.QueryRowContext(t.ctx, `SELECT `+memoryColumns+`
        FROM memory_revisions r JOIN memories m ON m.id=r.memory_id AND r.rev=m.latest_rev
        WHERE r.dedupe_key=? AND m.status IN ('proposed','deferred','active','suspended')
        AND (m.expires_ns=0 OR m.expires_ns>?) ORDER BY m.updated_ns DESC LIMIT 1`, key, now))
}

func (t *Tx) MemoryRecipient(memoryID string, rev int, w, a string) (bool, error) {
	var ok bool
	err := t.tx.QueryRowContext(t.ctx, `SELECT EXISTS(SELECT 1 FROM memory_recipients
        WHERE workspace_id=? AND member_id=? AND memory_id=? AND rev=?)`, w, a, memoryID, rev).Scan(&ok)
	return ok, err
}

// MemoryConflict looks only at overlapping audiences. A private proposal may
// never affect a member who cannot see its subject.
func (t *Tx) MemoryConflict(m MemoryRecord, w, a string, now int64) (bool, error) {
	var yes bool
	// Narrow by topic before intersecting recipient lists. Joining the two
	// lists first turns bulk approval into a quadratic scan.
	scope := "o.scope_key=?"
	if m.Hard {
		scope = "(o.scope_key=? OR o.hard=1)"
	}
	err := t.tx.QueryRowContext(t.ctx, `SELECT EXISTS(
        SELECT 1 FROM memories o JOIN memory_revisions v ON v.memory_id=o.id AND v.rev=o.latest_rev
        WHERE v.evidence_grade IN ('observation','verified') AND `+scope+`
        AND (o.status='active' OR v.author_ref='user')
        AND o.kind=? AND o.topic_key=? AND o.condition_key=? AND o.claim_key<>? AND o.id<>?
        AND o.status IN ('proposed','active','deferred') AND (o.expires_ns=0 OR o.expires_ns>?)
        AND EXISTS(
            SELECT 1 FROM memory_recipients x JOIN memory_recipients y
            ON y.memory_id=? AND y.rev=? AND y.workspace_id=x.workspace_id AND y.member_id=x.member_id
            WHERE x.memory_id=o.id AND x.rev=o.latest_rev AND (?='' OR (x.workspace_id=? AND x.member_id=?))
        ))`, m.ScopeKey, m.Kind, m.TopicKey, m.ConditionKey, m.ClaimKey, m.ID, now, m.ID, m.Revision, w, w, a).Scan(&yes)
	return yes, err
}

func (t *Tx) MemorySourceRestricted(threadID, attemptID string) (bool, error) {
	var restricted bool
	err := t.tx.QueryRowContext(t.ctx, `SELECT EXISTS(SELECT 1 FROM tool_permission_requests p
        LEFT JOIN attempts a ON a.id=p.attempt_id WHERE p.thread_id=?
        AND (a.rowid IS NULL OR a.rowid<=(SELECT rowid FROM attempts WHERE id=?))
        AND p.status IN ('allowed_once','allowed_conversation'))`, threadID, attemptID).Scan(&restricted)
	return restricted, err
}

func (t *Tx) MessagePrecedes(inputID, outputID string) (bool, error) {
	var earlier bool
	err := t.tx.QueryRowContext(t.ctx, `SELECT i.position<o.position FROM messages i JOIN messages o ON o.thread_id=i.thread_id
	  WHERE i.id=? AND o.id=?`, inputID, outputID).Scan(&earlier)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrNotFound
	}
	return earlier, err
}
