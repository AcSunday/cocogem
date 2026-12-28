import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { TaskCreateForm } from "./TaskCreateForm";

const { request } = vi.hoisted(() => ({ request: vi.fn() }));
vi.mock("../../api/http", async (original) => ({
  ...(await original<typeof import("../../api/http")>()),
  api: request,
}));
afterEach(() => {
  cleanup();
  request.mockReset();
});

it("keeps the saved task when launch fails and retries without creating another", async () => {
  let launches = 0;
  request.mockImplementation(async (path: string) => {
    if (path.endsWith("/agents")) return { items: [] };
    if (path.endsWith("/tasks"))
      return { task: { id: "task", workspace_id: "ws", thread_id: "" } };
    if (++launches === 1) throw new Error("CLI 暂时不可用");
    return { id: "run", thread_id: "thread" };
  });
  const done = vi.fn();
  const user = userEvent.setup();
  render(<TaskCreateForm workspaces={{ ws: "项目" }} onCreated={done} />);
  await user.type(screen.getByLabelText("任务标题"), "生成报告");
  await user.type(screen.getByLabelText("目标与交付要求"), "对照资料生成报告");
  await user.click(screen.getByRole("button", { name: "创建并开工" }));
  expect(await screen.findByRole("alert")).toHaveTextContent("任务已保存");
  await user.click(screen.getByRole("button", { name: "重试开始" }));
  await waitFor(() =>
    expect(done).toHaveBeenCalledWith(
      expect.objectContaining({
        task: { id: "task", workspace_id: "ws", thread_id: "" },
      }),
      { id: "run", thread_id: "thread" },
    ),
  );
  expect(
    request.mock.calls.filter(
      ([path]) => path === "/api/v1/workspaces/ws/tasks",
    ),
  ).toHaveLength(1);
});

it("selects a workspace cat owner pill and submits owner_member_id", async () => {
  request.mockImplementation(async (path: string) => {
    if (path.endsWith("/agents")) {
      return {
        items: [
          {
            id: "cat-maine",
            display_name: "缅因猫",
            avatar: "cat:maine",
            executor: "claude",
            disabled: false,
          },
          {
            id: "cat-orange",
            display_name: "橘猫",
            avatar: "cat:orange",
            executor: "codex",
            disabled: false,
          },
        ],
      };
    }
    if (path.endsWith("/tasks")) {
      return { task: { id: "task-1", workspace_id: "ws", thread_id: "" } };
    }
    return {};
  });
  const done = vi.fn();
  const user = userEvent.setup();
  render(<TaskCreateForm workspaces={{ ws: "项目" }} onCreated={done} />);

  const ownerGroup = screen.getByRole("group", { name: "任务负责人" });
  expect(ownerGroup).toBeVisible();
  const defaultPill = screen.getByRole("button", { name: "沿用空间默认成员" });
  expect(defaultPill).toHaveAttribute("aria-pressed", "true");

  const mainePill = await screen.findByRole("button", { name: "缅因猫" });
  await user.click(mainePill);
  expect(mainePill).toHaveAttribute("aria-pressed", "true");
  expect(defaultPill).toHaveAttribute("aria-pressed", "false");

  await user.type(screen.getByLabelText("任务标题"), "验证隔离钩子");
  await user.click(screen.getByRole("button", { name: "保存任务" }));

  await waitFor(() =>
    expect(request).toHaveBeenCalledWith(
      "/api/v1/workspaces/ws/tasks",
      "POST",
      expect.objectContaining({
        title: "验证隔离钩子",
        owner_member_id: "cat-maine",
        priority: 2,
      }),
    ),
  );
});

it("creates an inline task in the selected workspace without starting execution", async () => {
  const created = { task: { id: "new", workspace_id: "studio" } };
  request.mockImplementation(async (path: string) => {
    if (path.endsWith("/agents")) return { items: [] };
    if (path.endsWith("/tasks")) return created;
    throw new Error("Unexpected request " + path);
  });
  const done = vi.fn();
  const user = userEvent.setup();
  render(
    <TaskCreateForm
      inline
      workspaces={{ research: "研究室", studio: "像素引擎" }}
      workspaceID="research"
      onCreated={done}
    />,
  );
  await user.click(screen.getByRole("combobox", { name: "所属工作空间" }));
  await user.click(screen.getByRole("option", { name: "像素引擎" }));
  await user.type(screen.getByLabelText("任务标题"), "检查布局");
  await user.click(screen.getByRole("button", { name: "创建并打开" }));
  await waitFor(() => expect(done).toHaveBeenCalledWith(created, undefined));
  expect(request).toHaveBeenCalledWith(
    "/api/v1/workspaces/studio/tasks",
    "POST",
    expect.objectContaining({ title: "检查布局" }),
  );
  expect(request.mock.calls.some(([path]) => path.endsWith("/start"))).toBe(
    false,
  );
});
