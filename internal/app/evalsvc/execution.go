package evalsvc

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/AcSunday/cocogem/internal/app/admission"
	"github.com/AcSunday/cocogem/internal/app/engine"
	"github.com/AcSunday/cocogem/internal/app/permissionsvc"
	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	"github.com/AcSunday/cocogem/internal/security/pathscope"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/worktree"
)

// ExecutionInput supplies the isolated sandbox inputs for one regression case.
type ExecutionInput struct {
	Dir         string
	ProjectDir  string
	CaseID      string
	Goal        string
	Member      domws.Agent
	SkillIDs    []string
	Runtime     domws.RuntimePolicy
	Host        *engine.Engine
	RequestSeed string
}

// ExecutionOutput captures isolated run telemetry without touching production tables.
type ExecutionOutput struct {
	RunID         string
	TaskID        string
	ProjectDir    string
	OutputText    string
	Attempts      int
	ReworkCount   int
	InputTokens   int64
	OutputTokens  int64
	TotalTokens   int64
	WallMS        int64
	DeliveryHash  string
	FailureReason string
}

// ExecuteIsolatedCase runs one regression case inside its own SQLite DB and copied
// fixture directory via admission.StartTaskRun, guaranteeing zero production-table writes.
func ExecuteIsolatedCase(ctx context.Context, in ExecutionInput) (ExecutionOutput, error) {
	if in.Host == nil {
		return ExecutionOutput{}, errors.New("evaluation host engine is unavailable")
	}
	if err := os.MkdirAll(in.Dir, 0700); err != nil {
		return ExecutionOutput{}, err
	}
	if resolved, err := filepath.EvalSymlinks(in.Dir); err == nil {
		in.Dir = resolved
	}
	projectDir := filepath.Join(in.Dir, "project")
	if err := os.RemoveAll(projectDir); err != nil {
		return ExecutionOutput{}, err
	}
	if err := os.MkdirAll(projectDir, 0700); err != nil {
		return ExecutionOutput{}, err
	}
	if in.ProjectDir != "" {
		if err := copyDirNoSymlink(in.ProjectDir, projectDir); err != nil && !os.IsNotExist(err) {
			return ExecutionOutput{}, err
		}
	}

	dbPath := filepath.Join(in.Dir, "state.sqlite")
	db, err := store.Open(dbPath)
	if err != nil {
		return ExecutionOutput{}, err
	}
	defer db.Close()

	runtime := in.Runtime
	if runtime.RunTimeoutSeconds <= 0 {
		runtime.RunTimeoutSeconds = 240
	}
	if runtime.StepTimeoutSeconds <= 0 {
		runtime.StepTimeoutSeconds = 180
	}
	perms := permissionsvc.NewWithDefaults(db, runtime)
	perms.Skills = in.Host.Skills
	tasks := tasksvc.New(db, perms)
	admit := admission.New(db, perms, tasks, in.Host.Skills)

	wsID := "eval-ws-" + domid.NewID()
	agent := in.Member
	agent.ID = "eval-member-" + domid.NewID()
	agent.WorkspaceID = wsID
	agent.Revision = 1
	if agent.Handle == "" {
		agent.Handle = "eval"
	}
	if agent.DisplayName == "" {
		agent.DisplayName = "回归执行成员"
	}
	now := domid.Now()
	if err := db.Write(ctx, func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(domws.Workspace{ID: wsID, Name: "Eval " + in.CaseID, Root: projectDir, Revision: 1, CreatedAt: now}); err != nil {
			return err
		}
		if err := tx.SaveAgent(agent); err != nil {
			return err
		}
		settings, err := tx.Settings()
		if err != nil {
			return err
		}
		settings.DefaultCoordinatorID = agent.ID
		settings.ExecutionMode = domperm.ExecutionWorkspaceAutonomous
		autoOff := false
		settings.AutoApplyOnAccept = &autoOff
		settings.AutoCommitOnAccept = &autoOff
		if in.SkillIDs != nil {
			settings.SkillIDs = in.SkillIDs
		}
		settings.Revision++
		if err := tx.SaveSettings(settings); err != nil {
			return err
		}
		return nil
	}); err != nil {
		return ExecutionOutput{}, err
	}
	defer func() {
		_ = db.Write(context.WithoutCancel(ctx), func(tx *store.Tx) error {
			return tx.SealExecutionSessionsForWorkspace(wsID)
		})
	}()

	isolated := &engine.Engine{
		Store:           db,
		Executions:      worktree.New(db, filepath.Join(in.Dir, "executions"), "eval"),
		Skills:          in.Host.Skills,
		Tools:           in.Host.Tools,
		Permissions:     perms,
		Tasks:           tasks,
		AllowedRoots:    []string{projectDir},
		AllowedModels:   in.Host.AllowedModels,
		Runners:         in.Host.Runners,
		Fallback:        in.Host.Fallback,
		Adapters:        in.Host.Adapters,
		Web:             in.Host.Web,
		NativeProxy:     in.Host.NativeProxy,
		MaxParallelRuns: 1,
	}
	isolated.ApplyRuntimePolicy(runtime)

	view, err := tasks.CreateUserTask(ctx, tasksvc.CreateTaskInput{
		WorkspaceID:     wsID,
		RequestID:       "eval:" + in.RequestSeed + ":" + in.CaseID,
		SourceMessageID: "eval:" + in.RequestSeed + ":" + in.CaseID,
		Goal:            in.Goal,
		OwnerMemberID:   agent.ID,
		AcceptedBy:      "user",
	})
	if err != nil {
		return ExecutionOutput{}, err
	}
	started := time.Now()
	run, err := admit.StartTaskRun(ctx, view.Task.ID, admission.SubmitOptions{
		ModelAvailable: true,
		AllowedModels:  isolated.AllowedModels,
	})
	if err != nil {
		return ExecutionOutput{}, err
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	if err := isolated.Start(runCtx); err != nil {
		return ExecutionOutput{}, err
	}
	defer func() {
		cancel()
		isolated.Wait()
	}()

	var finalRun domexec.Run
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := db.Read(ctx, func(tx *store.Tx) error {
			var rErr error
			finalRun, rErr = tx.Run(run.ID)
			return rErr
		}); err != nil {
			return ExecutionOutput{}, err
		}
		if finalRun.Status == "succeeded" || finalRun.Status == "failed" || finalRun.Status == "canceled" || finalRun.Status == "interrupted" {
			break
		}
		select {
		case <-ctx.Done():
			return ExecutionOutput{}, ctx.Err()
		case <-ticker.C:
		}
	}

	out := ExecutionOutput{
		RunID:      finalRun.ID,
		TaskID:     view.Task.ID,
		ProjectDir: projectDir,
		WallMS:     time.Since(started).Milliseconds(),
	}
	if finalRun.Status != "succeeded" {
		out.FailureReason = finalRun.Error
		if out.FailureReason == "" {
			out.FailureReason = finalRun.Status
		}
	}
	if err := db.Read(ctx, func(tx *store.Tx) error {
		steps, err := tx.Steps(finalRun.ID)
		if err != nil {
			return err
		}
		for _, s := range steps {
			atts, err := tx.StepAttempts(s.ID)
			if err != nil {
				return err
			}
			out.Attempts += len(atts)
			for _, a := range atts {
				out.InputTokens += a.InputTokens
				out.OutputTokens += a.OutputTokens
			}
			if s.ReviewVerdict == "changes_requested" {
				out.ReworkCount++
			}
		}
		out.TotalTokens = out.InputTokens + out.OutputTokens
		msgs, err := tx.Messages(finalRun.ThreadID)
		if err != nil {
			return err
		}
		var parts []string
		for _, m := range msgs {
			if m.RunID == finalRun.ID && m.Role == "assistant" && m.Status == "completed" {
				if text := strings.TrimSpace(m.Content); text != "" {
					parts = append(parts, text)
				}
			}
		}
		if finalRun.ExecutionRef != "" {
			if candidate, err := tx.Execution(finalRun.ExecutionRef); err == nil && candidate.Path != "" {
				if resolved, err := filepath.EvalSymlinks(candidate.Path); err == nil {
					if execBase, err := filepath.EvalSymlinks(filepath.Join(in.Dir, "executions")); err == nil && pathscope.ScopeContains(execBase, resolved) {
						out.ProjectDir = resolved
					}
				}
			}
		}
		out.OutputText = strings.Join(parts, "\n\n")
		out.DeliveryHash = domid.ContentDigestString(out.OutputText)
		return nil
	}); err != nil {
		return ExecutionOutput{}, err
	}
	return out, nil
}
