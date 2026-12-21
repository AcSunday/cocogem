package memorysvc

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/domain/memory"
	"github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func correction(tx *sqlite.Tx, m sqlite.MemoryRecord, c memory.Correction, d sqlite.MemoryReceipt) (memory.Entry, error) {
	if m.Status != "active" && m.Status != "suspended" || m.PendingRev != 0 {
		return memory.Entry{}, id.ErrConflict
	}
	if err := authorizedBindings(tx, m); err != nil {
		return memory.Entry{}, err
	}
	p := memory.Proposal{RequestID: d.RequestID, Kind: m.Kind, Topic: c.Topic, Body: c.Body, Hard: m.Hard, AppliesWhen: c.AppliesWhen, Hints: c.Hints, ExpiresAt: c.ExpiresAt}
	if err := normalizeProposal(&p); err != nil {
		return memory.Entry{}, err
	}
	now := time.Now().UTC()
	if p.ExpiresAt != "" {
		end, err := time.Parse(time.RFC3339Nano, p.ExpiresAt)
		if err != nil || !end.After(now) || end.Year() >= 2262 {
			return memory.Entry{}, errors.New("请选择有效的未来时间")
		}
		p.ExpiresAt = end.UTC().Format(time.RFC3339Nano)
	}
	last, err := tx.LastMemoryRevision(m.ID)
	if err != nil {
		return memory.Entry{}, err
	}
	m.Topic, m.Body, m.AppliesWhen, m.ExpiresAt, m.Hints = p.Topic, p.Body, p.AppliesWhen, p.ExpiresAt, p.Hints
	m.UpdatedNS, m.CreatedAt, m.AuthorID = now.UnixNano(), now.Format(time.RFC3339Nano), "user"
	m.Status, m.Generation, m.Revision = "proposed", m.Generation+1, last+1
	m.Digest = ""
	m.Digest = id.ContentDigestJSON([]any{"memory-v1", m.Entry, m.SourceDigest, m.Bindings})
	if err := revisionProjection(&m); err != nil {
		return memory.Entry{}, err
	}
	if err := tx.SetMemoryCorrection(m, true); err != nil {
		return memory.Entry{}, err
	}
	if err := annotateConflict(tx, &m, now.UnixNano()); err != nil {
		return memory.Entry{}, err
	}
	entry, err := record(tx, d, m)
	if err != nil {
		return memory.Entry{}, err
	}
	if m.WorkspaceID != "" {
		enabled, err := tx.WorkspaceReflectionEnabled(m.WorkspaceID)
		if err != nil {
			return memory.Entry{}, err
		}
		if enabled {
			dedupe := id.ContentDigestJSON([]any{"user_correction", "memory", m.ID, m.Revision})
			if _, _, err := tx.EnqueueReflectionJob(m.WorkspaceID, memory.TriggerUserCorrection, dedupe, memory.ReflectionPayload{
				WorkspaceID:    m.WorkspaceID,
				ThreadID:       m.SourceThreadID,
				MessageID:      m.SourceMessageID,
				MemoryID:       m.ID,
				Summary:        "用户纠正了记忆：" + p.Topic,
				CorrectionNote: p.Body,
				Hints:          p.Hints,
				ExpectedKind:   m.Kind,
				EvidenceRefs:   []string{"memory:" + m.ID + "@r" + strconv.Itoa(m.Revision)},
			}); err != nil {
				return memory.Entry{}, err
			}
		}
	}
	return entry, nil
}

// Revision data stays immutable. Only the approved projection replaces the
// previous searchable subject, expiry and normalized claim.
func revisionProjection(m *sqlite.MemoryRecord) error {
	m.TopicKey, m.ConditionKey = NormalizeQuery(m.Topic), NormalizeQuery(m.AppliesWhen)
	claim := NormalizeQuery(m.Body)
	m.ClaimKey = id.ContentDigestString(claim)
	m.SearchHints = strings.Join([]string{m.TopicKey, m.ConditionKey, claim, NormalizeQuery(strings.Join(m.Hints, " "))}, "\n")
	m.DedupeKey = id.ContentDigestJSON([]any{"memory-duplicate-v1", m.ScopeKey, m.Kind, m.TopicKey, m.ConditionKey, claim, m.Hard, m.ExpiresAt, m.RecipientIDs, m.Bindings, m.SourceDigest, m.EvidenceGrade})
	m.ExpiresNS = 0
	if m.ExpiresAt != "" {
		end, err := time.Parse(time.RFC3339Nano, m.ExpiresAt)
		if err != nil {
			return err
		}
		m.ExpiresNS = end.UnixNano()
	}
	return nil
}
