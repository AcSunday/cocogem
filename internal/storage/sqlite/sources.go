package sqlite

import (
	"errors"

	"github.com/AcSunday/cocogem/internal/domain/conversation"
	"github.com/AcSunday/cocogem/internal/domain/execution"
	"github.com/AcSunday/cocogem/internal/domain/id"
)

// SaveSourceImport persists an original independently of any execution.
func (t *Tx) SaveSourceImport(v conversation.SourceImport) error {
	var count int
	if err := t.tx.QueryRowContext(t.ctx, "SELECT COUNT(*) FROM source_imports WHERE thread_id=?", v.ThreadID).Scan(&count); err != nil {
		return err
	}
	if count >= 100 {
		return id.ErrConflict
	}
	return t.exec("INSERT INTO source_imports(id,workspace_id,thread_id,body) VALUES(?,?,?,?)", v.ID, v.WorkspaceID, v.ThreadID, body(v))
}

// SourceImport reads the original and exact parse outcome.
func (t *Tx) SourceImport(importID string) (conversation.SourceImport, error) {
	return get[conversation.SourceImport](t, "SELECT body FROM source_imports WHERE id=?", importID)
}

// SourceImportMetadata omits both derived and original bodies from list views.
func (t *Tx) SourceImportMetadata(threadID string) ([]conversation.SourceImport, error) {
	return list[conversation.SourceImport](t, "SELECT json_remove(body,'$.content','$.original_content') FROM source_imports WHERE thread_id=? ORDER BY rowid LIMIT 100", threadID)
}

// DeleteSourceImport permits deletion only before an immutable Source exists.
func (t *Tx) DeleteSourceImport(importID string) error {
	if _, err := t.Source(importID); err == nil {
		return id.ErrConflict
	} else if !errors.Is(err, ErrNotFound) {
		return err
	}
	return t.exec("DELETE FROM source_imports WHERE id=?", importID)
}

// PublishSourceImports freezes selected successful imports into the first Run.
func (t *Tx) PublishSourceImports(run execution.Run, ids []string) error {
	if len(ids) > 5 {
		return id.ErrConflict
	}
	seen := map[string]bool{}
	for _, importID := range ids {
		if importID == "" || seen[importID] {
			return id.ErrConflict
		}
		seen[importID] = true
		imported, err := t.SourceImport(importID)
		if err != nil {
			return err
		}
		if imported.ThreadID != run.ThreadID || imported.WorkspaceID != run.WorkspaceID || imported.OriginalContent == "" {
			return id.ErrConflict
		}
		if existing, err := t.Source(importID); err == nil {
			if existing.ThreadID != run.ThreadID || existing.WorkspaceID != run.WorkspaceID || existing.OriginalDigest != imported.OriginalDigest || existing.ContentDigest != imported.ContentDigest || existing.ParseStatus != imported.ParseStatus {
				return id.ErrConflict
			}
			continue
		} else if !errors.Is(err, ErrNotFound) {
			return err
		}
		contentDigest := imported.ContentDigest
		if contentDigest == "" {
			contentDigest = id.ContentDigestString(imported.Content)
		}
		source := conversation.Source{
			ID: imported.ID, WorkspaceID: imported.WorkspaceID, ThreadID: imported.ThreadID, RunID: run.ID,
			Kind: imported.Kind, Title: imported.Title, Path: imported.FileName, MediaType: imported.MediaType,
			StartLine: imported.StartLine, EndLine: imported.EndLine, SHA256: imported.SHA256,
			Content: imported.Content, ContentDigest: contentDigest, CapturedAt: imported.CapturedAt, Truncated: imported.Truncated,
			OriginalContent: imported.OriginalContent, OriginalDigest: imported.OriginalDigest,
			ParseStatus: imported.ParseStatus, ParseError: imported.ParseError, ParseQuality: imported.ParseQuality,
			ParserVersion: imported.ParserVersion, SourceLocator: imported.SourceLocator, Visibility: imported.Visibility,
		}
		if meta := run.Input.UserAudienceMeta(); meta.IsRestricted() {
			source.ApplyAudience(meta)
		}
		if err := t.SaveSource(source); err != nil {
			return err
		}
	}
	return nil
}
