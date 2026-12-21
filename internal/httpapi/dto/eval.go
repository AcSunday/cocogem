package dto

import (
	"github.com/AcSunday/cocogem/internal/app/evalsvc"
	"github.com/AcSunday/cocogem/internal/app/memorysvc"
	"github.com/AcSunday/cocogem/internal/domain/eval"
	"github.com/AcSunday/cocogem/internal/domain/memory"
)

type ReflectionPayload memory.ReflectionPayload
type ReflectionJob memory.ReflectionJob
type ManualReflectionInput memorysvc.ManualReflectionInput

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

type EvalCreateSuiteInput evalsvc.CreateSuiteInput
type EvalStartBatchInput evalsvc.StartBatchInput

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
