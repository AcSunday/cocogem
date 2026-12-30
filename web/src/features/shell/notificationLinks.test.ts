import { describe, expect, it } from "vitest";
import type { Notification } from "../../api/notifications";
import {
  notificationDestination,
  readNotificationFocus,
} from "./notificationLinks";

const base: Notification = {
  id: "n",
  kind: "ok",
  title: "Result",
  detail: "",
  source: "",
  read: false,
  created_at: "",
  workspace_id: "workspace",
  task_id: "child",
  thread_id: "thread",
};

describe("notification destinations", () => {
  it("routes both old and typed task results to tasks, including a specific child question", () => {
    expect(notificationDestination(base)).toMatchObject({
      task: "child",
      thread: "",
    });
    expect(
      notificationDestination({
        ...base,
        target: { type: "task", message_id: "reply" },
      }),
    ).toMatchObject({
      task: "child",
      thread: "",
      focus: { anchor: "deliverables" },
    });
    expect(
      notificationDestination({
        ...base,
        target: { type: "question", question_id: "q" },
      }),
    ).toMatchObject({
      task: "child",
      thread: "",
      focus: { anchor: "question-q" },
    });
    expect(
      notificationDestination({
        ...base,
        target: { type: "task", pr_number: 7 },
      }).focus?.anchor,
    ).toBe("task-pr");
    expect(
      notificationDestination({
        ...base,
        previous: true,
        target: { type: "task", pr_number: 7 },
      }).focus?.anchor,
    ).toBe("task-summary");
  });

  it("opens the exact reply page, artifact version or permission request despite a linked task", () => {
    expect(
      notificationDestination({
        ...base,
        target: { type: "permission", permission_id: "p" },
      }),
    ).toMatchObject({
      task: "",
      thread: "thread",
      focus: { anchor: "permission-p" },
    });
    const reply = notificationDestination({
      ...base,
      message_cursor: "cursor",
      target: { type: "conversation", message_id: "m" },
    });
    expect(reply).toMatchObject({
      task: "",
      thread: "thread",
      focus: { anchor: "message-m", cursor: "cursor" },
    });
    expect(readNotificationFocus("#message-m", "?cursor=cursor")).toEqual(
      reply.focus,
    );
    expect(
      notificationDestination({
        ...base,
        target: { type: "conversation", artifact: { id: "a", version: 3 } },
      }).focus?.anchor,
    ).toBe("artifact-a-v3");
    expect(readNotificationFocus("#unknown", "?cursor=cursor")).toBeUndefined();
    expect(
      readNotificationFocus("#deliverables", "?cursor=cursor")?.cursor,
    ).toBeUndefined();
    expect(
      readNotificationFocus("#delivery-receipt", "")?.anchor,
    ).toBe("delivery-receipt");
    for (const event_type of ["task_merge_failed", "task_apply_failed"] as const) {
      expect(
        notificationDestination({
          ...base,
          task_id: "task-1",
          event_type,
          target: { type: "task", pr_number: 12 },
        }),
      ).toEqual({
        task: "task-1",
        thread: "",
        focus: { anchor: "delivery-receipt" },
      });
    }
  });
});
