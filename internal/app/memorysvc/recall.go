package memorysvc

import (
	"errors"
	"time"

	appctx "github.com/AcSunday/cocogem/internal/context"
	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/domain/memory"
	"github.com/AcSunday/cocogem/internal/storage/sqlite"
)

type Recipient struct {
	Workspace, Member, Run, Step, Attempt, LogicalStep string
	Cutoff, MethodDigest                               string
}

type Plan struct {
	CleanStart bool
	Recipient
	Block       appctx.MemoryBlock
	Constraints []memory.Entry
	Auto        *memory.QueryReceipt
}

func (p *Plan) Digest() string {
	refs := []string{}
	for _, e := range p.Constraints {
		refs = append(refs, appctx.MemoryRef(e), e.Digest)
	}
	for _, e := range p.Block.Items {
		refs = append(refs, appctx.MemoryRef(e), e.Digest)
	}
	return id.ContentDigestJSON([]any{PolicyVersion, p.MethodDigest, refs, p.Block.Required, p.Block.Optional})
}

// ContinuityDigest covers only stable memory settings and required hard
// constraints so volatile per-turn optional recall hits do not break native
// session reuse and prompt caching.
func (p *Plan) ContinuityDigest() string {
	if p == nil {
		return ""
	}
	refs := make([]string, 0, len(p.Constraints))
	for _, e := range p.Constraints {
		refs = append(refs, appctx.MemoryRef(e)+":"+e.Digest)
	}
	return id.ContentDigestJSON([]any{PolicyVersion, true, refs})
}

func (r Recipient) query(mode, key, digest string) memory.QueryReceipt {
	return memory.QueryReceipt{CreatedAt: id.Now(), AttemptID: r.Attempt, LogicalStep: r.LogicalStep, Key: key, Mode: mode, Version: PolicyVersion, Digest: digest, Cutoff: r.Cutoff, MethodDigest: r.MethodDigest}
}

func (r Recipient) use(e memory.Entry, event, channel, key string) memory.Use {
	return memory.Use{RunID: r.Run, StepID: r.Step, AttemptID: r.Attempt, MemberID: r.Member, MemoryID: e.ID, Revision: e.Revision, Event: event, Channel: channel, CreatedAt: id.Now(), CallKey: key, MatchReason: e.MatchReason, Digest: e.Digest}
}

func (s *Service) Prepare(tx *sqlite.Tx, r Recipient, trigger, text string) (*Plan, error) {
	constraints, err := s.Constraints(tx, r.Workspace, r.Member)
	if err != nil {
		return nil, errors.New("必需记忆存在冲突或不可用，请先检查用户约束")
	}
	p := &Plan{Recipient: r, Constraints: constraints, Block: appctx.MemoryMaterial(constraints, nil, 0)}
	if trigger == "" || NormalizeQuery(text) == "" {
		return p, nil
	}
	start := time.Now()
	rows, err := tx.MemoryQueries(r.LogicalStep)
	if err != nil {
		return nil, err
	}
	b := retrievalBudget(rows, "auto", "")
	q := r.query("auto", "auto", id.ContentDigestString(NormalizeQuery(text)))
	q.Trigger = trigger
	p.Auto = &q
	if b.stop != "" {
		q.Stop = b.stop
		return p, nil
	}
	var page memory.Page
	err = tx.LimitRead(time.Duration(b.millis)*time.Millisecond-time.Since(start), func(view *sqlite.Tx) error {
		var queryErr error
		page, queryErr = s.Search(view, r.Workspace, r.Member, r.Cutoff, memory.Query{Text: text, Limit: 6})
		return queryErr
	})
	q.ElapsedMS = time.Since(start).Milliseconds()
	if err != nil || q.ElapsedMS >= b.millis {
		q.Stop = "optional_skipped"
		return p, nil
	}
	limit := min(600, b.tokens)
	for _, prev := range rows {
		if prev.Mode == "auto" {
			limit -= prev.Tokens
		}
	}
	p.Block = appctx.MemoryMaterial(constraints, page.Items, limit)
	q.Tokens = id.EstimateTokens(p.Block.Optional)
	q.Partial = page.Partial || page.NextCursor != "" || len(page.Items) > len(p.Block.Items)
	for _, e := range p.Block.Items {
		q.Hits = append(q.Hits, appctx.MemoryRef(e))
	}
	return p, nil
}

func (p *Plan) Record(tx *sqlite.Tx) error {
	if p.Auto != nil {
		if err := tx.SaveMemoryQuery(*p.Auto); err != nil {
			return err
		}
	}
	return p.RecordDelivery(tx, "selected", true, 0)
}

func (p *Plan) RecordDelivery(tx *sqlite.Tx, event string, optional bool, dispatch int) error {
	for _, e := range p.Constraints {
		u := p.use(e, event, "constraint", "required")
		u.Dispatch = dispatch
		if dispatch > 1 {
			u.CallKey = "required:fresh"
		}
		if err := tx.SaveMemoryUse(u); err != nil {
			return err
		}
	}
	if optional {
		for _, e := range p.Block.Items {
			u := p.use(e, event, "auto", "auto")
			u.Dispatch = dispatch
			u.Length = len(appctx.Excerpt(e, 96).Text)
			if err := tx.SaveMemoryUse(u); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) Validate(tx *sqlite.Tx, p *Plan, optional bool) error {
	constraints, err := s.Constraints(tx, p.Workspace, p.Member)
	if err != nil || appctx.MemoryMaterial(constraints, nil, 0).Required != p.Block.Required {
		return errors.New("用户约束已变化或存在冲突，已停止发送，请重新检查")
	}
	if optional {
		for _, e := range p.Block.Items {
			live, err := s.Read(tx, p.Workspace, p.Member, p.Cutoff, e.ID, e.Revision)
			if err != nil || live.Digest != e.Digest {
				return errors.New("记忆版本或权限已变化，已停止发送")
			}
		}
	}
	return nil
}
