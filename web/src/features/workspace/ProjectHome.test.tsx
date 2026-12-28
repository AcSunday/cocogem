import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import type { Agent, Thread, Workspace } from "../../api/client";
import { ProjectHome } from "./ProjectHome";

const workspace: Workspace = {
  id: "project",
  name: "订单系统",
  description: "跟踪订单相关任务",
  root: "/repo",
  skill_ids: null,
  revision: 1,
  created_at: "",
};

const crew: Agent[] = [
  {
    id: "a1",
    workspace_id: "project",
    display_name: "奶牛猫",
    handle: "tuxedo",
    avatar: "cat:tuxedo",
    executor: "claude",
    model: "default",
    aliases: [],
    role_description: "",
    revision: 1,
    disabled: false,
  },
];

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

it("keeps the welcome surface, mounts workspace selector above composer, and links summary", async () => {
  const latest: Thread = {
    id: "recent",
    title: "跟进",
    workspace_id: "project",
    revision: 1,
    agent_ids: [],
    coordinator_id: "a1",
    updated_at: "",
  };
  const gate = {
    ...latest,
    id: "approval",
    workspace_id: "other",
    pending_permissions: 2,
    title: "权限请求",
  };
  const openThread = vi.fn(),
    openTask = vi.fn(),
    pick = vi.fn();
  const openTasks = vi.fn();
  const edit = vi.fn();
  const petCat = vi.fn();
  const user = userEvent.setup();
  render(
    <ProjectHome
      workspace={workspace}
      workspaces={[workspace]}
      onSelectWorkspace={() => {}}
      crew={crew}
      onCreate={() => {}}
      onPick={pick}
      threads={[latest]}
      pending={[gate]}
      reviews={[{ id: "delivery", workspaceID: "other", title: "验收" }]}
      activeCount={2}
      onOpenThread={openThread}
      onOpenTask={openTask}
      onQuickCreate={vi.fn()}
      onOpenTasks={openTasks}
      onEditWorkspace={edit}
      onPetCat={petCat}
    >
      <textarea aria-label="输入问题" />
    </ProjectHome>,
  );
  expect(
    await screen.findByRole("heading", { name: "把问题交给一个团队。" }),
  ).toBeVisible();
  expect(screen.getByRole("button", { name: "选择工作空间" })).toBeVisible();
  const catBtn = screen.getByRole("button", { name: "奶牛猫" });
  await user.click(catBtn);
  expect(petCat).toHaveBeenCalledWith(crew[0]);
  expect(catBtn.querySelector('[class*="purrRipple"]')).toBeNull();
  await user.click(screen.getByRole("button", { name: /高风险门禁/ }));
  expect(openThread).toHaveBeenCalledWith("other", "approval");
  await user.click(screen.getByRole("button", { name: /待验收交付/ }));
  expect(openTask).toHaveBeenCalledWith("other", "delivery");
  await user.click(screen.getByRole("button", { name: /当前项目推进中/ }));
  expect(openThread).toHaveBeenCalledWith("project", "recent");
  await user.click(screen.getByRole("button", { name: /起草一份/ }));
  expect(pick).toHaveBeenCalledWith(expect.stringContaining("最小 diff"), true);
  await user.click(screen.getByRole("button", { name: "选择工作空间" }));
  await user.click(screen.getByRole("menuitem", { name: "编辑项目" }));
  expect(edit).toHaveBeenCalled();
});

it("counts a decision once, opens its child permission, and keeps result links separate", async () => {
  const { indexTasks } = await import("../shell/useTaskIndex");
  const root = {
    task: {
      id: "root",
      title: "改善库存",
      workspace_id: "project",
      priority: 3,
    },
    revision: { goal: "改善库存" },
    progress: {
      phase: "needs_answer",
      decisions: 2,
      action: { kind: "authorize", task_id: "sub", thread_id: "thread" },
      results: [
        {
          task_id: "sub",
          kind: "pr",
          status: "open",
          title: "stock",
          url: "https://example.org/stock/pull/3",
          pr_number: 3,
        },
      ],
    },
  };
  const child = {
    task: {
      id: "sub",
      root_task_id: "root",
      parent_id: "root",
      thread_id: "thread",
      workspace_id: "project",
    },
    pending_permissions: 1,
  };
  const { decisions, reviews, taskGateThreads } = indexTasks({
    tasks: [root, child],
  } as unknown as Parameters<typeof indexTasks>[0]);
  expect(decisions).toHaveLength(1);
  expect(reviews).toHaveLength(0);
  expect(taskGateThreads.has("thread")).toBe(true);
  const onOpenThread = vi.fn();
  render(
    <ProjectHome
      workspace={workspace}
      workspaces={[workspace]}
      crew={crew}
      threads={[]}
      pending={[]}
      decisions={decisions}
      reviews={reviews}
      activeCount={0}
      onSelectWorkspace={vi.fn()}
      onCreate={vi.fn()}
      onQuickCreate={vi.fn()}
      onPick={vi.fn()}
      onOpenTasks={vi.fn()}
      onOpenThread={onOpenThread}
      onOpenTask={vi.fn()}
      onEditWorkspace={vi.fn()}
      onPetCat={vi.fn()}
    >
      <textarea />
    </ProjectHome>,
  );
  const button = screen.getByRole("button", { name: /需要你决定/ });
  expect(button).toHaveTextContent("P0 · 改善库存");
  expect(button).toHaveTextContent("另 1 项");
  expect(button).toHaveTextContent("去审批");
  expect(
    screen.getByRole("link", { name: "stock #3" }).closest("button"),
  ).toBeNull();
  await userEvent.setup().click(button);
  expect(onOpenThread).toHaveBeenCalledWith("project", "thread");
});
