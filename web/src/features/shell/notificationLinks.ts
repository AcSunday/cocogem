import type { Notification } from "../../api/notifications";

export type NotificationFocus = { anchor: string; cursor?: string };

export function readNotificationFocus(
  hash: string,
  search: string,
): NotificationFocus | undefined {
  const anchor = hash.slice(1);
  if (
    !/^(?:task-summary|task-pr|deliverables|delivery-receipt|(?:message|question|permission|artifact)-[\w-]+)$/.test(
      anchor,
    )
  )
    return;
  if (anchor.startsWith("message-")) {
    const cursor = new URLSearchParams(search).get("cursor");
    if (cursor) return { anchor, cursor };
  }
  return { anchor };
}

// Historic notifications have no typed target. Prefer their task when both
// IDs exist. Only a permission or an explicit reply follows its thread.
export function notificationDestination(item: Notification): {
  task: string;
  thread: string;
  focus?: NotificationFocus;
} {
  const { target } = item;
  if (
    item.task_id &&
    target?.type !== "conversation" &&
    target?.type !== "permission"
  ) {
    let anchor = "task-summary";
    if (!item.previous && target?.type === "question" && target.question_id) {
      anchor = "question-" + target.question_id;
    } else if (
      item.event_type === "task_merge_failed" ||
      item.event_type === "task_apply_failed"
    ) {
      anchor = "delivery-receipt";
    } else if (
      !item.previous &&
      target?.type === "task" &&
      item.event_type !== "task_limit" &&
      item.event_type !== "task_blocked"
    ) {
      anchor = target.pr_number ? "task-pr" : "deliverables";
    }
    return { task: item.task_id, thread: "", focus: { anchor } };
  }
  const thread = item.thread_id ?? "";
  let focus: NotificationFocus | undefined;
  if (target?.type === "permission" && target.permission_id) {
    focus = { anchor: "permission-" + target.permission_id };
  } else if (target?.type === "conversation") {
    // An interrupted turn has no answer to focus. Return to the latest page
    // even if the user is already reading older messages in this thread.
    focus = { anchor: "" };
    if (target.message_id)
      focus = {
        anchor: "message-" + target.message_id,
        cursor: item.message_cursor,
      };
    else if (target.artifact)
      focus = {
        anchor:
          "artifact-" + target.artifact.id + "-v" + target.artifact.version,
      };
  }
  return { task: "", thread, focus };
}
