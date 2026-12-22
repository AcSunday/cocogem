package memorysvc

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	appctx "github.com/AcSunday/cocogem/internal/context"
	"github.com/AcSunday/cocogem/internal/domain/execution"
	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func TestRecallRevocationBeforeDispatchAndSourceBudget(t *testing.T) {
	s := memoryFixture(t)
	prop := sampleProposal()
	prop.SourceThreadID, prop.SourceMessageID = "th", "m"
	prop.Body = strings.Repeat("页", 500) + "end"
	e := decided(t, s, proposed(t, s, "w", prop), "approve")
	r := Recipient{Workspace: "w", Member: "a", Run: "r", Step: "step", LogicalStep: "step", Attempt: "attempt", Cutoff: id.Now()}
	var plan *Plan
	if err := s.db.Write(t.Context(), func(tx *sqlite.Tx) error {
		if err := tx.SaveStep(execution.Step{ID: r.Step, RunID: r.Run, AgentID: r.Member, Status: "running"}); err != nil {
			return err
		}
		if err := tx.SaveAttempt(execution.Attempt{ID: r.Attempt, RunID: r.Run, StepID: r.Step, Number: 1, Status: "running"}); err != nil {
			return err
		}
		var err error
		plan, err = s.Prepare(tx, r, "task", "中文乱码")
		if err != nil {
			return err
		}
		if len(plan.Block.Items) != 1 {
			t.Fatal("expected auto recall")
		}
		if err := plan.Record(tx); err != nil {
			return err
		}
		if err := plan.RecordDelivery(tx, "presented", true, 1); err != nil {
			return err
		}
		if err := s.Validate(tx, plan, true); err != nil {
			return err
		}
		lookup := Lookup{Ref: appctx.MemoryRef(e)}
		for _, key := range []string{"a", "b"} {
			raw, err := s.Retrieve(tx, r, "read", key, lookup, time.Now())
			if err != nil {
				return err
			}
			var page id.TextPage
			if err := json.Unmarshal([]byte(raw), &page); err != nil {
				return err
			}
			if page.Content == "" || key == "a" && !page.HasMore || key == "b" && page.Offset == 0 {
				t.Fatalf("%s page %+v", key, page)
			}
			lookup.Cursor = page.NextCursor
		}
		for _, tt := range []struct{ key, source, want string }{
			{"c", "other", "original"}, {"d", "m", "original"}, {"e", "m", "read_limit"},
		} {
			raw, err := s.Evidence(tx, r, tt.key, tt.source, "original", time.Now())
			if err != nil || !strings.Contains(raw, tt.want) {
				t.Fatalf("source output=%q err=%v", raw, err)
			}
		}
		_, err = LinkResult(tx, r.Attempt, "response", "succeeded")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	events, err := s.Uses(t.Context(), "r")
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 6 || events[3].Offset == 0 || !strings.HasSuffix(events[3].Excerpt, "end") || events[4].Event != "unobserved" {
		t.Fatalf("invalid history %+v", events)
	}
	decided(t, s, e, "revoke")
	if err := s.db.Read(t.Context(), func(tx *sqlite.Tx) error {
		if s.Validate(tx, plan, true) == nil || s.CheckThread(tx, r.Workspace, "th", r.Member) == nil {
			t.Fatal("stale authority accepted")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
