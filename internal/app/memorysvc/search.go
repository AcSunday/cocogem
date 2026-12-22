package memorysvc

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/domain/memory"
	"github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func (s *Service) List(ctx context.Context, w string, q memory.Query) (memory.Page, error) {
	var page memory.Page
	err := s.db.Read(ctx, func(tx *sqlite.Tx) error {
		var err error
		page, err = selectPage(tx, w, "", "", q)
		return err
	})
	return page, err
}

func (s *Service) History(ctx context.Context, memoryID string) (memory.Page, error) {
	page := memory.Page{Items: []memory.Entry{}}
	err := s.db.Read(ctx, func(tx *sqlite.Tx) error {
		last, err := tx.LastMemoryRevision(memoryID)
		if err != nil {
			return err
		}
		if last == 0 {
			receipt, err := tx.ForgottenReceipt(memoryID)
			if err != nil {
				return err
			}
			page.Items = append(page.Items, receipt.Entry)
			return nil
		}
		page.AffectedThreads, page.AffectedRuns, err = tx.MemoryImpact(memoryID)
		if err != nil {
			return err
		}
		m, err := tx.MemoryRevision(memoryID, last)
		if err != nil {
			return err
		}
		for {
			if err := validSource(tx, m); err != nil {
				return err
			}
			if m.Status == "active" && expired(m, time.Now().UnixNano()) {
				m.Status = "expired"
			}
			if err := annotateConflict(tx, &m, time.Now().UnixNano()); err != nil {
				return err
			}
			page.Items = append(page.Items, m.Entry)
			if m.Revision == 1 {
				return nil
			}
			m, err = tx.MemoryRevision(memoryID, m.Revision-1)
			if err != nil {
				return err
			}
		}
	})
	if err != nil {
		return memory.Page{}, err
	}
	return page, nil
}

func (s *Service) Search(tx *sqlite.Tx, w, a, cutoff string, q memory.Query) (memory.Page, error) {
	if w == "" || a == "" || q.MemberID != "" || q.Status != "" || q.SourceMessageID != "" {
		return memory.Page{}, sqlite.ErrNotFound
	}
	if err := activeMember(tx, w, a); err != nil {
		return memory.Page{}, err
	}
	return selectPage(tx, w, a, cutoff, q)
}

func selectionTerms(text string) []string {
	if text == "" {
		return nil
	}
	terms := []string{text}
	for _, v := range strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune(" ,;。!?，；、\n\t", r) }) {
		if len(terms) >= 8 {
			break
		}
		if !slices.Contains(terms, v) {
			terms = append(terms, v)
		}
	}
	return terms
}

func reason(m memory.Entry, q string) string {
	switch {
	case m.ID == q:
		return "编号匹配"
	case NormalizeQuery(m.Topic) == q:
		return "主题完全匹配"
	case strings.Contains(NormalizeQuery(m.Topic), q) || strings.Contains(q, NormalizeQuery(m.Topic)):
		return "主题相关"
	case strings.Contains(NormalizeQuery(m.AppliesWhen), q):
		return "适用条件匹配"
	case strings.Contains(NormalizeQuery(strings.Join(m.Hints, " ")), q):
		return "检索线索匹配"
	default:
		return "正文或关键词匹配"
	}
}

func selectPage(tx *sqlite.Tx, w, a, cutoff string, q memory.Query) (memory.Page, error) {
	page := memory.Page{Items: []memory.Entry{}}
	text := NormalizeQuery(q.Text)
	sel := sqlite.MemorySelection{Workspace: w, Member: a, Recipient: q.MemberID, SourceMessageID: q.SourceMessageID,
		Query: text, Terms: selectionTerms(text), Kinds: slices.Clone(q.Kinds), Status: q.Status, Now: time.Now().UnixNano()}
	if q.Kind != "" {
		sel.Kinds = append(sel.Kinds, q.Kind)
	}
	for _, kind := range sel.Kinds {
		if !validKind(kind) {
			return page, errors.New("无效的记忆类型")
		}
	}
	var b string
	if w != "" {
		var err error
		b, err = binding(tx, w)
		if err != nil {
			return page, err
		}
	}
	if a != "" {
		if text == "" {
			return page, nil
		}
		cut, err := time.Parse(time.RFC3339Nano, cutoff)
		if err != nil {
			return page, sqlite.ErrNotFound
		}
		sel.Cutoff = cut.UnixNano()
	}
	if q.Limit <= 0 {
		q.Limit = 20
	}
	q.Limit = min(q.Limit, 100)
	const scan = 128
	sel.Window = 512
	sel.Limit = scan + 1
	sel.Binding = b
	if err := excludeUnauthorized(tx, &sel); err != nil {
		return page, err
	}
	latest, generations, n, err := tx.MemoryWindow(&sel)
	if err != nil {
		return page, err
	}
	cursor := q.Cursor
	q.Cursor = ""
	stamp := id.ContentDigestJSON([]any{"memory-page-v1", w, a, b, cutoff, q, latest, generations, n})
	encode := func(start, offset, skip int, items string) string {
		head := strconv.Itoa(start) + "." + strconv.Itoa(offset) + "." + strconv.Itoa(skip) + "."
		return head + id.ContentDigestString(head+stamp+items)
	}
	skip := 0
	if cursor != "" {
		parts := strings.Split(cursor, ".")
		if len(parts) != 4 {
			return page, memory.ErrGeneration
		}
		for i, target := range []*int{&sel.Start, &sel.Offset, &skip} {
			v, err := strconv.Atoi(parts[i])
			if err != nil || v < 0 || v >= n {
				return page, memory.ErrGeneration
			}
			*target = v
		}
		if sel.Start%sel.Window != 0 || sel.Offset >= sel.Window || sel.Offset%scan != 0 || skip >= scan {
			return page, memory.ErrGeneration
		}
	}
	rows, err := tx.SelectMemories(sel)
	if err != nil {
		return page, err
	}
	more := len(rows) > scan
	if more {
		rows = rows[:scan]
	}
	visible := make([]memory.Entry, 0, len(rows))
	seen := map[string]bool{}
	for _, m := range rows {
		if a != "" {
			if err := checkActive(tx, m, w, a, b, sel.Now); err != nil {
				if errors.Is(err, sqlite.ErrNotFound) {
					continue
				}
				return page, err
			}
			key := id.ContentDigestJSON([]string{m.Kind, m.TopicKey, m.ConditionKey})
			if seen[key] {
				continue
			}
			seen[key] = true
			m.Entry = memberEntry(m.Entry)
			m.MatchReason = reason(m.Entry, text)
		} else {
			if err := validSource(tx, m); err != nil {
				if errors.Is(err, sqlite.ErrNotFound) {
					continue
				}
				return page, err
			}
			if m.Status == "active" && expired(m, sel.Now) {
				m.Status = "expired"
			}
			if err := annotateConflict(tx, &m, sel.Now); err != nil {
				return page, err
			}
		}
		visible = append(visible, m.Entry)
	}
	check := ""
	if skip != 0 {
		check = id.ContentDigestJSON(visible)
	}
	if cursor != "" && (skip > len(visible) || cursor != encode(sel.Start, sel.Offset, skip, check)) {
		return page, memory.ErrGeneration
	}
	end := min(skip+q.Limit, len(visible))
	page.Items = append(page.Items, visible[skip:end]...)
	page.Partial = more || sel.Start+sel.Window < n
	if end < len(visible) {
		page.NextCursor = encode(sel.Start, sel.Offset, end, id.ContentDigestJSON(visible))
	} else if more {
		page.NextCursor = encode(sel.Start, sel.Offset+scan, 0, "")
	} else if page.Partial {
		page.NextCursor = encode(sel.Start+sel.Window, 0, 0, "")
	}
	return page, nil
}

func excludeUnauthorized(tx *sqlite.Tx, sel *sqlite.MemorySelection) error {
	refs, err := tx.MemorySources(*sel)
	if err != nil {
		return err
	}
	valid := map[string]bool{}
	for _, m := range refs {
		cacheKey := m.SourceThreadID + "\x00" + m.SourceMessageID + "\x00" + m.SourceDigest
		authorized, ok := valid[cacheKey]
		if !ok {
			err := validSource(tx, m)
			if err != nil && !errors.Is(err, sqlite.ErrNotFound) {
				return err
			}
			authorized = err == nil
			valid[cacheKey] = authorized
		}
		if !authorized {
			sel.Excluded = append(sel.Excluded, m.ID)
		}
	}
	return nil
}
