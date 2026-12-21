package memorysvc

import (
	"errors"
	"fmt"
	"testing"

	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/domain/memory"
	"github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func TestConcurrentDecisionHasOnlyOneWinner(t *testing.T) {
	s := memoryFixture(t)
	e := proposed(t, s, "w", sampleProposal())
	results := make(chan error, 8)
	for range cap(results) {
		go func() {
			_, err := s.Decide(t.Context(), e.ID, e.Generation, decision(e, "approve"))
			results <- err
		}()
	}
	winners := 0
	for range cap(results) {
		err := <-results
		if err == nil {
			winners++
		} else if !errors.Is(err, memory.ErrGeneration) {
			t.Fatal(err)
		}
	}
	if winners != 1 {
		t.Fatalf("approved %d times", winners)
	}
	page, err := s.History(t.Context(), e.ID)
	if err != nil || len(page.Items) != 1 || page.Items[0].Status != "active" || page.Items[0].Generation != 2 {
		t.Fatal(page, err)
	}
}

func TestMemberCannotGrantOrAssertVerification(t *testing.T) {
	s := memoryFixture(t)
	p := sampleProposal()
	p.SourceThreadID, p.SourceMessageID = "th", "m"
	var candidate memory.Entry
	proposeAsMember := func() error {
		return s.db.Write(t.Context(), func(tx *sqlite.Tx) error {
			var err error
			candidate, err = s.ProposeInTx(tx, "w", "a", p)
			return err
		})
	}
	p.RecipientIDs = []string{"b"}
	if err := proposeAsMember(); !errors.Is(err, sqlite.ErrNotFound) {
		t.Fatalf("granted a scope: %v", err)
	}
	p.RecipientIDs = nil
	p.Hard = true
	if err := proposeAsMember(); !errors.Is(err, sqlite.ErrNotFound) {
		t.Fatalf("granted hard rule: %v", err)
	}
	p.Hard = false
	if err := proposeAsMember(); err != nil || candidate.EvidenceGrade != "inference" {
		t.Fatal(candidate, err)
	}
	if _, err := s.Decide(t.Context(), candidate.ID, 1, decision(candidate, "approve")); err == nil {
		t.Fatal("unverified member claim approved")
	}
	decided(t, s, candidate, "reject")
	if err := proposeAsMember(); !errors.Is(err, sqlite.ErrNotFound) {
		t.Fatal("member could replay a rejected claim", err)
	}
	p.Kind = "procedure"
	candidate = proposed(t, s, "w", p)
	if _, err := s.Decide(t.Context(), candidate.ID, 1, decision(candidate, "approve")); err == nil {
		t.Fatal("unverified procedure approved")
	}
}

func TestSelectionWindowRequiresCurrentGeneration(t *testing.T) {
	if testing.Short() {
		t.Skip("populates two windows")
	}
	s := memoryFixture(t)
	var first, last memory.Entry
	if err := s.db.Write(t.Context(), func(tx *sqlite.Tx) error {
		for i := range 513 {
			p := sampleProposal()
			p.Topic = fmt.Sprintf("topic %04d", i)
			if i == 0 {
				p.Body = "rare_term"
			}
			e, err := propose(tx, "w", "user", p)
			if err != nil {
				return err
			}
			last, err = decide(tx, e.ID, 1, decision(e, "approve"))
			if err != nil {
				return err
			}
			if i == 0 {
				first = last
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	cutoff := id.Now()
	exact := search(t, s, "w", "a", cutoff, memory.Query{Text: first.Topic})
	if len(exact.Items) == 0 || exact.Items[0].ID != first.ID {
		t.Fatal("exact topic excluded by window")
	}
	phrase := search(t, s, "w", "a", cutoff, memory.Query{Text: "上次 " + first.Topic + " 报表怎么导出？"})
	if len(phrase.Items) == 0 || phrase.Items[0].ID != first.ID {
		t.Fatal("question lost its exact subject")
	}
	q := memory.Query{Text: "rare_term"}
	page := search(t, s, "w", "a", cutoff, q)
	if !page.Partial || page.NextCursor == "" || len(page.Items) != 0 {
		t.Fatal("unexpected window", page)
	}
	q.Cursor = page.NextCursor
	next := search(t, s, "w", "a", cutoff, q)
	if len(next.Items) != 1 || next.Items[0].ID != first.ID {
		t.Fatal("next window lost match", next)
	}
	decided(t, s, last, "revoke")
	err := s.db.Read(t.Context(), func(tx *sqlite.Tx) error {
		_, err := s.Search(tx, "w", "a", cutoff, q)
		return err
	})
	if !errors.Is(err, memory.ErrGeneration) {
		t.Fatal("stale continuation accepted", err)
	}
}
