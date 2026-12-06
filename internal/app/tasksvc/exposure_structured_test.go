package tasksvc

import (
	"encoding/json"
	"fmt"
	"github.com/AcSunday/cocogem/internal/app/permissionsvc"
	"testing"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

func TestDerivedBodyInheritsStructuredRecordExposure(t *testing.T) {
	const kind = "dataset"
	db, service, th := setup(t)
	sender := create(t, service, th)
	ref := fmt.Sprintf("%s:private-%s@1", kind, kind)
	record := domtask.DatasetManifest{ID: "private-dataset", WorkspaceID: th.WorkspaceID, TaskID: sender.Task.ID, Revision: 1, SourceRefs: []string{}, Visibility: "private"}
	encoded, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	item := domtask.ContextItem{Ref: ref, Kind: kind, Digest: domid.ContentDigest(encoded), Visibility: "private", Mode: "inline", Required: true, Reason: "exact structured read", Content: string(encoded)}
	manifest := domtask.ContextManifest{ID: "structured-manifest-" + kind, TaskID: sender.Task.ID, TaskRevision: 1, Items: []domtask.ContextItem{item}}
	run := domexec.Run{ID: "structured-run-" + kind, WorkspaceID: th.WorkspaceID, ThreadID: th.ID, TaskID: sender.Task.ID, TaskRevision: 1, ContextRef: manifest.ID, Status: "succeeded", CreatedAt: domid.Now()}
	step := domexec.Step{ID: "structured-step-" + kind, RunID: run.ID, AgentID: "owner", Status: "succeeded"}
	session := domexec.ExecutionSession{ID: "structured-session-" + kind, TaskID: sender.Task.ID, MemberID: "owner", VisibilityEpoch: 1, Status: "fresh_only", ExposedRefs: []string{item.Ref + ":" + item.Digest}, CreatedAt: domid.Now(), UpdatedAt: domid.Now()}
	session.ExposureDigest = permissionsvc.ExposureRefsDigest(session.ExposedRefs)
	attempt := domexec.Attempt{ID: "structured-attempt-" + kind, RunID: run.ID, StepID: step.ID, Number: 1, Status: "succeeded", ExecutionSessionRef: session.ID}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.InsertRun(run, "structured-run-key-"+kind, "structured-run-digest-"+kind); err != nil {
			return err
		}
		if err := tx.SaveStep(step); err != nil {
			return err
		}
		if err := tx.SaveContextManifest(manifest); err != nil {
			return err
		}
		if err := tx.SaveSession(session); err != nil {
			return err
		}
		if err := tx.SaveAttempt(attempt); err != nil {
			return err
		}
		return tx.SaveDataset(record)
	}); err != nil {
		t.Fatal(err)
	}
	var visibility string
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		visibility, _, err = permissionsvc.InheritAttemptDisclosure(tx, run, attempt.ID, []domconv.Source{{ID: "public-cite", Visibility: "project"}})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if visibility != "private" {
		t.Fatalf("%s exposure was laundered into visibility %q", kind, visibility)
	}
}
