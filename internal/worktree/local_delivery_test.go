package worktree

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func TestLocalAcceptanceRechecksExactCandidateAfterPreview(t *testing.T) {
	db, root, run := executionFixture(t)
	m := New(db, t.TempDir(), "owner")
	ctx := t.Context()
	item, err := m.Prepare(ctx, run)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(item.Path, "main.txt")
	if err := os.WriteFile(file, []byte("reviewed"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.Finish(ctx, item.ID); err != nil {
		t.Fatal(err)
	}
	var finished domexec.WorkspaceExecution
	if err := db.Read(ctx, func(tx *store.Tx) error { var err error; finished, err = tx.Execution(item.ID); return err }); err != nil {
		t.Fatal(err)
	}
	if preview, err := m.CheckLocalDelivery(ctx, item.ID, run.TaskID, finished.TreeDigest); err != nil || len(preview.AppliedPaths) != 1 {
		t.Fatalf("preview %+v, %v", preview, err)
	}
	if err := os.WriteFile(file, []byte("late edit"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ApplyLocalDelivery(ctx, item.ID, run.TaskID, finished.TreeDigest); !errors.Is(err, ErrApplyConflict) {
		t.Fatalf("applied unreviewed version: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(root, "main.txt")); err != nil || string(data) != "baseline" {
		t.Fatalf("modified original: %q %v", data, err)
	}
	if err := os.WriteFile(file, []byte("reviewed"), 0600); err != nil {
		t.Fatal(err)
	}
	if res, err := m.ApplyLocalDelivery(ctx, item.ID, run.TaskID, finished.TreeDigest); err != nil || res.Execution.Status != "applied" {
		t.Fatalf("failed to apply approved version: %+v %v", res, err)
	}
	if _, err := m.ApplyLocalDelivery(ctx, item.ID, run.TaskID, finished.TreeDigest); err == nil {
		t.Fatal("applied twice")
	}
}

func TestLocalAcceptanceRejectsSymlinkedDestination(t *testing.T) {
	db, root, run := executionFixture(t)
	m := New(db, t.TempDir(), "owner")
	item, err := m.Prepare(t.Context(), run)
	if err != nil {
		t.Fatal(err)
	}
	dst := t.TempDir()
	if err := os.Mkdir(filepath.Join(item.Path, "notes"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(item.Path, "notes", "new.md"), []byte("version"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.Finish(t.Context(), item.ID); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dst, filepath.Join(root, "notes")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Apply(t.Context(), item.ID); err == nil {
		t.Fatal("applied outside project")
	}
	if _, err := os.Stat(filepath.Join(dst, "new.md")); !os.IsNotExist(err) {
		t.Fatal("wrote outside project")
	}
}

func TestLocalApplyDoesNotCrossIntoNestedCheckout(t *testing.T) {
	db, root, run, git := gitExecutionFixture(t)
	m := New(db, t.TempDir(), "owner")
	item, err := m.Prepare(t.Context(), run)
	if err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(root, "worker")
	git(root, "init", nested)
	if err := os.Mkdir(filepath.Join(item.Path, "worker"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(item.Path, "worker", "settings.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.Finish(t.Context(), item.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Apply(t.Context(), item.ID); err == nil {
		t.Fatal("applied into nested repository")
	}
	if _, err := os.Stat(filepath.Join(nested, "settings.json")); !os.IsNotExist(err) {
		t.Fatal("wrote across project boundary")
	}
}
