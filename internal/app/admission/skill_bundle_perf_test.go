package admission

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/AcSunday/cocogem/internal/app/permissionsvc"
	"github.com/AcSunday/cocogem/internal/app/tasksvc"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
	"github.com/AcSunday/cocogem/internal/skill"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	builtinassets "github.com/AcSunday/cocogem/skills"
)

func TestAdmissionStartTaskRunBaseline100(t *testing.T) {
	projRoot, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	projSkillDir := filepath.Join(projRoot, ".agents", "skills", "proj-bench")
	if err := os.MkdirAll(projSkillDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projSkillDir, "SKILL.md"), []byte("---\nname: proj-bench\ndescription: Bench project skill.\n---\nFollow bench rules.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	reg, err := skill.New(builtinassets.BuiltinFS)
	if err != nil {
		t.Fatal(err)
	}
	perms := permissionsvc.New(db)
	perms.Skills = reg
	tasks := tasksvc.New(db, perms)
	admit := New(db, perms, tasks, reg)

	ws := domws.Workspace{ID: domid.NewID(), Name: "bench", Root: projRoot, Revision: 1, CreatedAt: domid.Now()}
	agent := domws.Agent{ID: domid.NewID(), DisplayName: "Dev", Handle: "dev", Aliases: []string{}, Model: "default", Revision: 1}
	if err := db.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		if err := tx.SaveAgent(agent); err != nil {
			return err
		}
		return tx.SaveMember(domws.WorkspaceMember{WorkspaceID: ws.ID, AgentID: agent.ID, Enabled: true, Revision: 1})
	}); err != nil {
		t.Fatal(err)
	}

	const rounds = 100
	durations := make([]time.Duration, 0, rounds)
	var firstBlobCount int
	for i := range rounds {
		view, err := tasks.CreateUserTask(t.Context(), tasksvc.CreateTaskInput{
			WorkspaceID:     ws.ID,
			OwnerMemberID:   agent.ID,
			Goal:            fmt.Sprintf("bench task %03d", i),
			SourceMessageID: fmt.Sprintf("msg-%03d", i),
			AcceptedBy:      "user",
		})
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		if _, err := admit.StartTaskRun(t.Context(), view.Task.ID, SubmitOptions{
			ModelAvailable: true,
			AllowedModels:  []string{"default"},
		}); err != nil {
			t.Fatal(err)
		}
		durations = append(durations, time.Since(start))
		if i == 0 {
			if err := db.Read(t.Context(), func(tx *store.Tx) error {
				var err error
				firstBlobCount, err = tx.SkillBlobCount()
				return err
			}); err != nil {
				t.Fatal(err)
			}
		}
	}
	slices.Sort(durations)
	p50 := durations[len(durations)/2]
	p95 := durations[(len(durations)*95)/100]
	var blobCount int
	if err := db.Read(t.Context(), func(tx *store.Tx) error {
		var err error
		blobCount, err = tx.SkillBlobCount()
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if firstBlobCount == 0 || blobCount != firstBlobCount {
		t.Fatalf("expected constant deduplicated skill_blobs count across %d admissions: first=%d final=%d", rounds, firstBlobCount, blobCount)
	}
	const baselineP95 = 4680500 * time.Nanosecond
	deltaP95 := p95 - baselineP95
	t.Logf("admission.StartTaskRun (n=%d): p50=%s p95=%s max=%s delta_p95=%s skill_blobs=%d (first=%d)", rounds, p50, p95, durations[len(durations)-1], deltaP95, blobCount, firstBlobCount)
}
