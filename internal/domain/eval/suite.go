// Package eval defines local regression suites, objective checks, and batch reports.
package eval

// GraderSpec describes deterministic objective verification for one regression case.
type GraderSpec struct {
	Kind                string   `json:"kind"` // "go_test" | "artifact_match"
	TestPattern         string   `json:"test_pattern,omitempty"`
	TargetPath          string   `json:"target_path,omitempty"`
	DeliverablePath     string   `json:"deliverable_path,omitempty"`
	RequiredSubstrings  []string `json:"required_substrings,omitempty"`
	ForbiddenSubstrings []string `json:"forbidden_substrings,omitempty"`
}

// Case is a single reproducible regression task inside a Suite.
type Case struct {
	ID           string            `json:"id"`
	Title        string            `json:"title"`
	Goal         string            `json:"goal"`
	OriginTaskID string            `json:"origin_task_id,omitempty"`
	OriginRunID  string            `json:"origin_run_id,omitempty"`
	Files        map[string]string `json:"files,omitempty"` // relative path -> sha256 digest
	Grader       GraderSpec        `json:"grader"`
}

// Suite is a versioned, content-addressed regression test suite scoped to one workspace.
type Suite struct {
	ID          string `json:"id"`
	WorkspaceID string `json:"workspace_id"`
	Name        string `json:"name"`
	Version     int    `json:"version"`
	Digest      string `json:"digest"`
	SourceDir   string `json:"source_dir,omitempty"`
	Cases       []Case `json:"cases"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

// Check records one objective assertion result.
type Check struct {
	ID             string `json:"id"`
	State          string `json:"state"` // "passed" | "failed" | "grader_error" | "environment_error"
	Reason         string `json:"reason,omitempty"`
	EvidenceDigest string `json:"evidence_digest,omitempty"`
}

// Grade aggregates all checks for one case execution.
type Grade struct {
	State         string  `json:"state"` // "passed" | "failed" | "grader_error" | "environment_error"
	Reason        string  `json:"reason,omitempty"`
	SubjectDigest string  `json:"subject_digest,omitempty"`
	Checks        []Check `json:"checks"`
}
