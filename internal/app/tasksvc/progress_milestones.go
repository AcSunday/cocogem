package tasksvc

import (
	"cmp"

	"github.com/AcSunday/cocogem/internal/domain/task"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// Show the handoffs of the current delivery, leaving retries and raw output in the conversation.
func progressMilestones(view TaskView, snapshot store.TaskSnapshot, steps []store.TaskStep, delivered bool) []task.TaskMilestone {
	run := snapshot.Run
	rows := []task.TaskMilestone{{Kind: "started", At: cmp.Or(run.StartedAt, run.CreatedAt)}}
	batches := map[string]bool{}
	for _, row := range steps {
		s := row.Step
		if s.RunID != run.ID {
			continue
		}
		m := task.TaskMilestone{At: s.StartedAt, ActorName: s.AgentName}
		switch {
		case s.ReviewEvidence != nil && s.ReviewVerdict == "changes_requested":
			m.Kind, m.At = "returned", cmp.Or(s.ReviewEvidence.RecordedAt, s.StartedAt)
		case s.ReportedApproval():
			m.Kind, m.At = "reviewed", cmp.Or(s.ReviewEvidence.RecordedAt, s.StartedAt)
		case s.BlindBatchID != "" && !batches[s.BlindBatchID]:
			m.Kind, m.ActorName = "parallel", ""
			batches[s.BlindBatchID] = true
		case s.BlindBatchID == "" && s.Kind == "relay" && s.FromAgentID != "" && s.FromAgentID != s.AgentID && s.StartedAt != "":
			m.Kind = "handoff"
		default:
			continue
		}
		rows = append(rows, m)
	}
	if delivered {
		rows = append(rows, task.TaskMilestone{Kind: "delivered", At: run.FinishedAt})
	}
	for _, record := range view.Completions {
		if record.Validity == "current" && record.TaskRevision == view.Task.CurrentRevision && record.EvaluationGeneration == view.Task.EvaluationGeneration && record.InputSnapshotDigest == view.Revision.Digest && view.Task.Status == "completed" {
			rows = append(rows, task.TaskMilestone{Kind: "accepted", At: record.CreatedAt})
			break
		}
	}
	return rows
}
