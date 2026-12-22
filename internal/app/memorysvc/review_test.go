package memorysvc

import (
	"errors"
	"fmt"
	"testing"

	"github.com/AcSunday/cocogem/internal/app/permissionsvc"
	"github.com/AcSunday/cocogem/internal/domain/conversation"
	"github.com/AcSunday/cocogem/internal/domain/execution"
	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/domain/memory"
	"github.com/AcSunday/cocogem/internal/domain/task"
	"github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func TestUnverifiedMemberProposalCannotDisableRequiredPreference(t *testing.T) {
	s := memoryFixture(t)
	p := sampleProposal()
	p.Kind, p.Hard = "preference", true
	decided(t, s, proposed(t, s, "w", p), "approve")
	p.Body, p.Hard, p.SourceThreadID, p.SourceMessageID = "other", false, "th", "m"
	if err := s.db.Write(t.Context(), func(tx *sqlite.Tx) error {
		if _, err := s.ProposeInTx(tx, "w", "a", p); err != nil {
			return err
		}
		items, err := s.Constraints(tx, "w", "b")
		if err != nil || len(items) != 1 {
			t.Fatalf("member overrode required preference: %v %v", items, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestVerbatimMemberProposalStillRequiresApproval(t *testing.T) {
	s := memoryFixture(t)
	p := sampleProposal()
	p.SourceThreadID, p.SourceMessageID, p.Body = "th", "m", "先验证中文"
	var e memory.Entry
	if err := s.db.Write(t.Context(), func(tx *sqlite.Tx) error {
		var err error
		e, err = s.ProposeInTx(tx, "w", "a", p)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if e.Status != "proposed" || e.EvidenceGrade != "observation" {
		t.Fatal(e)
	}
	q := memory.Query{Text: "中文"}
	if got := search(t, s, "w", "b", id.Now(), q); len(got.Items) > 0 {
		t.Fatal(got)
	}
	decided(t, s, e, "approve")
	if got := search(t, s, "w", "b", id.Now(), q); len(got.Items) != 1 {
		t.Fatal(got)
	}
}

func TestFreshRequestDoesNotResurrectTerminalDecision(t *testing.T) {
	for _, action := range []string{"reject", "revoke"} {
		t.Run(action, func(t *testing.T) {
			s := memoryFixture(t)
			p := sampleProposal()
			first := proposed(t, s, "w", p)
			if action == "revoke" {
				first = decided(t, s, first, "approve")
			}
			first = decided(t, s, first, action)
			p.RequestID = id.NewID()
			second := proposed(t, s, "w", p)
			if second.Status != "proposed" || first.ID == second.ID || first.Digest == second.Digest {
				t.Fatalf("reused terminal record: %+v", second)
			}
			if page, err := s.History(t.Context(), first.ID); err != nil || page.Items[0].Status != first.Status {
				t.Fatal("lost prior decision", page, err)
			}
		})
	}
}

func safeReply(t *testing.T, s *Service, delivery bool) memory.Proposal {
	t.Helper()
	err := s.db.Write(t.Context(), func(tx *sqlite.Tx) error {
		run := execution.Run{ID: "run", ThreadID: "th", WorkspaceID: "w", Status: "succeeded", Delivery: &conversation.Delivery{MessageIDs: []string{"answer"}}}
		exposed := []string{"message:m"}
		if delivery {
			run.TaskID, run.TaskRevision, run.ContextRef = "task", 1, "manifest"
			if err := tx.InsertTask(task.Task{ID: "task", WorkspaceID: "w", ThreadID: "th", Status: "completed", CurrentRevision: 1, RootTaskID: "task", BudgetAccountID: "budget"}); err != nil {
				return err
			}
			item := task.ContextItem{Ref: "task@1", Kind: "task", Digest: "digest", Visibility: "task_chain"}
			if err := tx.SaveContextManifest(task.ContextManifest{ID: "manifest", TaskID: "task", TaskRevision: 1, ScopeDigest: "scope", Items: []task.ContextItem{item}}); err != nil {
				return err
			}
			exposed = append(exposed, "context:manifest:scope", "task@1:digest")
		}
		if err := tx.InsertRun(run, "answer", "hash"); err != nil {
			return err
		}
		if err := tx.SaveStep(execution.Step{ID: "step", RunID: "run", AgentID: "a", Status: "succeeded"}); err != nil {
			return err
		}
		if err := tx.SaveSession(execution.ExecutionSession{ID: "session", ThreadID: "th", TaskID: run.TaskID, VisibilityEpoch: 1, Status: "active", MemberID: "a", Fingerprint: "fingerprint", ExposedRefs: exposed, ExposureDigest: permissionsvc.ExposureRefsDigest(exposed)}); err != nil {
			return err
		}
		if err := tx.SaveAttempt(execution.Attempt{ID: "attempt", RunID: "run", StepID: "step", Number: 1, Status: "succeeded", ExecutionSessionRef: "session", SessionFingerprint: "fingerprint"}); err != nil {
			return err
		}
		return tx.SaveMessage(conversation.Message{ID: "answer", ThreadID: "th", RunID: "run", AttemptID: "attempt", StepID: "step", AgentID: "a", Role: "assistant", Status: "completed", Content: "public reply"})
	})
	if err != nil {
		t.Fatal(err)
	}
	p := sampleProposal()
	p.SourceThreadID, p.SourceMessageID = "th", "answer"
	return p
}

func TestSafePublicReplyAndTaskDeliveryCanBeReviewed(t *testing.T) {
	for _, delivery := range []bool{false, true} {
		t.Run(fmt.Sprintf("delivery=%v", delivery), func(t *testing.T) {
			s := memoryFixture(t)
			p := safeReply(t, s, delivery)
			candidate := proposed(t, s, "w", p)
			decided(t, s, candidate, "approve")
			if err := s.db.Write(t.Context(), func(tx *sqlite.Tx) error {
				return tx.SaveMemoryUse(memory.Use{AttemptID: "attempt", MemoryID: "earlier", Revision: 1, Event: "presented", CallKey: "call", MemberID: "a"})
			}); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Propose(t.Context(), "w", p); err == nil {
				t.Fatal("derived reply approved")
			}
			if page := search(t, s, "w", "b", id.Now(), memory.Query{Text: "中文"}); len(page.Items) != 0 {
				t.Fatal("derived reply visible")
			}
		})
	}
}

func TestRestrictedInputCannotBeSavedViaPublicReply(t *testing.T) {
	s := memoryFixture(t)
	p := safeReply(t, s, false)
	if err := s.db.Write(t.Context(), func(tx *sqlite.Tx) error {
		m, err := tx.Message("m")
		if err != nil {
			return err
		}
		m.Audience = "private"
		return tx.SaveMessage(m)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Propose(t.Context(), "w", p); err == nil || errors.Is(err, id.ErrConflict) {
		t.Fatal("private input permitted", err)
	}
}

func TestLaterUseCannotInvalidateItsOwnSource(t *testing.T) {
	s := memoryFixture(t)
	p := safeReply(t, s, false)
	e := decided(t, s, proposed(t, s, "w", p), "approve")
	if err := s.db.Write(t.Context(), func(tx *sqlite.Tx) error {
		run := execution.Run{ID: "later", ThreadID: "th", WorkspaceID: "w", Status: "succeeded"}
		if err := tx.InsertRun(run, "later", "hash"); err != nil {
			return err
		}
		if err := tx.SaveStep(execution.Step{ID: "step2", RunID: "later", AgentID: "a", Status: "succeeded"}); err != nil {
			return err
		}
		if err := tx.SaveAttempt(execution.Attempt{ID: "later-attempt", RunID: "later", StepID: "step2", Number: 1, Status: "succeeded", ExecutionSessionRef: "session", SessionFingerprint: "fingerprint"}); err != nil {
			return err
		}
		if err := tx.SaveMessage(conversation.Message{ID: "later-input", ThreadID: "th", RunID: "later", Role: "user", Status: "completed", Content: "remember"}); err != nil {
			return err
		}
		session, err := tx.Session("session")
		if err != nil {
			return err
		}
		session.ExposedRefs = []string{"message:answer", "message:later-input", "message:m"}
		session.ExposureDigest = permissionsvc.ExposureRefsDigest(session.ExposedRefs)
		if err := tx.SaveSession(session); err != nil {
			return err
		}
		return tx.SaveMemoryUse(memory.Use{AttemptID: "later-attempt", MemoryID: e.ID, Revision: e.Revision, Event: "presented", CallKey: "later", MemberID: "a"})
	}); err != nil {
		t.Fatal(err)
	}
	if page := search(t, s, "w", "a", id.Now(), memory.Query{Text: "中文"}); len(page.Items) != 1 || page.Items[0].ID != e.ID {
		t.Fatalf("later use invalidated original: %+v", page)
	}
}

func TestInvalidSourcesDoNotConsumeSelectionWindow(t *testing.T) {
	if testing.Short() {
		t.Skip("populates two windows")
	}
	s := memoryFixture(t)
	p := sampleProposal()
	wanted := decided(t, s, proposed(t, s, "w", p), "approve")
	if err := s.db.Write(t.Context(), func(tx *sqlite.Tx) error {
		for i := range 513 {
			p := sampleProposal()
			p.SourceThreadID, p.SourceMessageID = "th", "m"
			p.Topic = fmt.Sprintf("hidden %d", i)
			e, err := propose(tx, "w", "user", p)
			if err != nil {
				return err
			}
			if _, err := decide(tx, e.ID, 1, decision(e, "approve")); err != nil {
				return err
			}
		}
		m, err := tx.Message("m")
		if err != nil {
			return err
		}
		m.Content = "changed"
		return tx.SaveMessage(m)
	}); err != nil {
		t.Fatal(err)
	}
	page := search(t, s, "w", "b", id.Now(), memory.Query{Text: "check_test.go"})
	if page.Partial || page.NextCursor != "" || len(page.Items) != 1 || page.Items[0].ID != wanted.ID {
		t.Fatalf("ineligible window: %+v", page)
	}
}
