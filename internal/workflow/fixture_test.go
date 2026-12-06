package workflow

import (
	"context"
	"fmt"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/testutil"
	"path/filepath"
	"testing"

	// seedMethodFixture builds one running coordinator root step over a three-member
	// roster. It is the shared fixture for the dynamic-kernel behaviours that used to
	// be exercised through the retired preset method selection.
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
)

func seedMethodFixture(t *testing.T, toolsFor func(i int) []string) (*Engine, *store.Store, domexec.Run, []domws.Agent, domexec.Step) {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	ws := domws.Workspace{ID: domid.NewID(), Name: "method", Revision: 1}
	agents := []domws.Agent{}
	for i, name := range []string{"协调者", "执行者", "复核员"} {
		_ = toolsFor
		agents = append(agents, domws.Agent{ID: domid.NewID(), WorkspaceID: ws.ID, DisplayName: name, Handle: fmt.Sprintf("member-%d", i), Model: "test", Revision: 1})
	}
	th := domconv.Thread{ID: domid.NewID(), WorkspaceID: ws.ID, AgentIDs: []string{agents[0].ID, agents[1].ID, agents[2].ID}, CoordinatorID: agents[0].ID, Revision: 1, UpdatedAt: domid.Now()}
	run := domexec.Run{ID: domid.NewID(), WorkspaceID: ws.ID, Workspace: ws, ThreadID: th.ID, Status: "running", CreatedAt: domid.Now(), Agents: agents, CoordinatorID: agents[0].ID, Delivery: &domconv.Delivery{MessageIDs: []string{}, ArtifactRefs: []domconv.ArtifactRef{}}, Input: domexec.RunInput{Message: "请分析这个问题并给出结论", Targets: []string{agents[0].ID}, ResearchScope: "given_sources"}, Routing: domexec.Routing{Decision: "discuss", Targets: []string{agents[0].ID}, Explanation: "没有明确收件人，交给会话协调者"}}
	root := domexec.Step{ID: domid.NewID(), RunID: run.ID, AgentID: agents[0].ID, AgentName: agents[0].DisplayName, Role: "responder", Instruction: "Answer the task", Status: "running"}
	if err := s.Write(context.Background(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		for _, a := range agents {
			if err := tx.SaveAgent(a); err != nil {
				return err
			}
		}
		if err := tx.SaveThread(th); err != nil {
			return err
		}
		if err := tx.InsertRun(run, domid.NewID(), "hash"); err != nil {
			return err
		}
		return tx.SaveStep(root)
	}); err != nil {
		t.Fatal(err)
	}
	e := &Engine{Store: s, AllowedModels: []string{"test"}, Web: testutil.Web{}}
	return e, s, run, agents, root
}
