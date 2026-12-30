package tasksvc

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domlearn "github.com/AcSunday/cocogem/internal/domain/learning"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

var sensitivePreview = regexp.MustCompile(`(?i)[/\\]|-----BEGIN|\b(?:bearer|authorization|passwd|password|token|secret|api[_-]?key)\b|(?:密码|口令|密钥)|[a-z0-9_+-]{32,}`)

// Only the local inbox receives a one-line preview. The durable event carries
// the host's outcome and references, never a copy of the conversation.
func notificationPreview(value string, limit int) string {
	text, _, _ := strings.Cut(strings.TrimSpace(value), "\n")
	text = strings.TrimSpace(strings.TrimLeft(text, "#*- "))
	if sensitivePreview.MatchString(text) || strings.Contains(text, "```") {
		return ""
	}
	if _, count := domlearn.RedactSecrets(text); count != 0 {
		return ""
	}
	if end := strings.IndexAny(text, "。！？!?"); end >= 0 {
		text = text[:end]
	} else if sentence, _, ok := strings.Cut(text, ". "); ok {
		text = sentence
	}
	return clampRunes(strings.Join(strings.Fields(text), " "), limit)
}

func resultDetail(label, summary string) string {
	if label == "" || label == summary {
		return summary
	}
	if summary == "" {
		return label
	}
	return label + " · " + summary
}

func taskResult(task domtask.Task) domconv.ResultEvent {
	target := domconv.NotificationTarget{Type: "task"}
	if task.PR != nil {
		target.PRNumber = task.PR.PRNumber
	} else if change := task.ChangeTarget; change != nil && change.Git && change.RepoURL == "" {
		target.LocalOnly = true
	}
	return domconv.ResultEvent{
		WorkspaceID: task.WorkspaceID, ThreadID: task.ThreadID, TaskID: task.ID,
		RootTaskID: task.RootTaskID, TaskRevision: task.CurrentRevision, EvaluationGeneration: task.EvaluationGeneration,
		Target: target,
	}
}

func taskResultLabel(task domtask.Task, fallback string, prNumber int) string {
	if task.Title != "" {
		fallback = task.Title
	}
	label := notificationPreview(fallback, 48)
	if prNumber > 0 {
		label = resultDetail(label, fmt.Sprintf("PR #%d", prNumber))
	}
	return label
}

// Delivery, acceptance and external effects share the same card. Replaying
// any one of these events cannot undo a later result or a reader's dismissal.
func resultCardID(event domconv.ResultEvent, delivery string) string {
	return Digest([]any{event.WorkspaceID, event.ThreadID, event.RootTaskID, event.TaskRevision, event.EvaluationGeneration, delivery})
}

func runDeliveryID(run domexec.Run) string {
	if run.Input.RetryOfRunID != "" {
		if run.ChainRootRunID != "" {
			return run.ChainRootRunID
		}
		return run.Input.RetryOfRunID
	}
	return run.ID
}

func deliveredPreview(tx *store.Tx, run domexec.Run, target *domconv.NotificationTarget) (string, error) {
	var preview string
	for _, id := range run.Delivery.MessageIDs {
		reply, err := tx.MessagePreview(id, 1024)
		if err != nil {
			return "", err
		}
		if reply.ThreadID != run.ThreadID || reply.Role != "assistant" || reply.AudienceMeta().IsRestricted() {
			continue
		}
		target.MessageID = reply.ID
		preview = notificationPreview(reply.Content, 96)
		break
	}
	for _, ref := range run.Delivery.ArtifactRefs {
		artifact, err := tx.ArtifactPreview(ref.ID, ref.Version, 1)
		if err != nil {
			return "", err
		}
		if artifact.ThreadID != run.ThreadID || artifact.AudienceMeta().IsRestricted() {
			continue
		}
		target.Artifact = &ref
		if preview == "" {
			preview = notificationPreview(artifact.Title, 96)
		}
		break
	}
	return preview, nil
}

func blockedAdvice(run domexec.Run, waitingReason string) string {
	switch waitingReason {
	case "quota_exhausted":
		return "成员额度已用完，可改派或稍后重试"
	}
	if run.Status == "interrupted" {
		return "执行中断，请先确认已完成的操作再继续"
	}
	switch run.FailureKind {
	case "step_timeout", "run_timeout":
		return "执行超时，可缩小范围或重试"
	case "artifact_contract":
		return "未收到完整结果，请检查后重试"
	default:
		return "本次未能完成，请查看原因再重试"
	}
}

// RecordRunNotificationInTx uses the settled run, including any promotion
// committed after dispatch. Suspensions, requeues and children stay quiet.
func (s *Service) RecordRunNotificationInTx(tx *store.Tx, run domexec.Run) error {
	if run.Status != "succeeded" && run.Status != "failed" && run.Status != "interrupted" {
		return nil
	}
	th, err := tx.Thread(run.ThreadID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if th.Internal || (domconv.AudienceMeta{Audience: run.Input.Audience}).IsRestricted() {
		return nil
	}
	event := domconv.ResultEvent{WorkspaceID: run.WorkspaceID, ThreadID: run.ThreadID, Target: domconv.NotificationTarget{Type: "conversation"}}
	card := domconv.Notification{Source: "会话", Kind: "ok", ActionLabel: "查看回复"}
	label := notificationPreview(th.Title, 48)
	var inspection string
	if run.TaskID != "" {
		task, err := tx.Task(run.TaskID)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if task.ParentID != "" || task.Status == "canceled" || task.Status == "paused" || task.Status == "completed" ||
			task.CurrentRevision != run.TaskRevision || run.EvaluationGeneration != 0 && task.EvaluationGeneration != run.EvaluationGeneration {
			return nil
		}
		if task.Status == "waiting" && task.ResourceWait == nil {
			return nil
		}
		if run.Status == "failed" && run.AutomaticContinuation && task.Status != "waiting" && task.CurrentRunID != "" {
			return nil
		}
		event = taskResult(task)
		if task.Automation.NeedsInspection(run.ID) {
			inspection = task.Automation.Reason
		} else if run.Status == "succeeded" {
			tree, err := tx.TaskTree(task.ID)
			if err != nil {
				return err
			}
			views, err := checkedDeliveryViews(tx, tree)
			if err != nil {
				return err
			}
			if len(views) > 0 {
				p := views[0].Progress
				if p.Phase == "verification" && p.Decisions > 0 {
					inspection = p.WaitingReason
				} else if p.Phase != "review" {
					return nil
				}
			}
		}
		card.Source, card.ActionLabel = "任务", "查看成果"
		label = taskResultLabel(task, th.Title, event.Target.PRNumber)
		if run.Status != "succeeded" {
			card.Detail = resultDetail(label, blockedAdvice(run, task.WaitingReason))
		}
	}
	event.Target.RunID = run.ID
	event.CreatedAt = run.FinishedAt
	if event.CreatedAt == "" {
		event.CreatedAt = s.now()
	}
	if run.Status == "succeeded" {
		if run.Delivery == nil {
			return nil
		}
		summary, err := deliveredPreview(tx, run, &event.Target)
		if err != nil {
			return err
		}
		if event.Target.MessageID == "" && event.Target.Artifact == nil {
			return nil
		}
		event.Type, card.Title = "conversation_replied", "会话有新回复"
		if run.TaskID != "" {
			event.Type, card.Title = "task_delivered", "任务已交付"
			if inspection != "" {
				event.Type, event.Action, card.Title, card.Kind, card.ActionLabel = "task_blocked", "inspect", "交付需要核对", "warn", "查看原因"
				summary = "已保留成果，请核对后再继续"
				switch inspection {
				case "ci_failed":
					summary = "必要检查未通过，已保留改动"
				case "evidence":
					summary = "独立验证的证据还不完整"
				case "review_unavailable":
					summary = "暂时无法安排独立复核"
				case "publish_uncertain":
					summary = "推送结果不明，请先核对远端分支"
				case "check_timeout":
					summary = "检查等待超时，请核对 PR"
				}
			}
		} else if event.Target.MessageID == "" {
			card.ActionLabel = "查看成果"
		}
		card.Detail = resultDetail(label, summary)
	} else {
		event.Action = "inspect"
		card.Kind, card.ActionLabel = "warn", "查看原因"
		if run.TaskID != "" {
			event.Type, card.Title = "task_blocked", "任务需要你处理"
		} else {
			event.Type, card.Title = "conversation_blocked", "会话未能完成"
			card.Detail = resultDetail(label, blockedAdvice(run, ""))
		}
	}
	card.ID = resultCardID(event, runDeliveryID(run))
	event.ID = Digest([]string{card.ID, event.Type, run.ID})
	event.Summary = card.Title
	inserted, err := tx.PublishResult(event, card, false)
	if err != nil || !inserted {
		return err
	}
	return tx.SetThreadUnread(run.ThreadID, true, event.CreatedAt)
}

// A judgment can name a subset of the delivered messages or artifacts. Match
// those exact versions, not the newest run or a similarly named artifact.
func completionRun(tx *store.Tx, record domtask.CompletionRecord) (domexec.Run, error) {
	runs, err := tx.TaskRuns(record.TaskID)
	if err != nil {
		return domexec.Run{}, err
	}
	for _, run := range slices.Backward(runs) {
		if run.Status != "succeeded" || run.Delivery == nil || run.TaskRevision != record.TaskRevision || run.EvaluationGeneration != record.EvaluationGeneration {
			continue
		}
		var chosen domconv.Delivery
		for _, id := range run.Delivery.MessageIDs {
			if slices.Contains(record.CandidateRefs, "message:"+id) {
				chosen.MessageIDs = append(chosen.MessageIDs, id)
			}
		}
		for _, ref := range run.Delivery.ArtifactRefs {
			if slices.Contains(record.CandidateRefs, fmt.Sprintf("artifact:%s@v%d", ref.ID, ref.Version)) {
				chosen.ArtifactRefs = append(chosen.ArtifactRefs, ref)
			}
		}
		if len(record.CandidateRefs) > 0 && len(chosen.MessageIDs)+len(chosen.ArtifactRefs) == len(record.CandidateRefs) {
			run.Delivery = &chosen
			return run, nil
		}
	}
	return domexec.Run{}, nil
}

// RecordCompletionNotificationInTx projects a saved judgment or an updated
// external outcome in the same transaction as that record.
func RecordCompletionNotificationInTx(tx *store.Tx, task domtask.Task, record domtask.CompletionRecord) error {
	if task.ParentID != "" || record.TaskID != task.ID || record.TaskRevision != task.CurrentRevision || record.EvaluationGeneration != task.EvaluationGeneration {
		return nil
	}
	revision, err := tx.TaskRevision(task.ID, task.CurrentRevision)
	if err != nil {
		return err
	}
	accepted := record.Accepted(task, revision)
	if !accepted && (record.EvidenceProducer != "human_confirmed" || !slices.ContainsFunc(record.Results, func(c domtask.CriterionResult) bool { return c.Result == "failed" })) {
		return nil
	}
	run, err := completionRun(tx, record)
	if err != nil {
		return err
	}
	event := taskResult(task)
	event.CompletionID = record.ID
	event.Target.RunID = run.ID
	event.CreatedAt = domid.Now()
	deliveryID := record.SubjectDigest
	if run.ID != "" {
		deliveryID = runDeliveryID(run)
		if (domconv.AudienceMeta{Audience: run.Input.Audience}).IsRestricted() {
			return nil
		}
		if _, err := deliveredPreview(tx, run, &event.Target); err != nil {
			return err
		}
		if event.Target.MessageID == "" && event.Target.Artifact == nil {
			return nil
		}
	}
	if outcome := record.AutoDelivery; outcome != nil && outcome.PRNumber > 0 {
		event.Target.PRNumber = outcome.PRNumber
	}
	card := domconv.Notification{
		ID: resultCardID(event, deliveryID), Kind: "gem", Title: "任务验收已通过", Source: "任务", ActionLabel: "查看成果",
		Detail: taskResultLabel(task, revision.Goal, event.Target.PRNumber),
	}
	event.Type = "task_accepted"
	quiet := false
	if !accepted {
		event.Type, card.Title, card.Kind, quiet = "task_rejected", "验收未通过", "info", true
	} else if outcome := record.AutoDelivery; outcome != nil {
		switch {
		case outcome.Pending:
			event.Type, card.Title, quiet = "task_pending", "已验收，正在处理后续操作", true
		case outcome.PRMergeError != "":
			card.Detail = resultDetail(card.Detail, "请核对远端合并状态后再继续")
			event.Type, card.Title, card.Kind, event.Action = "task_merge_failed", "已验收，合并待确认", "warn", "inspect"
		case outcome.PRMerged:
			event.Type, card.Title = "task_merged", "已验收并合并"
		case outcome.CommitError != "":
			card.Detail = resultDetail(card.Detail, "请核对本地更改和提交记录后再继续")
			event.Type, card.Title, card.Kind, event.Action = "task_apply_failed", "已验收，本地更改待确认", "warn", "inspect"
		case outcome.AppliedFiles > 0 || outcome.CommitSHA != "":
			event.Type, card.Title = "task_applied", "已验收并应用本地更改"
		}
	}
	if event.Action == "inspect" {
		card.ActionLabel = "查看原因"
	}
	seq := "0"
	if record.AutoDelivery != nil {
		seq = fmt.Sprintf("%d", record.AutoDelivery.Sequence)
	}
	event.ID = Digest([]string{card.ID, event.Type, record.ID, seq})
	event.Summary = card.Title
	_, err = tx.PublishResult(event, card, quiet)
	return err
}

func recordQuestionNotification(tx *store.Tx, task domtask.Task, q domtask.Question) error {
	event := taskResult(task)
	event.Type, event.Action, event.CreatedAt = "question_opened", "answer", q.CreatedAt
	event.ID = Digest([]string{event.Type, q.ID})
	event.Target = domconv.NotificationTarget{Type: "question", QuestionID: q.ID}
	event.Summary = "需要你决定"
	summary := notificationPreview(q.Body, 96)
	if recommended := notificationPreview(q.Recommended, 36); recommended != "" {
		summary = resultDetail(summary, "建议选择 "+recommended)
	}
	_, err := tx.PublishResult(event, domconv.Notification{
		ID: event.ID, Kind: "warn", Title: event.Summary, Source: "任务", ActionLabel: "查看问题", Detail: resultDetail(notificationPreview(task.Title, 48), summary),
	}, false)
	return err
}

// WaitForTaskLimitInTx covers pauses before dispatch as well as exhausted
// retries. Rechecking a parked task does not create another alert.
func (s *Service) WaitForTaskLimitInTx(tx *store.Tx, task domtask.Task, reason string) error {
	if task.Status == "waiting" && task.WaitingReason == reason {
		return nil
	}
	task.Status, task.WaitingReason, task.UpdatedAt = "waiting", reason, s.now()
	if err := tx.SaveTask(task, task.CurrentRevision); err != nil {
		return err
	}
	event := taskResult(task)
	event.Type, event.Summary, event.Action, event.CreatedAt = "task_limit", "自动处理已暂停", "review_limit", task.UpdatedAt
	event.ID = Digest([]any{event.Type, task.ID, task.CurrentRevision, reason, task.UpdatedAt})
	message := "已用完自动继续次数，请确认是否调整额度"
	switch reason {
	case "fix_limit":
		message = "已达到修复次数上限，请确认是否继续"
	case "no_progress":
		message = "多次尝试没有新进展，请检查范围或补充信息"
	}
	_, err := tx.PublishResult(event, domconv.Notification{
		ID: Digest([]string{event.Type, task.RootTaskID}), Kind: "warn", Title: event.Summary,
		Source: "任务", ActionLabel: "查看任务", Detail: resultDetail(notificationPreview(task.Title, 48), message),
	}, false)
	return err
}

// Marking a conversation artifact is distinct from accepting a task. Keep the
// existing turn's card and never publish intermediate or restricted artifacts.
func recordArtifactFeedbackInTx(tx *store.Tx, thread domconv.Thread, a domconv.Artifact) error {
	if thread.Internal || thread.TaskID != "" || a.AudienceMeta().IsRestricted() {
		return nil
	}
	run, err := tx.Run(a.RunID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	ref := domconv.ArtifactRef{ID: a.ID, Version: a.Version}
	if run.TaskID != "" || run.ThreadID != thread.ID || run.Status != "succeeded" || run.Delivery == nil ||
		!slices.Contains(run.Delivery.ArtifactRefs, ref) || (domconv.AudienceMeta{Audience: run.Input.Audience}).IsRestricted() {
		return nil
	}
	event := domconv.ResultEvent{
		Type: "conversation_accepted", WorkspaceID: thread.WorkspaceID, ThreadID: thread.ID,
		Target:  domconv.NotificationTarget{Type: "conversation", RunID: run.ID, Artifact: &ref},
		Summary: "已验收并凝结宝石", CreatedAt: a.FeedbackAt,
	}
	card := domconv.Notification{
		ID: resultCardID(event, runDeliveryID(run)), Kind: "gem", Source: "会话", ActionLabel: "查看成果",
		Detail: resultDetail(notificationPreview(thread.Title, 48), notificationPreview(a.Title, 96)),
	}
	quiet := a.Feedback != "accepted"
	if quiet {
		event.Type, event.Summary, card.Kind = "conversation_feedback_changed", "成果反馈已更新", "info"
	}
	card.Title = event.Summary
	event.ID = Digest([]any{card.ID, event.Type, ref, a.Revision})
	_, err = tx.PublishResult(event, card, quiet)
	return err
}
