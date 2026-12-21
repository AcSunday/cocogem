package memorysvc

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/AcSunday/cocogem/internal/domain/conversation"
	"github.com/AcSunday/cocogem/internal/domain/execution"
	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/domain/memory"
	"github.com/AcSunday/cocogem/internal/domain/workspace"
	"github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func memoryFixture(t *testing.T) *Service {
	t.Helper()
	db, err := sqlite.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s := New(db)
	if err := db.Write(t.Context(), func(tx *sqlite.Tx) error {
		for _, w := range []string{"w", "other"} {
			if err := tx.SaveWorkspace(workspace.Workspace{ID: w, Revision: 1}); err != nil {
				return err
			}
			for _, a := range []string{"a", "b"} {
				if err := tx.SaveAgent(workspace.Agent{ID: a, WorkspaceID: w, Handle: a, DisplayName: a, Revision: 1}); err != nil {
					return err
				}
			}
		}
		if err := tx.SaveThread(conversation.Thread{ID: "th", WorkspaceID: "w", Revision: 1, AgentIDs: []string{"a", "b"}}); err != nil {
			return err
		}
		if err := tx.InsertRun(execution.Run{ID: "r", WorkspaceID: "w", ThreadID: "th", Status: "succeeded"}, "test", "hash"); err != nil {
			return err
		}
		for _, v := range []string{"", "private", "blind"} {
			m := conversation.Message{ID: "m" + v, ThreadID: "th", RunID: "r", Role: "user", Status: "completed", Content: "先验证中文", Audience: v}
			if v == "blind" {
				m.UnsealedAt = id.Now()
			}
			if err := tx.SaveMessage(m); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return s
}

func sampleProposal() memory.Proposal {
	return memory.Proposal{RequestID: id.NewID(), Scope: "workspace", Kind: "knowledge", Topic: "导出中文乱码", Body: "check_test.go before UTF-8", Hints: []string{"Excel", "BOM"}}
}

func proposed(t *testing.T, s *Service, w string, p memory.Proposal) memory.Entry {
	t.Helper()
	e, err := s.Propose(t.Context(), w, p)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func decision(e memory.Entry, action string) memory.Decision {
	return memory.Decision{Action: action, Digest: e.Digest, Revision: e.Revision, RequestID: id.NewID()}
}

func decided(t *testing.T, s *Service, e memory.Entry, action string) memory.Entry {
	t.Helper()
	out, err := s.Decide(t.Context(), e.ID, e.Generation, decision(e, action))
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func search(t *testing.T, s *Service, w, a, cut string, q memory.Query) memory.Page {
	t.Helper()
	var page memory.Page
	if err := s.db.Read(t.Context(), func(tx *sqlite.Tx) error {
		var err error
		page, err = s.Search(tx, w, a, cut, q)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return page
}

func TestProposalDecisionReplayAndCutoff(t *testing.T) {
	s := memoryFixture(t)
	p := sampleProposal()
	e := proposed(t, s, "w", p)
	if e.Generation != 1 || e.Status != "proposed" || e.Digest == "" || !slices.Equal(e.RecipientIDs, []string{"a", "b"}) {
		t.Fatal(e)
	}
	p.Body = "different"
	if _, err := s.Propose(t.Context(), "w", p); !errors.Is(err, id.ErrConflict) {
		t.Fatalf("mismatched key: %v", err)
	}
	p = sampleProposal()
	p.Body = "  check_test.go   before UTF-8 "
	if dup := proposed(t, s, "w", p); dup.ID != e.ID {
		t.Fatal("duplicate", dup)
	}
	before := id.Now()
	q := memory.Query{Text: "中文"}
	if len(search(t, s, "w", "a", before, q).Items) > 0 {
		t.Fatal("unapproved")
	}
	d := decision(e, "approve")
	if _, err := s.Decide(t.Context(), e.ID, 42, d); !errors.Is(err, memory.ErrGeneration) {
		t.Fatalf("stale generation: %v", err)
	}
	for range 2 {
		a, err := s.Decide(t.Context(), e.ID, e.Generation, d)
		if err != nil || a.Generation != 2 || a.Status != "active" {
			t.Fatalf("approve: %+v %v", a, err)
		}
	}
	d.Action = "revoke"
	if _, err := s.Decide(t.Context(), e.ID, e.Generation, d); !errors.Is(err, id.ErrConflict) {
		t.Fatalf("decision reused: %v", err)
	}
	if len(search(t, s, "w", "b", before, q).Items) > 0 {
		t.Fatal("late approval crossed cutoff")
	}
	cut := id.Now()
	for _, query := range []string{"中文", "ＣＨＥＣＫ＿ＴＥＳＴ.go", "bom", "Excel UTF-8", "导出中文乱码"} {
		if got := search(t, s, "w", "b", cut, memory.Query{Text: query}); len(got.Items) != 1 || got.Items[0].MatchReason == "" {
			t.Fatalf("%s: %+v", query, got)
		}
	}
	if got := search(t, s, "other", "b", cut, q); len(got.Items) > 0 || got.Partial || got.NextCursor != "" {
		t.Fatal(got)
	}
	e.Generation = 2
	if got := decided(t, s, e, "revoke"); got.Status != "revoked" {
		t.Fatal(got)
	}
	if err := s.db.Read(t.Context(), func(tx *sqlite.Tx) error {
		_, err := s.Read(tx, "w", "b", cut, e.ID, e.Revision)
		return err
	}); !errors.Is(err, sqlite.ErrNotFound) {
		t.Fatalf("revoked read: %v", err)
	}
}

func TestSourceAndAudienceAreLive(t *testing.T) {
	s := memoryFixture(t)
	p := sampleProposal()
	p.SourceThreadID = "th"
	for _, msg := range []string{"mprivate", "mblind", "missing"} {
		p.SourceMessageID = msg
		if _, err := s.Propose(t.Context(), "w", p); !errors.Is(err, sqlite.ErrNotFound) {
			t.Fatalf("invalid source %s: %v", msg, err)
		}
	}
	p.SourceMessageID = "m"
	if _, err := s.Propose(t.Context(), "other", p); !errors.Is(err, sqlite.ErrNotFound) {
		t.Fatalf("foreign source: %v", err)
	}
	e := decided(t, s, proposed(t, s, "w", p), "approve")
	if err := s.db.Write(t.Context(), func(tx *sqlite.Tx) error {
		return tx.SaveAgent(workspace.Agent{ID: "new", Handle: "new", WorkspaceID: "w", Revision: 1})
	}); err != nil {
		t.Fatal(err)
	}
	q := memory.Query{Text: "中文"}
	cut := id.Now()
	if got := search(t, s, "w", "new", cut, q); len(got.Items) > 0 {
		t.Fatal("new recipient inherited", got)
	}
	if got := search(t, s, "w", "b", cut, q); len(got.Items) != 1 || got.Items[0].SourceThreadID != "" {
		t.Fatal("approved excerpt only", got)
	}
	if err := s.db.Write(t.Context(), func(tx *sqlite.Tx) error {
		msg, err := tx.Message("m")
		if err != nil {
			return err
		}
		msg.Content += "!"
		return tx.SaveMessage(msg)
	}); err != nil {
		t.Fatal(err)
	}
	if got := search(t, s, "w", "a", cut, q); len(got.Items) > 0 {
		t.Fatal(got)
	}
	if page, err := s.History(t.Context(), e.ID); err == nil && len(page.Items) > 0 && page.Items[0].Body != "" {
		t.Fatal("invalid source replayed", page)
	}
}

func TestExplicitScopeAndMembership(t *testing.T) {
	s := memoryFixture(t)
	p := sampleProposal()
	p.Scope = "user"
	if _, err := s.Propose(t.Context(), "", p); err == nil {
		t.Fatal("granted user scope without explicit recipients")
	}
	p.WorkspaceIDs = []string{"w", "other"}
	p.RecipientIDs = []string{"a"}
	decided(t, s, proposed(t, s, "", p), "approve")
	p = sampleProposal()
	p.Scope, p.MemberID = "member", "b"
	decided(t, s, proposed(t, s, "w", p), "approve")
	cut := id.Now()
	q := memory.Query{Text: "中文"}
	for _, tc := range []struct {
		w, a string
		n    int
	}{{"w", "a", 1}, {"w", "b", 1}, {"other", "a", 1}, {"other", "b", 0}} {
		if got := search(t, s, tc.w, tc.a, cut, q); len(got.Items) != tc.n {
			t.Fatalf("%+v: %+v", tc, got)
		}
	}
	if err := s.db.Write(t.Context(), func(tx *sqlite.Tx) error {
		if err := tx.DeleteMember("w", "b"); err != nil {
			return err
		}
		return tx.SaveMember(workspace.WorkspaceMember{WorkspaceID: "w", AgentID: "b", Revision: 1, Enabled: true})
	}); err != nil {
		t.Fatal(err)
	}
	if got := search(t, s, "w", "b", cut, q); len(got.Items) > 0 {
		t.Fatal("membership restored old authorization", got)
	}
}

func TestHardConflictBlocksUntilResolved(t *testing.T) {
	s := memoryFixture(t)
	p := sampleProposal()
	p.Kind, p.Hard = "preference", true
	decided(t, s, proposed(t, s, "w", p), "approve")
	p.RequestID, p.Body = id.NewID(), "opposite"
	conflict := proposed(t, s, "w", p)
	if conflict.MatchReason != "conflict" {
		t.Fatal("missing conflict warning")
	}
	if page, err := s.List(t.Context(), "w", memory.Query{}); err != nil || len(page.Items) != 2 || page.Items[1].MatchReason != "conflict" {
		t.Fatal(page, err)
	}
	constraints := func() error {
		return s.db.Read(t.Context(), func(tx *sqlite.Tx) error {
			rows, err := s.Constraints(tx, "w", "a")
			if err == nil && len(rows) != 1 {
				t.Fatal("required missing", rows)
			}
			return err
		})
	}
	if err := constraints(); !errors.Is(err, id.ErrConflict) {
		t.Fatalf("conflicting rules: %v", err)
	}
	if _, err := s.Decide(t.Context(), conflict.ID, 1, decision(conflict, "approve")); !errors.Is(err, id.ErrConflict) {
		t.Fatalf("approved conflict: %v", err)
	}
	decided(t, s, conflict, "reject")
	if err := constraints(); err != nil {
		t.Fatal(err)
	}
	if got := search(t, s, "w", "a", id.Now(), memory.Query{Text: "中文"}); len(got.Items) > 0 {
		t.Fatal("required rule competed for optional context")
	}
}

func TestCursorBoundToVisibilityAndGeneration(t *testing.T) {
	s := memoryFixture(t)
	var e memory.Entry
	for _, topic := range []string{"中文一", "中文二", "中文三"} {
		p := sampleProposal()
		p.Topic = topic
		e = decided(t, s, proposed(t, s, "w", p), "approve")
	}
	cut := id.Now()
	q := memory.Query{Text: "中文", Limit: 1}
	first := search(t, s, "w", "a", cut, q)
	if len(first.Items) != 1 || first.NextCursor == "" {
		t.Fatal(first)
	}
	q.Cursor = first.NextCursor
	next := search(t, s, "w", "a", cut, q)
	if len(next.Items) != 1 || next.Items[0].ID == first.Items[0].ID {
		t.Fatal(next)
	}
	stale := func(member string) {
		if err := s.db.Read(t.Context(), func(tx *sqlite.Tx) error {
			_, err := s.Search(tx, "w", member, cut, q)
			return err
		}); !errors.Is(err, memory.ErrGeneration) {
			t.Fatalf("stale cursor: %v", err)
		}
	}
	stale("b")
	decided(t, s, e, "revoke")
	stale("a")
}
