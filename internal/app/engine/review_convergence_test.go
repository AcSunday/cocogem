package engine

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func TestSubmitReviewVerdictStructuredValidation(t *testing.T) {
	t.Parallel()
	e, run, _ := collaborationFixture(t)
	author := run.Agents[1]
	reviewer := run.Agents[2]

	newReviewerStep := func() domexec.Step {
		step := domexec.Step{
			ID:          domid.NewID(),
			RunID:       run.ID,
			AgentID:     reviewer.ID,
			AgentName:   reviewer.DisplayName,
			Role:        "reviewer",
			Kind:        "relay",
			FromStepID:  domid.NewID(),
			FromAgentID: author.ID,
			Status:      "running",
		}
		collaborationWrite(t, e.Store, func(tx *store.Tx) error { return tx.SaveStep(step) })
		return step
	}

	// Approved with non_blocking_notes (up to 5) succeeds and persists notes.
	approveStep := newReviewerStep()
	approvePayload := `{"verdict":"approved","summary":"Core change verified","non_blocking_notes":["n1","n2","n3","n4","n5"]}`
	if _, err := e.submitReviewVerdict(t.Context(), run, approveStep, json.RawMessage(approvePayload)); err != nil {
		t.Fatalf("approved with 5 non_blocking_notes rejected: %v", err)
	}
	var savedApprove reviewVerdictRecord
	if err := e.Store.Read(t.Context(), func(tx *store.Tx) error {
		evs, err := tx.EventsByType(run.ID, "review_verdict_submitted")
		if err != nil {
			return err
		}
		return json.Unmarshal(evs[len(evs)-1].Data, &savedApprove)
	}); err != nil {
		t.Fatal(err)
	}
	if savedApprove.Verdict != "approved" || len(savedApprove.NonBlockingNotes) != 5 {
		t.Fatalf("unexpected persisted approved record: %+v", savedApprove)
	}

	// Reject invalid combinations.
	invalidStep := newReviewerStep()
	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "approved with blocking_issues",
			body: `{"verdict":"approved","summary":"ok","blocking_issues":[{"category":"bug","location":"a.go","evidence":"boom"}]}`,
			want: "must not carry blocking_issues",
		},
		{
			name: "changes_requested missing blocking_issues",
			body: `{"verdict":"changes_requested","summary":"needs work"}`,
			want: "requires 1 to 3 blocking_issues",
		},
		{
			name: "invalid category",
			body: `{"verdict":"changes_requested","summary":"style","blocking_issues":[{"category":"style","location":"a.go","evidence":"rename var"}]}`,
			want: "category \"style\" is invalid",
		},
		{
			name: "too many blocking_issues",
			body: `{"verdict":"changes_requested","summary":"many","blocking_issues":[
				{"category":"bug","location":"a.go:1","evidence":"e1"},
				{"category":"bug","location":"a.go:2","evidence":"e2"},
				{"category":"bug","location":"a.go:3","evidence":"e3"},
				{"category":"bug","location":"a.go:4","evidence":"e4"}
			]}`,
			want: "requires 1 to 3 blocking_issues (got 4)",
		},
		{
			name: "too many non_blocking_notes",
			body: `{"verdict":"approved","summary":"ok","non_blocking_notes":["1","2","3","4","5","6"]}`,
			want: "at most 5 items (got 6)",
		},
		{
			name: "missing location",
			body: `{"verdict":"changes_requested","summary":"bad","blocking_issues":[{"category":"bug","location":"  ","evidence":"panic"}]}`,
			want: "location must be 1 to 200",
		},
		{
			name: "missing evidence",
			body: `{"verdict":"changes_requested","summary":"bad","blocking_issues":[{"category":"regression","location":"a.go:9","evidence":""}]}`,
			want: "evidence must be 1 to 500",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := e.submitReviewVerdict(t.Context(), run, invalidStep, json.RawMessage(tc.body))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected error containing %q, got %v", tc.want, err)
			}
		})
	}

	// Valid changes_requested persists structured blocking_issues.
	rejectStep := newReviewerStep()
	rejectPayload := `{"verdict":"changes_requested","summary":"Nil slice panic","blocking_issues":[{"category":"bug","location":"verdict.go:42","evidence":"reproduced via TestNil"}]}`
	if _, err := e.submitReviewVerdict(t.Context(), run, rejectStep, json.RawMessage(rejectPayload)); err != nil {
		t.Fatalf("valid changes_requested rejected: %v", err)
	}
	var savedReject reviewVerdictRecord
	if err := e.Store.Read(t.Context(), func(tx *store.Tx) error {
		evs, err := tx.EventsByType(run.ID, "review_verdict_submitted")
		if err != nil {
			return err
		}
		return json.Unmarshal(evs[len(evs)-1].Data, &savedReject)
	}); err != nil {
		t.Fatal(err)
	}
	if len(savedReject.BlockingIssues) != 1 || savedReject.BlockingIssues[0].Category != "bug" || savedReject.BlockingIssues[0].Location != "verdict.go:42" {
		t.Fatalf("unexpected persisted blocking_issues: %+v", savedReject)
	}
}

func TestReviewConvergenceRound2PromptAndDefaultReworkCap(t *testing.T) {
	t.Parallel()
	if got := domtask.DefaultBudgetPolicy().ReworkRounds; got != 2 {
		t.Fatalf("DefaultBudgetPolicy().ReworkRounds = %d, want 2", got)
	}
	e, run, _ := collaborationFixture(t)
	author := run.Agents[1]
	reviewer := run.Agents[2]
	authorStep := domexec.Step{
		ID:          domid.NewID(),
		RunID:       run.ID,
		AgentID:     author.ID,
		AgentName:   author.DisplayName,
		Role:        "engineer",
		Kind:        "relay",
		FromAgentID: run.Agents[0].ID,
		Status:      "running",
	}
	r1 := domexec.Step{
		ID:          domid.NewID(),
		RunID:       run.ID,
		AgentID:     reviewer.ID,
		AgentName:   reviewer.DisplayName,
		Role:        "reviewer",
		Kind:        "relay",
		FromStepID:  authorStep.ID,
		FromAgentID: author.ID,
		Status:      "running",
	}
	collaborationWrite(t, e.Store, func(tx *store.Tx) error {
		if err := tx.SaveStep(authorStep); err != nil {
			return err
		}
		return tx.SaveStep(r1)
	})
	scope := &readScope{}
	build := func(step domexec.Step, agentIdx int) contract.Request {
		t.Helper()
		req, err := e.buildRequest(
			t.Context(), run, step, run.Agents[agentIdx],
			[]string{"read_file", "write_file", "run_test"}, "",
			contract.ConnectionInfo{}, contract.AdapterInfo{},
			domconv.Message{ID: domid.NewID()}, Handoff{}, scope,
			nil, nil, nil, nil, domexec.Attempt{SessionMode: "fresh"},
		)
		if err != nil {
			t.Fatal(err)
		}
		return req
	}

	// Author prompt carries push-back and low-risk fast-lane guidance.
	authorReq := build(authorStep, 1)
	for _, want := range []string{"Author push-back", "YAGNI", "Risk-tiered fast lane"} {
		if !strings.Contains(authorReq.StepTail, want) {
			t.Fatalf("author StepTail missing %q:\n%s", want, authorReq.StepTail)
		}
	}

	// Round 1 reviewer prompt states trust-boundary rule and is not in convergence mode.
	r1Req := build(r1, 2)
	if !strings.Contains(r1Req.StepTail, "trust local in-scope dependencies") || !strings.Contains(r1Req.StepTail, "non_blocking_notes") {
		t.Fatalf("round 1 reviewer StepTail missing trust/non-blocking guidance:\n%s", r1Req.StepTail)
	}
	if strings.Contains(r1Req.StepTail, "Convergence mode") {
		t.Fatalf("round 1 reviewer StepTail unexpectedly entered convergence mode:\n%s", r1Req.StepTail)
	}

	// Submit round 1 changes_requested.
	if _, err := e.submitReviewVerdict(t.Context(), run, r1, json.RawMessage(`{"verdict":"changes_requested","summary":"missing nil guard","blocking_issues":[{"category":"bug","location":"engine/foo.go:12","evidence":"TestFoo panics on nil input"}]}`)); err != nil {
		t.Fatal(err)
	}

	// Round 2 reviewer prompt enters convergence mode and pins prior blocking_issues.
	r2 := domexec.Step{
		ID:          domid.NewID(),
		RunID:       run.ID,
		AgentID:     reviewer.ID,
		AgentName:   reviewer.DisplayName,
		Role:        "reviewer",
		Kind:        "relay",
		FromStepID:  authorStep.ID,
		FromAgentID: author.ID,
		Status:      "running",
	}
	collaborationWrite(t, e.Store, func(tx *store.Tx) error { return tx.SaveStep(r2) })
	r2Req := build(r2, 2)
	for _, want := range []string{
		"Convergence mode (review round 2)",
		"Do NOT open new-scope blocking_issues",
		"[bug] engine/foo.go:12: TestFoo panics on nil input",
	} {
		if !strings.Contains(r2Req.StepTail, want) {
			t.Fatalf("round 2 reviewer StepTail missing %q:\n%s", want, r2Req.StepTail)
		}
	}

	// Submit round 2 changes_requested -> default cap (2/2) blocks further relay with silent-convergence wording.
	if _, err := e.submitReviewVerdict(t.Context(), run, r2, json.RawMessage(`{"verdict":"changes_requested","summary":"still panics","blocking_issues":[{"category":"bug","location":"engine/foo.go:12","evidence":"TestFoo still panics"}]}`)); err != nil {
		t.Fatal(err)
	}
	relayPayload := collaborationJSON(t, handoffInput{
		RequestID:     "relay-over-default-cap",
		TargetAgentID: author.ID,
		Task:          "fix again",
		Role:          "engineer",
		Mode:          "relay",
	})
	_, err := e.submitHandoff(t.Context(), run, r2, relayPayload)
	if err == nil || !strings.Contains(err.Error(), "rework limit reached (2/2") || !strings.Contains(err.Error(), "silently converge") {
		t.Fatalf("expected default 2/2 silent-convergence block, got %v", err)
	}
}

func TestCodeExpansionParsingAndTwoStageBrake(t *testing.T) {
	t.Parallel()
	numstat := strings.Join([]string{
		"30\t0\tinternal/app/engine/verdict.go",
		"400\t0\tinternal/app/engine/verdict_test.go",
		"120\t0\tweb/src/features/tasks/TaskDetail.test.tsx",
		"80\t0\tweb/src/features/tasks/TaskDetail.spec.ts",
		"50\t0\tscripts/test_helper.py",
		"60\t0\tinternal/app/engine/testdata/fixture.json",
		"40\t0\tweb/src/__tests__/util.ts",
	}, "\n")
	parsed := ParseProdDiffNumstat(numstat)
	if parsed.NetLines != 30 || len(parsed.Modules) != 1 || parsed.Modules[0] != "internal/app/engine" {
		t.Fatalf("ParseProdDiffNumstat should exclude all test files, got %+v", parsed)
	}

	// Small baseline (30 -> 70 prod lines + lots of tests) stays none.
	base := EvaluateCodeExpansion(nil, ProdDiffStats{NetLines: 30, Modules: []string{"app/engine"}}, false)
	small := EvaluateCodeExpansion(&base, ProdDiffStats{NetLines: 70, Modules: []string{"app/engine"}}, false)
	if small.Level != ExpansionNone {
		t.Fatalf("small prod bump misclassified as %s: %+v", small.Level, small)
	}

	// Large baseline (200 -> 450 prod lines, >=300 and >2x) triggers yellow.
	largeBase := EvaluateCodeExpansion(nil, ProdDiffStats{NetLines: 200, Modules: []string{"app/engine"}}, false)
	yellowLines := EvaluateCodeExpansion(&largeBase, ProdDiffStats{NetLines: 450, Modules: []string{"app/engine"}}, false)
	if yellowLines.Level != ExpansionYellow {
		t.Fatalf("expected yellow on 200->450 prod lines, got %+v", yellowLines)
	}

	// Trimming back below thresholds recovers from yellow to none.
	recovered := EvaluateCodeExpansion(&yellowLines, ProdDiffStats{NetLines: 240, Modules: []string{"app/engine"}}, false)
	if recovered.Level != ExpansionNone {
		t.Fatalf("expected recovery to none after trimming diff, got %+v", recovered)
	}

	// Touching >=2 new top-level modules triggers yellow.
	spread := EvaluateCodeExpansion(&base, ProdDiffStats{NetLines: 40, Modules: []string{"app/engine", "security", "storage"}}, false)
	if spread.Level != ExpansionYellow || len(spread.NewModules) != 2 {
		t.Fatalf("expected yellow on >=2 new modules, got %+v", spread)
	}

	// Continued growth after yellow (+110 more lines) escalates to red.
	redLines := EvaluateCodeExpansion(&yellowLines, ProdDiffStats{NetLines: 560, Modules: []string{"app/engine"}}, false)
	if redLines.Level != ExpansionRed {
		t.Fatalf("expected red on continued growth after yellow, got %+v", redLines)
	}

	// Hitting rework limit while yellow also escalates to red.
	redLimit := EvaluateCodeExpansion(&yellowLines, ProdDiffStats{NetLines: 450, Modules: []string{"app/engine"}}, true)
	if redLimit.Level != ExpansionRed {
		t.Fatalf("expected red when rework limit reached after yellow, got %+v", redLimit)
	}

	// End-to-end prompt & relay brake check.
	e, run, _ := collaborationFixture(t)
	author := run.Agents[1]
	reviewer := run.Agents[2]
	authorStep := domexec.Step{ID: domid.NewID(), RunID: run.ID, AgentID: author.ID, AgentName: author.DisplayName, Role: "engineer", Status: "running"}
	reviewerStep := domexec.Step{ID: domid.NewID(), RunID: run.ID, AgentID: reviewer.ID, AgentName: reviewer.DisplayName, Role: "reviewer", Kind: "relay", FromStepID: authorStep.ID, FromAgentID: author.ID, Status: "running"}
	collaborationWrite(t, e.Store, func(tx *store.Tx) error {
		if err := tx.SaveStep(authorStep); err != nil {
			return err
		}
		if err := tx.SaveStep(reviewerStep); err != nil {
			return err
		}
		return tx.AppendEvent(run.ID, reviewerStep.ID, reviewer.ID, "code_expansion", yellowLines)
	})
	authorReq, err := e.buildRequest(
		t.Context(), run, authorStep, author, []string{"read_file", "write_file"}, "",
		contract.ConnectionInfo{}, contract.AdapterInfo{},
		domconv.Message{ID: domid.NewID()}, Handoff{}, &readScope{},
		nil, nil, nil, nil, domexec.Attempt{SessionMode: "fresh"},
	)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(authorReq.StepTail, "Code expansion warning (YELLOW)") || !strings.Contains(authorReq.StepTail, "baseline +200 -> current +450") {
		t.Fatalf("author StepTail missing yellow expansion warning:\n%s", authorReq.StepTail)
	}

	collaborationWrite(t, e.Store, func(tx *store.Tx) error {
		return tx.AppendEvent(run.ID, reviewerStep.ID, reviewer.ID, "code_expansion", redLines)
	})
	redReq, err := e.buildRequest(
		t.Context(), run, reviewerStep, reviewer, []string{"read_file"}, "",
		contract.ConnectionInfo{}, contract.AdapterInfo{},
		domconv.Message{ID: domid.NewID()}, Handoff{}, &readScope{},
		nil, nil, nil, nil, domexec.Attempt{SessionMode: "fresh"},
	)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(redReq.StepTail, "Code expansion brake (RED)") || !strings.Contains(redReq.StepTail, "Option A") || !strings.Contains(redReq.StepTail, "Option B") {
		t.Fatalf("reviewer StepTail missing red 2-option brake:\n%s", redReq.StepTail)
	}

	relayPayload := collaborationJSON(t, handoffInput{
		RequestID:     "relay-blocked-by-red",
		TargetAgentID: author.ID,
		Task:          "add more guards",
		Role:          "engineer",
		Mode:          "relay",
	})
	if _, err := e.submitHandoff(t.Context(), run, reviewerStep, relayPayload); err == nil || !strings.Contains(err.Error(), "code expansion brake triggered (red)") {
		t.Fatalf("expected red brake to block rework relay, got %v", err)
	}
	sawBrake := false
	for _, ev := range collaborationEvents(t, e.Store, run.ID) {
		if ev.Type == "code_expansion_brake" {
			sawBrake = true
		}
	}
	if !sawBrake {
		t.Fatal("expected code_expansion_brake event after red brake rejection")
	}
}

func TestRetriedReviewerRequiresFreshVerdictAndKeepsAuthor(t *testing.T) {
	db, source, old := retrySource(t, []customStepSpec{
		{Agent: 0, Role: "engineer", Instruction: "change"},
		{Agent: 1, Role: "qa", Instruction: "review", DependsOn: []int{0}},
	}, []string{"succeeded", "failed"})
	failed := old[1]
	failed.FromStepID = old[0].ID
	failed.FromAgentID = old[0].AgentID
	failed.ReviewVerdict = "approved"
	failed.ReviewEvidence = &domexec.ReviewEvidence{Summary: "old attempt", TreeOID: "old tree"}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveStep(failed); err != nil {
			return err
		}
		plan, err := retryStepPlan(tx, "retry", source, failed.ID)
		if err != nil {
			return err
		}
		if len(plan) != 1 || plan[0].ReviewVerdict != "" || plan[0].ReviewEvidence != nil ||
			plan[0].FromStepID != old[0].ID || plan[0].FromAgentID != old[0].AgentID || len(plan[0].ContextRefs) == 0 {
			t.Fatalf("review retry reused a verdict or lost its subject: %+v", plan)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
