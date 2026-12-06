import type { components } from "./schema";
import { api } from "./http";

type System = components["schemas"]["SystemInfo"];
type ModelOptions = components["schemas"]["ModelOptions"];
type DirectoryListing = components["schemas"]["DirectoryListing"];
type Settings = components["schemas"]["Settings"];
type SettingsInput = components["schemas"]["SettingsInput"];
type TrashItem = components["schemas"]["TrashItem"];

export type AuthStatusResponse = { initialized: boolean };

export function getAuthStatus(): Promise<AuthStatusResponse> {
  return api<AuthStatusResponse>("/auth/status");
}

export function authenticateSession(
  setup: boolean,
  password: string,
): Promise<unknown> {
  return api(setup ? "/auth/setup" : "/auth/login", "POST", { password });
}

export function logoutSession(): Promise<unknown> {
  return api("/api/v1/auth/logout", "POST", {});
}

export function getSystem(): Promise<System> {
  return api<System>("/api/v1/system");
}

export function verifyExecutorModel(body: {
  executor: string;
  model: string;
  context_size?: number;
  thinking_level?: string;
}): Promise<{ verified_at: string }> {
  return api<{ verified_at: string }>("/api/v1/system/verify", "POST", body);
}

export function getModelOptions(
  executor: string,
  model: string,
): Promise<ModelOptions> {
  return api<ModelOptions>(
    `/api/v1/system/model-options?executor=${encodeURIComponent(executor)}&model=${encodeURIComponent(model)}`,
  );
}

export function listDirectories(path: string): Promise<DirectoryListing> {
  return api<DirectoryListing>(
    `/api/v1/directories?path=${encodeURIComponent(path)}`,
  );
}

export function getSettings(): Promise<Settings> {
  return api<Settings>("/api/v1/settings");
}

export function patchSettings(
  input: SettingsInput,
  revision: number,
): Promise<Settings> {
  return api<Settings>("/api/v1/settings", "PATCH", input, {
    "If-Match": String(revision),
  });
}

export function listTrash(): Promise<{ items: TrashItem[] | null }> {
  return api<{ items: TrashItem[] | null }>("/api/v1/trash");
}

export function restoreTrashedThread(
  threadID: string,
  revision: number,
): Promise<unknown> {
  return api(`/api/v1/threads/${threadID}/restore`, "POST", {}, {
    "If-Match": String(revision),
  });
}

export function permanentDeleteThread(
  threadID: string,
  revision: number,
): Promise<unknown> {
  return api(`/api/v1/threads/${threadID}/permanent`, "DELETE", undefined, {
    "If-Match": String(revision),
  });
}
