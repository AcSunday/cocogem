package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/AcSunday/cocogem/internal/app/engine"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func TestHTTPReadsArchivedRunEventsAndCursor(t *testing.T) {
	s, db, cookie, csrf := pagingServer(t, engine.DefaultLimits())
	oldTime := time.Now().UTC().AddDate(0, 0, -45).Format(time.RFC3339)

	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(domws.Workspace{ID: "ws-arch", Name: "arch", Revision: 1}); err != nil {
			return err
		}
		if err := tx.SaveThread(domconv.Thread{ID: "th-arch", WorkspaceID: "ws-arch", Title: "arch", Revision: 1, UpdatedAt: oldTime}); err != nil {
			return err
		}
		if err := tx.InsertRun(domexec.Run{
			ID: "r-arch", WorkspaceID: "ws-arch", ThreadID: "th-arch",
			Status: "succeeded", CreatedAt: oldTime, FinishedAt: oldTime,
		}, "k-arch", "h-arch"); err != nil {
			return err
		}
		if err := tx.SaveStep(domexec.Step{ID: "s-arch", RunID: "r-arch", AgentID: "ag-1", Status: "succeeded"}); err != nil {
			return err
		}
		if err := tx.SaveAttempt(domexec.Attempt{ID: "a-arch", RunID: "r-arch", StepID: "s-arch", Number: 1, Status: "succeeded", StartedAt: oldTime, FinishedAt: oldTime}); err != nil {
			return err
		}
		if err := tx.AppendEvent("r-arch", "s-arch", "ag-1", "skill_read", map[string]any{"skill_id": "file-delivery", "step_id": "s-arch", "observed_at": oldTime}); err != nil {
			return err
		}
		if err := tx.AppendEvent("r-arch", "s-arch", "ag-1", "tool_finished", map[string]any{"name": "read_file", "status": "ok"}); err != nil {
			return err
		}
		return tx.AppendEvent("r-arch", "s-arch", "ag-1", "run_finished", map[string]any{"status": "succeeded"})
	}); err != nil {
		t.Fatal(err)
	}

	stats, err := db.ArchiveColdEvents(t.Context(), store.ArchiveOptions{
		RetentionDays: store.DefaultEventsArchiveDays,
		RequireIdle:   true,
	})
	if err != nil || stats.ArchivedRuns != 1 || stats.ArchivedEvents != 3 {
		t.Fatalf("archive stats = %+v err=%v", stats, err)
	}

	// 1. event-history pages seamlessly from cold archive.
	hist := authCall(s, http.MethodGet, "/api/v1/runs/r-arch/event-history?after=0&limit=2", nil, cookie, csrf)
	if hist.Code != 200 {
		t.Fatalf("event-history status=%d body=%s", hist.Code, hist.Body.String())
	}
	var page store.EventPage
	if err := json.Unmarshal(hist.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 2 || page.NextCursor != "2" {
		t.Fatalf("archived event-history page = %+v", page)
	}

	// 2. SSE replay streams archived events and closes on terminal run.
	sse := authCall(s, http.MethodGet, "/api/v1/runs/r-arch/events?after=0", nil, cookie, csrf)
	if sse.Code != 200 {
		t.Fatalf("SSE status=%d", sse.Code)
	}
	if got := strings.Count(sse.Body.String(), "data: "); got != 3 {
		t.Fatalf("expected 3 replayed SSE events from cold archive, got %d: %s", got, sse.Body.String())
	}

	// 3. run detail returns archived cursor = 3.
	runResp := authCall(s, http.MethodGet, "/api/v1/runs/r-arch", nil, cookie, csrf)
	if runResp.Code != 200 {
		t.Fatalf("run detail status=%d body=%s", runResp.Code, runResp.Body.String())
	}
	var view struct {
		Cursor int64 `json:"cursor"`
	}
	if err := json.Unmarshal(runResp.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.Cursor != 3 {
		t.Fatalf("archived run cursor = %d, want 3", view.Cursor)
	}

	// 4. trajectory endpoint still reads skill_read receipts from cold archive.
	traj := authCall(s, http.MethodGet, "/api/v1/runs/r-arch/learning", nil, cookie, csrf)
	if traj.Code != 200 {
		t.Fatalf("trajectory status=%d body=%s", traj.Code, traj.Body.String())
	}
	if !strings.Contains(traj.Body.String(), "file-delivery") {
		t.Fatalf("expected archived skill_read receipt in trajectory: %s", traj.Body.String())
	}
}
