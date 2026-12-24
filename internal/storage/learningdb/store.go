// Package learningdb owns the independent, rebuildable learning.sqlite index
// database (FTS5 trigram, optional float32 vectors, job queue, token budget
// ledger, and 90-day usage event rollup). Deleting it never loses user state.
package learningdb

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sync"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schemaDDL string

// ErrNotFound reports a missing row in learning.sqlite.
var ErrNotFound = errors.New("learningdb: not found")

// Store wraps the dedicated learning.sqlite connection pool.
type Store struct {
	mu   sync.Mutex
	db   *sql.DB
	path string
}

// Open initializes learning.sqlite with auto_vacuum=INCREMENTAL (set BEFORE
// creating tables on a new file), WAL mode, and busy_timeout=5000.
func Open(path string) (*Store, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(abs, os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, err
	}
	_ = f.Chmod(0600)
	_ = f.Close()

	u := url.URL{Scheme: "file", Path: abs}
	dsn := u.String() + "?mode=rw&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	ctx := context.Background()
	// Set auto_vacuum=INCREMENTAL before any table exists so SQLite honors it.
	var pageCount int
	if err := db.QueryRowContext(ctx, "PRAGMA page_count").Scan(&pageCount); err != nil {
		db.Close()
		return nil, fmt.Errorf("inspect learning.sqlite page_count: %w", err)
	}
	if pageCount == 0 {
		if _, err := db.ExecContext(ctx, "PRAGMA auto_vacuum = INCREMENTAL"); err != nil {
			db.Close()
			return nil, fmt.Errorf("set auto_vacuum=INCREMENTAL: %w", err)
		}
	}
	if _, err := db.ExecContext(ctx, "PRAGMA journal_mode = WAL"); err != nil {
		db.Close()
		return nil, fmt.Errorf("set journal_mode=WAL: %w", err)
	}
	if _, err := db.ExecContext(ctx, schemaDDL); err != nil {
		db.Close()
		return nil, fmt.Errorf("initialize learning.sqlite schema: %w", err)
	}
	return &Store{db: db, path: abs}, nil
}

// Close releases the learning.sqlite database handle.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// Path returns the absolute path of learning.sqlite.
func (s *Store) Path() string { return s.path }
