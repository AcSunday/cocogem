package httpapi

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	appengine "github.com/AcSunday/cocogem/internal/app/engine"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/testutil"
)

func TestThreadRunsAudienceValidationAndGodViewResponse(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	engine := &appengine.Engine{
		Store:   db,
		Runners: map[string]contract.Runner{"": testutil.Loop{Model: testutil.Model{}}},
		Web:     testutil.Web{},
	}
	api := newDeliveryAPI(t, dir, db, engine)

	var ws domws.Workspace
	api.call("POST", "/api/v1/workspaces", WorkspaceInput{Name: "受众测试"}, nil, 200, &ws)
	var members Page[domws.Agent]
	api.call("GET", "/api/v1/workspaces/"+ws.ID+"/agents", nil, nil, 200, &members)
	if len(members.Items) < 3 {
		t.Fatalf("expected at least 3 members, got %d", len(members.Items))
	}
	a0, a1, a2 := members.Items[0], members.Items[1], members.Items[2]

	var thread domconv.Thread
	api.call("POST", "/api/v1/workspaces/"+ws.ID+"/threads", domconv.Thread{
		Title:         "受众时间线",
		AgentIDs:      []string{a0.ID, a1.ID, a2.ID},
		CoordinatorID: a0.ID,
	}, nil, 200, &thread)

	// Invalid audience rejected with 400.
	api.call("POST", "/api/v1/threads/"+thread.ID+"/runs", domexec.RunInput{
		Message:  "bad audience",
		Targets:  []string{a0.ID},
		Audience: "secret_invalid",
	}, map[string]string{"Idempotency-Key": "audience-invalid-0001"}, 400, nil)

	// Unknown visible_to rejected with 400.
	api.call("POST", "/api/v1/threads/"+thread.ID+"/runs", domexec.RunInput{
		Message:   "unknown member",
		Targets:   []string{a0.ID},
		Audience:  domconv.AudiencePrivate,
		VisibleTo: []string{a0.ID, "nonexistent-member"},
	}, map[string]string{"Idempotency-Key": "audience-unknown-0002"}, 400, nil)

	// Valid private run targeting a0 with visible_to=[a0, a1] succeeds and projects God-view metadata.
	var privRun domexec.Run
	api.call("POST", "/api/v1/threads/"+thread.ID+"/runs", domexec.RunInput{
		Message:   "只有a0和a1可见的私密消息",
		Targets:   []string{a0.ID},
		Audience:  domconv.AudiencePrivate,
		VisibleTo: []string{a1.ID},
	}, map[string]string{"Idempotency-Key": "audience-private-0003"}, 202, &privRun)

	wantVisible := domconv.NormalizeVisibleTo(a0.ID, a1.ID)
	if privRun.Input.Audience != domconv.AudiencePrivate || !slices.Equal(privRun.Input.VisibleTo, wantVisible) {
		t.Fatalf("private run input not normalized: %+v", privRun.Input)
	}

	var runView RunView
	api.call("GET", "/api/v1/runs/"+privRun.ID, nil, nil, 200, &runView)
	if len(runView.Steps) != 1 || runView.Steps[0].Audience != domconv.AudiencePrivate || !slices.Equal(runView.Steps[0].VisibleTo, wantVisible) {
		t.Fatalf("private step lost audience metadata: %+v", runView.Steps)
	}

	var view ThreadView
	api.call("GET", "/api/v1/threads/"+thread.ID, nil, nil, 200, &view)
	if len(view.Messages.Items) == 0 {
		t.Fatal("expected user message in ThreadView")
	}
	userMsg := view.Messages.Items[0]
	if userMsg.Audience != domconv.AudiencePrivate || !slices.Equal(userMsg.VisibleTo, wantVisible) {
		t.Fatalf("user message in ThreadView lost private metadata: %+v", userMsg)
	}
}
