package httpapi

import (
	"context"
	"encoding/json"
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/app/engine"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/testutil"

	"net/http"
	"testing"
)

func seedRetrySource(t *testing.T, db *store.Store, status string) (domconv.Thread, domexec.Run) {
	t.Helper()
	ws := domws.Workspace{ID: domid.NewID(), Name: "retry", Revision: 1}
	thread := domconv.Thread{ID: domid.NewID(), WorkspaceID: ws.ID, Title: "retry", Revision: 1, UpdatedAt: domid.Now()}
	agent := domws.Agent{ID: domid.NewID(), WorkspaceID: ws.ID, DisplayName: "重试成员", Handle: "retry-member", Model: "test", Revision: 1}
	thread.AgentIDs, thread.CoordinatorID = []string{agent.ID}, agent.ID
	run := domexec.Run{ID: domid.NewID(), WorkspaceID: ws.ID, Workspace: ws, ThreadID: thread.ID, Status: status, CreatedAt: domid.Now(), FinishedAt: domid.Now(), Agents: []domws.Agent{agent}, CoordinatorID: agent.ID, Input: domexec.RunInput{Message: "需要重试的任务", Targets: []string{agent.ID}, ResearchScope: "given_sources"}, Delivery: &domconv.Delivery{MessageIDs: []string{}, ArtifactRefs: []domconv.ArtifactRef{}}}
	if status == "failed" {
		run.Error = "protocol failure"
	}
	steps, err := engine.Plan(run.ID, run.Input, run.Agents)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Write(context.Background(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		if err := tx.SaveAgent(agent); err != nil {
			return err
		}
		if err := tx.SaveThread(thread); err != nil {
			return err
		}
		if err := tx.InsertRun(run, domid.NewID(), "retry-"+run.ID); err != nil {
			return err
		}
		for _, step := range steps {
			if err := tx.SaveStep(step); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return thread, run
}

func TestRetryEndpointQueuesLinkedRunAndIsIdempotent(t *testing.T) {
	server, db, cookie, csrf := pagingServer(t, engine.DefaultLimits())
	server.engine.Runners = map[string]contract.Runner{"": testutil.Loop{Model: testutil.Model{}}}
	server.engine.AllowedModels = []string{"test"}
	thread, source := seedRetrySource(t, db, "failed")
	var stepID string
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		steps, err := tx.Steps(source.ID)
		if err != nil {
			return err
		}
		step := steps[0]
		step.Status, step.Error = "failed", "protocol failure"
		stepID = step.ID
		return tx.SaveStep(step)
	}); err != nil {
		t.Fatal(err)
	}
	headers := map[string]string{"Idempotency-Key": "retry-run-step-key-0001"}
	response := apiCall(server, http.MethodPost, "/api/v1/runs/"+source.ID+"/retry", RetryInput{StepID: stepID}, cookie, csrf, headers)
	if response.Code != http.StatusAccepted {
		t.Fatalf("retry status=%d body=%s", response.Code, response.Body.String())
	}
	var retried domexec.Run
	if err := json.Unmarshal(response.Body.Bytes(), &retried); err != nil {
		t.Fatal(err)
	}
	if retried.ID == source.ID || retried.Status != "queued" || retried.ThreadID != thread.ID || retried.Input.RetryOfRunID != source.ID || retried.RetryOfStepID != stepID {
		t.Fatalf("retry response did not link the source: %+v", retried)
	}
	again := apiCall(server, http.MethodPost, "/api/v1/runs/"+source.ID+"/retry", RetryInput{StepID: stepID}, cookie, csrf, headers)
	if again.Code != http.StatusAccepted {
		t.Fatalf("repeated retry status=%d body=%s", again.Code, again.Body.String())
	}
	var duplicate domexec.Run
	if err := json.Unmarshal(again.Body.Bytes(), &duplicate); err != nil {
		t.Fatal(err)
	}
	if duplicate.ID != retried.ID {
		t.Fatalf("repeated retry queued another run: %s != %s", duplicate.ID, retried.ID)
	}
	if err := db.Read(context.Background(), func(tx *store.Tx) error {
		active, err := tx.Active()
		if err != nil {
			return err
		}
		if len(active) != 1 || active[0].ID != retried.ID {
			t.Fatalf("active runs after repeated retry: %+v", active)
		}
		messages, err := tx.Messages(thread.ID)
		if err != nil {
			return err
		}
		if len(messages) != 0 {
			t.Fatalf("retry duplicated a user message: %+v", messages)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestRetryEndpointRejectsSuccessfulRun(t *testing.T) {
	server, db, cookie, csrf := pagingServer(t, engine.DefaultLimits())
	server.engine.Runners = map[string]contract.Runner{"": testutil.Loop{Model: testutil.Model{}}}
	_, source := seedRetrySource(t, db, "succeeded")
	var stepID string
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		steps, err := tx.Steps(source.ID)
		if err != nil {
			return err
		}
		stepID = steps[0].ID
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	headers := map[string]string{"Idempotency-Key": "retry-succeeded-key-0001"}
	response := apiCall(server, http.MethodPost, "/api/v1/runs/"+source.ID+"/retry", RetryInput{StepID: stepID}, cookie, csrf, headers)
	if response.Code != http.StatusConflict {
		t.Fatalf("successful retry status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestRetryEndpointAcceptsExactFailedStepAndRequiresStableKey(t *testing.T) {
	server, db, cookie, csrf := pagingServer(t, engine.DefaultLimits())
	server.engine.Runners = map[string]contract.Runner{"": testutil.Loop{Model: testutil.Model{}}}
	server.engine.AllowedModels = []string{"test"}
	_, source := seedRetrySource(t, db, "failed")
	var failed domexec.Step
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		steps, err := tx.Steps(source.ID)
		if err != nil {
			return err
		}
		failed = steps[0]
		failed.Status, failed.Error = "failed", "unknown: native CLI did not confirm success (result=result_error, category=execution)"
		return tx.SaveStep(failed)
	}); err != nil {
		t.Fatal(err)
	}
	input := RetryInput{StepID: failed.ID}
	path := "/api/v1/runs/" + source.ID + "/retry"
	if got := apiCall(server, http.MethodPost, path, input, cookie, csrf, nil); got.Code != 400 {
		t.Fatalf("missing key accepted: %d %s", got.Code, got.Body.String())
	}
	headers := map[string]string{"Idempotency-Key": "exact-member-retry-key-0001"}
	response := apiCall(server, http.MethodPost, path, input, cookie, csrf, headers)
	if response.Code != 202 {
		t.Fatalf("retry failed: %d %s", response.Code, response.Body.String())
	}
	validateResponse(t, "/api/v1/runs/{id}/retry", "post", 202, response.Body.Bytes())
	var retry domexec.Run
	if err := json.Unmarshal(response.Body.Bytes(), &retry); err != nil {
		t.Fatal(err)
	}
	if retry.RetryOfStepID != failed.ID {
		t.Fatalf("retry ignored step: %+v", retry)
	}
	if got := apiCall(server, http.MethodPost, path, input, cookie, csrf, headers); got.Code != 202 {
		t.Fatalf("retry replay failed: %s", got.Body.String())
	}
	if got := apiCall(server, http.MethodPost, path, RetryInput{StepID: domid.NewID()}, cookie, csrf, headers); got.Code != 409 {
		t.Fatal("reused a retry key for another step")
	}
}

func TestRetryEndpointRequiresStepIDAndAllowsSkippedRootStep(t *testing.T) {
	server, db, cookie, csrf := pagingServer(t, engine.DefaultLimits())
	server.engine.Runners = map[string]contract.Runner{"": testutil.Loop{Model: testutil.Model{}}}
	server.engine.AllowedModels = []string{"test"}
	_, source := seedRetrySource(t, db, "canceled")
	var skipped domexec.Step
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		steps, err := tx.Steps(source.ID)
		if err != nil {
			return err
		}
		skipped = steps[0]
		skipped.Status = "skipped"
		return tx.SaveStep(skipped)
	}); err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/runs/" + source.ID + "/retry"
	headers := map[string]string{"Idempotency-Key": "retry-skipped-root-step-0001"}
	if got := apiCall(server, http.MethodPost, path, map[string]any{}, cookie, csrf, headers); got.Code != http.StatusBadRequest {
		t.Fatalf("empty step_id status=%d body=%s", got.Code, got.Body.String())
	}
	response := apiCall(server, http.MethodPost, path, RetryInput{StepID: skipped.ID}, cookie, csrf, headers)
	if response.Code != http.StatusAccepted {
		t.Fatalf("skipped root retry status=%d body=%s", response.Code, response.Body.String())
	}
	var retried domexec.Run
	if err := json.Unmarshal(response.Body.Bytes(), &retried); err != nil {
		t.Fatal(err)
	}
	if retried.RetryOfStepID != skipped.ID {
		t.Fatalf("retried.RetryOfStepID = %q, want %q", retried.RetryOfStepID, skipped.ID)
	}
}
