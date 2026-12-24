package learningfs

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	domlearn "github.com/AcSunday/cocogem/internal/domain/learning"
)

// EncodeEntry serializes an Entry to canonical Markdown with YAML frontmatter.
// All user-meaningful state lives here so deleting learning.sqlite is lossless.
func EncodeEntry(e domlearn.Entry) ([]byte, error) {
	if !domlearn.IsValidEntryID(e.ID) {
		return nil, fmt.Errorf("invalid entry id %q", e.ID)
	}
	var out strings.Builder
	out.WriteString("---\n")
	writeKV := func(k, v string) {
		fmt.Fprintf(&out, "%s: %s\n", k, yamlQuote(v))
	}
	writeKV("id", e.ID)
	writeKV("type", string(e.Type))
	writeKV("scope", string(e.Scope))
	if e.WorkspaceID != "" {
		writeKV("workspace_id", e.WorkspaceID)
	}
	if e.SkillID != "" {
		writeKV("skill_id", e.SkillID)
	}
	writeKV("title", e.Title)
	writeKV("status", string(e.Status))
	writeKV("activation", string(e.Activation))
	fmt.Fprintf(&out, "pinned: %t\n", e.Pinned)
	writeKV("origin", string(e.Origin))
	if e.SourceThreadID != "" {
		writeKV("source_thread_id", e.SourceThreadID)
	}
	if e.SourceMessageID != "" {
		writeKV("source_message_id", e.SourceMessageID)
	}
	writeKV("created_at", e.CreatedAt)
	writeKV("updated_at", e.UpdatedAt)
	if e.LastVerifiedAt != "" {
		writeKV("last_verified_at", e.LastVerifiedAt)
	}
	if e.StatsKnown && e.PresentedCount != nil && e.AppliedCount != nil {
		fmt.Fprintf(&out, "stats_known: true\n")
		fmt.Fprintf(&out, "presented_count: %d\n", *e.PresentedCount)
		fmt.Fprintf(&out, "applied_count: %d\n", *e.AppliedCount)
	} else {
		fmt.Fprintf(&out, "stats_known: false\n")
	}
	fmt.Fprintf(&out, "recurrence_count: %d\n", e.RecurrenceCount)
	if e.SupersededBy != "" {
		writeKV("superseded_by", e.SupersededBy)
	}
	if e.Supersedes != "" {
		writeKV("supersedes", e.Supersedes)
	}
	if e.DormantKey != "" {
		writeKV("dormant_key", e.DormantKey)
	}
	if e.DormantReason != "" {
		writeKV("dormant_reason", string(e.DormantReason))
	}
	if len(e.Hints) > 0 {
		out.WriteString("hints:\n")
		for _, h := range e.Hints {
			if strings.TrimSpace(h) != "" {
				fmt.Fprintf(&out, "  - %s\n", yamlQuote(strings.TrimSpace(h)))
			}
		}
	}
	out.WriteString("---\n\n")
	body := strings.ReplaceAll(strings.TrimSpace(e.Body), "\r\n", "\n")
	if body != "" {
		out.WriteString(body)
		out.WriteString("\n")
	}
	return []byte(out.String()), nil
}

// DecodeEntry parses a Markdown document with YAML frontmatter strictly.
// Any malformed syntax or missing required field returns an error so the
// caller can isolate the single broken file without crashing the service.
func DecodeEntry(data []byte) (domlearn.Entry, error) {
	var e domlearn.Entry
	if !utf8.Valid(data) {
		return e, errors.New("file is not valid UTF-8")
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return e, errors.New("missing opening YAML frontmatter delimiter")
	}
	rest := text[4:]
	fm, body, ok := strings.Cut(rest, "\n---\n")
	if !ok {
		if strings.HasSuffix(rest, "\n---") {
			fm = strings.TrimSuffix(rest, "\n---")
			body = ""
			ok = true
		}
	}
	if !ok {
		return e, errors.New("missing closing YAML frontmatter delimiter")
	}
	lines := strings.Split(fm, "\n")
	seen := map[string]bool{}
	var presentedSet, appliedSet bool
	var presentedVal, appliedVal int
	var statsKnownExplicit bool
	var statsKnownVal bool
	for i := 0; i < len(lines); i++ {
		raw := lines[i]
		if strings.TrimSpace(raw) == "" || strings.HasPrefix(strings.TrimSpace(raw), "#") {
			continue
		}
		if strings.HasPrefix(raw, " ") || strings.HasPrefix(raw, "\t") {
			return e, fmt.Errorf("unexpected indentation on line %d", i+1)
		}
		key, val, found := strings.Cut(raw, ":")
		if !found {
			return e, fmt.Errorf("invalid frontmatter line %d", i+1)
		}
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		if key == "" || seen[key] {
			return e, fmt.Errorf("invalid or duplicate frontmatter key %q", key)
		}
		seen[key] = true
		if key == "hints" {
			if val == "" {
				for i+1 < len(lines) && (strings.HasPrefix(lines[i+1], "  - ") || strings.HasPrefix(lines[i+1], "- ")) {
					i++
					item := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(lines[i]), "-"))
					s, err := yamlUnquote(item)
					if err != nil {
						return e, fmt.Errorf("invalid hint item: %w", err)
					}
					if s != "" {
						e.Hints = append(e.Hints, s)
					}
				}
				continue
			}
			// Also tolerate JSON-style inline array: ["a", "b"].
			var arr []string
			if err := json.Unmarshal([]byte(val), &arr); err != nil {
				return e, fmt.Errorf("invalid hints field: %w", err)
			}
			e.Hints = arr
			continue
		}
		unquoted, err := yamlUnquote(val)
		if err != nil {
			return e, fmt.Errorf("invalid value for %q: %w", key, err)
		}
		switch key {
		case "id":
			e.ID = unquoted
		case "type":
			e.Type = domlearn.EntryType(unquoted)
		case "scope":
			e.Scope = domlearn.Scope(unquoted)
		case "workspace_id":
			e.WorkspaceID = unquoted
		case "skill_id":
			e.SkillID = unquoted
		case "title":
			e.Title = unquoted
		case "status":
			e.Status = domlearn.Status(unquoted)
		case "activation":
			e.Activation = domlearn.Activation(unquoted)
		case "pinned":
			b, err := strconv.ParseBool(unquoted)
			if err != nil {
				return e, fmt.Errorf("invalid pinned boolean: %w", err)
			}
			e.Pinned = b
		case "origin":
			e.Origin = domlearn.Origin(unquoted)
		case "source_thread_id":
			e.SourceThreadID = unquoted
		case "source_message_id":
			e.SourceMessageID = unquoted
		case "created_at":
			e.CreatedAt = unquoted
		case "updated_at":
			e.UpdatedAt = unquoted
		case "last_verified_at":
			e.LastVerifiedAt = unquoted
		case "stats_known":
			b, err := strconv.ParseBool(unquoted)
			if err != nil {
				return e, fmt.Errorf("invalid stats_known boolean: %w", err)
			}
			statsKnownExplicit = true
			statsKnownVal = b
		case "presented_count":
			n, err := strconv.Atoi(unquoted)
			if err != nil || n < 0 {
				return e, fmt.Errorf("invalid presented_count: %q", unquoted)
			}
			presentedSet, presentedVal = true, n
		case "applied_count":
			n, err := strconv.Atoi(unquoted)
			if err != nil || n < 0 {
				return e, fmt.Errorf("invalid applied_count: %q", unquoted)
			}
			appliedSet, appliedVal = true, n
		case "recurrence_count":
			n, err := strconv.Atoi(unquoted)
			if err != nil || n < 0 {
				return e, fmt.Errorf("invalid recurrence_count: %q", unquoted)
			}
			e.RecurrenceCount = n
		case "superseded_by":
			e.SupersededBy = unquoted
		case "supersedes":
			e.Supersedes = unquoted
		case "dormant_key":
			e.DormantKey = unquoted
		case "dormant_reason":
			e.DormantReason = domlearn.DormantReason(unquoted)
		default:
			// Tolerate harmless unknown metadata keys on forward edits.
		}
	}
	if statsKnownExplicit {
		e.StatsKnown = statsKnownVal
	} else if presentedSet || appliedSet {
		e.StatsKnown = true
	}
	if e.StatsKnown {
		if presentedSet {
			p := presentedVal
			e.PresentedCount = &p
		} else {
			z := 0
			e.PresentedCount = &z
		}
		if appliedSet {
			a := appliedVal
			e.AppliedCount = &a
		} else {
			z := 0
			e.AppliedCount = &z
		}
	}
	e.Body = strings.TrimSpace(body)
	if !domlearn.IsValidEntryID(e.ID) {
		return e, fmt.Errorf("missing or invalid id %q", e.ID)
	}
	if e.Type != domlearn.TypeHabit && e.Type != domlearn.TypeFact {
		return e, fmt.Errorf("invalid type %q", e.Type)
	}
	if e.Scope != domlearn.ScopeGlobal && e.Scope != domlearn.ScopeSkill && e.Scope != domlearn.ScopeProject {
		return e, fmt.Errorf("invalid scope %q", e.Scope)
	}
	if e.Scope == domlearn.ScopeProject && e.WorkspaceID == "" {
		return e, errors.New("project-scoped entry requires workspace_id")
	}
	if e.Scope == domlearn.ScopeSkill && e.SkillID == "" {
		return e, errors.New("skill-scoped entry requires skill_id")
	}
	switch e.Status {
	case domlearn.StatusObserving, domlearn.StatusActive, domlearn.StatusPullOnly,
		domlearn.StatusNeedsReview, domlearn.StatusRetired, domlearn.StatusDormant:
	default:
		return e, fmt.Errorf("invalid status %q", e.Status)
	}
	if e.Title == "" {
		return e, errors.New("missing title")
	}
	return e, nil
}

func yamlQuote(s string) string {
	// Always JSON-quote strings (valid YAML 1.2 scalar) to guarantee lossless
	// round-tripping of Chinese text, colons, quotes, and newlines.
	b, _ := json.Marshal(s)
	return string(b)
}

func yamlUnquote(s string) (string, error) {
	if s == "" {
		return "", nil
	}
	if strings.HasPrefix(s, `"`) {
		var out string
		if err := json.Unmarshal([]byte(s), &out); err != nil {
			return "", err
		}
		return out, nil
	}
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		return strings.ReplaceAll(s[1:len(s)-1], "''", "'"), nil
	}
	return s, nil
}
