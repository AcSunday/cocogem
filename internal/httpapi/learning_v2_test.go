package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	appengine "github.com/AcSunday/cocogem/internal/app/engine"
	"github.com/AcSunday/cocogem/internal/app/learningsvc"
	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	domlearn "github.com/AcSunday/cocogem/internal/domain/learning"
	"github.com/AcSunday/cocogem/internal/httpapi/dto"
	"github.com/AcSunday/cocogem/internal/skill"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	builtinassets "github.com/AcSunday/cocogem/skills"
)

type stubLearningModel struct{}

func (stubLearningModel) Complete(_ context.Context, _ contract.Request, _ func(string) error) (contract.Response, error) {
	return contract.Response{
		Blocks:       []contract.Block{{Type: "text", Text: `{"items":[]}`}},
		UsageKnown:   true,
		InputTokens:  10,
		OutputTokens: 5,
	}, nil
}

func TestLearningV2AndGlobalSkillsEndpoints(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	skillsReg, err := skill.New(builtinassets.BuiltinFS, skill.WithDataDir(filepath.Join(dir, "skills")))
	if err != nil {
		t.Fatal(err)
	}
	learnSvc, err := learningsvc.New(learningsvc.Config{
		DataDir:      dir,
		StateDB:      db,
		Skills:       skillsReg,
		Model:        stubLearningModel{},
		IdleCooldown: 50 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer learnSvc.Close()
	if err := learnSvc.Bootstrap(t.Context()); err != nil {
		t.Fatal(err)
	}

	taskSvc := tasksvc.New(db, nil)
	taskSvc.OnWorkspaceDeleted = learnSvc.OnWorkspaceDeleted
	eng := &appengine.Engine{Store: db, Skills: skillsReg, Learning: learnSvc, Tasks: taskSvc}
	webDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(webDir, "index.html"), []byte("<!doctype html>"), 0600); err != nil {
		t.Fatal(err)
	}

	openedDir := ""
	srv, err := New(Config{
		Host:            "local.test",
		AuthFile:        filepath.Join(dir, "auth.json"),
		WebDir:          webDir,
		Models:          []string{"default"},
		ModelConfigured: true,
		Model:           stubLearningModel{},
		Skills:          skillsReg,
		Tasks:           taskSvc,
		Learning:        learnSvc,
		OpenDir:         func(p string) error { openedDir = p; return nil },
	}, db, eng)
	if err != nil {
		t.Fatal(err)
	}

	auth := authCall(srv, http.MethodPost, "/auth/setup", PasswordInput{Password: testPassword}, nil, "")
	if auth.Code != 200 {
		t.Fatalf("auth setup failed: %d %s", auth.Code, auth.Body.String())
	}
	var session struct {
		CSRFToken string `json:"csrf_token"`
	}
	_ = json.Unmarshal(auth.Body.Bytes(), &session)
	cookie := auth.Result().Cookies()[0]

	// CSRF negative check.
	noCSRF := authCall(srv, http.MethodPost, "/api/v1/learning/entries", dto.CreateLearningEntryInput{
		Type: "habit", Scope: "global", Title: "bad",
	}, cookie, "")
	if noCSRF.Code != 403 {
		t.Fatalf("expected 403 without CSRF, got %d %s", noCSRF.Code, noCSRF.Body.String())
	}

	// Create workspace and habit + project fact.
	wsResp := authCall(srv, http.MethodPost, "/api/v1/workspaces", map[string]any{"name": "测试项目"}, cookie, session.CSRFToken)
	if wsResp.Code != 200 {
		t.Fatalf("create workspace status=%d %s", wsResp.Code, wsResp.Body.String())
	}
	var ws struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(wsResp.Body.Bytes(), &ws)

	createResp := authCall(srv, http.MethodPost, "/api/v1/learning/entries", dto.CreateLearningEntryInput{
		Type: "habit", Scope: "global", Title: "先给 3 行结论", Body: "再展开细节",
	}, cookie, session.CSRFToken)
	if createResp.Code != 200 {
		t.Fatalf("create entry status=%d %s", createResp.Code, createResp.Body.String())
	}
	validateResponse(t, "/api/v1/learning/entries", "post", 200, createResp.Body.Bytes())
	var created dto.LearningEntry
	_ = json.Unmarshal(createResp.Body.Bytes(), &created)

	// Overview returns the habit and conforms to OpenAPI.
	ovResp := authCall(srv, http.MethodGet, "/api/v1/learning/overview?workspace_id="+ws.ID, nil, cookie, session.CSRFToken)
	if ovResp.Code != 200 {
		t.Fatalf("overview status=%d %s", ovResp.Code, ovResp.Body.String())
	}
	validateResponse(t, "/api/v1/learning/overview", "get", 200, ovResp.Body.Bytes())
	var ov dto.LearningOverview
	_ = json.Unmarshal(ovResp.Body.Bytes(), &ov)
	if len(ov.Habits) != 1 || ov.Habits[0].Title != "先给 3 行结论" {
		t.Fatalf("unexpected overview habits: %+v", ov.Habits)
	}

	// Update pin + revoke + restore.
	pinned := true
	updResp := authCall(srv, http.MethodPatch, "/api/v1/learning/entries/"+created.ID, dto.UpdateLearningEntryInput{Pinned: &pinned}, cookie, session.CSRFToken)
	if updResp.Code != 200 {
		t.Fatalf("update status=%d %s", updResp.Code, updResp.Body.String())
	}
	validateResponse(t, "/api/v1/learning/entries/{id}", "patch", 200, updResp.Body.Bytes())

	revResp := authCall(srv, http.MethodPost, "/api/v1/learning/entries/"+created.ID+"/revoke", dto.RevokeLearningEntryInput{Reason: "not_needed"}, cookie, session.CSRFToken)
	if revResp.Code != 200 {
		t.Fatalf("revoke status=%d %s", revResp.Code, revResp.Body.String())
	}
	var revoked dto.LearningEntry
	_ = json.Unmarshal(revResp.Body.Bytes(), &revoked)
	if revoked.Status != domlearn.StatusDormant {
		t.Fatalf("expected dormant status, got %s", revoked.Status)
	}

	resResp := authCall(srv, http.MethodPost, "/api/v1/learning/entries/"+created.ID+"/restore", map[string]any{}, cookie, session.CSRFToken)
	if resResp.Code != 200 {
		t.Fatalf("restore status=%d %s", resResp.Code, resResp.Body.String())
	}

	// Learning settings (default unlimited, explicit daily limit, clear back to 0) & fail-open embedding test.
	limit := 2_000_000
	setResp := authCall(srv, http.MethodPatch, "/api/v1/learning/settings", dto.LearningSettingsPatch{DailyTokenLimit: &limit}, cookie, session.CSRFToken)
	if setResp.Code != 200 {
		t.Fatalf("patch settings status=%d %s", setResp.Code, setResp.Body.String())
	}
	validateResponse(t, "/api/v1/learning/settings", "patch", 200, setResp.Body.Bytes())
	var settings dto.LearningSettings
	_ = json.Unmarshal(setResp.Body.Bytes(), &settings)
	if settings.DailyTokenLimit != 2_000_000 {
		t.Fatalf("expected daily_token_limit=2000000, got %d", settings.DailyTokenLimit)
	}
	zero := 0
	clearResp := authCall(srv, http.MethodPatch, "/api/v1/learning/settings", dto.LearningSettingsPatch{DailyTokenLimit: &zero}, cookie, session.CSRFToken)
	if clearResp.Code != 200 {
		t.Fatalf("clear daily limit status=%d %s", clearResp.Code, clearResp.Body.String())
	}
	_ = json.Unmarshal(clearResp.Body.Bytes(), &settings)
	if settings.DailyTokenLimit != 0 {
		t.Fatalf("expected daily_token_limit=0 (unlimited), got %d", settings.DailyTokenLimit)
	}

	embResp := authCall(srv, http.MethodPost, "/api/v1/learning/embedding/test", dto.EmbeddingTestInput{
		Endpoint: "http://127.0.0.1:1/v1/embeddings", Model: "bge-m3",
	}, cookie, session.CSRFToken)
	if embResp.Code != 200 {
		t.Fatalf("embedding test status=%d %s", embResp.Code, embResp.Body.String())
	}
	validateResponse(t, "/api/v1/learning/embedding/test", "post", 200, embResp.Body.Bytes())
	var embReply dto.EmbeddingTestReply
	_ = json.Unmarshal(embResp.Body.Bytes(), &embReply)
	if embReply.OK || embReply.Error == "" {
		t.Fatalf("expected unreachable embedding error, got %+v", embReply)
	}

	// Rebuild index.
	rebResp := authCall(srv, http.MethodPost, "/api/v1/learning/rebuild", map[string]any{}, cookie, session.CSRFToken)
	if rebResp.Code != 200 {
		t.Fatalf("rebuild status=%d %s", rebResp.Code, rebResp.Body.String())
	}
	validateResponse(t, "/api/v1/learning/rebuild", "post", 200, rebResp.Body.Bytes())

	// Global skills list, custom create/delete, and open-dir.
	gsResp := authCall(srv, http.MethodGet, "/api/v1/skills/global", nil, cookie, session.CSRFToken)
	if gsResp.Code != 200 {
		t.Fatalf("global skills status=%d %s", gsResp.Code, gsResp.Body.String())
	}
	validateResponse(t, "/api/v1/skills/global", "get", 200, gsResp.Body.Bytes())
	var gs dto.GlobalSkillsOverview
	_ = json.Unmarshal(gsResp.Body.Bytes(), &gs)
	if len(gs.Skills) == 0 {
		t.Fatal("expected built-in skills in global overview")
	}

	putResp := authCall(srv, http.MethodPut, "/api/v1/skills/global/my-custom", dto.SaveGlobalSkillInput{
		Content: "---\nname: my-custom\ndescription: Custom test skill.\n---\n\nDo custom work.\n",
	}, cookie, session.CSRFToken)
	if putResp.Code != 200 {
		t.Fatalf("save custom global skill status=%d %s", putResp.Code, putResp.Body.String())
	}

	delSkillResp := authCall(srv, http.MethodDelete, "/api/v1/skills/global/my-custom", nil, cookie, session.CSRFToken)
	if delSkillResp.Code != 200 {
		t.Fatalf("delete custom global skill status=%d %s", delSkillResp.Code, delSkillResp.Body.String())
	}

	openResp := authCall(srv, http.MethodPost, "/api/v1/skills/global/open-dir", map[string]any{}, cookie, session.CSRFToken)
	if openResp.Code != 200 || openedDir == "" {
		t.Fatalf("open-dir failed: status=%d openedDir=%q", openResp.Code, openedDir)
	}
	validateResponse(t, "/api/v1/skills/global/open-dir", "post", 200, openResp.Body.Bytes())

	// Project-scoped fact is deleted when workspace is deleted.
	pfResp := authCall(srv, http.MethodPost, "/api/v1/learning/entries", dto.CreateLearningEntryInput{
		Type: "fact", Scope: "project", WorkspaceID: ws.ID, Title: "本项目事实",
	}, cookie, session.CSRFToken)
	var pf dto.LearningEntry
	_ = json.Unmarshal(pfResp.Body.Bytes(), &pf)
	delWSResp := authCall(srv, http.MethodDelete, "/api/v1/workspaces/"+ws.ID, nil, cookie, session.CSRFToken)
	if delWSResp.Code != 200 {
		t.Fatalf("delete workspace status=%d %s", delWSResp.Code, delWSResp.Body.String())
	}
	if _, err := learnSvc.DB().GetEntry(t.Context(), pf.ID); err == nil {
		t.Fatal("expected project fact removed after workspace delete")
	}
}
