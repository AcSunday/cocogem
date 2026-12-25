import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import type { Notification } from "../../api/notifications";
import { NotificationDrawer } from "./NotificationDrawer";

afterEach(cleanup);

const items: Notification[] = [
  {
    id: "n1",
    kind: "cat",
    title: "奶牛猫摇了摇尾巴",
    detail: "在总览被轻抚",
    source: "总览",
    workspace_id: "ws1",
    read: false,
    created_at: "2026-12-25T06:00:00Z",
  },
  {
    id: "n2",
    kind: "ok",
    title: "会话运行已完成",
    detail: "alpha",
    source: "会话",
    workspace_id: "ws1",
    thread_id: "th1",
    action_label: "查看会话",
    read: true,
    created_at: "2026-12-25T05:00:00Z",
  },
];

it("filters unread notifications and invokes mark read / clear / action callbacks", async () => {
  const user = userEvent.setup();
  const onMarkRead = vi.fn();
  const onMarkAllRead = vi.fn();
  const onClearAll = vi.fn();
  const onAction = vi.fn();
  render(
    <NotificationDrawer
      open
      items={items}
      unreadCount={1}
      onClose={() => {}}
      onMarkRead={onMarkRead}
      onMarkAllRead={onMarkAllRead}
      onClearAll={onClearAll}
      onAction={onAction}
    />,
  );
  expect(screen.getByText("奶牛猫摇了摇尾巴")).toBeVisible();
  expect(screen.getByText("会话运行已完成")).toBeVisible();

  await user.click(screen.getByRole("tab", { name: "未读 (1)" }));
  expect(screen.getByText("奶牛猫摇了摇尾巴")).toBeVisible();
  expect(screen.queryByText("会话运行已完成")).toBeNull();

  await user.click(screen.getByText("奶牛猫摇了摇尾巴"));
  expect(onMarkRead).toHaveBeenCalledWith("n1");

  await user.click(screen.getByRole("button", { name: "全部已读" }));
  expect(onMarkAllRead).toHaveBeenCalledTimes(1);

  await user.click(screen.getByRole("button", { name: "清空通知" }));
  expect(onClearAll).toHaveBeenCalledTimes(1);

  await user.click(screen.getByRole("tab", { name: "全部 (2)" }));
  await user.click(screen.getByRole("button", { name: "查看会话" }));
  expect(onAction).toHaveBeenCalledWith(items[1]);
});
