package sqlite

import (
	"path/filepath"
	"strings"
	"testing"
)

// A short delivery must cost the same number of lookups in a long thread.
// The number of SQL statements alone cannot catch a scan inside the
// correlated subquery. Check how SQLite looks up replies without a timer.
func TestTaskSnapshotSeeksDeliveredMessagesByID(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "tasks.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	err = db.Read(t.Context(), func(tx *Tx) error {
		plan, err := tx.tx.QueryContext(t.Context(), "EXPLAIN QUERY PLAN "+taskSnapshotQuery, "[]", `["task"]`)
		if err != nil {
			return err
		}
		defer plan.Close()
		var lookup string
		for plan.Next() {
			var id, parent, unused int
			var operation string
			if err := plan.Scan(&id, &parent, &unused, &operation); err != nil {
				return err
			}
			if strings.HasPrefix(operation, "SEARCH m ") || strings.HasPrefix(operation, "SCAN m ") {
				lookup = operation
			}
		}
		if err := plan.Err(); err != nil {
			return err
		}
		if !strings.Contains(lookup, "(id=?)") {
			t.Errorf("expected a point lookup for each delivered message, got %q", lookup)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
