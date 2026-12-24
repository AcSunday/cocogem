package learningsvc

import (
	"context"
	"strings"

	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domlearn "github.com/AcSunday/cocogem/internal/domain/learning"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// MigrateLegacyMemories exports non-forgotten, non-rejected memories from
// state.sqlite into native Markdown files under $COCOGEM_DATA_DIR/memories/.
// It is strictly idempotent (keyed by ID "mig-<legacyID>"), keeps state.sqlite
// untouched read-only, and marks StatsKnown=false so missing historical counts
// are never faked as zero.
func (s *Service) MigrateLegacyMemories(ctx context.Context) (int, error) {
	if s.stateDB == nil {
		return 0, nil
	}
	var legacy []store.LegacyMemoryExport
	if err := s.stateDB.Read(ctx, func(tx *store.Tx) error {
		var err error
		legacy, err = tx.ExportLegacyMemoriesForMigration()
		return err
	}); err != nil {
		return 0, err
	}
	migrated := 0
	for _, row := range legacy {
		newID := "mig-" + row.ID
		if !domlearn.IsValidEntryID(newID) {
			newID = "mig-" + domid.ContentDigestString(row.ID)[:24]
		}
		if s.fs.EntryExists(newID) {
			continue
		}
		scope := domlearn.ScopeGlobal
		if row.WorkspaceID != "" {
			scope = domlearn.ScopeProject
		}
		status := domlearn.StatusPullOnly
		if row.Status == "active" {
			status = domlearn.StatusActive
		}
		body := strings.TrimSpace(row.Body)
		if when := strings.TrimSpace(row.AppliesWhen); when != "" {
			if body != "" {
				body += "\n\n适用场景：" + when
			} else {
				body = "适用场景：" + when
			}
		}
		title := strings.TrimSpace(row.Topic)
		if title == "" {
			title = firstLineRunes(body, 60)
		}
		entry := domlearn.Entry{
			ID:              newID,
			Type:            domlearn.TypeFact,
			Scope:           scope,
			WorkspaceID:     row.WorkspaceID,
			Title:           title,
			Body:            body,
			Status:          status,
			Activation:      domlearn.ActivationQuery,
			Pinned:          false,
			Origin:          domlearn.OriginMigrated,
			SourceThreadID:  row.SourceThreadID,
			SourceMessageID: row.SourceMessageID,
			CreatedAt:       row.CreatedAt,
			UpdatedAt:       row.UpdatedAt,
			StatsKnown:      false,
			Hints:           row.Hints,
		}
		if _, err := s.fs.SaveEntry(entry); err != nil {
			return migrated, err
		}
		migrated++
	}
	if migrated > 0 {
		if _, err := s.db.SyncFromFS(ctx, s.fs); err != nil {
			return migrated, err
		}
	}
	return migrated, nil
}
