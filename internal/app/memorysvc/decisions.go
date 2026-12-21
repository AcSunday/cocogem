package memorysvc

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/domain/memory"
	"github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func replayed(tx *sqlite.Tx, d sqlite.MemoryReceipt) (memory.Entry, bool, error) {
	old, err := tx.MemoryDecision(d.Actor, d.ScopeKey, d.RequestID)
	if errors.Is(err, sqlite.ErrNotFound) {
		return replayForgotten(tx, d)
	}
	if err != nil {
		return memory.Entry{}, false, err
	}
	if old.RequestDigest != d.RequestDigest {
		return memory.Entry{}, false, id.ErrConflict
	}
	m, err := tx.MemoryRevision(old.ID, old.Revision)
	if err != nil {
		return memory.Entry{}, false, err
	}
	if err := validSource(tx, m); err != nil {
		return memory.Entry{}, false, err
	}
	if d.Actor != "user" {
		if m.Status != "proposed" && m.Status != "deferred" {
			return memory.Entry{}, false, sqlite.ErrNotFound
		}
		if err := authorizedBindings(tx, m); err != nil {
			return memory.Entry{}, false, err
		}
	}
	m.Generation, m.Status = old.Generation, old.Status
	return m.Entry, true, nil
}

func annotateConflict(tx *sqlite.Tx, m *sqlite.MemoryRecord, now int64) error {
	if m.Status != "active" && m.Status != "proposed" && m.Status != "deferred" {
		return nil
	}
	conflict, err := tx.MemoryConflict(*m, "", "", now)
	if err != nil {
		return err
	}
	if conflict {
		m.MatchReason = "conflict"
	}
	return nil
}

func record(tx *sqlite.Tx, d sqlite.MemoryReceipt, m sqlite.MemoryRecord) (memory.Entry, error) {
	m.CurrentRevision = m.CurrentRev
	d.ID, d.Revision, d.Generation, d.Status = m.ID, m.Revision, m.Generation, m.Status
	d.DecidedNS = m.UpdatedNS
	if err := tx.RecordMemoryDecision(d); err != nil {
		return memory.Entry{}, err
	}
	return m.Entry, nil
}

func (s *Service) Decide(ctx context.Context, memoryID string, generation int, d memory.Decision) (memory.Entry, error) {
	var out memory.Entry
	err := s.db.Write(ctx, func(tx *sqlite.Tx) error {
		var err error
		out, err = decide(tx, memoryID, generation, d)
		return err
	})
	if err != nil {
		return memory.Entry{}, err
	}
	if d.Action == "correct" {
		s.NotifyReflection()
	}
	return out, nil
}

func decide(tx *sqlite.Tx, memoryID string, generation int, d memory.Decision) (memory.Entry, error) {
	if strings.TrimSpace(d.RequestID) == "" || !validText(d.RequestID, 200) || !validText(d.Reason, 500) {
		return memory.Entry{}, errors.New("请检查请求编号和理由")
	}
	m, err := tx.MemoryRevision(memoryID, 0)
	if errors.Is(err, sqlite.ErrNotFound) {
		m, err = tx.ForgottenReceipt(memoryID)
	}
	if err != nil {
		return memory.Entry{}, err
	}
	receipt := sqlite.MemoryReceipt{ScopeKey: m.ScopeKey, Actor: "user", RequestID: d.RequestID, Action: d.Action,
		Expected: generation, Reason: d.Reason, RequestDigest: id.ContentDigestJSON([]any{"decision-v1", memoryID, generation, d})}
	if out, ok, err := replayed(tx, receipt); ok || err != nil {
		return out, err
	}
	if m.Status == "forgotten" {
		return memory.Entry{}, sqlite.ErrNotFound
	}
	if generation != m.Generation || m.Revision != d.Revision || d.Digest != m.Digest {
		return memory.Entry{}, memory.ErrGeneration
	}
	if (d.Action == "correct") != (d.Correction != nil) || (d.Action == "forget") != d.ConfirmForget {
		return memory.Entry{}, errors.New("请核对更正内容或确认遗忘")
	}
	if d.Action == "forget" {
		return forget(tx, m, receipt)
	}
	if d.Action == "correct" {
		return correction(tx, m, *d.Correction, receipt)
	}
	pending := m.Status == "proposed" || m.Status == "deferred"
	replacement := m.PendingRev == m.Revision
	previous := m.CurrentRev
	if replacement {
		if err := revisionProjection(&m); err != nil {
			return memory.Entry{}, err
		}
	}
	now := time.Now().UnixNano()
	switch d.Action {
	case "approve", "resume":
		if (d.Action == "resume" && m.Status != "suspended") || (d.Action == "approve" && !pending) || expired(m, now) {
			return memory.Entry{}, id.ErrConflict
		}
		if m.Kind == "procedure" || m.EvidenceGrade == "inference" || m.EvidenceGrade == "hypothesis" {
			return memory.Entry{}, errors.New("仍需核验证据，无法直接批准")
		}
		if err := authorizedBindings(tx, m); err != nil {
			return memory.Entry{}, err
		}
		conflict, err := tx.MemoryConflict(m, "", "", now)
		if err != nil {
			return memory.Entry{}, err
		}
		if conflict {
			return memory.Entry{}, id.ErrConflict
		}
		m.Status, m.Frozen, m.CurrentRev, m.ApprovedNS = "active", false, m.Revision, now
	case "defer":
		if !pending {
			return memory.Entry{}, id.ErrConflict
		}
		if strings.TrimSpace(d.Reason) == "" {
			return memory.Entry{}, errors.New("请填写重新审核的条件")
		}
		m.Status = "deferred"
	case "reject":
		if !pending {
			return memory.Entry{}, id.ErrConflict
		}
		m.Status = "rejected"
	case "suspend":
		if m.Status != "active" {
			return memory.Entry{}, id.ErrConflict
		}
		m.Status, m.Frozen = "suspended", true
	case "revoke":
		if m.Status != "active" && m.Status != "suspended" {
			return memory.Entry{}, id.ErrConflict
		}
		m.Status, m.CurrentRev = "revoked", 0
	default:
		return memory.Entry{}, errors.New("无效的记忆审核操作")
	}
	m.UpdatedNS = now
	m.Generation++
	if replacement {
		err = tx.SetMemoryCorrection(m, false)
	} else {
		err = tx.SetMemoryState(m)
	}
	if err != nil {
		return memory.Entry{}, err
	}
	if replacement && d.Action == "approve" {
		if err := tx.InvalidateMemory(m.ID, previous, "supersede"); err != nil {
			return memory.Entry{}, err
		}
	}
	if d.Action == "revoke" || d.Action == "suspend" {
		if err := tx.InvalidateMemory(m.ID, m.Revision, d.Action); err != nil {
			return memory.Entry{}, err
		}
	}
	out, err := record(tx, receipt, m)
	if err != nil {
		return memory.Entry{}, err
	}
	if err := validSource(tx, m); err != nil {
		if !errors.Is(err, sqlite.ErrNotFound) {
			return memory.Entry{}, err
		}
		return memory.Entry{ID: m.ID, Revision: m.Revision, Generation: m.Generation, Status: m.Status}, nil
	}
	return out, nil
}

func expired(m sqlite.MemoryRecord, now int64) bool {
	return m.ExpiresNS != 0 && m.ExpiresNS <= now
}
