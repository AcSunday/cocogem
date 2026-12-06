package workflow

import (
	appctx "github.com/AcSunday/cocogem/internal/context"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

const (
	defaultHistoryMessages = appctx.DefaultHistoryMessages
	defaultHistoryTokens   = appctx.DefaultHistoryTokens
	historyMessages        = appctx.DefaultHistoryMessages
	historyTokens          = appctx.DefaultHistoryTokens
)

// HistoryLimits bounds how much committed conversation history is inlined
// into one attempt.
type HistoryLimits = appctx.HistoryLimits

// DefaultHistoryLimits returns the default inline conversation history budget.
func DefaultHistoryLimits() HistoryLimits { return appctx.DefaultHistoryLimits() }

func (e *Engine) historyLimitsFor(member domws.Agent) HistoryLimits {
	return appctx.LimitsForMember(e.EffectiveHistoryLimits(), member)
}

func (e *Engine) historyPreviewBytes(run domexec.Run) int {
	return appctx.PreviewBytesForRun(e.EffectiveHistoryLimits(), run.Agents)
}

func messageTokens(message domconv.Message) int { return appctx.MessageTokens(message) }

func trimToTokens(value string, maxTokens int) string { return appctx.TrimToTokens(value, maxTokens) }

func recentHistory(messages []domconv.Message, excludeRunID string, maxMessages, maxTokens int) []domconv.Message {
	return appctx.RecentHistory(messages, excludeRunID, maxMessages, maxTokens)
}

func recentHistoryWithStats(messages []domconv.Message, excludeRunID string, maxMessages, maxTokens int) ([]domconv.Message, int, int) {
	return appctx.RecentHistoryWithStats(messages, excludeRunID, maxMessages, maxTokens)
}

func boundedRoundPreview(round []domconv.Message, maxMessages, maxTokens int) []domconv.Message {
	return appctx.BoundedRoundPreview(round, maxMessages, maxTokens)
}

// Handoff records exact committed inputs shared with a dependent step.
type Handoff = appctx.Handoff

func prepareHandoff(step domexec.Step, task string, messages []domconv.Message, artifacts []domconv.Artifact, sources []domconv.Source) Handoff {
	return appctx.PrepareHandoff(step, task, messages, artifacts, sources)
}

func addReferencedInputs(tx *store.Tx, step domexec.Step, threadID string, handoff *Handoff) error {
	return appctx.AddReferencedInputs(tx, step, threadID, handoff)
}
