package memorysvc

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/domain/memory"
	"github.com/AcSunday/cocogem/internal/storage/sqlite"
)

const (
	reflectionLeaseDuration = 30 * time.Second
	reflectionMaxAttempts   = 3
)

// ReflectionExtractor turns an immutable reflection job into a grounded memory draft.
// Implementations must be strictly read-only and never mutate workspace state.
type ReflectionExtractor interface {
	Extract(ctx context.Context, job memory.ReflectionJob) (memory.ReflectionDraft, bool, error)
}

// DeterministicExtractor derives a reviewable draft directly from persisted event evidence.
type DeterministicExtractor struct{}

func (DeterministicExtractor) Extract(_ context.Context, job memory.ReflectionJob) (memory.ReflectionDraft, bool, error) {
	p := job.Payload
	summary := strings.TrimSpace(p.Summary)
	if summary == "" {
		return memory.ReflectionDraft{}, false, nil
	}
	kind := p.ExpectedKind
	if !validKind(kind) {
		switch job.TriggerType {
		case memory.TriggerUserCorrection:
			kind = "preference"
		case memory.TriggerReworkToPass:
			kind = "procedure"
		default:
			kind = "experience"
		}
	}
	topic := summary
	if utf8.RuneCountInString(topic) > 80 {
		runes := []rune(topic)
		topic = string(runes[:80])
	}
	var bodyParts []string
	bodyParts = append(bodyParts, summary)
	if note := strings.TrimSpace(p.CorrectionNote); note != "" && note != summary {
		bodyParts = append(bodyParts, "纠正说明："+note)
	}
	if len(p.RootTaskIDs) > 0 {
		bodyParts = append(bodyParts, "涉及根任务："+strings.Join(p.RootTaskIDs, ", "))
	}
	if len(p.EvidenceRefs) > 0 {
		bodyParts = append(bodyParts, "关联证据："+strings.Join(p.EvidenceRefs, ", "))
	}
	bodyText := strings.Join(bodyParts, "\n")
	if utf8.RuneCountInString(bodyText) > 3800 {
		bodyText = string([]rune(bodyText)[:3800])
	}
	appliesWhen := "同项目后续类似任务"
	switch job.TriggerType {
	case memory.TriggerReworkToPass:
		appliesWhen = "提交实现或复核前"
	case memory.TriggerRepeatedFailure:
		if p.FailureKind != "" {
			appliesWhen = fmt.Sprintf("遇到 %s 类失败时", p.FailureKind)
		}
	}
	hints := append([]string(nil), p.Hints...)
	if len(hints) == 0 {
		hints = []string{string(job.TriggerType)}
		if p.FailureKind != "" {
			hints = append(hints, p.FailureKind)
		}
	}
	return memory.ReflectionDraft{
		Kind:        kind,
		Topic:       topic,
		Body:        bodyText,
		AppliesWhen: appliesWhen,
		Hints:       hints,
	}, true, nil
}

// ReflectionWorker consumes queued learning_jobs asynchronously and writes proposed memories only.
type ReflectionWorker struct {
	db        *sqlite.Store
	extractor ReflectionExtractor
	owner     string
	wake      chan struct{}
}

func NewReflectionWorker(db *sqlite.Store, extractor ReflectionExtractor) *ReflectionWorker {
	if extractor == nil {
		extractor = DeterministicExtractor{}
	}
	return &ReflectionWorker{
		db:        db,
		extractor: extractor,
		owner:     "reflection-" + id.NewID(),
		wake:      make(chan struct{}, 1),
	}
}

func (w *ReflectionWorker) Notify() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

func (w *ReflectionWorker) Start(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		for {
			processed, err := w.ProcessOne(ctx)
			if err != nil || !processed {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-w.wake:
		case <-ticker.C:
		}
	}
}

// ProcessOne claims and processes at most one reflection job.
func (w *ReflectionWorker) ProcessOne(ctx context.Context) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	var job memory.ReflectionJob
	var claimed bool
	if err := w.db.Write(ctx, func(tx *sqlite.Tx) error {
		var err error
		job, claimed, err = tx.ClaimNextReflectionJob(w.owner, reflectionLeaseDuration, reflectionMaxAttempts)
		return err
	}); err != nil || !claimed {
		return false, err
	}

	now := time.Now().UTC()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).Format(time.RFC3339Nano)
	skipReason := ""
	abortReason := ""

	if err := w.db.Read(ctx, func(tx *sqlite.Tx) error {
		settings, err := tx.WorkspaceLearningSettings(job.WorkspaceID)
		if err != nil {
			if errors.Is(err, sqlite.ErrNotFound) {
				abortReason = "workspace_deleted"
				return nil
			}
			return err
		}
		if !settings.ReflectionEnabled {
			skipReason = "reflection_disabled"
			return nil
		}
		used, err := tx.CountWorkspaceReflectionsSince(job.WorkspaceID, dayStart)
		if err != nil {
			return err
		}
		if settings.ReflectionDailyBudget == 0 || used >= settings.ReflectionDailyBudget {
			skipReason = "daily_budget_exhausted"
			return nil
		}
		active, err := tx.ReflectionSourceActive(job.Payload)
		if err != nil {
			return err
		}
		if !active {
			abortReason = "source_deleted_or_forgotten"
		}
		return nil
	}); err != nil {
		_ = w.finishStatus(ctx, job, "failed", "", err.Error())
		return true, err
	}

	if abortReason != "" {
		return true, w.finishStatus(ctx, job, "aborted", "", abortReason)
	}
	if skipReason != "" {
		return true, w.finishStatus(ctx, job, "skipped", "", skipReason)
	}

	draft, ok, err := w.extractor.Extract(ctx, job)
	if err != nil {
		return true, w.finishStatus(ctx, job, "failed", "", err.Error())
	}
	if !ok {
		return true, w.finishStatus(ctx, job, "skipped", "", "no_extractable_lesson")
	}

	// Atomically propose the memory (always status='proposed', never auto-active)
	// and finish the leased job in one transaction so an expired lease rolls back both.
	finishedAt := id.Now()
	err = w.db.Write(ctx, func(tx *sqlite.Tx) error {
		active, err := tx.ReflectionSourceActive(job.Payload)
		if err != nil {
			return err
		}
		if !active {
			return tx.FinishReflectionJob(job.ID, w.owner, job.LeaseEpoch, "aborted", "", "source_deleted_or_forgotten", finishedAt)
		}
		sourceThreadID := job.Payload.ThreadID
		sourceMessageID := job.Payload.MessageID
		if sourceMessageID == "" || sourceThreadID == "" {
			sourceThreadID = ""
			sourceMessageID = ""
		}
		proposal := memory.Proposal{
			RequestID:       "reflection:" + job.ID,
			Scope:           "workspace",
			Kind:            draft.Kind,
			Topic:           draft.Topic,
			Body:            draft.Body,
			AppliesWhen:     draft.AppliesWhen,
			Hints:           draft.Hints,
			SourceThreadID:  sourceThreadID,
			SourceMessageID: sourceMessageID,
		}
		entry, propErr := propose(tx, job.WorkspaceID, "reflection:"+job.ID, proposal)
		if propErr != nil && (sourceMessageID != "" || sourceThreadID != "") {
			// If the referenced message is non-public/restricted, fall back to a
			// task-level inference proposal without copying restricted message bytes.
			proposal.SourceThreadID = ""
			proposal.SourceMessageID = ""
			entry, propErr = propose(tx, job.WorkspaceID, "reflection:"+job.ID, proposal)
		}
		if propErr != nil {
			return propErr
		}
		return tx.FinishReflectionJob(job.ID, w.owner, job.LeaseEpoch, "succeeded", entry.ID, "", finishedAt)
	})
	if errors.Is(err, sqlite.ErrReflectionLeaseExpired) {
		return true, err
	}
	if err != nil {
		_ = w.finishStatus(ctx, job, "failed", "", err.Error())
		return true, err
	}
	return true, nil
}

func (w *ReflectionWorker) finishStatus(ctx context.Context, job memory.ReflectionJob, status, memoryID, reason string) error {
	return w.db.Write(context.WithoutCancel(ctx), func(tx *sqlite.Tx) error {
		return tx.FinishReflectionJob(job.ID, w.owner, job.LeaseEpoch, status, memoryID, reason, id.Now())
	})
}
