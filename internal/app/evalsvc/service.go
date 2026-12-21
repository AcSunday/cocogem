// Package evalsvc manages versioned local regression suites, isolated runs,
// deterministic grading, and side-by-side batch comparison.
package evalsvc

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/AcSunday/cocogem/internal/app/engine"
	"github.com/AcSunday/cocogem/internal/domain/eval"
	"github.com/AcSunday/cocogem/internal/domain/id"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

type Service struct {
	db      *store.Store
	host    *engine.Engine
	dataDir string
	wake    chan struct{}
	ctrl    *batchControl
	execute func(context.Context, ExecutionInput) (ExecutionOutput, error)
}

func New(db *store.Store, host *engine.Engine, dataDir string) *Service {
	return &Service{
		db:      db,
		host:    host,
		dataDir: dataDir,
		wake:    make(chan struct{}, 1),
		ctrl:    newBatchControl(),
		execute: ExecuteIsolatedCase,
	}
}

// SetExecutor overrides the isolated runner (used by fast deterministic tests/E2E).
func (s *Service) SetExecutor(fn func(context.Context, ExecutionInput) (ExecutionOutput, error)) {
	if fn != nil {
		s.execute = fn
	}
}

func (s *Service) notify() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

type CreateSuiteInput struct {
	Name string `json:"name"`
}

type AddCaseInput struct {
	Title  string            `json:"title"`
	Goal   string            `json:"goal"`
	Files  map[string]string `json:"files,omitempty"`
	Grader eval.GraderSpec   `json:"grader"`
}

type PromoteTaskInput struct {
	TaskID       string          `json:"task_id"`
	Title        string          `json:"title,omitempty"`
	FixturePaths []string        `json:"fixture_paths,omitempty"`
	Grader       eval.GraderSpec `json:"grader"`
}

type StartBatchInput struct {
	RequestID string `json:"request_id"`
	SuiteID   string `json:"suite_id"`
	ProfileID string `json:"profile_id,omitempty"`
	Label     string `json:"label,omitempty"`
	CompareTo string `json:"compare_to,omitempty"`
}

func (s *Service) ListSuites(ctx context.Context, workspaceID string) ([]eval.Suite, error) {
	var out []eval.Suite
	err := s.db.Read(ctx, func(tx *store.Tx) error {
		if _, err := tx.Workspace(workspaceID); err != nil {
			return err
		}
		var err error
		out, err = tx.EvalSuites(workspaceID)
		return err
	})
	return out, err
}

func (s *Service) CreateSuite(ctx context.Context, workspaceID string, in CreateSuiteInput) (eval.Suite, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" || utf8.RuneCountInString(name) > maxSuiteNameChars {
		return eval.Suite{}, errors.New("套件名称不能为空且不超过 120 字")
	}
	now := id.Now()
	suite := eval.Suite{
		ID:          id.NewID(),
		WorkspaceID: workspaceID,
		Name:        name,
		Version:     1,
		Cases:       []eval.Case{},
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	suite.Digest = computeSuiteDigest(suite)
	err := s.db.Write(ctx, func(tx *store.Tx) error {
		if _, err := tx.Workspace(workspaceID); err != nil {
			return err
		}
		return tx.SaveEvalSuite(suite)
	})
	return suite, err
}

func (s *Service) AddCase(ctx context.Context, suiteID string, in AddCaseInput) (eval.Suite, error) {
	title := strings.TrimSpace(in.Title)
	goal := strings.TrimSpace(in.Goal)
	if title == "" || goal == "" {
		return eval.Suite{}, errors.New("请填写用例标题和目标")
	}
	if err := validateGrader(in.Grader); err != nil {
		return eval.Suite{}, err
	}
	contents, digests, err := validateFixtureFiles(in.Files)
	if err != nil {
		return eval.Suite{}, err
	}
	var updated eval.Suite
	err = s.db.Write(ctx, func(tx *store.Tx) error {
		suite, err := tx.EvalSuite(suiteID)
		if err != nil {
			return err
		}
		if len(suite.Cases) >= maxSuiteCases {
			return errors.New("单个套件最多包含 50 个用例")
		}
		prevDigest := suite.Digest
		newCase := eval.Case{
			ID:     id.NewID(),
			Title:  title,
			Goal:   goal,
			Files:  digests,
			Grader: in.Grader,
		}
		suite.Cases = append(suite.Cases, newCase)
		suite.Version++
		suite.UpdatedAt = id.Now()
		suite.Digest = computeSuiteDigest(suite)
		if err := writeSuiteSnapshot(s.dataDir, suite, map[string]map[string][]byte{newCase.ID: contents}, prevDigest); err != nil {
			return err
		}
		if err := tx.SaveEvalSuite(suite); err != nil {
			return err
		}
		updated = suite
		return nil
	})
	return updated, err
}

func (s *Service) PromoteTask(ctx context.Context, suiteID string, in PromoteTaskInput) (eval.Suite, error) {
	if strings.TrimSpace(in.TaskID) == "" {
		return eval.Suite{}, errors.New("请选择要纳入回归的任务")
	}
	if err := validateGrader(in.Grader); err != nil {
		return eval.Suite{}, err
	}
	var updated eval.Suite
	err := s.db.Write(ctx, func(tx *store.Tx) error {
		suite, err := tx.EvalSuite(suiteID)
		if err != nil {
			return err
		}
		if len(suite.Cases) >= maxSuiteCases {
			return errors.New("单个套件最多包含 50 个用例")
		}
		tk, err := tx.Task(in.TaskID)
		if err != nil {
			return err
		}
		if tk.WorkspaceID != suite.WorkspaceID {
			return errors.New("只能从当前项目导入任务")
		}
		rev, err := tx.TaskRevision(tk.ID, tk.CurrentRevision)
		if err != nil {
			return err
		}
		ws, err := tx.Workspace(suite.WorkspaceID)
		if err != nil {
			return err
		}
		contents, digests, err := readWorkspaceFiles(ws.Root, in.FixturePaths)
		if err != nil {
			return err
		}
		title := strings.TrimSpace(in.Title)
		if title == "" {
			title = tk.Title
		}
		if title == "" {
			title = "任务回归用例"
		}
		goal := rev.Goal
		if goal == "" {
			goal = tk.Title
		}
		var originRunID string
		if lastRun, err := tx.LatestTaskRun(tk.ID); err == nil {
			originRunID = lastRun.ID
		}
		prevDigest := suite.Digest
		newCase := eval.Case{
			ID:           id.NewID(),
			Title:        title,
			Goal:         goal,
			OriginTaskID: tk.ID,
			OriginRunID:  originRunID,
			Files:        digests,
			Grader:       in.Grader,
		}
		suite.Cases = append(suite.Cases, newCase)
		suite.Version++
		suite.UpdatedAt = id.Now()
		suite.Digest = computeSuiteDigest(suite)
		if err := writeSuiteSnapshot(s.dataDir, suite, map[string]map[string][]byte{newCase.ID: contents}, prevDigest); err != nil {
			return err
		}
		if err := tx.SaveEvalSuite(suite); err != nil {
			return err
		}
		updated = suite
		return nil
	})
	return updated, err
}

func (s *Service) ListBatches(ctx context.Context, workspaceID string) ([]eval.Batch, error) {
	var out []eval.Batch
	err := s.db.Read(ctx, func(tx *store.Tx) error {
		if _, err := tx.Workspace(workspaceID); err != nil {
			return err
		}
		var err error
		out, err = tx.EvalBatches(workspaceID)
		return err
	})
	return out, err
}

func (s *Service) GetBatch(ctx context.Context, batchID string) (eval.Batch, error) {
	var out eval.Batch
	err := s.db.Read(ctx, func(tx *store.Tx) error {
		var err error
		out, err = tx.EvalBatch(batchID)
		return err
	})
	return out, err
}

func (s *Service) StartBatch(ctx context.Context, workspaceID string, in StartBatchInput) (eval.Batch, error) {
	if strings.TrimSpace(in.SuiteID) == "" {
		return eval.Batch{}, errors.New("请选择回归套件")
	}
	reqID := strings.TrimSpace(in.RequestID)
	if reqID == "" {
		reqID = id.NewID()
	}
	profileID := strings.TrimSpace(in.ProfileID)
	label := strings.TrimSpace(in.Label)
	compareTo := strings.TrimSpace(in.CompareTo)
	reqDigest := id.ContentDigestJSON([]any{workspaceID, in.SuiteID, profileID, label, compareTo})
	var batch eval.Batch
	err := s.db.Write(ctx, func(tx *store.Tx) error {
		if existingID, err := tx.EvalRequest(workspaceID, reqID, reqDigest); err != nil {
			return err
		} else if existingID != "" {
			batch, err = tx.EvalBatch(existingID)
			return err
		}
		suite, err := tx.EvalSuite(in.SuiteID)
		if err != nil {
			return err
		}
		if suite.WorkspaceID != workspaceID {
			return errors.New("套件不属于当前项目")
		}
		if len(suite.Cases) == 0 {
			return errors.New("套件至少需要一个用例才能运行")
		}
		var member domws.Agent
		if profileID != "" {
			member, err = tx.WorkspaceAgent(workspaceID, profileID)
			if err != nil || member.Disabled {
				return errors.New("请选择当前项目内的可用成员")
			}
		} else {
			members, err := tx.Agents(workspaceID)
			if err != nil {
				return err
			}
			for _, a := range members {
				if !a.Disabled {
					member = a
					break
				}
			}
			if member.ID == "" {
				return errors.New("当前项目没有可用成员")
			}
		}
		now := id.Now()
		assignments := make([]eval.Assignment, len(suite.Cases))
		for i, c := range suite.Cases {
			assignments[i] = eval.Assignment{
				CaseID:    c.ID,
				CaseTitle: c.Title,
				Status:    "pending",
			}
		}
		batch = eval.Batch{
			ID:          id.NewID(),
			WorkspaceID: workspaceID,
			SuiteID:     suite.ID,
			SuiteDigest: suite.Digest,
			Generation:  1,
			State:       "queued",
			ProfileID:   member.ID,
			Executor:    member.Executor,
			Model:       member.Model,
			Label:       label,
			CompareTo:   compareTo,
			Total:       len(assignments),
			Assignments: assignments,
			CreatedAt:   now,
			UpdatedAt:   now,
		}
		if err := tx.InsertEvalBatch(batch, reqID, reqDigest); err != nil {
			if strings.Contains(err.Error(), "UNIQUE constraint failed: eval_batches") {
				return store.ErrEvalConflict
			}
			return err
		}
		return nil
	})
	if err == nil {
		s.notify()
	}
	return batch, err
}

func (s *Service) CancelBatch(ctx context.Context, batchID string) (eval.Batch, error) {
	var out eval.Batch
	err := s.db.Write(ctx, func(tx *store.Tx) error {
		b, err := tx.EvalBatch(batchID)
		if err != nil {
			return err
		}
		if b.State == "queued" {
			now := id.Now()
			b.State = "canceled"
			b.UpdatedAt = now
			b.FinishedAt = now
			for i := range b.Assignments {
				b.Assignments[i].Status = "canceled"
				b.Assignments[i].Reason = "batch_canceled"
			}
			if err := tx.SaveEvalBatch(&b); err != nil {
				return err
			}
		}
		out = b
		return nil
	})
	if err == nil {
		s.ctrl.cancel(batchID)
	}
	return out, err
}

func (s *Service) Compare(ctx context.Context, baselineID, candidateID string) (eval.BatchComparison, error) {
	var baseline, candidate eval.Batch
	err := s.db.Read(ctx, func(tx *store.Tx) error {
		var err error
		if baseline, err = tx.EvalBatch(baselineID); err != nil {
			return err
		}
		candidate, err = tx.EvalBatch(candidateID)
		return err
	})
	if err != nil {
		return eval.BatchComparison{}, err
	}
	return CompareBatches(baseline, candidate)
}
