package httpapi

import (
	"context"
	"encoding/json"
	"github.com/AcSunday/cocogem/internal/app/engine"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"

	"testing"
)

func TestThreadMessagesKeepAttemptModelAndBackfillLegacyRequestedModel(t *testing.T) {
	server, db, cookie, _ := pagingServer(t, engine.DefaultLimits())
	ws := domws.Workspace{ID: domid.NewID(), Name: "models", Revision: 1}
	thread := domconv.Thread{ID: domid.NewID(), WorkspaceID: ws.ID, Title: "models", Revision: 1, UpdatedAt: domid.Now()}
	member := domws.Agent{ID: domid.NewID(), WorkspaceID: ws.ID, DisplayName: "研究成员", Handle: "researcher", Model: "historical-model", Revision: 1}
	run := domexec.Run{ID: domid.NewID(), WorkspaceID: ws.ID, ThreadID: thread.ID, Status: "succeeded", CreatedAt: domid.Now(), Agents: []domws.Agent{member}}
	if err := db.Write(context.Background(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		if err := tx.SaveThread(thread); err != nil {
			return err
		}
		return tx.InsertRun(run, domid.NewID(), "hash")
	}); err != nil {
		t.Fatal(err)
	}
	stepID := domid.NewID()
	save := func(message domconv.Message) {
		message.ID, message.ThreadID, message.RunID, message.StepID = domid.NewID(), thread.ID, run.ID, stepID
		message.Status, message.CreatedAt = "completed", domid.Now()
		if err := db.Write(context.Background(), func(tx *store.Tx) error { return tx.SaveMessage(message) }); err != nil {
			t.Fatal(err)
		}
	}
	attemptID := domid.NewID()
	save(domconv.Message{AttemptID: attemptID, AgentID: member.ID, AgentName: member.DisplayName, Role: "assistant", Model: "requested", ResolvedModel: "resolved", Content: "snapshot"})
	save(domconv.Message{AgentID: member.ID, AgentName: member.DisplayName, Role: "assistant", Content: "legacy-first-attempt"})
	save(domconv.Message{AgentID: member.ID, AgentName: member.DisplayName, Role: "assistant", Content: "legacy-retry"})
	save(domconv.Message{AgentID: member.ID, AgentName: member.DisplayName, Role: "user", Content: "user-question"})
	save(domconv.Message{AgentID: domid.NewID(), AgentName: "unknown", Role: "assistant", Content: "unknown-member"})

	rw := authCall(server, "GET", "/api/v1/threads/"+thread.ID, nil, cookie, "")
	if rw.Code != 200 {
		t.Fatalf("thread = %d %s", rw.Code, rw.Body.String())
	}
	validateResponse(t, "/api/v1/threads/{id}", "get", 200, rw.Body.Bytes())
	var view ThreadView
	if err := json.Unmarshal(rw.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	byContent := map[string]domconv.Message{}
	for _, message := range view.Messages.Items {
		byContent[message.Content] = message
	}
	snapshot := byContent["snapshot"]
	if snapshot.AttemptID != attemptID || snapshot.Model != "requested" || snapshot.ResolvedModel != "resolved" {
		t.Fatalf("attempt model snapshot was not returned: %+v", snapshot)
	}
	for _, content := range []string{"legacy-first-attempt", "legacy-retry"} {
		legacy := byContent[content]
		if legacy.Model != "historical-model" || legacy.ResolvedModel != "" || legacy.AttemptID != "" {
			t.Fatalf("legacy %s guessed a model instead of the run's requested one: %+v", content, legacy)
		}
	}
	if question := byContent["user-question"]; question.Model != "" || question.ResolvedModel != "" {
		t.Fatalf("user message carries a model: %+v", question)
	}
	if unknown := byContent["unknown-member"]; unknown.Model != "" || unknown.ResolvedModel != "" {
		t.Fatalf("message outside the run roster was assigned a model: %+v", unknown)
	}
}
