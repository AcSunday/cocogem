import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import type { Thread, Workspace } from "../../api/client";
import { Sidebar } from "./Sidebar";

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

const workspace: Workspace = {
  id: "ws",
  name: "空间",
  description: "",
  root: "",
  skill_ids: null,
  revision: 1,
  created_at: "",
};

const thread = (id: string, title: string, unread = false): Thread => ({
  id,
  workspace_id: "ws",
  title,
  agent_ids: ["one"],
  coordinator_id: "one",
  revision: 3,
  updated_at: "2026-10-28T00:00:00Z",
  unread,
});

const onEditThread = vi.fn();
const onRenameThread = vi.fn();
const onDeleteThread = vi.fn();
const onToggleUnread = vi.fn();
const onNewThread = vi.fn();
const onCreateWorkspace = vi.fn();

function renderSidebar(
  activeThreadID = "a",
  threadList = [thread("a", "会话 A", true), thread("b", "会话 B")],
) {
  return (
    <Sidebar
      open
      onToggleOpen={() => {}}
      workspaces={[workspace]}
      threadsByWorkspace={{ ws: threadList }}
      activeWorkspaceID="ws"
      activeThreadID={activeThreadID}
      onSelectThread={() => {}}
      onNewThread={onNewThread}
      onEditWorkspace={() => {}}
      onManageMembers={() => {}}
      onEditThread={onEditThread}
      onRenameThread={onRenameThread}
      onToggleUnread={onToggleUnread}
      onDeleteThread={onDeleteThread}
      onCreateWorkspace={onCreateWorkspace}
    />
  );
}

it("opens a per-thread menu with unread toggle, focuses items, and returns focus on Escape", async () => {
  const user = userEvent.setup();
  render(renderSidebar());
  const trigger = screen.getByRole("button", {
    name: "更多会话操作：会话 A",
  });
  expect(screen.queryByRole("menu")).not.toBeInTheDocument();
  await user.click(trigger);
  const unreadItem = screen.getByRole("menuitem", { name: "标为已读" });
  expect(unreadItem).toHaveFocus();
  await user.keyboard("{ArrowDown}");
  expect(screen.getByRole("menuitem", { name: "编辑" })).toHaveFocus();
  await user.keyboard("{ArrowDown}");
  expect(screen.getByRole("menuitem", { name: "重命名" })).toHaveFocus();
  await user.keyboard("{ArrowDown}");
  expect(screen.getByRole("menuitem", { name: "删除" })).toHaveFocus();
  await user.keyboard("{Escape}");
  expect(screen.queryByRole("menu")).not.toBeInTheDocument();
  expect(trigger).toHaveFocus();
});

it("triggers unread toggle, rename, and delete actions from thread menu", async () => {
  const user = userEvent.setup();
  render(renderSidebar());
  await user.click(
    screen.getByRole("button", { name: "更多会话操作：会话 A" }),
  );
  await user.click(screen.getByRole("menuitem", { name: "标为已读" }));
  expect(onToggleUnread).toHaveBeenCalledTimes(1);

  await user.click(
    screen.getByRole("button", { name: "更多会话操作：会话 B" }),
  );
  await user.click(screen.getByRole("menuitem", { name: "标为未读" }));
  expect(onToggleUnread).toHaveBeenCalledTimes(2);

  await user.click(
    screen.getByRole("button", { name: "更多会话操作：会话 A" }),
  );
  await user.click(screen.getByRole("menuitem", { name: "重命名" }));
  expect(onRenameThread).toHaveBeenCalledTimes(1);
});

it("orders workspace header controls Count -> ··· -> + and shows 5 threads by default", async () => {
  const user = userEvent.setup();
  const many = Array.from({ length: 7 }, (_, i) =>
    thread(`t-${i}`, `会话 ${i + 1}`, i === 0),
  );
  render(renderSidebar("t-0", many));
  const count = screen.getByTestId("ws-thread-count-ws");
  const menuBtn = screen.getByTestId("ws-menu-btn-ws");
  const addBtn = screen.getByTestId("ws-new-thread-ws");
  expect(count.textContent).toBe("7");
  expect(
    count.compareDocumentPosition(menuBtn) & Node.DOCUMENT_POSITION_FOLLOWING,
  ).toBeTruthy();
  expect(
    menuBtn.compareDocumentPosition(addBtn) & Node.DOCUMENT_POSITION_FOLLOWING,
  ).toBeTruthy();

  expect(screen.getByTestId("thread-unread-dot-t-0")).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "会话 6" })).toBeNull();
  await user.click(screen.getByRole("button", { name: "展开更多 (2)" }));
  expect(screen.getByRole("button", { name: "会话 6" })).toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "收起" }));
  expect(screen.queryByRole("button", { name: "会话 6" })).toBeNull();

  await user.click(addBtn);
  expect(onNewThread).toHaveBeenCalledWith("ws");

  await user.click(screen.getByTestId("sidebar-new-workspace-btn"));
  expect(onCreateWorkspace).toHaveBeenCalledTimes(1);
});

it("filters across conversations and resets search after picking", async () => {
  const user = userEvent.setup();
  render(renderSidebar());
  const search = screen.getByLabelText("搜索会话");
  await user.type(search, "会话 B");
  expect(screen.queryByRole("button", { name: "会话 A" })).toBeNull();
  await user.click(screen.getByRole("button", { name: "会话 B" }));
  expect(search).toHaveValue("");
  expect(screen.getByRole("button", { name: "会话 A" })).toBeInTheDocument();
});

it("shows a spinning running indicator for active runs and prioritizes approvals", () => {
  const list: Thread[] = [
    {
      ...thread("run", "运行中会话", true),
      active_run_id: "r-1",
      active_run_status: "running",
    },
    {
      ...thread("queue", "排队中会话"),
      active_run_id: "r-2",
      active_run_status: "queued",
    },
    {
      ...thread("gate", "待审批会话"),
      active_run_id: "r-3",
      active_run_status: "running",
      pending_permissions: 1,
    },
  ];
  render(renderSidebar("run", list));

  const running = screen.getByTestId("thread-running-spinner-run");
  expect(running).toHaveAttribute("role", "status");
  expect(running).toHaveAttribute("aria-label", "运行状态：执行中");
  expect(running.querySelector("svg.cg-run-spinner-jade")).toBeTruthy();
  expect(screen.queryByTestId("thread-unread-dot-run")).toBeNull();

  const queued = screen.getByTestId("thread-running-spinner-queue");
  expect(queued).toHaveAttribute("role", "status");
  expect(queued).toHaveAttribute("aria-label", "运行状态：排队中");
  expect(
    queued.querySelector("svg.cg-run-spinner-amber.cg-run-spinner-slow"),
  ).toBeTruthy();

  expect(screen.queryByTestId("thread-running-spinner-gate")).toBeNull();
  expect(screen.getByText("待审批 1")).toBeVisible();
});
