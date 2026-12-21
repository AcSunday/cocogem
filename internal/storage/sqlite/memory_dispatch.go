package sqlite

import "context"

// Mutations are serialized by writeMu, including notifications between a
// successful commit and the next admission. No provider call holds this lock.
type memoryDispatch struct {
	cancel context.CancelFunc
	oldest map[string]int
}

func (t *Tx) WatchMemoryDispatch(attemptID string, cancel context.CancelFunc) {
	t.memoryEffects = append(t.memoryEffects, func() {
		if t.writer.memoryDispatches == nil {
			t.writer.memoryDispatches = map[string]*memoryDispatch{}
		}
		t.writer.memoryDispatches[attemptID] = &memoryDispatch{cancel: cancel, oldest: map[string]int{}}
	})
}

func (t *Tx) NoteMemoryRevision(attemptID, mid string, rev int) {
	t.memoryEffects = append(t.memoryEffects, func() {
		if d := t.writer.memoryDispatches[attemptID]; d != nil {
			if prev := d.oldest[mid]; prev == 0 || rev < prev {
				d.oldest[mid] = rev
			}
		}
	})
}

func (t *Tx) InvalidateMemoryAfterCommit(mid string, throughRev int) {
	t.memoryEffects = append(t.memoryEffects, func() {
		for _, d := range t.writer.memoryDispatches {
			if rev := d.oldest[mid]; rev > 0 && rev <= throughRev {
				d.cancel()
			}
		}
	})
}

func (s *Store) EndMemoryDispatch(attemptID string) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	delete(s.memoryDispatches, attemptID)
}
