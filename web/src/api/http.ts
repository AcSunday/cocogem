import type { components } from "./schema";
import { t } from "../lib/i18n";

type SourceImport = components["schemas"]["SourceImport"];

let csrf = "";

export class APIError extends Error {
  constructor(
    message: string,
    public readonly status: number,
  ) {
    super(message);
  }
}

export function setCSRF(value: string) {
  csrf = value;
}

export async function uploadSource(
  threadID: string,
  file: File,
): Promise<SourceImport> {
  const form = new FormData();
  form.append("file", file);
  let response: Response;
  try {
    response = await fetch(
      `/api/v1/threads/${encodeURIComponent(threadID)}/sources`,
      {
        method: "POST",
        credentials: "same-origin",
        headers: { "X-CSRF-Token": csrf },
        body: form,
      },
    );
  } catch {
    throw new APIError(
      t(
        "无法连接本地服务；请确认服务正在运行。",
        "Cannot connect to local service; please make sure it is running.",
      ),
      0,
    );
  }
  let text: string;
  try {
    text = await response.text();
  } catch {
    throw new APIError(
      t(
        "读取本地服务响应失败；请确认服务正在运行。",
        "Failed to read local service response; please make sure it is running.",
      ),
      0,
    );
  }
  let result: { error?: { message?: string } } | undefined;
  if (text.trim()) {
    try {
      result = JSON.parse(text) as { error?: { message?: string } };
    } catch {
      result = undefined;
    }
  }
  if (!response.ok) {
    if (response.status === 401)
      window.dispatchEvent(new Event("cocogem:unauthorized"));
    throw new APIError(
      result?.error?.message ??
        t(
          `资料上传失败（HTTP ${response.status}）`,
          `File upload failed (HTTP ${response.status})`,
        ),
      response.status,
    );
  }
  if (result === undefined)
    throw new APIError(
      t(
        "本地服务返回了空响应；请确认服务正在运行。",
        "Local service returned an empty response; please make sure it is running.",
      ),
      0,
    );
  return result as SourceImport;
}

/** True for a local-service conflict that the caller can resolve by re-reading. */
export const isConflict = (error: unknown) =>
  error instanceof APIError && error.status === 409;

export async function api<T>(
  path: string,
  method = "GET",
  body?: unknown,
  headers: Record<string, string> = {},
): Promise<T> {
  let response: Response;
  try {
    response = await fetch(path, {
      method,
      credentials: "same-origin",
      headers: {
        "Content-Type": "application/json",
        ...(method !== "GET" ? { "X-CSRF-Token": csrf } : {}),
        ...headers,
      },
      ...(body !== undefined ? { body: JSON.stringify(body) } : {}),
    });
  } catch (error) {
    const raw = error instanceof Error ? error.message : "";
    const unavailable =
      !raw ||
      /fetch failed|failed to fetch|networkerror|load failed/i.test(raw);
    throw new APIError(
      unavailable
        ? t(
            "无法连接本地服务；请确认服务正在运行。",
            "Cannot connect to local service; please make sure it is running.",
          )
        : raw,
      0,
    );
  }
  let text: string;
  try {
    text = await response.text();
  } catch {
    throw new APIError(
      t(
        "读取本地服务响应失败；请确认服务正在运行。",
        "Failed to read local service response; please make sure it is running.",
      ),
      0,
    );
  }
  let result: { error?: { message?: string } } | undefined;
  if (text.trim()) {
    try {
      result = JSON.parse(text) as { error?: { message?: string } };
    } catch {
      result = undefined;
    }
  }
  if (!response.ok) {
    if (response.status === 401 && path.startsWith("/api/"))
      window.dispatchEvent(new Event("cocogem:unauthorized"));
    const fallback =
      response.status >= 500
        ? t(
            "本地服务暂时不可用；请确认服务正在运行。",
            "Local service is temporarily unavailable; please make sure it is running.",
          )
        : `HTTP ${response.status}`;
    throw new APIError(result?.error?.message ?? fallback, response.status);
  }
  if (result === undefined) {
    throw new APIError(
      t(
        "本地服务返回了空响应；请确认服务正在运行。",
        "Local service returned an empty response; please make sure it is running.",
      ),
      0,
    );
  }
  return result as T;
}
