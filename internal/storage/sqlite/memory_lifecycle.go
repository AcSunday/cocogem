package sqlite

import (
	"errors"
	"github.com/AcSunday/cocogem/internal/domain/workspace"
)

// Resolve dependency IDs before deleting links. Invalidating after a cascade
// would lose the exact revision that must also be denied on backup restore.
func (t *Tx) invalidateMemories(action, predicate string, args ...any) error {
	rows, err := t.tx.QueryContext(t.ctx, `SELECT m.id,m.latest_rev FROM memories m
  WHERE m.status NOT IN ('forgotten','rejected','revoked','superseded','expired') AND (`+predicate+`) ORDER BY m.id`, args...)
	if err != nil {
		return err
	}
	type ref struct {
		id  string
		rev int
	}
	var refs []ref
	for rows.Next() {
		var r ref
		if err := rows.Scan(&r.id, &r.rev); err != nil {
			rows.Close()
			return err
		}
		refs = append(refs, r)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, r := range refs {
		if err := t.InvalidateMemory(r.id, r.rev, action); err != nil {
			return err
		}
	}
	return nil
}

func (t *Tx) withdrawMemoryRecipient(workspaceID, memberID string) error {
	return t.invalidateMemories("revoke", `EXISTS (SELECT 1 FROM memory_recipients a WHERE a.memory_id=m.id
 AND a.member_id=? AND (?='' OR a.workspace_id=?))`, memberID, workspaceID, workspaceID)
}

func (t *Tx) withdrawMemorySource(threadID string) error {
	return t.invalidateMemories("revoke", `m.id IN (SELECT l.child_id FROM learning_refs l
 JOIN messages msg ON msg.id=l.source_id WHERE l.source_type='message' AND l.child_type='memory' AND msg.thread_id=?)`, threadID)
}

func (t *Tx) checkMemoryBinding(next workspace.Workspace) error {
	old, err := t.Workspace(next.ID)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if old.Root == next.Root && old.RepoURL == next.RepoURL && old.BaseBranch == next.BaseBranch {
		return nil
	}
	return t.invalidateMemories("suspend", `m.workspace_id=? OR m.id IN (SELECT memory_id FROM memory_recipients WHERE workspace_id=?)`, next.ID, next.ID)
}

// ClearMemoryDerivatives removes host continuation copies. Conversation
// originals and accepted deliverables are retained as user records. Their
// exposure links remain tombstones and prevent subsequent model replay.
// It returns true when affected attempts are still queued or running so callers
// keep the cleanup job pending until settlement completes.
func (t *Tx) ClearMemoryDerivatives(mid string, throughRev int) (bool, error) {
	const affected = `SELECT a.id FROM attempts a JOIN memory_uses u ON u.attempt_id=a.id
 WHERE u.memory_id=? AND u.rev<=? AND u.event IN ('presented','selected','read','unknown')`
	if err := t.SealSessionsForMemory(mid, throughRev); err != nil {
		return false, err
	}
	if err := t.exec(`UPDATE attempts SET body=json_remove(body,'$.draft_artifact','$.session_id')
 WHERE id IN (`+affected+`) AND status NOT IN ('queued','running')`, mid, throughRev); err != nil {
		return false, err
	}
	var stillActive bool
	err := t.tx.QueryRowContext(t.ctx, `SELECT EXISTS(SELECT 1 FROM attempts WHERE id IN (`+affected+`) AND status IN ('queued','running'))`, mid, throughRev).Scan(&stillActive)
	return stillActive, err
}
