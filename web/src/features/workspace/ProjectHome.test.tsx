import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import {
  getWorkspaceOverview,
  type Agent,
  type ProjectOverview,
  type Workspace,
} from "../../api/client";
import { ProjectHome } from "./ProjectHome";

vi.mock("../../api/client", async () => {
  const actual = await vi.importActual<typeof import("../../api/client")>(
    "../../api/client",
  );
  return { ...actual, getWorkspaceOverview: vi.fn() };
});

const request = vi.mocked(getWorkspaceOverview);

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
  const petCat = vi.fn();
  const user = userEvent.setup();
  render(
    <ProjectHome
      workspace={workspace}
      workspaces={[workspace]}
      onSelectWorkspace={() => {}}
      crew={crew}
      onCreate={() => {}}
      onPick={() => {}}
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
  expect(
    screen.getByRole("button", { name: "选择工作空间" }),
  ).toBeVisible();
  const catBtn = screen.getByRole("button", { name: "奶牛猫" });
  await user.click(catBtn);
  expect(petCat).toHaveBeenCalledWith(crew[0]);
  expect(catBtn.querySelector('[class*="purrRipple"]')).toBeNull();
  await waitFor(() => expect(request).toHaveBeenCalled());
  expect(screen.getByText(/需要你/)).toBeVisible();
  await user.click(screen.getByRole("button", { name: /打开任务清单/ }));
  expect(openTasks).toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "编辑项目" }));
  expect(edit).toHaveBeenCalled();
});
