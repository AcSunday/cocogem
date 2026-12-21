package memorysvc

import (
	"errors"
	"testing"

	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/domain/memory"
	"github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func revisionDecision(e memory.Entry, content string) memory.Decision {
	d := decision(e, "correct")
	d.Correction = &memory.Correction{Topic: e.Topic, Body: content, Hints: []string{"replacement"}}
	return d
}

func TestCorrectionNeedsApprovalAndCompetingGenerationFails(t *testing.T) {
	s := memoryFixture(t)
	old := decided(t, s, proposed(t, s, "w", sampleProposal()), "approve")
	type result struct {
		entry memory.Entry
		err   error
	}
	results := make(chan result, 2)
	for _, body := range []string{"new statement", "different statement"} {
		go func() {
			e, err := s.Decide(t.Context(), old.ID, old.Generation, revisionDecision(old, body))
			results <- result{e, err}
		}()
	}
	var next memory.Entry
	winners := 0
	for range 2 {
		r := <-results
		if r.err == nil {
			next = r.entry
			winners++
		} else if !errors.Is(r.err, memory.ErrGeneration) {
			t.Fatal(r.err)
		}
	}
	if winners != 1 || next.Revision != 2 || next.CurrentRevision != 1 || next.Status != "proposed" {
		t.Fatalf("competing correction: %d %+v", winners, next)
	}
	q := memory.Query{Text: "中文"}
	cutoff := id.Now()
	if got := search(t, s, "w", "b", cutoff, q); len(got.Items) != 1 || got.Items[0].Body != old.Body {
		t.Fatal("pending changed active pointer", got)
	}
	if page, err := s.List(t.Context(), "w", memory.Query{Status: "proposed"}); err != nil || len(page.Items) != 1 || page.Items[0].Revision != 2 {
		t.Fatal("missing pending", page, err)
	}
	approved := decided(t, s, next, "approve")
	if got := search(t, s, "w", "b", cutoff, q); len(got.Items) != 0 {
		t.Fatal("crossed cutoff", got)
	}
	if got := search(t, s, "w", "b", id.Now(), q); len(got.Items) != 1 || got.Items[0].Body != approved.Body {
		t.Fatal("approval not applied", got)
	}
	if page, err := s.History(t.Context(), old.ID); err != nil || len(page.Items) != 2 || page.Items[1].Body != old.Body || page.Items[1].Status != "superseded" {
		t.Fatal(page, err)
	}
	if err := s.db.Read(t.Context(), func(tx *sqlite.Tx) error {
		_, err := s.Read(tx, "w", "a", id.Now(), old.ID, 1)
		return err
	}); !errors.Is(err, sqlite.ErrNotFound) {
		t.Fatal("superseded revision remained readable", err)
	}
}

func TestRejectCorrectionAndResumeFrozen(t *testing.T) {
	s := memoryFixture(t)
	first := decided(t, s, proposed(t, s, "w", sampleProposal()), "approve")
	next, err := s.Decide(t.Context(), first.ID, first.Generation, revisionDecision(first, "pending"))
	if err != nil {
		t.Fatal(err)
	}
	decided(t, s, next, "reject")
	p, err := s.List(t.Context(), "w", memory.Query{})
	if err != nil || len(p.Items) != 1 || p.Items[0].Status != "active" || p.Items[0].Revision != 1 {
		t.Fatal(p, err)
	}
	suspended := decided(t, s, p.Items[0], "suspend")
	if got := search(t, s, "w", "a", id.Now(), memory.Query{Text: "中文"}); len(got.Items) != 0 {
		t.Fatal(got)
	}
	resumed := decided(t, s, suspended, "resume")
	if got := search(t, s, "w", "a", id.Now(), memory.Query{Text: "中文"}); len(got.Items) != 1 {
		t.Fatal(got)
	}
	n, err := s.Decide(t.Context(), first.ID, resumed.Generation, revisionDecision(resumed, "second correction"))
	if err != nil || n.Revision != 3 {
		t.Fatal(n, err)
	}
}

func TestForgetAllRevisionsAndBlockChangedSource(t *testing.T) {
	s := memoryFixture(t)
	p := sampleProposal()
	p.SourceThreadID, p.SourceMessageID = "th", "m"
	first := decided(t, s, proposed(t, s, "w", p), "approve")
	pending, err := s.Decide(t.Context(), first.ID, first.Generation, revisionDecision(first, "sensitive replacement"))
	if err != nil {
		t.Fatal(err)
	}
	d := decision(pending, "forget")
	if _, err := s.Decide(t.Context(), pending.ID, pending.Generation, d); err == nil {
		t.Fatal("forgot without confirmation")
	}
	d.ConfirmForget = true
	for range 2 {
		receipt, err := s.Decide(t.Context(), pending.ID, pending.Generation, d)
		if err != nil || receipt.Status != "forgotten" || receipt.Topic != "" || receipt.Body != "" || receipt.Digest != "" {
			t.Fatal(receipt, err)
		}
	}
	if page, err := s.History(t.Context(), first.ID); err != nil || len(page.Items) != 1 || page.Items[0].Body != "" || page.Items[0].Status != "forgotten" {
		t.Fatal(page, err)
	}
	if got := search(t, s, "w", "a", id.Now(), memory.Query{Text: "中文"}); len(got.Items) != 0 {
		t.Fatal(got)
	}
	if _, err := s.Propose(t.Context(), "w", p); err == nil {
		t.Fatal("old receipt recovered content")
	}
	p.RequestID, p.Topic, p.Body = id.NewID(), "alternate", "changed summary"
	if _, err := s.Propose(t.Context(), "w", p); err == nil {
		t.Fatal("new summary revived forgotten source")
	}
	d.Action = "resume"
	if _, err := s.Decide(t.Context(), pending.ID, pending.Generation, d); !errors.Is(err, id.ErrConflict) {
		t.Fatal("forgotten key reused", err)
	}
}
