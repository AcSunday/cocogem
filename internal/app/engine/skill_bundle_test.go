package engine

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/app/admission"
	"github.com/AcSunday/cocogem/internal/app/permissionsvc"
	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	"github.com/AcSunday/cocogem/internal/app/usagesvc"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	"github.com/AcSunday/cocogem/internal/skill"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/testutil"
	builtinassets "github.com/AcSunday/cocogem/skills"
)

func TestSkillBundleChainInheritanceAndRegistrySwapImmunity(t *testing.T) {
	t.Parallel()
	projRoot, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	projSkill := filepath.Join(projRoot, ".agents", "skills", "chain-guide", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(projSkill), 0o700); err != nil {
		t.Fatal(err)
	}
	v1Proj := "---\nname: chain-guide\ndescription: Chain guide v1.\n---\nFollow CHAIN_V1.\n"
	if err := os.WriteFile(projSkill, []byte(v1Proj), 0o600); err != nil {
		t.Fatal(err)
	}

	makeReg := func(boot, shared, dbg string) *skill.Registry {
		t.Helper()
		r, err := skill.New(fstest.MapFS{
			"BOOTSTRAP.md":                   &fstest.MapFile{Data: []byte(boot)},
			"_shared/references/evidence.md": &fstest.MapFile{Data: []byte(shared)},
			"debugging/SKILL.md": &fstest.MapFile{
				Data: []byte("---\nname: debugging\ndescription: Use when root cause is unknown. Not for guesses. Output: evidence.\n---\n" + dbg + "\n"),
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	regV1 := makeReg("# Boot V1\n", "# Shared V1\n", "Debug V1.")
	regV2 := makeReg("# Boot V2\n", "# Shared V2\n", "Debug V2.")

	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	perms := permissionsvc.New(db)
	perms.Skills = regV1
	tasks := tasksvc.New(db, perms)
	admit := admission.New(db, perms, tasks, regV1)
	usage := usagesvc.New(db)

	ws := domws.Workspace{ID: domid.NewID(), Name: "chain", Root: projRoot, Revision: 1, CreatedAt: domid.Now()}
	agent := domws.Agent{ID: domid.NewID(), DisplayName: "Dev", Handle: "dev", Aliases: []string{}, Model: "default", Revision: 1}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		if err := tx.SaveAgent(agent); err != nil {
			return err
		}
		return tx.SaveMember(domws.WorkspaceMember{WorkspaceID: ws.ID, AgentID: agent.ID, Enabled: true, Revision: 1})
	}); err != nil {
		t.Fatal(err)
	}

	parentTask, err := tasks.CreateUserTask(t.Context(), tasksvc.CreateTaskInput{
		WorkspaceID: ws.ID, OwnerMemberID: agent.ID, Goal: "root task",
		SourceMessageID: "msg-root", AcceptedBy: "user", AllowedActions: []string{"read", "delegate"},
	})
	if err != nil {
		t.Fatal(err)
	}
	rootRun, err := admit.StartTaskRun(t.Context(), parentTask.Task.ID, admission.SubmitOptions{
		ModelAvailable: true, AllowedModels: []string{"default"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if rootRun.ChainRootRunID != rootRun.ID || rootRun.SkillBundleDigest == "" {
		t.Fatalf("rootRun missing binding metadata: chain=%q digest=%q", rootRun.ChainRootRunID, rootRun.SkillBundleDigest)
	}

	// Mutate disk project skill AND swap live registry to V2.
	if err := os.WriteFile(projSkill, []byte("---\nname: chain-guide\ndescription: Chain guide v2.\n---\nFollow CHAIN_V2.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	eng := &Engine{
		Store: db, Skills: regV2, Permissions: perms, Tasks: tasks,
		AllowedRoots: []string{projRoot}, AllowedModels: []string{"default"},
		Runners: map[string]contract.Runner{"": testutil.Loop{Model: testutil.Model{}}},
		Web:     testutil.Web{},
	}

	// 1. Delegation inherits exact root chain and bundle digest.
	delegated, err := tasks.DelegateTaskFromUser(t.Context(), tasksvc.DelegateTaskInput{
		ParentTaskID: parentTask.Task.ID, OwnerMemberID: agent.ID,
		Goal: "child task", RequestID: "del-chain-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if delegated.Run.ChainRootRunID != rootRun.ID || delegated.Run.SkillBundleDigest != rootRun.SkillBundleDigest {
		t.Fatalf("delegated run lost bundle binding: got (%q,%q) want (%q,%q)", delegated.Run.ChainRootRunID, delegated.Run.SkillBundleDigest, rootRun.ID, rootRun.SkillBundleDigest)
	}

	// 2. Yield root run and WakeTask -> parent wakeup continuation inherits exact root chain and bundle digest.
	var rootStepID string
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		steps, err := tx.Steps(rootRun.ID)
		if err != nil {
			return err
		}
		rootStepID = steps[0].ID
		steps[0].Status = "running"
		if err := tx.SaveStep(steps[0]); err != nil {
			return err
		}
		rootRun.Status = "running"
		if err := tx.SaveRun(rootRun); err != nil {
			return err
		}
		if err := tx.TaskRunStarted(&rootRun); err != nil {
			return err
		}
		return tx.SaveRun(rootRun)
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := tasks.YieldRun(t.Context(), rootRun.ID, "event", "cursor-1", "test-wake", "ev-chain-1", ""); err != nil {
		t.Fatal(err)
	}
	continuation, err := tasks.WakeTask(t.Context(), "test-wake", "ev-chain-1", "observed-ev-chain-1")
	if err != nil {
		t.Fatal(err)
	}
	if continuation.ChainRootRunID != rootRun.ID || continuation.SkillBundleDigest != rootRun.SkillBundleDigest {
		t.Fatalf("wakeup continuation lost binding: got (%q,%q) want (%q,%q)", continuation.ChainRootRunID, continuation.SkillBundleDigest, rootRun.ID, rootRun.SkillBundleDigest)
	}

	// 3. Fail continuation run and RetryStep -> inherits exact root chain and bundle digest even with regV2 + mutated disk.
	var contStepID string
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		steps, err := tx.Steps(continuation.ID)
		if err != nil {
			return err
		}
		contStepID = steps[0].ID
		steps[0].Status = "failed"
		steps[0].Error = "boom"
		if err := tx.SaveStep(steps[0]); err != nil {
			return err
		}
		continuation.Status = "failed"
		continuation.Error = "boom"
		return tx.SaveRun(continuation)
	}); err != nil {
		t.Fatal(err)
	}
	retried, err := eng.RetryStep(t.Context(), continuation.ID, contStepID, "retry-chain-key-123456")
	if err != nil {
		t.Fatalf("RetryStep failed after disk/registry swap: %v", err)
	}
	if retried.ChainRootRunID != rootRun.ID || retried.SkillBundleDigest != rootRun.SkillBundleDigest {
		t.Fatalf("retry run lost bundle binding: got (%q,%q) want (%q,%q)", retried.ChainRootRunID, retried.SkillBundleDigest, rootRun.ID, rootRun.SkillBundleDigest)
	}

	// 4. Verify read_skill serves V1 frozen bytes and Trajectory exposes skill_reads + bundle_digest.
	raw, _ := json.Marshal(map[string]string{"skill_id": "chain-guide"})
	served, err := eng.readSkillForAttempt(t.Context(), rootRun, domexec.Step{ID: rootStepID, RunID: rootRun.ID, AgentID: agent.ID}, raw, "att-1", "call-1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(served, "CHAIN_V1") || strings.Contains(served, "CHAIN_V2") {
		t.Fatalf("readSkillForAttempt served wrong bytes: %s", served)
	}
	trace, err := usage.Trajectory(t.Context(), rootRun.ID)
	if err != nil {
		t.Fatal(err)
	}
	if trace.ChainRootRunID != rootRun.ID || trace.BundleDigest != rootRun.SkillBundleDigest {
		t.Fatalf("Trajectory missing bundle metadata: %+v", trace)
	}
	if len(trace.SkillReads) != 1 || trace.SkillReads[0].ContentDigest != domid.ContentDigestString(v1Proj) || trace.SkillReads[0].BundleDigest != rootRun.SkillBundleDigest {
		t.Fatalf("Trajectory SkillReads mismatch: %+v", trace.SkillReads)
	}
}

func TestSkillBundleCorruptedAndDeletedBlobFailClosed(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		sql  string
	}{
		{"corrupted_blob", `UPDATE skill_blobs SET content = content || 'CORRUPT'`},
		{"deleted_blob", `DELETE FROM skill_blobs`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dbPath := filepath.Join(t.TempDir(), "state.sqlite")
			db, err := store.Open(dbPath)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()

			reg, err := skill.New(builtinassets.BuiltinFS)
			if err != nil {
				t.Fatal(err)
			}
			perms := permissionsvc.New(db)
			perms.Skills = reg
			tasks := tasksvc.New(db, perms)
			admit := admission.New(db, perms, tasks, reg)
			ws := domws.Workspace{ID: domid.NewID(), Name: "fail-closed", Revision: 1, CreatedAt: domid.Now()}
			agent := domws.Agent{ID: domid.NewID(), DisplayName: "Dev", Handle: "dev", Aliases: []string{}, Model: "default", Revision: 1}
			taskView, err := func() (tasksvc.TaskView, error) {
				if err := db.Write(t.Context(), func(tx *store.Tx) error {
					if err := tx.SaveWorkspace(ws); err != nil {
						return err
					}
					if err := tx.SaveAgent(agent); err != nil {
						return err
					}
					return tx.SaveMember(domws.WorkspaceMember{WorkspaceID: ws.ID, AgentID: agent.ID, Enabled: true, Revision: 1})
				}); err != nil {
					return tasksvc.TaskView{}, err
				}
				return tasks.CreateUserTask(t.Context(), tasksvc.CreateTaskInput{
					WorkspaceID: ws.ID, OwnerMemberID: agent.ID, Goal: "check integrity",
					SourceMessageID: "msg-int", AcceptedBy: "user",
				})
			}()
			if err != nil {
				t.Fatal(err)
			}
			run, err := admit.StartTaskRun(t.Context(), taskView.Task.ID, admission.SubmitOptions{
				ModelAvailable: true, AllowedModels: []string{"default"},
			})
			if err != nil {
				t.Fatal(err)
			}
			var step domexec.Step
			if err := db.Read(t.Context(), func(tx *store.Tx) error {
				steps, err := tx.Steps(run.ID)
				if err != nil {
					return err
				}
				step = steps[0]
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			eng := &Engine{
				Store: db, Skills: reg, Permissions: perms, Tasks: tasks,
				AllowedModels: []string{"default"},
				Runners:       map[string]contract.Runner{"": testutil.Loop{Model: testutil.Model{}}},
				Web:           testutil.Web{},
			}

			rawDB, err := sql.Open("sqlite", dbPath)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := rawDB.ExecContext(t.Context(), tc.sql); err != nil {
				rawDB.Close()
				t.Fatal(err)
			}
			rawDB.Close()

			if _, err := eng.admitRun(t.Context(), run); err == nil {
				t.Fatal("admitRun accepted corrupted/deleted skill bundle")
			}
			if _, err := eng.readSkillForAttempt(t.Context(), run, step, json.RawMessage(`{"skill_id":"debugging"}`), "a1", "c1"); err == nil {
				t.Fatal("readSkillForAttempt served corrupted/deleted skill bundle")
			}
			if err := db.Write(t.Context(), func(tx *store.Tx) error {
				run.Status = "running"
				return tx.SaveRun(run)
			}); err != nil {
				t.Fatal(err)
			}
			prep := eng.prepareStepAttempt(t.Context(), run, step, nil, nil, nil)
			if !prep.stopped {
				t.Fatalf("prepareStepAttempt did not stop on corrupted/deleted bundle: %+v", prep.step)
			}
			if err := eng.recoverRun(t.Context(), run.ID); err != nil {
				t.Fatal(err)
			}
			if err := db.Read(t.Context(), func(tx *store.Tx) error {
				after, err := tx.Run(run.ID)
				if err != nil {
					return err
				}
				if after.Status != "interrupted" {
					t.Fatalf("recoverRun status = %q, want interrupted (blocked)", after.Status)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if _, err := eng.Resume(t.Context(), run.ID); err == nil {
				t.Fatal("Resume accepted corrupted/deleted skill bundle")
			}
			rawDB, err = sql.Open("sqlite", dbPath)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := rawDB.ExecContext(t.Context(), `UPDATE runs SET status='failed', body=json_set(body,'$.status','failed') WHERE id=?`, run.ID); err != nil {
				rawDB.Close()
				t.Fatal(err)
			}
			if _, err := rawDB.ExecContext(t.Context(), `UPDATE steps SET status='failed', body=json_set(body,'$.status','failed') WHERE id=?`, step.ID); err != nil {
				rawDB.Close()
				t.Fatal(err)
			}
			rawDB.Close()
			if _, err := eng.RetryStep(t.Context(), run.ID, step.ID, "retry-corrupt-123456"); err == nil {
				t.Fatal("RetryStep accepted corrupted/deleted skill bundle")
			}
		})
	}
}

func TestSkillBundleMissingParentBindingFailsClosedAcrossInheritance(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "state.sqlite")
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	reg, err := skill.New(builtinassets.BuiltinFS)
	if err != nil {
		t.Fatal(err)
	}
	perms := permissionsvc.New(db)
	perms.Skills = reg
	tasks := tasksvc.New(db, perms)
	admit := admission.New(db, perms, tasks, reg)
	ws := domws.Workspace{ID: domid.NewID(), Name: "missing-bind", Revision: 1, CreatedAt: domid.Now()}
	agent := domws.Agent{ID: domid.NewID(), DisplayName: "Dev", Handle: "dev", Aliases: []string{}, Model: "default", Revision: 1}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		if err := tx.SaveAgent(agent); err != nil {
			return err
		}
		return tx.SaveMember(domws.WorkspaceMember{WorkspaceID: ws.ID, AgentID: agent.ID, Enabled: true, Revision: 1})
	}); err != nil {
		t.Fatal(err)
	}
	parentTask, err := tasks.CreateUserTask(t.Context(), tasksvc.CreateTaskInput{
		WorkspaceID: ws.ID, OwnerMemberID: agent.ID, Goal: "parent",
		SourceMessageID: "msg-parent", AcceptedBy: "user", AllowedActions: []string{"read", "delegate"},
	})
	if err != nil {
		t.Fatal(err)
	}
	parentRun, err := admit.StartTaskRun(t.Context(), parentTask.Task.ID, admission.SubmitOptions{
		ModelAvailable: true, AllowedModels: []string{"default"},
	})
	if err != nil {
		t.Fatal(err)
	}
	var stepID string
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		steps, err := tx.Steps(parentRun.ID)
		if err != nil {
			return err
		}
		stepID = steps[0].ID
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	childTask, err := tasks.CreateUserTask(t.Context(), tasksvc.CreateTaskInput{
		WorkspaceID: ws.ID, ParentID: parentTask.Task.ID, OwnerMemberID: agent.ID, Goal: "child",
		SourceMessageID: "msg-child", AcceptedBy: "user", AllowedActions: []string{"read"},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Delete the parent's run_skill_bindings row while runs.body retains bundle_digest.
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rawDB.ExecContext(t.Context(), `DELETE FROM run_skill_bindings WHERE run_id=?`, parentRun.ID); err != nil {
		rawDB.Close()
		t.Fatal(err)
	}
	rawDB.Close()

	eng := &Engine{
		Store: db, Skills: reg, Permissions: perms, Tasks: tasks,
		AllowedModels: []string{"default"},
		Runners:       map[string]contract.Runner{"": testutil.Loop{Model: testutil.Model{}}},
		Web:           testutil.Web{},
	}
	if _, err := admit.StartTaskRun(t.Context(), childTask.Task.ID, admission.SubmitOptions{
		ModelAvailable: true, AllowedModels: []string{"default"},
	}); err == nil {
		t.Fatal("admission silently fell back when parent run_skill_bindings row was missing")
	}
	if _, err := tasks.DelegateTaskFromUser(t.Context(), tasksvc.DelegateTaskInput{
		ParentTaskID: parentTask.Task.ID, OwnerMemberID: agent.ID, Goal: "d", RequestID: "del-miss-1",
	}); err == nil {
		t.Fatal("delegation silently fell back when parent run_skill_bindings row was missing")
	}
	rawDB, err = sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rawDB.ExecContext(t.Context(), `UPDATE runs SET status='failed', body=json_set(body,'$.status','failed') WHERE id=?`, parentRun.ID); err != nil {
		rawDB.Close()
		t.Fatal(err)
	}
	if _, err := rawDB.ExecContext(t.Context(), `UPDATE steps SET status='failed', body=json_set(body,'$.status','failed') WHERE id=?`, stepID); err != nil {
		rawDB.Close()
		t.Fatal(err)
	}
	rawDB.Close()
	if _, err := eng.RetryStep(t.Context(), parentRun.ID, stepID, "retry-miss-123456"); err == nil {
		t.Fatal("RetryStep silently fell back when run_skill_bindings row was missing")
	}
}
