package sqlite

import (
	"strings"
)

// MemorySelection contains only host-resolved principals. An empty Member
// selects the local user's own records. Constraints bypass optional limits.
type MemorySelection struct {
	Workspace, Member, Recipient, SourceMessageID, Status, Query string
	Terms, Kinds                                                 []string
	Limit, Offset, Window, Start                                 int
	Now, Cutoff                                                  int64
	Required                                                     bool
	Binding                                                      string
	Excluded                                                     []string
	pool                                                         string
}

func eligibility(q MemorySelection) (string, []any) {
	statement := " FROM memories m "
	var args []any
	if q.Member != "" {
		statement += `JOIN memory_recipients a ON a.memory_id=m.id AND a.rev=m.latest_rev
            WHERE a.workspace_id=? AND a.member_id=? AND m.status='active'
            AND m.hard=? AND (m.expires_ns=0 OR m.expires_ns>?) `
		args = append(args, q.Workspace, q.Member, q.Required, q.Now)
		if !q.Required {
			statement += "AND m.approved_ns<=? AND m.frozen=0 AND m.current_rev=m.latest_rev "
			args = append(args, q.Cutoff)
		}
	} else {
		statement += "WHERE m.workspace_id IS nullif(?,'') "
		args = append(args, q.Workspace)
		if q.Recipient != "" {
			statement += `AND EXISTS(SELECT 1 FROM memory_recipients a WHERE a.memory_id=m.id
                AND a.rev=m.latest_rev AND a.member_id=?) `
			args = append(args, q.Recipient)
		}
		if q.SourceMessageID != "" {
			statement += `AND EXISTS(SELECT 1 FROM learning_refs l WHERE l.child_type='memory'
                AND l.child_id=m.id AND l.child_rev=m.latest_rev AND l.source_type='message' AND l.source_id=?) `
			args = append(args, q.SourceMessageID)
		}
		if q.Status != "" {
			statement += `AND CASE WHEN m.pending_rev IS NOT NULL THEN m.pending_status WHEN m.status='active' AND m.expires_ns>0 AND m.expires_ns<=?
                THEN 'expired' ELSE m.status END=? `
			args = append(args, q.Now, q.Status)
		}
	}
	if len(q.Kinds) > 0 {
		statement += "AND m.kind IN (SELECT value FROM json_each(?)) "
		args = append(args, body(q.Kinds))
	}
	if len(q.Excluded) > 0 {
		statement += "AND m.id NOT IN (SELECT value FROM json_each(?)) "
		args = append(args, body(q.Excluded))
	}
	return statement, args
}

// MemorySources groups identical evidence before the application verifies
// source bytes, disclosure and recipient membership. No raw body is read.
func (t *Tx) MemorySources(q MemorySelection) ([]MemoryRecord, error) {
	statement := `SELECT m.id,m.workspace_id,l.source_id,l.digest,r.payload ->> '$.source_thread_id'
	 FROM learning_refs l JOIN memories m ON m.id=l.child_id AND m.latest_rev=l.child_rev
	 JOIN memory_revisions r ON r.memory_id=m.id AND r.rev=m.latest_rev
	 WHERE l.child_type='memory' AND l.source_type='message' AND m.workspace_id=?`
	args := []any{q.Workspace}
	if q.Member != "" {
		statement += ` AND EXISTS(SELECT 1 FROM memory_recipients a WHERE a.workspace_id=? AND a.member_id=?
		 AND a.memory_id=m.id AND a.rev=m.latest_rev) AND m.status IN ('proposed','deferred','active')`
		args = append(args, q.Workspace, q.Member)
	}
	rows, err := t.tx.QueryContext(t.ctx, statement, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var refs []MemoryRecord
	for rows.Next() {
		var m MemoryRecord
		if err := rows.Scan(&m.ID, &m.WorkspaceID, &m.SourceMessageID, &m.SourceDigest, &m.SourceThreadID); err != nil {
			return nil, err
		}
		refs = append(refs, m)
	}
	return refs, rows.Err()
}

// MemoryWindow collects only eligible row numbers, separately from the
// payload scan. The caller consumes this projection in the very same read
// transaction. A conflicting pending claim must have an admissible author.
func (t *Tx) MemoryWindow(q *MemorySelection) (int64, int64, int, error) {
	filter, args := eligibility(*q)
	if q.Member != "" {
		filter += `
            AND EXISTS(SELECT 1 FROM learning_decisions d WHERE d.subject_type='memory' AND d.subject_id=m.id
                AND d.result_rev=m.latest_rev AND d.result_generation=m.approved_generation AND d.action IN ('approve','resume')
                AND d.actor='user' AND d.result_status='active' AND d.decided_ns=m.approved_ns)
            AND EXISTS(SELECT 1 FROM memory_revisions r WHERE r.memory_id=m.id AND r.rev=m.latest_rev
                AND r.evidence_grade IN ('observation','verified')
                AND instr(r.bindings,?)>0)
            AND m.id NOT IN (
                SELECT c.id FROM memories o INDEXED BY memory_status
                JOIN memory_revisions v ON v.memory_id=o.id AND v.rev=o.latest_rev
                JOIN memory_recipients x ON x.memory_id=o.id AND x.rev=o.latest_rev
                JOIN memories c ON (c.scope_key=o.scope_key OR o.hard=1 OR c.hard=1) AND c.topic_key=o.topic_key AND c.kind=o.kind
                WHERE o.status IN ('proposed','deferred') AND o.condition_key=c.condition_key
                AND o.claim_key<>c.claim_key AND (o.expires_ns=0 OR o.expires_ns>?)
                AND v.evidence_grade IN ('observation','verified') AND v.author_ref='user'
                AND x.workspace_id=? AND x.member_id=?)`
		args = append(args, body(q.Workspace)+":"+body(q.Binding), q.Now, q.Workspace, q.Member)
		filter += " ORDER BY (m.id=?) DESC,(m.topic_key=?) DESC,(instr(?,m.topic_key)>0) DESC,(instr(m.topic_key,?)>0) DESC,m.approved_ns DESC,m.id"
		args = append(args, q.Query, q.Query, q.Query, q.Query)
	} else {
		filter += " ORDER BY m.updated_ns DESC,m.id"
	}
	var latest, generations int64
	var n int
	err := t.tx.QueryRowContext(t.ctx, `SELECT coalesce(max(updated_ns),0),coalesce(sum(generation),0),count(*),json_group_array(rid)
        FROM (SELECT m.rowid rid,m.updated_ns,m.generation`+filter+")", args...).Scan(&latest, &generations, &n, &q.pool)
	return latest, generations, n, err
}

func (t *Tx) SelectMemories(q MemorySelection) ([]MemoryRecord, error) {
	pool := "SELECT m.id FROM json_each(?) p JOIN memories m ON m.rowid=p.value LIMIT ? OFFSET ?"
	args := []any{q.pool, q.Window, q.Start}
	if q.Required {
		filter, params := eligibility(q)
		pool = "SELECT m.id" + filter
		args = params
	}
	// Bound revision payload scans independently of the number of eligible
	// recipients. Exact subjects and IDs compete first on the metadata only.
	revision := "m.latest_rev"
	if q.Member == "" {
		revision = "coalesce(m.pending_rev,m.latest_rev)"
	}
	statement := "WITH pool AS MATERIALIZED (" + pool + ") SELECT " + memoryColumns + `
	  FROM pool p JOIN memories m ON m.id=p.id JOIN memory_revisions r
	  ON r.memory_id=m.id AND r.rev=` + revision + " WHERE 1=1 "
	if len(q.Terms) > 0 {
		conditions := []string{"m.id=?", "instr(?,m.topic_key)>0"}
		args = append(args, q.Query, q.Query)
		for _, term := range q.Terms {
			conditions = append(conditions, "instr(r.search_hints,?)>0")
			args = append(args, term)
		}
		statement += "AND (" + strings.Join(conditions, " OR ") + ") "
	}
	if q.Member != "" && !q.Required {
		statement += `ORDER BY (m.id=?) DESC,(m.topic_key=?) DESC,(instr(?,m.topic_key)>0) DESC,(instr(m.topic_key,?)>0) DESC,
            (instr(r.search_hints,?)>0) DESC,m.approved_ns DESC,m.id`
		args = append(args, q.Query, q.Query, q.Query, q.Query, q.Query)
	} else {
		statement += "ORDER BY m.updated_ns DESC,m.id"
	}
	if !q.Required {
		statement += " LIMIT ? OFFSET ?"
		args = append(args, q.Limit, q.Offset)
	}
	rows, err := t.tx.QueryContext(t.ctx, statement, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var data []MemoryRecord
	for rows.Next() {
		m, err := scanMemory(rows)
		if err != nil {
			return nil, err
		}
		data = append(data, m)
	}
	return data, rows.Err()
}
