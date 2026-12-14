import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import type { ProjectOverview, Thread, Workspace } from "../../api/client";
import { ProjectHome } from "./ProjectHome";

const { request } = vi.hoisted(() => ({ request: vi.fn() }));
vi.mock("../../api/http", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../api/http")>()),
  api: request,
}));

afterEach(() => {
  cleanup();
  request.mockReset();
  vi.unstubAllGlobals();
});

function stubViewport(initiallyCompact: boolean) {
  let matches = initiallyCompact;
  const listeners = new Set<() => void>();
  const media = {
    get matches() {
      return matches;
    },
    media: "(max-width: 700px)",
    onchange: null,
    addEventListener: (_: string, listener: () => void) => {
      listeners.add(listener);
    },
    removeEventListener: (_: string, listener: () => void) => {
      listeners.delete(listener);
    },
    addListener: (listener: () => void) => {
      listeners.add(listener);
    },
    removeListener: (listener: () => void) => {
      listeners.delete(listener);
    },
    dispatchEvent: () => true,
  };
  vi.stubGlobal("matchMedia", () => media);
  return {
    set(next: boolean) {
      matches = next;
      act(() => listeners.forEach((listener) => listener()));
    },
  };
}

const workspace = {
  id: "project",
  name: "订单系统",
  description: "兼容已有客户端",
  root: "",
  revision: 1,
  created_at: "2026-11-04T00:00:00Z",
  skill_ids: [],
} as Workspace;

const threads = [
  {
    id: "a",
    title: "发布说明",
    pending_permissions: 1,
    updated_at: workspace.created_at,
  },
  {
    id: "b",
    title: "整理周报",
    open_questions: 1,
    updated_at: workspace.created_at,
  },
  { id: "c", title: "最近讨论", updated_at: workspace.created_at },
] as Thread[];
const onThread = vi.fn();
const home = {
  threads,
  onThread,
  onOpenNav: vi.fn(),
  children: <textarea aria-label="输入问题" />,
};

it("keeps the main welcome surface and adds a small linked summary", async () => {
  request.mockResolvedValue({
    workspace,
    tasks: [
      { task: { status: "active" } },
      { task: { status: "waiting" } },
      { task: { status: "completed" } },
    ],
    needs_attention: [
      { id: "question", task_id: "waiting", task_revision: 1, status: "open" },
    ],
  } as unknown as ProjectOverview);
  const openTasks = vi.fn();
  const edit = vi.fn();
  const user = userEvent.setup();
  render(
    <ProjectHome
      {...home}
      workspace={workspace}
      members={3}
      onCreate={() => {}}
      onPick={() => {}}
      onOpenTasks={openTasks}
      onEditWorkspace={edit}
    />,
  );
  expect(
    await screen.findByRole("heading", { name: "把问题交给一个团队。" }),
  ).toBeVisible();
  expect(
    screen.getByRole("button", { name: /研究多 Agent 协作的适用场景/ }),
  ).toBeVisible();
  await user.tab();
  expect(screen.getByLabelText("输入问题")).toHaveFocus();
  await user.tab();
  expect(screen.getByRole("button", { name: /比较自己实现/ })).toHaveFocus();
  expect(screen.getByText("2")).toBeVisible();
  expect(screen.getByText(/需要你/)).toBeVisible();
  await waitFor(() => expect(request).toHaveBeenCalled());
  await user.click(screen.getByRole("button", { name: "打开任务清单" }));
  expect(openTasks).toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "编辑项目" }));
  expect(edit).toHaveBeenCalled();
});

it("filters pending and recent conversations on mobile and restores the desktop summary", async () => {
  const viewport = stubViewport(true);
  request.mockResolvedValue({
    workspace,
    tasks: [{ task: { status: "active" } }],
    needs_attention: [],
  } as unknown as ProjectOverview);
  render(
    <ProjectHome
      {...home}
      workspace={workspace}
      members={3}
      onCreate={() => {}}
      onPick={() => {}}
      onOpenTasks={() => {}}
      onEditWorkspace={() => {}}
    />,
  );
  expect(
    await screen.findByRole("heading", { name: "订单系统" }),
  ).toBeVisible();
  expect(
    screen.queryByRole("region", { name: "项目摘要" }),
  ).not.toBeInTheDocument();
  expect(screen.queryByText("项目摘要")).not.toBeInTheDocument();
  expect(
    screen.queryByRole("button", { name: "打开任务清单" }),
  ).not.toBeInTheDocument();
  expect(
    screen.queryByRole("button", { name: "编辑项目" }),
  ).not.toBeInTheDocument();
  const user = userEvent.setup();
  expect(await screen.findByText(/1 个未完成/)).toBeVisible();
  expect(screen.getByText("整理周报")).toBeVisible();
  expect(screen.getByText("最近讨论")).toBeVisible();
  await user.type(screen.getByRole("searchbox"), "发布");
  expect(screen.queryByText("整理周报")).toBeNull();
  expect(screen.queryByText("最近讨论")).toBeNull();
  await user.click(screen.getByText("发布说明"));
  expect(onThread).toHaveBeenCalledWith("a");

  viewport.set(false);
  const summary = await screen.findByRole("region", { name: "项目摘要" });
  expect(summary).toBeVisible();
  expect(screen.getByRole("button", { name: "打开任务清单" })).toBeVisible();
  await waitFor(() =>
    expect(request).toHaveBeenCalledWith("/api/v1/workspaces/project/overview"),
  );
});
