import type { components } from "./schema";
import { api } from "./http";
import { t } from "../lib/i18n";

type Thread = components["schemas"]["Thread"];
type Artifact = components["schemas"]["Artifact"];
type Source = components["schemas"]["Source"];
type Run = components["schemas"]["Run"];
type RunInput = components["schemas"]["RunInput"];
type RunView = components["schemas"]["RunView"];
export type Trajectory = components["schemas"]["Trajectory"];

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

export function setThreadUnread(
  threadID: string,
  unread: boolean,
): Promise<Thread> {
  return api<Thread>(
    `/api/v1/threads/${encodeURIComponent(threadID)}/unread`,
    "PUT",
    { unread },
  );
}

export function listThreadArtifacts(
  threadID: string,
): Promise<{ items: Artifact[] }> {
  return api<{ items: Artifact[] }>(`/api/v1/threads/${threadID}/artifacts`);
}

export function getArtifactVersion(
  id: string,
  version: number,
): Promise<Artifact> {
  return api<Artifact>(
    `/api/v1/artifacts/${encodeURIComponent(id)}/versions/${version}`,
  );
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

export async function getRunTrajectory(
  run: Pick<Run, "id" | "workspace_id" | "thread_id">,
): Promise<Trajectory> {
  const trace = await api<Trajectory>(
    `/api/v1/runs/${encodeURIComponent(run.id)}/learning`,
  );
  if (
    trace.run_id !== run.id ||
    trace.thread_id !== run.thread_id ||
    trace.workspace_id !== run.workspace_id
  ) {
    throw new Error(
      t("轨迹与所选运行不符", "Trace does not match the selected run"),
    );
  }
  return trace;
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
  replacementAgentID?: string,
): Promise<unknown> {
  return api(
    `/api/v1/runs/${runID}/retry`,
    "POST",
    { step_id: stepID, replacement_agent_id: replacementAgentID },
    { "Idempotency-Key": idempotencyKey },
  );
}
