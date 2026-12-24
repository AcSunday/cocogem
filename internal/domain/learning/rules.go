package learning

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"unicode"
)

// Hard bounds locked by the redesign specification (§4 & §5).
const (
	MaxGlobalHabits   = 10
	MaxProjectHabits  = 10
	MaxSkillHabits    = 5
	MaxAutoFacts      = 3
	MaxAutoFactTokens = 600
	MaxSearchResults  = 5
	MaxSearchTokens   = 2000
	MaxEvidenceChars  = 30_000
	MaxIndexLines     = 200
	DecayDays         = 60
	RetentionDays     = 90
	RRFConstant       = 60.0
	CJKVectorWeight   = 1.5
	DefaultFTSWeight  = 1.0
)

// ChatIntent classifies a user chat message for deterministic signal pre-screening.
type ChatIntent string

const (
	IntentNone               ChatIntent = "none"
	IntentExplicitHabit      ChatIntent = "explicit_habit"
	IntentImplicitCorrection ChatIntent = "implicit_correction"
)

var explicitPhrases = []string{
	"以后", "每次", "默认", "记住", "不要再", "别再", "一律", "统一", "从今", "今后", "往后",
	"always", "from now on", "remember", "by default", "never again", "every time",
}

var oneOffPhrases = []string{
	"这次先", "这回先", "临时", "只改这个", "仅这一次", "仅这次", "先帮我", "本次先",
	"just this time", "for now", "only this file", "temporarily", "one-off",
}

var correctionPhrases = []string{
	"不对", "错了", "不是这样", "重做", "乱码", "漏了", "太长了", "不要输出", "不用写", "换个方式", "重新来",
	"wrong", "incorrect", "not what i asked", "garbled", "too long", "missed",
}

// ClassifyChatIntent performs deterministic pre-screening on a user message
// before enqueuing a learning analysis job.
func ClassifyChatIntent(message string) ChatIntent {
	text := strings.TrimSpace(message)
	if text == "" {
		return IntentNone
	}
	lower := strings.ToLower(text)
	hasExplicit := false
	for _, phrase := range explicitPhrases {
		if strings.Contains(lower, phrase) {
			hasExplicit = true
			break
		}
	}
	if hasExplicit {
		// Even if an explicit marker appears, a pure one-off marker without
		// durable intent is skipped unless both are present (let the model decide).
		isPureOneOff := false
		for _, phrase := range oneOffPhrases {
			if strings.Contains(lower, phrase) {
				isPureOneOff = true
				break
			}
		}
		if isPureOneOff && !strings.Contains(lower, "以后") && !strings.Contains(lower, "每次") && !strings.Contains(lower, "默认") && !strings.Contains(lower, "always") && !strings.Contains(lower, "from now on") {
			return IntentNone
		}
		return IntentExplicitHabit
	}
	for _, phrase := range oneOffPhrases {
		if strings.Contains(lower, phrase) {
			return IntentNone
		}
	}
	for _, phrase := range correctionPhrases {
		if strings.Contains(lower, phrase) {
			return IntentImplicitCorrection
		}
	}
	return IntentNone
}

// HasCJK reports whether s contains Han, Hiragana, Katakana, or Hangul runes.
func HasCJK(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) ||
			unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r) {
			return true
		}
	}
	return false
}

// NormalizeDormantKey produces a stable normalized dedupe key used to prevent
// revoked/deleted rules from being re-learned from the same signal.
func NormalizeDormantKey(entryType EntryType, scope Scope, skillID, workspaceID, title string) string {
	norm := normalizeKeyText(title)
	if norm == "" {
		return ""
	}
	ws := ""
	if scope == ScopeProject {
		ws = strings.TrimSpace(workspaceID)
	}
	sk := ""
	if scope == ScopeSkill {
		sk = strings.TrimSpace(skillID)
	}
	raw := string(entryType) + "|" + string(scope) + "|" + sk + "|" + ws + "|" + norm
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:12])
}

func normalizeKeyText(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	b.Grow(len(s))
	lastSpace := false
	for _, r := range s {
		if unicode.IsPunct(r) || unicode.IsSymbol(r) || unicode.IsSpace(r) {
			if !lastSpace && b.Len() > 0 {
				b.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		b.WriteRune(r)
		lastSpace = false
	}
	return strings.TrimSpace(b.String())
}

// IsValidEntryID reports whether id is safe as a single filename stem.
func IsValidEntryID(id string) bool {
	if id == "" || len(id) > 100 {
		return false
	}
	for _, r := range id {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			continue
		}
		return false
	}
	return true
}
