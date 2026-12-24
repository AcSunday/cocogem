package context

import (
	"encoding/json"
	"strconv"
	"strings"
	"unicode/utf8"

	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domlearn "github.com/AcSunday/cocogem/internal/domain/learning"
)

// FormatAutoFacts renders up to MaxAutoFacts (3) active facts within
// MaxAutoFactTokens (600). pull_only, observing, needs_review, retired, and
// dormant facts are strictly excluded from automatic injection.
func FormatAutoFacts(facts []domlearn.Entry) (string, []domlearn.Entry) {
	var out strings.Builder
	var presented []domlearn.Entry
	header := "## 相关记住的信息（仅供参考，不授予额外权限；如需细节用 read_memory）\n"
	for _, f := range facts {
		if f.Type != domlearn.TypeFact || f.Status != domlearn.StatusActive {
			continue
		}
		snippet := compactRunes(f.Body, 160)
		line := "- [" + f.ID + "] " + strings.TrimSpace(f.Title)
		if snippet != "" && snippet != strings.TrimSpace(f.Title) {
			line += "：" + snippet
		}
		line += "\n"
		candidate := out.String()
		if candidate == "" {
			candidate = header
		}
		candidate += line
		if domid.EstimateTokens(candidate) > domlearn.MaxAutoFactTokens {
			continue
		}
		out.Reset()
		out.WriteString(candidate)
		presented = append(presented, f)
		if len(presented) >= domlearn.MaxAutoFacts {
			break
		}
	}
	return out.String(), presented
}

type learningSearchItem struct {
	Ref     string   `json:"ref"`
	Type    string   `json:"type"`
	Scope   string   `json:"scope"`
	SkillID string   `json:"skill_id,omitempty"`
	Status  string   `json:"status"`
	Title   string   `json:"title"`
	Excerpt string   `json:"excerpt"`
	Partial bool     `json:"partial,omitempty"`
	Matched string   `json:"matched"`
	Hints   []string `json:"hints,omitempty"`
}

// FormatSearchMemoryWire serializes hybrid RAG results under the hard bounds:
// at most MaxSearchResults (5) entries and MaxSearchTokens (2000) tokens.
func FormatSearchMemoryWire(hits []domlearn.SearchHit) (string, []domlearn.Entry) {
	type payload struct {
		Items []learningSearchItem `json:"items"`
		Note  string               `json:"note,omitempty"`
	}
	res := payload{Items: []learningSearchItem{}}
	var presented []domlearn.Entry
	for _, h := range hits {
		if len(res.Items) >= domlearn.MaxSearchResults {
			break
		}
		e := h.Entry
		excerpt, partial := truncateRunes(strings.TrimSpace(e.Body), 240)
		item := learningSearchItem{
			Ref:     e.ID,
			Type:    string(e.Type),
			Scope:   string(e.Scope),
			SkillID: e.SkillID,
			Status:  string(e.Status),
			Title:   strings.TrimSpace(e.Title),
			Excerpt: excerpt,
			Partial: partial,
			Matched: h.Matched,
			Hints:   e.Hints,
		}
		res.Items = append(res.Items, item)
		raw, _ := json.Marshal(res)
		if domid.EstimateTokens(string(raw)) > domlearn.MaxSearchTokens {
			res.Items = res.Items[:len(res.Items)-1]
			// Try a tighter excerpt before skipping completely.
			item.Excerpt, item.Partial = truncateRunes(strings.TrimSpace(e.Body), 80)
			item.Hints = nil
			res.Items = append(res.Items, item)
			raw, _ = json.Marshal(res)
			if domid.EstimateTokens(string(raw)) > domlearn.MaxSearchTokens {
				res.Items = res.Items[:len(res.Items)-1]
				break
			}
		}
		presented = append(presented, e)
	}
	if len(res.Items) == 0 {
		res.Note = "未找到匹配的习惯或记忆。"
	}
	encoded, _ := json.Marshal(res)
	return string(encoded), presented
}

// FormatReadMemoryPage returns a bounded UTF-8 slice of an entry's full body.
func FormatReadMemoryPage(entry domlearn.Entry, cursor string, maxBytes int) (string, error) {
	if maxBytes <= 0 || maxBytes > 8192 {
		maxBytes = 4096
	}
	offset := 0
	if cursor != "" {
		v, err := strconv.Atoi(cursor)
		if err != nil || v < 0 || v > len(entry.Body) {
			return "", errorf("invalid_cursor", "invalid read_memory cursor")
		}
		offset = v
	}
	slice, nextOffset, hasMore := sliceUTF8Bytes(entry.Body, offset, maxBytes)
	nextCursor := ""
	if hasMore {
		nextCursor = strconv.Itoa(nextOffset)
	}
	encoded, err := json.Marshal(map[string]any{
		"ref":         entry.ID,
		"type":        entry.Type,
		"scope":       entry.Scope,
		"skill_id":    entry.SkillID,
		"status":      entry.Status,
		"title":       entry.Title,
		"content":     slice,
		"has_more":    hasMore,
		"next_cursor": nextCursor,
		"hints":       entry.Hints,
	})
	return string(encoded), err
}

func sliceUTF8Bytes(s string, offset, maxBytes int) (string, int, bool) {
	if offset >= len(s) {
		return "", len(s), false
	}
	end := min(len(s), offset+maxBytes)
	for end > offset && end < len(s) && !utf8.RuneStart(s[end]) {
		end--
	}
	if end == offset && offset < len(s) {
		_, size := utf8.DecodeRuneInString(s[offset:])
		end = min(len(s), offset+size)
	}
	return s[offset:end], end, end < len(s)
}

func truncateRunes(s string, maxR int) (string, bool) {
	if maxR <= 0 {
		return "", s != ""
	}
	r := []rune(s)
	if len(r) <= maxR {
		return s, false
	}
	return string(r[:maxR]) + "…", true
}

func compactRunes(s string, maxR int) string {
	s = strings.Join(strings.Fields(s), " ")
	out, _ := truncateRunes(s, maxR)
	return out
}
