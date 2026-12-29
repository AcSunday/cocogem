package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

type reportFixture struct {
	engine  *Engine
	run     domexec.Run
	report  domconv.Artifact
	sources []domconv.Source
}

func newReportFixture(t *testing.T, configure ...func(*domconv.Artifact)) reportFixture {
	t.Helper()
	f := reportFixture{engine: &Engine{Store: openDeliveryStore(t), AllowedModels: []string{"test"}}}
	ws := domws.Workspace{ID: "ws", Name: "Research", Revision: 1, CreatedAt: domid.Now()}
	task := domtask.Task{ID: "task", RootTaskID: "task", WorkspaceID: ws.ID, ThreadID: "thread", CurrentRevision: 1,
		OwnerMemberID: "coordinator", Title: "Compare the two sources", BudgetAccountID: "budget", CollaborationScopeID: "scope", Status: "active", CreatedAt: domid.Now(), UpdatedAt: domid.Now()}
	var agents []domws.Agent
	for _, name := range []string{"coordinator", "author", "reviewer", "critic"} {
		agents = append(agents, domws.Agent{ID: name, WorkspaceID: ws.ID, DisplayName: name, Handle: name, Model: "test", Revision: 1})
	}
	origin := domexec.Run{ID: "origin", Workspace: ws, WorkspaceID: ws.ID, ThreadID: task.ThreadID, TaskID: task.ID, TaskRevision: 1, Agents: agents,
		CreatedAt: "2026-01-01T00:00:00Z", Status: "running", EffectiveExecutionMode: "workspace_autonomous", PermissionEpoch: 1, Input: domexec.RunInput{Message: task.Title, Targets: []string{"author"}, SourceIDs: []string{"first", "second"}, ResearchScope: "given_sources"}}
	f.report = domconv.Artifact{ThreadID: origin.ThreadID, RunID: origin.ID, StepID: "draft",
		Type: "research_report", Title: "Two sources", Body: strings.Repeat("A finding 据原文记载. ", 21), Feedback: "unreviewed", CreatedAt: domid.Now(),
		SourceIDs: []string{"first", "second"}, Findings: []domconv.Finding{{Title: "Supported", Detail: "Both sources agree", Status: "supported", SourceIDs: []string{"first", "second"}}}}
	for _, apply := range configure {
		apply(&f.report)
	}
	f.run = origin
	author := domexec.Step{ID: "draft", RunID: origin.ID, AgentID: "author", AgentName: "author", Role: "responder", Instruction: task.Title, Status: "pending"}
	collaborationWrite(t, f.engine.Store, func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		for _, a := range agents {
			if err := tx.SaveAgent(a); err != nil {
				return err
			}
		}
		if err := tx.SaveThread(domconv.Thread{ID: task.ThreadID, WorkspaceID: ws.ID, TaskID: task.ID, Revision: 1, UpdatedAt: domid.Now()}); err != nil {
			return err
		}
		if err := tx.InsertTask(task); err != nil {
			return err
		}
		if err := tx.InsertTaskRevision(automationRevision(task)); err != nil {
			return err
		}
		if err := tx.InsertBudgetAccount(domtask.BudgetAccount{ID: task.BudgetAccountID, RootTaskID: task.ID, Revision: 1, Policy: domtask.DefaultBudgetPolicy(), UpdatedAt: domid.Now()}); err != nil {
			return err
		}
		if err := tx.InsertRun(origin, origin.ID, origin.ID); err != nil {
			return err
		}
		if err := tx.SaveStep(author); err != nil {
			return err
		}
		for _, id := range f.report.SourceIDs {
			content := strings.Repeat("原始证据 "+id+"\n", 22)
			source := domconv.Source{ID: id, WorkspaceID: ws.ID, ThreadID: origin.ThreadID, RunID: origin.ID, CaptureStepID: f.report.StepID, Kind: "web", Title: id, URL: "https://example.org/" + id, Content: content, ContentDigest: contentDigest(content), CapturedAt: domid.Now()}
			if err := tx.SaveSource(source); err != nil {
				return err
			}
			f.sources = append(f.sources, source)
		}
		return nil
	})
	f.execute(t, author, func(ctx context.Context, req contract.Request, execute contract.Execute, observe contract.Observe) error {
		var canReport bool
		for _, tool := range req.Tools {
			if tool.Name == "publish_artifact" {
				types := tool.Schema["properties"].(map[string]any)["type"].(map[string]any)["enum"].([]string)
				canReport = slices.Contains(types, "research_report") && slices.Contains(types, "note")
			}
		}
		if !canReport {
			return errors.New("host hid the supported research_report type from the author")
		}
		if strings.Contains(req.StepTail, "For a research report review") {
			return fmt.Errorf("an author got reviewer instructions")
		}
		_, err := execute(ctx, "publish_artifact", collaborationJSON(t, map[string]any{
			"type": f.report.Type, "title": f.report.Title, "body": f.report.Body, "source_ids": f.report.SourceIDs, "findings": f.report.Findings,
		}))
		if err != nil {
			return err
		}
		return observe("text", map[string]any{"text": "Report ready"})
	})
	f.finish(t)
	if len(f.run.Delivery.ArtifactRefs) != 1 {
		t.Fatal("expected one report")
	}
	ref := f.run.Delivery.ArtifactRefs[0]
	if err := f.engine.Store.Read(t.Context(), func(tx *store.Tx) error {
		var err error
		f.report, err = tx.Artifact(ref.ID, ref.Version)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f reportFixture) execute(t *testing.T, step domexec.Step, runner nativeRunnerFunc) {
	t.Helper()
	f.engine.Runners = map[string]contract.Runner{"": runner}
	all := deliveryMessages(t, f.engine.Store, f.run)
	got := f.engine.executeStep(t.Context(), f.run, step, nil, all, f.sources)
	if got.Status != "succeeded" {
		t.Fatalf("step %s failed: %s %s", step.Role, got.Status, got.Error)
	}
}

func (f *reportFixture) finish(t *testing.T) {
	t.Helper()
	collaborationWrite(t, f.engine.Store, func(tx *store.Tx) error {
		var err error
		f.run.Delivery, err = buildDelivery(tx, f.run)
		if err != nil {
			return err
		}
		f.run.Status = "succeeded"
		return tx.SaveRun(f.run)
	})
}

// Request a review through the same handoff tool as a normal continuation.
// Dispatch, publication, paging, verdict and settlement are real host paths;
// only the model and original source captures are local test fixtures.
func (f *reportFixture) nextReview(t *testing.T, member int) domexec.Step {
	t.Helper()
	f.run = domexec.Run{ID: domid.NewID(), Workspace: f.run.Workspace, WorkspaceID: f.run.WorkspaceID, ThreadID: f.run.ThreadID, TaskID: f.run.TaskID, TaskRevision: 1, Agents: f.run.Agents,
		CreatedAt: domid.Now(), Status: "running", EffectiveExecutionMode: "workspace_autonomous", PermissionEpoch: 1, Input: domexec.RunInput{Message: "Review the report", Targets: []string{"coordinator"}, ResearchScope: "given_sources",
			ArtifactRefs: []domconv.ArtifactRef{{ID: f.report.ID, Version: f.report.Version}}, SourceIDs: f.report.SourceIDs}}
	root := domexec.Step{ID: domid.NewID(), RunID: f.run.ID, AgentID: "coordinator", AgentName: "coordinator", Role: "responder", Status: "pending", Instruction: f.run.Input.Message}
	collaborationWrite(t, f.engine.Store, func(tx *store.Tx) error {
		if err := tx.InsertRun(f.run, f.run.ID, f.run.ID); err != nil {
			return err
		}
		return tx.SaveStep(root)
	})
	f.execute(t, root, func(ctx context.Context, req contract.Request, execute contract.Execute, observe contract.Observe) error {
		var canReport bool
		for _, tool := range req.Tools {
			if tool.Name == "publish_artifact" {
				types := tool.Schema["properties"].(map[string]any)["type"].(map[string]any)["enum"].([]string)
				canReport = slices.Contains(types, "research_report") && slices.Contains(types, "note")
			}
		}
		if !canReport {
			return errors.New("host hid the supported research_report type from the author")
		}
		if strings.Contains(req.StepTail, "For a research report review") {
			return fmt.Errorf("routing step got reviewer instructions")
		}
		target := f.run.Agents[member].ID
		if member == 1 {
			target = "reviewer"
		}
		_, err := execute(ctx, "handoff_task", collaborationJSON(t, handoffInput{Mode: "relay", RequestID: "verify", Role: "reviewer", TargetAgentID: target, Task: "Read the report and check all sources", ContextRefs: []string{fmt.Sprintf("%s@%d", f.report.ID, f.report.Version)}}))
		return err
	})
	for _, step := range deliverySteps(t, f.engine.Store, f.run.ID) {
		if step.Role == "reviewer" {
			// Simulate a stale routing record naming the author as the reviewer.
			if member == 1 {
				step.AgentID, step.AgentName = "author", "author"
				collaborationWrite(t, f.engine.Store, func(tx *store.Tx) error { return tx.SaveStep(step) })
			}
			return step
		}
	}
	t.Fatal("missing independent handoff")
	return domexec.Step{}
}

func (f reportFixture) readPages(t *testing.T, execute contract.Execute, id string, partial bool) {
	t.Helper()
	tool := "read_source"
	args := map[string]any{"source_id": id, "max_bytes": 137}
	if id == "report" || id == "body" {
		tool = "read_context"
		args = map[string]any{"kind": "artifact", "id": f.report.ID, "version": f.report.Version, "field": "artifact_json", "max_bytes": 137}
		if id == "body" {
			args["field"] = "body"
		}
	}
	for i := 0; i < 30; i++ {
		wire, err := execute(t.Context(), tool, collaborationJSON(t, args))
		if err != nil {
			t.Fatal(err)
		}
		var page struct {
			Next string `json:"next_cursor"`
		}
		if err := json.Unmarshal([]byte(wire), &page); err != nil {
			t.Fatal(err)
		}
		if i == 0 && page.Next == "" {
			t.Fatal("expected a paged response")
		}
		if partial || page.Next == "" {
			return
		}
		args["cursor"] = page.Next
	}
	t.Fatal("page cursor did not terminate")
}

func (f reportFixture) verify(t *testing.T, want bool) {
	t.Helper()
	collaborationWrite(t, f.engine.Store, func(tx *store.Tx) error {
		ref, ok, err := verifiedReport(tx, f.run)
		if err != nil {
			return err
		}
		if ok != want || ok && (ref.ID != f.report.ID || ref.Version != f.report.Version) || !ok && ref.ID != "" {
			facts, _ := tx.Outcomes(f.run.ID)
			t.Fatalf("verifiedReport returned %v %v, want %v, facts=%+v", ref, ok, want, facts)
		}
		return nil
	})
}

func TestVerifiedReportRequiresCompleteHostReadsInOneReview(t *testing.T) {
	for _, tc := range []struct {
		name     string
		ids      []string
		partial  string
		reviewer int
		want     bool
	}{
		{"all pages and different author", []string{"report", "first", "second"}, "", 2, true},
		{"untrusted assertion", nil, "", 2, false},
		{"only body", []string{"body", "first", "second"}, "", 2, false},
		{"partial report", []string{"report", "first", "second"}, "report", 2, false},
		{"missing source", []string{"report", "first"}, "", 2, false},
		{"partial source", []string{"report", "first", "second"}, "second", 2, false},
		{"author via coordinator", []string{"report", "first", "second"}, "", 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newReportFixture(t)
			step := f.nextReview(t, tc.reviewer)
			f.execute(t, step, func(ctx context.Context, req contract.Request, execute contract.Execute, observe contract.Observe) error {
				if !strings.Contains(req.StepTail, "For a research report review") {
					return fmt.Errorf("missing reviewer instructions")
				}
				for _, id := range tc.ids {
					f.readPages(t, execute, id, tc.partial == id)
				}
				_, err := execute(ctx, "submit_review_verdict", collaborationJSON(t, verdictInput{Risk: verifiedRisk("internal_report"), Verdict: "approved", Summary: "I read and verified both references."}))
				if err != nil {
					return err
				}
				return observe("text", map[string]any{"text": "Review completed"})
			})
			f.finish(t)
			f.verify(t, tc.want)
		})
	}
}

func (f *reportFixture) review(t *testing.T, member int, verdict string, after func(contract.Observe) error) {
	t.Helper()
	step := f.nextReview(t, member)
	f.execute(t, step, func(ctx context.Context, req contract.Request, execute contract.Execute, observe contract.Observe) error {
		for _, id := range []string{"report", "first", "second"} {
			f.readPages(t, execute, id, false)
		}
		in := verdictInput{Risk: verifiedRisk("internal_report"), Verdict: verdict, Summary: "Checked both sources"}
		if verdict == "changes_requested" {
			in.BlockingIssues = []blockingIssue{{Category: "missing_requirement", Location: "Scope", Evidence: "The comparison omits the baseline"}}
		}
		if verdict != "" {
			if _, err := execute(ctx, "submit_review_verdict", collaborationJSON(t, in)); err != nil {
				return err
			}
		}
		if after != nil {
			if err := after(observe); err != nil {
				return err
			}
		}
		return observe("text", map[string]any{"text": "Review completed"})
	})
	f.finish(t)
}

func verifiedReportFixture(t *testing.T) (*Engine, domexec.Run, domconv.Artifact) {
	t.Helper()
	f := newReportFixture(t)
	f.review(t, 2, "approved", nil)
	f.verify(t, true)
	return f.engine, f.run, f.report
}

func TestReportRecheckPreservesReviewersAndRequiresANewerDraft(t *testing.T) {
	review := domexec.Step{ID: "dissent", AgentID: "critic", FromAgentID: "author", Status: "succeeded", ReviewEvidence: &domexec.ReviewEvidence{}}
	author := domexec.Step{ID: "revision", AgentID: "author"}
	later := review
	later.ID, later.AgentID = "later", "second-critic"
	steps := []domexec.Step{review, author, later}
	if !revisedAfterReviews(steps[:2], []domexec.Step{review}, author.ID, author.AgentID) {
		t.Fatal("a revised report can return to the original reviewer")
	}
	for _, required := range [][]domexec.Step{{review, later}, nil, {{ID: "unknown", AgentID: "critic"}}, {{ID: "dissent", AgentID: "author", FromAgentID: "author", Status: "succeeded", ReviewEvidence: &domexec.ReviewEvidence{}}}} {
		if revisedAfterReviews(steps, required, author.ID, author.AgentID) {
			t.Fatal("a later, missing or self-authored verdict was bypassed")
		}
	}
}

func TestEvidenceBackedInconclusiveReport(t *testing.T) {
	for _, tc := range []struct {
		status        string
		uncited, want bool
	}{
		{"insufficient_evidence", false, true},
		{"insufficient_evidence", true, false},
		{"disputed", false, false},
	} {
		t.Run(fmt.Sprintf("%s/uncited=%t", tc.status, tc.uncited), func(t *testing.T) {
			f := newReportFixture(t, func(a *domconv.Artifact) {
				a.Findings[0].Detail = "The two cohorts are different. A causal effect cannot be inferred."
				a.Findings[0].Status = tc.status
				if tc.uncited {
					a.Findings[0].SourceIDs = nil
				}
			})
			f.review(t, 2, "approved", nil)
			f.verify(t, tc.want)
		})
	}
}

func TestVerifiedReportRequiresAllReviewersAcrossRuns(t *testing.T) {
	f := newReportFixture(t)
	f.verify(t, false)
	f.review(t, 2, "changes_requested", nil)
	f.review(t, 3, "approved", nil)
	f.verify(t, false)
	f.review(t, 2, "approved", nil)
	f.verify(t, true)
	f.review(t, 3, "", nil)
	f.verify(t, false)
}

func TestVerifiedReportReadsMustPrecedeVerdict(t *testing.T) {
	f := newReportFixture(t)
	step := f.nextReview(t, 2)
	f.execute(t, step, func(ctx context.Context, req contract.Request, execute contract.Execute, observe contract.Observe) error {
		approval := collaborationJSON(t, verdictInput{Risk: verifiedRisk("internal_report"), Verdict: "approved", Summary: "The report is correct"})
		if _, err := execute(ctx, "submit_review_verdict", approval); err != nil {
			return err
		}
		for _, id := range []string{"report", "first", "second"} {
			f.readPages(t, execute, id, false)
		}
		if _, err := execute(ctx, "submit_review_verdict", approval); err != nil {
			return err
		}
		return observe("text", map[string]any{"text": "Still approved"})
	})
	f.finish(t)
	f.verify(t, false)
}

func TestVerifiedReportNativeEffectsAfterApprovalAreNotSafe(t *testing.T) {
	for _, kind := range []string{"native_action", "tool_started", "tool_finished"} {
		t.Run(kind, func(t *testing.T) {
			f := newReportFixture(t)
			f.review(t, 2, "approved", func(observe contract.Observe) error {
				return observe(kind, map[string]any{"origin": "native", "name": "Edit", "status": "ok", "tool_call_id": "native-call"})
			})
			f.verify(t, false)
		})
	}
}

func TestVerifiedReportRevalidatesDeliveryAndTask(t *testing.T) {
	engine, run, report := verifiedReportFixture(t)
	reviewer := deliverySteps(t, engine.Store, run.ID)[1]
	for _, tc := range []struct {
		name   string
		change func(*store.Tx, domexec.Run, domconv.Artifact) error
	}{
		{"newer unpublished delivery", func(tx *store.Tx, r domexec.Run, a domconv.Artifact) error {
			a.Version++
			a.RunID = r.ID
			return tx.SaveArtifact(a)
		}},
		{"report feedback", func(tx *store.Tx, r domexec.Run, a domconv.Artifact) error {
			a.Revision++
			a.Feedback = "rejected"
			return tx.SaveArtifact(a)
		}},
		{"earlier revision", func(tx *store.Tx, r domexec.Run, a domconv.Artifact) error {
			task, err := tx.Task(r.TaskID)
			if err != nil {
				return err
			}
			task.CurrentRevision++
			return tx.SaveTask(task, 1)
		}},
		{"unsuccessful review", func(tx *store.Tx, r domexec.Run, a domconv.Artifact) error {
			step := reviewer
			step.Status = "failed"
			return tx.SaveStep(step)
		}},
		{"superseded attempt", func(tx *store.Tx, r domexec.Run, a domconv.Artifact) error {
			step := reviewer
			step.AttemptCount++
			return tx.SaveStep(step)
		}},
		{"external effect", func(tx *store.Tx, r domexec.Run, a domconv.Artifact) error {
			return tx.SaveEffect(domtask.EffectRecord{ID: "effect", TaskID: r.TaskID, IdempotencyKey: "sent", Status: "succeeded"})
		}},
		{"captured diff", func(tx *store.Tx, r domexec.Run, a domconv.Artifact) error {
			return tx.SaveSource(domconv.Source{ID: "code", Kind: "diff", WorkspaceID: r.WorkspaceID, ThreadID: r.ThreadID, RunID: r.ID})
		}},
		{"new pending turn", func(tx *store.Tx, r domexec.Run, a domconv.Artifact) error {
			r.ID = "later"
			r.Status = "queued"
			r.CreatedAt = domid.Now()
			return tx.InsertRun(r, r.ID, r.ID)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rollback := errors.New("rollback fixture mutation")
			err := engine.Store.Write(t.Context(), func(tx *store.Tx) error {
				if err := tc.change(tx, run, report); err != nil {
					return err
				}
				if ref, ok, err := verifiedReport(tx, run); err != nil || ok || ref.ID != "" {
					t.Errorf("accepted changed evidence: %v %v %v", ref, ok, err)
				}
				return rollback
			})
			if !errors.Is(err, rollback) {
				t.Fatal(err)
			}
		})
	}
}

func TestVerifiedReportRequiresTheActualDelivery(t *testing.T) {
	f := newReportFixture(t)
	f.report.ID = "another-report"
	collaborationWrite(t, f.engine.Store, func(tx *store.Tx) error { return tx.SaveArtifact(f.report) })
	f.review(t, 2, "approved", nil)
	f.verify(t, false)
}

func TestVerifiedReportOnlyAcceptsInternalFollowup(t *testing.T) {
	for name, change := range map[string]func(*domexec.Run){
		"wrong version":   func(r *domexec.Run) { r.Input.ArtifactRefs[0].Version++ },
		"manual delivery": func(r *domexec.Run) { r.StructuredDelivery = &domexec.StructuredDelivery{} },
		"write branch":    func(r *domexec.Run) { r.WriteBranch = true },
		"code candidate":  func(r *domexec.Run) { r.ExecutionRef = "candidate" },
		"full access":     func(r *domexec.Run) { r.EffectiveExecutionMode = "full_access" },
	} {
		t.Run(name, func(t *testing.T) {
			f := newReportFixture(t)
			f.review(t, 2, "approved", func(contract.Observe) error { change(&f.run); return nil })
			f.verify(t, false)
		})
	}
}

func TestReportReviewRequiresCompleteOriginalSources(t *testing.T) {
	f := newReportFixture(t)
	for name, change := range map[string]func(*domconv.Source, *domconv.Artifact){
		"lead":                  func(s *domconv.Source, _ *domconv.Artifact) { s.Kind = "web_search" },
		"processed observation": func(s *domconv.Source, _ *domconv.Artifact) { s.Kind = "native_web" },
		"truncated":             func(s *domconv.Source, _ *domconv.Artifact) { s.Truncated = true },
		"changed digest":        func(s *domconv.Source, _ *domconv.Artifact) { s.ContentDigest = "stale" },
		"parse failure":         func(s *domconv.Source, _ *domconv.Artifact) { s.ParseError = "invalid" },
		"disputed":              func(_ *domconv.Source, a *domconv.Artifact) { a.Findings[0].Status = "disputed" },
		"unrelated finding":     func(_ *domconv.Source, a *domconv.Artifact) { a.Findings[0].SourceIDs = []string{"unavailable"} },
		"file delivery": func(_ *domconv.Source, a *domconv.Artifact) {
			a.Files = []domconv.ArtifactFile{{SourceID: a.SourceIDs[0]}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			collaborationWrite(t, f.engine.Store, func(tx *store.Tx) error {
				src, artifact := f.sources[0], f.report
				src.ID, artifact.ID = domid.NewID(), domid.NewID()
				artifact.SourceIDs = []string{src.ID}
				artifact.Findings = []domconv.Finding{{Title: "Summary", Detail: "Checked", Status: "supported", SourceIDs: artifact.SourceIDs}}
				change(&src, &artifact)
				if err := tx.SaveSource(src); err != nil {
					return err
				}
				if err := tx.SaveArtifact(artifact); err != nil {
					return err
				}
				subject, err := reviewedReportSubject(tx, f.run, domconv.ArtifactRef{ID: artifact.ID, Version: artifact.Version})
				if subject.author != "" {
					t.Fatalf("unreliable evidence accepted: %+v", subject)
				}
				return err
			})
		})
	}
}

func TestReportPagesCannotBridgeGapsOrAttempts(t *testing.T) {
	x := stepRuntime{step: domexec.Step{Role: "reviewer"}, run: domexec.Run{TaskID: "task", TaskRevision: 1}, attempt: domexec.Attempt{ID: "first"}}
	read := func(offset int, text string) {
		x.observeReportPage(x.attempt.ID, "read_source", string(collaborationJSON(t, map[string]any{"source_id": "test", "id": "test", "content": text, "total_bytes": 6, "offset": offset, "has_more": offset+len(text) < 6})))
	}
	read(0, "ab")
	read(4, "ef")
	if len(x.completedReportReads("first")) > 0 {
		t.Fatal("counted a missing middle page")
	}
	x.attempt.ID = "second"
	read(2, "cd")
	read(4, "ef")
	if len(x.completedReportReads("second")) > 0 {
		t.Fatal("first page carried over between attempts")
	}
	x.reportVerdicts++
	read(0, "abcdef")
	x.reportVerdicts--
	if len(x.completedReportReads("second")) != 0 {
		t.Fatal("concurrent approval counted an unfinished read")
	}
	read(0, "abcdef")
	if got := x.completedReportReads("second")["source:test"]; got != contentDigest("abcdef") {
		t.Fatalf("fresh reads were not counted, got %q", got)
	}
}

func TestReportToolScopeExcludesUnobservableAndMutatingCalls(t *testing.T) {
	for _, name := range []string{"read_file", "read_context", "list_sources", "fetch_url", "handoff_task", "submit_review_verdict", "publish_artifact"} {
		if !reportHostAction(name, nil) {
			t.Errorf("unexpected restriction on %s", name)
		}
	}
	for _, name := range []string{"write_file", "patch_file", "run_test", "run_command", "external_publish", "preview_page", "publish_file", "unclassified"} {
		if reportHostAction(name, json.RawMessage(`{"mode":"command"}`)) {
			t.Errorf("accepted %s", name)
		}
	}
	x := stepRuntime{agent: domws.Agent{Executor: "codex"}}
	req := contract.Request{ExecutionMode: "workspace_autonomous"}
	if x.reportReadOnly(req) {
		t.Fatal("native dispatch without host authority")
	}
	x.bindNativeAuthorizer(&req)
	if !x.reportReadOnly(req) {
		t.Fatal("audited native reader excluded")
	}
	req.TrustedExecution = true
	if x.reportReadOnly(req) {
		t.Fatal("trusted execution accepted")
	}
}
