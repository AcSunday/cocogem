package admission

import (
	"errors"
	"fmt"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
)

// ResolvePrivateVisibleTo validates and normalizes the member whitelist for a
// private run submission, ensuring every addressed target can observe the turn.
func ResolvePrivateVisibleTo(in domexec.RunInput, agents []domws.Agent) ([]string, error) {
	byID := enabledAgentsByID(agents)
	return resolvePrivateVisibleTo(in, byID)
}

func enabledAgentsByID(agents []domws.Agent) map[string]domws.Agent {
	byID := map[string]domws.Agent{}
	for _, a := range agents {
		if !a.Disabled {
			byID[a.ID] = a
		}
	}
	return byID
}

func resolvePrivateVisibleTo(in domexec.RunInput, byID map[string]domws.Agent) ([]string, error) {
	raw := make([]string, 0, len(in.VisibleTo)+len(in.Targets))
	for _, id := range in.VisibleTo {
		if _, ok := byID[id]; !ok {
			return nil, fmt.Errorf("visible_to member %s is unavailable", id)
		}
		raw = append(raw, id)
	}
	raw = append(raw, in.Targets...)
	normalized := domconv.NormalizeVisibleTo(raw...)
	if len(normalized) == 0 {
		return nil, errors.New("private audience requires at least one visible member")
	}
	return normalized, nil
}

// Plan materializes the initial steps of one run: exactly one independent
// responder step per addressed member. Multiple addressed members run in
// parallel and are read-only (a blind, independent first pass by default unless
// explicit private/public audience is set); a single addressed member may write
// and verify inside the project.
func Plan(runID string, in domexec.RunInput, agents []domws.Agent) ([]domexec.Step, error) {
	if !domconv.ValidAudience(in.Audience) {
		return nil, errors.New("invalid audience: must be public, private or blind")
	}
	if len(in.Targets) < 1 || len(in.Targets) > domws.MaxThreadMembers {
		return nil, fmt.Errorf("select 1–%d recipients", domws.MaxThreadMembers)
	}
	byID := enabledAgentsByID(agents)
	var privateVisibleTo []string
	if in.Audience == domconv.AudiencePrivate {
		var err error
		privateVisibleTo, err = resolvePrivateVisibleTo(in, byID)
		if err != nil {
			return nil, err
		}
	}
	blindBatchID := ""
	if in.Audience == domconv.AudienceBlind || (in.Audience == "" && len(in.Targets) > 1) {
		blindBatchID = "blind:" + runID + ":root"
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
		step := domexec.Step{ID: domid.NewID(), RunID: runID, AgentID: id, AgentName: a.DisplayName, Role: "responder", Instruction: instruction, Status: "pending", ReadOnly: readOnly}
		switch {
		case in.Audience == domconv.AudiencePrivate:
			meta := in.UserAudienceMeta()
			meta.VisibleTo = privateVisibleTo
			step.ApplyAudience(meta)
		case blindBatchID != "":
			step.ApplyAudience(domconv.AudienceMeta{
				Audience:     domconv.AudienceBlind,
				VisibleTo:    []string{id},
				BlindBatchID: blindBatchID,
			})
		}
		out = append(out, step)
	}
	return out, nil
}
