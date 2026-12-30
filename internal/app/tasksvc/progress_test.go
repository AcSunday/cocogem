package tasksvc

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/AcSunday/cocogem/internal/domain/conversation"
	"github.com/AcSunday/cocogem/internal/domain/execution"
	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/domain/task"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func writeProgress(t *testing.T, db *store.Store, f func(tx *store.Tx) error) {
	t.Helper()
	if err := db.Write(t.Context(), f); err != nil {
		t.Fatal(err)
	}
}

func progressRun(view TaskView, runID string) execution.Run {
	return execution.Run{
		ID: runID, WorkspaceID: view.Task.WorkspaceID, ThreadID: view.Task.ThreadID,
		TaskID: view.Task.ID, TaskRevision: view.Task.CurrentRevision, EvaluationGeneration: view.Task.EvaluationGeneration,
		CreatedAt: id.Now(), Status: "succeeded", FinishedAt: id.Now(),
		Delivery: &conversation.Delivery{MessageIDs: []string{"answer-" + runID}},
	}
}

func saveReply(tx *store.Tx, run execution.Run) error {
	if err := tx.InsertRun(run, run.ID, run.ID); err != nil {
		return err
	}
	return tx.SaveMessage(conversation.Message{
		ID: run.Delivery.MessageIDs[0], RunID: run.ID, ThreadID: run.ThreadID,
		Status: "completed", Role: "assistant", Content: "Unstructured reply must not become a finding",
	})
}

func readProgress(t *testing.T, service *Service, key string) *task.TaskProgress {
	t.Helper()
	view, err := service.Task(t.Context(), key)
	if err != nil || view.Progress == nil {
		t.Fatalf("task progress unavailable: %v, %+v", err, view.Progress)
	}
	return view.Progress
}

func TestProgressOnlyShowsDeliveredEvidenceForCurrentVersion(t *testing.T) {
	db, service, thread := setup(t)
	view := create(t, service, thread)
	run := progressRun(view, "literature")
	run.Delivery.ArtifactRefs = []conversation.ArtifactRef{{ID: "paper", Version: 2}}
	writeProgress(t, db, func(tx *store.Tx) error {
		if err := saveReply(tx, run); err != nil {
			return err
		}
		if err := tx.SaveSource(conversation.Source{ID: "source", Kind: "pdf", WorkspaceID: run.WorkspaceID, ThreadID: run.ThreadID, RunID: run.ID, Content: "measured result"}); err != nil {
			return err
		}
		for _, v := range []int{1, 2, 3} {
			if err := tx.SaveArtifact(conversation.Artifact{
				ID: "paper", Version: v, Revision: 1, Type: "research_report", RunID: run.ID, ThreadID: thread.ID,
				Title: "Comparison", Body: "full paper", Limitations: []string{"Small sample"},
				Findings: []conversation.Finding{{Title: fmt.Sprintf("No measurable effect v%d", v), Status: "supported", SourceIDs: []string{"source"}}},
			}); err != nil {
				return err
			}
		}
		return nil
	})
	p := readProgress(t, service, view.Task.ID)
	if p.Phase != "review" || p.Outcome != "No measurable effect v2" || p.Limitation != "Small sample" || len(p.Results) != 1 || p.Results[0].Version != 2 {
		t.Fatalf("wrong delivery: %+v", p)
	}
	board, err := service.TaskBoard(t.Context())
	if err != nil || len(board.Tasks) != 1 || board.Tasks[0].Progress == nil || board.Tasks[0].Progress.Outcome != p.Outcome {
		t.Fatalf("different board result: %+v, %v", board, err)
	}
	writeProgress(t, db, func(tx *store.Tx) error {
		view.Task.EvaluationGeneration++
		return tx.SaveTask(view.Task, view.Task.CurrentRevision)
	})
	p = readProgress(t, service, view.Task.ID)
	if p.Phase == "review" || p.Outcome != "" || len(p.Results) > 0 {
		t.Fatalf("obsolete findings survived: %+v", p)
	}
}

func TestProgressDoesNotPromoteMissingEvidenceOrFailedWork(t *testing.T) {
	for _, status := range []string{"succeeded", "failed"} {
		t.Run(status, func(t *testing.T) {
			db, service, th := setup(t)
			view := create(t, service, th)
			run := progressRun(view, status)
			run.Status = status
			run.Delivery.ArtifactRefs = []conversation.ArtifactRef{{ID: "missing", Version: 3}}
			writeProgress(t, db, func(tx *store.Tx) error {
				if status == "failed" {
					return saveReply(tx, run)
				}
				return tx.InsertRun(run, "no-reply", "no-reply")
			})
			p := readProgress(t, service, view.Task.ID)
			if p.Phase == "review" || p.Outcome != "" || len(p.Results) > 0 {
				t.Fatalf("invented delivery: %+v", p)
			}
		})
	}
}

func addProgressChild(t *testing.T, db *store.Store, s *Service, parent TaskView, name string) TaskView {
	t.Helper()
	th := conversation.Thread{ID: name, WorkspaceID: parent.Task.WorkspaceID, Title: name, CoordinatorID: "owner", AgentIDs: []string{"owner"}, Revision: 1, UpdatedAt: id.Now()}
	writeProgress(t, db, func(tx *store.Tx) error { return tx.SaveThread(th) })
	child, err := s.CreateTask(t.Context(), CreateTaskInput{
		WorkspaceID: th.WorkspaceID, ParentID: parent.Task.ID, ThreadID: th.ID,
		OwnerMemberID: "owner", Goal: name, AllowedActions: []string{"read"}, SourceMessageID: name, AcceptedBy: "user",
	})
	if err != nil {
		t.Fatal(err)
	}
	return child
}

func TestProgressRollsUpDecisionsAndResultsInOneSnapshot(t *testing.T) {
	db, s, th := setup(t)
	root := create(t, s, th)
	child := addProgressChild(t, db, s, root, "stock")
	first, err := s.AskQuestion(t.Context(), child.Task.ID, "task", "Keep compatibility?", []string{"yes"}, "yes")
	if err != nil {
		t.Fatal(err)
	}
	writeProgress(t, db, func(tx *store.Tx) error {
		taskRow, err := tx.Task(child.Task.ID)
		if err != nil {
			return err
		}
		taskRow.PR = &task.TaskPRState{Status: "open", RepoURL: "https://example.org/team/stock.git", PRURL: "https://example.org/team/stock/pull/47", PRNumber: 47}
		return tx.SaveTask(taskRow, taskRow.CurrentRevision)
	})
	before := db.QueryCount()
	p := readProgress(t, s, root.Task.ID)
	small := db.QueryCount() - before
	if p.Phase != "needs_answer" || p.Action.TaskID != child.Task.ID || p.Action.QuestionID != first.ID || p.Action.Prompt != first.Body || len(p.Results) != 1 || p.Results[0].PRNumber != 47 || p.Results[0].Title != "stock" {
		t.Fatalf("missing child action or PR: %+v", p)
	}
	for i := range 8 {
		other := addProgressChild(t, db, s, root, fmt.Sprintf("other%d", i))
		if _, err := s.AskQuestion(t.Context(), other.Task.ID, "task", "Other choice?", nil, ""); err != nil {
			t.Fatal(err)
		}
	}
	before = db.QueryCount()
	p = readProgress(t, s, root.Task.ID)
	if large := db.QueryCount() - before; large != small || p.Decisions != 9 || p.Action.TaskID != child.Task.ID {
		t.Fatalf("detail queries %d -> %d, decisions %+v", small, large, p)
	}
	board, err := s.ProjectOverview(t.Context(), th.WorkspaceID)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range board.Tasks {
		if v.Task.ID == root.Task.ID && (v.Progress == nil || v.Progress.Decisions != 9 || v.Progress.Action.TaskID != child.Task.ID) {
			t.Fatalf("overview mismatch: %+v", v.Progress)
		}
	}
}

func TestReviewIssuesSurviveRestartAndRequireEveryReporter(t *testing.T) {
	db, s, th := setup(t)
	view := create(t, s, th)
	run := progressRun(view, "review")
	steps := []execution.Step{}
	review := func(member, verdict string) {
		key := fmt.Sprintf("step-%d", len(steps))
		e := &execution.ReviewEvidence{AttemptID: key, AttemptNumber: 1, Summary: "Checkout charges twice"}
		if verdict == "changes_requested" {
			e.BlockingIssues = []execution.BlockingIssue{{Category: "bug", Location: "checkout", Evidence: "Two charges on retry"}}
		}
		steps = append(steps, execution.Step{ID: key, RunID: run.ID, Role: "qa", AgentID: member, AgentName: member, FromAgentID: "author", FromStepID: "first", AttemptCount: 1, Status: "succeeded", ReviewVerdict: verdict, ReviewEvidence: e})
	}
	review("Alice", "changes_requested")
	review("Alice", "changes_requested") // The same report in a later round stays one piece of evidence.
	review("Alice", "approved")
	steps[len(steps)-1].FromAgentID, steps[len(steps)-1].FromStepID = "another-author", "other"
	review("Bob", "changes_requested")
	review("Bob", "approved")
	writeProgress(t, db, func(tx *store.Tx) error {
		if err := saveReply(tx, run); err != nil {
			return err
		}
		for _, step := range steps {
			if err := tx.SaveStep(step); err != nil {
				return err
			}
		}
		return nil
	})
	p := readProgress(t, s, view.Task.ID)
	if p.Phase == "review" || p.OpenIssues != 1 || p.Reviews != 2 || p.Approved != 1 || len(p.Issues) != 1 || len(p.Issues[0].Evidence) != 2 || p.Issues[0].Evidence[0].Resolved || !p.Issues[0].Evidence[1].Resolved {
		t.Fatalf("conflicting reviews: %+v", p)
	}
	stableID := p.Issues[0].ID
	review("Alice", "approved")
	writeProgress(t, db, func(tx *store.Tx) error { return tx.SaveStep(steps[len(steps)-1]) })
	writeProgress(t, db, func(tx *store.Tx) error {
		return tx.AppendEvent(run.ID, steps[0].ID, steps[0].AgentID, "review_verdict_submitted", steps[0].ReviewEvidence)
	})
	stats, err := db.ArchiveColdEvents(t.Context(), store.ArchiveOptions{RetentionDays: 1, Now: func() time.Time { return time.Now().AddDate(0, 0, 10) }})
	if err != nil || stats.ArchivedEvents != 1 {
		t.Fatalf("archive: %+v, %v", stats, err)
	}
	dbPath := filepath.Join(filepath.Dir(db.ArchiveDir()), "state.sqlite")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	p = readProgress(t, New(reopened, nil), view.Task.ID)
	if p.Phase != "review" || p.OpenIssues != 0 || p.Approved != 2 || len(p.Issues) != 1 || p.Issues[0].ID != stableID || p.Issues[0].Status != "resolved" {
		t.Fatalf("issue did not resolve in place: %+v", p)
	}
}

func TestChildCanWakeWithoutDeliveringOrPassingAcceptance(t *testing.T) {
	db, s, thread := setup(t)
	root := create(t, s, thread)
	child := addProgressChild(t, db, s, root, "trial")
	writeProgress(t, db, func(tx *store.Tx) error {
		if err := saveReply(tx, progressRun(root, "parent")); err != nil {
			return err
		}
		run := progressRun(child, "trial")
		run.Status = "failed"
		return saveReply(tx, run)
	})
	p := readProgress(t, s, root.Task.ID)
	if p.Phase != "needs_retry" || p.Action.TaskID != child.Task.ID || p.Children == nil || p.Children.Settled != 1 || p.Children.Delivered != 0 || p.Children.Accepted != 0 {
		t.Fatalf("failed trial: %+v", p)
	}
	writeProgress(t, db, func(tx *store.Tx) error {
		child.Task.EvaluationGeneration++
		return tx.SaveTask(child.Task, child.Task.CurrentRevision)
	})
	p = readProgress(t, s, root.Task.ID)
	if p.Phase == "review" || p.Children.Settled != 0 {
		t.Fatalf("stale trial woke the parent: %+v", p)
	}
	writeProgress(t, db, func(tx *store.Tx) error {
		child.Task.Status = "canceled"
		return tx.SaveTask(child.Task, child.Task.CurrentRevision)
	})
	p = readProgress(t, s, root.Task.ID)
	if p.Phase == "review" || p.Children.Settled != 1 || p.Children.Canceled != 1 || p.Children.Delivered != 0 || p.Children.Accepted != 0 {
		t.Fatalf("cancellation counted as delivery: %+v", p)
	}
	// When another child delivers cleanly, canceling the unneeded sibling must
	// not permanently trap the parent in waiting_other/subtasks.
	delivered := addProgressChild(t, db, s, root, "needed")
	writeProgress(t, db, func(tx *store.Tx) error {
		return saveReply(tx, progressRun(delivered, "needed"))
	})
	p = readProgress(t, s, root.Task.ID)
	if p.Phase != "review" || p.Children.Canceled != 1 || p.Children.Delivered != 1 || p.Children.Total != 2 {
		t.Fatalf("canceled sibling bricked parent review: %+v", p)
	}
}

func TestProgressPreservesBlockersUntilCurrentPRRecheck(t *testing.T) {
	db, s, thread := setup(t)
	view := create(t, s, thread)
	run := progressRun(view, "release")
	run.ExecutionRef = "candidate"
	view.Task.PR = &task.TaskPRState{ExecutionID: run.ExecutionRef, TaskRevision: run.TaskRevision, BaseSHA: "base", RunID: run.ID, Status: "open", HeadCommitSHA: "new", PRNumber: 52, Verification: &task.PRVerification{VerifiedHeadSHA: "new", TreeOID: "tree-b", ReviewerIDs: []string{"Alice", "Bob"}, TestsPassed: true, IndependentTestsPassed: true}}
	step := func(key, member, verdict, tree string) execution.Step {
		proof := &execution.ReviewEvidence{ExecutionRef: run.ExecutionRef, AttemptID: key, AttemptNumber: 1, TreeOID: tree, BaseOID: "base", Summary: "Save action fails offline"}
		if verdict == "changes_requested" {
			proof.BlockingIssues = []execution.BlockingIssue{{Category: "regression", Location: "editor", Evidence: "Missing save"}}
		}
		return execution.Step{ID: key, AgentID: member, Role: "qa", RunID: run.ID, FromAgentID: "engineer", FromStepID: "author", AttemptCount: 1, Status: "succeeded", ReviewVerdict: verdict, ReviewEvidence: proof}
	}
	writeProgress(t, db, func(tx *store.Tx) error {
		if err := tx.SaveTask(view.Task, view.Task.CurrentRevision); err != nil {
			return err
		}
		if err := saveReply(tx, run); err != nil {
			return err
		}
		if err := tx.SaveExecution(execution.WorkspaceExecution{
			ID: run.ExecutionRef, WorkspaceID: thread.WorkspaceID, TaskID: view.Task.ID, ThreadID: thread.ID, Kind: "git_worktree",
			Path: "/tmp/candidate", CanonicalRoot: "/tmp/project", BaseRevision: "base", PRMode: true, LeaseEpoch: 1, Status: "completed",
		}); err != nil {
			return err
		}
		for _, check := range []execution.Step{
			step("1", "Alice", "changes_requested", "tree-a"),
			step("2", "Bob", "approved", "tree-a"),
			{ID: "repair", AgentID: "engineer", Role: "engineer", Status: "succeeded", Kind: "relay", RunID: run.ID},
			step("3", "Bob", "approved", "tree-b"),
		} {
			if err := tx.SaveStep(check); err != nil {
				return err
			}
		}
		return nil
	})
	p := readProgress(t, s, view.Task.ID)
	if p.Approved != 1 || p.Phase == "review" || p.OpenIssues != 1 || p.Issues[0].Status != "retest" {
		t.Fatalf("old check reused: %+v", p)
	}
	writeProgress(t, db, func(tx *store.Tx) error { return tx.SaveStep(step("4", "Alice", "approved", "tree-b")) })
	p = readProgress(t, s, view.Task.ID)
	if p.Approved != 2 || p.Phase != "review" || p.OpenIssues != 0 {
		t.Fatalf("new checks absent: %+v", p)
	}
	current := view.Task.PR
	for name, change := range map[string]func(*task.TaskPRState){
		"run before upstream update": func(p *task.TaskPRState) { p.RunID = "prior" },
		"other revision":             func(p *task.TaskPRState) { p.TaskRevision++ },
		"other candidate":            func(p *task.TaskPRState) { p.ExecutionID = "other" },
		"other base":                 func(p *task.TaskPRState) { p.BaseSHA = "other" },
	} {
		t.Run(name, func(t *testing.T) {
			stale := *current
			change(&stale)
			view.Task.PR = &stale
			writeProgress(t, db, func(tx *store.Tx) error { return tx.SaveTask(view.Task, view.Task.CurrentRevision) })
			p := readProgress(t, s, view.Task.ID)
			if p.Approved != 0 || p.Phase == "review" || p.OpenIssues != 1 || len(p.Results) != 1 || p.Results[0].Status != "previous" {
				t.Fatalf("stale PR still current: %+v", p)
			}
		})
	}
	view.Task.PR = current
	writeProgress(t, db, func(tx *store.Tx) error {
		view.Task.PR.HeadCommitSHA = "even-newer"
		return tx.SaveTask(view.Task, view.Task.CurrentRevision)
	})
	p = readProgress(t, s, view.Task.ID)
	if p.Approved != 0 || p.Phase == "review" || p.OpenIssues != 1 {
		t.Fatalf("old checks survived a new head: %+v", p)
	}
}

func TestProgressPrefersBlockingQuestionsAndClearsOldChoices(t *testing.T) {
	_, s, thread := setup(t)
	view := create(t, s, thread)
	if _, err := s.AskQuestion(t.Context(), view.Task.ID, "branch", "Optional format?", nil, ""); err != nil {
		t.Fatal(err)
	}
	q, err := s.AskQuestion(t.Context(), view.Task.ID, "task", "Change the goal?", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	p := readProgress(t, s, view.Task.ID)
	if p.Action.QuestionID != q.ID || p.Decisions != 2 {
		t.Fatalf("wrong next decision: %+v", p)
	}
	if _, err := s.AnswerQuestion(t.Context(), view.Task.ID, q.ID, "No", "answer", view.Task.CurrentRevision); err != nil {
		t.Fatal(err)
	}
	p = readProgress(t, s, view.Task.ID)
	if p.Decisions != 1 || p.Action.Prompt != "Optional format?" {
		t.Fatalf("next decision missing: %+v", p)
	}
	if _, err := s.ReviseTask(t.Context(), view.Task.ID, 1, ReviseTaskInput{Goal: "Updated", SourceMessageID: "updated", AcceptedBy: "user", Acceptance: view.Revision.Acceptance}); err != nil {
		t.Fatal(err)
	}
	p = readProgress(t, s, view.Task.ID)
	if p.Decisions != 0 || p.Action.QuestionID != "" {
		t.Fatalf("old question still offered: %+v", p)
	}
}

func TestProgressReworkInvalidatesPriorApprovalsAndKeepsOnlyKeyMilestones(t *testing.T) {
	db, s, thread := setup(t)
	view := create(t, s, thread)
	run := progressRun(view, "revision")
	writeProgress(t, db, func(tx *store.Tx) error {
		if err := saveReply(tx, run); err != nil {
			return err
		}
		for _, step := range []execution.Step{
			{ID: "precheck", AgentID: "QA", Role: "qa", Status: "succeeded", RunID: run.ID, FromAgentID: "author", FromStepID: "first", AttemptCount: 1, ReviewVerdict: "approved", ReviewEvidence: &execution.ReviewEvidence{AttemptID: "a", AttemptNumber: 1, Summary: "All good"}},
			{ID: "fix", AgentID: "author", Role: "engineer", Kind: "relay", Status: "succeeded", RunID: run.ID, FromAgentID: "lead", StartedAt: id.Now()},
		} {
			if err := tx.SaveStep(step); err != nil {
				return err
			}
		}
		return nil
	})
	p := readProgress(t, s, view.Task.ID)
	if p.Approved != 0 || p.Reviews != 1 || p.Phase == "review" || p.OpenIssues != 0 {
		t.Fatalf("pre-edit review accepted: %+v", p)
	}
	if len(p.Milestones) != 3 || p.Milestones[0].Kind != "started" || p.Milestones[1].Kind != "reviewed" || p.Milestones[2].Kind != "handoff" {
		t.Fatalf("a post-approval edit needs another review before delivery: %+v", p.Milestones)
	}
}

func TestProgressDoesNotInventPRVerificationOrPublicLinks(t *testing.T) {
	db, s, thread := setup(t)
	view := create(t, s, thread)
	run := progressRun(view, "unverified")
	view.Task.PR = &task.TaskPRState{Status: "push_failed", RepoURL: "https://example.org/a/shop.git", HeadCommitSHA: "a", PushedCommitSHA: "a", PRURL: "https://user:secret@example.org/secret"}
	writeProgress(t, db, func(tx *store.Tx) error {
		if err := tx.SaveTask(view.Task, view.Task.CurrentRevision); err != nil {
			return err
		}
		return saveReply(tx, run)
	})
	p := readProgress(t, s, view.Task.ID)
	if p.Phase == "review" || len(p.Results) != 1 || p.Results[0].URL != "" || p.Results[0].Status != "create_failed" {
		t.Fatalf("misleading PR progress: %+v", p)
	}
}

func TestUnattendedDeliveryStaysOutOfManualReview(t *testing.T) {
	v := TaskView{Task: task.Task{ID: "t", ThreadID: "thread", Status: "ready", CurrentRevision: 2, EvaluationGeneration: 1}, Revision: task.TaskRevision{Digest: "version"}}
	r := progressRun(v, "r")
	s := store.TaskSnapshot{Run: r, Replies: 1, ExpectedReplies: 1}
	for _, phase := range []string{task.AutomationInspect, task.AutomationWaiting, task.AutomationPublishing, task.AutomationReview} {
		v.Task.Automation = &task.DeliveryAutomation{RunID: r.ID, Phase: phase, Reason: "ci_pending"}
		p := projectTaskProgress(v, s, nil, nil, nil, nil, false)
		if p.Phase != "delivering" || p.Activity != phase || p.Decisions != 0 || p.WaitingReason != "ci_pending" {
			t.Fatal(p)
		}
	}
	for _, reason := range []string{"ci_failed", "publish_uncertain", "changed", "review_unavailable"} {
		v.Task.Automation = &task.DeliveryAutomation{RunID: r.ID, Phase: task.AutomationManual, Reason: reason}
		p := projectTaskProgress(v, s, nil, nil, nil, nil, false)
		if p.Phase != "verification" || p.Decisions != 1 || p.Action.Kind == "review" || p.WaitingReason != reason {
			t.Errorf("stopped delivery offered as ready: %+v", p)
		}
	}
	v.Task.Status = "completed"
	v.Task.Automation.Phase = task.AutomationDone
	v.Completions = []task.CompletionRecord{{TaskID: "t", TaskRevision: 2, EvaluationGeneration: 1, Validity: "current", InputSnapshotDigest: "version", CandidateRefs: []string{"artifact:r1@v3"}, AutoDelivery: &task.CompletionDelivery{Pending: true}}}
	artifacts := []store.TaskArtifact{{ID: "r1", Version: 3, Status: "delivered", RunID: "earlier", Type: "research_report", Finding: "Confirmed"}}
	p := projectTaskProgress(v, s, nil, nil, nil, artifacts, true)
	if p.Phase != "delivering" || p.Activity != "finishing" || p.Decisions != 0 {
		t.Fatalf("pending projected as done: %+v", p)
	}
	v.Completions[0].AutoDelivery.Pending = false
	p = projectTaskProgress(v, s, nil, nil, nil, artifacts, true)
	if p.Phase != "completed" || p.Outcome != "Confirmed" || p.Results[0].Status != "delivered" {
		t.Fatalf("accepted report marked stale: %+v", p)
	}
}

func TestProgressCountsOriginalResearchCapturesOnceInCurrentWork(t *testing.T) {
	db, s, thread := setup(t)
	v := create(t, s, thread)
	run := progressRun(v, "research")
	run.Status, run.FinishedAt, run.Delivery = "running", "", nil
	writeProgress(t, db, func(tx *store.Tx) error {
		if err := tx.InsertRun(run, run.ID, run.ID); err != nil {
			return err
		}
		if err := tx.SaveStep(execution.Step{ID: "collect", AgentID: "author", Role: "researcher", Status: "running", RunID: run.ID}); err != nil {
			return err
		}
		for i, row := range []conversation.Source{
			{Kind: "pdf", Content: "original"},
			{Kind: "web", Content: "original"},
			{Kind: "csv", Content: "data"},
			{Kind: "search_snippet", Content: "lead"},
			{Kind: "command", Content: "output"},
			{Kind: "web", Content: "partial", Truncated: true},
			{Kind: "pdf", Content: "unparsed", ParseError: "unreadable"},
			{Kind: "html", Content: "private", Audience: "private"},
			{Kind: "pdf", Content: "blind", Audience: "blind"},
			{Kind: "pdf", Content: ""},
		} {
			row.ID, row.WorkspaceID, row.ThreadID, row.RunID = fmt.Sprint(i), run.WorkspaceID, run.ThreadID, run.ID
			row.ContentDigest = id.ContentDigestString(row.Content)
			if err := tx.SaveSource(row); err != nil {
				return err
			}
		}
		return nil
	})
	p := readProgress(t, s, v.Task.ID)
	if p.Phase != "running" || p.CapturedSources != 2 || p.Activity != "researching" || p.Outcome != "" {
		t.Fatalf("counted hints, duplicates or hidden evidence: %+v", p)
	}
	board, err := s.TaskBoard(t.Context())
	if err != nil || len(board.Tasks) != 1 || board.Tasks[0].Progress.CapturedSources != 2 {
		t.Fatalf("different board snapshot %+v %v", board, err)
	}
	writeProgress(t, db, func(tx *store.Tx) error {
		v.Task.EvaluationGeneration++
		return tx.SaveTask(v.Task, v.Task.CurrentRevision)
	})
	if p = readProgress(t, s, v.Task.ID); p.CapturedSources != 0 {
		t.Fatalf("inherited old research captures %+v", p)
	}
}

func TestProgressDoesNotShowFindingWithMissingSource(t *testing.T) {
	db, s, thread := setup(t)
	v := create(t, s, thread)
	run := progressRun(v, "unverified-finding")
	run.Delivery.ArtifactRefs = []conversation.ArtifactRef{{ID: "paper", Version: 1}}
	writeProgress(t, db, func(tx *store.Tx) error {
		if err := saveReply(tx, run); err != nil {
			return err
		}
		return tx.SaveArtifact(conversation.Artifact{ID: "paper", Version: 1, Revision: 1, Type: "research_report", RunID: run.ID, ThreadID: thread.ID,
			Title: "Comparison", Body: "Draft", Findings: []conversation.Finding{{Title: "Missing support", Status: "supported", SourceIDs: []string{"gone"}}},
		})
	})
	if p := readProgress(t, s, v.Task.ID); p.Outcome != "" || len(p.Results) != 1 {
		t.Fatalf("a missing citation became a headline: %+v", p)
	}
}

// BenchmarkTaskBoardLongThread exercises many goals and replies in one
// conversation. Counting SELECTs alone misses work inside each SELECT.
func BenchmarkTaskBoardLongThread(b *testing.B) {
	for _, n := range []int{20, 300, 3000} {
		b.Run(fmt.Sprintf("%d", n), func(b *testing.B) {
			db, svc, thread := setup(b)
			err := db.Write(b.Context(), func(tx *store.Tx) error {
				for i := range n {
					key := fmt.Sprintf("goal-%06d", i)
					row := task.Task{
						ID: key, WorkspaceID: thread.WorkspaceID, ThreadID: thread.ID,
						RootTaskID: key, BudgetAccountID: "budget-" + key, CurrentRevision: 1,
						EvaluationGeneration: 1, Status: "ready", Title: "Verify " + key, CreatedAt: id.Now(), UpdatedAt: id.Now(),
					}
					if err := tx.InsertTask(row); err != nil {
						return err
					}
					if err := tx.InsertBudgetAccount(task.BudgetAccount{
						ID: row.BudgetAccountID, RootTaskID: key, Revision: 1, Policy: task.DefaultBudgetPolicy(), UpdatedAt: id.Now(),
					}); err != nil {
						return err
					}
					if err := tx.InsertTaskRevision(task.TaskRevision{TaskID: key, Revision: 1, Goal: row.Title, Digest: key, CreatedAt: id.Now()}); err != nil {
						return err
					}
					if err := saveReply(tx, progressRun(TaskView{Task: row}, "run-"+key)); err != nil {
						return err
					}
				}
				return nil
			})
			if err != nil {
				b.Fatal(err)
			}
			before := db.QueryCount()
			b.ReportAllocs()
			for b.Loop() {
				board, err := svc.TaskBoard(b.Context())
				if err != nil {
					b.Fatal(err)
				}
				if len(board.Tasks) != n {
					b.Fatalf("got %d tasks, want %d", len(board.Tasks), n)
				}
			}
			b.ReportMetric(float64(db.QueryCount()-before)/float64(b.N), "queries/op")
		})
	}
}

func TestProgressKeepsReviewedReportDeliveredAcrossContinuation(t *testing.T) {
	db, service, thread := setup(t)
	view := create(t, service, thread)
	authorRun := progressRun(view, "author-run")
	authorRun.CreatedAt = "2026-12-30T10:00:00Z"
	authorRun.FinishedAt = "2026-12-30T10:01:00Z"
	reportRef := conversation.ArtifactRef{ID: "report-1", Version: 1}
	authorRun.Delivery.ArtifactRefs = []conversation.ArtifactRef{reportRef}

	reviewRun := execution.Run{
		ID: "review-run", WorkspaceID: view.Task.WorkspaceID, ThreadID: view.Task.ThreadID,
		TaskID: view.Task.ID, TaskRevision: view.Task.CurrentRevision, EvaluationGeneration: view.Task.EvaluationGeneration,
		CreatedAt: "2026-12-30T10:02:00Z", Status: "succeeded", FinishedAt: "2026-12-30T10:03:00Z",
		AutomaticContinuation: true,
		ContinuedFromRun:      authorRun.ID,
		Input:                 execution.RunInput{ArtifactRefs: []conversation.ArtifactRef{reportRef}},
		Delivery:              &conversation.Delivery{MessageIDs: []string{}, ArtifactRefs: []conversation.ArtifactRef{}},
	}
	writeProgress(t, db, func(tx *store.Tx) error {
		if err := saveReply(tx, authorRun); err != nil {
			return err
		}
		if err := tx.SaveSource(conversation.Source{
			ID: "src-1", Kind: "pdf", WorkspaceID: authorRun.WorkspaceID, ThreadID: authorRun.ThreadID, RunID: authorRun.ID, Content: "verified evidence",
		}); err != nil {
			return err
		}
		if err := tx.SaveArtifact(conversation.Artifact{
			ID: reportRef.ID, Version: reportRef.Version, Revision: 1, Type: "research_report",
			RunID: authorRun.ID, ThreadID: thread.ID, Title: "Audit Report", Body: "full body",
			Findings: []conversation.Finding{{Title: "Latency dropped 40%", Status: "supported", SourceIDs: []string{"src-1"}}},
		}); err != nil {
			return err
		}
		if err := tx.InsertRun(reviewRun, reviewRun.ID, reviewRun.ID); err != nil {
			return err
		}
		return tx.SaveStep(execution.Step{
			ID: "review-step", RunID: reviewRun.ID, AgentID: "reviewer", Role: "reviewer",
			FromAgentID: "owner", FromStepID: "coord-step",
			AttemptCount: 1, Status: "succeeded", ReadOnly: true, ReviewVerdict: "approved",
			ReviewEvidence: &execution.ReviewEvidence{
				AttemptID: "review-step", AttemptNumber: 1, Summary: "Report claims match verified evidence.",
			},
		})
	})

	p := readProgress(t, service, view.Task.ID)
	if p.Phase != "review" {
		t.Fatalf("phase = %q, want review (progress=%+v)", p.Phase, p)
	}
	if p.Outcome != "Latency dropped 40%" {
		t.Fatalf("outcome = %q, want %q", p.Outcome, "Latency dropped 40%")
	}
	found := false
	for _, res := range p.Results {
		if res.ArtifactID == reportRef.ID && res.Version == reportRef.Version {
			found = true
			if res.Status != "delivered" {
				t.Fatalf("reviewed report status = %q, want delivered", res.Status)
			}
		}
	}
	if !found {
		t.Fatalf("reviewed report missing from results: %+v", p.Results)
	}
}
