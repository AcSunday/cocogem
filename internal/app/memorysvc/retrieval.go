package memorysvc

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	appctx "github.com/AcSunday/cocogem/internal/context"
	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/domain/memory"
	"github.com/AcSunday/cocogem/internal/storage/sqlite"
)

type Lookup struct {
	Query  string   `json:"query,omitempty"`
	Kinds  []string `json:"kinds,omitempty"`
	Ref    string   `json:"ref,omitempty"`
	Cursor string   `json:"cursor,omitempty"`
}

func splitRef(ref string) (string, int, error) {
	mid, version, found := strings.Cut(ref, "@")
	rev, err := strconv.Atoi(version)
	if !found || err != nil || mid == "" || rev < 1 || strconv.Itoa(rev) != version {
		return "", 0, errors.New("invalid memory ref")
	}
	return mid, rev, nil
}

type searchResponse struct {
	Items   []appctx.MemoryExcerpt `json:"items"`
	Cursor  string                 `json:"next_cursor,omitempty"`
	Partial bool                   `json:"partial"`
}

func (s *Service) summaries(tx *sqlite.Tx, r Recipient, in Lookup, limit int) (string, []memory.Entry, bool, error) {
	page, err := s.Search(tx, r.Workspace, r.Member, r.Cutoff, memory.Query{Text: in.Query, Kinds: in.Kinds, Cursor: in.Cursor, Limit: 3})
	if err != nil {
		return "", nil, false, err
	}
	out := searchResponse{Items: []appctx.MemoryExcerpt{}, Cursor: page.NextCursor, Partial: page.Partial}
	for i, e := range page.Items {
		out.Items = append(out.Items, appctx.Excerpt(e, 120))
		raw, _ := json.Marshal(out)
		if id.EstimateTokens(string(raw)) > limit {
			out.Items = out.Items[:i]
			out.Partial = true
			out.Cursor = ""
			if i == 0 {
				return "", nil, true, nil
			}
			break
		}
	}
	raw, _ := json.Marshal(out)
	return string(raw), page.Items[:len(out.Items)], out.Partial, nil
}

func (s *Service) detail(tx *sqlite.Tx, r Recipient, in Lookup, limit int) (string, []memory.Entry, bool, error) {
	mid, rev, err := splitRef(in.Ref)
	if err != nil {
		return "", nil, false, err
	}
	e, err := s.Read(tx, r.Workspace, r.Member, r.Cutoff, mid, rev)
	if err != nil {
		return "", nil, false, err
	}
	ref := id.TextRef{Kind: "memory", ID: id.ContentDigestJSON([]any{r.Workspace, r.Member, r.Attempt, e.ID, e.Generation, e.Digest}), Version: rev}
	for size := min(1400, limit*3); size >= 32; size /= 2 {
		page, err := id.PageText(ref, e.Body, in.Cursor, size)
		if err != nil {
			return "", nil, false, memory.ErrGeneration
		}
		metadata := appctx.Excerpt(e, 0)
		metadata.Text = ""
		metadata.Partial = page.HasMore || page.Offset > 0
		raw, _ := json.Marshal(struct {
			appctx.MemoryExcerpt
			id.TextPage
		}{metadata, page})
		if id.EstimateTokens(string(raw)) <= limit {
			return string(raw), []memory.Entry{e}, metadata.Partial, nil
		}
	}
	return "", nil, true, nil
}

func (s *Service) Retrieve(tx *sqlite.Tx, r Recipient, mode, key string, in Lookup, started time.Time) (string, error) {
	if mode == "search" {
		in.Query = NormalizeQuery(in.Query)
		if in.Query == "" || !validText(in.Query, 256) || len(in.Kinds) > 4 || in.Ref != "" {
			return "", errors.New("invalid memory query")
		}
		for _, k := range in.Kinds {
			if !validKind(k) {
				return "", errors.New("invalid memory kind")
			}
		}
		slices.Sort(in.Kinds)
		in.Kinds = slices.Compact(in.Kinds)
	} else if mode != "read" || in.Query != "" || len(in.Kinds) > 0 || in.Ref == "" {
		return "", errors.New("exact memory ref required")
	}
	rows, err := tx.MemoryQueries(r.LogicalStep)
	if err != nil {
		return "", err
	}
	q := r.query(mode, key, id.ContentDigestJSON(in))
	for _, row := range rows {
		if row.AttemptID == r.Attempt && row.Key == key {
			if row.Digest != q.Digest || row.Mode != mode {
				return "", id.ErrConflict
			}
			return `{"stop":"already_recorded"}`, nil
		}
	}
	b := retrievalBudget(rows, mode, q.Digest)
	q.Parent, q.Stop = b.parent, b.stop
	var raw string
	var hits []memory.Entry
	if q.Stop == "" {
		err = tx.LimitRead(time.Duration(b.millis)*time.Millisecond-time.Since(started), func(view *sqlite.Tx) error {
			var lookupErr error
			if mode == "read" {
				raw, hits, q.Partial, lookupErr = s.detail(view, r, in, b.tokens)
			} else {
				raw, hits, q.Partial, lookupErr = s.summaries(view, r, in, b.tokens)
			}
			return lookupErr
		})
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			q.Stop = "timeout"
		case errors.Is(err, sqlite.ErrNotFound):
			q.Stop = "unavailable"
		case errors.Is(err, memory.ErrGeneration):
			q.Stop = "cursor_expired"
		case err != nil:
			return "", err
		case raw == "" || id.EstimateTokens(raw) > b.tokens:
			q.Stop = "tokens"
		}
	}
	q.ElapsedMS = time.Since(started).Milliseconds()
	if q.ElapsedMS >= b.millis {
		q.Stop = "timeout"
	}
	if q.Stop != "" {
		hits = nil
		raw = `{"stop":"` + q.Stop + `"}`
	} else {
		q.Tokens = id.EstimateTokens(raw)
	}
	for _, e := range hits {
		q.Hits = append(q.Hits, appctx.MemoryRef(e))
		event := "presented"
		if mode == "read" {
			event = "read"
		}
		u := r.use(e, event, mode, key)
		u.Digest = id.ContentDigestString(raw)
		if mode == "read" {
			var page id.TextPage
			if err := json.Unmarshal([]byte(raw), &page); err != nil {
				return "", err
			}
			u.Offset, u.Length = page.Offset, len(page.Content)
		} else {
			u.Length = len(appctx.Excerpt(e, 120).Text)
		}
		if q.Partial && mode == "read" {
			u.Reason = "partial"
		}
		if err := tx.SaveMemoryUse(u); err != nil {
			return "", err
		}
	}
	if err := tx.SaveMemoryQuery(q); err != nil {
		return "", err
	}
	return raw, nil
}

func (s *Service) Report(tx *sqlite.Tx, r Recipient, key, ref, event, reason string) (string, error) {
	mid, rev, err := splitRef(ref)
	if err != nil {
		return "", err
	}
	if event == "dismissed" {
		if !slices.Contains([]string{"irrelevant", "known", "expired", "conflict", "harmful"}, reason) {
			return "", errors.New("invalid dismissal reason")
		}
	} else if event != "applied" || !slices.Contains([]string{"answer", "action", "handoff", "delivery"}, reason) {
		return "", errors.New("invalid memory disposition")
	}
	uses, err := tx.AttemptMemoryUses(r.Attempt)
	if err != nil {
		return "", err
	}
	for _, u := range uses {
		if u.MemberID == r.Member && u.MemoryID == mid && u.Revision == rev && (u.Event == "presented" || u.Event == "read") {
			e, err := s.Read(tx, r.Workspace, r.Member, r.Cutoff, mid, rev)
			if err != nil {
				return "", err
			}
			claim := r.use(e, event, "member", key)
			claim.Reason = reason
			return `{"recorded":true}`, tx.SaveMemoryUse(claim)
		}
	}
	return "", sqlite.ErrNotFound
}
