import { act, cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { App } from "./App";

HTMLDialogElement.prototype.showModal = function () {
  this.setAttribute("open", "");
};
HTMLDialogElement.prototype.close = function () {
  this.removeAttribute("open");
};

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  history.replaceState({}, "", "/");
});

it("shares one task refresh between the visible list and navigation", async () => {
  history.replaceState({}, "", "/w/ws?view=tasks");
  let reads = 0;
  vi.stubGlobal("fetch", async (path: string) => {
    if (path === "/api/v1/system")
      return Response.json({
        models: [],
        roots: [],
        verified: {},
        limits: {},
        executors: [],
        csrf_token: "test",
      });
    if (path === "/api/v1/workspaces")
      return Response.json({ items: [{ id: "ws", name: "测试空间" }] });
    if (path === "/api/v1/tasks") {
      reads++;
      return Response.json({
        tasks: [],
        needs_attention: [],
        workspaces: { ws: "测试空间" },
      });
    }
    return Response.json({ items: [], unread_count: 0 });
  });
  vi.useFakeTimers();
  try {
    await act(async () => {
      render(<App />);
    });
    expect(screen.getByRole("heading", { name: "任务清单" })).toBeVisible();
    expect(reads).toBe(1);
    await act(() => vi.advanceTimersByTimeAsync(5000));
    expect(reads).toBe(2);
    await act(async () => {
      document.dispatchEvent(new Event("visibilitychange"));
    });
    expect(reads).toBe(3);
    await act(async () => {
      history.replaceState({}, "", "/w/ws");
      window.dispatchEvent(new PopStateEvent("popstate"));
    });
    await act(() => vi.advanceTimersByTimeAsync(4000));
    expect(reads).toBe(4);
  } finally {
    cleanup();
    vi.useRealTimers();
  }
});

it("keeps conversations under the Conversations tab when switching from Tasks or browser history", async () => {
  history.replaceState({}, "", "/w/ws/t/thread");
  const thread = {
    id: "thread",
    workspace_id: "ws",
    title: "导航检查",
    agent_ids: [],
    revision: 1,
  };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string) => {
      if (path === "/api/v1/system")
        return Response.json({
          models: [],
          roots: [],
          verified: {},
          limits: {},
          executors: [],
          csrf_token: "test",
        });
      if (path === "/api/v1/workspaces")
        return Response.json({ items: [{ id: "ws", name: "测试空间" }] });
      if (path.startsWith("/api/v1/workspaces/ws/threads"))
        return Response.json({ items: [thread] });
      if (path === "/api/v1/notifications")
        return Response.json({ items: [], unread_count: 0 });
      if (
        path.startsWith("/api/v1/threads/thread") &&
        !path.includes("artifacts")
      )
        return Response.json({
          thread,
          messages: { items: [] },
          runs: [],
          sources: [],
        });
      if (path === "/api/v1/tasks")
        return Response.json({
          tasks: [],
          needs_attention: [],
          workspaces: { ws: "测试空间" },
        });
      if (path.endsWith("/overview"))
        return Response.json({
          workspace: { id: "ws", name: "测试空间" },
          tasks: [],
          needs_attention: [],
        });
      return Response.json({ items: [] });
    }),
  );
  render(<App />);
  const user = userEvent.setup();
  expect(
    await screen.findByRole("heading", { name: "导航检查" }),
  ).toBeVisible();
  expect(
    screen.queryByRole("button", { name: /^成员 \d+$/ }),
  ).not.toBeInTheDocument();
  expect(screen.getByRole("button", { name: "打开协作面板" })).toBeVisible();

  const conversationsTab = screen.getByRole("tab", { name: "会话" });
  const tasksTab = screen.getByRole("tab", { name: "任务" });
  expect(conversationsTab).toHaveAttribute("aria-selected", "true");
  expect(tasksTab).toHaveAttribute("aria-selected", "false");
  expect(screen.getByRole("navigation", { name: "会话列表" })).toBeVisible();

  await user.click(tasksTab);
  expect(
    await screen.findByRole("heading", { name: "任务清单" }),
  ).toBeVisible();
  expect(tasksTab).toHaveAttribute("aria-selected", "true");
  expect(
    screen.queryByRole("navigation", { name: "会话列表" }),
  ).not.toBeInTheDocument();
  expect(
    screen.queryByRole("button", { name: /^成员 / }),
  ).not.toBeInTheDocument();
  expect(
    screen.queryByRole("button", { name: "打开协作面板" }),
  ).not.toBeInTheDocument();

  history.replaceState({}, "", "/w/ws/t/thread");
  window.dispatchEvent(new PopStateEvent("popstate"));
  expect(
    await screen.findByRole("heading", { name: "导航检查" }),
  ).toBeVisible();
  expect(conversationsTab).toHaveAttribute("aria-selected", "true");
  expect(tasksTab).toHaveAttribute("aria-selected", "false");
});

it("keeps cat petting and workspace switching ephemeral while persisting deliverable acceptance notifications", async () => {
  history.replaceState({}, "", "/w/ws1");
  const createdNotifications: Array<Record<string, unknown>> = [];
  const artifact = {
    id: "art-1",
    run_id: "run-1",
    thread_id: "thread-1",
    step_id: "step-1",
    title: "架构复核报告",
    type: "report",
    version: 1,
    body: "## 结论\n通过",
    feedback: "unreviewed",
    feedback_at: "",
    created_at: "2026-12-25T06:00:00Z",
    revision: 1,
    source_ids: [],
    findings: [],
    limitations: [],
  };
  const thread = {
    id: "thread-1",
    workspace_id: "ws1",
    title: "复核会话",
    agent_ids: ["cat-1"],
    revision: 1,
  };
  const agent = {
    id: "cat-1",
    workspace_id: "ws1",
    display_name: "奶牛猫",
    handle: "tuxedo",
    avatar: "cat:tuxedo",
    executor: "claude",
    model: "default",
    aliases: [],
    role_description: "",
    revision: 1,
    disabled: false,
  };

  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string, init?: RequestInit) => {
      const method = init?.method ?? "GET";
      if (path === "/api/v1/system")
        return Response.json({
          models: ["default"],
          roots: [],
          verified: {},
          limits: {},
          executors: [],
          csrf_token: "test",
        });
      if (path === "/api/v1/workspaces")
        return Response.json({
          items: [
            { id: "ws1", name: "第一空间", root: "/repo/one" },
            { id: "ws2", name: "第二空间", root: "/repo/two" },
          ],
        });
      if (path.endsWith("/agents")) return Response.json({ items: [agent] });
      if (path.startsWith("/api/v1/workspaces/ws1/threads"))
        return Response.json({ items: [thread], next_cursor: "" });
      if (path.startsWith("/api/v1/workspaces/ws2/threads"))
        return Response.json({ items: [], next_cursor: "" });
      if (path.startsWith("/api/v1/notifications") && method === "GET")
        return Response.json({
          items: createdNotifications.map((n, idx) => ({
            id: `persisted-${idx}`,
            read: false,
            created_at: "2026-12-25T06:05:00Z",
            ...n,
          })),
          unread_count: createdNotifications.length,
        });
      if (path === "/api/v1/notifications" && method === "POST") {
        const body = JSON.parse(String(init?.body ?? "{}")) as Record<
          string,
          unknown
        >;
        createdNotifications.push(body);
        return Response.json({
          id: `persisted-${createdNotifications.length}`,
          read: false,
          created_at: "2026-12-25T06:05:00Z",
          ...body,
        });
      }
      if (path.endsWith("/overview"))
        return Response.json({
          workspace: { id: "ws1", name: "第一空间" },
          tasks: [],
          needs_attention: [],
        });
      if (path.startsWith("/api/v1/threads/thread-1?"))
        return Response.json({
          thread,
          messages: { items: [], next_cursor: "" },
          runs: [],
          sources: [],
        });
      if (path === "/api/v1/threads/thread-1/artifacts")
        return Response.json({ items: [artifact] });
      if (path === "/api/v1/artifacts/art-1/versions/1" && method === "PATCH") {
        artifact.feedback = "accepted";
        artifact.revision += 1;
        // The feedback write updates Notify. Posting a second copy from
        // the browser would produce a duplicate in this fixture.
        createdNotifications.push({
          kind: "gem",
          event_type: "conversation_accepted",
          title: "已验收并凝结宝石",
          detail: artifact.title,
          source: "会话",
          workspace_id: "ws1",
          thread_id: "thread-1",
          action_label: "查看成果",
          target: {
            type: "conversation",
            artifact: { id: artifact.id, version: artifact.version },
          },
        });
        return Response.json(artifact);
      }
      return Response.json({ items: [] });
    }),
  );

  render(<App />);
  const user = userEvent.setup();

  // 1. Petting a cat shows the exact Demo ephemeral toast, never persists a notification, and clicking dismisses without opening drawer.
  const catBtn = await screen.findByRole("button", { name: "奶牛猫" });
  await user.click(catBtn);
  const toastStack = screen.getByTestId("toast-stack");
  expect(toastStack).toHaveTextContent("摸了摸奶牛猫");
  expect(toastStack).toHaveTextContent("呼噜呼噜，好感度与专注力 +1");
  expect(createdNotifications).toHaveLength(0);

  await user.click(within(toastStack).getByText("摸了摸奶牛猫"));
  expect(screen.queryByTestId("toast-stack")).toBeNull();
  expect(screen.queryByTestId("notification-drawer")).toBeNull();

  await user.click(screen.getByTestId("notif-bell-btn"));
  const drawer = screen.getByTestId("notification-drawer");
  expect(drawer).not.toHaveTextContent("摸了摸奶牛猫");
  await user.click(screen.getByRole("button", { name: "关闭通知中心" }));

  // 2. CommandPalette renders glowing .cg-ws-dot and supports ArrowDown / Enter keyboard navigation.
  await user.click(screen.getByRole("button", { name: "快速跳转" }));
  const paletteDialog = screen.getByRole("dialog", { name: "快速跳转" });
  expect(paletteDialog.querySelectorAll(".cg-ws-dot")).toHaveLength(2);
  const searchInput =
    within(paletteDialog).getByPlaceholderText(
      "搜索工作空间、协作会话、任务或视图…",
    );
  await user.type(searchInput, "第二空间");
  await user.keyboard("{Enter}");
  expect(location.pathname).toBe("/w/ws2");
  expect(screen.getByTestId("toast-stack")).toHaveTextContent(
    "已切换至「第二空间」",
  );
  expect(createdNotifications).toHaveLength(0);
  await user.click(screen.getByRole("button", { name: "关闭通知" }));

  // 3. Accepting a deliverable triggers gem burst, creates a persistent gem notification, and clicking its toast opens the drawer.
  history.pushState({}, "", "/w/ws1/t/thread-1");
  window.dispatchEvent(new PopStateEvent("popstate"));
  await screen.findByRole("heading", { name: "复核会话" });
  await user.click(screen.getByRole("button", { name: "打开协作面板" }));
  await user.click(await screen.findByRole("button", { name: /架构复核报告/ }));
  await user.click(await screen.findByRole("button", { name: "接受" }));

  expect(
    await screen.findByText(/已凝结交付宝石 · 架构复核报告/),
  ).toBeVisible();
  expect(createdNotifications).toHaveLength(1);
  expect(createdNotifications[0]).toMatchObject({
    kind: "gem",
    event_type: "conversation_accepted",
    title: "已验收并凝结宝石",
    detail: "架构复核报告",
  });
  await user.click(screen.getByRole("button", { name: "关闭窗口" }));
  expect(screen.queryByRole("dialog", { name: artifact.title })).toBeNull();
  const gemToast = screen.getByTestId("toast-stack");
  expect(gemToast).toHaveTextContent("已验收并凝结宝石");
  await user.click(within(gemToast).getByText("已验收并凝结宝石"));
  expect(await screen.findByTestId("notification-drawer")).toHaveTextContent(
    "已验收并凝结宝石",
  );
  await user.click(screen.getByRole("button", { name: "查看成果" }));
  expect(location.hash).toBe("#artifact-art-1-v1");
  expect(
    await screen.findByRole("dialog", { name: artifact.title }),
  ).toBeVisible();
});
