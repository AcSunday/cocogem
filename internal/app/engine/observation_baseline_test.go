//go:build integration

package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/AcSunday/cocogem/internal/adapter/contract"
	"github.com/AcSunday/cocogem/internal/app/admission"
	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	"github.com/AcSunday/cocogem/internal/domain/execution"
	"github.com/AcSunday/cocogem/internal/domain/id"
	"github.com/AcSunday/cocogem/internal/domain/task"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func observationRequest(req contract.Request) map[string]any {
	value := reflect.ValueOf(req)
	fields := make(map[string]any, value.NumField())
	for i := range value.NumField() {
		field := value.Field(i)
		name := value.Type().Field(i).Name
		if field.Kind() == reflect.Func {
			fields[name] = !field.IsNil()
		} else {
			fields[name] = field.Interface()
		}
	}
	return fields
}

var observationUUID = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}`)
var observationClock = regexp.MustCompile(`[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9:.]+Z`)
var observationSection = regexp.MustCompile(`\[(?:task|work) [^\n]+ digest=([0-9a-f]{64})\]\n([^\n]+)`)

func observationDigest(t *testing.T, data any, dynamic ...string) string {
	t.Helper()
	encoded, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]string{}
	stable := observationUUID.ReplaceAllStringFunc(string(encoded), func(v string) string {
		if names[v] == "" {
			names[v] = fmt.Sprintf("id-%d", len(names))
		}
		return names[v]
	})
	stable = observationClock.ReplaceAllString(stable, "<clock>")
	for i, digest := range dynamic {
		if len(digest) != 64 || !strings.Contains(stable, digest) {
			t.Fatalf("missing dynamic digest %d", i)
		}
		stable = strings.ReplaceAll(stable, digest, fmt.Sprintf("digest-%d", i))
	}
	return id.ContentDigestString(stable)
}

func TestObservationBaseline(t *testing.T) {
	ctx := t.Context()
	db, _, _, admit, eng, ws, thread, agent := newGlobalSkillsFixture(t, "")
	eng.active = make(map[string]context.CancelFunc)
	opts := admission.SubmitOptions{ModelAvailable: true, AllowedModels: []string{"default"}}
	var requests []map[string]any
	var sections []string
	eng.Runners[""] = nativeRunnerFunc(func(_ context.Context, req contract.Request, _ contract.Execute, observe contract.Observe) error {
		for _, message := range req.Messages {
			for _, block := range message.Content {
				for _, section := range observationSection.FindAllStringSubmatch(block.Text, -1) {
					if id.ContentDigestString(section[2]) != section[1] {
						return fmt.Errorf("task context does not match its advertised digest")
					}
					sections = append(sections, section[1])
				}
			}
		}
		requests = append(requests, observationRequest(req))
		return observe("text", map[string]any{"text": "42"})
	})
	runOnce := func(run execution.Run) execution.Run {
		t.Helper()
		before := len(requests)
		eng.executeRun(ctx, run)
		if err := db.Read(ctx, func(tx *store.Tx) error {
			var err error
			run, err = tx.Run(run.ID)
			if err != nil {
				return err
			}
			attempts, err := tx.Attempts(run.ID)
			if err != nil {
				return err
			}
			if len(attempts) != 1 || attempts[0].Status != "succeeded" || attempts[0].UsageKnown || attempts[0].CostKnown {
				return fmt.Errorf("expected one successful attempt with unknown usage and cost")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if len(requests) != before+1 || run.Status != "succeeded" || run.Delivery == nil || len(run.Delivery.MessageIDs) != 1 {
			t.Fatalf("dispatches=%d, status=%s, want one dispatch and one delivery", len(requests)-before, run.Status)
		}
		return run
	}
	chat, err := admit.SubmitThreadRun(ctx, thread.ID, "observation-plain-chat", execution.RunInput{Message: "What is 17 + 25?"}, opts)
	if err != nil {
		t.Fatal(err)
	}
	chat = runOnce(chat)
	if chat.TaskID != "" {
		t.Fatal("simple question opened a task")
	}

	view, err := eng.Tasks.CreateTask(ctx, tasksvc.CreateTaskInput{
		WorkspaceID: ws.ID, OwnerMemberID: agent.ID, AcceptedBy: "user", Goal: "Calculate 17 + 25 and reply with the number.",
	})
	if err != nil {
		t.Fatal(err)
	}
	queued, err := admit.StartTaskRun(ctx, view.Task.ID, opts)
	if err != nil {
		t.Fatal(err)
	}
	again, err := admit.StartTaskRun(ctx, view.Task.ID, opts)
	if err != nil || again.ID != queued.ID {
		t.Fatalf("task launch did not deduplicate: %v", err)
	}
	done := runOnce(queued)
	current, err := eng.Tasks.Task(ctx, view.Task.ID)
	if err != nil || current.Task.Status == "completed" {
		t.Fatalf("task must await acceptance: %v", err)
	}
	refs := []string{"message:" + done.Delivery.MessageIDs[0]}
	approval := tasksvc.RecordCompletionInput{
		InputSnapshotDigest: current.Revision.Digest, EvaluationGeneration: current.Task.EvaluationGeneration,
		EvidenceProducer: "human_confirmed", JudgeMemberID: "fixture", CandidateRefs: refs,
		Results: []task.CriterionResult{{CriterionID: current.Revision.Acceptance[0].CriterionID, Result: "passed", Evidence: refs}},
	}
	other := approval
	other.CandidateRefs = []string{"message:" + chat.Delivery.MessageIDs[0]}
	if _, err := eng.Tasks.RecordCompletion(ctx, done.TaskID, other); !tasksvc.IsCode(err, "invalid_request") {
		t.Fatalf("unrelated reply must be rejected: %v", err)
	}
	accepted, err := eng.Tasks.RecordCompletion(ctx, done.TaskID, approval)
	if err != nil || !accepted.Accepted(current.Task, current.Revision) {
		t.Fatalf("exact delivery must be accepted: %v", err)
	}
	next, err := admit.SubmitThreadRun(ctx, done.ThreadID, "observation-reopen-task", execution.RunInput{Message: "Double-check the result."}, opts)
	if err != nil || next.TaskID != done.TaskID || next.TaskRevision != done.TaskRevision+1 || next.BudgetAccountID != done.BudgetAccountID {
		t.Fatalf("reopen must advance the same task and preserve its budget: %v", err)
	}
	if _, err := eng.Tasks.RecordCompletion(ctx, next.TaskID, approval); !tasksvc.IsCode(err, "evidence_stale") {
		t.Fatalf("prior approval must be stale: %v", err)
	}
	runOnce(next)
	reopened, err := eng.Tasks.Task(ctx, next.TaskID)
	if err != nil || len(sections) != 4 {
		t.Fatalf("expected task and work sections for both revisions: %v", err)
	}
	dynamic := append(sections, current.Revision.Digest, accepted.SubjectDigest, reopened.Revision.Digest)
	check := func(name, want, got string) {
		t.Helper()
		if got != want {
			t.Errorf("%s differs from 568292f: got %s, want %s", name, got, want)
		}
	}
	check("requests", "2e9c533f3338a7c81e36263be0d9545bd684011343437e395e03b05ec4457cf2",
		observationDigest(t, requests, dynamic...))
	check("policy", "1049a17dabb85bd0edc28718e63a5ce59aa251c3b21f3978be8681b140e42c59",
		observationDigest(t, []any{chat.Routing, chat.ExecutionPolicy, chat.CollaborationPolicy, done.Routing,
			done.ExecutionPolicy, current.Budget.Policy, eng.RuntimePolicySnapshot()}))
	check("skills", "f1c086ad09585a47500777b7c9271bc2222aad6163c8c446c7f6fb14ec57b63e",
		observationDigest(t, []any{chat.SkillSnapshot, done.SkillSnapshot, next.SkillSnapshot, done.SkillVersions}))
}

func TestObservationRequestTracksDispatchOptions(t *testing.T) {
	req := contract.Request{Model: "fixture", StepTail: "instruction"}
	original := observationDigest(t, observationRequest(req))
	for _, tc := range []struct {
		name   string
		change func(*contract.Request)
	}{
		{"step instruction", func(r *contract.Request) { r.StepTail = "changed" }},
		{"native tools", func(r *contract.Request) { r.NativeTools = []string{"write"} }},
		{"tool schema", func(r *contract.Request) { r.Tools = []contract.Tool{{Name: "extra"}} }},
		{"read only", func(r *contract.Request) { r.ReadOnly = true }},
		{"session", func(r *contract.Request) { r.SessionMode = "resume" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := req
			tc.change(&changed)
			if observationDigest(t, observationRequest(changed)) == original {
				t.Fatal("behavior change passed unnoticed")
			}
		})
	}
}
