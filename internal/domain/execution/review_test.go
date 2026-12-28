package execution

import "testing"

func TestRequiredReviewsKeepEachReviewerAcrossRuns(t *testing.T) {
	steps := []Step{
		{ID: "author", Role: "engineer", AgentID: "dev"},
		{ID: "rejected", Role: "qa", AgentID: "alice", ReviewVerdict: "changes_requested"},
		{ID: "approved", Role: "critic", AgentID: "bob", ReviewVerdict: "approved"},
	}
	got := RequiredReviews(steps)
	if len(got) != 2 || got[0].ID != "rejected" || got[1].ID != "approved" {
		t.Fatalf("a second reviewer hid a rejection: %+v", got)
	}
	steps = append(steps,
		Step{ID: "fixed", RunID: "retry", Role: "reviewer", AgentID: "alice", Status: "succeeded", ReviewVerdict: "approved", ReviewEvidence: &ReviewEvidence{Summary: "fixed"}},
		Step{ID: "interrupted", RunID: "retry", Role: "critic", AgentID: "bob", Status: "interrupted"},
	)
	got = RequiredReviews(steps)
	if len(got) != 2 || got[0].ID != "fixed" || got[1].ID != "interrupted" {
		t.Fatalf("recheck obligations: %+v", got)
	}
}

func TestOverlappingOrFailedRecheckCannotClearARejection(t *testing.T) {
	steps := []Step{
		{ID: "rejected", Role: "qa", AgentID: "alice", ReviewVerdict: "changes_requested", ReviewEvidence: &ReviewEvidence{RecordedAt: "2026-12-28T11:00:01.1Z"}},
		{ID: "rechecked", Role: "qa", AgentID: "alice", ReviewVerdict: "approved", ReviewEvidence: &ReviewEvidence{Summary: "ok"}, StartedAt: "2026-12-28T11:00:01Z", Status: "succeeded"},
	}
	if got := RequiredReviews(steps); len(got) != 1 || got[0].ID != "rejected" {
		t.Fatalf("early approval concealed rejection: %+v", got)
	}
	steps[1].StartedAt = "2026-12-28T11:00:02Z"
	steps[1].Status = "failed"
	if got := RequiredReviews(steps); len(got) != 1 || got[0].ID != "rejected" {
		t.Fatalf("failed approval concealed rejection: %+v", got)
	}
	steps[1].Status = "succeeded"
	if got := RequiredReviews(steps); len(got) != 1 || got[0].ID != "rechecked" {
		t.Fatalf("later approval ignored: %+v", got)
	}
}

func TestApprovalRequiresAnIndependentReviewOfThisAttemptAndTree(t *testing.T) {
	step := Step{
		AgentID: "alice", FromAgentID: "dev", FromStepID: "author", Role: "qa",
		Status: "succeeded", ReviewVerdict: "approved", AttemptCount: 2,
		ReviewEvidence: &ReviewEvidence{
			AttemptID: "second", AttemptNumber: 2, Summary: "Covered retry behavior",
			ExecutionRef: "candidate", TreeOID: "tree", BaseOID: "base",
		},
	}
	if !step.ApprovedFor("candidate", "tree", "base") {
		t.Fatal("fresh approval was lost")
	}
	if step.ApprovedFor("other", "tree", "base") || step.ApprovedFor("candidate", "new", "base") || step.ApprovedFor("candidate", "tree", "new") {
		t.Fatal("approval survived a version change")
	}
	for name, change := range map[string]func(*Step){
		"legacy":      func(s *Step) { s.ReviewEvidence = nil },
		"author":      func(s *Step) { s.AgentID = "dev" },
		"no author":   func(s *Step) { s.FromAgentID = "" },
		"wrong role":  func(s *Step) { s.Role = "engineer" },
		"failed":      func(s *Step) { s.Status = "failed" },
		"retried":     func(s *Step) { s.AttemptCount++ },
		"no verdict":  func(s *Step) { s.ReviewVerdict = "" },
		"has blocker": func(s *Step) { s.ReviewEvidence.BlockingIssues = []BlockingIssue{{Category: "bug"}} },
	} {
		t.Run(name, func(t *testing.T) {
			s, e := step, *step.ReviewEvidence
			s.ReviewEvidence = &e
			change(&s)
			if s.ApprovedFor("candidate", "tree", "base") {
				t.Fatal("invalid review counted as approval")
			}
		})
	}
}

func TestRecheckMustFollowEveryOverlappingRejection(t *testing.T) {
	reject := func(id, recorded string) Step {
		return Step{ID: id, Role: "qa", AgentID: "alice", ReviewVerdict: "changes_requested", ReviewEvidence: &ReviewEvidence{RecordedAt: recorded}}
	}
	steps := []Step{
		reject("slow", "2026-12-28T11:00:05Z"),
		reject("fast", "2026-12-28T11:00:02Z"),
		{ID: "approval", Role: "qa", AgentID: "alice", Status: "succeeded", StartedAt: "2026-12-28T11:00:03Z", ReviewVerdict: "approved", ReviewEvidence: &ReviewEvidence{Summary: "ok"}},
	}
	if got := RequiredReviews(steps); len(got) != 1 || got[0].ID != "slow" {
		t.Fatalf("approval started before final rejection: %+v", got)
	}
}
