package engine

import (
	"encoding/json"
	"slices"

	domexec "github.com/AcSunday/cocogem/internal/domain/execution"
	domtask "github.com/AcSunday/cocogem/internal/domain/task"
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

func reviewFocusDigest(r domexec.Run) string {
	if focus := reviewFocus(r); focus != "" {
		return contentDigest(focus)
	}
	return ""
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
	if r.Limit == "manual" || r.Limit == "pr_only" && !d.grant.AutoPush {
		return "reserved"
	}

	if r.Limit == "pr_only" {
		d.grant.AutoAccept, d.grant.AutoMerge = false, false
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
