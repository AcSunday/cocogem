package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	appengine "github.com/AcSunday/cocogem/internal/app/engine"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/testutil"

	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	// TestSettingsFieldMergeAndPermissionEpoch is the settings API regression: a
	// permission-only PATCH preserves the other fields, advances the server-owned
	// epoch exactly once, and the retired preset role assignments are gone.
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
)

func TestSettingsFieldMergeAndPermissionEpoch(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	api := newDeliveryAPI(t, dir, db, nil)
	patch := func(in SettingsInput, revision, want int, out any) []byte {
		t.Helper()
		return api.call("PATCH", "/api/v1/settings", in, map[string]string{"If-Match": strconv.Itoa(revision)}, want, out)
	}

	var settings domws.Settings
	api.call("GET", "/api/v1/settings", nil, nil, 200, &settings)
	if settings.Revision != 1 || settings.DefaultCoordinatorID != "" || settings.ExecutionMode != domperm.DefaultExecutionMode || settings.PermissionEpoch != 1 {
		t.Fatalf("unset settings = %+v", settings)
	}
	raw, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	for _, banned := range []string{`"assignments"`, `"workflow"`} {
		if bytes.Contains(raw, []byte(banned)) {
			t.Fatalf("settings still expose %s: %s", banned, raw)
		}
	}

	days := 14
	budget := domtask.BudgetPolicy{AutoContinuations: 9, ParallelBranches: 3, WriterBranches: 1, FixRounds: 2, NoProgressFailures: 2}
	var seeded domws.Settings
	patch(SettingsInput{RetentionDays: &days, CollaborationBudget: &budget}, 1, 200, &seeded)
	if seeded.RetentionDays != 14 || seeded.CollaborationBudget.AutoContinuations != 9 {
		t.Fatalf("seed = %+v", seeded)
	}
	epoch := seeded.PermissionEpoch
	full := domperm.ExecutionFullAccess
	var moved domws.Settings
	patch(SettingsInput{ExecutionMode: &full}, seeded.Revision, 200, &moved)
	if moved.ExecutionMode != domperm.ExecutionFullAccess || moved.PermissionEpoch != epoch+1 {
		t.Fatalf("permission move = %+v", moved)
	}
	if moved.RetentionDays != 14 || moved.CollaborationBudget.AutoContinuations != 9 {
		t.Fatalf("permission-only patch cleared unrelated fields: %+v", moved)
	}
	var same domws.Settings
	patch(SettingsInput{ExecutionMode: &full}, moved.Revision, 200, &same)
	if same.PermissionEpoch != moved.PermissionEpoch {
		t.Fatalf("unchanged mode advanced the epoch: %+v", same)
	}
	// The epoch is server-owned.
	var rejected struct {
		Error struct{ Code string }
	}
	epochValue := 7
	patch(SettingsInput{PermissionEpoch: &epochValue}, same.Revision, 400, &rejected)
	if rejected.Error.Code != "invalid_request" {
		t.Fatalf("client-owned epoch was accepted: %+v", rejected)
	}
}

func TestRuntimePolicyDefaultsHotReloadAndBudgetUnlimited(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(dir, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	envPolicy := domws.DefaultRuntimePolicy()
	envPolicy.MaxParallelRuns = 9
	envPolicy.TransientRetryLimit = 7
	envPolicy.FirstResponseTimeoutSeconds = 420
	envPolicy.StallTimeoutSeconds = 720
	envPolicy.StallAction = "stop"
	envPolicy.HistoryMessages = 300
	envPolicy.HistoryTokens = 180000

	ctx, cancel := context.WithCancel(context.Background())
	engine := &appengine.Engine{
		Store:         db,
		AllowedModels: []string{"default"}, Runners: map[string]contract.Runner{"": testutil.Loop{Model: testutil.Model{}}}, Web: testutil.Web{},
	}
	engine.ApplyRuntimePolicy(envPolicy)
	if err := engine.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); engine.Wait() }()

	server := httptest.NewUnstartedServer(nil)
	app, err := New(Config{
		Host:                 server.Listener.Addr().String(),
		AuthFile:             filepath.Join(dir, "auth.json"),
		WebDir:               dir,
		Models:               []string{"default"},
		Roots:                []string{dir},
		ModelConfigured:      true,
		Model:                testutil.Model{},
		DefaultRuntimePolicy: envPolicy,
	}, db, engine)
	if err != nil {
		t.Fatal(err)
	}
	server.Config.Handler = app.Handler()
	server.Start()
	t.Cleanup(server.Close)

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := server.Client()
	client.Jar = jar
	api := &deliveryAPI{t: t, server: server, client: client}
	var session SessionReply
	api.call("POST", "/auth/setup", PasswordInput{Password: "runtime-policy-password"}, nil, 200, &session)
	api.csrf = session.CSRFToken

	// Before any UI save, GET /api/v1/settings surfaces the startup env defaults.
	var initial domws.Settings
	rawSettings := api.call("GET", "/api/v1/settings", nil, nil, 200, &initial)
	validateResponse(t, "/api/v1/settings", "get", 200, rawSettings)
	if initial.RuntimePolicy.MaxParallelRuns != 9 || initial.RuntimePolicy.TransientRetryLimit != 7 || initial.RuntimePolicy.StallAction != "stop" || initial.RuntimePolicy.HistoryTokens != 180000 {
		t.Fatalf("GET /api/v1/settings did not expose startup DefaultRuntimePolicy: %+v", initial.RuntimePolicy)
	}
	if initial.CollaborationBudget.PolicyVersion != domtask.BudgetPolicyVersion || initial.CollaborationBudget.ReworkRounds != 5 || initial.CollaborationBudget.MaxHandoffs != 80 || initial.CollaborationBudget.AutoContinuations != 150 {
		t.Fatalf("GET /api/v1/settings budget defaults = %+v", initial.CollaborationBudget)
	}

	// GET /api/v1/system reflects live limits without retired keys.
	var sys SystemInfo
	rawSys := api.call("GET", "/api/v1/system", nil, nil, 200, &sys)
	validateResponse(t, "/api/v1/system", "get", 200, rawSys)
	if sys.Limits["parallel_runs"] != 9 || sys.Limits["thread_members"] != domws.MaxThreadMembers || sys.Limits["transient_retries"] != 7 || sys.Limits["history_tokens"] != 180000 {
		t.Fatalf("initial /api/v1/system limits = %+v", sys.Limits)
	}
	for _, retired := range []string{"members", "handoffs", "steps", "handoff_depth"} {
		if _, ok := sys.Limits[retired]; ok {
			t.Fatalf("/api/v1/system still exposes retired limit %q: %+v", retired, sys.Limits)
		}
	}

	// PATCH /api/v1/settings with runtime_policy hot-reloads the running engine and updates /api/v1/system.
	updatedRuntime := domws.RuntimePolicy{
		MaxParallelRuns:             12,
		TransientRetryLimit:         0,
		FirstResponseTimeoutSeconds: 0,
		StallTimeoutSeconds:         600,
		StallAction:                 "warn",
		RunTimeoutSeconds:           3600,
		StepTimeoutSeconds:          900,
		HistoryMessages:             512,
		HistoryTokens:               250000,
	}
	var saved domws.Settings
	rawSaved := api.call("PATCH", "/api/v1/settings", SettingsInput{RuntimePolicy: &updatedRuntime}, map[string]string{"If-Match": strconv.Itoa(initial.Revision)}, 200, &saved)
	validateResponse(t, "/api/v1/settings", "patch", 200, rawSaved)
	if saved.RuntimePolicy.PolicyVersion != domws.RuntimePolicyVersion || saved.RuntimePolicy.MaxParallelRuns != 12 || saved.RuntimePolicy.TransientRetryLimit != 0 || saved.RuntimePolicy.FirstResponseTimeoutSeconds != 0 {
		t.Fatalf("saved runtime_policy = %+v", saved.RuntimePolicy)
	}
	if engine.MaxParallelRunsLimit() != 12 || engine.TransientRetryLimitValue() != 0 {
		t.Fatalf("engine did not hot-reload runtime policy: parallel=%d retry=%d", engine.MaxParallelRunsLimit(), engine.TransientRetryLimitValue())
	}
	limits := engine.EffectiveLimits()
	if limits.FirstResponse != 0 || limits.Stall != 10*time.Minute || limits.RunTimeout != time.Hour || limits.StepTimeout != 15*time.Minute || limits.StallAction != "warn" {
		t.Fatalf("engine limits not hot-reloaded: %+v", limits)
	}
	hist := engine.EffectiveHistoryLimits()
	if hist.Messages != 512 || hist.Tokens != 250000 {
		t.Fatalf("engine history limits not hot-reloaded: %+v", hist)
	}
	api.call("GET", "/api/v1/system", nil, nil, 200, &sys)
	if sys.Limits["parallel_runs"] != 12 || sys.Limits["queued_runs"] != 240 || sys.Limits["transient_retries"] != 0 || sys.Limits["first_response_seconds"] != 0 || sys.Limits["run_seconds"] != 3600 || sys.Limits["step_seconds"] != 900 || sys.Limits["history_messages"] != 512 || sys.Limits["history_tokens"] != 250000 {
		t.Fatalf("hot-reloaded /api/v1/system limits = %+v", sys.Limits)
	}

	// PATCH /api/v1/settings with collaboration_budget omitting policy_version and setting 0 (unlimited) must preserve 0!
	unlimited := domtask.BudgetPolicy{
		ReworkRounds:       0,
		MaxHandoffs:        0,
		AutoContinuations:  0,
		ParallelBranches:   10,
		WriterBranches:     5,
		FixRounds:          0,
		NoProgressFailures: 0,
	}
	var savedBudget domws.Settings
	rawBudget := api.call("PATCH", "/api/v1/settings", SettingsInput{CollaborationBudget: &unlimited}, map[string]string{"If-Match": strconv.Itoa(saved.Revision)}, 200, &savedBudget)
	validateResponse(t, "/api/v1/settings", "patch", 200, rawBudget)
	if savedBudget.CollaborationBudget.PolicyVersion != domtask.BudgetPolicyVersion ||
		savedBudget.CollaborationBudget.ReworkRounds != 0 ||
		savedBudget.CollaborationBudget.MaxHandoffs != 0 ||
		savedBudget.CollaborationBudget.AutoContinuations != 0 ||
		savedBudget.CollaborationBudget.FixRounds != 0 ||
		savedBudget.CollaborationBudget.NoProgressFailures != 0 ||
		savedBudget.CollaborationBudget.ParallelBranches != 10 ||
		savedBudget.CollaborationBudget.WriterBranches != 5 {
		t.Fatalf("explicit unlimited budget was clobbered: %+v", savedBudget.CollaborationBudget)
	}
	// Saving collaboration_budget must not disturb runtime_policy.
	if savedBudget.RuntimePolicy.MaxParallelRuns != 12 || savedBudget.RuntimePolicy.HistoryTokens != 250000 {
		t.Fatalf("budget patch disturbed runtime_policy: %+v", savedBudget.RuntimePolicy)
	}

	// Taskless multi-member thread run snapshots CollaborationPolicy from global settings,
	// and a thread accepts > 10 members up to MaxThreadMembers while rejecting MaxThreadMembers+1.
	var ws domws.Workspace
	api.call("POST", "/api/v1/workspaces", WorkspaceInput{Name: "budget-ws"}, nil, 200, &ws)
	var members Page[domws.Agent]
	api.call("GET", "/api/v1/workspaces/"+ws.ID+"/agents", nil, nil, 200, &members)
	ids := make([]string, 0, domws.MaxThreadMembers+1)
	for _, m := range members.Items {
		ids = append(ids, m.ID)
	}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		for len(ids) < domws.MaxThreadMembers+1 {
			idx := len(ids) + 1
			created := domws.Agent{
				ID:          domid.NewID(),
				WorkspaceID: ws.ID,
				DisplayName: fmt.Sprintf("Member %d", idx),
				Handle:      fmt.Sprintf("member-%d", idx),
				Model:       "default",
				Revision:    1,
			}
			if err := tx.SaveAgent(created); err != nil {
				return err
			}
			ids = append(ids, created.ID)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// 33 members rejected
	api.call("POST", "/api/v1/workspaces/"+ws.ID+"/threads", domconv.Thread{
		Title:         "too-many",
		AgentIDs:      ids,
		CoordinatorID: ids[0],
	}, nil, 400, nil)
	// 12 members accepted (> old 10 limit)
	var th domconv.Thread
	api.call("POST", "/api/v1/workspaces/"+ws.ID+"/threads", domconv.Thread{
		Title:         "twelve-members",
		AgentIDs:      ids[:12],
		CoordinatorID: ids[0],
	}, nil, 200, &th)

	var run domexec.Run
	rawRun := api.call("POST", "/api/v1/threads/"+th.ID+"/runs", domexec.RunInput{Message: "hello"}, map[string]string{"Idempotency-Key": "budget-snapshot-key-12345"}, 202, &run)
	validateResponse(t, "/api/v1/threads/{id}/runs", "post", 202, rawRun)
	if run.CollaborationPolicy == nil {
		t.Fatalf("taskless run did not snapshot CollaborationPolicy: %+v", run)
	}
	if run.CollaborationPolicy.PolicyVersion != domtask.BudgetPolicyVersion || run.CollaborationPolicy.ReworkRounds != 0 || run.CollaborationPolicy.MaxHandoffs != 0 {
		t.Fatalf("taskless run CollaborationPolicy = %+v", run.CollaborationPolicy)
	}
}
