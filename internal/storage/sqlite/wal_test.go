package sqlite

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/AcSunday/cocogem/internal/domain/conversation"
	"github.com/AcSunday/cocogem/internal/domain/execution"
	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/domain/task"
	"github.com/AcSunday/cocogem/internal/domain/workspace"
)

// TestWALGuardrail4ReadAfterWriteAndConcurrentRead proves:
// 1) Inside Write/WriteTx, reads immediately see uncommitted writes on the same write connection.
// 2) Concurrent Read calls run on readerDB without blocking on writeMu and do not see uncommitted data.
// 3) Once Write commits, subsequent Read calls see the committed state immediately.
func TestWALGuardrail4ReadAfterWriteAndConcurrentRead(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	ws1 := workspace.Workspace{ID: "ws-initial", Name: "Initial", Revision: 1, CreatedAt: id.Now()}
	if err := s.Write(t.Context(), func(tx *Tx) error {
		return tx.SaveWorkspace(ws1)
	}); err != nil {
		t.Fatal(err)
	}

	entered := make(chan struct{})
	release := make(chan struct{})
	writeErr := make(chan error, 1)

	go func() {
		writeErr <- s.WriteTx(t.Context(), func(tx *Tx) error {
			ws2 := workspace.Workspace{ID: "ws-uncommitted", Name: "Pending", Revision: 1, CreatedAt: id.Now()}
			if err := tx.SaveWorkspace(ws2); err != nil {
				return err
			}
			// Guardrail 4: read-after-write inside the same WriteTx MUST observe ws2.
			got, err := tx.Workspace(ws2.ID)
			if err != nil {
				return err
			}
			if got.Name != "Pending" {
				t.Errorf("read-after-write inside WriteTx got %+v, want Pending", got)
			}
			close(entered)
			<-release
			return nil
		})
	}()

	<-entered

	// Concurrent Read on readerDB must complete promptly while writeMu is held,
	// observing ws1 and NOT the uncommitted ws2.
	readDone := make(chan error, 1)
	go func() {
		readDone <- s.Read(t.Context(), func(tx *Tx) error {
			got, err := tx.Workspace(ws1.ID)
			if err != nil {
				return err
			}
			if got.Name != "Initial" {
				t.Errorf("concurrent reader got %+v", got)
			}
			if _, err := tx.Workspace("ws-uncommitted"); err == nil {
				t.Errorf("concurrent reader observed uncommitted write")
			}
			return nil
		})
	}()

	select {
	case err := <-readDone:
		if err != nil {
			t.Fatalf("concurrent read failed while WriteTx held lock: %v", err)
		}
	case <-time.After(3 * time.Second):
		close(release)
		t.Fatal("concurrent Read blocked on writeMu during active WriteTx")
	}

	close(release)
	if err := <-writeErr; err != nil {
		t.Fatalf("WriteTx failed: %v", err)
	}

	// Post-commit Read must observe ws-uncommitted immediately.
	if err := s.Read(t.Context(), func(tx *Tx) error {
		got, err := tx.Workspace("ws-uncommitted")
		if err != nil {
			return err
		}
		if got.Name != "Pending" {
			t.Fatalf("post-commit read got %+v", got)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// TestSaveRunHasZeroHiddenTaskOrBudgetSideEffects enforces Rule 3.2 #3:
// transitioning a run to terminal status via SaveRun must NOT implicitly alter
// Task or BudgetAccount; callers must call TaskRunFinished explicitly.
func TestSaveRunHasZeroHiddenTaskOrBudgetSideEffects(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	now := id.Now()
	ws := workspace.Workspace{ID: "ws-1", Name: "W", Revision: 1, CreatedAt: now}
	th := conversation.Thread{ID: "th-1", WorkspaceID: ws.ID, Title: "T", Revision: 1, UpdatedAt: now}
	tk := task.Task{
		ID: "tk-1", WorkspaceID: ws.ID, ThreadID: th.ID, CurrentRevision: 1,
		RootTaskID: "tk-1", BudgetAccountID: "ba-1", Status: "ready", CreatedAt: now, UpdatedAt: now,
	}
	acct := task.BudgetAccount{
		ID: "ba-1", RootTaskID: tk.ID, Policy: task.DefaultBudgetPolicy(), Revision: 1, UpdatedAt: now,
	}
	run := execution.Run{
		ID: "run-1", WorkspaceID: ws.ID, ThreadID: th.ID, TaskID: tk.ID, TaskRevision: 1,
		BudgetAccountID: acct.ID, Status: "running", WriteBranch: true, CreatedAt: now,
	}

	if err := s.Write(t.Context(), func(tx *Tx) error {
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		if err := tx.SaveThread(th); err != nil {
			return err
		}
		if err := tx.InsertTask(tk); err != nil {
			return err
		}
		if err := tx.InsertBudgetAccount(acct); err != nil {
			return err
		}
		if err := tx.InsertRun(run, "key-1", "hash-1"); err != nil {
			return err
		}
		if err := tx.TaskRunStarted(&run); err != nil {
			return err
		}
		return tx.SaveRun(run)
	}); err != nil {
		t.Fatal(err)
	}

	// Mark run succeeded via SaveRun alone — must NOT silently mutate task or budget.
	run.Status = "succeeded"
	run.FinishedAt = id.Now()
	if err := s.Write(t.Context(), func(tx *Tx) error {
		return tx.SaveRun(run)
	}); err != nil {
		t.Fatal(err)
	}

	if err := s.Read(t.Context(), func(tx *Tx) error {
		gotTask, err := tx.Task(tk.ID)
		if err != nil {
			return err
		}
		if gotTask.Status != "active" || gotTask.CurrentRunID != run.ID {
			t.Fatalf("SaveRun secretly mutated Task: %+v", gotTask)
		}
		gotAcct, err := tx.BudgetAccount(acct.ID)
		if err != nil {
			return err
		}
		if gotAcct.ActiveBranches != 1 || gotAcct.ActiveWriters != 1 {
			t.Fatalf("SaveRun secretly mutated BudgetAccount: %+v", gotAcct)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Explicit TaskRunFinished releases both task and budget cleanly.
	if err := s.Write(t.Context(), func(tx *Tx) error {
		return tx.TaskRunFinished(run)
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Read(t.Context(), func(tx *Tx) error {
		gotTask, err := tx.Task(tk.ID)
		if err != nil {
			return err
		}
		if gotTask.Status != "ready" || gotTask.CurrentRunID != "" {
			t.Fatalf("TaskRunFinished did not release task: %+v", gotTask)
		}
		gotAcct, err := tx.BudgetAccount(acct.ID)
		if err != nil {
			return err
		}
		if gotAcct.ActiveBranches != 0 || gotAcct.ActiveWriters != 0 {
			t.Fatalf("TaskRunFinished did not release budget: %+v", gotAcct)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// TestStorageImportsOnlyDomain enforces Rule 3.2 #3: internal/storage/sqlite
// must never reverse-import business packages like contextplan, project or workflow.
func TestStorageImportsOnlyDomain(t *testing.T) {
	fset := token.NewFileSet()
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		file, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		for _, imp := range file.Imports {
			pkg, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatalf("unquote %s: %v", imp.Path.Value, err)
			}
			if strings.HasPrefix(pkg, "github.com/AcSunday/cocogem/") &&
				!strings.HasPrefix(pkg, "github.com/AcSunday/cocogem/internal/domain/") {
				t.Errorf("%s reverse-imports forbidden internal package %q", path, pkg)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
