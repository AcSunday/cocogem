package tasksvc

import (
	"testing"

	"github.com/AcSunday/cocogem/internal/app/usagesvc"
	"github.com/AcSunday/cocogem/internal/domain/task"
)

func TestAcceptanceTraceIsBoundToDeliveredVersionAndGeneration(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		revision, generation int
		link                 string
	}{
		{"exact", 1, 1, "exact"}, {"different revision", 2, 1, "unlinked"}, {"new evaluation", 1, 2, "unlinked"}, {"legacy", 0, 0, "unlinked"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, service, created, _ := completionFixtureAt(t, tc.revision, tc.generation)
			record, err := service.RecordCompletion(t.Context(), created.Task.ID, RecordCompletionInput{
				EvaluationGeneration: 1, InputSnapshotDigest: created.Revision.Digest, CandidateRefs: []string{"artifact:report@v2"},
				Results:       []task.CriterionResult{{CriterionID: "outcome", Result: "passed", Evidence: []string{"artifact:report@v2"}}},
				JudgeMemberID: "user", EvidenceProducer: "human_confirmed",
			})
			if tc.revision > 1 || tc.generation > 1 {
				if !IsCode(err, "invalid_request") && !IsCode(err, "evidence_stale") {
					t.Fatalf("accepted a different revision or evaluation: %+v %v", record, err)
				}
				current, err := service.Task(t.Context(), created.Task.ID)
				if err != nil || current.Task.Status == "completed" || len(current.Completions) != 0 {
					t.Fatalf("stale acceptance changed task: %v, %v", current.Task.Status, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("observation changed acceptance: %v", err)
			}
			for _, id := range []string{"run", "failed-run", "pre-task"} {
				trace, err := usagesvc.New(db).Trajectory(t.Context(), id)
				if err != nil {
					t.Fatal(err)
				}
				seen := false
				for _, o := range trace.Outcomes {
					if o.Kind == "qa" && o.State == "passed" {
						t.Error("invented QA")
					}
					if o.Kind != "acceptance" {
						continue
					}
					if o.State == "passed" && (id != "run" || tc.link != "exact") {
						t.Errorf("wrong acceptance: %+v", o)
					}
					if id == "run" && o.Link == tc.link && o.Evidence != nil && o.Evidence.ID == record.ID && o.SubjectDigest == record.SubjectDigest && (tc.link != "exact" || o.State == "passed") {
						seen = true
					}
				}
				if id == "run" && !seen {
					t.Errorf("no correctly linked observation: %+v", trace.Outcomes)
				}
			}
		})
	}
}
