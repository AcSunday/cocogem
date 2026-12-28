import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import type { Notification } from "../../api/notifications";
import { setLanguage } from "../../lib/i18n";
import { NotificationDrawer } from "./NotificationDrawer";

afterEach(() => {
  cleanup();
  setLanguage("zh-CN");
});

const items: Notification[] = [
  {
    id: "n1",
    kind: "gem",
    title: "已验收并凝结宝石",
    detail: "A2A 断点恢复报告",
    source: "交付验收",
    workspace_id: "ws1",
    thread_id: "th1",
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
  {
    id: "n3",
    kind: "warn",
    title: "需要处理高风险授权",
    detail: "git push",
    source: "",
    read: true,
    created_at: "2026-12-25T04:00:00Z",
  },
];

it("filters unread notifications, omits empty card footers, and invokes mark read / clear / action callbacks", async () => {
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
  expect(screen.getByText("已验收并凝结宝石")).toBeVisible();
  expect(screen.getByText("会话运行已完成")).toBeVisible();
  expect(screen.getByText("需要处理高风险授权")).toBeVisible();

  const cards = screen.getAllByRole("article");
  expect(cards).toHaveLength(3);
  // Card n3 has neither source nor action IDs, so no footer button is rendered inside it.
  expect(cards[2].querySelector("button")).toBeNull();

  await user.click(screen.getByRole("tab", { name: "未读 (1)" }));
  expect(screen.getByText("已验收并凝结宝石")).toBeVisible();
  expect(screen.queryByText("会话运行已完成")).toBeNull();

  await user.click(screen.getByText("已验收并凝结宝石"));
  expect(onMarkRead).toHaveBeenCalledWith("n1");

  await user.click(screen.getByRole("button", { name: "全部已读" }));
  expect(onMarkAllRead).toHaveBeenCalledTimes(1);

  await user.click(screen.getByRole("button", { name: "清空通知" }));
  expect(onClearAll).toHaveBeenCalledTimes(1);

  await user.click(screen.getByRole("tab", { name: "全部 (3)" }));
  await user.click(screen.getByRole("button", { name: "查看会话" }));
  expect(onAction).toHaveBeenCalledWith(items[1]);
});

it("labels an earlier delivery and only offers the current task", async () => {
  const user = userEvent.setup();
  const onAction = vi.fn();
  const previous: Notification = {
    ...items[0],
    task_id: "task",
    previous: true,
    event_type: "task_delivered",
    target: { type: "task", pr_number: 11 },
    action_label: "查看成果",
  };
  render(
    <NotificationDrawer
      open
      items={[previous]}
      unreadCount={1}
      onClose={vi.fn()}
      onMarkRead={vi.fn()}
      onMarkAllRead={vi.fn()}
      onClearAll={vi.fn()}
      onAction={onAction}
    />,
  );
  expect(screen.getByText("历史版本")).toBeVisible();
  expect(screen.queryByRole("button", { name: "查看成果" })).toBeNull();
  screen.getByRole("button", { name: "查看当前任务" }).focus();
  await user.keyboard("{Enter}");
  expect(onAction).toHaveBeenCalledWith(previous);
});

it("localizes the decision and advice while preserving its project label", () => {
  setLanguage("en");
  const failed: Notification = {
    ...items[0],
    kind: "warn",
    title: "已验收，合并待确认",
    event_type: "task_merge_failed",
    detail: "核对库存 · PR #12 · 请核对远端合并状态后再继续",
    target: { type: "task", pr_number: 12 },
    action_label: "查看原因",
  };
  render(
    <NotificationDrawer
      open
      items={[failed]}
      unreadCount={1}
      onClose={vi.fn()}
      onMarkRead={vi.fn()}
      onMarkAllRead={vi.fn()}
      onClearAll={vi.fn()}
      onAction={vi.fn()}
    />,
  );
  expect(screen.getByText("Accepted, check the merge")).toBeVisible();
  expect(
    screen.getByText(
      "核对库存 · PR #12 · Check the remote merge status before continuing.",
    ),
  ).toBeVisible();
  expect(screen.getByRole("button", { name: "View reason" })).toBeVisible();
});

it("translates only system advice and the structured local delivery marker", () => {
  setLanguage("en");
  const local: Notification = {
    ...items[0],
    kind: "warn",
    title: "交付需要核对",
    event_type: "task_blocked",
    detail: "论文试验 · 独立验证的证据还不完整",
    target: { type: "task", local_only: true },
  };
  render(
    <NotificationDrawer
      open
      items={[local]}
      unreadCount={1}
      onClose={vi.fn()}
      onMarkRead={vi.fn()}
      onMarkAllRead={vi.fn()}
      onClearAll={vi.fn()}
      onAction={vi.fn()}
    />,
  );
  expect(
    screen.getByText(
      "论文试验 · Independent verification is incomplete. · Local only, no PR",
    ),
  ).toBeVisible();
});
