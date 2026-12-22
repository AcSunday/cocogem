// Package memorysvc owns proposals, decisions and live disclosure checks.
package memorysvc

import (
	"strings"

	"github.com/AcSunday/cocogem/internal/storage/sqlite"
	"golang.org/x/text/unicode/norm"
)

type Service struct {
	db     *sqlite.Store
	worker *ReflectionWorker
}

func New(db *sqlite.Store) *Service {
	s := &Service{db: db}
	s.worker = NewReflectionWorker(db, nil)
	return s
}

// Reflection returns the workspace reflection worker attached to this service.
func (s *Service) Reflection() *ReflectionWorker { return s.worker }

// NotifyReflection wakes the async reflection worker without blocking callers.
func (s *Service) NotifyReflection() {
	if s != nil && s.worker != nil {
		s.worker.Notify()
	}
}

// NormalizeQuery preserves punctuation in identifiers while folding width and case.
func NormalizeQuery(q string) string {
	return strings.Join(strings.Fields(strings.ToLower(norm.NFKC.String(q))), " ")
}
