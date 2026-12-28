package usagesvc

import (
	"testing"

	"github.com/AcSunday/cocogem/internal/domain/conversation"
	"github.com/AcSunday/cocogem/internal/domain/execution"
	"github.com/AcSunday/cocogem/internal/domain/task"
)

func TestApplicationDoesNotBorrowReplyIdentity(t *testing.T) {
	run := execution.Run{TaskID: "task", Status: "succeeded", TaskRevision: 1, EvaluationGeneration: 1, Delivery: &conversation.Delivery{MessageIDs: []string{"old"}}}
	rev := task.TaskRevision{Digest: "input"}
	record := task.CompletionRecord{
		TaskID: "task", TaskRevision: 1, EvaluationGeneration: 1, InputSnapshotDigest: "input", SubjectDigest: "reply",
		CandidateRefs: []string{"message:old"}, EvidenceProducer: "human_confirmed", AutoDelivery: &task.CompletionDelivery{AppliedFiles: 1},
	}
	facts := completionOutcomes(run, rev, []task.CompletionRecord{record})
	if len(facts) != 2 || facts[0].Link != "exact" || facts[1].Link != "task_only" || facts[1].SubjectDigest != "" || len(facts[1].SubjectRefs) != 0 || facts[1].Reason != "applied" {
		t.Fatalf("application attributed to unverified target: %+v", facts)
	}
}

func TestIndependentChecksHaveSeparateGaps(t *testing.T) {
	steps := []execution.Step{
		{ID: "step1", Role: "qa", Status: "succeeded"},
		{ID: "step2", Role: "qa", Status: "running"},
		{ID: "step3", Role: "critic", Status: "failed"},
	}
	attempts := []execution.Attempt{
		{ID: "fail", StepID: "step1", Status: "failed"},
		{ID: "pass", StepID: "step1", Status: "succeeded"},
		{ID: "open", StepID: "step2", Status: "running"},
	}
	facts := traceOutcomes(execution.Run{}, steps, attempts, []execution.Outcome{
		{StepID: "step1", AttemptID: "pass", Kind: execution.ToolScopeOutcome, State: "read_only"},
		{StepID: "step1", AttemptID: "pass", Kind: "qa", State: "approved"},
	})
	got := map[string]string{}
	for _, f := range facts {
		if f.Kind == execution.ToolScopeOutcome {
			t.Fatalf("internal tool observation became a visible outcome: %+v", f)
		}
		if f.Kind == "qa" || f.Kind == "review" {
			got[f.StepID+"/"+f.AttemptID] = f.State
		}
	}
	if len(got) != 4 || got["step1/fail"] != "unknown" || got["step1/pass"] != "approved" || got["step2/open"] != "pending" || got["step3/"] != "unknown" {
		t.Fatal(got)
	}
}
