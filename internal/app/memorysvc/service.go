// Package memorysvc owns proposals, decisions and live disclosure checks.
package memorysvc

import (
	"strings"

	"github.com/AcSunday/cocogem/internal/storage/sqlite"
	"golang.org/x/text/unicode/norm"
)

type Service struct {
	db *sqlite.Store
}

func New(db *sqlite.Store) *Service { return &Service{db: db} }

// NormalizeQuery preserves punctuation in identifiers while folding width and case.
func NormalizeQuery(q string) string {
	return strings.Join(strings.Fields(strings.ToLower(norm.NFKC.String(q))), " ")
}
