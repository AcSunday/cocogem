package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/app/admission"
	"github.com/AcSunday/cocogem/internal/app/permissionsvc"
	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/testutil"
	toolexec "github.com/AcSunday/cocogem/internal/tool/exec"
	"github.com/AcSunday/cocogem/internal/worktree"
)

func hasToolDef(tools []contract.Tool, name string) bool {
	return slices.ContainsFunc(tools, func(tool contract.Tool) bool { return tool.Name == name })
}

func reviewTestJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func managedClaudeChecker() sessionChecker {
	return sessionChecker{
		adapter: contract.AdapterInfo{
			ID: "claude", Supported: true, Installed: true, Version: "2.1.318",
			Identity: "claude-v1", Adapter: "claude-stream-json",
			Capabilities: []string{"stream_json", "managed_session", "session_resume_ack=supported"},
		},
		connection: contract.ConnectionInfo{ResolvedModel: "claude-actual", Identity: "claude-provider"},
	}
}

func seedSharedGitRepo(t *testing.T, withGoMod bool) string {
	t.Helper()
	repoRoot, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	runGitWorkflowTest(t, repoRoot, "init", "--initial-branch=main")
	if withGoMod {
		if err := os.WriteFile(filepath.Join(repoRoot, "go.mod"), []byte("module example.test/sharedreview\n\ngo 1.20\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(repoRoot, "main.go"), []byte("package main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGitWorkflowTest(t, repoRoot, "add", ".")
	runGitWorkflowTest(t, repoRoot, "commit", "-m", "initial")
	return repoRoot
}

func denyNextPendingPermission(db *store.Store, svc *tasksvc.Service, threadID, wantCallID, wantRisk string) <-chan error {
	done := make(chan error, 1)
	go func() {
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			var pending []domperm.ToolPermissionRequest
			_ = db.Read(context.Background(), func(tx *store.Tx) error {
				var err error
				pending, err = tx.PendingPreApprovalsOrRequests(threadID)
				return err
			})
			for _, req := range pending {
				if req.ToolCallID != wantCallID {
					continue
				}
				if wantRisk != "" && req.Risk != wantRisk {
					done <- fmt.Errorf("pending request %s risk = %q, want %q", wantCallID, req.Risk, wantRisk)
					return
				}
				_, err := svc.Perms().DecidePermissionRequest(context.Background(), req.ID, req.Revision, permissionsvc.DecisionInput{
					Decision:  domperm.DecisionDeny,
					RequestID: "deny-" + wantCallID,
				})
				done <- err
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		done <- fmt.Errorf("timed out waiting for pending permission request %s", wantCallID)
	}()
	return done
}

func TestReviewAndQAStepsStayWritableOnOversizedNonGitWorkspace(t *testing.T) {
	for _, role := range []string{"qa", "reviewer", "critic"} {
		t.Run(role, func(t *testing.T) {
			db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			run := seedRun(t, db)
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			big, err := os.Create(filepath.Join(root, "oversized.bin"))
			if err != nil {
				t.Fatal(err)
			}
			if err := big.Truncate(33 << 20); err != nil {
				big.Close()
				t.Fatal(err)
			}
			if err := big.Close(); err != nil {
				t.Fatal(err)
			}
			enableExecutor(t, db, &run, "claude")
			var reviewStepID string
			if err := db.Write(t.Context(), func(tx *store.Tx) error {
				ws, err := tx.Workspace(run.WorkspaceID)
				if err != nil {
					return err
				}
				ws.Root = root
				if err := tx.SaveWorkspace(ws); err != nil {
					return err
				}
				current, err := tx.Run(run.ID)
				if err != nil {
					return err
				}
				current.Workspace = ws
				current.WriteBranch = false
				current.RequestedExecutionMode = domperm.ExecutionWorkspaceAutonomous
				current.EffectiveExecutionMode = domperm.ExecutionWorkspaceAutonomous
				current.PermissionEpoch = 1
				if err := tx.SaveRun(current); err != nil {
					return err
				}
				steps, err := tx.Steps(run.ID)
				if err != nil {
					return err
				}
				steps[0].Role = role
				steps[0].ReadOnly = false
				reviewStepID = steps[0].ID
				return tx.SaveStep(steps[0])
			}); err != nil {
				t.Fatal(err)
			}

			probeName := role + "_probe_test.txt"
			probeBody := "written directly by " + role + "\n"
			var capturedReq contract.Request
			runner := &testRunner{run: func(ctx context.Context, request contract.Request, attempt int, execute contract.Execute, observe contract.Observe) error {
				capturedReq = request
				if _, err := execute(ctx, "write_file", reviewTestJSON(t, map[string]any{"path": probeName, "content": probeBody})); err != nil {
					return fmt.Errorf("write_file failed for %s: %w", role, err)
				}
				return observe("text", map[string]any{"text": "已直接编写测试探针并完成验证。"})
			}}
			execBase := filepath.Join(t.TempDir(), "executions")
			engine := Engine{
				Store:      db,
				Executions: worktree.New(db, execBase, "engine-owner"),
				Runners:    map[string]contract.Runner{"claude": runner},
				Web:        testutil.Web{},
			}
			ctx, cancel := context.WithCancel(t.Context())
			if err := engine.Start(ctx); err != nil {
				cancel()
				t.Fatal(err)
			}
			result := awaitRun(t, db, run.ID)
			cancel()
			engine.Wait()

			if result.Status != "succeeded" {
				t.Fatalf("%s run status=%s err=%q", role, result.Status, result.Error)
			}
			if capturedReq.ReadOnly {
				t.Fatalf("expected request.ReadOnly=false for %s on oversized non-git workspace", role)
			}
			if filepath.Clean(capturedReq.WorkspaceRoot) != filepath.Clean(root) {
				t.Fatalf("WorkspaceRoot = %q, want bound root %q", capturedReq.WorkspaceRoot, root)
			}
			for _, needed := range []string{"write_file", "patch_file", "run_command", "run_test"} {
				if !hasToolDef(capturedReq.Tools, needed) {
					t.Fatalf("expected tool %q to be enabled for %s", needed, role)
				}
			}
			for _, neededNative := range []string{"Write", "Edit", "Bash"} {
				if !slices.Contains(capturedReq.NativeTools, neededNative) {
					t.Fatalf("expected native tool %q to be enabled for %s, got %v", neededNative, role, capturedReq.NativeTools)
				}
			}
			gotBytes, err := os.ReadFile(filepath.Join(root, probeName))
			if err != nil || string(gotBytes) != probeBody {
				t.Fatalf("written test file in workspace root = %q (%v), want %q", string(gotBytes), err, probeBody)
			}
			if matches, err := filepath.Glob(filepath.Join(execBase, "verify-*")); err != nil || len(matches) != 0 {
				t.Fatalf("unexpected verify_dir directories created: %v (err=%v)", matches, err)
			}
			if err := db.Read(t.Context(), func(tx *store.Tx) error {
				steps, err := tx.Steps(run.ID)
				if err != nil {
					return err
				}
				if len(steps) != 1 || steps[0].ReadOnly {
					t.Fatalf("persisted %s step ReadOnly=%v, want false", role, steps)
				}
				events, err := tx.Events(run.ID, 0)
				if err != nil {
					return err
				}
				for _, ev := range events {
					if ev.Type == "step_started" && ev.StepID == reviewStepID {
						var st domexec.Step
						_ = json.Unmarshal(ev.Data, &st)
						if st.ReadOnly {
							t.Fatalf("step_started event unexpectedly carried ReadOnly=true")
						}
					}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestReviewAndQAStepsWriteTestAndResumeInSharedCandidateWorktree(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary unavailable")
	}
	for _, role := range []string{"qa", "reviewer", "critic"} {
		t.Run(role, func(t *testing.T) {
			db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()

			repoRoot := seedSharedGitRepo(t, true)
			outsideDir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}

			run := seedRun(t, db)
			enableExecutor(t, db, &run, "claude")
			svc := tasksvc.New(db, nil)
			created, err := svc.CreateTask(t.Context(), tasksvc.CreateTaskInput{
				WorkspaceID: run.WorkspaceID, ThreadID: run.ThreadID,
				Goal: "implement feature and verify in shared candidate", SourceMessageID: "source-message", AcceptedBy: "user",
			})
			if err != nil {
				t.Fatal(err)
			}
			var authorStepID, reviewStepID string
			if err := db.Write(t.Context(), func(tx *store.Tx) error {
				ws, err := tx.Workspace(run.WorkspaceID)
				if err != nil {
					return err
				}
				ws.Root = repoRoot
				if err := tx.SaveWorkspace(ws); err != nil {
					return err
				}
				current, err := tx.Run(run.ID)
				if err != nil {
					return err
				}
				current.Workspace = ws
				current.TaskID = created.Task.ID
				current.TaskRevision = created.Task.CurrentRevision
				current.BudgetAccountID = created.Budget.ID
				current.WriteBranch = true
				if err := svc.Perms().EnsureRunAuthorization(tx, &current, "test-auth"); err != nil {
					return err
				}
				if err := tx.SaveRun(current); err != nil {
					return err
				}
				steps, err := tx.Steps(run.ID)
				if err != nil {
					return err
				}
				steps[0].Role = "engineer"
				steps[0].ReadOnly = false
				authorStepID = steps[0].ID
				if err := tx.SaveStep(steps[0]); err != nil {
					return err
				}
				reviewer := current.Agents[1]
				reviewStep := domexec.Step{
					ID: domid.NewID(), RunID: current.ID, AgentID: reviewer.ID, AgentName: reviewer.DisplayName,
					Role: role, Instruction: "编写并执行补充测试，验证候选修改。",
					DependsOn: []string{authorStepID}, FromStepID: authorStepID, FromAgentID: steps[0].AgentID,
					Kind: "relay", Status: "pending", ReadOnly: false,
				}
				reviewStepID = reviewStep.ID
				if err := tx.SaveStep(reviewStep); err != nil {
					return err
				}
				reviewRound2 := domexec.Step{
					ID: domid.NewID(), RunID: current.ID, AgentID: reviewer.ID, AgentName: reviewer.DisplayName,
					Role: role, Instruction: "复查补充测试并确认收敛。",
					DependsOn: []string{reviewStepID}, FromStepID: reviewStepID, FromAgentID: reviewer.ID,
					Kind: "relay", Status: "pending", ReadOnly: false,
				}
				return tx.SaveStep(reviewRound2)
			}); err != nil {
				t.Fatal(err)
			}

			execBase := filepath.Join(t.TempDir(), "executions")
			execMgr := worktree.New(db, execBase, "engine-owner")

			var authorReq, reviewReq, reviewRound2Req contract.Request
			var runTestExecuted bool
			reviewCalls := 0
			testFile := role + "_added_test.go"
			testBody := "package main\n\nimport \"testing\"\n\nfunc TestFeature(t *testing.T) {\n\tif Feature() != 2 {\n\t\tt.Fatalf(\"got %d, want 2\", Feature())\n\t}\n}\n"

			runner := &testRunner{run: func(ctx context.Context, request contract.Request, attempt int, execute contract.Execute, observe contract.Observe) error {
				if strings.Contains(request.System, "Current role=engineer") {
					authorReq = request
					if _, err := execute(ctx, "write_file", reviewTestJSON(t, map[string]any{
						"path":    "feature.go",
						"content": "package main\n\nfunc Feature() int { return 1 }\n",
					})); err != nil {
						return err
					}
					if err := observe("native_session", map[string]any{"session_id": "author-sess-1", "mode": request.SessionMode}); err != nil {
						return err
					}
					return observe("text", map[string]any{"text": "功能实现完成。"})
				}
				reviewCalls++
				if reviewCalls == 1 {
					reviewReq = request
					if _, err := execute(ctx, "write_file", reviewTestJSON(t, map[string]any{"path": testFile, "content": testBody})); err != nil {
						return fmt.Errorf("%s write_file failed: %w", role, err)
					}
					readOut, err := execute(ctx, "read_file", reviewTestJSON(t, map[string]any{"path": "feature.go"}))
					if err != nil {
						return fmt.Errorf("%s read_file failed: %w", role, err)
					}
					var readMeta struct {
						SHA256 string `json:"sha256"`
					}
					if err := json.Unmarshal([]byte(readOut), &readMeta); err != nil || readMeta.SHA256 == "" {
						return fmt.Errorf("read_file missing sha256: %s (%v)", readOut, err)
					}
					if _, err := execute(ctx, "patch_file", reviewTestJSON(t, map[string]any{
						"path":            "feature.go",
						"expected_sha256": readMeta.SHA256,
						"old_text":        "return 1",
						"new_text":        "return 2",
					})); err != nil {
						return fmt.Errorf("%s patch_file failed: %w", role, err)
					}
					if _, err := execute(ctx, "run_test", reviewTestJSON(t, map[string]any{"toolchain": "go", "kind": "test"})); err != nil {
						if runtime.GOOS != "darwin" && errors.Is(err, toolexec.ErrSandboxUnavailable) {
							runTestExecuted = false
						} else {
							return fmt.Errorf("%s run_test failed: %w", role, err)
						}
					} else {
						runTestExecuted = true
					}

					if request.AuthorizeNative == nil {
						return errors.New("expected non-nil AuthorizeNative callback")
					}
					insideTarget := filepath.Join(request.WorkspaceRoot, "native_probe.go")
					insideDecision, err := request.AuthorizeNative(ctx, contract.NativePermissionRequest{
						CallID: "native-inside-" + role, Name: "Write",
						Input:    reviewTestJSON(t, map[string]any{"file_path": insideTarget, "content": "probe"}),
						Resource: insideTarget, Origin: domperm.OriginNative, Adapter: "claude", Action: "write",
					})
					if err != nil || !insideDecision.Allow || insideDecision.Scope != contract.NativeScopeOnce {
						return fmt.Errorf("inside candidate AuthorizeNative = (%+v, %v), want allow once", insideDecision, err)
					}

					envTarget := filepath.Join(request.WorkspaceRoot, ".env")
					envCallID := "native-env-" + role
					envDenied := denyNextPendingPermission(db, svc, run.ThreadID, envCallID, "sensitive_path")
					envDecision, err := request.AuthorizeNative(ctx, contract.NativePermissionRequest{
						CallID: envCallID, Name: "Write",
						Input:    reviewTestJSON(t, map[string]any{"file_path": envTarget, "content": "SECRET=1"}),
						Resource: envTarget, Origin: domperm.OriginNative, Adapter: "claude", Action: "write",
					})
					if err != nil || envDecision.Allow || envDecision.Scope != contract.NativeScopeDeny {
						return fmt.Errorf("sensitive .env AuthorizeNative = (%+v, %v), want gated deny", envDecision, err)
					}
					if gateErr := <-envDenied; gateErr != nil {
						return gateErr
					}

					outsideTarget := filepath.Join(outsideDir, "outside.txt")
					outsideCallID := "native-outside-" + role
					// A candidate-bound write cannot escape even with a permission
					// prompt. A sensitive target inside it still uses the gate above.
					checkCtx, stop := context.WithTimeout(ctx, 5*time.Second)
					defer stop()
					outsideDecision, err := request.AuthorizeNative(checkCtx, contract.NativePermissionRequest{
						CallID: outsideCallID, Name: "Write",
						Input:    reviewTestJSON(t, map[string]any{"file_path": outsideTarget, "content": "escape"}),
						Resource: outsideTarget, Origin: domperm.OriginNative, Adapter: "claude", Action: "write",
					})
					if err != nil || outsideDecision.Allow || outsideDecision.Scope != contract.NativeScopeDeny || !strings.Contains(outsideDecision.Reason, "prepared candidate") {
						return fmt.Errorf("outside path AuthorizeNative = (%+v, %v), want immediate denial", outsideDecision, err)
					}
					if err := db.Read(ctx, func(tx *store.Tx) error {
						requests, err := tx.PendingPreApprovalsOrRequests(run.ThreadID)
						for _, item := range requests {
							if item.ToolCallID == outsideCallID {
								return errors.New("offered a permission prompt to escape the candidate")
							}
						}
						return err
					}); err != nil {
						return err
					}

					if _, err := execute(ctx, "submit_review_verdict", reviewTestJSON(t, map[string]any{
						"verdict": "approved",
						"summary": "补充测试与定向修复已验证通过。",
					})); err != nil {
						return fmt.Errorf("submit_review_verdict failed: %w", err)
					}
					if err := observe("native_session", map[string]any{"session_id": role + "-sess-1", "mode": request.SessionMode}); err != nil {
						return err
					}
					return observe("text", map[string]any{"text": "验证通过，测试已保留在候选 worktree。"})
				}
				reviewRound2Req = request
				if err := observe("native_session", map[string]any{"session_id": role + "-sess-1", "mode": request.SessionMode}); err != nil {
					return err
				}
				return observe("text", map[string]any{"text": "二轮复查复用会话完成。"})
			}}
			engine := Engine{
				Store: db, Executions: execMgr, Adapters: managedClaudeChecker(),
				Runners: map[string]contract.Runner{"claude": runner}, Web: testutil.Web{},
			}
			ctx, cancel := context.WithCancel(t.Context())
			if err := engine.Start(ctx); err != nil {
				cancel()
				t.Fatal(err)
			}
			result := awaitRun(t, db, run.ID)
			cancel()
			engine.Wait()

			if result.Status != "succeeded" {
				t.Fatalf("shared-candidate %s run status=%s err=%q", role, result.Status, result.Error)
			}
			if result.ExecutionRef == "" || result.ExecutionRoot == "" {
				t.Fatalf("expected task candidate worktree, got ref=%q root=%q", result.ExecutionRef, result.ExecutionRoot)
			}
			if filepath.Clean(authorReq.WorkspaceRoot) != filepath.Clean(result.ExecutionRoot) ||
				filepath.Clean(reviewReq.WorkspaceRoot) != filepath.Clean(result.ExecutionRoot) {
				t.Fatalf("author=%q %s=%q, want shared candidate %q", authorReq.WorkspaceRoot, role, reviewReq.WorkspaceRoot, result.ExecutionRoot)
			}
			if reviewReq.ReadOnly || reviewReq.SessionKey == "" {
				t.Fatalf("expected writable managed session for %s, got ReadOnly=%v SessionKey=%q", role, reviewReq.ReadOnly, reviewReq.SessionKey)
			}
			for _, neededNative := range []string{"Write", "Edit", "Bash"} {
				if !slices.Contains(reviewReq.NativeTools, neededNative) {
					t.Fatalf("expected native tool %q for %s in shared candidate, got %v", neededNative, role, reviewReq.NativeTools)
				}
			}
			if reviewRound2Req.SessionMode != "resume" || reviewRound2Req.SessionID != role+"-sess-1" || reviewRound2Req.SessionKey != reviewReq.SessionKey {
				t.Fatalf("expected round-2 %s step to resume managed session %q (key %q), got mode=%q id=%q key=%q",
					role, role+"-sess-1", reviewReq.SessionKey, reviewRound2Req.SessionMode, reviewRound2Req.SessionID, reviewRound2Req.SessionKey)
			}
			if got, err := os.ReadFile(filepath.Join(result.ExecutionRoot, testFile)); err != nil || string(got) != testBody {
				t.Fatalf("%s test file did not persist in candidate worktree: %q (%v)", role, string(got), err)
			}
			if got, err := os.ReadFile(filepath.Join(result.ExecutionRoot, "feature.go")); err != nil || !strings.Contains(string(got), "return 2") {
				t.Fatalf("%s patched feature.go missing in candidate worktree: %q (%v)", role, string(got), err)
			}
			if _, err := os.Stat(filepath.Join(repoRoot, testFile)); !os.IsNotExist(err) {
				t.Fatalf("shared candidate write leaked into source repo: %v", err)
			}
			if matches, err := filepath.Glob(filepath.Join(execBase, "verify-*")); err != nil || len(matches) != 0 {
				t.Fatalf("unexpected verify_dir directories created: %v (err=%v)", matches, err)
			}

			var sources []domconv.Source
			if err := db.Read(t.Context(), func(tx *store.Tx) error {
				attempts, err := tx.StepAttempts(reviewStepID)
				if err != nil {
					return err
				}
				if len(attempts) != 1 || attempts[0].ExecutionSessionRef == "" {
					t.Fatalf("expected 1 review attempt with managed session, got %+v", attempts)
				}
				sess, err := tx.Session(attempts[0].ExecutionSessionRef)
				if err != nil {
					return err
				}
				if sess.Status != "active" || sess.Acknowledgement != "resume_acknowledged" {
					t.Fatalf("expected active resumed session for %s, got status=%q ack=%q", role, sess.Status, sess.Acknowledgement)
				}
				sources, err = tx.Sources(run.ThreadID)
				return err
			}); err != nil {
				t.Fatal(err)
			}

			if runTestExecuted {
				verdict, err := execMgr.VerifyCandidate(t.Context(), result.ExecutionRef, sources)
				if err != nil {
					t.Fatalf("VerifyCandidate failed: %v", err)
				}
				if verdict.State != worktree.CandidateVerified {
					t.Fatalf("VerifyCandidate after passing run_test = %+v, want %s", verdict, worktree.CandidateVerified)
				}
				if err := os.WriteFile(filepath.Join(result.ExecutionRoot, "feature.go"), []byte("package main\n\nfunc Feature() int { return 99 }\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				staleVerdict, err := execMgr.VerifyCandidate(t.Context(), result.ExecutionRef, sources)
				if err != nil {
					t.Fatalf("VerifyCandidate after unverified edit failed: %v", err)
				}
				if staleVerdict.State != worktree.CandidateUnverifiedMutation {
					t.Fatalf("VerifyCandidate after unverified edit = %+v, want %s", staleVerdict, worktree.CandidateUnverifiedMutation)
				}
			}
		})
	}
}

func TestReviewAndQAStepsRespectPlanOnlyAcrossExecutionModes(t *testing.T) {
	modes := []string{domperm.ExecutionWorkspaceAutonomous, domperm.ExecutionFullAccess}
	roles := []string{"qa", "reviewer", "critic"}
	for _, mode := range modes {
		for _, role := range roles {
			t.Run(mode+"/"+role, func(t *testing.T) {
				db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()

				root, err := filepath.EvalSymlinks(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				run := seedRun(t, db)
				enableExecutor(t, db, &run, "claude")
				if err := db.Write(t.Context(), func(tx *store.Tx) error {
					settings, err := tx.Settings()
					if err != nil {
						return err
					}
					settings.ExecutionMode = mode
					settings.Revision++
					if err := tx.SaveSettings(settings); err != nil {
						return err
					}
					ws, err := tx.Workspace(run.WorkspaceID)
					if err != nil {
						return err
					}
					ws.Root = root
					if err := tx.SaveWorkspace(ws); err != nil {
						return err
					}
					current, err := tx.Run(run.ID)
					if err != nil {
						return err
					}
					current.Workspace = ws
					current.WriteBranch = false
					current.RequestedExecutionMode = mode
					current.EffectiveExecutionMode = mode
					current.PermissionEpoch = settings.PermissionEpoch
					current.Input.PlanOnly = true
					if err := tx.SaveRun(current); err != nil {
						return err
					}
					steps, err := tx.Steps(run.ID)
					if err != nil {
						return err
					}
					steps[0].Role = role
					steps[0].ReadOnly = true
					return tx.SaveStep(steps[0])
				}); err != nil {
					t.Fatal(err)
				}

				var capturedReq contract.Request
				var writeErr, cmdErr error
				var nativeWriteDecision, nativeBashDecision contract.NativePermissionDecision
				runner := &testRunner{run: func(ctx context.Context, request contract.Request, attempt int, execute contract.Execute, observe contract.Observe) error {
					capturedReq = request
					_, writeErr = execute(ctx, "write_file", reviewTestJSON(t, map[string]any{"path": "blocked.txt", "content": "denied"}))
					_, cmdErr = execute(ctx, "run_command", reviewTestJSON(t, map[string]any{"argv": []string{"true"}}))
					if request.AuthorizeNative != nil {
						target := filepath.Join(root, "blocked_native.txt")
						nativeWriteDecision, _ = request.AuthorizeNative(ctx, contract.NativePermissionRequest{
							CallID: "plan-native-write", Name: "Write",
							Input:    reviewTestJSON(t, map[string]any{"file_path": target, "content": "denied"}),
							Resource: target, Origin: domperm.OriginNative, Adapter: "claude", Action: "write",
						})
						nativeBashDecision, _ = request.AuthorizeNative(ctx, contract.NativePermissionRequest{
							CallID: "plan-native-bash", Name: "Bash",
							Input:    reviewTestJSON(t, map[string]any{"command": "echo hi"}),
							Resource: ".", Origin: domperm.OriginNative, Adapter: "claude", Action: "execute",
						})
					}
					return observe("text", map[string]any{"text": "仅规划复核完成。"})
				}}
				engine := Engine{
					Store:    db,
					Adapters: managedClaudeChecker(),
					Runners:  map[string]contract.Runner{"claude": runner},
					Web:      testutil.Web{},
				}
				ctx, cancel := context.WithCancel(t.Context())
				if err := engine.Start(ctx); err != nil {
					cancel()
					t.Fatal(err)
				}
				result := awaitRun(t, db, run.ID)
				cancel()
				engine.Wait()

				if result.Status != "succeeded" {
					t.Fatalf("%s/%s status=%s err=%q", mode, role, result.Status, result.Error)
				}
				if capturedReq.ExecutionMode != mode {
					t.Fatalf("ExecutionMode = %q, want %q", capturedReq.ExecutionMode, mode)
				}
				if !capturedReq.ReadOnly {
					t.Fatalf("expected ReadOnly=true for %s/%s", mode, role)
				}
				if capturedReq.TrustedExecution {
					t.Fatalf("expected TrustedExecution=false for PlanOnly %s/%s", mode, role)
				}
				for _, forbidden := range []string{"write_file", "patch_file", "run_command", "run_test"} {
					if hasToolDef(capturedReq.Tools, forbidden) {
						t.Fatalf("PlanOnly %s/%s exposed MCP tool %q", mode, role, forbidden)
					}
				}
				for _, forbiddenNative := range []string{"Write", "Edit", "Bash"} {
					if slices.Contains(capturedReq.NativeTools, forbiddenNative) {
						t.Fatalf("PlanOnly %s/%s exposed native tool %q", mode, role, forbiddenNative)
					}
				}
				if writeErr == nil || !strings.Contains(writeErr.Error(), "read_only_step") {
					t.Fatalf("PlanOnly %s/%s write_file err = %v, want read_only_step", mode, role, writeErr)
				}
				if cmdErr == nil || !strings.Contains(cmdErr.Error(), "read_only_step") {
					t.Fatalf("PlanOnly %s/%s run_command err = %v, want read_only_step", mode, role, cmdErr)
				}
				if nativeWriteDecision.Allow || nativeWriteDecision.Scope != contract.NativeScopeDeny {
					t.Fatalf("PlanOnly %s/%s native Write = %+v, want deny", mode, role, nativeWriteDecision)
				}
				if nativeBashDecision.Allow || nativeBashDecision.Scope != contract.NativeScopeDeny {
					t.Fatalf("PlanOnly %s/%s native Bash = %+v, want deny", mode, role, nativeBashDecision)
				}
				if _, err := os.Stat(filepath.Join(root, "blocked.txt")); !os.IsNotExist(err) {
					t.Fatalf("PlanOnly write_file unexpectedly wrote blocked.txt: %v", err)
				}
			})
		}
	}
}

func TestParallelBlindRootAndMultiDelegateHandoffsStayReadOnly(t *testing.T) {
	t.Run("blind_root_handoffs_inherit_readonly", func(t *testing.T) {
		e, run, _ := collaborationFixture(t)
		memberD := domws.Agent{
			ID: domid.NewID(), WorkspaceID: run.WorkspaceID, DisplayName: "成员D", Handle: "member-d",
			Model: run.Agents[0].Model, Executor: run.Agents[0].Executor, Revision: 1,
		}
		run.Agents = append(run.Agents, memberD)
		in := domexec.RunInput{
			Message:       "分别独立分析当前方案风险",
			Targets:       []string{run.Agents[0].ID, run.Agents[1].ID},
			ResearchScope: "given_sources",
		}
		planned, err := admission.Plan(run.ID, in, run.Agents)
		if err != nil {
			t.Fatalf("admission.Plan: %v", err)
		}
		if len(planned) != 2 || !planned[0].ReadOnly || !planned[1].ReadOnly || planned[0].BlindBatchID == "" {
			t.Fatalf("expected 2 read-only blind root steps, got %+v", planned)
		}
		planned[0].Status = "running"
		planned[1].Status = "running"
		run.Input = in
		workMsgID := domid.NewID()
		collaborationWrite(t, e.Store, func(tx *store.Tx) error {
			if err := tx.SaveAgent(memberD); err != nil {
				return err
			}
			if err := tx.SaveMember(domws.WorkspaceMember{WorkspaceID: run.WorkspaceID, AgentID: memberD.ID, Enabled: true, Revision: 1}); err != nil {
				return err
			}
			if err := tx.SaveRun(run); err != nil {
				return err
			}
			if err := tx.SaveMessage(domconv.Message{
				ID: workMsgID, ThreadID: run.ThreadID, RunID: run.ID, AgentID: run.Agents[0].ID,
				AgentName: run.Agents[0].DisplayName, Role: "assistant", Content: "已提交待核查方案。",
				Status: "completed", CreatedAt: domid.Now(),
			}); err != nil {
				return err
			}
			for _, s := range planned {
				if err := tx.SaveStep(s); err != nil {
					return err
				}
			}
			return nil
		})

		relayResp, err := e.submitHandoff(t.Context(), run, planned[0], collaborationJSON(t, handoffInput{
			RequestID:     "blind-root-relay",
			TargetAgentID: run.Agents[2].ID,
			Task:          "继续做只读复核",
			Role:          "reviewer",
			Mode:          "relay",
		}))
		if err != nil {
			t.Fatalf("blind root relay handoff failed: %v", err)
		}
		var relayAccepted struct {
			TaskID string `json:"task_id"`
		}
		if err := json.Unmarshal([]byte(relayResp), &relayAccepted); err != nil || relayAccepted.TaskID == "" {
			t.Fatalf("unexpected relay response: %s (%v)", relayResp, err)
		}

		delResp, err := e.submitHandoff(t.Context(), run, planned[1], collaborationJSON(t, handoffInput{
			RequestID:     "blind-root-delegate",
			TargetAgentID: memberD.ID,
			Task:          "核查边界条件",
			Role:          "qa",
			Mode:          "delegate",
			ContextRefs:   []string{workMsgID},
		}))
		if err != nil {
			t.Fatalf("blind root delegate handoff failed: %v", err)
		}
		var delAccepted struct {
			TaskID         string `json:"task_id"`
			ContinuationID string `json:"continuation_id"`
		}
		if err := json.Unmarshal([]byte(delResp), &delAccepted); err != nil || delAccepted.TaskID == "" || delAccepted.ContinuationID == "" {
			t.Fatalf("unexpected delegate response: %s (%v)", delResp, err)
		}

		var steps []domexec.Step
		if err := e.Store.Read(t.Context(), func(tx *store.Tx) error {
			var readErr error
			steps, readErr = tx.Steps(run.ID)
			return readErr
		}); err != nil {
			t.Fatal(err)
		}
		byID := map[string]domexec.Step{}
		for _, s := range steps {
			byID[s.ID] = s
		}
		if !byID[relayAccepted.TaskID].ReadOnly {
			t.Fatalf("relay child from blind root must inherit ReadOnly=true: %+v", byID[relayAccepted.TaskID])
		}
		if !byID[delAccepted.TaskID].ReadOnly {
			t.Fatalf("delegate child from blind root must inherit ReadOnly=true: %+v", byID[delAccepted.TaskID])
		}
		if !byID[delAccepted.ContinuationID].ReadOnly {
			t.Fatalf("continuation from blind root must inherit ReadOnly=true: %+v", byID[delAccepted.ContinuationID])
		}
	})

	t.Run("single_vs_parallel_blind_delegate", func(t *testing.T) {
		e, run, _ := collaborationFixture(t)
		coordStep := domexec.Step{
			ID: domid.NewID(), RunID: run.ID, AgentID: run.Agents[0].ID, AgentName: run.Agents[0].DisplayName,
			Role: "coordinator", Kind: "initial", Status: "running", ReadOnly: false,
		}
		workMsgID := domid.NewID()
		collaborationWrite(t, e.Store, func(tx *store.Tx) error {
			if err := tx.SaveMessage(domconv.Message{
				ID: workMsgID, ThreadID: run.ThreadID, RunID: run.ID, AgentID: run.Agents[0].ID,
				AgentName: run.Agents[0].DisplayName, Role: "assistant", Content: "登录流程改动已提交，请验证。",
				Status: "completed", CreatedAt: domid.Now(),
			}); err != nil {
				return err
			}
			return tx.SaveStep(coordStep)
		})

		firstResp, err := e.submitHandoff(t.Context(), run, coordStep, collaborationJSON(t, handoffInput{
			RequestID:     "delegate-qa-1",
			TargetAgentID: run.Agents[1].ID,
			Task:          "编写端到端测试验证登录流程",
			Role:          "qa",
			Mode:          "delegate",
			ContextRefs:   []string{workMsgID},
		}))
		if err != nil {
			t.Fatalf("first delegate failed: %v", err)
		}
		var first struct {
			TaskID         string `json:"task_id"`
			ContinuationID string `json:"continuation_id"`
		}
		if err := json.Unmarshal([]byte(firstResp), &first); err != nil {
			t.Fatal(err)
		}

		loadSteps := func() map[string]domexec.Step {
			var list []domexec.Step
			if err := e.Store.Read(t.Context(), func(tx *store.Tx) error {
				var readErr error
				list, readErr = tx.Steps(run.ID)
				return readErr
			}); err != nil {
				t.Fatal(err)
			}
			out := map[string]domexec.Step{}
			for _, s := range list {
				out[s.ID] = s
			}
			return out
		}
		afterFirst := loadSteps()
		if afterFirst[first.TaskID].ReadOnly {
			t.Fatalf("single-target delegate from writable sender must remain writable, got %+v", afterFirst[first.TaskID])
		}
		if afterFirst[first.ContinuationID].ReadOnly {
			t.Fatalf("continuation from writable sender must remain writable, got %+v", afterFirst[first.ContinuationID])
		}

		secondResp, err := e.submitHandoff(t.Context(), run, coordStep, collaborationJSON(t, handoffInput{
			RequestID:     "delegate-reviewer-2",
			TargetAgentID: run.Agents[2].ID,
			Task:          "并行独立复核代码结构",
			Role:          "reviewer",
			Mode:          "delegate",
			ContextRefs:   []string{workMsgID},
		}))
		if err != nil {
			t.Fatalf("second parallel delegate failed: %v", err)
		}
		var second struct {
			TaskID string `json:"task_id"`
		}
		if err := json.Unmarshal([]byte(secondResp), &second); err != nil {
			t.Fatal(err)
		}

		afterSecond := loadSteps()
		if !afterSecond[first.TaskID].ReadOnly {
			t.Fatalf("existing pending blind sibling must flip to ReadOnly=true once a 2nd parallel delegate is added: %+v", afterSecond[first.TaskID])
		}
		if !afterSecond[second.TaskID].ReadOnly {
			t.Fatalf("2nd parallel blind delegate must be ReadOnly=true: %+v", afterSecond[second.TaskID])
		}
		if afterSecond[first.ContinuationID].ReadOnly {
			t.Fatalf("coordinator continuation after unsealing must remain writable: %+v", afterSecond[first.ContinuationID])
		}
	})
}
