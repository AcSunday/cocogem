package dto

import (
	"github.com/AcSunday/cocogem/internal/domain/eval"
	"github.com/AcSunday/cocogem/internal/domain/memory"
)

type ReflectionPayload memory.ReflectionPayload
type ReflectionJob memory.ReflectionJob

type ManualReflectionInput struct {
	RequestID      string                   `json:"request_id"`
	TriggerType    memory.ReflectionTrigger `json:"trigger_type"`
	ThreadID       string                   `json:"thread_id,omitempty"`
	TaskID         string                   `json:"task_id,omitempty"`
	MessageID      string                   `json:"message_id,omitempty"`
	Summary        string                   `json:"summary"`
	CorrectionNote string                   `json:"correction_note,omitempty"`
	Hints          []string                 `json:"hints,omitempty"`
	EvidenceRefs   []string                 `json:"evidence_refs,omitempty"`
	ExpectedKind   string                   `json:"expected_kind,omitempty"`
}

type ReflectionJobList struct {
	Items []memory.ReflectionJob `json:"items"`
}

type ReflectionEnqueueReply struct {
	Job      memory.ReflectionJob `json:"job"`
	Inserted bool                 `json:"inserted"`
}

type EvalGraderSpec eval.GraderSpec
type EvalCase eval.Case
type EvalSuite eval.Suite
type EvalCheck eval.Check
type EvalAssignment eval.Assignment
type EvalBatch eval.Batch
type EvalCaseComparison eval.CaseComparison
type EvalBatchComparison eval.BatchComparison

type EvalCreateSuiteInput struct {
	Name string `json:"name"`
}

type EvalStartBatchInput struct {
	RequestID string `json:"request_id"`
	SuiteID   string `json:"suite_id"`
	ProfileID string `json:"profile_id,omitempty"`
	Label     string `json:"label,omitempty"`
	CompareTo string `json:"compare_to,omitempty"`
}

type EvalAddCaseInput struct {
	Title        string            `json:"title"`
	Goal         string            `json:"goal"`
	OriginTaskID string            `json:"origin_task_id,omitempty"`
	FixturePaths []string          `json:"fixture_paths,omitempty"`
	Files        map[string]string `json:"files,omitempty"`
	Grader       eval.GraderSpec   `json:"grader"`
}

type EvalSuiteList struct {
	Items []eval.Suite `json:"items"`
}

type EvalBatchList struct {
	Items []eval.Batch `json:"items"`
}
