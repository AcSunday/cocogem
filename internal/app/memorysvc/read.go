package memorysvc

import (
	"slices"
	"time"

	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/domain/memory"
	"github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func memberEntry(e memory.Entry) memory.Entry {
	e.SourceThreadID, e.SourceMessageID = "", ""
	e.AuthorID = ""
	e.WorkspaceIDs, e.RecipientIDs = nil, nil
	return e
}

func (s *Service) Read(tx *sqlite.Tx, w, a, cutoff, memoryID string, revision int) (memory.Entry, error) {
	m, err := s.AuthorizedEntry(tx, w, a, cutoff, memoryID, revision)
	if err != nil {
		return memory.Entry{}, err
	}
	return memberEntry(m), nil
}

// AuthorizedEntry preserves the user-visible source for an authorized use.
// The agent-facing response is projected by Read.
func (s *Service) AuthorizedEntry(tx *sqlite.Tx, w, a, cutoff, memoryID string, revision int) (memory.Entry, error) {
	if w == "" || a == "" || revision <= 0 {
		return memory.Entry{}, sqlite.ErrNotFound
	}
	if err := activeMember(tx, w, a); err != nil {
		return memory.Entry{}, err
	}
	recipient, err := tx.MemoryRecipient(memoryID, revision, w, a)
	if err != nil {
		return memory.Entry{}, err
	}
	if !recipient {
		return memory.Entry{}, sqlite.ErrNotFound
	}
	m, err := tx.MemoryRevision(memoryID, revision)
	if err != nil {
		return memory.Entry{}, err
	}
	b, err := binding(tx, w)
	if err != nil {
		return memory.Entry{}, err
	}
	cut, err := time.Parse(time.RFC3339Nano, cutoff)
	if !m.Hard && (err != nil || m.ApprovedNS > cut.UnixNano()) {
		return memory.Entry{}, sqlite.ErrNotFound
	}
	if err := checkActive(tx, m, w, a, b, time.Now().UnixNano()); err != nil {
		return memory.Entry{}, err
	}
	return m.Entry, nil
}

func checkActive(tx *sqlite.Tx, m sqlite.MemoryRecord, w, a, b string, now int64) error {
	if !m.Approved || m.Frozen || m.Status != "active" || m.CurrentRev != m.Revision || expired(m, now) ||
		m.Bindings[w] != b || !slices.Contains(m.RecipientIDs, a) ||
		(m.EvidenceGrade != "observation" && m.EvidenceGrade != "verified") {
		return sqlite.ErrNotFound
	}
	if err := validSource(tx, m); err != nil {
		return err
	}
	conflict, err := tx.MemoryConflict(m, w, a, now)
	if err != nil {
		return err
	}
	if conflict {
		return sqlite.ErrNotFound
	}
	return nil
}

func (s *Service) Constraints(tx *sqlite.Tx, w, a string) ([]memory.Entry, error) {
	if w == "" || a == "" {
		return nil, sqlite.ErrNotFound
	}
	if err := activeMember(tx, w, a); err != nil {
		return nil, err
	}
	b, err := binding(tx, w)
	if err != nil {
		return nil, err
	}
	now := time.Now().UnixNano()
	rows, err := tx.SelectMemories(sqlite.MemorySelection{Workspace: w, Member: a, Required: true, Now: now})
	if err != nil {
		return nil, err
	}
	out := make([]memory.Entry, 0, len(rows))
	for _, m := range rows {
		if err := checkActive(tx, m, w, a, b, now); err != nil {
			return nil, id.ErrConflict
		}
		out = append(out, memberEntry(m.Entry))
	}
	return out, nil
}
