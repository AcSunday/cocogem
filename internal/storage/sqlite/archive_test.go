package sqlite

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
)

func seedArchiveRun(t *testing.T, s *Store, wsID, threadID, runID, status string, finishedAt time.Time, eventCount int, payloadSize int) {
	t.Helper()
	ts := finishedAt.UTC().Format(time.RFC3339)
	if err := s.Write(t.Context(), func(tx *Tx) error {
		if _, err := tx.Workspace(wsID); err != nil {
			if err := tx.SaveWorkspace(domws.Workspace{ID: wsID, Name: wsID, Revision: 1}); err != nil {
				return err
			}
		}
		if _, err := tx.ThreadAny(threadID); err != nil {
			if err := tx.SaveThread(domconv.Thread{ID: threadID, WorkspaceID: wsID, Title: threadID, Revision: 1, UpdatedAt: ts}); err != nil {
				return err
			}
		}
		run := domexec.Run{
			ID:          runID,
			WorkspaceID: wsID,
			ThreadID:    threadID,
			Status:      status,
			CreatedAt:   ts,
		}
		if status != "running" && status != "queued" && status != "canceling" {
			run.FinishedAt = ts
		}
		if err := tx.InsertRun(run, "key-"+runID, "hash-"+runID); err != nil {
			return err
		}
		step := domexec.Step{ID: "step-" + runID, RunID: runID, AgentID: "ag-1", Status: "succeeded"}
		if err := tx.SaveStep(step); err != nil {
			return err
		}
		att := domexec.Attempt{ID: "att-" + runID, RunID: runID, StepID: step.ID, Number: 1, Status: "succeeded", InputTokens: 120, OutputTokens: 45, UsageKnown: true, StartedAt: ts, FinishedAt: ts}
		if err := tx.SaveAttempt(att); err != nil {
			return err
		}
		msg := domconv.Message{ID: "msg-" + runID, ThreadID: threadID, RunID: runID, Role: "assistant", Content: "preserved message for " + runID, CreatedAt: ts}
		if err := tx.SaveMessage(msg); err != nil {
			return err
		}
		if _, err := tx.tx.ExecContext(tx.ctx, `INSERT INTO message_chunks(message_id, seq, content) VALUES(?, 1, ?)`, msg.ID, "preserved chunk "+runID); err != nil {
			return err
		}
		if err := tx.SaveArtifact(domconv.Artifact{ID: "art-" + runID, Version: 1, ThreadID: threadID, RunID: runID, Revision: 1, Type: "note", Title: "artifact " + runID, Body: "kept", CreatedAt: ts}); err != nil {
			return err
		}
		if err := tx.SaveSource(domconv.Source{ID: "src-" + runID, WorkspaceID: wsID, ThreadID: threadID, RunID: runID, Kind: "file", Title: "src", Content: "evidence"}); err != nil {
			return err
		}
		pad := strings.Repeat("x", payloadSize)
		for i := 0; i < eventCount; i++ {
			kind := "tool_finished"
			data := map[string]any{"n": i, "pad": pad}
			if i == 0 {
				kind = "skill_read"
				data = map[string]any{"skill_id": "file-delivery", "step_id": step.ID, "observed_at": ts}
			}
			if err := tx.AppendEvent(runID, step.ID, "ag-1", kind, data); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestArchiveColdEvents30DayBoundaryAndPreservation(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "state.sqlite")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// New DBs start with PRAGMA auto_vacuum = 2 (INCREMENTAL).
	var vacMode int
	if err := s.readerDB.QueryRowContext(t.Context(), `PRAGMA auto_vacuum`).Scan(&vacMode); err != nil || vacMode != 2 {
		t.Fatalf("new state.sqlite auto_vacuum = %d, err = %v (want 2)", vacMode, err)
	}

	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	d45 := now.AddDate(0, 0, -45) // 2026-11
	d35 := now.AddDate(0, 0, -35) // 2026-11
	d32 := now.AddDate(0, 0, -32) // 2026-11
	d10 := now.AddDate(0, 0, -10) // 2026-12

	seedArchiveRun(t, s, "ws-1", "th-1", "r-ok-45", "succeeded", d45, 5, 64)
	seedArchiveRun(t, s, "ws-1", "th-1", "r-fail-35", "failed", d35, 3, 64)
	seedArchiveRun(t, s, "ws-1", "th-1", "r-cancel-32", "canceled", d32, 3, 64)
	seedArchiveRun(t, s, "ws-1", "th-1", "r-int-45", "interrupted", d45, 2, 64)
	seedArchiveRun(t, s, "ws-1", "th-1", "r-yield-45", "yielded", d45, 2, 64)
	seedArchiveRun(t, s, "ws-1", "th-1", "r-recent-10", "succeeded", d10, 2, 64)

	stats, err := s.ArchiveColdEvents(t.Context(), ArchiveOptions{
		RetentionDays: DefaultEventsArchiveDays,
		Now:           func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	if stats.ArchivedRuns != 3 || stats.ArchivedEvents != 11 {
		t.Fatalf("unexpected archive stats: %+v", stats)
	}

	// Verify hot events are deleted ONLY for the 3 strictly terminal >30d runs.
	hotCount := func(runID string) int {
		var n int
		_ = s.readerDB.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM events WHERE run_id=?`, runID).Scan(&n)
		return n
	}
	for _, id := range []string{"r-ok-45", "r-fail-35", "r-cancel-32"} {
		if n := hotCount(id); n != 0 {
			t.Fatalf("expected 0 hot events for archived run %s, got %d", id, n)
		}
	}
	for _, id := range []string{"r-int-45", "r-yield-45", "r-recent-10"} {
		if n := hotCount(id); n != 2 {
			t.Fatalf("expected 2 hot events retained for run %s, got %d", id, n)
		}
	}

	// Verify monthly archive file exists with zero WAL/SHM sidecars.
	month := d45.Format("2006-01")
	archivePath := filepath.Join(s.ArchiveDir(), "runs-"+month+".sqlite")
	if _, err := os.Stat(archivePath); err != nil {
		t.Fatalf("expected monthly archive %s: %v", archivePath, err)
	}
	for _, sfx := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Stat(archivePath + sfx); !os.IsNotExist(err) {
			t.Fatalf("unexpected sidecar %s beside closed cold archive", archivePath+sfx)
		}
	}

	// TTL=0 preservation invariant: messages, chunks, artifacts, sources, attempts untouched.
	if err := s.Read(t.Context(), func(tx *Tx) error {
		msg, err := tx.Message("msg-r-ok-45")
		if err != nil || msg.Content != "preserved message for r-ok-45" {
			t.Fatalf("message lost or mutated: %+v err=%v", msg, err)
		}
		var chunk string
		if err := tx.tx.QueryRowContext(tx.ctx, `SELECT content FROM message_chunks WHERE message_id='msg-r-ok-45'`).Scan(&chunk); err != nil || chunk != "preserved chunk r-ok-45" {
			t.Fatalf("message chunk lost: %q err=%v", chunk, err)
		}
		art, err := tx.Artifact("art-r-ok-45", 1)
		if err != nil || art.Body != "kept" {
			t.Fatalf("artifact lost: %+v err=%v", art, err)
		}
		src, err := tx.Source("src-r-ok-45")
		if err != nil || src.Content != "evidence" {
			t.Fatalf("source lost: %+v err=%v", src, err)
		}
		var inTok, outTok int64
		if err := tx.tx.QueryRowContext(tx.ctx, `SELECT input_tokens, output_tokens FROM attempts WHERE id='att-r-ok-45'`).Scan(&inTok, &outTok); err != nil || inTok != 120 || outTok != 45 {
			t.Fatalf("attempt usage lost: in=%d out=%d err=%v", inTok, outTok, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Transparent read-only fallback across ALL 5 event read APIs.
	if err := s.Read(t.Context(), func(tx *Tx) error {
		page1, err := tx.EventPage("r-ok-45", 0, 2)
		if err != nil || len(page1.Items) != 2 || page1.NextCursor != "2" {
			t.Fatalf("archived EventPage page1 = %+v err=%v", page1, err)
		}
		page2, err := tx.EventPage("r-ok-45", 2, 10)
		if err != nil || len(page2.Items) != 3 || page2.NextCursor != "" {
			t.Fatalf("archived EventPage page2 = %+v err=%v", page2, err)
		}
		all, err := tx.Events("r-ok-45", 0)
		if err != nil || len(all) != 5 {
			t.Fatalf("archived Events = %d err=%v", len(all), err)
		}
		byType, err := tx.EventsByType("r-ok-45", "skill_read")
		if err != nil || len(byType) != 1 {
			t.Fatalf("archived EventsByType = %d err=%v", len(byType), err)
		}
		cursor, err := tx.Cursor("r-ok-45")
		if err != nil || cursor != 5 {
			t.Fatalf("archived Cursor = %d err=%v", cursor, err)
		}
		reads, err := tx.SkillReadEvents("r-ok-45")
		if err != nil || len(reads) != 1 || reads[0].SkillID != "file-delivery" {
			t.Fatalf("archived SkillReadEvents = %+v err=%v", reads, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Idempotent re-run does nothing.
	again, err := s.ArchiveColdEvents(t.Context(), ArchiveOptions{
		RetentionDays: DefaultEventsArchiveDays,
		Now:           func() time.Time { return now },
	})
	if err != nil || again.ArchivedRuns != 0 || again.ArchivedEvents != 0 {
		t.Fatalf("expected idempotent no-op, got %+v err=%v", again, err)
	}
}

func TestArchiveCrashRecoveryAndCorruptFailOpen(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(filepath.Join(dir, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	d45 := now.AddDate(0, 0, -45)
	seedArchiveRun(t, s, "ws-1", "th-1", "r-crash", "succeeded", d45, 4, 64)

	// Simulate crash right after Phase 2: copy into cold archive while keeping hot rows.
	var evs []rawEventRow
	if err := s.Read(t.Context(), func(tx *Tx) error {
		rows, err := tx.tx.QueryContext(tx.ctx, `SELECT run_id, seq, type, body FROM events WHERE run_id='r-crash' ORDER BY seq`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r rawEventRow
			if err := rows.Scan(&r.runID, &r.seq, &r.kind, &r.body); err != nil {
				return err
			}
			evs = append(evs, r)
		}
		return rows.Err()
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(s.ArchiveDir(), 0700); err != nil {
		t.Fatal(err)
	}
	month := d45.Format("2006-01")
	if err := writeMonthlyArchive(t.Context(), s.ArchiveDir(), month, evs, map[string]int{"r-crash": 4}); err != nil {
		t.Fatal(err)
	}

	// Resume archive -> zero duplicates, hot rows removed.
	stats, err := s.ArchiveColdEvents(t.Context(), ArchiveOptions{
		RetentionDays: DefaultEventsArchiveDays,
		Now:           func() time.Time { return now },
	})
	if err != nil || stats.ArchivedRuns != 1 || stats.ArchivedEvents != 4 {
		t.Fatalf("crash recovery archive stats = %+v err=%v", stats, err)
	}
	_ = s.Read(t.Context(), func(tx *Tx) error {
		all, err := tx.Events("r-crash", 0)
		if err != nil || len(all) != 4 {
			t.Fatalf("expected 4 unique events after crash recovery, got %d err=%v", len(all), err)
		}
		return nil
	})

	// Corrupt cold archive file -> fail-open gracefully without breaking messages.
	archivePath := filepath.Join(s.ArchiveDir(), "runs-"+month+".sqlite")
	if err := os.WriteFile(archivePath, []byte("corrupted archive bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.Read(t.Context(), func(tx *Tx) error {
		if page, err := tx.EventPage("r-crash", 0, 10); err != nil || len(page.Items) != 0 {
			t.Fatalf("corrupt archive should fail open: page=%+v err=%v", page, err)
		}
		if cur, err := tx.Cursor("r-crash"); err != nil || cur != 0 {
			t.Fatalf("corrupt archive cursor should fail open: %d err=%v", cur, err)
		}
		if msg, err := tx.Message("msg-r-crash"); err != nil || !strings.Contains(msg.Content, "preserved") {
			t.Fatalf("message must stay readable despite corrupt archive: %+v err=%v", msg, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestArchiveRequireIdleSpaceReclaimAndDeleteCascade(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "state.sqlite")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	d45 := now.AddDate(0, 0, -45)
	seedArchiveRun(t, s, "ws-1", "th-1", "r-big", "succeeded", d45, 40, 8192)
	seedArchiveRun(t, s, "ws-1", "th-2", "r-active", "running", now, 1, 64)

	// RequireIdle blocks archiving while a run is active.
	if st, err := s.ArchiveColdEvents(t.Context(), ArchiveOptions{
		RetentionDays: DefaultEventsArchiveDays,
		RequireIdle:   true,
		Now:           func() time.Time { return now },
	}); err != nil || st.ArchivedRuns != 0 {
		t.Fatalf("expected RequireIdle to skip archiving, got %+v err=%v", st, err)
	}

	// Settle active run and archive bulk events -> measure page/size reclamation.
	if err := s.Write(t.Context(), func(tx *Tx) error {
		return tx.exec(`UPDATE runs SET status='succeeded' WHERE id='r-active'`)
	}); err != nil {
		t.Fatal(err)
	}
	_, _ = s.writerDB.ExecContext(t.Context(), `PRAGMA wal_checkpoint(TRUNCATE)`)
	var pagesBefore int
	_ = s.readerDB.QueryRowContext(t.Context(), `PRAGMA page_count`).Scan(&pagesBefore)

	stats, err := s.ArchiveColdEvents(t.Context(), ArchiveOptions{
		RetentionDays: DefaultEventsArchiveDays,
		RequireIdle:   true,
		Now:           func() time.Time { return now },
	})
	if err != nil || stats.ArchivedRuns != 1 || stats.ArchivedEvents != 40 {
		t.Fatalf("bulk archive stats = %+v err=%v", stats, err)
	}
	_, _ = s.writerDB.ExecContext(t.Context(), `PRAGMA wal_checkpoint(TRUNCATE)`)
	var pagesAfter int
	_ = s.readerDB.QueryRowContext(t.Context(), `PRAGMA page_count`).Scan(&pagesAfter)
	t.Logf("state.sqlite page_count before=%d after=%d reclaimed=%d vacuum_mode=%d", pagesBefore, pagesAfter, stats.ReclaimedPages, stats.VacuumMode)
	if pagesAfter >= pagesBefore {
		t.Fatalf("expected state.sqlite page_count to shrink after incremental_vacuum: before=%d after=%d", pagesBefore, pagesAfter)
	}

	// Permanent DeleteThread scrubs archived rows and removes the empty monthly file.
	month := d45.Format("2006-01")
	archivePath := filepath.Join(s.ArchiveDir(), "runs-"+month+".sqlite")
	if _, err := os.Stat(archivePath); err != nil {
		t.Fatalf("expected archive before DeleteThread: %v", err)
	}
	if err := s.Write(t.Context(), func(tx *Tx) error {
		return tx.DeleteThread("th-1")
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(archivePath); !os.IsNotExist(err) {
		t.Fatalf("expected empty monthly archive removed after DeleteThread, err=%v", err)
	}
}

func TestArchiveLegacyAutoVacuumZeroUpgradesOnIdle(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "state.sqlite")
	// Build a legacy DB with auto_vacuum = 0 (NONE).
	raw, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.ExecContext(t.Context(), schema+"\n"+learningV1+"\n"+downgradeGuard+"\n"+learningV2+"\n"+memorySaltInsert+";\n"+learningV3+"\n"+learningV4+"\n"+learningV5+`
		INSERT INTO schema_meta(key,value) VALUES('schema_baseline','`+schemaBaseline+`');
		INSERT INTO schema_meta(key,value) VALUES('learning_version','`+learningVersion+`');`); err != nil {
		raw.Close()
		t.Fatal(err)
	}
	_ = raw.Close()

	s, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var modeBefore int
	_ = s.readerDB.QueryRowContext(t.Context(), `PRAGMA auto_vacuum`).Scan(&modeBefore)
	if modeBefore != 0 {
		t.Fatalf("expected legacy fixture auto_vacuum=0, got %d", modeBefore)
	}

	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	seedArchiveRun(t, s, "ws-1", "th-1", "r-leg", "succeeded", now.AddDate(0, 0, -45), 10, 4096)

	stats, err := s.ArchiveColdEvents(t.Context(), ArchiveOptions{
		RetentionDays: DefaultEventsArchiveDays,
		RequireIdle:   true,
		Now:           func() time.Time { return now },
	})
	if err != nil || stats.ArchivedRuns != 1 {
		t.Fatalf("legacy archive stats = %+v err=%v", stats, err)
	}
	var writerModeAfter, freshModeAfter int
	if err := s.writerDB.QueryRowContext(t.Context(), `PRAGMA auto_vacuum`).Scan(&writerModeAfter); err != nil {
		t.Fatal(err)
	}
	checkDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer checkDB.Close()
	if err := checkDB.QueryRowContext(t.Context(), `PRAGMA auto_vacuum`).Scan(&freshModeAfter); err != nil {
		t.Fatal(err)
	}
	if stats.VacuumMode != 2 || writerModeAfter != 2 || freshModeAfter != 2 {
		t.Fatalf("expected legacy DB upgraded to auto_vacuum=2 (INCREMENTAL), got writer=%d fresh=%d stats=%+v", writerModeAfter, freshModeAfter, stats)
	}
}
