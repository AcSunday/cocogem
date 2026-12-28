import type { components } from "./schema";
import { api } from "./http";

export type Notification = components["schemas"]["Notification"];
export type NotificationList = components["schemas"]["NotificationList"];
export type NotificationInput = components["schemas"]["NotificationInput"];
export type UnreadCountReply = components["schemas"]["UnreadCountReply"];

export function listNotifications(limit = 80): Promise<NotificationList> {
  return api<NotificationList>(`/api/v1/notifications?limit=${limit}`);
}

export function createNotification(
  input: NotificationInput,
): Promise<Notification> {
  return api<Notification>("/api/v1/notifications", "POST", input);
}

export function markNotificationRead(id: string): Promise<Notification> {
  return api<Notification>(
    `/api/v1/notifications/${encodeURIComponent(id)}/read`,
    "POST",
    {},
  );
}

export function markAllNotificationsRead(): Promise<UnreadCountReply> {
  return api<UnreadCountReply>("/api/v1/notifications/read-all", "POST", {});
}

export function clearNotifications(): Promise<UnreadCountReply> {
  return api<UnreadCountReply>("/api/v1/notifications", "DELETE");
}
