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
