package admission

import (
	"errors"
	"fmt"

	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
)

// Plan materializes the initial steps of one run: exactly one independent
// responder step per addressed member. Multiple addressed members run in
// parallel and are read-only (a blind, independent first pass); a single
// addressed member may write and verify inside the project.
func Plan(runID string, in domexec.RunInput, agents []domws.Agent) ([]domexec.Step, error) {
	if len(in.Targets) < 1 || len(in.Targets) > domws.MaxThreadMembers {
		return nil, fmt.Errorf("select 1–%d recipients", domws.MaxThreadMembers)
	}
	byID := map[string]domws.Agent{}
	for _, a := range agents {
		if !a.Disabled {
			byID[a.ID] = a
		}
	}
	seen := map[string]bool{}
	out := make([]domexec.Step, 0, len(in.Targets))
	readOnly := len(in.Targets) > 1 || in.PlanOnly
	for _, id := range in.Targets {
		if seen[id] {
			return nil, errors.New("duplicate recipient")
		}
		seen[id] = true
		a, ok := byID[id]
		if !ok {
			return nil, fmt.Errorf("selected member %s is unavailable", id)
		}
		instruction := "Answer the user's task directly. Use the tools enabled for this step, cite captured sources, and state limitations honestly."
		if len(in.Targets) > 1 {
			instruction = "Give your own independent answer to the original user task. Other addressed members are answering in parallel: you cannot see their replies and must not assume or restate them. This pass is read-only; do not modify files or run side-effecting commands. Use read-only evidence and state assumptions, tradeoffs and uncertainties."
		} else if in.PlanOnly {
			instruction = "This turn is analysis-only (仅规划). Inspect the code and evidence, then answer with findings, a concrete implementation plan and the risks. This pass is read-only: file writes and side-effecting commands are refused by the host, so do not attempt them; base the plan on read evidence and name what still needs verification."
		}
		out = append(out, domexec.Step{ID: domid.NewID(), RunID: runID, AgentID: id, AgentName: a.DisplayName, Role: "responder", Instruction: instruction, Status: "pending", ReadOnly: readOnly})
	}
	return out, nil
}
