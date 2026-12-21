import { api } from "./http";
import type { components } from "./schema";

type Schemas = components["schemas"];
export type ReflectionJob = Schemas["ReflectionJob"];
export type ReflectionPayload = Schemas["ReflectionPayload"];
export type ManualReflectionInput = Schemas["ManualReflectionInput"];
export type EvalGraderSpec = Schemas["EvalGraderSpec"];
export type EvalCase = Schemas["EvalCase"];
export type EvalSuite = Schemas["EvalSuite"];
export type EvalCheck = Schemas["EvalCheck"];
export type EvalAssignment = Schemas["EvalAssignment"];
export type EvalBatch = Schemas["EvalBatch"];
export type EvalCaseComparison = Schemas["EvalCaseComparison"];
export type EvalBatchComparison = Schemas["EvalBatchComparison"];
export type EvalAddCaseInput = Schemas["EvalAddCaseInput"];
export type EvalStartBatchInput = Schemas["EvalStartBatchInput"];

export function listReflections(workspaceID: string, limit = 30) {
  return api<Schemas["ReflectionJobList"]>(
    `/api/v1/workspaces/${encodeURIComponent(workspaceID)}/reflections?limit=${limit}`,
  );
}

export function enqueueReflection(
  workspaceID: string,
  input: ManualReflectionInput,
) {
  return api<Schemas["ReflectionEnqueueReply"]>(
    `/api/v1/workspaces/${encodeURIComponent(workspaceID)}/reflections`,
    "POST",
    input,
  );
}

export function listEvalSuites(workspaceID: string) {
  return api<Schemas["EvalSuiteList"]>(
    `/api/v1/workspaces/${encodeURIComponent(workspaceID)}/eval/suites`,
  );
}

export function createEvalSuite(workspaceID: string, name: string) {
  return api<EvalSuite>(
    `/api/v1/workspaces/${encodeURIComponent(workspaceID)}/eval/suites`,
    "POST",
    { name },
  );
}

export function addEvalCase(suiteID: string, input: EvalAddCaseInput) {
  return api<EvalSuite>(
    `/api/v1/eval/suites/${encodeURIComponent(suiteID)}/cases`,
    "POST",
    input,
  );
}

export function listEvalBatches(workspaceID: string) {
  return api<Schemas["EvalBatchList"]>(
    `/api/v1/workspaces/${encodeURIComponent(workspaceID)}/eval/batches`,
  );
}

export function startEvalBatch(workspaceID: string, input: EvalStartBatchInput) {
  return api<EvalBatch>(
    `/api/v1/workspaces/${encodeURIComponent(workspaceID)}/eval/batches`,
    "POST",
    input,
  );
}

export function getEvalBatch(batchID: string) {
  return api<EvalBatch>(`/api/v1/eval/batches/${encodeURIComponent(batchID)}`);
}

export function cancelEvalBatch(batchID: string) {
  return api<EvalBatch>(
    `/api/v1/eval/batches/${encodeURIComponent(batchID)}/cancel`,
    "POST",
  );
}

export function compareEvalBatches(baselineID: string, candidateID: string) {
  return api<EvalBatchComparison>(
    `/api/v1/eval/compare?baseline=${encodeURIComponent(baselineID)}&candidate=${encodeURIComponent(candidateID)}`,
  );
}
