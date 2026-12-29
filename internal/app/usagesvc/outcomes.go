package usagesvc

import (
	"slices"
	"time"

	"github.com/AcSunday/cocogem/internal/domain/task"
	"github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func summarizeGoals(facts []store.GoalFact, cutoff, now time.Time) (*task.GoalOutcomes, map[string]bool) {
	out := &task.GoalOutcomes{}
	roots := map[string]bool{}
	var durations []int64
	for _, f := range facts {
		start, ok := parseTimestamp(f.StartedAt)
		if !ok || start.Before(cutoff) || start.After(now) {
			continue
		}
		t, c := f.Task, f.Completion
		roots[t.ID] = true
		out.Started++
		if f.Manual != 0 {
			out.Intervened++
		}
		if f.Rework != 0 {
			out.Reworked++
		}
		if t.AutoAcceptanceScheduled || f.AutoAttempt != 0 {
			out.AutoAcceptanceScheduled++
		}
		if f.MergeAttempt != 0 {
			out.AutoMergeGoals++
		}
		// Reopening a goal must not erase a previously reported miss.
		out.Checked += f.Checked
		out.Missed += f.Missed
		out.Decisions += f.Decisions
		out.DecisionSamples += f.DecisionSamples
		out.DecisionActiveMS += f.DecisionMS
		if t.Status != "completed" || t.EvaluationStatus != "current" || f.Revision.Digest == "" || !c.Accepted(t, f.Revision) {
			continue
		}
		d := c.AutoDelivery
		auto := d != nil && d.Automatic && c.EvidenceProducer == "host_observed"
		if auto {
			out.AutoAccepted++
		}
		if d.Incomplete() {
			continue
		}
		finish := c.CreatedAt
		if d != nil && len(d.Targets) > 0 {
			finish = d.FinishedAt
			merged, missing := false, false
			for _, target := range d.Targets {
				if target.Action == workspace.PROnAcceptMergePR {
					merged = true
					missing = missing || !target.PRMerged
				}
			}
			if missing {
				continue
			}
			if auto && merged && !d.UserRetried {
				out.AutoMerged++
			}
		}
		out.Delivered++
		if auto && !d.UserRetried && f.Manual == 0 {
			out.Autonomous++
		}
		if end, ok := parseTimestamp(finish); ok && !end.Before(start) && !end.After(now) {
			durations = append(durations, end.Sub(start).Milliseconds())
		}
	}
	if n := len(durations); n > 0 {
		slices.Sort(durations)
		out.DurationSamples = n
		out.MedianDurationMS = (durations[(n-1)/2] + durations[n/2]) / 2
	}
	return out, roots
}

func addGoalUsage(out *task.GoalOutcomes, row store.UsageAttemptRow, tokens int64, estimate float64, estimated bool) {
	out.AttemptsTotal++
	if row.UsageKnown {
		out.AttemptsKnown++
		out.TotalTokens += tokens
	}
	if row.CostKnown {
		out.AttemptsWithCost++
		out.ReportedCostUSD += row.ReportedCostUSD
	} else if estimated {
		out.AttemptsEstimated++
		out.EstimatedCostUSD += estimate
	}
}
