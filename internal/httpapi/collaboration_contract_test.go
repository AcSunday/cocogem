package httpapi

import (
	"path/filepath"
	"testing"

	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"

	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func contractFixture(t *testing.T) (*deliveryAPI, *store.Store, *tasksvc.Service, tasksvc.TaskView) {
	t.Helper()
	root := t.TempDir()
	db, err := store.Open(filepath.Join(root, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(domws.Workspace{ID: "project", Name: "项目", Revision: 1}); err != nil {
			return err
		}
		return tx.SaveThread(domconv.Thread{ID: "thread", WorkspaceID: "project", Revision: 1, UpdatedAt: domid.Now(), CoordinatorID: "owner"})
	}); err != nil {
		t.Fatal(err)
	}
	api := newDeliveryAPI(t, root, db, nil)
	var created tasksvc.TaskView
	api.call("POST", "/api/v1/workspaces/project/tasks", tasksvc.CreateTaskInput{
		ThreadID: "thread", OwnerMemberID: "owner", Goal: "持久目标", AllowedActions: []string{"read", "collaborate"},
		SourceMessageID: "message", AcceptedBy: "user",
	}, nil, 200, &created)
	return api, db, tasksvc.New(db, nil), created
}

func TestQuestionAnswerHTTPIdempotencyAndStalePersistence(t *testing.T) {
	api, db, service, created := contractFixture(t)
	question, err := service.AskQuestion(t.Context(), created.Task.ID, "branch", "选择哪个版本？", []string{"一", "二"}, "一")
	if err != nil {
		t.Fatal(err)
	}
	input := QuestionAnswerInput{Answer: "二", AnswerRef: "answer-request-1"}
	var answered, replay domtask.Question
	headers := map[string]string{"If-Match": "1"}
	path := "/api/v1/tasks/" + created.Task.ID + "/questions/" + question.ID + "/answers"
	api.call("POST", path, input, headers, 200, &answered)
	api.call("POST", path, input, headers, 200, &replay)
	if answered.Status != "resolved" || replay.ID != answered.ID || replay.AnswerRef != input.AnswerRef {
		t.Fatalf("question answer replay = %+v / %+v", answered, replay)
	}
	conflict := QuestionAnswerInput{Answer: "另一答案", AnswerRef: input.AnswerRef}
	api.call("POST", path, conflict, headers, 409, nil)
	var listed QuestionList
	api.call("GET", "/api/v1/tasks/"+created.Task.ID+"/questions", nil, nil, 200, &listed)
	if len(listed.Items) != 1 || listed.Items[0].Status != "resolved" {
		t.Fatalf("question query = %+v", listed.Items)
	}

	stale, err := service.AskQuestion(t.Context(), created.Task.ID, "branch", "旧版本问题", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	created, err = service.ReviseTask(t.Context(), created.Task.ID, created.Task.CurrentRevision, tasksvc.ReviseTaskInput{
		Goal: "新目标", Acceptance: created.Revision.Acceptance, AllowedActions: created.Revision.AllowedActions,
		SourceMessageID: "revision-source", AcceptedBy: "user",
	})
	if err != nil {
		t.Fatal(err)
	}
	api.call("POST", "/api/v1/tasks/"+created.Task.ID+"/questions/"+stale.ID+"/answers", QuestionAnswerInput{
		Answer: "迟到回答", AnswerRef: "late-answer",
	}, headers, 409, nil)
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		persisted, err := tx.Question(stale.ID)
		if err != nil || persisted.Status != "superseded" || persisted.Answer != "" {
			t.Fatalf("stale answer rolled back = %+v, %v", persisted, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
