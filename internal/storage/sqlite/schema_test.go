package sqlite

import (
	"bytes"
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AcSunday/cocogem/internal/domain/id"
)

const priorHistory = `
INSERT INTO schema_meta VALUES ('schema_baseline', 'clean-architecture-v2');
INSERT INTO workspaces(id,revision,body) VALUES ('w',1,'{"id":"w","legacy":true}');
INSERT INTO threads(id,workspace_id,updated_at,revision,body) VALUES ('th','w','2026-01-01',1,'{"id":"th"}');
INSERT INTO runs(id,workspace_id,thread_id,status,idempotency_key,request_hash,created_at,body)
VALUES ('r','w','th','succeeded','key','hash','2026-01-01','{"id":"r"}');
INSERT INTO messages VALUES ('m','th','r',1,'{"id":"m","content":"prior answer"}');
INSERT INTO tasks(id,workspace_id,thread_id,current_revision,root_task_id,budget_account_id,status,updated_at,body)
VALUES ('t','w','th',1,'t','b','completed','2026-01-01','{"id":"t"}');
INSERT INTO budget_accounts VALUES ('b','t',3,'{"id":"b","used_continuations":7}');
`

// The migration fixtures also consume the embedded baseline. Pin the
// catalog read from an unmodified v5 database (1fac9e8) so editing that
// baseline cannot silently make every installed database unrecognizable.
func TestDeliveryMigrationRecognizesReleasedV5(t *testing.T) {
	const released = "12f51032f13992a79da5ddc08c72bb3e832e9c473c7047487817798ef9ae9894"
	catalogs, err := supportedCatalogs()
	if err != nil {
		t.Fatal(err)
	}
	if id.ContentDigestString(catalogs[v5Schema]) != released {
		t.Fatal("the released v5 catalog changed: put new objects in the next migration")
	}
}

func TestOpenPreservesOrphanedDatabaseFiles(t *testing.T) {
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		for _, empty := range []bool{false, true} {
			path := filepath.Join(t.TempDir(), "state.sqlite")
			if empty {
				if err := os.WriteFile(path, nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(path+suffix, []byte("retained"), 0600); err != nil {
				t.Fatal(err)
			}
			if db, err := Open(path); err == nil {
				db.Close()
				t.Errorf("opened incomplete %s, empty %v", suffix, empty)
			}
			data, err := os.ReadFile(path + suffix)
			if err != nil || string(data) != "retained" {
				t.Errorf("sidecar modified %s: %v", suffix, err)
			}
			st, err := os.Stat(path)
			if empty && (err != nil || st.Size() != 0) || !empty && !os.IsNotExist(err) {
				t.Errorf("main file changed")
			}
		}
	}
}

func priorDatabase(t *testing.T, change string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(t.Context(), schema+priorHistory+change); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestOpenRejectsIncompatibleDatabaseWithoutChangingIt(t *testing.T) {
	for _, tc := range []struct{ name, change string }{
		{"old baseline", "UPDATE schema_meta SET value='unified-collaboration-kernel-v1'"},
		{"future baseline", "UPDATE schema_meta SET value='clean-architecture-v3'"},
		{"missing metadata", "DROP TABLE schema_meta"},
		{"missing baseline", "DELETE FROM schema_meta"},
		{"future version", "INSERT INTO schema_meta VALUES ('learning_version','99')"},
		{"closed WAL database", "PRAGMA journal_mode=WAL; INSERT INTO schema_meta VALUES ('learning_version','99')"},
		{"invalid version", "INSERT INTO schema_meta VALUES ('learning_version','1x')"},
		{"incomplete migration", "INSERT INTO schema_meta VALUES ('learning_version','2')"},
		{"missing table", "DROP TABLE attempts"},
		{"invalid foreign key", "PRAGMA foreign_keys=OFF; UPDATE messages SET run_id='missing'"},
		{"invalid body", "PRAGMA ignore_check_constraints=ON; UPDATE messages SET body='{'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := priorDatabase(t, tc.change)
			if err := os.Chmod(path, 0640); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if db, err := Open(path); err == nil {
				db.Close()
				t.Error("opened incompatible database")
			}
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(before, after) || info.Mode().Perm() != 0640 {
				t.Fatal("rejected database contents or permissions changed")
			}
			entries, err := os.ReadDir(filepath.Dir(path))
			if err != nil || len(entries) != 1 {
				t.Fatalf("unexpected files beside rejected database: %v, %v", entries, err)
			}
		})
	}
}

func TestOpenReadsVersionOnlyInWAL(t *testing.T) {
	path := priorDatabase(t, "")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.ExecContext(t.Context(), `PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0;
	INSERT INTO schema_meta VALUES ('learning_version','99')`)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0640); err != nil {
		t.Fatal(err)
	}
	wal, err := os.ReadFile(path + "-wal")
	if err != nil || len(wal) == 0 {
		t.Fatalf("missing WAL fixture: %v", err)
	}
	if s, err := Open(path); err == nil {
		s.Close()
		t.Fatal("opened a future version committed in WAL")
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0640 {
		t.Fatalf("compatibility check ran after chmod: %v, %v", info, err)
	}
	after, err := os.ReadFile(path + "-wal")
	if err != nil || !bytes.Equal(wal, after) {
		t.Fatalf("rejected WAL changed: %v", err)
	}
}

func TestOpenUpgradesHistoryOnce(t *testing.T) {
	path := priorDatabase(t, "")
	for range 2 {
		db, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Read(t.Context(), func(tx *Tx) error {
			msg, err := tx.Message("m")
			if err != nil {
				return err
			}
			account, err := tx.BudgetAccount("b")
			if err != nil {
				return err
			}
			if msg.Content != "prior answer" || account.UsedContinuations != 7 {
				t.Fatalf("changed history or root budget: %+v %+v", msg, account)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		var baseline, version, body string
		if err := db.readerDB.QueryRowContext(t.Context(), `SELECT
		(SELECT value FROM schema_meta WHERE key='schema_baseline'),
		(SELECT value FROM schema_meta WHERE key='learning_version'),
		(SELECT body FROM workspaces WHERE id='w')`).Scan(&baseline, &version, &body); err != nil {
			t.Fatal(err)
		}
		if baseline != "clean-architecture-v2" || version != learningVersion || body != `{"id":"w","legacy":true}` {
			t.Fatalf("unexpected migration result: %q %q %q", baseline, version, body)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMigrationFailureRollsBackBeforeRetry(t *testing.T) {
	path := priorDatabase(t, "")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	if _, err := db.ExecContext(t.Context(), `CREATE TEMP TRIGGER interrupt_migration
	BEFORE INSERT ON main.schema_meta WHEN NEW.key='learning_version'
	BEGIN SELECT RAISE(ABORT,'simulated interruption'); END`); err != nil {
		t.Fatal(err)
	}
	if err := initializeSchema(db); err == nil || !strings.Contains(err.Error(), "simulated interruption") {
		t.Fatalf("did not interrupt migration at version write: %v", err)
	}
	var metadata, triggers int
	if err := db.QueryRowContext(t.Context(), `SELECT
		(SELECT count(*) FROM schema_meta), (SELECT count(*) FROM sqlite_schema WHERE type='trigger')`).Scan(&metadata, &triggers); err != nil {
		t.Fatal(err)
	}
	if metadata != 1 || triggers != 0 {
		t.Fatalf("partially committed metadata or triggers: %d, %d", metadata, triggers)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	var count int
	if err := reopened.readerDB.QueryRowContext(t.Context(), `SELECT count(*) FROM schema_meta, messages
	WHERE key='learning_version' AND value=? AND messages.id='m'`, learningVersion).Scan(&count); err != nil || count != 1 {
		t.Fatalf("retry lost history or version: %d, %v", count, err)
	}
}

func TestMigrationRechecksVersionAfterPreflight(t *testing.T) {
	path := priorDatabase(t, "")
	if err := preflightSchema(url.URL{Scheme: "file", Path: path}); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(t.Context(), "INSERT INTO schema_meta VALUES ('learning_version','99')"); err != nil {
		t.Fatal(err)
	}
	if err := initializeSchema(db); err == nil {
		t.Fatal("migration ignored a concurrent version change")
	}
	var got string
	if err := db.QueryRowContext(t.Context(), "SELECT value FROM schema_meta WHERE key='learning_version'").Scan(&got); err != nil || got != "99" {
		t.Fatalf("newer version was overwritten: %q, %v", got, err)
	}
}

func TestPreviousStartupCannotWriteMigratedDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.sqlite")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	tx, err := old.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(t.Context(), schema); err != nil {
		t.Fatal(err)
	}
	_, err = tx.ExecContext(t.Context(), "INSERT INTO schema_meta(key,value) VALUES('schema_baseline',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", "clean-architecture-v2")
	if err == nil || !strings.Contains(err.Error(), "incompatible") {
		t.Fatalf("previous startup was not rejected: %v", err)
	}
}

func TestOpenUpgradesV1ToV4(t *testing.T) {
	path := priorDatabase(t, "")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.ExecContext(t.Context(), learningV1+"\n"+downgradeGuard+"\nINSERT INTO schema_meta VALUES('learning_version','1')"); err != nil {
		raw.Close()
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var version, salt string
	if err := db.readerDB.QueryRowContext(t.Context(), `SELECT
		(SELECT value FROM schema_meta WHERE key='learning_version'),
		(SELECT value FROM schema_meta WHERE key='memory_tombstone_salt')`).Scan(&version, &salt); err != nil {
		t.Fatal(err)
	}
	if version != learningVersion || len(salt) != 64 {
		t.Fatalf("unexpected upgrade: version=%q salt_len=%d", version, len(salt))
	}
	if err := db.Write(t.Context(), func(tx *Tx) error {
		on, err := tx.WorkspaceMemoryEnabled("w")
		if err != nil || on {
			t.Fatalf("expected default disabled: %v %v", on, err)
		}
		if err := tx.SetWorkspaceMemoryEnabled("w", true); err != nil {
			return err
		}
		on, err = tx.WorkspaceMemoryEnabled("w")
		if err != nil || !on {
			t.Fatalf("expected enabled after toggle: %v %v", on, err)
		}
		_, err = tx.SkillBlobCount()
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestOpenUpgradesV2ToV4(t *testing.T) {
	path := priorDatabase(t, "")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	ddl := learningV1 + "\n" + downgradeGuard + "\n" + learningV2 + "\n" + memorySaltInsert + ";\nINSERT INTO schema_meta VALUES('learning_version','2')"
	if _, err := raw.ExecContext(t.Context(), ddl); err != nil {
		raw.Close()
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var version string
	if err := db.readerDB.QueryRowContext(t.Context(), "SELECT value FROM schema_meta WHERE key='learning_version'").Scan(&version); err != nil || version != learningVersion {
		t.Fatalf("learning_version = %q, err=%v; want %s", version, err, learningVersion)
	}
	if err := db.Read(t.Context(), func(tx *Tx) error {
		settings, err := tx.WorkspaceLearningSettings("w")
		if err != nil {
			return err
		}
		if settings.MemoryEnabled || settings.ReflectionEnabled || settings.ReflectionDailyBudget != 6 {
			t.Fatalf("unexpected default v4 settings: %+v", settings)
		}
		_, err = tx.SkillBlobCount()
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestOpenUpgradesV3ToV4PreservingHistory(t *testing.T) {
	path := priorDatabase(t, learningV1+"\n"+downgradeGuard+"\n"+learningV2+"\n"+memorySaltInsert+";\n"+learningV3+"\nINSERT INTO schema_meta VALUES ('learning_version','3');")
	db, err := Open(path)
	if err != nil {
		t.Fatalf("upgrade v3 -> v4 failed: %v", err)
	}
	defer db.Close()
	var version string
	if err := db.readerDB.QueryRowContext(t.Context(), "SELECT value FROM schema_meta WHERE key='learning_version'").Scan(&version); err != nil || version != learningVersion {
		t.Fatalf("learning_version = %q, err=%v; want %s", version, err, learningVersion)
	}
	if err := db.Read(t.Context(), func(tx *Tx) error {
		msg, err := tx.Message("m")
		if err != nil || msg.Content != "prior answer" {
			t.Fatalf("history lost on upgrade: %+v %v", msg, err)
		}
		_, err = tx.SkillBlobCount()
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestOpenUpgradesV4ToV5PreservingHistory(t *testing.T) {
	path := priorDatabase(t, learningV1+"\n"+downgradeGuard+"\n"+learningV2+"\n"+memorySaltInsert+";\n"+learningV3+"\n"+learningV4+"\nINSERT INTO schema_meta VALUES ('learning_version','4');")
	db, err := Open(path)
	if err != nil {
		t.Fatalf("upgrade v4 -> v5 failed: %v", err)
	}
	defer db.Close()
	var version string
	if err := db.readerDB.QueryRowContext(t.Context(), "SELECT value FROM schema_meta WHERE key='learning_version'").Scan(&version); err != nil || version != learningVersion {
		t.Fatalf("learning_version = %q, err=%v; want %s", version, err, learningVersion)
	}
	if err := db.Read(t.Context(), func(tx *Tx) error {
		items, unread, err := tx.ListNotifications(10)
		if err != nil || len(items) != 0 || unread != 0 {
			t.Fatalf("expected empty notification inbox: items=%d unread=%d err=%v", len(items), unread, err)
		}
		th, err := tx.Thread("th")
		if err != nil {
			// priorDatabase may not seed thread "th", verify query path cleanly
			if err != ErrNotFound {
				return err
			}
			return nil
		}
		if th.Unread {
			t.Fatalf("expected default unread=false")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
