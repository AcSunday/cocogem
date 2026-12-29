package worktree

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func terminalCandidate(t *testing.T, fx *prGitFixture, p DeliveredCandidate) domexec.WorkspaceExecution {
	t.Helper()
	item := cleanupItem(t, fx, p)
	if err := fx.db.Write(t.Context(), func(tx *store.Tx) error {
		task, err := tx.Task(p.TaskID)
		if err != nil {
			return err
		}
		task.Status = "canceled"
		task.UpdatedAt = time.Now().Add(-24 * time.Hour).UTC().Format(time.RFC3339Nano)
		if p.Merged {
			task.Status = "completed"
			task.PR = &domtask.TaskPRState{Status: domtask.PRStatusMerged, PRURL: "https://example.invalid/pull/1", PRNumber: 1, RepoURL: fx.bareDir,
				ExecutionID: item.ID, TaskRevision: task.CurrentRevision, HeadCommitSHA: p.Head, PushedCommitSHA: p.Head, BranchName: p.Branch, BaseSHA: item.BaseRevision, BaseBranch: item.BaseBranch}
		}
		item.UpdatedAt = task.UpdatedAt
		if err := tx.SaveExecutionEpoch(item, item.LeaseEpoch); err != nil {
			return err
		}
		return tx.SaveTask(task, task.CurrentRevision)
	}); err != nil {
		t.Fatal(err)
	}
	return item
}

func TestSweepReclaimsStaleTerminalCandidatesWithoutModel(t *testing.T) {
	for _, mode := range []string{"merged", "canceled", "interrupted", "abandoned", "locked", "active", "unconfirmed", "retargeted", "stale", "occupied"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			var fx *prGitFixture
			var p DeliveredCandidate
			var dir string
			switch mode {
			case "canceled", "abandoned", "active":
				fx = newPRGitFixture(t)
				run := fx.seedTaskRun(t, "task-canceled", "run-cancel", nil)
				candidate, err := fx.manager.Prepare(ctx, run)
				if err != nil {
					t.Fatal(err)
				}
				p = DeliveredCandidate{ExecutionID: candidate.ID, TaskID: run.TaskID, Root: candidate.CanonicalRoot, Head: candidate.BaseRevision}
				dir = candidate.Path
				if mode == "canceled" {
					if err := fx.manager.Finish(ctx, candidate.ID); err != nil {
						t.Fatal(err)
					}
				}
			default:
				fx, p, dir = deliveryFixture(t)
			}
			item := terminalCandidate(t, fx, p)
			switch mode {
			case "active": // still leased
			case "abandoned", "interrupted":
				if mode == "interrupted" {
					item.Status, item.Observation = "quarantined", reclaiming
				}
				item.LeaseExpiresAt = item.UpdatedAt
				if err := fx.db.Write(ctx, func(tx *store.Tx) error { return tx.SaveExecutionEpoch(item, item.LeaseEpoch) }); err != nil {
					t.Fatal(err)
				}
				fx.manager = New(fx.db, filepath.Dir(fx.manager.Base()), "restart")
			case "occupied":
				if err := fx.db.Write(ctx, func(tx *store.Tx) error {
					other := item
					other.ID = "competing"
					other.ContinuityScopeID = "other"
					return tx.SaveExecution(other)
				}); err != nil {
					t.Fatal(err)
				}
			case "locked":
				runGitCmd(t, dir, "worktree", "lock", dir)
			case "retargeted":
				runGitCmd(t, p.Root, "remote", "set-url", "origin", t.TempDir())
			case "stale":
				item.LeaseEpoch--
			case "unconfirmed":
				if err := fx.db.Write(ctx, func(tx *store.Tx) error {
					task, err := tx.Task(p.TaskID)
					if err != nil {
						return err
					}
					task.PR.Status = "open"
					return tx.SaveTask(task, task.CurrentRevision)
				}); err != nil {
					t.Fatal(err)
				}
			}
			var found []domexec.WorkspaceExecution
			if err := fx.db.Read(ctx, func(tx *store.Tx) error {
				var err error
				found, err = tx.StaleWorktrees("", time.Now().Add(-time.Hour), 12)
				return err
			}); err != nil || len(found) == 0 {
				t.Fatalf("not scheduled: %v %+v", err, found)
			}
			err := fx.manager.ReclaimIdle(ctx, item, func(context.Context, CleanupEvidence) string {
				t.Fatal("routine or ineligible tree consulted model")
				return ""
			})
			_, statErr := os.Stat(dir)
			switch mode {
			case "merged", "canceled", "interrupted", "abandoned":
				if err != nil || !os.IsNotExist(statErr) {
					t.Fatalf("failed cleanup %v %v", err, statErr)
				}
				if p.Merged {
					if err := fx.db.Read(ctx, func(tx *store.Tx) error {
						task, err := tx.Task(p.TaskID)
						if err == nil && (!task.PR.WorktreeCleaned || !task.PR.BranchDeleted) {
							t.Errorf("projection not reconciled: %+v", task.PR)
						}
						return err
					}); err != nil {
						t.Fatal(err)
					}
				}
			default:
				if statErr != nil {
					t.Fatalf("unsafe cleanup: %v", statErr)
				}
			}
		})
	}
}

func TestSweepAdviceCanOnlyRelocateVerifiedBackups(t *testing.T) {
	for _, mode := range []string{"cache", "retain", "secret", "symlink", "dirty", "reopened", "changed", "injection", "unavailable", "collision"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			fx, p, dir := deliveryFixture(t)
			item := terminalCandidate(t, fx, p)
			const name = "ignored_dir/private-subject-1234/result.zzz"
			const bytes = "unpublished research"
			dest := filepath.Join(filepath.Dir(fx.manager.Base()), "retained", item.ID)
			writeFixture(t, dir, name, bytes)
			switch mode {
			case "secret":
				writeFixture(t, dir, "ignored_dir/nested/.env", "credentials")
			case "dirty":
				writeFixture(t, dir, "app.go", "uncommitted")
			case "symlink":
				if err := os.Symlink(p.Root, filepath.Join(dir, "ignored_dir", "link")); err != nil {
					t.Fatal(err)
				}
			case "collision":
				writeFixture(t, dest, name, "earlier backup")
			}
			calls := 0
			advise := func(_ context.Context, view CleanupEvidence) string {
				calls++
				body, err := json.Marshal(view)
				if err != nil || view.Files != 1 || view.Bytes != int64(len(bytes)) || view.Ignored[".zzz"] != 1 || view.Project[".go"] != 1 || strings.Contains(string(body), "private") || strings.Contains(string(body), "research") || strings.Contains(string(body), item.WorkspaceID) {
					t.Fatalf("unsafe or empty evidence %s", body)
				}
				switch mode {
				case "reopened":
					if err := fx.db.Write(ctx, func(tx *store.Tx) error {
						task, err := tx.Task(p.TaskID)
						if err != nil {
							return err
						}
						task.Status = "ready"
						return tx.SaveTask(task, task.CurrentRevision)
					}); err != nil {
						t.Fatal(err)
					}
				case "changed":
					writeFixture(t, dir, name, "changed after analysis")
				case "injection":
					return "archive ../../other"
				case "retain":
					return "retain"
				case "unavailable":
					return ""
				}
				return "archive" // even a wrong recommendation must preserve every byte
			}
			err := fx.manager.ReclaimIdle(ctx, item, advise)
			wantCalls := 1
			if mode == "secret" || mode == "symlink" || mode == "dirty" {
				wantCalls = 0
			}
			if calls != wantCalls {
				t.Fatalf("model calls %d, want %d, err %v", calls, wantCalls, err)
			}
			readRoot, want := dir, bytes
			switch mode {
			case "cache":
				if err != nil {
					t.Fatal(err)
				}
				if _, err := os.Lstat(dir); !os.IsNotExist(err) {
					t.Fatalf("worktree still present %v", err)
				}
				readRoot = dest
			case "changed":
				want = "changed after analysis"
			case "collision":
				if got, err := os.ReadFile(filepath.Join(dest, name)); err != nil || string(got) != "earlier backup" {
					t.Fatal("overwrote backup")
				}
			case "retain", "injection":
				if err := fx.manager.ReclaimIdle(ctx, cleanupItem(t, fx, p), advise); err != nil || calls != 1 {
					t.Fatalf("repeated advice: %v %d", err, calls)
				}
			}
			if got, err := os.ReadFile(filepath.Join(readRoot, name)); err != nil || string(got) != want {
				t.Fatalf("lost data: %q %v", got, err)
			}
		})
	}
}
