package conversation

import "encoding/hex"

// TestReceipt is collected by the host from one test process. SuiteDigest
// identifies the executed cases (including failures, excluding skipped cases).
// It never includes test data or depends on the order of parallel execution.
type TestReceipt struct {
	Protocol    string `json:"protocol"`
	SuiteDigest string `json:"suite_digest"`
	Passed      int    `json:"passed"`
	Failed      int    `json:"failed"`
	// Baseline is present only after checking the project's test definitions
	// against the original Git revision, independently of the candidate.
	Baseline string `json:"baseline,omitempty"`
}

func (r *TestReceipt) Valid() bool {
	if r == nil || (r.Protocol != "junit" && r.Protocol != "go-json") || len(r.SuiteDigest) != 64 || r.Passed < 0 || r.Failed < 0 || r.Passed+r.Failed <= 0 {
		return false
	}
	_, err := hex.DecodeString(r.SuiteDigest)
	return err == nil
}

func (r *TestReceipt) Successful() bool {
	return r.Valid() && r.Failed == 0 && r.Passed > 0
}
