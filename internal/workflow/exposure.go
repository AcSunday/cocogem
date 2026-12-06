package workflow

import (
	"context"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"slices"
	"strings"
)

// recordAttemptExposure appends only after the host successfully produced the
// exact page. Failed or unauthorized reads never become evidence of exposure.
func (e *Engine) recordAttemptExposure(ctx context.Context, attemptID string, refs ...string) error {
	if attemptID == "" || len(refs) == 0 {
		return nil
	}
	return e.Store.Write(ctx, func(tx *store.Tx) error {
		attempt, err := tx.Attempt(attemptID)
		if err != nil || attempt.ExecutionSessionRef == "" {
			return err
		}
		session, err := tx.Session(attempt.ExecutionSessionRef)
		if err != nil {
			return err
		}
		if session.Status == "revoked" || session.Status == "quarantined" {
			return domid.ErrConflict
		}
		session.ExposedRefs = append(session.ExposedRefs, refs...)
		slices.Sort(session.ExposedRefs)
		session.ExposedRefs = slices.Compact(session.ExposedRefs)
		session.ExposureDigest = contentDigest(strings.Join(session.ExposedRefs, "\n"))
		session.UpdatedAt = domid.Now()
		return tx.SaveSession(session)
	})
}
