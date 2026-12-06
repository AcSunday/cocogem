package httpapi

import (
	"encoding/json"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domperm "github.com/AcSunday/cocogem/internal/domain/permission"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/workflow"
	"testing"
)

func TestWorkspaceStudioSnapshotAggregatesActivityRelaysPermissionsAndArtifacts(t *testing.T) {
	s, db, cookie, csrf := pagingServer(t, workflow.DefaultLimits())

	var workspace domws.Workspace
	rw := apiCall(s, "POST", "/api/v1/workspaces", WorkspaceInput{Name: "猫猫研发室"}, cookie, csrf, nil)
	if rw.Code != 200 {
		t.Fatalf("create workspace: %d %s", rw.Code, rw.Body.String())
	}
	if err := json.Unmarshal(rw.Body.Bytes(), &workspace); err != nil {
		t.Fatal(err)
	}

	var agentsResp struct {
		Items []domws.Agent `json:"items"`
	}
	rw = apiCall(s, "GET", "/api/v1/workspaces/"+workspace.ID+"/agents", nil, cookie, csrf, nil)
	if rw.Code != 200 {
		t.Fatalf("list agents: %d %s", rw.Code, rw.Body.String())
	}
	if err := json.Unmarshal(rw.Body.Bytes(), &agentsResp); err != nil {
		t.Fatal(err)
	}
	if len(agentsResp.Items) < 3 {
		t.Fatalf("expected at least 3 default agents, got %d", len(agentsResp.Items))
	}
	a0, a1, a2 := agentsResp.Items[0], agentsResp.Items[1], agentsResp.Items[2]

	now := domid.Now()
	thread := domconv.Thread{
		ID:          domid.NewID(),
		WorkspaceID: workspace.ID,
		Title:       "Fix auth token refresh race",
		Revision:    1,
		UpdatedAt:   now,
	}
	run := domexec.Run{
		ID:          domid.NewID(),
		WorkspaceID: workspace.ID,
		ThreadID:    thread.ID,
		Status:      "running",
		CreatedAt:   now,
		StartedAt:   now,
	}
	step1 := domexec.Step{
		ID:          domid.NewID(),
		RunID:       run.ID,
		AgentID:     a0.ID,
		AgentName:   a0.DisplayName,
		Role:        "research",
		Instruction: "Inspect concurrent token refresh calls",
		Status:      "running",
		StartedAt:   now,
	}
	step2 := domexec.Step{
		ID:          domid.NewID(),
		RunID:       run.ID,
		AgentID:     a1.ID,
		AgentName:   a1.DisplayName,
		FromAgentID: a0.ID,
		FromStepID:  step1.ID,
		Role:        "review",
		Instruction: "Verify singleflight mutex diff",
		Status:      "running",
		StartedAt:   now,
	}
	perm := domperm.ToolPermissionRequest{
		ID:                      domid.NewID(),
		WorkspaceID:             workspace.ID,
		ThreadID:                thread.ID,
		RunID:                   run.ID,
		StepID:                  step2.ID,
		AttemptID:               domid.NewID(),
		MemberID:                a2.ID,
		MemberName:              a2.DisplayName,
		ToolCallID:              "call-1",
		Origin:                  domperm.OriginHost,
		ToolName:                "run_command",
		Action:                  "execute",
		NormalizedResourceScope: "/tmp/repo",
		ArgumentsDigest:         "digest-1",
		Reason:                  "commit fix",
		OperationSummary:        "git commit -m fix",
		Status:                  domperm.PermissionPending,
		PermissionEpoch:         1,
		RequestID:               domid.NewID(),
		Revision:                1,
		CreatedAt:               now,
	}
	artV1 := domconv.Artifact{
		ID:        "art-1",
		Version:   1,
		Revision:  1,
		ThreadID:  thread.ID,
		RunID:     run.ID,
		StepID:    step1.ID,
		Type:      "report",
		Title:     "Auth Race Audit v1",
		Body:      "v1",
		CreatedAt: now,
	}
	artV2 := domconv.Artifact{
		ID:        "art-1",
		Version:   2,
		Revision:  1,
		ThreadID:  thread.ID,
		RunID:     run.ID,
		StepID:    step2.ID,
		Type:      "report",
		Title:     "Auth Race Audit v2",
		Body:      "v2",
		CreatedAt: now,
	}

	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveThread(thread); err != nil {
			return err
		}
		if err := tx.InsertRun(run, "studio-key-123456", "studio-hash"); err != nil {
			return err
		}
		if err := tx.SaveStep(step1); err != nil {
			return err
		}
		if err := tx.SaveStep(step2); err != nil {
			return err
		}
		if err := tx.SavePermissionRequest(perm); err != nil {
			return err
		}
		if err := tx.SaveArtifact(artV1); err != nil {
			return err
		}
		return tx.SaveArtifact(artV2)
	}); err != nil {
		t.Fatal(err)
	}

	rw = apiCall(s, "GET", "/api/v1/workspaces/"+workspace.ID+"/studio", nil, cookie, csrf, nil)
	if rw.Code != 200 {
		t.Fatalf("studio endpoint got %d: %s", rw.Code, rw.Body.String())
	}
	var snap StudioSnapshot
	if err := json.Unmarshal(rw.Body.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	if snap.WorkspaceID != workspace.ID || len(snap.Threads) != 1 {
		t.Fatalf("unexpected studio header/threads: %+v", snap)
	}
	if snap.Threads[0].PendingPermissions != 1 || snap.Threads[0].ActiveRunID != run.ID {
		t.Fatalf("unexpected studio thread summary: %+v", snap.Threads[0])
	}
	if len(snap.Relays) != 1 || snap.Relays[0].FromAgentID != a0.ID || snap.Relays[0].ToAgentID != a1.ID {
		t.Fatalf("expected 1 A2A relay, got %+v", snap.Relays)
	}
	if len(snap.PendingPermissions) != 1 || snap.PendingPermissions[0].Request.ID != perm.ID {
		t.Fatalf("expected 1 pending permission, got %+v", snap.PendingPermissions)
	}
	if len(snap.Artifacts) != 0 {
		t.Fatalf("draft chat artifacts must stay out of the showcase: %+v", snap.Artifacts)
	}

	byAgent := map[string]StudioAgentActivity{}
	for _, ag := range snap.Agents {
		byAgent[ag.AgentID] = ag
	}
	if byAgent[a0.ID].State != "researching" || byAgent[a0.ID].Station != "research" {
		t.Fatalf("agent 0 state=%+v want researching/research", byAgent[a0.ID])
	}
	if byAgent[a1.ID].State != "reviewing" || byAgent[a1.ID].Station != "review" {
		t.Fatalf("agent 1 state=%+v want reviewing/review", byAgent[a1.ID])
	}
	if byAgent[a2.ID].State != "waiting_permission" || byAgent[a2.ID].Station != "gate" {
		t.Fatalf("agent 2 state=%+v want waiting_permission/gate", byAgent[a2.ID])
	}
}

func TestWorkspaceStudioSnapshotShowsCurrentAcceptedDeliveryVersion(t *testing.T) {
	for _, scenario := range []struct {
		name                 string
		deliveredVersion     int
		completionGeneration int
		wantAccepted         bool
	}{
		{"accepted version alongside a newer draft", 1, 2, true},
		{"delivery omitted the accepted version", 2, 2, false},
		{"completion belongs to a superseded evaluation", 1, 1, false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			s, db, cookie, csrf := pagingServer(t, workflow.DefaultLimits())
			rw := apiCall(s, "POST", "/api/v1/workspaces", WorkspaceInput{Name: "Deliveries"}, cookie, csrf, nil)
			if rw.Code != 200 {
				t.Fatalf("create workspace: %d %s", rw.Code, rw.Body.String())
			}
			var workspace domws.Workspace
			if err := json.Unmarshal(rw.Body.Bytes(), &workspace); err != nil {
				t.Fatal(err)
			}
			now := domid.Now()
			task := domtask.Task{
				ID: domid.NewID(), WorkspaceID: workspace.ID, ThreadID: domid.NewID(),
				CurrentRevision: 1, OwnerRevision: 1, Status: "completed",
				EvaluationGeneration: 2, UpdatedAt: now, CreatedAt: now,
			}
			thread := domconv.Thread{ID: task.ThreadID, WorkspaceID: workspace.ID, TaskID: task.ID, Title: "Audit", Revision: 1, UpdatedAt: now}
			revision := domtask.TaskRevision{TaskID: task.ID, Revision: 1, Digest: "inputs"}
			artifact := domconv.Artifact{
				ID: domid.NewID(), Version: 1, Revision: 1, ThreadID: thread.ID, RunID: domid.NewID(),
				Type: "report", Title: "Accepted report", Body: "accepted", CreatedAt: now,
			}
			draft := artifact
			draft.Version = 2
			draft.Title = "Edited report"
			deliveredRef := domconv.ArtifactRef{ID: artifact.ID, Version: scenario.deliveredVersion}
			run := domexec.Run{
				ID: artifact.RunID, WorkspaceID: workspace.ID, ThreadID: thread.ID,
				TaskID: task.ID, Status: "succeeded", CreatedAt: now,
				Delivery: &domconv.Delivery{ArtifactRefs: []domconv.ArtifactRef{deliveredRef}},
			}
			completion := domtask.CompletionRecord{
				ID: domid.NewID(), TaskID: task.ID, TaskRevision: 1, EvaluationGeneration: scenario.completionGeneration,
				InputSnapshotDigest: revision.Digest, Validity: "current",
				CandidateRefs: []string{"artifact:" + artifact.ID + "@v1"}, CreatedAt: now,
			}
			if err := db.Write(t.Context(), func(tx *store.Tx) error {
				if err := tx.SaveThread(thread); err != nil {
					return err
				}
				if err := tx.InsertTask(task); err != nil {
					return err
				}
				if err := tx.InsertTaskRevision(revision); err != nil {
					return err
				}
				if err := tx.InsertRun(run, "studio-delivery-key", "studio-delivery-hash"); err != nil {
					return err
				}
				if err := tx.SaveArtifact(artifact); err != nil {
					return err
				}
				if err := tx.SaveArtifact(draft); err != nil {
					return err
				}
				return tx.InsertCompletion(completion)
			}); err != nil {
				t.Fatal(err)
			}

			readShowcase := func() []StudioArtifact {
				t.Helper()
				rw := apiCall(s, "GET", "/api/v1/workspaces/"+workspace.ID+"/studio", nil, cookie, csrf, nil)
				if rw.Code != 200 {
					t.Fatalf("read showcase: %d %s", rw.Code, rw.Body.String())
				}
				var snapshot StudioSnapshot
				if err := json.Unmarshal(rw.Body.Bytes(), &snapshot); err != nil {
					t.Fatal(err)
				}
				return snapshot.Artifacts
			}
			got := readShowcase()
			if !scenario.wantAccepted {
				if len(got) != 0 {
					t.Fatalf("expected an empty showcase, got %+v", got)
				}
				return
			}
			if len(got) != 1 || got[0].ID != artifact.ID || got[0].Version != 1 || got[0].Title != artifact.Title {
				t.Fatalf("expected only the accepted version, got %+v", got)
			}
		})
	}
}

func TestStudioStationMapsQARoleToReview(t *testing.T) {
	for _, role := range []string{"qa", "QA", "黑盒验收"} {
		state, station := studioStationForStep(role, "running")
		if state != "reviewing" || station != "review" {
			t.Fatalf("studioStationForStep(%q, running) = (%q, %q), want (reviewing, review)", role, state, station)
		}
	}
}
