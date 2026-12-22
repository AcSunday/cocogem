package memorysvc

import (
	"context"
	"errors"
	"time"

	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/domain/memory"
	"github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func forget(tx *sqlite.Tx, m sqlite.MemoryRecord, d sqlite.MemoryReceipt) (memory.Entry, error) {
	through, err := tx.LastMemoryRevision(m.ID)
	if err != nil {
		return memory.Entry{}, err
	}
	d.ID, d.Revision, d.Generation, d.Status, d.DecidedNS = m.ID, through, m.Generation+1, "forgotten", time.Now().UnixNano()
	d.Reason = ""
	if err := tx.RecordMemoryDecision(d); err != nil {
		return memory.Entry{}, err
	}
	if err := tx.InvalidateMemory(m.ID, through, "forget"); err != nil {
		return memory.Entry{}, err
	}
	receipt, err := tx.ForgottenReceipt(m.ID)
	return receipt.Entry, err
}

func replayForgotten(tx *sqlite.Tx, d sqlite.MemoryReceipt) (memory.Entry, bool, error) {
	prior, err := tx.ForgottenRequest(d.Actor, d.ScopeKey, d.RequestID)
	if errors.Is(err, sqlite.ErrNotFound) {
		return memory.Entry{}, false, nil
	}
	if err != nil {
		return memory.Entry{}, false, err
	}
	if prior.RequestDigest != d.RequestDigest {
		return memory.Entry{}, false, id.ErrConflict
	}
	if prior.Action != "forget" {
		return memory.Entry{}, false, sqlite.ErrNotFound
	}
	receipt, err := tx.ForgottenReceipt(prior.ID)
	return receipt.Entry, true, err
}

// RunCleanup consumes persistent work only after the immediate read barrier
// commits. A canceled or failed write leaves the job pending across restart.
func (s *Service) RunCleanup(ctx context.Context) error {
	for {
		changed := s.db.Changed()
		var pending bool
		err := s.db.Read(ctx, func(tx *sqlite.Tx) error {
			var err error
			pending, err = tx.HasMemoryCleanup()
			return err
		})
		if err == nil && !pending {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-changed:
				continue
			}
		}
		worked := false
		if err == nil {
			err = s.db.Write(ctx, func(tx *sqlite.Tx) error {
				var err error
				worked, err = tx.ProcessMemoryCleanup()
				return err
			})
		}
		if err != nil {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second):
			}
		} else if !worked {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-changed:
			case <-time.After(time.Second):
			}
		}
	}
}
