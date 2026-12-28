package learningsvc

import (
	"context"
	"encoding/json"
	"strings"

	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domlearn "github.com/AcSunday/cocogem/internal/domain/learning"
)

// CaptureChatMessage pre-screens a user chat message for explicit cross-turn
// habit instructions or implicit corrections and queues a learning job.
// Returns (queued, intent, err).
func (s *Service) CaptureChatMessage(ctx context.Context, workspaceID, threadID, messageID, runID, messageText string) (bool, domlearn.ChatIntent, error) {
	if s == nil {
		return false, domlearn.IntentNone, nil
	}
	intent := domlearn.ClassifyChatIntent(messageText)
	switch intent {
	case domlearn.IntentExplicitHabit:
		sig := domlearn.Signal{
			Kind:        domlearn.SignalExplicitChat,
			WorkspaceID: workspaceID,
			ThreadID:    threadID,
			MessageID:   messageID,
			RunID:       runID,
			Summary:     strings.TrimSpace(messageText),
			DedupeKey:   domid.ContentDigestJSON([]any{"explicit_chat", threadID, messageID, strings.TrimSpace(messageText)}),
		}
		_, inserted, err := s.enqueueSignal(ctx, sig)
		if err == nil && inserted {
			s.Notify()
		}
		return inserted, intent, err
	case domlearn.IntentImplicitCorrection:
		sig := domlearn.Signal{
			Kind:        domlearn.SignalImplicitCorrection,
			WorkspaceID: workspaceID,
			ThreadID:    threadID,
			MessageID:   messageID,
			RunID:       runID,
			Summary:     strings.TrimSpace(messageText),
			DedupeKey:   domid.ContentDigestJSON([]any{"implicit_correction", threadID, messageID}),
		}
		_, inserted, err := s.enqueueSignal(ctx, sig)
		if err == nil && inserted {
			s.Notify()
		}
		return inserted, intent, err
	default:
		return false, domlearn.IntentNone, nil
	}
}

// CaptureImplicitCorrection records a human correction signal (e.g. failed acceptance).
func (s *Service) CaptureImplicitCorrection(ctx context.Context, workspaceID, threadID, messageID, taskID, summary, note string) error {
	if s == nil || strings.TrimSpace(summary) == "" {
		return nil
	}
	sig := domlearn.Signal{
		Kind:        domlearn.SignalImplicitCorrection,
		WorkspaceID: workspaceID,
		ThreadID:    threadID,
		MessageID:   messageID,
		TaskID:      taskID,
		Summary:     strings.TrimSpace(summary),
		Note:        strings.TrimSpace(note),
		DedupeKey:   domid.ContentDigestJSON([]any{"correction", workspaceID, taskID, messageID, strings.TrimSpace(summary)}),
	}
	_, inserted, err := s.enqueueSignal(ctx, sig)
	if err == nil && inserted {
		s.Notify()
	}
	return err
}

// CaptureReworkToPass records a review cycle that passed after prior rework.
func (s *Service) CaptureReworkToPass(ctx context.Context, workspaceID, threadID, taskID, runID, summary, note string) error {
	if s == nil {
		return nil
	}
	sig := domlearn.Signal{
		Kind:        domlearn.SignalReworkToPass,
		WorkspaceID: workspaceID,
		ThreadID:    threadID,
		TaskID:      taskID,
		RunID:       runID,
		Summary:     strings.TrimSpace(summary),
		Note:        strings.TrimSpace(note),
		DedupeKey:   domid.ContentDigestJSON([]any{"rework_to_pass", taskID, runID}),
	}
	_, inserted, err := s.enqueueSignal(ctx, sig)
	if err == nil && inserted {
		s.Notify()
	}
	return err
}

// CaptureRepeatedFailure records a failure pattern observed across >=2 root tasks.
func (s *Service) CaptureRepeatedFailure(ctx context.Context, workspaceID, threadID, taskID, runID, failureKind string, rootTaskIDs []string) error {
	if s == nil || failureKind == "" || len(rootTaskIDs) < 2 {
		return nil
	}
	sig := domlearn.Signal{
		Kind:        domlearn.SignalRepeatedFailure,
		WorkspaceID: workspaceID,
		ThreadID:    threadID,
		TaskID:      taskID,
		RunID:       runID,
		FailureKind: failureKind,
		RootTaskIDs: rootTaskIDs,
		Summary:     "跨任务重复失败：" + failureKind,
		DedupeKey:   domid.ContentDigestJSON([]any{"repeated_failure", workspaceID, failureKind}),
	}
	_, inserted, err := s.enqueueSignal(ctx, sig)
	if err == nil && inserted {
		s.Notify()
	}
	return err
}

func (s *Service) enqueueSignal(ctx context.Context, sig domlearn.Signal) (domlearn.Job, bool, error) {
	// Never collect new inferred examples while automatic learning is off.
	// Explicit requests still use the normal learner and its quota checks.
	if sig.Kind != domlearn.SignalExplicitChat {
		settings, err := s.fs.LoadSettings()
		if err != nil || settings.AutoLearningDisabled {
			return domlearn.Job{}, false, err
		}
	}
	payload, _ := json.Marshal(sig)
	return s.db.EnqueueJob(ctx, domlearn.Job{
		DedupeKey:   sig.DedupeKey,
		TriggerType: sig.Kind,
		WorkspaceID: sig.WorkspaceID,
		ThreadID:    sig.ThreadID,
		MessageID:   sig.MessageID,
		RunID:       sig.RunID,
		TaskID:      sig.TaskID,
		PayloadJSON: string(payload),
	})
}
