package memorysvc

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/domain/memory"
	"github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func (s *Service) Propose(ctx context.Context, w string, p memory.Proposal) (memory.Entry, error) {
	var out memory.Entry
	err := s.db.Write(ctx, func(tx *sqlite.Tx) error {
		var err error
		out, err = propose(tx, w, "user", p)
		return err
	})
	if err != nil {
		return memory.Entry{}, err
	}
	return out, nil
}

// ProposeInTx is the member path. The engine resolves the allowed message in
// the current conversation before handing it to the store.
func (s *Service) ProposeInTx(tx *sqlite.Tx, w, a string, p memory.Proposal) (memory.Entry, error) {
	if w == "" || a == "" || p.Hard || p.MemberID != "" || len(p.RecipientIDs) > 0 || len(p.WorkspaceIDs) > 0 ||
		(p.Scope != "" && p.Scope != "workspace") || p.SourceMessageID == "" {
		return memory.Entry{}, sqlite.ErrNotFound
	}
	if err := activeMember(tx, w, a); err != nil {
		return memory.Entry{}, err
	}
	p.Scope = "workspace"
	m, err := propose(tx, w, "member:"+a, p)
	if err != nil {
		return memory.Entry{}, err
	}
	return memberEntry(m), nil
}

func validText(value string, limit int) bool {
	return utf8.ValidString(value) && !strings.ContainsRune(value, 0) && utf8.RuneCountInString(value) <= limit
}

func validKind(kind string) bool {
	return kind == "preference" || kind == "knowledge" || kind == "experience" || kind == "procedure"
}

func normalizeProposal(p *memory.Proposal) error {
	p.Topic, p.Body, p.AppliesWhen = strings.TrimSpace(p.Topic), strings.TrimSpace(p.Body), strings.TrimSpace(p.AppliesWhen)
	if !validText(p.RequestID, 200) || strings.TrimSpace(p.RequestID) == "" {
		return errors.New("缺少有效请求编号")
	}
	if !validKind(p.Kind) || p.Hard && p.Kind != "preference" {
		return errors.New("记忆类型无效，只有偏好可以设为硬约束")
	}
	if p.Topic == "" || !validText(p.Topic, 120) || p.Body == "" || !validText(p.Body, 4000) || !validText(p.AppliesWhen, 500) {
		return errors.New("请填写主题和正文，并检查长度")
	}
	if len(p.Hints) > 16 || len(p.WorkspaceIDs) > 64 || len(p.RecipientIDs) > 256 {
		return errors.New("线索或接收范围过长")
	}
	p.Hints = slices.Clone(p.Hints)
	for i, h := range p.Hints {
		p.Hints[i] = strings.TrimSpace(h)
		if p.Hints[i] == "" || !validText(h, 80) {
			return errors.New("线索长度无效")
		}
	}
	p.RecipientIDs = ordered(p.RecipientIDs)
	p.WorkspaceIDs = ordered(p.WorkspaceIDs)
	return nil
}

func ordered(v []string) []string {
	v = slices.Clone(v)
	slices.Sort(v)
	return slices.Compact(v)
}

func propose(tx *sqlite.Tx, w, actor string, p memory.Proposal) (memory.Entry, error) {
	if err := normalizeProposal(&p); err != nil {
		return memory.Entry{}, err
	}
	if (w == "") != (p.Scope == "user") {
		return memory.Entry{}, sqlite.ErrNotFound
	}
	scope := id.ContentDigestJSON([]string{"memory-v1", "local", w, p.Scope, p.MemberID})
	d := sqlite.MemoryReceipt{Actor: actor, ScopeKey: scope, RequestID: p.RequestID, Action: "propose",
		RequestDigest: id.ContentDigestJSON([]any{"propose-v1", w, p})}
	if old, ok, err := replayed(tx, d); ok || err != nil {
		return old, err
	}
	bindings, err := captureBindings(tx, w, &p)
	if err != nil {
		return memory.Entry{}, err
	}
	now := time.Now().UTC()
	var expires int64
	if p.ExpiresAt != "" {
		t, err := time.Parse(time.RFC3339Nano, p.ExpiresAt)
		if err != nil || !t.After(now) || t.Year() >= 2262 {
			return memory.Entry{}, errors.New("请选择有效的未来时间")
		}
		p.ExpiresAt = t.UTC().Format(time.RFC3339Nano)
		expires = t.UnixNano()
	}
	e := memory.Entry{
		ID: id.NewID(), Revision: 1, Generation: 1, WorkspaceID: w, WorkspaceIDs: p.WorkspaceIDs, Scope: p.Scope, MemberID: p.MemberID,
		RecipientIDs: p.RecipientIDs, Kind: p.Kind, Topic: p.Topic, Body: p.Body, AppliesWhen: p.AppliesWhen, Hints: p.Hints,
		Hard: p.Hard, ExpiresAt: p.ExpiresAt, SourceThreadID: p.SourceThreadID, SourceMessageID: p.SourceMessageID,
		Status: "proposed", AuthorID: actor, CreatedAt: now.Format(time.RFC3339Nano), EvidenceGrade: "observation",
	}
	digest, err := sourceDigest(tx, e)
	if err != nil {
		if errors.Is(err, errRestrictedReply) {
			return memory.Entry{}, errors.New("这条回复可能包含受限资料、已有记忆或缺少完整来源证明，不能保存为独立记忆")
		}
		return memory.Entry{}, err
	}
	if actor != "user" {
		e.EvidenceGrade = "inference"
		// The host can establish that the user said these exact words.
		// A member's paraphrase still needs independent verification.
		if e.SourceMessageID != "" {
			source, err := tx.Message(e.SourceMessageID)
			if err != nil {
				return memory.Entry{}, err
			}
			if source.Role == "user" && source.Format() == id.ContentFormatInline && source.Content == e.Body {
				e.EvidenceGrade = "observation"
			}
		}
	}
	m := sqlite.MemoryRecord{Entry: e, ScopeKey: scope, Bindings: bindings, SourceDigest: digest, UpdatedNS: now.UnixNano(), ExpiresNS: expires}
	if err := revisionProjection(&m); err != nil {
		return memory.Entry{}, err
	}
	m.Digest = id.ContentDigestJSON([]any{"memory-v1", e, digest, bindings})
	old, err := tx.DuplicateMemory(m.DedupeKey, now.UnixNano())
	switch {
	case err == nil:
		if actor != "user" && old.Status != "proposed" && old.Status != "deferred" {
			return memory.Entry{}, sqlite.ErrNotFound
		}
		if err := authorizedBindings(tx, old); err != nil {
			return memory.Entry{}, err
		}
		m = old
		d.Action = "duplicate"
	case errors.Is(err, sqlite.ErrNotFound):
		if err := tx.InsertMemory(m); err != nil {
			return memory.Entry{}, err
		}
	default:
		return memory.Entry{}, err
	}
	if actor == "user" {
		if err := annotateConflict(tx, &m, now.UnixNano()); err != nil {
			return memory.Entry{}, err
		}
	}
	return record(tx, d, m)
}
