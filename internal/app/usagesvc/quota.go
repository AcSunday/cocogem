package usagesvc

import "github.com/AcSunday/cocogem/internal/domain/task"

// Quota is a point-in-time observation. Only consumption is additive.
func summarizeQuotas(waits []task.ResourceWait, query UsageQuery) []task.QuotaSummary {
	index := map[string]int{}
	var groups []task.QuotaSummary
	for _, wait := range waits {
		if query.Executor != "" && wait.Provider != query.Executor || query.AgentID != "" && wait.AgentID != query.AgentID {
			continue
		}
		known := wait.SubscriptionRef != ""
		key := wait.SubscriptionRef
		if !known {
			key = "unknown:" + wait.Provider
		}
		i, found := index[key]
		if !found {
			i = len(groups)
			index[key] = i
			groups = append(groups, task.QuotaSummary{Provider: wait.Provider, SubscriptionKnown: known})
		}
		group := &groups[i]
		group.WaitingTasks++
		when, _ := parseTimestamp(wait.ObservedAt)
		last, _ := parseTimestamp(group.ObservedAt)
		if group.WaitingTasks == 1 || when.After(last) {
			group.ObservedAt, group.Source = wait.ObservedAt, wait.Source
			if known {
				group.Remaining, group.ResetAt = wait.Remaining, wait.ResetAt
			}
		}
	}
	return groups
}
