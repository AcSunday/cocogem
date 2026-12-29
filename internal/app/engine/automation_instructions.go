package engine

import (
	"encoding/json"
	"slices"

	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
	store "github.com/AcSunday/cocogem/internal/storage/sqlite"
)

// The optional PR bullets may describe mitigations and review focus.
// Approval is usable only if the reviewer was shown this exact set.
func reviewFocus(r domexec.Run) string {
	if r.StructuredDelivery == nil || len(r.StructuredDelivery.Risks) == 0 {
		return ""
	}
	b, _ := json.Marshal(r.StructuredDelivery.Risks)
	return string(b)
}

// Continuations can replace the current message with a host instruction.
// Keep the public requests and answers for this evaluation in the approval,
// so a later change cannot inherit an earlier review.
func deliveryInstructions(r domexec.Run, runs []domexec.Run, questions []domtask.Question) []string {
	var inputs []string
	for _, prev := range runs {
		if prev.ID == r.ID {
			prev = r
		}
		if prev.TaskID == r.TaskID && prev.TaskRevision == r.TaskRevision && prev.EvaluationGeneration == r.EvaluationGeneration &&
			prev.InitialDelivery() && !prev.Input.UserAudienceMeta().IsRestricted() && prev.Input.Audience != "blind" && prev.Input.Message != "" {
			inputs = append(inputs, prev.Input.Message)
		}
	}
	for _, q := range questions {
		if q.TaskID == r.TaskID && q.TaskRevision == r.TaskRevision && q.Status == "resolved" {
			inputs = append(inputs, q.Body, q.Answer)
		}
	}
	return inputs
}

func loadDeliveryInstructions(tx *store.Tx, r domexec.Run) ([]string, error) {
	if r.TaskID == "" {
		return nil, nil
	}
	runs, err := tx.TaskRuns(r.TaskID)
	if err != nil {
		return nil, err
	}
	qs, err := tx.Questions(r.TaskID)
	if err != nil {
		return nil, err
	}
	return deliveryInstructions(r, runs, qs), nil
}

func reviewFocusDigest(r domexec.Run, inputs ...string) string {
	focus := reviewFocus(r)
	if len(inputs) == 0 && focus == "" {
		return ""
	}
	b, _ := json.Marshal([]any{focus, inputs})
	return contentDigest(string(b))
}

// A later model response cannot grant back an action reserved for the user
// earlier in the same evaluation. A revised goal is assessed afresh.
func (d *deliveryDecision) honorLimits(t domtask.Task, runs []domexec.Run, steps []domexec.Step) bool {
	for _, r := range runs {
		if !matchesPREvaluation(r, t) {
			continue
		}
		if r.Input.PlanOnly || r.Input.UserAudienceMeta().IsRestricted() || r.Input.Audience == "blind" ||
			r.StructuredDelivery != nil && !d.applyLimit(r.StructuredDelivery.Risk) {
			return false
		}
	}
	for _, s := range steps {
		if s.ReviewEvidence != nil && !d.applyLimit(s.ReviewEvidence.Risk) {
			return false
		}
	}
	return true
}

func (d *deliveryDecision) applyLimit(r *domexec.DeliveryRisk) bool {
	if r == nil || r.Limit == "policy" {
		return true
	}
	if r.Limit != "pr_only" || !d.grant.AutoPush {
		return false
	}
	d.grant.AutoAccept, d.grant.AutoMerge = false, false
	return true
}

func riskSchema() map[string]any {
	choice := func(values ...string) map[string]any { return map[string]any{"type": "string", "enum": values} }
	explain := map[string]any{"type": "string", "minLength": 1, "maxLength": 500}
	return map[string]any{
		"type": "object", "additionalProperties": false,
		"description": "Judge actual behavior, not patch size. Low requires a bounded reversible result. Flag funds, permissions, secrets, persistent data, public contracts, publication or release even in a one-line change. Limit can only narrow existing permissions. For reports reserve changes to methods, data selection, authorship and external publication. List criterion IDs actually verified. Use defect for a fix, combination after a joint check.",
		"required":    []string{"level", "boundary", "limit", "impact", "compatibility", "rollback", "verification", "criteria"},
		"properties": map[string]any{
			"level":        choice("low", "high", "uncertain"),
			"boundary":     choice("none", "funds", "authority", "sensitive_data", "persistent_data", "external_contract", "release", "irreversible", "other"),
			"limit":        choice("policy", "pr_only", "manual"),
			"verification": choice("change", "defect", "internal_report", "combination"),
			"criteria":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"impact":       explain, "compatibility": explain, "rollback": explain,
		},
	}
}

func (d *deliveryDecision) assessRisk(r *domexec.DeliveryRisk, rev domtask.TaskRevision, kinds ...string) string {
	if r == nil || r.Validate() != nil || !slices.Contains(kinds, r.Verification) {
		return "evidence"
	}
	if !r.Low() {
		if r.Boundary != "none" && r.Boundary != "other" {
			return "risk_" + r.Boundary
		}
		return "risk"
	}
	if !d.applyLimit(r) {
		return "reserved"
	}
	for _, c := range rev.Acceptance {
		if !c.Required {
			continue
		}
		if c.EvaluationPolicy == "human_confirmed" {
			return "reserved"
		}
		if c.EvaluationPolicy != "" && c.EvaluationPolicy != "all_required" {
			return "criteria"
		}
		for _, need := range c.EvidenceRequirements {
			switch need {
			case "exact_candidate", "current_inputs", "independent_review":
			case "test":
				if r.Verification == "internal_report" {
					return "criteria"
				}
			case "original_sources":
				if r.Verification != "internal_report" {
					return "criteria"
				}
			case "integration_test":
				if r.Verification != "combination" {
					return "criteria"
				}
			default:
				return "criteria"
			}
		}
		if !slices.Contains(r.Criteria, c.CriterionID) {
			return "criteria"
		}
	}
	return ""
}

func (x *stepRuntime) combinationFor(attempt string) *domexec.CombinationCheck {
	x.mu.Lock()
	defer x.mu.Unlock()
	if c := x.combination; c != nil && c.AttemptID == attempt && attempt != "" {
		return c
	}
	return nil
}
