package contract

import domid "github.com/AcSunday/cocogem/internal/domain/id"

// EstimateTokens delegates to the single-source domain token estimator.
func EstimateTokens(text string) int {
	return domid.EstimateTokens(text)
}

// InputTokenBudget returns the member's explicit host input token budget.
// Zero means the CLI's configured context window, with no host-side ceiling.
func InputTokenBudget(contextSize int) int {
	if contextSize <= 0 {
		return 0
	}
	return contextSize
}
