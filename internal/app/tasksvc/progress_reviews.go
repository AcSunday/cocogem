package tasksvc

import (
	"strings"

	"github.com/AcSunday/cocogem/internal/domain/execution"
	"github.com/AcSunday/cocogem/internal/domain/task"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func projectReviews(p *task.TaskProgress, t task.Task, snapshot store.TaskSnapshot, rows []store.TaskStep, detail bool) bool {
	var current []execution.Step
	var active *execution.Step
	issues := []task.TaskIssue{}
	byKey := map[string]int{}
	var latestEdit int
	reviewAt := map[string]int{}
	lastReport := map[string]int{}
	for i, r := range rows {
		s := r.Step
		live := r.Revision == t.CurrentRevision && r.Generation == t.EvaluationGeneration
		if live {
			current = append(current, s)
			if s.Status == "running" && s.RunID == snapshot.Run.ID {
				active = &s
			}
			if execution.IsIndependentReviewRole(s.Role) {
				reviewAt[s.ID] = i + 1
			} else if s.Status == "succeeded" && !s.ReadOnly && s.Kind != "continuation" {
				latestEdit = i + 1
			}
		}
		e := s.ReviewEvidence
		if !execution.IsIndependentReviewRole(s.Role) || e == nil || s.ReviewVerdict != "changes_requested" || s.AgentID == "" || s.FromAgentID == "" || s.FromStepID == "" || s.AgentID == s.FromAgentID || e.AttemptNumber <= 0 || e.AttemptNumber != s.AttemptCount || e.AttemptID == "" {
			continue
		}
		for _, b := range e.BlockingIssues {
			if b.Category == "" || strings.TrimSpace(b.Evidence) == "" || strings.TrimSpace(b.Location) == "" {
				continue
			}
			key := Digest([]any{t.ID, r.Revision, r.Generation, b.Category, strings.TrimSpace(b.Location), strings.Join(strings.Fields(b.Evidence), " ")})
			lastReport[key] = i + 1
			index, exists := byKey[key]
			if !exists {
				index = len(issues)
				byKey[key] = index
				state := "open"
				if !live {
					state = "previous"
				}
				summary := e.Summary
				if len(e.BlockingIssues) > 1 || strings.TrimSpace(summary) == "" {
					summary = b.Evidence
				}
				issues = append(issues, task.TaskIssue{
					ID: key, TaskID: t.ID, Revision: r.Revision, Status: state, Category: b.Category, Summary: progressText(summary), OwnerID: s.FromAgentID,
				})
			}
			issue := &issues[index]
			issue.Evidence = append(issue.Evidence, task.IssueEvidence{ReviewerID: s.AgentID, ReviewerName: s.AgentName, Location: b.Location, Evidence: b.Evidence})
		}
	}
	approved := map[string]bool{}
	for _, s := range execution.RequiredReviews(current) {
		p.Reviews++
		if (t.PR != nil || reviewAt[s.ID] > latestEdit) && approvedForTask(t, snapshot, s) {
			approved[s.AgentID] = true
			p.Approved++
		}
	}
	var retest bool
	for i := range issues {
		issue := &issues[i]
		if issue.Status == "previous" {
			continue
		}
		resolved := true
		for j := range issue.Evidence {
			proof := &issue.Evidence[j]
			proof.Resolved = approved[proof.ReviewerID]
			if !proof.Resolved {
				resolved = false
			}
		}
		if resolved {
			issue.Status = "resolved"
			continue
		}
		p.OpenIssues++
		p.IssueTaskID = t.ID
		if latestEdit > lastReport[issue.ID] {
			retest = true
			issue.Status = "retest"
		}
	}
	if detail {
		p.Issues = issues
	}
	if active != nil {
		p.ActorID, p.ActorName = active.AgentID, active.AgentName
		switch {
		case execution.IsIndependentReviewRole(active.Role):
			p.Activity = "reviewing"
			if p.OpenIssues > 0 {
				p.Activity = "rechecking"
			}
		case p.OpenIssues > 0 && !active.ReadOnly:
			p.Activity = "repairing"
		case active.Role == "researcher":
			p.Activity = "researching"
		}
	}
	if p.Activity == "" && retest {
		p.Activity = "retest"
	}
	if p.Reviews != p.Approved || p.OpenIssues > 0 {
		return false
	}
	if t.PR != nil {
		check := t.PR.Verification
		if check == nil || !check.TestsPassed || !check.IndependentTestsPassed || len(check.ReviewerIDs) == 0 {
			return false
		}
		for _, reviewer := range check.ReviewerIDs {
			if !approved[reviewer] {
				return false
			}
		}
	}
	return true
}

func approvedForTask(t task.Task, snapshot store.TaskSnapshot, s execution.Step) bool {
	run := snapshot.Run
	if t.PR != nil {
		check := t.PR.Verification
		return check != nil && check.VerifiedHeadSHA != "" && check.VerifiedHeadSHA == t.PR.HeadCommitSHA &&
			s.ApprovedFor(run.ExecutionRef, check.TreeOID, snapshot.BaseOID)
	}
	return s.RunID == run.ID && s.ReportedApproval() && s.ReviewEvidence.TreeOID == ""
}
