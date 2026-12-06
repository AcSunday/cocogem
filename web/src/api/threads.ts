import type { components } from "./schema";
import { api } from "./http";

type Thread = components["schemas"]["Thread"];
type Artifact = components["schemas"]["Artifact"];
type Source = components["schemas"]["Source"];
type Run = components["schemas"]["Run"];
type RunInput = components["schemas"]["RunInput"];
type RunView = components["schemas"]["RunView"];

export function listWorkspaceThreads(
  workspaceID: string,
  cursor = "",
): Promise<{ items: Thread[]; next_cursor: string }> {
  return api<{ items: Thread[]; next_cursor: string }>(
    `/api/v1/workspaces/${workspaceID}/threads?limit=100&cursor=${cursor}`,
  );
}

export function createThread(
  workspaceID: string,
  body: { title: string; agent_ids?: string[] | null; coordinator_id?: string },
): Promise<Thread> {
  return api<Thread>(`/api/v1/workspaces/${workspaceID}/threads`, "POST", body);
}

export function updateThread(
  threadID: string,
  body: { title: string; agent_ids?: string[] | null; coordinator_id?: string },
  revision: number,
): Promise<Thread> {
  return api<Thread>(`/api/v1/threads/${threadID}`, "PATCH", body, {
    "If-Match": String(revision),
  });
}

export function deleteThread(threadID: string): Promise<unknown> {
  return api(`/api/v1/threads/${threadID}`, "DELETE");
}

export function listThreadArtifacts(
  threadID: string,
): Promise<{ items: Artifact[] }> {
  return api<{ items: Artifact[] }>(`/api/v1/threads/${threadID}/artifacts`);
}

export function updateArtifactFeedback(
  artifactID: string,
  version: number,
  feedback: string,
  revision: number,
): Promise<Artifact> {
  return api<Artifact>(
    `/api/v1/artifacts/${artifactID}/versions/${version}`,
    "PATCH",
    { feedback },
    { "If-Match": String(revision) },
  );
}

export function getSource(sourceID: string): Promise<Source> {
  return api<Source>(`/api/v1/sources/${sourceID}`);
}

export function deleteSourceImport(sourceID: string): Promise<unknown> {
  return api(`/api/v1/sources/${sourceID}`, "DELETE");
}

export function getRun(runID: string): Promise<RunView> {
  return api<RunView>(`/api/v1/runs/${runID}`);
}

export function submitThreadRun(
  threadID: string,
  input: RunInput | Record<string, unknown>,
  idempotencyKey: string,
): Promise<Run> {
  return api<Run>(`/api/v1/threads/${threadID}/runs`, "POST", input, {
    "Idempotency-Key": idempotencyKey,
  });
}

export function cancelRun(runID: string): Promise<unknown> {
  return api(`/api/v1/runs/${runID}/cancel`, "POST", {});
}

export function resumeRun(runID: string): Promise<unknown> {
  return api(`/api/v1/runs/${runID}/resume`, "POST", {});
}

export function retryRunStep(
  runID: string,
  stepID: string,
  idempotencyKey: string,
): Promise<unknown> {
  return api(
    `/api/v1/runs/${runID}/retry`,
    "POST",
    { step_id: stepID },
    { "Idempotency-Key": idempotencyKey },
  );
}
