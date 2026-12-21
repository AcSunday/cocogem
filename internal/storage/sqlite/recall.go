package sqlite

import (
	"context"
	"github.com/AcSunday/cocogem/internal/domain/memory"
	"time"
)

// LimitRead applies the remaining search time to the actual SQLite calls on
// the current snapshot. The caller keeps its original context for receipts.
func (t *Tx) LimitRead(wait time.Duration, read func(*Tx) error) error {
	view := *t
	ctx, cancel := context.WithTimeout(t.ctx, wait)
	defer cancel()
	view.ctx = ctx
	return read(&view)
}

// ThreadMemoryRefs includes interrupted dispatches for which delivery cannot
// be excluded. A missing citation never removes the producer's exposure.
func (t *Tx) ThreadMemoryRefs(threadID string) ([]memory.Use, error) {
	return t.ThreadMemoryRefsThrough(threadID, "")
}

// ThreadMemoryRefsThrough excludes consumers admitted after the original
// producer. A later use must not become an input to its own evidence.
func (t *Tx) ThreadMemoryRefsThrough(threadID, attemptID string) ([]memory.Use, error) {
	return list[memory.Use](t, `SELECT u.body FROM runs r JOIN attempts a ON a.run_id=r.id
 JOIN memory_uses u ON u.attempt_id=a.id
 LEFT JOIN attempt_inputs i ON i.attempt_id=a.id
 WHERE r.thread_id IN (SELECT ?1 UNION ALL
 SELECT sibling.thread_id FROM tasks origin JOIN tasks sibling ON sibling.workspace_id=origin.workspace_id
 AND sibling.root_task_id=origin.root_task_id WHERE origin.thread_id=?1 AND origin.root_task_id<>'')
 AND (?2='' OR a.rowid<=(SELECT rowid FROM attempts WHERE id=?2))
 AND (u.event IN ('presented','read','unknown') OR
 (u.event='selected' AND i.dispatch_state='unknown'))
 GROUP BY u.memory_id,u.rev ORDER BY u.memory_id,u.rev`, threadID, attemptID)
}

func (t *Tx) SaveMemoryQuery(q memory.QueryReceipt) error {
	return t.exec(`INSERT INTO memory_queries(attempt_id,request_key,logical_step,body) VALUES(?,?,?,?)`,
		q.AttemptID, q.Key, q.LogicalStep, body(q))
}

func (t *Tx) MemoryQueries(logicalStep string) ([]memory.QueryReceipt, error) {
	return list[memory.QueryReceipt](t, `SELECT body FROM memory_queries WHERE logical_step=? ORDER BY rowid`, logicalStep)
}

func (t *Tx) SaveMemoryUse(u memory.Use) error {
	if u.Event == "presented" || u.Event == "read" {
		t.NoteMemoryRevision(u.AttemptID, u.MemoryID, u.Revision)
	}
	// The web projection resolves these fields under current source permissions.
	u.Topic, u.Excerpt, u.SourceMessageID, u.SourceThreadID, u.Scope, u.EvidenceGrade = "", "", "", "", "", ""
	return t.exec(`INSERT INTO memory_uses(attempt_id,memory_id,rev,event,call_key,body)
		VALUES(?,?,?,?,?,?) ON CONFLICT(attempt_id,memory_id,rev,event,call_key) DO NOTHING`,
		u.AttemptID, u.MemoryID, u.Revision, u.Event, u.CallKey, body(u))
}

func (t *Tx) AttemptMemoryUses(attemptID string) ([]memory.Use, error) {
	return list[memory.Use](t, `SELECT body FROM memory_uses WHERE attempt_id=? ORDER BY rowid`, attemptID)
}

func (t *Tx) RunMemoryUses(runID string) ([]memory.Use, error) {
	return list[memory.Use](t, `SELECT u.body FROM memory_uses u JOIN attempts a ON a.id=u.attempt_id WHERE a.run_id=? ORDER BY u.rowid`, runID)
}
