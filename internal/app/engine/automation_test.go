package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	"github.com/AcSunday/cocogem/internal/codehost"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	toolexec "github.com/AcSunday/cocogem/internal/tool/exec"
)

func automationRevision(t domtask.Task) domtask.TaskRevision {
	return domtask.TaskRevision{TaskID: t.ID, Revision: t.CurrentRevision, Goal: t.Title, Digest: "revision", CreatedAt: domid.Now(),
		AllowedActions: tasksvc.TaskActions("workspace_autonomous", domexec.RunInput{}),
		Acceptance:     []domtask.AcceptanceCriterion{{CriterionID: "outcome", Statement: t.Title, Kind: "outcome", Required: true, EvaluationPolicy: "all_required", EvidenceRequirements: []string{"exact_candidate", "current_inputs"}}},
	}
}

func setAutomation(t *testing.T, e *Engine, p *domws.DeliveryAutomationPolicy) {
	t.Helper()
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	collaborationWrite(t, e.Store, func(tx *store.Tx) error {
		settings, err := tx.Settings()
		if err != nil {
			return err
		}
		settings.DeliveryAutomation = p
		settings.Revision++
		return tx.SaveSettings(settings)
	})
}

func autoPRFixture(t *testing.T, mutate func(*domws.RepositoryGrant, *domexec.Run)) (*Engine, domexec.Run, *stubPRProvider) {
	t.Helper()
	return engineeringFixture(t, mutate, true)
}

func engineeringFixture(t *testing.T, mutate func(*domws.RepositoryGrant, *domexec.Run), reviewed bool) (*Engine, domexec.Run, *stubPRProvider) {
	t.Helper()
	return reviewFixture(t, mutate, reviewed, false, "")
}

func reviewFixture(t *testing.T, mutate func(*domws.RepositoryGrant, *domexec.Run), reviewed, broad bool, message string) (*Engine, domexec.Run, *stubPRProvider) {
	t.Helper()
	ctx := t.Context()
	e, run, p, _ := nestedDeliveryFixture(t, true)
	if message != "" {
		run.Input.Message = message
	}
	e.AllowedModels = []string{"test"}
	e.AllowedRoots = []string{run.Workspace.Root}
	p.autoReady = true
	contents, category := "Current information.\n", domtask.ScopeVerified
	if broad {
		contents = "A new section about the service.\n\nThis describes a different policy.\n"
	}
	if err := os.WriteFile(filepath.Join(run.ExecutionRoot, "README.md"), []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	run.StructuredDelivery = &domexec.StructuredDelivery{Risk: verifiedRisk("change"), AssessedTree: e.prCandidateVersion(ctx, run).treeOID, SubmittedBy: "dev", StepID: "run-dev", CommitSubject: "docs(app): correct the introduction", SummaryBullets: []string{"Correct a spelling error."}}
	collaborationWrite(t, e.Store, func(tx *store.Tx) error { return tx.SaveRun(run) })
	if reviewed {
		review := startPRReview(t, e, run, "qa")
		capturePRTest(t, review, "go test -count=1 -v ./...", 0)
		finishPRReview(t, review, "approved", "Checked the rendered introduction and ran the project tests.", verifiedRisk("change"))
	} else {
		collaborationWrite(t, e.Store, func(tx *store.Tx) error {
			return tx.SaveStep(domexec.Step{ID: "run-dev", RunID: run.ID, AgentID: "dev", Role: "engineer", Status: "succeeded"})
		})
	}
	e.finalizePRDelivery(ctx, run)
	pr := readTaskPR(t, e, run)
	if pr == nil || pr.Assessment == nil || pr.Assessment.Category != category || pr.Verification == nil || pr.Verification.IndependentTestsPassed != reviewed {
		t.Fatalf("not classified or verified: %+v", pr)
	}
	grant := domws.RepositoryGrant{RepoURL: pr.RepoURL, BaseBranch: pr.BaseBranch, WorkflowDigest: pr.Assessment.WorkflowDigest,
		AutoPush: true, AutoAccept: true, AutoMerge: true, EffectsConfirmed: true, Categories: []string{domtask.ScopeVerified}}
	if broad {
		grant.Categories = []string{domtask.ScopeDocumentation}
	}
	run.Status = "succeeded"
	run.FinishedAt = domid.Now()
	run.Delivery = &domconv.Delivery{MessageIDs: []string{"delivery"}}
	if mutate != nil {
		mutate(&grant, &run)
	}
	setAutomation(t, e, &domws.DeliveryAutomationPolicy{Repositories: []domws.RepositoryGrant{grant}})
	collaborationWrite(t, e.Store, func(tx *store.Tx) error {
		if err := tx.SaveMessage(domconv.Message{ID: "delivery", ThreadID: run.ThreadID, RunID: run.ID, StepID: "run-dev", Role: "assistant", Content: "Corrected the introduction", Status: "completed", CreatedAt: domid.Now()}); err != nil {
			return err
		}
		return e.saveSettledRun(tx, run)
	})
	if err := e.Executions.Finish(ctx, run.ExecutionRef); err != nil {
		t.Fatal(err)
	}
	return e, run, p
}

type deliveryRead struct {
	t       domtask.Task
	records []domtask.CompletionRecord
	cards   []domconv.Notification
	due     []domtask.Task
}

func readDelivery(t *testing.T, e *Engine, r domexec.Run) deliveryRead {
	t.Helper()
	var read deliveryRead
	if err := e.Store.Read(t.Context(), func(tx *store.Tx) error {
		var err error
		if read.t, err = tx.Task(r.TaskID); err != nil {
			return err
		}
		if read.records, err = tx.Completions(r.TaskID); err != nil {
			return err
		}
		if read.cards, _, err = tx.ListNotifications(10); err != nil {
			return err
		}
		read.due, err = tx.DueDeliveries(domid.Now())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return read
}

func advanceAll(t *testing.T, e *Engine) {
	t.Helper()
	if err := e.processDeliveries(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestAutomaticDeliveryProtectedPR(t *testing.T) {
	e, run, p := autoPRFixture(t, nil)
	first := readDelivery(t, e, run)
	if len(first.due) != 1 || len(first.cards) != 0 {
		t.Fatalf("want quiet scheduled delivery, got status=%s due=%d cards=%d %+v, pr=%+v draft=%+v", first.t.Status, len(first.due), len(first.cards), first.t.Automation, first.t.PR, first.t.PR.Draft)
	}
	advanceAll(t, e)
	advanceAll(t, e)
	last := readDelivery(t, e, run)
	if len(last.records) != 1 || last.t.Status != "completed" || last.t.PR.Status != domtask.PRStatusMerged || !last.t.PR.WorktreeCleaned || len(last.due) != 0 {
		t.Fatalf("status=%s, auto=%+v PR=%+v records=%+v", last.t.Status, last.t.Automation, last.t.PR, last.records)
	}
	if len(p.createCalls) != 1 || p.createCalls[0].Draft || len(p.mergeCalls) != 1 || !p.mergeCalls[0].Automatic || p.mergeCalls[0].ExpectedHeadSHA != first.t.PR.HeadCommitSHA || p.mergeCalls[0].ExpectedBaseSHA != first.t.PR.BaseSHA {
		t.Fatal("wrong remote effects")
	}
	if len(last.cards) != 1 || !strings.Contains(last.cards[0].Title, "合并") || last.cards[0].Target == nil || last.cards[0].Target.PRNumber != 42 {
		t.Fatalf("notifications %+v", last.cards)
	}
	rec := last.records[0]
	if rec.EvidenceProducer != "host_observed" || !rec.AutoDelivery.Automatic || rec.AutoDelivery.Pending || !rec.AutoDelivery.PRMerged || rec.SubjectDigest == "" {
		t.Fatalf("incomplete record: %+v", rec)
	}
	if _, err := os.Stat(run.ExecutionRoot); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("clean candidate not reclaimed")
	}
}

func TestAutomaticReportDelivery(t *testing.T) {
	e, r, a := verifiedReportFixture(t)
	setAutomation(t, e, &domws.DeliveryAutomationPolicy{AcceptReports: true})
	settleReportFixture(t, e, r)
	read := readDelivery(t, e, r)
	if len(read.cards) != 0 || len(read.due) != 1 {
		t.Fatalf("blocked: %+v %s", read.t.Automation, read.t.Status)
	}
	advanceAll(t, e)
	read = readDelivery(t, e, r)
	if read.t.Status != "completed" || len(read.records) != 1 || len(read.cards) != 1 || len(read.records[0].CandidateRefs) != 1 || read.cards[0].Target == nil || read.cards[0].Target.Artifact == nil || read.cards[0].Target.Artifact.ID != a.ID || read.cards[0].Target.Artifact.Version != a.Version {
		t.Fatalf("report: %s auto=%+v records=%+v cards=%+v", read.t.Status, read.t.Automation, read.records, read.cards)
	}
}

func settleReportFixture(t *testing.T, e *Engine, r domexec.Run) {
	t.Helper()
	collaborationWrite(t, e.Store, func(tx *store.Tx) error {
		v, err := tx.Task(r.TaskID)
		if err != nil {
			return err
		}
		v.Status, v.CurrentRunID = "active", r.ID
		if err := tx.SaveTask(v, v.CurrentRevision); err != nil {
			return err
		}
		if err := tx.TaskRunFinished(r); err != nil {
			return err
		}
		_, err = e.scheduleDelivery(tx, r)
		return err
	})
}

func TestAutomaticReportRoutesExactlyOneReadOnlyCheck(t *testing.T) {
	f := newReportFixture(t)
	setAutomation(t, f.engine, &domws.DeliveryAutomationPolicy{AcceptReports: true})
	settleReportFixture(t, f.engine, f.run)
	advanceAll(t, f.engine)
	advanceAll(t, f.engine)
	read := readDelivery(t, f.engine, f.run)
	if read.t.Automation == nil || read.t.Automation.Phase != domtask.AutomationReview || len(read.cards) > 0 || len(read.due) > 0 {
		t.Fatalf("report review not queued: %+v", read.t.Automation)
	}
	if err := f.engine.Store.Read(t.Context(), func(tx *store.Tx) error {
		runs, err := tx.TaskRuns(f.run.TaskID)
		if err != nil {
			return err
		}
		if len(runs) != 2 {
			t.Fatalf("unexpected runs: %d", len(runs))
		}
		r := runs[1]
		steps, err := tx.Steps(r.ID)
		if err != nil {
			return err
		}
		if len(steps) != 1 || !steps[0].ReadOnly || !r.AutomaticContinuation || r.Status != "queued" || !r.BudgetReserved || r.WriteBranch || r.ExecutionRef != "" ||
			!slices.Equal(r.Input.SourceIDs, f.report.SourceIDs) || len(r.Input.ArtifactRefs) != 1 || r.Input.ArtifactRefs[0].ID != f.report.ID || r.Input.ArtifactRefs[0].Version != f.report.Version {
			t.Fatalf("incorrect continuation %+v", steps)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func verifiedRisk(kind string) *domexec.DeliveryRisk {
	return &domexec.DeliveryRisk{Level: "low", Boundary: "none", Limit: "policy", Impact: "Only the internal display changes", Compatibility: "Compatible with the previous format", Rollback: "Revert the candidate without changing data", Verification: kind, Criteria: []string{"outcome"}}
}

func TestSemanticRiskIsNotAnAuthorization(t *testing.T) {
	rev := automationRevision(domtask.Task{})
	rev.Acceptance = append(rev.Acceptance, domtask.AcceptanceCriterion{Required: true, CriterionID: "cross-check"})
	d := deliveryDecision{}
	risk := verifiedRisk("change")
	if d.assessRisk(risk, rev, "change") != "criteria" {
		t.Fatal("missing custom criterion ignored")
	}
	risk.Criteria = append(risk.Criteria, "cross-check")
	if d.assessRisk(risk, rev, "change") != "" || d.allowed() {
		t.Fatal("coverage must not create authority")
	}
	for _, boundary := range []string{"funds", "persistent_data", "authority", "external_contract", "irreversible"} {
		risk.Boundary = boundary
		if d.assessRisk(risk, rev, "change") != "risk_"+boundary {
			t.Fatal(boundary)
		}
	}
}

func expireCheck(t *testing.T, e *Engine, r domexec.Run) {
	t.Helper()
	collaborationWrite(t, e.Store, func(tx *store.Tx) error {
		v, err := tx.Task(r.TaskID)
		if err != nil {
			return err
		}
		v.Automation.NextCheckAt = time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano)
		return tx.SaveTask(v, v.CurrentRevision)
	})
}

func TestAutomaticDeliveryWaitsWithoutReplaying(t *testing.T) {
	e, run, p := autoPRFixture(t, nil)
	p.mergeReason = codehost.MergeCIPending
	p.autoReady = false
	advanceAll(t, e)
	s := readDelivery(t, e, run)
	if s.t.Status != "ready" || len(s.cards) != 0 || s.t.Automation.Phase != domtask.AutomationWaiting || s.t.Automation.Checks != 1 || len(s.due) != 0 || len(p.mergeCalls) != 0 || len(p.createCalls) != 1 {
		t.Fatalf("pending: %+v cards %+v", s.t.Automation, s.cards)
	}
	advanceAll(t, e)
	p.mergeReason = ""
	p.autoReady = true
	expireCheck(t, e, run)
	advanceAll(t, e)
	if readDelivery(t, e, run).t.Status != "completed" || len(p.createCalls) != 1 || len(p.mergeCalls) != 1 {
		t.Fatal("did not converge exactly once")
	}
}

func TestDeliveryAutomationDoesNotExpandUserScope(t *testing.T) {
	for _, tc := range []struct {
		name       string
		message    string
		setup      func(*domws.RepositoryGrant, *domexec.Run)
		before     func(*testing.T, *Engine, domexec.Run, *stubPRProvider)
		wantReason string
		wantPush   int
	}{
		{name: "settlement boundary", setup: func(_ *domws.RepositoryGrant, r *domexec.Run) { r.StructuredDelivery.Risk.Boundary = "funds" }, wantReason: "risk_funds"},
		{name: "stale risk", setup: func(_ *domws.RepositoryGrant, r *domexec.Run) { r.StructuredDelivery.AssessedTree = "older" }, wantReason: "changed"},
		{name: "no assessment", setup: func(_ *domws.RepositoryGrant, r *domexec.Run) { r.StructuredDelivery.Risk = nil }, wantReason: "evidence"},
		{name: "wrong branch", setup: func(g *domws.RepositoryGrant, _ *domexec.Run) { g.BaseBranch = "next" }, wantReason: "permission"},
		{name: "workflow changed", setup: func(g *domws.RepositoryGrant, _ *domexec.Run) { g.WorkflowDigest = strings.Repeat("b", 64) }, wantReason: "permission"},
		{name: "user reserved acceptance", message: "这次等我验收后再合并", setup: func(_ *domws.RepositoryGrant, r *domexec.Run) {
			r.StructuredDelivery.Risk.Limit = "manual"
		}, wantReason: "reserved"},
		{name: "prior consent", message: "修正文档错字，先征得我的同意再推送到远端。", setup: func(_ *domws.RepositoryGrant, r *domexec.Run) {
			r.StructuredDelivery.Risk.Limit = "manual"
		}, wantReason: "reserved"},
		{name: "PR only", message: "修正 README 的错别字，只提 PR，不要合并。", setup: func(_ *domws.RepositoryGrant, r *domexec.Run) {
			r.StructuredDelivery.Risk.Limit = "pr_only"
		}, wantReason: "review", wantPush: 1},
		{name: "reserve merge", message: "Correct the typo in README, open a PR and leave merging to me.", setup: func(_ *domws.RepositoryGrant, r *domexec.Run) {
			r.StructuredDelivery.Risk.Limit = "pr_only"
		}, wantReason: "review", wantPush: 1},
		{name: "push not granted", message: "只开一个PR", setup: func(g *domws.RepositoryGrant, r *domexec.Run) {
			g.AutoMerge, g.AutoPush = false, false
			r.StructuredDelivery.Risk.Limit = "pr_only"
		}, wantReason: "reserved"},
		{name: "new user instructions after approval", setup: func(_ *domws.RepositoryGrant, r *domexec.Run) {
			r.Input.Message = "修正文档错字，先征得我的同意再推送到远端。"
		}, wantReason: "changed"},
		{name: "review focus changed after approval", setup: func(_ *domws.RepositoryGrant, r *domexec.Run) {
			r.StructuredDelivery.Risks = []string{"involves another service"}
		}, wantReason: "risk"},
		{name: "grant revoked", before: func(t *testing.T, e *Engine, _ domexec.Run, _ *stubPRProvider) { setAutomation(t, e, nil) }, wantReason: "permission"},
		{name: "push only", setup: func(g *domws.RepositoryGrant, _ *domexec.Run) { g.AutoAccept = false; g.AutoMerge = false }, wantPush: 1, wantReason: "review"},
		{name: "CI failed without merge", setup: func(g *domws.RepositoryGrant, _ *domexec.Run) { g.AutoMerge = false }, before: func(t *testing.T, e *Engine, r domexec.Run, p *stubPRProvider) {
			p.mergeReason = codehost.MergeCIFailed
		}, wantPush: 1, wantReason: "ci_failed"},
		{name: "revoked at push", before: func(t *testing.T, e *Engine, r domexec.Run, p *stubPRProvider) {
			e.PRProviderFactory = func(domws.Workspace) codehost.ChangeRequestProvider {
				setAutomation(t, e, nil)
				return p
			}
		}, wantReason: "push_failed"},
		{name: "CI failed", before: func(t *testing.T, e *Engine, _ domexec.Run, p *stubPRProvider) {
			p.mergeReason = codehost.MergeCIFailed
		}, wantPush: 1, wantReason: "ci_failed"},
		{name: "CI unknown", before: func(t *testing.T, e *Engine, _ domexec.Run, p *stubPRProvider) { p.autoReady = false }, wantPush: 1, wantReason: "policy_unavailable"},
		{name: "new remote revision", before: func(t *testing.T, e *Engine, _ domexec.Run, p *stubPRProvider) {
			p.remoteHead = strings.Repeat("b", 40)
		}, wantPush: 1, wantReason: "remote"},
		{name: "ambiguous publish", before: func(t *testing.T, e *Engine, _ domexec.Run, p *stubPRProvider) {
			p.createErr = errors.New("network interrupted")
		}, wantPush: 1, wantReason: "push_failed"},
		{name: "interrupted publish", before: func(t *testing.T, e *Engine, r domexec.Run, p *stubPRProvider) {
			if _, err := e.updateAutomation(t.Context(), readDelivery(t, e, r).t, domtask.AutomationPublishing, "", 0); err != nil {
				t.Fatal(err)
			}
		}, wantReason: "publish_uncertain"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			e, r, p := reviewFixture(t, tc.setup, true, false, tc.message)
			if tc.before != nil {
				tc.before(t, e, r, p)
			}
			advanceAll(t, e)
			advanceAll(t, e)
			state := readDelivery(t, e, r)
			if state.t.Status != "ready" || len(state.due) != 0 || state.t.Automation == nil || state.t.Automation.Reason != tc.wantReason || len(p.mergeCalls) != 0 || len(p.createCalls) != tc.wantPush || len(state.records) != 0 || len(state.cards) != 1 {
				t.Fatalf("state %+v, created=%d, merged=%d, cards=%d", state.t.Automation, len(p.createCalls), len(p.mergeCalls), len(state.cards))
			}
			if tc.wantPush == 0 && (state.t.PR.PushedCommitSHA != "" || runGitWorkflowTest(t, filepath.Join(r.Workspace.Root, "origin.git"), "for-each-ref", "--format=%(objectname)", "refs/heads/"+state.t.PR.BranchName) != "") {
				t.Error("remote branch published without authority")
			}
			if _, err := os.Stat(r.ExecutionRoot); err != nil {
				t.Error("undelivered work was lost", err)
			}
		})
	}
}

func TestDeliveryAutomationAcceptanceAndMergeHaveSeparateAuthority(t *testing.T) {
	t.Run("accept but never merge", func(t *testing.T) {
		e, r, p := autoPRFixture(t, func(g *domws.RepositoryGrant, _ *domexec.Run) { g.AutoMerge = false })
		advanceAll(t, e)
		s := readDelivery(t, e, r)
		if len(s.records) != 1 || !s.records[0].AutoDelivery.Automatic || s.t.Status != "completed" || s.t.PR.Status == domtask.PRStatusMerged || len(p.mergeCalls) != 0 || len(p.createCalls) != 1 {
			t.Fatalf("did not stop at acceptance: %+v, records %d", s.t.Automation, len(s.records))
		}
	})
	t.Run("withdraw during preflight", func(t *testing.T) {
		e, r, p := autoPRFixture(t, nil)
		count := 0
		p.onInspect = func() {
			count++
			if count == 2 {
				setAutomation(t, e, nil)
			}
		}
		advanceAll(t, e)
		s := readDelivery(t, e, r)
		if count < 2 || len(s.records) != 1 || !s.records[0].AutoDelivery.Incomplete() || len(p.mergeCalls) != 0 || s.t.PR.WorktreeCleaned || len(s.cards) != 1 || s.cards[0].EventType != "task_merge_failed" {
			t.Fatalf("post-inspection revocation ignored: %d %+v %+v", count, s.records, s.cards)
		}
		receipt := s.records[0]
		version := tasksvc.DeliveryVersion([]domtask.Task{s.t})
		retried, err := e.RetryDelivery(t.Context(), s.t.ID, receipt.ID, version, receipt.AutoDelivery.Sequence)
		if err != nil || retried.AutoDelivery.Incomplete() || !retried.AutoDelivery.Automatic || len(p.mergeCalls) != 1 || p.mergeCalls[0].Automatic {
			t.Fatalf("explicit retry did not preserve original acceptance and honor the new human decision: %v %+v", err, retried.AutoDelivery)
		}
	})
}

func TestDeliveryAutomationInternalReviewThroughDispatcher(t *testing.T) {
	f := newReportFixture(t)
	setAutomation(t, f.engine, &domws.DeliveryAutomationPolicy{AcceptReports: true})
	settleReportFixture(t, f.engine, f.run)
	advanceAll(t, f.engine)
	state := readDelivery(t, f.engine, f.run)
	if state.t.Automation == nil || state.t.Automation.Phase != domtask.AutomationReview {
		t.Fatalf("missing continuation %+v", state.t.Automation)
	}
	if err := f.engine.Store.Read(t.Context(), func(tx *store.Tx) error {
		var err error
		f.run, err = tx.Run(state.t.Automation.RunID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	f.engine.Runners = map[string]contract.Runner{"": nativeRunnerFunc(func(ctx context.Context, req contract.Request, execute contract.Execute, observe contract.Observe) error {
		if !strings.Contains(req.StepTail, "For a research report review") {
			_, err := execute(ctx, "handoff_task", collaborationJSON(t, handoffInput{Mode: "relay", RequestID: "report-verify", Role: "reviewer", TargetAgentID: "reviewer", Task: "Read the original evidence", ContextRefs: []string{fmt.Sprintf("%s@%d", f.report.ID, f.report.Version)}}))
			return err
		}
		for _, id := range []string{"report", "first", "second"} {
			f.readPages(t, execute, id, false)
		}
		_, err := execute(ctx, "submit_review_verdict", collaborationJSON(t, verdictInput{Risk: verifiedRisk("internal_report"), Verdict: "approved", Summary: "Checked both originals"}))
		if err != nil {
			return err
		}
		return observe("text", map[string]any{"text": "Both original sources support the finding."})
	})}
	f.engine.active = map[string]context.CancelFunc{}
	f.engine.executeRun(t.Context(), f.run)
	advanceAll(t, f.engine)
	s := readDelivery(t, f.engine, f.run)
	if s.t.Status != "completed" || len(s.records) != 1 || len(s.cards) != 1 || s.cards[0].Target == nil || s.cards[0].Target.Artifact == nil || s.cards[0].Target.Artifact.ID != f.report.ID {
		last, err := f.engine.currentRun(t.Context(), f.run.ID)
		t.Fatalf("auto review: %+v task=%s run=%s err=%v %s steps=%+v", s.t.Automation, s.t.Status, last.Status, err, last.Error, deliverySteps(t, f.engine.Store, f.run.ID))
	}
}

func TestAutomaticPRReviewThroughDispatcher(t *testing.T) {
	t.Run("granted", func(t *testing.T) { testPRReviewThroughDispatcher(t, true, false) })
	t.Run("internal only", func(t *testing.T) { testPRReviewThroughDispatcher(t, false, false) })
	t.Run("outside granted category", func(t *testing.T) { testPRReviewThroughDispatcher(t, true, true) })
}

func testPRReviewThroughDispatcher(t *testing.T, granted, broad bool) {
	var mutate func(*domws.RepositoryGrant, *domexec.Run)
	if !granted {
		mutate = func(g *domws.RepositoryGrant, _ *domexec.Run) { g.BaseBranch = "different" }
	}
	e, r, p := reviewFixture(t, mutate, false, broad, "")
	initial := readDelivery(t, e, r)
	if initial.t.Automation == nil || initial.t.Automation.Phase != domtask.AutomationReview || len(initial.cards) > 0 {
		t.Fatalf("missing internal QA %+v", initial.t.Automation)
	}
	advanceAll(t, e)
	queued := readDelivery(t, e, r)
	if queued.t.Automation.RunID == r.ID || len(p.createCalls) != 0 || len(queued.cards) != 0 {
		t.Fatalf("no QA queued or premature delivery %+v", queued.t.Automation)
	}
	run, err := e.currentRun(t.Context(), queued.t.Automation.RunID)
	if err != nil || !run.WriteBranch || !run.AutomaticContinuation || run.ContinuedFromRun != r.ID || run.ChangeTarget == nil || run.StructuredDelivery == nil {
		t.Fatalf("invalid QA dispatch %v %+v", err, run.ChangeTarget)
	}
	var noSandbox atomic.Bool
	qaCalls := 0
	e.Runners = map[string]contract.Runner{"": nativeRunnerFunc(func(ctx context.Context, req contract.Request, execute contract.Execute, observe contract.Observe) error {
		if !strings.Contains(req.System, "Current role=qa") {
			_, err := execute(ctx, "handoff_task", collaborationJSON(t, handoffInput{Mode: "relay", RequestID: "qa-service", Role: "qa", TargetAgentID: "qa", Task: "Check the introduction and run the project test."}))
			return err
		}
		qaCalls++
		if !granted {
			// A new grant during review applies only to future work.
			pr := initial.t.PR
			setAutomation(t, e, &domws.DeliveryAutomationPolicy{Repositories: []domws.RepositoryGrant{{
				RepoURL: pr.RepoURL, BaseBranch: pr.BaseBranch, WorkflowDigest: pr.Assessment.WorkflowDigest,
				AutoPush: true, AutoAccept: true, AutoMerge: true, EffectsConfirmed: true, Categories: []string{domtask.ScopeVerified},
			}}})
		}
		if _, err := execute(ctx, "run_test", reviewTestJSON(t, map[string]any{"toolchain": "go", "filter": "TestName"})); err != nil {
			noSandbox.Store(runtime.GOOS != "darwin" && errors.Is(err, toolexec.ErrSandboxUnavailable))
			return err
		}
		if _, err := execute(ctx, "submit_review_verdict", collaborationJSON(t, verdictInput{Risk: verifiedRisk("change"), Verdict: "approved", Summary: "Verified the text and the service test."})); err != nil {
			return err
		}
		return observe("text", map[string]any{"text": "Verified the introduction and the service test."})
	})}
	e.active = map[string]context.CancelFunc{}
	e.executeRun(t.Context(), run)
	advanceAll(t, e)
	advanceAll(t, e)
	final := readDelivery(t, e, r)
	if noSandbox.Load() {
		if len(p.createCalls)+len(p.mergeCalls) != 0 || final.t.Status == "completed" || final.t.PR.WorktreeCleaned {
			t.Fatal("unverified change was delivered without a test sandbox")
		}
		t.Skip("run_test unavailable on this host, verified that delivery stayed blocked")
	}
	if !granted || broad {
		if final.t.Status != "ready" || len(final.records) > 0 || final.t.Automation.Pending() || len(final.cards) != 1 || final.cards[0].Kind != "ok" ||
			qaCalls != 1 || !final.t.PR.Verification.IndependentTestsPassed || len(p.createCalls) != 0 || len(p.mergeCalls) != 0 || final.t.PR.WorktreeCleaned {
			v, _ := e.tasks().Task(t.Context(), r.TaskID)
			t.Fatalf("internal QA changed authority: %+v %+v progress=%+v cards=%+v", final.t.Automation, final.t.PR.Verification, v.Progress, final.cards)
		}
		v, err := e.tasks().Task(t.Context(), r.TaskID)
		if err != nil || v.Progress == nil || v.Progress.Phase != "review" {
			t.Fatalf("verified manual delivery should be actionable: %+v %v", v.Progress, err)
		}
		current, err := e.currentRun(t.Context(), v.LastRunID)
		if err != nil {
			t.Fatal(err)
		}
		refs := tasksvc.DeliveredRefs(current)
		in := tasksvc.RecordCompletionInput{DeliveryVersion: v.DeliveryVersion, EvaluationGeneration: v.Task.EvaluationGeneration, InputSnapshotDigest: v.Revision.Digest, CandidateRefs: refs, Results: tasksvc.PassedCriteria(v.Revision, refs), JudgeMemberID: "user", EvidenceProducer: "human_confirmed", AcceptAction: domws.PROnAcceptMarkCompleteOnly}
		if _, err = e.CompleteTask(t.Context(), r.TaskID, in); err != nil || len(p.createCalls) != 0 || len(p.mergeCalls) != 0 {
			t.Fatalf("verified local acceptance should not publish: %v", err)
		}
		return
	}
	if final.t.Status != "completed" || qaCalls != 1 || len(p.createCalls) != 1 || len(p.mergeCalls) != 1 || len(final.cards) != 1 || !final.t.PR.WorktreeCleaned || final.t.PR.HeadCommitSHA != initial.t.PR.HeadCommitSHA {
		last, _ := e.currentRun(t.Context(), run.ID)
		t.Errorf("expected one verified merge on original commit, qa=%d run=%s error=%s phase=%+v proof=%+v", qaCalls, last.Status, last.Error, final.t.Automation, final.t.PR.Verification)
		for _, step := range deliverySteps(t, e.Store, run.ID) {
			t.Logf("step %s %s: %s", step.Role, step.Status, step.Error)
		}
	}
}

func TestDeliveryWithoutIndependentQAIsNotReady(t *testing.T) {
	e, r, p := engineeringFixture(t, func(_ *domws.RepositoryGrant, r *domexec.Run) {
		r.Agents = slices.DeleteFunc(slices.Clone(r.Agents), func(a domws.Agent) bool { return a.ID != "dev" })
	}, false)
	advanceAll(t, e)
	state := readDelivery(t, e, r)
	if state.t.Automation.Pending() || len(state.cards) != 1 || state.cards[0].Kind != "warn" {
		t.Fatalf("no QA available, expected one actionable warning: %+v %+v", state.t.Automation, state.cards)
	}
	v, err := e.tasks().Task(t.Context(), r.TaskID)
	if err != nil || v.Progress == nil || v.Progress.Phase != "verification" || v.Progress.Decisions != 1 {
		t.Fatalf("missing next step: %+v, %v", v.Progress, err)
	}
	refs := tasksvc.DeliveredRefs(r)
	in := tasksvc.RecordCompletionInput{DeliveryVersion: v.DeliveryVersion, EvaluationGeneration: v.Task.EvaluationGeneration, InputSnapshotDigest: v.Revision.Digest, CandidateRefs: refs, Results: tasksvc.PassedCriteria(v.Revision, refs), JudgeMemberID: "user", AcceptAction: domws.PROnAcceptMarkCompleteOnly}
	for _, producer := range []string{"model_assessed", "human_confirmed"} {
		in.EvidenceProducer = producer
		if _, err := e.CompleteTask(t.Context(), r.TaskID, in); err == nil {
			t.Fatalf("%s accepted an untested PR", producer)
		}
	}
	if readDelivery(t, e, r).t.Status != "ready" || len(p.createCalls) != 0 || len(p.mergeCalls) != 0 {
		t.Fatal("unverified task or remote changed")
	}
}

func TestDeliveryWithoutStructuredChecksDoesNotClaimSuccess(t *testing.T) {
	e, r, _ := reviewFixture(t, func(_ *domws.RepositoryGrant, r *domexec.Run) {
		r.StructuredDelivery = nil
	}, false, true, "")
	state := readDelivery(t, e, r)
	v, err := e.tasks().Task(t.Context(), r.TaskID)
	if err != nil || v.Progress == nil || v.Progress.Phase != "verification" || v.Progress.Decisions != 1 || state.t.Automation.Pending() || len(state.cards) != 1 || state.cards[0].Kind != "warn" {
		t.Fatalf("stalled candidate advertised as delivered: %+v %+v %v", v.Progress, state.cards, err)
	}
}

func TestAutomaticReviewPausedBeforeDispatch(t *testing.T) {
	f := newReportFixture(t)
	setAutomation(t, f.engine, &domws.DeliveryAutomationPolicy{AcceptReports: true})
	settleReportFixture(t, f.engine, f.run)
	advanceAll(t, f.engine)
	state := readDelivery(t, f.engine, f.run)
	r, err := f.engine.currentRun(t.Context(), state.t.Automation.RunID)
	if err != nil || !r.AutomaticContinuation {
		t.Fatalf("missing review: %v", err)
	}
	setAutomation(t, f.engine, &domws.DeliveryAutomationPolicy{Paused: true})
	f.engine.active = map[string]context.CancelFunc{}
	f.engine.Runners = map[string]contract.Runner{"": nativeRunnerFunc(func(context.Context, contract.Request, contract.Execute, contract.Observe) error {
		t.Error("automatic reviewer still dispatched after pause")
		return errors.New("unexpected review")
	})}
	f.engine.executeRun(t.Context(), r)
	advanceAll(t, f.engine)
	state = readDelivery(t, f.engine, r)
	last, err := f.engine.currentRun(t.Context(), r.ID)
	if err != nil || last.Status != "canceled" || state.t.Automation.Pending() || len(state.records) != 0 || len(state.cards) != 1 || state.cards[0].Target == nil || state.cards[0].Target.Artifact == nil || state.cards[0].Target.Artifact.ID != f.report.ID {
		t.Fatalf("did not return original report: %v %s %+v %+v", err, last.Status, state.t.Automation, state.cards)
	}
}

func TestDeliveryLimitsSurviveLaterAssessments(t *testing.T) {
	task := domtask.Task{ID: "task", CurrentRevision: 2, EvaluationGeneration: 3}
	r := domexec.Run{TaskID: task.ID, TaskRevision: 2, EvaluationGeneration: 3, StructuredDelivery: &domexec.StructuredDelivery{Risk: verifiedRisk("change")}}
	r.StructuredDelivery.Risk.Limit = "pr_only"
	d := deliveryDecision{grant: domws.RepositoryGrant{AutoPush: true, AutoMerge: true, AutoAccept: true}}
	if !d.honorLimits(task, []domexec.Run{r}, nil) || !d.grant.AutoPush || d.grant.AutoMerge || d.grant.AutoAccept {
		t.Fatal("prior PR-only instruction lost")
	}
	step := domexec.Step{ReviewEvidence: &domexec.ReviewEvidence{Risk: verifiedRisk("change")}}
	step.ReviewEvidence.Risk.Limit = "manual"
	if d.honorLimits(task, nil, []domexec.Step{step, {ReviewEvidence: &domexec.ReviewEvidence{Risk: verifiedRisk("change")}}}) {
		t.Fatal("later review overrode manual consent")
	}
	r.TaskRevision--
	r.StructuredDelivery.Risk.Limit = "manual"
	if !d.honorLimits(task, []domexec.Run{r}, nil) {
		t.Fatal("outdated evaluation restricted a revised task")
	}
}

func TestDeliveryInstructionsPreservePublicRequestsAcrossVerification(t *testing.T) {
	first := domexec.Run{ID: "author", TaskRevision: 1, Input: domexec.RunInput{Message: "Hold publication"}}
	private := domexec.Run{ID: "private", TaskRevision: 1, Input: domexec.RunInput{Audience: "private", Message: "private note"}}
	qa := domexec.Run{ID: "qa", TaskRevision: 1, AutomaticContinuation: true, ContinuedFromRun: first.ID, Input: domexec.RunInput{Message: "verify"}}
	answers := []domtask.Question{{TaskRevision: 1, Status: "resolved", Body: "May I push?", Answer: "Wait for me"}}
	runs := []domexec.Run{first, private, qa}
	instructions := deliveryInstructions(qa, runs, answers)
	if !slices.Equal(instructions, []string{"Hold publication", "May I push?", "Wait for me"}) {
		t.Fatalf("unexpected instructions: %v", instructions)
	}
	answers[0].Answer = "Only open a PR"
	if reviewFocusDigest(qa, instructions...) == reviewFocusDigest(qa, deliveryInstructions(qa, runs, answers)...) {
		t.Fatal("changed answer reused an earlier approval")
	}
}

func TestApprovalTracksTheExactPRFocus(t *testing.T) {
	r := domexec.Run{StructuredDelivery: &domexec.StructuredDelivery{Risks: []string{"Check old clients."}}}
	original := reviewFocusDigest(r)
	r.StructuredDelivery.Risks[0] = "Check retry behavior."
	if original == "" || original == reviewFocusDigest(r) {
		t.Fatal("changed review notes reused the same approval")
	}
	r.StructuredDelivery.Risks = nil
	if reviewFocusDigest(r) != "" {
		t.Fatal("an empty focus must not match an earlier note")
	}
}

func TestCustomAcceptancePreservesExplicitEvidenceRequirements(t *testing.T) {
	for _, tc := range []struct{ policy, need, want string }{
		{"all_required", "independent_review", ""}, {"human_confirmed", "exact_candidate", "reserved"},
		{"all_required", "signed_report", "criteria"}, {"external_approval", "test", "criteria"},
		{"all_required", "original_sources", "criteria"},
	} {
		r := verifiedRisk("change")
		r.Criteria = []string{"orders"}
		rev := domtask.TaskRevision{Acceptance: []domtask.AcceptanceCriterion{{Required: true, CriterionID: "orders", EvaluationPolicy: tc.policy, EvidenceRequirements: []string{tc.need}}}}
		d := deliveryDecision{}
		if got := d.assessRisk(r, rev, "change"); got != tc.want {
			t.Errorf("%+v got %q", tc, got)
		}
	}
}
