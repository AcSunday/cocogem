// Package usagesvc aggregates token consumption, cache hits, and reported or
// pricing-table estimated costs over SQL-pushed attempt summaries.
package usagesvc

import (
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// Service provides read-only token usage reporting backed by the SQLite store.
type Service struct {
	store *store.Store
	now   func() string
}

// New constructs a usage reporting service backed by db.
func New(db *store.Store) *Service {
	return &Service{store: db}
}
