package memorysvc

import (
	"context"
	"errors"

	appctx "github.com/AcSunday/cocogem/internal/context"
	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/domain/memory"
	"github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// Uses reauthorizes against the original recipient, even for the user-facing view.
func (s *Service) Uses(ctx context.Context, runID string) ([]memory.Use, error) {
	out := []memory.Use{}
	err := s.db.Read(ctx, func(tx *sqlite.Tx) error {
		run, err := tx.Run(runID)
		if err != nil {
			return err
		}
		thread, err := tx.Thread(run.ThreadID)
		if err != nil {
			return err
		}
		if thread.DeletedAt != "" || thread.WorkspaceID != run.WorkspaceID {
			return sqlite.ErrNotFound
		}
		uses, err := tx.RunMemoryUses(runID)
		if err != nil {
			return err
		}
		cutoff := id.Now()
		type key struct {
			member, mid string
			rev         int
		}
		entries := make(map[key]memory.Entry)
		for _, u := range uses {
			k := key{u.MemberID, u.MemoryID, u.Revision}
			e, ok := entries[k]
			if !ok {
				e, err = s.AuthorizedEntry(tx, run.WorkspaceID, u.MemberID, cutoff, u.MemoryID, u.Revision)
				if errors.Is(err, sqlite.ErrNotFound) {
					e = memory.Entry{}
				} else if err != nil {
					return err
				}
				entries[k] = e
			}
			if e.ID == "" {
				continue
			}
			u.Topic, u.Scope, u.Excerpt, u.EvidenceGrade = e.Topic, e.Scope, appctx.Excerpt(e, 160).Text, e.EvidenceGrade
			if u.Length > 0 && u.Offset >= 0 && u.Offset <= len(e.Body)-u.Length {
				u.Excerpt = e.Body[u.Offset : u.Offset+u.Length]
			}
			if e.WorkspaceID == run.WorkspaceID {
				u.SourceThreadID, u.SourceMessageID = e.SourceThreadID, e.SourceMessageID
			}
			out = append(out, u)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// LinkResult binds the host's actual response to the same attempt. It makes no
// causal claim and preserves both explicit dispositions and silence.
func LinkResult(tx *sqlite.Tx, attemptID, messageID, status string) (bool, error) {
	uses, err := tx.AttemptMemoryUses(attemptID)
	if err != nil {
		return false, err
	}
	seen, decided := map[string]bool{}, map[string]bool{}
	ref := func(u memory.Use) string { return appctx.MemoryRef(memory.Entry{ID: u.MemoryID, Revision: u.Revision}) }
	for _, u := range uses {
		if u.Event == "applied" || u.Event == "dismissed" {
			decided[ref(u)] = true
		}
	}
	exposed := false
	for _, u := range uses {
		if u.Event == "unknown" {
			exposed = true
		}
		if (u.Event != "presented" && u.Event != "read") || seen[ref(u)] {
			continue
		}
		seen[ref(u)], exposed = true, true
		u.CreatedAt = id.Now()
		if !decided[ref(u)] {
			u.Event = "unobserved"
			if err := tx.SaveMemoryUse(u); err != nil {
				return false, err
			}
		}
		u.Event, u.OutputRef, u.Reason = "outcome_linked", "message:"+messageID, status
		if err := tx.SaveMemoryUse(u); err != nil {
			return false, err
		}
	}
	return exposed, nil
}
