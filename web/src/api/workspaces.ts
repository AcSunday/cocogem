import type { components } from "./schema";
import { api } from "./http";

type Workspace = components["schemas"]["Workspace"];
type WorkspaceInput = components["schemas"]["WorkspaceInput"];
type Agent = components["schemas"]["Agent"];
type BootstrapReply = components["schemas"]["BootstrapReply"];
type ProjectOverview = components["schemas"]["Overview"];

export function listWorkspaces(): Promise<{ items: Workspace[] }> {
  return api<{ items: Workspace[] }>("/api/v1/workspaces");
}

export function saveWorkspace(
  id: string | undefined,
  body: WorkspaceInput,
  revision?: number,
): Promise<Workspace> {
  return api<Workspace>(
    id ? `/api/v1/workspaces/${id}` : "/api/v1/workspaces",
    id ? "PATCH" : "POST",
    body,
    id && revision !== undefined ? { "If-Match": String(revision) } : {},
  );
}

export function deleteWorkspace(workspaceID: string): Promise<unknown> {
  return api(`/api/v1/workspaces/${workspaceID}`, "DELETE");
}

export function bootstrapWorkspace(
  body: { workspace_id?: string; title: string },
  idempotencyKey: string,
): Promise<BootstrapReply> {
  return api<BootstrapReply>("/api/v1/bootstrap", "POST", body, {
    "Idempotency-Key": idempotencyKey,
  });
}

export function getWorkspaceOverview(
  workspaceID: string,
): Promise<ProjectOverview> {
  return api<ProjectOverview>(`/api/v1/workspaces/${workspaceID}/overview`);
}

export function listGlobalAgents(): Promise<{ items: Agent[] }> {
  return api<{ items: Agent[] }>("/api/v1/agents");
}

export function listWorkspaceAgents(
  workspaceID: string,
): Promise<{ items: Agent[] }> {
  return api<{ items: Agent[] }>(`/api/v1/workspaces/${workspaceID}/agents`);
}

export function saveGlobalAgent(
  id: string | undefined,
  body: Agent,
  revision?: number,
): Promise<Agent> {
  return api<Agent>(
    id ? `/api/v1/agents/${id}` : "/api/v1/agents",
    id ? "PATCH" : "POST",
    body,
    id && revision !== undefined ? { "If-Match": String(revision) } : {},
  );
}

export function deleteGlobalAgent(
  agentID: string,
  revision: number,
): Promise<unknown> {
  return api(`/api/v1/agents/${agentID}`, "DELETE", undefined, {
    "If-Match": String(revision),
  });
}

export function saveWorkspaceMember(
  workspaceID: string,
  agentID: string,
  exists: boolean,
  body: { enabled: boolean },
  revision?: number,
): Promise<unknown> {
  return api(
    `/api/v1/workspaces/${workspaceID}/members/${agentID}`,
    exists ? "PATCH" : "PUT",
    body,
    exists && revision !== undefined ? { "If-Match": String(revision) } : {},
  );
}

export function unlinkWorkspaceMember(
  workspaceID: string,
  agentID: string,
  revision: number,
): Promise<unknown> {
  return api(
    `/api/v1/workspaces/${workspaceID}/members/${agentID}`,
    "DELETE",
    undefined,
    { "If-Match": String(revision) },
  );
}
