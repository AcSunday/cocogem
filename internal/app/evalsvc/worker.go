package evalsvc

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/AcSunday/cocogem/internal/domain/eval"
	"github.com/AcSunday/cocogem/internal/domain/id"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

type batchControl struct {
	mu       sync.Mutex
	cancels  map[string]context.CancelFunc
	canceled map[string]bool
}

func newBatchControl() *batchControl {
	return &batchControl{cancels: map[string]context.CancelFunc{}, canceled: map[string]bool{}}
}

func (c *batchControl) track(batchID string, cancel context.CancelFunc) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.canceled[batchID] {
		cancel()
		return true
	}
	c.cancels[batchID] = cancel
	return false
}

func (c *batchControl) done(batchID string) {
	c.mu.Lock()
	delete(c.cancels, batchID)
	delete(c.canceled, batchID)
	c.mu.Unlock()
}

func (c *batchControl) cancel(batchID string) {
	c.mu.Lock()
	c.canceled[batchID] = true
	fn := c.cancels[batchID]
	c.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func truncatePreview(s string, maxChars int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= maxChars {
		return s
	}
	return string([]rune(s)[:maxChars]) + "…"
}

func (s *Service) Start(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		for {
			processed, err := s.ProcessOne(ctx)
			if err != nil || !processed {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		case <-ticker.C:
		}
	}
}

// Recover transitions any batches left running across a server restart to incomplete.
func (s *Service) Recover(ctx context.Context) (int, error) {
	var count int
	err := s.db.Write(ctx, func(tx *store.Tx) error {
		var rErr error
		count, rErr = tx.RecoverInterruptedEvalBatches()
		return rErr
	})
	return count, err
}

// ProcessOne claims and executes at most one queued regression batch.
func (s *Service) ProcessOne(ctx context.Context) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	var batch eval.Batch
	var suite eval.Suite
	var member domws.Agent
	var runtime domws.RuntimePolicy
	var skillIDs []string
	var claimed bool
	if err := s.db.Write(ctx, func(tx *store.Tx) error {
		var err error
		batch, claimed, err = tx.ClaimNextEvalBatch()
		if err != nil || !claimed {
			return err
		}
		suite, err = tx.EvalSuite(batch.SuiteID)
		if err != nil {
			return err
		}
		settings, err := tx.Settings()
		if err != nil {
			return err
		}
		runtime = settings.RuntimePolicy
		skillIDs = settings.SkillIDs
		if batch.ProfileID != "" {
			if a, err := tx.WorkspaceAgent(batch.WorkspaceID, batch.ProfileID); err == nil {
				member = a
			}
		}
		if member.ID == "" {
			members, err := tx.Agents(batch.WorkspaceID)
			if err == nil {
				for _, a := range members {
					if !a.Disabled {
						member = a
						break
					}
				}
			}
		}
		return nil
	}); err != nil || !claimed {
		return false, err
	}

	batchCtx, cancel := context.WithCancel(ctx)
	var canceled bool
	if s.ctrl.track(batch.ID, cancel) {
		canceled = true
	}
	defer func() {
		cancel()
		s.ctrl.done(batch.ID)
	}()

	if member.ID == "" {
		now := id.Now()
		batch.State = "failed"
		batch.Error = "no_enabled_member"
		batch.UpdatedAt = now
		batch.FinishedAt = now
		for i := range batch.Assignments {
			batch.Assignments[i].Status = "environment_error"
			batch.Assignments[i].Reason = "no_enabled_member"
		}
		return true, s.saveBatch(context.WithoutCancel(ctx), &batch)
	}

	caseByID := make(map[string]eval.Case, len(suite.Cases))
	for _, c := range suite.Cases {
		caseByID[c.ID] = c
	}

	var passed, failed, totalRework int
	var totalTokens, totalWall int64

	for i := range batch.Assignments {
		if canceled || batchCtx.Err() != nil {
			canceled = true
			batch.Assignments[i].Status = "canceled"
			batch.Assignments[i].Reason = "batch_canceled"
			continue
		}
		a := &batch.Assignments[i]
		c, ok := caseByID[a.CaseID]
		if !ok {
			a.Status = "grader_error"
			a.Reason = "missing_case_snapshot"
			failed++
			continue
		}
		a.Status = "running"
		batch.UpdatedAt = id.Now()
		if err := s.saveBatch(context.WithoutCancel(ctx), &batch); err != nil {
			return true, err
		}

		snapDir := caseSnapshotDir(s.dataDir, batch.SuiteID, batch.SuiteDigest, c.ID)
		runDir := filepath.Join(s.dataDir, "eval", "runs", batch.ID, c.ID)
		execOut, execErr := s.execute(batchCtx, ExecutionInput{
			Dir:         runDir,
			ProjectDir:  snapDir,
			CaseID:      c.ID,
			Goal:        c.Goal,
			Member:      member,
			SkillIDs:    skillIDs,
			Runtime:     runtime,
			Host:        s.host,
			RequestSeed: batch.ID,
		})
		if batchCtx.Err() != nil {
			canceled = true
			a.Status = "canceled"
			a.Reason = "batch_canceled"
			continue
		}
		a.RunID = execOut.RunID
		a.TaskID = execOut.TaskID
		a.Attempts = execOut.Attempts
		a.ReworkCount = execOut.ReworkCount
		a.InputTokens = execOut.InputTokens
		a.OutputTokens = execOut.OutputTokens
		a.TotalTokens = execOut.TotalTokens
		a.WallMS = execOut.WallMS
		a.DeliveryDigest = execOut.DeliveryHash
		a.OutputPreview = truncatePreview(execOut.OutputText, 300)

		totalTokens += a.TotalTokens
		totalWall += a.WallMS
		totalRework += a.ReworkCount

		if execErr != nil {
			a.Status = "environment_error"
			a.Reason = execErr.Error()
			failed++
		} else {
			gradeStart := time.Now()
			projectDir := execOut.ProjectDir
			if projectDir == "" {
				projectDir = snapDir
			}
			grade := GradeCase(batchCtx, projectDir, execOut.OutputText, c.Grader)
			if batchCtx.Err() != nil {
				canceled = true
				a.Status = "canceled"
				a.Reason = "batch_canceled"
				continue
			}
			a.GradingMS = time.Since(gradeStart).Milliseconds()
			a.Checks = grade.Checks
			a.Status = grade.State
			a.Reason = grade.Reason
			if a.Status != "passed" && execOut.FailureReason != "" {
				if a.Reason == "" {
					a.Reason = execOut.FailureReason
				} else {
					a.Reason = a.Reason + " (" + execOut.FailureReason + ")"
				}
			}
			if a.Status == "passed" {
				passed++
			} else {
				failed++
			}
		}

		batch.Passed = passed
		batch.Failed = failed
		batch.TotalTokens = totalTokens
		batch.TotalWallMS = totalWall
		batch.TotalRework = totalRework
		batch.UpdatedAt = id.Now()
		if err := s.saveBatch(context.WithoutCancel(ctx), &batch); err != nil {
			return true, err
		}
	}

	now := id.Now()
	batch.Passed = passed
	batch.Failed = failed
	batch.TotalTokens = totalTokens
	batch.TotalWallMS = totalWall
	batch.TotalRework = totalRework
	batch.UpdatedAt = now
	batch.FinishedAt = now
	switch {
	case canceled:
		batch.State = "canceled"
	case failed > 0:
		batch.State = "failed"
	default:
		batch.State = "succeeded"
	}
	return true, s.saveBatch(context.WithoutCancel(ctx), &batch)
}

func (s *Service) saveBatch(ctx context.Context, b *eval.Batch) error {
	return s.db.Write(ctx, func(tx *store.Tx) error {
		return tx.SaveEvalBatch(b)
	})
}
