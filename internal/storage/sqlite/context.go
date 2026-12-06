package sqlite

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/AcSunday/cocogem/internal/domain/conversation"
	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/domain/task"
)

// appendSourceContext authorizes only evidence captured by this exact Run. It
// is a separate append log, so the submitted startup manifest stays immutable.
func (t *Tx) appendSourceContext(source conversation.Source) error {
	if source.RunID == "" {
		return nil
	}
	run, err := t.Run(source.RunID)
	if err != nil {
		return err
	}
	if run.ContextRef == "" {
		return nil
	}
	if run.WorkspaceID != source.WorkspaceID || run.ThreadID != source.ThreadID {
		return id.ErrConflict
	}
	manifest, err := t.ContextManifest(run.ContextRef)
	if err != nil {
		return err
	}
	if manifest.TaskID != run.TaskID || manifest.TaskRevision != run.TaskRevision {
		return id.ErrConflict
	}
	encoded, _ := json.Marshal(source.Content)
	sum := sha256.Sum256(encoded)
	item := task.ContextItem{
		Ref:    source.ID,
		Kind:   "source",
		Digest: hex.EncodeToString(sum[:]),
		Mode:   "ref",
		Reason: "managed capture by this run",
	}
	return t.exec("INSERT INTO context_scope_entries(manifest_id,ref,body) VALUES(?,?,?) ON CONFLICT(manifest_id,ref) DO NOTHING", manifest.ID, source.ID, body(item))
}

// ContextScopeEntries lists legal post-submission captures in append order.
func (t *Tx) ContextScopeEntries(manifestID string) ([]task.ContextItem, error) {
	return list[task.ContextItem](t, "SELECT body FROM context_scope_entries WHERE manifest_id=? ORDER BY rowid", manifestID)
}
