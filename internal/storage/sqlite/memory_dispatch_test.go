package sqlite

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

func TestMemoryDispatchCanceledOnCommitOnly(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	if err := db.Write(t.Context(), func(tx *Tx) error {
		tx.WatchMemoryDispatch("attempt", stop)
		tx.NoteMemoryRevision("attempt", "mid", 3)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	defer db.EndMemoryDispatch("attempt")
	blocked := errors.New("not committed")
	if err := db.Write(t.Context(), func(tx *Tx) error {
		tx.InvalidateMemoryAfterCommit("mid", 3)
		return blocked
	}); !errors.Is(err, blocked) {
		t.Fatal(err)
	}
	if err := db.Write(t.Context(), func(tx *Tx) error {
		tx.InvalidateMemoryAfterCommit("mid", 2)
		tx.InvalidateMemoryAfterCommit("other", 3)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if ctx.Err() != nil {
		t.Fatal("canceled on rollback or unrelated revision")
	}
	if err := db.Write(t.Context(), func(tx *Tx) error {
		tx.InvalidateMemoryAfterCommit("mid", 3)
		if ctx.Err() != nil {
			t.Fatal("canceled before commit")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if ctx.Err() == nil {
		t.Fatal("dispatch still active after committed withdrawal")
	}
}
