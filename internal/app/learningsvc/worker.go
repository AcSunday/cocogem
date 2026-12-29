package learningsvc

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/AcSunday/cocogem/internal/adapter/embedding"
	domlearn "github.com/AcSunday/cocogem/internal/domain/learning"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	"github.com/AcSunday/cocogem/internal/storage/learningdb"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// ProcessNext executes at most one queued learning job when QuotaWaits, pure
// Token daily budget, and idle cooldown gates permit.
func (s *Service) ProcessNext(ctx context.Context) (bool, error) {
	if s == nil || ctx.Err() != nil {
		return false, nil
	}
	if !s.modelMu.TryLock() {
		return false, nil
	}
	defer s.modelMu.Unlock()
	settings, err := s.fs.LoadSettings()
	if err != nil {
		return false, err
	}
	learner, ok := s.pickLearnerAgent(ctx, settings)
	if !ok {
		return false, nil
	}
	if s.isQuotaPaused(ctx, learner) {
		s.setState("paused_quota")
		return false, nil
	}
	if s.isBudgetPaused(ctx, settings) {
		s.setState("paused_budget")
		return false, nil
	}

	// Leave existing inferred jobs queued until automatic learning resumes.
	explicitOnly := settings.AutoLearningDisabled || !s.isIdle(ctx)
	job, claimed, err := s.db.ClaimNextJob(ctx, explicitOnly)
	if err != nil || !claimed {
		if err == nil {
			s.setState("idle")
		}
		return false, err
	}

	s.learningNow.Store(true)
	s.setState("learning")
	defer func() {
		s.learningNow.Store(false)
		s.setState("idle")
	}()

	var sig domlearn.Signal
	if uErr := json.Unmarshal([]byte(job.PayloadJSON), &sig); uErr != nil {
		_ = s.db.FinishJob(ctx, job.ID, "failed", 0, uErr.Error())
		return true, uErr
	}

	// Re-check dormant shield before spending any tokens.
	if sig.Kind == domlearn.SignalExplicitChat && sig.Summary != "" {
		dk := domlearn.NormalizeDormantKey(domlearn.TypeHabit, domlearn.ScopeGlobal, "", "", sig.Summary)
		if has, _ := s.db.HasDormantKey(ctx, dk); has {
			_ = s.db.FinishJob(ctx, job.ID, "skipped", 0, "dormant_shield")
			return true, nil
		}
	}

	evidence, _, err := s.BuildEvidencePack(ctx, sig)
	if err != nil {
		_ = s.db.FinishJob(ctx, job.ID, "failed", 0, err.Error())
		return true, err
	}
	out, inTok, outTok, err := s.invokeLearner(ctx, learner, evidence)
	totalTok := int(inTok + outTok)
	if inTok > 0 || outTok > 0 {
		_ = s.db.AddDailyUsage(ctx, s.todayKey(), inTok, outTok)
	}
	if err != nil {
		_ = s.db.FinishJob(ctx, job.ID, "failed", totalTok, err.Error())
		return true, err
	}
	if len(out.Items) == 0 {
		// Quiet day (0 output) is explicitly valid and healthy.
		_ = s.db.FinishJob(ctx, job.ID, "succeeded", totalTok, "")
		return true, nil
	}
	applied, applyErr := s.applyAnalysisOutput(ctx, sig, out, settings)
	if applyErr != nil {
		_ = s.db.FinishJob(ctx, job.ID, "failed", totalTok, applyErr.Error())
		return true, applyErr
	}
	_ = s.db.FinishJob(ctx, job.ID, "succeeded", totalTok, "")
	if applied > 0 {
		s.emitUpdated(ctx, sig.RunID, sig.ThreadID)
	}
	return true, nil
}

// Maintain runs 60-day unpinned decay (-> pull_only, never delete), 90-day
// usage rollup, job pruning, vector repack, incremental_vacuum, and optional
// embedding backfill.
func (s *Service) Maintain(ctx context.Context) (learningdb.MaintenanceResult, error) {
	now := s.nowFn()
	// 1. 60-day unpinned decay to pull_only (never auto-delete).
	cutoff := now.AddDate(0, 0, -domlearn.DecayDays)
	entries, err := s.db.ListEntries(ctx, learningdb.ListFilter{
		AllWorkspaces: true,
		Statuses:      []domlearn.Status{domlearn.StatusActive},
	})
	if err == nil {
		decayed := false
		for _, e := range entries {
			if e.Pinned {
				continue
			}
			refTimeStr := e.LastVerifiedAt
			if refTimeStr == "" {
				refTimeStr = e.UpdatedAt
			}
			refTime, pErr := parseFlexTime(refTimeStr)
			if pErr != nil || refTime.IsZero() {
				continue
			}
			if refTime.Before(cutoff) {
				e.Status = domlearn.StatusPullOnly
				e.Activation = domlearn.ActivationQuery
				if _, sErr := s.fs.SaveEntry(e); sErr == nil {
					decayed = true
				}
			}
		}
		if decayed {
			_, _ = s.db.SyncFromFS(ctx, s.fs)
		}
	}

	// 2. 90-day rollup, job pruning, vector repack, incremental_vacuum.
	res, err := s.db.RunMaintenance(ctx, s.fs, now)

	// 3. Best-effort embedding backfill when enabled.
	if settings, sErr := s.fs.LoadSettings(); sErr == nil && settings.Embedding.Enabled && strings.TrimSpace(settings.Embedding.Endpoint) != "" {
		missing, mErr := s.db.EntriesMissingVectors(ctx, settings.Embedding.Model, 64)
		if mErr == nil && len(missing) > 0 {
			texts := make([]string, len(missing))
			for i, item := range missing {
				texts[i] = item.Text
			}
			if vecs, eErr := s.embed.Embed(ctx, settings.Embedding, texts); eErr == nil && len(vecs) == len(missing) {
				epDigest := embedding.EndpointDigest(settings.Embedding)
				_, _ = s.db.CheckEmbeddingMeta(ctx, settings.Embedding.Model, len(vecs[0]), epDigest)
				for i, item := range missing {
					_ = s.db.UpsertVector(ctx, item.ID, item.SHA256, settings.Embedding.Model, vecs[i])
				}
			}
		}
	}
	return res, err
}

func (s *Service) isQuotaPaused(ctx context.Context, learner domws.Agent) bool {
	if s.stateDB == nil {
		return false
	}
	var waits []domtask.ResourceWait
	if err := s.stateDB.Read(ctx, func(tx *store.Tx) error {
		var err error
		waits, err = tx.QuotaWaits("")
		return err
	}); err != nil {
		return true
	}
	for _, w := range waits {
		if learner.ID != "" && w.AgentID == learner.ID {
			return true
		}
		if learner.Executor != "" && w.Provider == learner.Executor {
			return true
		}
		if learner.ID == "" && learner.Executor == "" {
			return true
		}
	}
	return false
}

func (s *Service) isBudgetPaused(ctx context.Context, settings domlearn.LearningSettings) bool {
	if !settings.HasDailyLimit() {
		return false
	}
	usage, err := s.db.DailyUsage(ctx, s.todayKey())
	if err != nil {
		return true
	}
	return usage.InputTokens+usage.OutputTokens >= int64(settings.DailyTokenLimit)
}

func (s *Service) isIdle(ctx context.Context) bool {
	if s.stateDB == nil {
		return true
	}
	var active bool
	var lastFinished time.Time
	err := s.stateDB.Read(ctx, func(tx *store.Tx) error {
		var err error
		active, err = tx.HasActiveRuns()
		if err != nil {
			return err
		}
		lastFinished, err = tx.LastRunFinishedAt()
		return err
	})
	if err != nil || active {
		return false
	}
	if lastFinished.IsZero() {
		return true
	}
	return s.nowFn().Sub(lastFinished) >= s.idleCooldown
}

func (s *Service) setState(state string) {
	s.mu.Lock()
	s.lastState = state
	s.mu.Unlock()
}

func parseFlexTime(raw string) (time.Time, error) {
	if raw == "" {
		return time.Time{}, nil
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t, nil
	}
	return time.Parse(time.RFC3339, raw)
}
