package engine

import (
	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	"slices"
)

// planningRoot reports whether this step is the coordinator's root step of a run
// with no explicit recipients: the step that may organise follow-up work.
func planningRoot(run domexec.Run, step domexec.Step) bool {
	if len(run.Input.Targets) > 0 {
		return false
	}
	planning := step.Kind == "" || step.Kind == kindRetryRoot || step.Kind == "continuation" && (step.FromStepID == run.TaskPromotionStepID || run.ChangeStepID != "" && step.FromStepID == run.ChangeStepID)
	return planning && step.ID != "" && step.AgentID == run.CoordinatorID
}

// settledMethod classifies a successful run without rewriting the user input.
func settledMethod(steps []domexec.Step) string {
	if slices.ContainsFunc(steps, func(s domexec.Step) bool { return s.Kind == "handoff" || s.Kind == "relay" }) {
		return "delegation"
	}
	return "direct"
}
