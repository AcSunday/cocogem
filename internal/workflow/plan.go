// Package workflow owns the single dynamic collaboration kernel and its
// durable execution. There are no preset workflow templates: every run starts
// from the user's explicit recipients and grows through bounded handoffs.
package workflow

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	domconv "github.com/AcSunday/cocogem/internal/domain/conversation"
	"github.com/AcSunday/cocogem/internal/tools"

	// Plan materializes the initial steps of one run: exactly one independent
	// responder step per addressed member. Multiple addressed members run in
	// parallel and are read-only (a blind, independent first pass); a single
	// addressed member may write and verify inside the project.
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domid "github.com/AcSunday/cocogem/internal/domain/id"
	domws "github.com/AcSunday/cocogem/internal/domain/workspace"
)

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
	// Multi-recipient fan-out and an explicit Plan-Only turn are both read-only:
	// they inspect the bound project and cannot modify it.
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

// Step kinds a member retry gives the steps it replans. A retry_result is a
// repaired member whose reply is delivered on its own; a retry_root also heads
// the retry's delivery chain, so it keeps what the step it replaces could do:
// publish, and organise further work.
const (
	kindRetryResult = "retry_result"
	kindRetryRoot   = "retry_root"
)

// freeRoot reports whether a step starts a delivery chain.
func freeRoot(step domexec.Step) bool {
	return step.Kind == "" || step.Kind == kindRetryResult || step.Kind == kindRetryRoot
}

// deliveryChain follows one root through its continuation or relay successors
// to the terminal member.
func deliveryChain(steps []domexec.Step, root domexec.Step) []domexec.Step {
	chain := []domexec.Step{root}
	visited := map[string]bool{root.ID: true}
	for {
		last := chain[len(chain)-1]
		next := slices.IndexFunc(steps, func(s domexec.Step) bool {
			return (s.Kind == "continuation" || s.Kind == "relay") && s.FromStepID == last.ID && !s.Converged && !visited[s.ID]
		})
		if next < 0 {
			break
		}
		visited[steps[next].ID] = true
		chain = append(chain, steps[next])
	}
	return chain
}

// finalSteps selects the steps whose replies form the run delivery. Every root
// responder is delivered through its continuation or relay chain to the
// terminal member.
func finalSteps(in domexec.RunInput, steps []domexec.Step) []domexec.Step {
	out := []domexec.Step{}
	for _, root := range steps {
		if !freeRoot(root) {
			continue
		}
		chain := deliveryChain(steps, root)
		out = append(out, chain[len(chain)-1])
	}
	return out
}

// findingStatuses is the publication contract shared by the publish_artifact
// schema and ValidateArtifact so the visible enum cannot contradict validation.
var findingStatuses = map[string][]string{
	"note":            {"supported", "confirmed", "disputed", "insufficient_evidence"},
	"research_report": {"supported", "disputed", "insufficient_evidence"},
}

// ValidateArtifact verifies source custody and typed report findings.
func ValidateArtifact(a domconv.Artifact, required string, sources []domconv.Source) error {
	if required == "" && a.Type != "note" && a.Type != "research_report" {
		return errors.New("intermediate steps may publish notes or research reports only")
	}
	if !slices.Contains([]string{"note", "research_report"}, a.Type) || a.Type != required && required != "" {
		return errors.New("wrong artifact type")
	}
	if strings.TrimSpace(a.Title) == "" || len(a.Title) > 500 || strings.TrimSpace(a.Body) == "" || len(a.Body) > 48000 {
		return errors.New("invalid artifact title or body")
	}
	byID := map[string]domconv.Source{}
	for _, s := range sources {
		byID[s.ID] = s
	}
	for _, id := range a.SourceIDs {
		if _, ok := byID[id]; !ok {
			return errors.New("artifact cites an unavailable source")
		}
	}
	if len(a.Files) > 10 {
		return errors.New("too many output files")
	}
	for _, file := range a.Files {
		source, ok := byID[file.SourceID]
		if !ok || source.Kind != "file_output" || source.OriginalDigest == "" || source.OriginalDigest != file.SHA256 || !slices.Contains(a.SourceIDs, file.SourceID) || file.Name != source.Title || file.Size != source.FileSize || file.Size < 0 {
			return errors.New("output file does not match a captured immutable file")
		}
	}
	if len(a.Findings) > 50 || len(a.Limitations) > 30 {
		return errors.New("report exceeds item limits")
	}
	for _, f := range a.Findings {
		if f.Title == "" || f.Detail == "" {
			return errors.New("invalid finding: title and detail are required")
		}
		statuses := findingStatuses[a.Type]
		if !slices.Contains(statuses, f.Status) {
			kind := "finding"
			if a.Type == "research_report" {
				kind = "research finding"
			}
			return fmt.Errorf("invalid %s status %q; allowed statuses: %s", kind, f.Status, strings.Join(statuses, ", "))
		}
		if len(f.SourceIDs) == 0 && f.Status != "insufficient_evidence" {
			return errors.New("supported finding requires captured evidence")
		}
		hasOriginal := false
		for _, id := range f.SourceIDs {
			if !slices.Contains(a.SourceIDs, id) {
				return errors.New("artifact source_ids must include finding references")
			}
			s, ok := byID[id]
			if !ok {
				return errors.New("finding cites an unavailable source")
			}
			if evidenceStrength(s.Kind) != "lead" && !tools.IsSearchResultURL(s.URL) {
				hasOriginal = true
			}
		}
		if (f.Status == "supported" || f.Status == "confirmed") && !hasOriginal {
			return errors.New("supported or confirmed finding requires a read original source; search snippets and search result pages are leads, not evidence. Fetch the linked original or mark the finding insufficient_evidence")
		}
	}
	return nil
}
