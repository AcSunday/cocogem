package tasksvc

import (
	"fmt"
	"github.com/AcSunday/cocogem/internal/app/permissionsvc"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"testing"
)

func TestDerivedBodyInheritsReadMessageAndArtifactExposure(t *testing.T) {
	for _, kind := range []string{"message", "artifact", "unknown"} {
		t.Run(kind, func(t *testing.T) {
			db, service, th := setup(t)
			sender := create(t, service, th)
			originalRun := domexec.Run{ID: "read-original-run-" + kind, WorkspaceID: th.WorkspaceID, ThreadID: th.ID, TaskID: sender.Task.ID, TaskRevision: 1, Status: "succeeded", CreatedAt: domid.Now()}
			originalSession := domexec.ExecutionSession{ID: "read-original-session-" + kind, TaskID: sender.Task.ID, MemberID: "owner", VisibilityEpoch: 1, Status: "fresh_only", ExposedRefs: []string{"source_id:read-private-" + kind + ":digest"}, CreatedAt: domid.Now(), UpdatedAt: domid.Now()}
			originalSession.ExposureDigest = permissionsvc.ExposureRefsDigest(originalSession.ExposedRefs)
			originalAttempt := domexec.Attempt{ID: "read-original-attempt-" + kind, RunID: originalRun.ID, StepID: "read-original-step-" + kind, Number: 1, Status: "succeeded", ExecutionSessionRef: originalSession.ID}
			message := domconv.Message{ID: "read-private-message-" + kind, ThreadID: th.ID, RunID: originalRun.ID, StepID: originalAttempt.StepID, AttemptID: originalAttempt.ID, AgentID: "owner", Role: "assistant", Content: "private result", Status: "completed", CreatedAt: domid.Now()}
			artifact := domconv.Artifact{ID: "read-private-artifact-" + kind, Version: 1, Revision: 1, ThreadID: th.ID, RunID: originalRun.ID, StepID: originalAttempt.StepID, Type: "note", Title: "apparently public", Body: "private result", Visibility: "project", SourceIDs: []string{}, Limitations: []string{}}
			currentRun := domexec.Run{ID: "read-current-run-" + kind, WorkspaceID: th.WorkspaceID, ThreadID: th.ID, TaskID: sender.Task.ID, TaskRevision: 1, Status: "succeeded", CreatedAt: domid.Now()}
			currentAttempt := domexec.Attempt{ID: "read-current-attempt-" + kind, RunID: currentRun.ID, StepID: "read-current-step-" + kind, Number: 1, Status: "succeeded", ExecutionSessionRef: "read-current-session-" + kind}
			if err := db.Write(t.Context(), func(tx *store.Tx) error {
				for _, run := range []domexec.Run{originalRun, currentRun} {
					if err := tx.InsertRun(run, run.ID, run.ID+"-digest"); err != nil {
						return err
					}
				}
				if err := tx.SaveSource(domconv.Source{ID: "read-private-" + kind, WorkspaceID: th.WorkspaceID, ThreadID: th.ID, RunID: originalRun.ID, Kind: "file", Content: "secret", Visibility: "private"}); err != nil {
					return err
				}
				if err := tx.SaveStep(domexec.Step{ID: originalAttempt.StepID, RunID: originalRun.ID, AgentID: "owner", Status: "succeeded"}); err != nil {
					return err
				}
				if err := tx.SaveSession(originalSession); err != nil {
					return err
				}
				if err := tx.SaveAttempt(originalAttempt); err != nil {
					return err
				}
				if err := tx.SaveMessage(message); err != nil {
					return err
				}
				if err := tx.SaveArtifact(artifact); err != nil {
					return err
				}
				return tx.SaveStep(domexec.Step{ID: currentAttempt.StepID, RunID: currentRun.ID, AgentID: "owner", Status: "succeeded"})
			}); err != nil {
				t.Fatal(err)
			}
			exposed := "unsupported-read-reference"
			if kind == "message" {
				if err := db.Read(t.Context(), func(tx *store.Tx) error {
					digest, _, _, err := tx.MessageDigest(message.ID)
					exposed = fmt.Sprintf("message:%s:%s", message.ID, digest)
					return err
				}); err != nil {
					t.Fatal(err)
				}
			} else if kind == "artifact" {
				exposed = fmt.Sprintf("artifact:%s@1:artifact-digest", artifact.ID)
			}
			currentSession := domexec.ExecutionSession{ID: currentAttempt.ExecutionSessionRef, TaskID: sender.Task.ID, MemberID: "owner", VisibilityEpoch: 1, Status: "fresh_only", ExposedRefs: []string{exposed}, CreatedAt: domid.Now(), UpdatedAt: domid.Now()}
			currentSession.ExposureDigest = permissionsvc.ExposureRefsDigest(currentSession.ExposedRefs)
			if err := db.Write(t.Context(), func(tx *store.Tx) error {
				if err := tx.SaveSession(currentSession); err != nil {
					return err
				}
				return tx.SaveAttempt(currentAttempt)
			}); err != nil {
				t.Fatal(err)
			}
			var visibility string
			if err := db.Read(t.Context(), func(tx *store.Tx) error {
				var inheritErr error
				visibility, _, inheritErr = permissionsvc.InheritAttemptDisclosure(tx, currentRun, currentAttempt.ID, []domconv.Source{{ID: "public-cite", Visibility: "project"}})
				return inheritErr
			}); err != nil {
				t.Fatal(err)
			}
			if visibility != "private" {
				t.Fatalf("%s exposure was laundered into visibility %q", kind, visibility)
			}
		})
	}
}
