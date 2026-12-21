package memorysvc

import (
	appctx "github.com/AcSunday/cocogem/internal/context"
	"time"

	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// Evidence accounts only for pages of the exact original behind a supplied
// excerpt. Normal context retrieval keeps its own scope and paging limits.
func (s *Service) Evidence(tx *sqlite.Tx, r Recipient, key, messageID, wire string, started time.Time) (string, error) {
	uses, err := tx.AttemptMemoryUses(r.Attempt)
	if err != nil {
		return "", err
	}
	for _, u := range uses {
		if u.Event != "presented" && u.Event != "read" {
			continue
		}
		e, err := s.AuthorizedEntry(tx, r.Workspace, r.Member, r.Cutoff, u.MemoryID, u.Revision)
		if err != nil {
			return "", err
		}
		if e.SourceMessageID != messageID {
			continue
		}
		rows, err := tx.MemoryQueries(r.LogicalStep)
		if err != nil {
			return "", err
		}
		q := r.query("source", key, id.ContentDigestString(wire))
		b := retrievalBudget(rows, q.Mode, q.Digest)
		q.Stop, q.Parent, q.ElapsedMS = b.stop, u.CallKey, time.Since(started).Milliseconds()
		if q.Stop == "" && q.ElapsedMS >= b.millis {
			q.Stop = "timeout"
		}
		if q.Stop == "" && id.EstimateTokens(wire) > b.tokens {
			q.Stop = "tokens"
		}
		if q.Stop == "" {
			q.Tokens = id.EstimateTokens(wire)
			q.Hits = []string{appctx.MemoryRef(e)}
		} else {
			wire = `{"stop":"` + q.Stop + `"}`
		}
		if err := tx.SaveMemoryQuery(q); err != nil {
			return "", err
		}
		break
	}
	return wire, nil
}
