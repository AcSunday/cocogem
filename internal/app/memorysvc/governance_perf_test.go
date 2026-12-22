package memorysvc

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/AcSunday/cocogem/internal/domain/conversation"
	"github.com/AcSunday/cocogem/internal/domain/execution"
	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/domain/memory"
	"github.com/AcSunday/cocogem/internal/domain/workspace"
	"github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func governanceSnapshot(t *testing.T, n int) ([]byte, memory.Entry) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "seed.sqlite")
	db, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := New(db)
	if err := db.Write(t.Context(), func(tx *sqlite.Tx) error {
		if err := tx.SaveWorkspace(workspace.Workspace{ID: "w", Revision: 1}); err != nil {
			return err
		}
		if err := tx.SaveAgent(workspace.Agent{ID: "a", WorkspaceID: "w", DisplayName: "A", Handle: "a", Revision: 1}); err != nil {
			return err
		}
		if err := tx.SaveThread(conversation.Thread{ID: "th", WorkspaceID: "w", Revision: 1}); err != nil {
			return err
		}
		if err := tx.InsertRun(execution.Run{ID: "run", ThreadID: "th", WorkspaceID: "w", Status: "succeeded"}, "key", "digest"); err != nil {
			return err
		}
		return tx.SaveStep(execution.Step{ID: "step", RunID: "run", AgentID: "a", Status: "succeeded"})
	}); err != nil {
		t.Fatal(err)
	}
	e := decided(t, s, proposed(t, s, "w", sampleProposal()), "approve")
	if err := db.Write(t.Context(), func(tx *sqlite.Tx) error {
		for i := range n {
			a := execution.Attempt{ID: fmt.Sprintf("attempt-%05d", i), RunID: "run", StepID: "step", Number: i + 1, Status: "succeeded"}
			if err := tx.SaveAttempt(a); err != nil {
				return err
			}
			if err := tx.SaveMemoryUse(memory.Use{AttemptID: a.ID, MemoryID: e.ID, MemberID: "a", Revision: 1, Event: "presented", CallKey: "auto"}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Read(t.Context(), func(tx *sqlite.Tx) error {
		uses, err := tx.RunMemoryUses("run")
		if err == nil && len(uses) != n {
			t.Fatalf("missing references: %d of %d", len(uses), n)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path + "-wal"); err == nil && info.Size() > 0 {
		t.Fatal("uncheckpointed test database")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data, e
}

func openGovernanceCopy(t *testing.T, path string, data []byte) *Service {
	t.Helper()
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	db, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	return New(db)
}

// Isolated, stopped snapshots allow the exact same active revision and
// 10,000 distinct dependent attempts to be used for every measured decision.
func TestMemoryInvalidationTenThousand(t *testing.T) {
	if os.Getenv("COCOGEM_MEMORY_PERF") != "1" {
		t.Skip("set COCOGEM_MEMORY_PERF=1 for the 10k reference replay")
	}
	data, e := governanceSnapshot(t, 10000)
	cut := id.Now()
	for _, action := range []string{"revoke", "forget"} {
		var writes, probes []time.Duration
		hits := 0
		for i := range 33 {
			path := filepath.Join(t.TempDir(), "replay.sqlite")
			s := openGovernanceCopy(t, path, data)
			read := func() error {
				return s.db.Read(t.Context(), func(tx *sqlite.Tx) error {
					_, err := s.Read(tx, "w", "a", cut, e.ID, e.Revision)
					return err
				})
			}
			if err := read(); err != nil {
				t.Fatal("baseline read", err)
			}
			d := decision(e, action)
			d.ConfirmForget = action == "forget"
			start := time.Now()
			_, err := s.Decide(t.Context(), e.ID, e.Generation, d)
			confirmed := time.Now()
			if err != nil {
				t.Fatal(err)
			}
			err = read()
			denied := time.Now()
			if err == nil {
				hits++
			} else if !errors.Is(err, sqlite.ErrNotFound) {
				t.Fatal(err)
			}
			if got := search(t, s, "w", "a", cut, memory.Query{Text: "中文"}); len(got.Items) > 0 {
				hits++
			}
			if i >= 3 {
				writes = append(writes, confirmed.Sub(start))
				probes = append(probes, denied.Sub(confirmed))
			}
			if err := s.db.Close(); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		}
		slices.Sort(writes)
		slices.Sort(probes)
		t.Logf("%s refs=10000 warmup=3 measured=30 write_p50=%s write_p95=%s write_max=%s confirmed_to_first_denial_p95=%s forbidden_hits=%d/66", action, writes[14], writes[28], writes[29], probes[28], hits)
		if hits != 0 || writes[28] > 200*time.Millisecond {
			t.Errorf("invalidation gate failed: %s", action)
		}
	}
}

func TestFailedForgetRollsBackAndCleanupResumes(t *testing.T) {
	data, e := governanceSnapshot(t, 2)
	path := filepath.Join(t.TempDir(), "restart.sqlite")
	s := openGovernanceCopy(t, path, data)
	d := decision(e, "forget")
	d.ConfirmForget = true
	interrupted := errors.New("interrupted before commit")
	err := s.db.Write(t.Context(), func(tx *sqlite.Tx) error {
		if _, err := decide(tx, e.ID, e.Generation, d); err != nil {
			return err
		}
		return interrupted
	})
	if !errors.Is(err, interrupted) {
		t.Fatal(err)
	}
	if page := search(t, s, "w", "a", id.Now(), memory.Query{Text: "中文"}); len(page.Items) != 1 {
		t.Fatal("rolled back content lost")
	}
	if err := s.db.Read(t.Context(), func(tx *sqlite.Tx) error {
		has, err := tx.HasMemoryCleanup()
		if has {
			t.Fatal("rolled back cleanup escaped")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	receipt, err := s.Decide(t.Context(), e.ID, e.Generation, d)
	if err != nil || !receipt.CleanupPending {
		t.Fatal(receipt, err)
	}
	if err := s.db.Write(t.Context(), func(tx *sqlite.Tx) error {
		if ok, err := tx.ProcessMemoryCleanup(); err != nil || !ok {
			t.Fatalf("missing job: %v", err)
		}
		return interrupted
	}); !errors.Is(err, interrupted) {
		t.Fatal(err)
	}
	if err := s.db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sqlite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Write(t.Context(), func(tx *sqlite.Tx) error {
		if _, err := tx.MemoryRevision(e.ID, 1); !errors.Is(err, sqlite.ErrNotFound) {
			t.Fatal("revision retained")
		}
		for _, expected := range []bool{true, false} {
			if worked, err := tx.ProcessMemoryCleanup(); err != nil || worked != expected {
				t.Fatalf("unexpected cleanup: %v %v", worked, err)
			}
		}
		if _, err := tx.ForgottenReceipt(e.ID); err != nil {
			return err
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	receipt, err = New(db).Decide(t.Context(), e.ID, e.Generation, d)
	if err != nil || receipt.CleanupPending || receipt.Body != "" || receipt.Status != "forgotten" {
		t.Fatal(receipt, err)
	}
}
