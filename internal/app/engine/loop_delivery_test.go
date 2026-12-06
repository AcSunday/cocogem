package engine

import (
	"context"
	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
	"github.com/AcSunday/cocogem/internal/testutil"
	"path/filepath"
	"testing"

	// TestDeliveredChainPublishesOnlyTheTerminalArtifact is the delivery-contract
	// regression for the dynamic kernel: an addressed member's reply is delivered,
	// and no report template is required for success.
	"github.com/AcSunday/cocogem/internal/adapter/contract"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
)

func TestDeliveredChainPublishesOnlyTheTerminalArtifact(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ws := domws.Workspace{ID: domid.NewID(), Name: "delivery", Root: root, Revision: 1}
	agents := []domws.Agent{}
	for i, name := range []string{"甲", "乙", "丙"} {
		agents = append(agents, domws.Agent{ID: domid.NewID(), WorkspaceID: ws.ID, DisplayName: name, Handle: "member-" + string(rune('a'+i)), Model: "test", Revision: 1})
	}
	thread := domconv.Thread{ID: domid.NewID(), WorkspaceID: ws.ID, AgentIDs: []string{agents[0].ID, agents[1].ID, agents[2].ID}, CoordinatorID: agents[2].ID, Revision: 1, UpdatedAt: domid.Now()}
	input := domexec.RunInput{Message: "Review the synthetic file", Targets: []string{agents[0].ID}, ResearchScope: "given_sources"}
	run := domexec.Run{ID: domid.NewID(), WorkspaceID: ws.ID, ThreadID: thread.ID, Workspace: ws, Agents: agents, CoordinatorID: agents[2].ID, Input: input, Status: "queued", CreatedAt: domid.Now(), Delivery: &domconv.Delivery{MessageIDs: []string{}, ArtifactRefs: []domconv.ArtifactRef{}}}
	steps, err := Plan(run.ID, input, agents)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Write(t.Context(), func(tx *store.Tx) error {
		if err := tx.SaveWorkspace(ws); err != nil {
			return err
		}
		for _, a := range agents {
			if err := tx.SaveAgent(a); err != nil {
				return err
			}
		}
		if err := tx.SaveThread(thread); err != nil {
			return err
		}
		if err := tx.InsertRun(run, domid.NewID(), run.ID); err != nil {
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
	e := Engine{Store: s, Runners: map[string]contract.Runner{"": testutil.Loop{Model: testutil.Model{}}}, Web: testutil.Web{}, AllowedModels: []string{"test"}, AllowedRoots: []string{root}}
	ctx, cancel := context.WithCancel(t.Context())
	if err := e.Start(ctx); err != nil {
		cancel()
		t.Fatal(err)
	}
	defer func() { cancel(); e.Wait() }()
	got := awaitRun(t, s, run.ID)
	if got.Status != "succeeded" {
		t.Fatalf("run failed: %s", got.Error)
	}
	var storedSteps []domexec.Step
	if err := s.Read(ctx, func(tx *store.Tx) error {
		var readErr error
		storedSteps, readErr = tx.Steps(run.ID)
		return readErr
	}); err != nil {
		t.Fatal(err)
	}
	if len(storedSteps) != len(steps) || storedSteps[0].Role != "responder" {
		t.Fatalf("unexpected plan: %+v", storedSteps)
	}
	if got.Delivery == nil || len(got.Delivery.MessageIDs) != 1 {
		t.Fatalf("delivery must be the addressed member's reply: %+v", got.Delivery)
	}
}
