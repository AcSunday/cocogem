package execution

import (
	"errors"
	"slices"
	"strings"
	"unicode/utf8"
)

// DeliveryRisk is a judgment, never a grant or a test receipt. The host
// binds each judgment to the step, candidate and attempt that produced it.
type DeliveryRisk struct {
	Level         string   `json:"level"`
	Boundary      string   `json:"boundary"`
	Limit         string   `json:"limit"`
	Impact        string   `json:"impact"`
	Compatibility string   `json:"compatibility"`
	Rollback      string   `json:"rollback"`
	Verification  string   `json:"verification"`
	Criteria      []string `json:"criteria"`
}

func (r *DeliveryRisk) Validate() error {
	if r == nil {
		return nil
	}
	if !slices.Contains([]string{"low", "high", "uncertain"}, r.Level) ||
		!slices.Contains([]string{"none", "funds", "authority", "sensitive_data", "persistent_data", "external_contract", "release", "irreversible", "other"}, r.Boundary) ||
		!slices.Contains([]string{"policy", "pr_only", "manual"}, r.Limit) ||
		!slices.Contains([]string{"change", "defect", "internal_report", "combination"}, r.Verification) {
		return errors.New("risk requires level, boundary, limit and verification")
	}
	for _, s := range []string{r.Impact, r.Compatibility, r.Rollback} {
		if strings.TrimSpace(s) == "" || utf8.RuneCountInString(s) > 500 {
			return errors.New("describe affected callers and data, compatibility and rollback in up to 500 characters each")
		}
	}
	seen := map[string]bool{}
	for _, id := range r.Criteria {
		if id == "" || seen[id] || len(id) > 256 {
			return errors.New("risk.criteria requires distinct criterion IDs")
		}
		seen[id] = true
	}
	return nil
}

func (r *DeliveryRisk) Low() bool {
	return r != nil && r.Validate() == nil && r.Level == "low" && r.Boundary == "none"
}

// CombinationCheck is created only by the host after executing tests for
// every prefix of one exact delivery order, including the final combination.
type CombinationCheck struct {
	Snapshot  string   `json:"snapshot"`
	AttemptID string   `json:"attempt_id"`
	Order     []string `json:"order"`
	Checks    []string `json:"checks"`
}
