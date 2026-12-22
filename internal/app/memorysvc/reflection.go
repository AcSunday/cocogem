package memorysvc

import (
	"context"
	"errors"
	"strings"

	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/domain/memory"
	"github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// ManualReflectionInput allows operators or tests to queue a grounded reflection job.
type ManualReflectionInput struct {
	RequestID      string                   `json:"request_id"`
	TriggerType    memory.ReflectionTrigger `json:"trigger_type"`
	ThreadID       string                   `json:"thread_id,omitempty"`
	TaskID         string                   `json:"task_id,omitempty"`
	MessageID      string                   `json:"message_id,omitempty"`
	Summary        string                   `json:"summary"`
	CorrectionNote string                   `json:"correction_note,omitempty"`
	Hints          []string                 `json:"hints,omitempty"`
	EvidenceRefs   []string                 `json:"evidence_refs,omitempty"`
	ExpectedKind   string                   `json:"expected_kind,omitempty"`
}

func (s *Service) ListReflectionJobs(ctx context.Context, workspaceID string, limit int) ([]memory.ReflectionJob, error) {
	var jobs []memory.ReflectionJob
	err := s.db.Read(ctx, func(tx *sqlite.Tx) error {
		if _, err := tx.Workspace(workspaceID); err != nil {
			return err
		}
		var err error
		jobs, err = tx.ListReflectionJobs(workspaceID, limit)
		return err
	})
	return jobs, err
}

func (s *Service) EnqueueManualReflection(ctx context.Context, workspaceID string, in ManualReflectionInput) (memory.ReflectionJob, bool, error) {
	summary := strings.TrimSpace(in.Summary)
	if summary == "" {
		return memory.ReflectionJob{}, false, errors.New("请填写反思摘要")
	}
	reqID := strings.TrimSpace(in.RequestID)
	if reqID == "" {
		reqID = id.NewID()
	}
	trigger := in.TriggerType
	if trigger != memory.TriggerUserCorrection && trigger != memory.TriggerReworkToPass && trigger != memory.TriggerRepeatedFailure {
		trigger = memory.TriggerUserCorrection
	}
	dedupe := id.ContentDigestJSON([]any{"manual", trigger, reqID})
	var job memory.ReflectionJob
	var inserted bool
	err := s.db.Write(ctx, func(tx *sqlite.Tx) error {
		enabled, err := tx.WorkspaceReflectionEnabled(workspaceID)
		if err != nil {
			return err
		}
		if !enabled {
			return errors.New("请先在项目设置中启用异步反思抽取")
		}
		job, inserted, err = tx.EnqueueReflectionJob(workspaceID, trigger, dedupe, memory.ReflectionPayload{
			WorkspaceID:    workspaceID,
			ThreadID:       in.ThreadID,
			TaskID:         in.TaskID,
			MessageID:      in.MessageID,
			Summary:        summary,
			CorrectionNote: strings.TrimSpace(in.CorrectionNote),
			Hints:          in.Hints,
			EvidenceRefs:   in.EvidenceRefs,
			ExpectedKind:   in.ExpectedKind,
		})
		return err
	})
	if err == nil && inserted {
		s.NotifyReflection()
	}
	return job, inserted, err
}
