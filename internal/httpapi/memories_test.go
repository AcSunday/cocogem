package httpapi

import (
	"strconv"
	"testing"

	"github.com/AcSunday/cocogem/internal/app/engine"
	"github.com/AcSunday/cocogem/internal/app/memorysvc"
	"github.com/AcSunday/cocogem/internal/domain/execution"
	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/domain/memory"
	"github.com/AcSunday/cocogem/internal/httpapi/dto"
	"github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func TestWorkspaceMemoryDisabledByDefault(t *testing.T) {
	_, db, workspaceID, _, _ := permissionFixture(t)
	api := newDeliveryAPI(t, t.TempDir(), db, &engine.Engine{Store: db, Memory: memorysvc.New(db)})
	var settings memory.LearningSettings
	api.call("GET", "/api/v1/workspaces/"+workspaceID+"/learning-settings", nil, nil, 200, &settings)
	if settings.MemoryEnabled {
		t.Fatal("workspace memory enabled by default")
	}
	api.call("PATCH", "/api/v1/workspaces/"+workspaceID+"/learning-settings", memory.LearningSettings{MemoryEnabled: true}, nil, 200, &settings)
	if !settings.MemoryEnabled {
		t.Fatal("workspace memory failed to enable")
	}
}

func TestMemoryCorrectionAndForgetAPI(t *testing.T) {
	_, db, workspaceID, _, _ := permissionFixture(t)
	api := newDeliveryAPI(t, t.TempDir(), db, &engine.Engine{Store: db, Memory: memorysvc.New(db)})
	var original memory.Entry
	p := memory.Proposal{RequestID: id.NewID(), Scope: "workspace", Kind: "knowledge", Topic: "Dates", Body: "Use ISO dates."}
	api.call("POST", "/api/v1/workspaces/"+workspaceID+"/memories", p, nil, 200, &original)
	path := "/api/v1/memories/" + original.ID
	decide := func(entry memory.Entry, action string, fields map[string]any, status int) memory.Entry {
		t.Helper()
		input := map[string]any{"request_id": id.NewID(), "action": action, "revision": entry.Revision, "digest": entry.Digest}
		for k, v := range fields {
			input[k] = v
		}
		var result memory.Entry
		api.call("POST", path+"/decisions", input, map[string]string{"If-Match": strconv.Itoa(entry.Generation)}, status, &result)
		return result
	}
	active := decide(original, "approve", nil, 200)
	frozen := decide(active, "suspend", nil, 200)
	resumed := decide(frozen, "resume", nil, 200)
	if resumed.Status != "active" || resumed.Revision != active.Revision {
		t.Fatalf("resume = %+v", resumed)
	}
	decide(resumed, "correct", map[string]any{"correction": map[string]any{"body": "new", "topic": p.Topic, "scope": "user"}}, 400)
	change := map[string]any{"correction": map[string]any{"body": "Use locale dates.", "topic": p.Topic}}
	pending := decide(resumed, "correct", change, 200)
	if pending.Status != "proposed" || pending.Revision != 2 || pending.CurrentRevision != 1 {
		t.Fatalf("correction = %+v", pending)
	}
	decide(resumed, "correct", change, 412)
	next := decide(pending, "approve", nil, 200)
	var history memory.Page
	api.call("GET", path+"/revisions", nil, nil, 200, &history)
	if len(history.Items) != 2 || next.Revision != 2 || next.Status != "active" {
		t.Fatalf("updated entry = %+v, history = %+v", next, history)
	}
	decide(next, "forget", nil, 400)
	forget := map[string]any{"request_id": id.NewID(), "confirm_forget": true}
	for range 2 {
		receipt := decide(next, "forget", forget, 200)
		if receipt.Status != "forgotten" || receipt.Topic != "" || receipt.Body != "" {
			t.Fatalf("forget receipt = %+v", receipt)
		}
	}
	api.call("GET", path+"/revisions", nil, nil, 200, &history)
	for _, e := range history.Items {
		if e.Body != "" || e.Topic != "" || len(e.Hints) != 0 {
			t.Fatalf("forgotten revision leaked: %+v", e)
		}
	}
}

func TestRunMemoriesRechecksRevokedEvidence(t *testing.T) {
	_, db, workspaceID, threadID, memberID := permissionFixture(t)
	api := newDeliveryAPI(t, t.TempDir(), db, &engine.Engine{Store: db, Memory: memorysvc.New(db)})
	var entry memory.Entry
	p := memory.Proposal{RequestID: id.NewID(), Scope: "workspace", Kind: "knowledge", Topic: "Dates", Body: "Use ISO dates."}
	api.call("POST", "/api/v1/workspaces/"+workspaceID+"/memories", p, nil, 200, &entry)
	decide := func(action string) {
		t.Helper()
		d := memory.Decision{RequestID: id.NewID(), Action: action, Revision: entry.Revision, Digest: entry.Digest}
		api.call("POST", "/api/v1/memories/"+entry.ID+"/decisions", d, map[string]string{"If-Match": strconv.Itoa(entry.Generation)}, 200, &entry)
	}
	decide("approve")
	now := id.Now()
	err := db.Write(t.Context(), func(tx *sqlite.Tx) error {
		if err := tx.InsertRun(execution.Run{ID: "r", ThreadID: threadID, WorkspaceID: workspaceID, Status: "succeeded", CreatedAt: now}, "key", "hash"); err != nil {
			return err
		}
		if err := tx.SaveStep(execution.Step{ID: "s", RunID: "r", AgentID: memberID, Role: "responder", Status: "succeeded"}); err != nil {
			return err
		}
		if err := tx.SaveAttempt(execution.Attempt{ID: "a", RunID: "r", StepID: "s", Number: 1, Status: "succeeded", StartedAt: now}); err != nil {
			return err
		}
		return tx.SaveMemoryUse(memory.Use{
			RunID: "r", StepID: "s", AttemptID: "a", MemberID: memberID, MemoryID: entry.ID, Revision: entry.Revision,
			CreatedAt: now, Event: "presented", Channel: "automatic", Digest: entry.Digest,
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	var uses dto.MemoryUses
	const path = "/api/v1/runs/r/memories"
	api.call("GET", path, nil, nil, 200, &uses)
	if len(uses.Items) != 1 || uses.Items[0].Topic != p.Topic || uses.Items[0].Excerpt != p.Body {
		t.Fatalf("missing authorized excerpt: %+v", uses)
	}
	decide("revoke")
	api.call("GET", path, nil, nil, 200, &uses)
	if uses.Items == nil || len(uses.Items) != 0 {
		t.Fatalf("want empty list after revocation, got %+v", uses)
	}
}

func TestMemoryAPIScopesAndFrozenReview(t *testing.T) {
	_, db, workspaceID, _, memberID := permissionFixture(t)
	api := newDeliveryAPI(t, t.TempDir(), db, &engine.Engine{Store: db, Memory: memorysvc.New(db)})
	const mine = "/api/v1/me/memories"
	project := "/api/v1/workspaces/" + workspaceID + "/memories"
	var empty memory.Page
	api.call("GET", project, nil, nil, 200, &empty)
	if empty.Items == nil || len(empty.Items) != 0 {
		t.Fatalf("want empty list, got %#v", empty.Items)
	}
	api.call("GET", project+"?limit=101", nil, nil, 400, nil)
	api.call("GET", "/api/v1/runs/missing/memories", nil, nil, 404, nil)
	p := memory.Proposal{RequestID: "project-proposal-001", Scope: "workspace", Kind: "preference", Topic: "Format", Body: "Use CSV exports."}
	api.call("POST", mine, p, nil, 404, nil)
	api.call("POST", project, map[string]string{"workspace_id": workspaceID}, nil, 400, nil)
	api.call("POST", project, p, map[string]string{"csrf": "invalid"}, 403, nil)
	personal := memory.Proposal{RequestID: "personal-proposal-001", Scope: "user", Kind: "preference", Topic: "Dates", Body: "Use ISO dates."}
	api.call("POST", mine, personal, nil, 400, nil)
	personal.WorkspaceIDs = []string{workspaceID}
	personal.RecipientIDs = []string{memberID}
	api.call("POST", project, personal, nil, 404, nil)
	var user memory.Entry
	api.call("POST", mine, personal, nil, 200, &user)
	if user.Scope != "user" || user.WorkspaceID != "" {
		t.Fatalf("wrong personal owner: %+v", user)
	}
	var e, replay memory.Entry
	api.call("POST", project, p, nil, 200, &e)
	api.call("POST", project, p, nil, 200, &replay)
	if e.ID == "" || e.ID != replay.ID || e.WorkspaceID != workspaceID || e.Status != "proposed" || e.Digest == "" {
		t.Fatalf("proposal or replay mismatch: %+v %+v", e, replay)
	}
	p.Topic = "Other"
	api.call("POST", project, p, nil, 409, nil)
	path := "/api/v1/memories/" + e.ID
	d := memory.Decision{RequestID: "approve-project-001", Action: "approve", Digest: e.Digest, Revision: e.Revision}
	match := map[string]string{"If-Match": strconv.Itoa(e.Generation)}
	for _, raw := range []string{"", "0", match["If-Match"] + "extra", strconv.Itoa(e.Generation + 1)} {
		api.call("POST", path+"/decisions", d, map[string]string{"If-Match": raw}, 412, nil)
	}
	changed := d
	changed.Digest = "another-snapshot"
	api.call("POST", path+"/decisions", changed, match, 412, nil)
	changed = d
	changed.Revision++
	api.call("POST", path+"/decisions", changed, match, 412, nil)
	var approved memory.Entry
	api.call("POST", path+"/decisions", d, match, 200, &approved)
	api.call("POST", path+"/decisions", d, match, 200, &replay)
	if approved.Status != "active" || approved.Generation <= e.Generation || approved.Generation != replay.Generation {
		t.Fatalf("approval or replay mismatch: %+v %+v", approved, replay)
	}
	d.Action = "revoke"
	api.call("POST", path+"/decisions", d, match, 409, nil)
	d.RequestID = id.NewID()
	api.call("POST", path+"/decisions", d, match, 412, nil)
	var page memory.Page
	api.call("GET", project+"?q=Format&status=active&kind=preference&limit=1", nil, nil, 200, &page)
	if len(page.Items) != 1 || page.Items[0].ID != e.ID {
		t.Fatalf("missing approved memory: %+v", page)
	}
	api.call("GET", project+"?source_message_id=missing", nil, nil, 200, &page)
	if len(page.Items) != 0 {
		t.Fatalf("unexpected source match: %+v", page)
	}
	api.call("GET", path+"/revisions", nil, nil, 200, &page)
	if len(page.Items) != 1 || page.Items[0].Revision != e.Revision {
		t.Fatalf("wrong revision history: %+v", page)
	}
}
