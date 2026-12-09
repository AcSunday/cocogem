package context

import (
	"slices"
	"unicode/utf8"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
)

const (
	// DefaultHistoryMessages bounds committed message count in the inline window.
	DefaultHistoryMessages = 256
	// DefaultHistoryTokens bounds estimated tokens in the inline window.
	DefaultHistoryTokens = 120000
)

// HistoryLimits bounds how much committed conversation history is inlined
// into one attempt. Tokens uses domid.EstimateTokens.
type HistoryLimits struct {
	Messages int
	Tokens   int
}

// DefaultHistoryLimits returns the default inline conversation history budget.
func DefaultHistoryLimits() HistoryLimits {
	return HistoryLimits{Messages: DefaultHistoryMessages, Tokens: DefaultHistoryTokens}
}

// Normalized fills non-positive limits with platform defaults.
func (h HistoryLimits) Normalized() HistoryLimits {
	if h.Messages <= 0 {
		h.Messages = DefaultHistoryMessages
	}
	if h.Tokens <= 0 {
		h.Tokens = DefaultHistoryTokens
	}
	return h
}

// PreviewBytes chooses a per-message byte ceiling from the token budget so the
// loader retains enough text to estimate and trim by tokens while keeping huge
// bodies pageable.
func (h HistoryLimits) PreviewBytes() int {
	previewTokens := h.Normalized().Tokens / 16
	if previewTokens < 2000 {
		previewTokens = 2000
	}
	if previewTokens > 32000 {
		previewTokens = 32000
	}
	previewBytes := previewTokens * 4
	if previewBytes < 6000 {
		previewBytes = 6000
	}
	if previewBytes > 131072 {
		previewBytes = 131072
	}
	return previewBytes
}

// LimitsForMember applies an explicit member input token budget. Three fifths
// is reserved for conversation history; a member without context_size follows
// the server fallback.
func LimitsForMember(defaults HistoryLimits, member domws.Agent) HistoryLimits {
	limits := defaults.Normalized()
	if member.ContextSize > 0 {
		limits.Tokens = member.ContextSize * 3 / 5
		if limits.Tokens < 1 {
			limits.Tokens = 1
		}
	}
	return limits
}

// PreviewBytesForRun loads enough of each message for the largest explicit
// member window in a run.
func PreviewBytesForRun(defaults HistoryLimits, agents []domws.Agent) int {
	preview := defaults.Normalized().PreviewBytes()
	for _, member := range agents {
		if member.ContextSize <= 0 {
			continue
		}
		if candidate := LimitsForMember(defaults, member).PreviewBytes(); candidate > preview {
			preview = candidate
		}
	}
	return preview
}

// MessageTokens estimates token count for one message body.
func MessageTokens(message domconv.Message) int {
	return domid.EstimateTokens(message.Content)
}

// TrimBytes returns the largest valid UTF-8 prefix fitting within maxBytes.
func TrimBytes(value string, maxBytes int) string {
	if len(value) <= maxBytes {
		return value
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(value[end]) {
		end--
	}
	return value[:end]
}

// TrimToTokens keeps the largest UTF-8 prefix whose estimate fits maxTokens.
func TrimToTokens(value string, maxTokens int) string {
	if value == "" || maxTokens <= 0 {
		return ""
	}
	if domid.EstimateTokens(value) <= maxTokens {
		return value
	}
	best := ""
	low, high := 0, len(value)
	for low <= high {
		middle := (low + high) / 2
		candidate := TrimBytes(value, middle)
		if candidate == "" {
			low = middle + 1
			continue
		}
		if domid.EstimateTokens(candidate) <= maxTokens {
			best = candidate
			low = middle + 1
			continue
		}
		high = middle - 1
	}
	return best
}

// FilterMessagesForMember returns only messages visible to memberID under
// server-side audience rules.
func FilterMessagesForMember(messages []domconv.Message, memberID string) []domconv.Message {
	if len(messages) == 0 {
		return nil
	}
	visible := make([]domconv.Message, 0, len(messages))
	for _, message := range messages {
		if message.VisibleToMember(memberID) {
			visible = append(visible, message)
		}
	}
	return visible
}

// RecentHistoryForMemberWithStats filters messages to memberID's visible
// projection BEFORE round grouping so restricted rounds never leak or skew
// omitted-round accounting.
func RecentHistoryForMemberWithStats(messages []domconv.Message, memberID, excludeRunID string, maxMessages, maxTokens int) ([]domconv.Message, int, int) {
	return RecentHistoryWithStats(FilterMessagesForMember(messages, memberID), excludeRunID, maxMessages, maxTokens)
}

// RecentHistory selects whole completed rounds, preferring the newest within
// both message and token budgets.
func RecentHistory(messages []domconv.Message, excludeRunID string, maxMessages, maxTokens int) []domconv.Message {
	selected, _, _ := RecentHistoryWithStats(messages, excludeRunID, maxMessages, maxTokens)
	return selected
}

// RecentHistoryWithStats selects whole completed rounds within both budgets and
// reports how many earlier committed historical messages/rounds were omitted.
func RecentHistoryWithStats(messages []domconv.Message, excludeRunID string, maxMessages, maxTokens int) ([]domconv.Message, int, int) {
	selected := []domconv.Message{}
	tokens := 0
	latest := true
	omittedMessages := 0
	omittedRounds := 0
	budgetReached := false
	for end := len(messages); end > 0; {
		start := end - 1
		for start > 0 && messages[start-1].RunID == messages[end-1].RunID {
			start--
		}
		round := messages[start:end]
		end = start
		if round[0].RunID == excludeRunID {
			continue
		}
		complete, hasReply := true, false
		committed := make([]domconv.Message, 0, len(round))
		roundTokens := 0
		for _, message := range round {
			if message.Status != "completed" {
				complete = false
				continue
			}
			committed = append(committed, message)
			hasReply = hasReply || message.Role == "assistant"
			roundTokens += MessageTokens(message)
		}
		if !hasReply || (!complete && !latest) {
			continue
		}
		chosen := round
		if !complete {
			chosen = committed
		}
		if budgetReached {
			omittedRounds++
			omittedMessages += len(chosen)
			continue
		}
		if len(selected)+len(chosen) > maxMessages || tokens+roundTokens > maxTokens {
			budgetReached = true
			if latest {
				preview := BoundedRoundPreview(chosen, maxMessages, maxTokens)
				selected = append(preview, selected...)
				if dropped := len(chosen) - len(preview); dropped > 0 {
					omittedMessages += dropped
					omittedRounds++
				}
			} else {
				omittedRounds++
				omittedMessages += len(chosen)
			}
			latest = false
			continue
		}
		latest = false
		tokens += roundTokens
		selected = append(slices.Clone(chosen), selected...)
	}
	return selected, omittedMessages, omittedRounds
}

// BoundedRoundPreview keeps the newest completed round usable under the same
// history budgets. A count cut preserves the original task and final reply; a
// token cut gives every kept message a fair share.
func BoundedRoundPreview(round []domconv.Message, maxMessages, maxTokens int) []domconv.Message {
	if len(round) == 0 || maxMessages <= 0 || maxTokens < 0 {
		return nil
	}
	selected := slices.Clone(round)
	if len(round) > maxMessages {
		if maxMessages == 1 {
			selected = slices.Clone(round[len(round)-1:])
		} else {
			selected = append(slices.Clone(round[:1]), slices.Clone(round[len(round)-maxMessages+1:])...)
		}
	}
	remaining := maxTokens
	for i := range selected {
		original := len(selected[i].Content)
		if selected[i].ContentBytes < original {
			selected[i].ContentBytes = original
		}
		share := remaining / (len(selected) - i)
		current := MessageTokens(selected[i])
		if current > share {
			selected[i].Content = TrimToTokens(selected[i].Content, share)
			selected[i].ContentTruncated = true
		}
		remaining -= MessageTokens(selected[i])
	}
	return selected
}
