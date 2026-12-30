package tasksvc

import (
	"cmp"
	"fmt"
	"net/url"
	"path"
	"slices"
	"strings"

	"github.com/AcSunday/cocogem/internal/domain/task"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func progressText(value string) string {
	text := strings.Join(strings.Fields(value), " ")
	if chars := []rune(text); len(chars) > 160 {
		return string(chars[:159]) + "…"
	}
	return text
}

func projectTaskProgress(view TaskView, snapshot store.TaskSnapshot, questions []task.Question, requests []store.TaskPermission, steps []store.TaskStep, artifacts []store.TaskArtifact, detail bool) *task.TaskProgress {
	t := view.Task
	p := &task.TaskProgress{
		ActorID: t.OwnerMemberID, WaitingReason: t.WaitingReason,
		Action: task.TaskProgressAction{TaskID: t.ID, ThreadID: t.ThreadID},
	}
	var receipt *task.CompletionRecord
	for i := len(view.Completions) - 1; i >= 0; i-- {
		rec := &view.Completions[i]
		if rec.Accepted(t, view.Revision) {
			receipt = rec
			break
		}
	}
	run := snapshot.Run
	current := run.ID != "" && run.TaskID == t.ID && run.ThreadID == t.ThreadID && run.TaskRevision == t.CurrentRevision && run.EvaluationGeneration == t.EvaluationGeneration
	if pr := t.PR; pr != nil && pr.Status != "" {
		result := prResult(t.ID, *pr)
		result.BaseBranch = pr.BaseBranch
		result.NeedsPush = pr.HeadCommitSHA == "" || pr.PushedCommitSHA != pr.HeadCommitSHA || result.PRNumber <= 0 || result.URL == ""
		stale := pr.TaskRevision != 0 && pr.TaskRevision != t.CurrentRevision ||
			(pr.RunID != "" || pr.Verification != nil) && !currentPRSource(t, snapshot)
		if stale || !current && t.Status != "completed" {
			result.Status = "previous"
		} else if t.Status == "ready" {
			result.PendingAcceptance = true
		}
		p.Results = append(p.Results, result)
	} else if target := t.ChangeTarget; current && target != nil && target.Git && target.RepoURL == "" && run.ExecutionRef != "" {
		// A real worktree without a usable host must not imply an open
		// pull request. Show only its project name, never its root path.
		pending := t.Status == "ready" && view.CandidateVerification != nil && view.CandidateVerification.ExecutionID == run.ExecutionRef
		name := path.Base(strings.ReplaceAll(target.Root, `\`, "/"))
		p.Results = append(p.Results, task.TaskResult{TaskID: t.ID, Kind: "local_git", Status: "local_only", Title: progressText(name), PendingAcceptance: pending})
	}
	deliveredArtifacts := 0
	reviewedArtifacts := 0
	seen := make(map[string]bool)
	reviewingRefs := make(map[string]bool)
	if current && run.AutomaticContinuation && len(run.Input.ArtifactRefs) > 0 && snapshot.ExpectedArtifacts == 0 {
		for _, ref := range run.Input.ArtifactRefs {
			reviewingRefs[fmt.Sprintf("%s@v%d", ref.ID, ref.Version)] = true
		}
	}
	for _, a := range artifacts {
		if seen[a.ID] {
			continue
		}
		seen[a.ID] = true
		state := a.Status
		refKey := fmt.Sprintf("%s@v%d", a.ID, a.Version)
		chosen := t.Status == "completed" && receipt != nil && slices.Contains(receipt.CandidateRefs, "artifact:"+refKey)
		reviewedCurrent := t.Status == "ready" && a.Status == "delivered" && reviewingRefs[refKey]
		if !chosen && !reviewedCurrent && (!current || a.RunID != run.ID) {
			state = "previous"
		}
		if state == "delivered" {
			if a.RunID == run.ID {
				deliveredArtifacts++
			} else if reviewedCurrent {
				reviewedArtifacts++
			}
			if p.Outcome == "" {
				p.Outcome = progressText(a.Finding)
				if detail && p.Outcome != "" {
					p.Limitation = progressText(a.Limitation)
				}
			}
		}
		p.Results = append(p.Results, task.TaskResult{TaskID: t.ID, Kind: a.Type, Status: state, Title: progressText(a.Title), ArtifactID: a.ID, Version: a.Version})
	}
	hasDelivery := current && run.Status == "succeeded" && deliveredArtifacts+reviewedArtifacts+snapshot.Replies > 0 &&
		snapshot.ExpectedArtifacts == deliveredArtifacts && snapshot.ExpectedReplies == snapshot.Replies
	if hasDelivery && p.Outcome == "" && run.StructuredDelivery != nil && len(run.StructuredDelivery.SummaryBullets) > 0 {
		p.Outcome = progressText(run.StructuredDelivery.SummaryBullets[0])
	}
	reviewsReady := projectReviews(p, t, snapshot, steps, detail)
	if current && t.ChangeTarget == nil && run.Status == "running" && snapshot.CapturedSources > 0 && (p.Activity == "researching" || p.Activity == "") {
		p.Activity, p.CapturedSources = "researching", snapshot.CapturedSources
	}
	if detail && current {
		p.Milestones = progressMilestones(view, snapshot, steps, hasDelivery && reviewsReady)
	}
	switch {
	case t.Status == "canceled":
		p.Phase, p.Action.Kind = "canceled", "view"
	case t.Status == "completed" && receipt != nil && receipt.AutoDelivery.Incomplete():
		if receipt.AutoDelivery.Pending {
			p.Phase, p.Action.Kind, p.Activity = "delivering", "wait", "finishing"
		} else {
			p.Phase, p.Action.Kind, p.WaitingReason = "delivery_issue", "view", "merge_failed"
			if receipt.AutoDelivery.CommitError != "" {
				p.WaitingReason = "apply_failed"
			}
			p.Decisions, p.Action.Since = 1, receipt.CreatedAt
		}
	case t.Status == "completed" && t.EvaluationStatus != "needs_revalidation":
		p.Phase, p.Action.Kind = "completed", "view"
	case len(questions)+len(requests) > 0:
		p.Phase = "needs_answer"
		p.Decisions = len(questions) + len(requests)
		if len(requests) > 0 {
			p.Action.Kind, p.Action.Since = "authorize", requests[0].CreatedAt
		} else {
			q := questions[0]
			for _, other := range questions[1:] {
				if other.BlockingScope == "task" && q.BlockingScope != "task" {
					q = other
				}
			}
			p.Action.Kind, p.Action.Since = "answer", q.CreatedAt
			p.Action.QuestionID, p.Action.Prompt = q.ID, progressText(q.Body)
			p.Action.BlockingScope = q.BlockingScope
		}
	case t.Status == "paused":
		p.Phase, p.Action.Kind = "paused", "resume"
	case t.WaitingReason == "budget" || t.WaitingReason == "fix_limit" || t.WaitingReason == "no_progress":
		p.Phase, p.Action.Kind = "waiting_budget", "budget"
		p.Decisions, p.Action.Since = 1, t.UpdatedAt
	case t.WaitingReason == "uncertain_effect":
		p.Phase, p.Action.Kind = "needs_retry", "retry"
		p.Decisions, p.Action.Since = 1, t.UpdatedAt
	case t.Status == "waiting" && t.ResourceWait != nil:
		p.Phase, p.Action.Kind = "waiting_resource", "wait"
		p.ActorID = t.ResourceWait.AgentID
		if t.ResourceWait.ResetAt == "" {
			p.Decisions, p.Action.Since = 1, t.ResourceWait.ObservedAt
		}
	case t.WaitingReason != "" || t.Status == "waiting":
		p.Phase, p.Action.Kind = "waiting_other", "wait"
	case t.Status == "active" || snapshot.Settlement.Running > 0:
		p.Phase, p.Action.Kind = "running", "open_execution"
	case t.EvaluationStatus == "needs_revalidation":
		p.Phase, p.Action.Kind = "needs_revalidation", "revalidate"
	case current && run.Status == "succeeded" && t.Automation.Pending() && t.Automation.RunID == run.ID:
		p.Phase, p.Action.Kind, p.Activity, p.WaitingReason = "delivering", "wait", t.Automation.Phase, t.Automation.Reason
	case !current && run.ID != "" && (run.TaskRevision == 0 || run.EvaluationGeneration == 0):
		p.Phase, p.Action.Kind = "verification", "view"
	case !current:
		p.Phase, p.Action.Kind = "not_started", "start"
	case run.Status == "failed" || run.Status == "interrupted" || run.Status == "canceled":
		p.Phase, p.Action.Kind = "needs_retry", "retry"
		p.Decisions, p.Action.Since = 1, run.FinishedAt
	case run.Status == "succeeded" && t.Automation.NeedsInspection(run.ID):
		p.Phase, p.Action.Kind, p.WaitingReason = "verification", "view", t.Automation.Reason
		p.Decisions, p.Action.Since = 1, t.UpdatedAt
	case run.Status == "succeeded" && hasDelivery && reviewsReady && len(view.Revision.Acceptance) > 0:
		p.Phase, p.Action.Kind, p.Action.Since = "review", "review", run.FinishedAt
		if t.Automation != nil && t.Automation.RunID == run.ID && t.Automation.Phase == task.AutomationManual {
			p.WaitingReason = t.Automation.Reason
		}
	case run.Status == "succeeded":
		p.Phase, p.Action.Kind = "verification", "view"
		// No running member or queued delivery can fill this gap. Expose
		// it once on the objective instead of showing perpetual progress.
		if t.ChangeTarget != nil && t.PR != nil && !reviewsReady {
			p.WaitingReason, p.Decisions, p.Action.Since = "evidence", 1, run.FinishedAt
		}
	default:
		p.Phase, p.Action.Kind = "waiting_other", "wait"
	}
	return p
}

func prResult(taskID string, pr task.TaskPRState) task.TaskResult {
	result := task.TaskResult{TaskID: taskID, Kind: "pr", Status: pr.Status, PRNumber: pr.PRNumber}
	if pr.Status == task.PRStatusPushFailed && pr.PRNumber == 0 && pr.PushedCommitSHA != "" && pr.PushedCommitSHA == pr.HeadCommitSHA {
		result.Status = "create_failed"
	}
	if pr.PRNumber > 0 {
		if u, err := url.Parse(pr.PRURL); err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && u.User == nil {
			result.URL = u.String()
		}
	}
	if raw := strings.TrimSuffix(strings.TrimSpace(pr.RepoURL), "/"); strings.Contains(raw, "/") {
		name := strings.TrimSuffix(path.Base(raw), ".git")
		if !strings.ContainsAny(name, "?#@\\") {
			result.Title = progressText(name)
		}
	}
	return result
}

func earlierDecision(a, b task.TaskProgressAction) bool {
	rank := func(action task.TaskProgressAction) int {
		switch {
		case action.Kind == "authorize":
			return 0
		case action.BlockingScope == "task":
			return 1
		case action.Kind == "answer":
			return 2
		default:
			return 3
		}
	}
	return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(a.Since, b.Since), cmp.Compare(a.TaskID, b.TaskID)) < 0
}

func rollUpTaskProgress(views []TaskView, snapshots map[string]store.TaskSnapshot) {
	children := map[string][]*TaskView{}
	for i := range views {
		if id := views[i].Task.ParentID; id != "" {
			children[id] = append(children[id], &views[i])
		}
	}
	done := make(map[string]bool)
	var visit func(*TaskView)
	visit = func(view *TaskView) {
		t, p := view.Task, view.Progress
		if done[t.ID] {
			return
		}
		done[t.ID] = true
		rows := children[t.ID]
		if len(rows) == 0 {
			return
		}
		slices.SortFunc(rows, func(a, b *TaskView) int {
			return cmp.Or(cmp.Compare(a.Task.CreatedAt, b.Task.CreatedAt), cmp.Compare(a.Task.ID, b.Task.ID))
		})
		p.Children = &task.TaskChildProgress{Total: len(rows)}
		for _, row := range rows {
			visit(row)
			child := row.Progress
			if canWakeParent(snapshots[row.Task.ID].Settlement) {
				p.Children.Settled++
			}
			switch child.Phase {
			case "canceled":
				p.Children.Canceled++
				continue
			case "completed":
				p.Children.Accepted++
				p.Children.Delivered++
			case "review":
				p.Children.Delivered++
			default:
				view.ActiveChildren++
			}
			p.Results = append(p.Results, child.Results...)
			p.Issues = append(p.Issues, child.Issues...)
			if p.IssueTaskID == "" {
				p.IssueTaskID = child.IssueTaskID
			}
			p.OpenIssues += child.OpenIssues
			if child.Decisions == 0 || p.Phase == "completed" || p.Phase == "canceled" {
				continue
			}
			view.AttentionChildren++
			if p.Decisions == 0 || earlierDecision(child.Action, p.Action) {
				p.Phase, p.Action, p.WaitingReason = child.Phase, child.Action, child.WaitingReason
				p.ActorID, p.ActorName = child.ActorID, child.ActorName
			}
			p.Decisions += child.Decisions
		}
		activeChildren := p.Children.Total - p.Children.Canceled
		if p.Decisions == 0 && (p.Phase == "review" || p.Phase == "not_started") &&
			((activeChildren > 0 && p.Children.Delivered != activeChildren) ||
				(activeChildren == 0 && p.Children.Total > 0 && t.CurrentRevision <= 1)) {
			p.Phase, p.Action.Kind, p.Action.Since = "waiting_other", "wait", ""
			p.WaitingReason = "subtasks"
		}
	}
	for i := range views {
		visit(&views[i])
	}
}
