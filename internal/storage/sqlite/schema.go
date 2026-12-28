package sqlite

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"net/url"
	"os"
	"sync"
)

const schemaBaseline = "clean-architecture-v2"
const learningVersion = "6"

//go:embed learning_v1.sql
var learningV1 string

//go:embed learning_v2.sql
var learningV2 string

//go:embed learning_v3.sql
var learningV3 string

//go:embed learning_v4.sql
var learningV4 string

//go:embed learning_v5.sql
var learningV5 string

//go:embed delivery_events.sql
var deliveryEvents string

const memorySaltInsert = `INSERT OR IGNORE INTO schema_meta(key,value) VALUES('memory_tombstone_salt', lower(hex(randomblob(32))))`

const downgradeGuard = `
CREATE TRIGGER reject_baseline_update BEFORE UPDATE ON schema_meta
WHEN OLD.key='schema_baseline'
BEGIN
	SELECT RAISE(ABORT, 'incompatible Cocogem server: use a learning-aware build');
END;`

type schemaState uint8

const (
	emptySchema schemaState = iota
	baselineSchema
	v1Schema
	v2Schema
	v3Schema
	v4Schema
	v5Schema
	currentSchema
)

const catalogQuery = `SELECT coalesce(group_concat(sql, char(10) ORDER BY type, name), '')
	FROM sqlite_schema WHERE name NOT GLOB 'sqlite_*'`

var supportedCatalogs = sync.OnceValues(func() (map[schemaState]string, error) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	ctx := context.Background()
	catalogs := make(map[schemaState]string)
	for _, version := range []struct {
		state schemaState
		ddl   string
	}{
		{baselineSchema, schema},
		{v1Schema, learningV1 + "\n" + downgradeGuard},
		{v2Schema, learningV2},
		{v3Schema, learningV3},
		{v4Schema, learningV4},
		{v5Schema, learningV5},
		{currentSchema, deliveryEvents},
	} {
		if _, err := db.ExecContext(ctx, version.ddl); err != nil {
			return nil, err
		}
		var catalog string
		if err := db.QueryRowContext(ctx, catalogQuery).Scan(&catalog); err != nil {
			return nil, err
		}
		catalogs[version.state] = catalog
	}
	return catalogs, nil
})

func inspectSchema(ctx context.Context, tx *sql.Tx) (schemaState, error) {
	var catalog string
	if err := tx.QueryRowContext(ctx, catalogQuery).Scan(&catalog); err != nil {
		return 0, err
	}
	if catalog == "" {
		return emptySchema, nil
	}
	var baseline string
	if err := tx.QueryRowContext(ctx, "SELECT value FROM schema_meta WHERE key='schema_baseline'").Scan(&baseline); err != nil {
		return 0, fmt.Errorf("read schema baseline: %w", err)
	}
	if baseline != schemaBaseline {
		return 0, errors.New("unsupported schema baseline")
	}
	var version string
	state := currentSchema
	err := tx.QueryRowContext(ctx, "SELECT value FROM schema_meta WHERE key='learning_version'").Scan(&version)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		state = baselineSchema
	case err != nil:
		return 0, fmt.Errorf("read learning version: %w", err)
	case version == "1":
		state = v1Schema
	case version == "2":
		state = v2Schema
	case version == "3":
		state = v3Schema
	case version == "4":
		state = v4Schema
	case version == "5":
		state = v5Schema
	case version != learningVersion:
		return 0, errors.New("unsupported learning version")
	}
	catalogs, err := supportedCatalogs()
	if err != nil {
		return 0, err
	}
	if catalog != catalogs[state] {
		return 0, errors.New("database schema does not match its declared version")
	}
	return state, nil
}

func preflightSchema(uri url.URL) error {
	// mode=ro still creates WAL sidecars on a clean shutdown. immutable
	// avoids creating them but would miss commits in an existing WAL.
	uri.RawQuery = "mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(5000)"
	if _, err := os.Lstat(uri.Path + "-wal"); errors.Is(err, os.ErrNotExist) {
		if _, err := os.Lstat(uri.Path + "-journal"); errors.Is(err, os.ErrNotExist) {
			uri.RawQuery += "&immutable=1"
		}
	}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return err
	}
	defer db.Close()
	ctx := context.Background()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := inspectSchema(ctx, tx); err != nil {
		return err
	}
	var integrity string
	if err := tx.QueryRowContext(ctx, "PRAGMA integrity_check(1)").Scan(&integrity); err != nil {
		return err
	}
	if integrity != "ok" {
		return errors.New("database failed integrity check")
	}
	var brokenReference bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM pragma_foreign_key_check)").Scan(&brokenReference); err != nil {
		return err
	}
	if brokenReference {
		return errors.New("database failed foreign key check")
	}
	var bodyChecks string
	if err := tx.QueryRowContext(ctx, `SELECT coalesce(group_concat(
		printf('SELECT 1 FROM "%w" WHERE NOT json_valid(body)',name), ' UNION ALL '), '')
		FROM sqlite_schema WHERE type='table' AND instr(sql,'json_valid(body)')>0`).Scan(&bodyChecks); err != nil {
		return err
	}
	if bodyChecks != "" {
		var invalidBody bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS("+bodyChecks+")").Scan(&invalidBody); err != nil {
			return err
		}
		if invalidBody {
			return errors.New("database contains invalid JSON")
		}
	}
	return nil
}

func initializeSchema(db *sql.DB) error {
	ctx := context.Background()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	state, err := inspectSchema(ctx, tx)
	if err != nil {
		return err
	}
	if state == currentSchema {
		return nil
	}
	if state == emptySchema {
		if _, err := tx.ExecContext(ctx, schema); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO schema_meta(key,value) VALUES('schema_baseline',?)", schemaBaseline); err != nil {
			return err
		}
	}
	if state == emptySchema || state == baselineSchema {
		if _, err := tx.ExecContext(ctx, learningV1+"\n"+downgradeGuard); err != nil {
			return fmt.Errorf("install learning schema v1: %w", err)
		}
	}
	if state == emptySchema || state == baselineSchema || state == v1Schema {
		if _, err := tx.ExecContext(ctx, learningV2); err != nil {
			return fmt.Errorf("install learning schema v2: %w", err)
		}
		if _, err := tx.ExecContext(ctx, memorySaltInsert); err != nil {
			return fmt.Errorf("install memory tombstone salt: %w", err)
		}
	}
	if state == emptySchema || state == baselineSchema || state == v1Schema || state == v2Schema {
		if _, err := tx.ExecContext(ctx, learningV3); err != nil {
			return fmt.Errorf("install learning schema v3: %w", err)
		}
	}
	if state == emptySchema || state == baselineSchema || state == v1Schema || state == v2Schema || state == v3Schema {
		if _, err := tx.ExecContext(ctx, learningV4); err != nil {
			return fmt.Errorf("install learning schema v4: %w", err)
		}
	}
	if state < v5Schema {
		if _, err := tx.ExecContext(ctx, learningV5); err != nil {
			return fmt.Errorf("install learning schema v5: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, deliveryEvents); err != nil {
		return fmt.Errorf("install result event schema: %w", err)
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO schema_meta(key,value) VALUES('learning_version',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", learningVersion); err != nil {
		return err
	}
	return tx.Commit()
}
