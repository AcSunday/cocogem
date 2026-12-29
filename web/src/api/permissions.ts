import type { components } from "./schema";
import { api } from "./http";

type ToolPermissionRequest = components["schemas"]["ToolPermissionRequest"];
type ConversationGrant = components["schemas"]["ConversationGrant"];

export function decidePermissionRequest(
  requestID: string,
  body: {
    decision: string;
    request_id: string;
    grant_scope?: string;
    decision_active_ms?: number;
  },
  revision: number,
): Promise<ToolPermissionRequest> {
  return api<ToolPermissionRequest>(
    `/api/v1/permission-requests/${encodeURIComponent(requestID)}/decisions`,
    "POST",
    body,
    { "If-Match": String(revision) },
  );
}

export function revokePermissionGrant(
  grantID: string,
): Promise<ConversationGrant> {
  return api<ConversationGrant>(
    `/api/v1/permission-grants/${encodeURIComponent(grantID)}/revoke`,
    "POST",
    {},
  );
}
