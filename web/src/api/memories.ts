import { api } from "./http";
import type { components, operations } from "./schema";

type Schemas = components["schemas"];
export type MemoryEntry = Schemas["MemoryEntry"];
export type MemoryProposal = Schemas["MemoryProposal"];
export type MemoryDecision = Schemas["MemoryDecision"];
export type MemoryCorrection = Schemas["MemoryCorrection"];
export type MemoryLearningSettings = Schemas["MemoryLearningSettings"];
export type MemoryPage = Schemas["MemoryPage"];
export type MemoryUse = Schemas["MemoryUse"];
export type MemoryQuery = NonNullable<
  operations["listWorkspaceMemories"]["parameters"]["query"]
>;

function collection(workspaceID: string) {
  return workspaceID
    ? `/api/v1/workspaces/${encodeURIComponent(workspaceID)}/memories`
    : "/api/v1/me/memories";
}

export function getWorkspaceLearningSettings(workspaceID: string) {
  return api<MemoryLearningSettings>(
    `/api/v1/workspaces/${encodeURIComponent(workspaceID)}/learning-settings`,
  );
}

export function updateWorkspaceLearningSettings(
  workspaceID: string,
  input: MemoryLearningSettings,
) {
  return api<MemoryLearningSettings>(
    `/api/v1/workspaces/${encodeURIComponent(workspaceID)}/learning-settings`,
    "PATCH",
    input,
  );
}

export function listMemories(workspaceID: string, query: MemoryQuery = {}) {
  const params = new URLSearchParams();
  for (const [name, value] of Object.entries(query)) {
    if (value !== undefined) params.set(name, String(value));
  }
  return api<MemoryPage>(
    collection(workspaceID) + (params.size ? "?" + params.toString() : ""),
  );
}

export function proposeMemory(workspaceID: string, input: MemoryProposal) {
  return api<MemoryEntry>(collection(workspaceID), "POST", input);
}

export function memoryHistory(id: string) {
  return api<MemoryPage>(
    `/api/v1/memories/${encodeURIComponent(id)}/revisions`,
  );
}

export function decideMemory(
  entry: MemoryEntry,
  decision: Omit<MemoryDecision, "revision" | "digest">,
) {
  return api<MemoryEntry>(
    `/api/v1/memories/${encodeURIComponent(entry.id)}/decisions`,
    "POST",
    { ...decision, revision: entry.revision, digest: entry.digest },
    { "If-Match": String(entry.generation) },
  );
}

export function runMemories(runID: string) {
  return api<Schemas["MemoryUses"]>(
    `/api/v1/runs/${encodeURIComponent(runID)}/memories`,
  );
}
