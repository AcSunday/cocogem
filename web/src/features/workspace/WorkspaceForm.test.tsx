import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { System } from "../../api/client";
import { WorkspaceForm } from "./WorkspaceForm";

HTMLDialogElement.prototype.showModal = function () {
  this.setAttribute("open", "");
};
HTMLDialogElement.prototype.close = function () {
  this.removeAttribute("open");
};
beforeEach(() => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => Response.json({ items: [] })),
  );
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const system: System = {
  models: ["default"],
  executors: [],
  roots: [],
  model_status: "not_configured",
  search_status: "not_configured",
  verified: {},
  csrf_token: "test",
  limits: {},
};

it("saves a workspace without an extra data-sharing confirmation", async () => {
  const save = vi.fn().mockResolvedValue(undefined);
  render(<WorkspaceForm system={system} close={() => {}} save={save} />);
  const user = userEvent.setup();
  await user.type(screen.getByLabelText("名称"), "我的研究室");
  await user.click(screen.getByRole("button", { name: "保存工作空间" }));
  expect(save).toHaveBeenCalledWith(
    expect.objectContaining({ name: "我的研究室" }),
  );
  expect(save.mock.calls[0][0]).not.toHaveProperty("consent_version");
  expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();
});

it("omits shared skill controls and never sends skill_ids on create or edit", async () => {
  const save = vi.fn().mockResolvedValue(undefined);
  const systemWithSkills: System = {
    ...system,
    skills: [
      {
        id: "task-handoff",
        name: "task-handoff",
        description: "选择符合条件的成员并交接任务。",
        version: "version-one",
      },
      {
        id: "independent-review",
        name: "independent-review",
        description: "由非作者独立复核证据。",
        version: "version-two",
      },
    ],
  };
  const { rerender } = render(
    <WorkspaceForm system={systemWithSkills} close={() => {}} save={save} />,
  );
  const user = userEvent.setup();
  expect(screen.queryByText("共享协作技能")).toBeNull();
  expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();
  await user.type(screen.getByLabelText("名称"), "全局技能空间");
  await user.click(screen.getByRole("button", { name: "保存工作空间" }));
  expect(save).toHaveBeenCalledOnce();
  expect(save.mock.calls[0][0]).not.toHaveProperty("skill_ids");

  save.mockClear();
  rerender(
    <WorkspaceForm
      key="edit"
      current={{
        id: "workspace",
        name: "旧空间",
        description: "",
        root: "",
        revision: 2,
        created_at: "",
        skill_ids: ["task-handoff"],
      }}
      system={systemWithSkills}
      close={() => {}}
      save={save}
    />,
  );
  expect(screen.queryByText("共享协作技能")).toBeNull();
  expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "保存工作空间" }));
  expect(save).toHaveBeenCalledOnce();
  expect(save.mock.calls[0][0]).not.toHaveProperty("skill_ids");
});

it("keeps workspace details without any permission or budget editor", async () => {
  const save = vi.fn().mockResolvedValue(undefined);
  render(
    <WorkspaceForm
      current={{
        id: "workspace",
        name: "权限项目",
        description: "",
        root: "",
        revision: 1,
        created_at: "",
        skill_ids: [],
      }}
      system={system}
      close={() => {}}
      save={save}
    />,
  );
  // Section 5.2: the whole permission/budget/grants card is gone from the
  // workspace dialog; name, description and directory stay editable.
  expect(screen.queryByRole("heading", { name: "权限与预算" })).toBeNull();
  expect(screen.queryByRole("heading", { name: "执行权限模式" })).toBeNull();
  expect(screen.queryByRole("heading", { name: "持续授权" })).toBeNull();
  expect(
    screen.queryByRole("heading", { name: "新根任务默认预算" }),
  ).toBeNull();
  expect(
    screen.queryByRole("radiogroup", { name: "执行权限模式" }),
  ).toBeNull();
  expect(screen.queryByText(/权限、持续授权/)).toBeNull();
  expect(screen.getByLabelText("名称")).toHaveValue("权限项目");
  expect(screen.getByLabelText("说明")).toBeVisible();
  expect(screen.getByRole("button", { name: "保存工作空间" })).toBeEnabled();
});

it("accepts a local directory path even when no startup directories are configured", async () => {
  const save = vi.fn().mockResolvedValue(undefined);
  render(<WorkspaceForm system={system} close={() => {}} save={save} />);
  const user = userEvent.setup();
  await user.type(screen.getByLabelText("名称"), "本地项目");
  await user.click(screen.getByRole("combobox", { name: "本地资料目录" }));
  await user.click(screen.getByRole("option", { name: "输入目录路径…" }));
  await user.type(
    screen.getByLabelText("目录路径"),
    "/Users/example/中文 项目",
  );
  await user.click(screen.getByRole("button", { name: "保存工作空间" }));
  expect(save).toHaveBeenCalledWith(
    expect.objectContaining({ root: "/Users/example/中文 项目" }),
  );
  await user.click(screen.getByRole("combobox", { name: "本地资料目录" }));
  await user.click(screen.getByRole("option", { name: "暂不绑定" }));
  await user.click(screen.getByRole("button", { name: "保存工作空间" }));
  expect(save).toHaveBeenLastCalledWith(expect.objectContaining({ root: "" }));
});

it("retains a previously saved custom path and keeps it after a failed save", async () => {
  const save = vi.fn().mockRejectedValue(new Error("目录不存在或无法访问"));
  render(
    <WorkspaceForm
      current={{
        id: "ws",
        name: "现有项目",
        description: "",
        root: "/existing/project",
        revision: 2,
        created_at: "",
        skill_ids: null,
      }}
      system={system}
      close={() => {}}
      save={save}
    />,
  );
  const user = userEvent.setup();
  expect(screen.getByLabelText("目录路径")).toHaveValue("/existing/project");
  await user.clear(screen.getByLabelText("目录路径"));
  await user.type(screen.getByLabelText("目录路径"), "/missing/project");
  await user.click(screen.getByRole("button", { name: "保存工作空间" }));
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "目录不存在或无法访问",
  );
  expect(screen.getByLabelText("目录路径")).toHaveValue("/missing/project");
  expect(screen.getByLabelText("名称")).toHaveValue("现有项目");
});

it("browses without saving, keeps the original binding on cancel and saves the chosen folder", async () => {
  const save = vi.fn().mockResolvedValue(undefined);
  vi.stubGlobal(
    "fetch",
    vi.fn(async () =>
      Response.json({
        path: "/public/selected",
        parent: "/public",
        items: [],
        truncated: false,
      }),
    ),
  );
  render(<WorkspaceForm system={system} close={() => {}} save={save} />);
  const user = userEvent.setup();
  await user.type(screen.getByLabelText("名称"), "图形选择目录");
  await user.click(screen.getByRole("button", { name: "浏览目录" }));
  await screen.findByText("没有可选的子目录");
  expect(screen.getByRole("button", { name: "保存工作空间" })).toBeDisabled();
  await user.click(screen.getByRole("button", { name: "取消选择" }));
  expect(screen.getByRole("combobox", { name: "本地资料目录" })).toHaveValue(
    "",
  );
  expect(screen.getByRole("button", { name: "浏览目录" })).toHaveFocus();
  expect(save).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "浏览目录" }));
  await screen.findByText("没有可选的子目录");
  await user.click(screen.getByRole("button", { name: "选择此目录" }));
  expect(
    screen.queryByRole("region", { name: "选择本机目录" }),
  ).not.toBeInTheDocument();
  expect(screen.getByLabelText("目录路径")).toHaveValue("/public/selected");
  expect(save).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "保存工作空间" }));
  expect(save).toHaveBeenCalledWith(
    expect.objectContaining({ root: "/public/selected" }),
  );
});
