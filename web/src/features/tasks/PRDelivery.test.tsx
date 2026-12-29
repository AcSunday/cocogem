import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { Settings, System, TaskPRState } from "../../api/client";
import { SettingsPage } from "../settings/SettingsPage";
import { WorkspaceForm } from "../workspace/WorkspaceForm";
import { TaskBoardPage } from "./TaskBoardPage";
import { TaskPRPanel } from "./TaskPRPanel";
import { TaskAcceptanceDialog } from "./TaskAcceptanceDialog";

HTMLDialogElement.prototype.showModal = function () {
  this.setAttribute("open", "");
};
HTMLDialogElement.prototype.close = function () {
  this.removeAttribute("open");
};

const baseSystem: System = {
  models: ["default"],
  executors: [],
  roots: ["/repo/app"],
  model_status: "configured",
  search_status: "not_configured",
  verified: {},
  csrf_token: "test",
  limits: {},
};

const baseSettings: Settings = {
  revision: 3,
  default_coordinator_id: "",
  auto_apply_on_accept: true,
  auto_commit_on_accept: true,
  pr_delivery_policy: {
    auto_push_on_qa_pass: false,
    pr_draft: true,
    on_accept_action: "mark_complete_only",
    merge_strategy: "squash",
  },
  skill_ids: null,
};

beforeEach(() => {
  sessionStorage.clear();
  localStorage.clear();
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

it("patches pr_delivery_policy via field-merge in Settings -> Collaboration", async () => {
  const saveSettings = vi.fn(async (patch) => ({
    ...baseSettings,
    ...patch,
    revision: baseSettings.revision + 1,
  }));
  render(
    <SettingsPage
      system={baseSystem}
      setSystem={() => {}}
      lock={async () => {}}
      settings={baseSettings}
      saveSettings={saveSettings}
      initialTab="collaboration"
    />,
  );
  const user = userEvent.setup();
  expect(
    screen.queryByRole("switch", { name: "测试通过后自动推送并创建 PR" }),
  ).toBeNull();
  await user.click(screen.getByText("PR 选项"));
  const draftSwitch = screen.getByRole("switch", {
    name: "默认创建 Draft PR（草稿）",
  });
  expect(draftSwitch).toBeChecked();
  await user.click(draftSwitch);
  expect(saveSettings).toHaveBeenCalledWith({
    pr_delivery_policy: {
      auto_push_on_qa_pass: false,
      pr_draft: false,
      on_accept_action: "mark_complete_only",
      merge_strategy: "squash",
    },
  });
});

it("selects a folder without probing or binding a repository", async () => {
  const save = vi.fn().mockResolvedValue(undefined);
  const fetcher = vi.fn();
  vi.stubGlobal("fetch", fetcher);
  render(<WorkspaceForm system={baseSystem} close={() => {}} save={save} />);
  const user = userEvent.setup();
  await user.type(screen.getByLabelText("名称"), "资料与服务");
  await user.click(screen.getByRole("combobox", { name: "本地资料目录" }));
  await user.click(screen.getByRole("option", { name: "/repo/app" }));
  expect(screen.queryByLabelText("远程仓库地址（可选）")).toBeNull();
  expect(screen.queryByLabelText("目标基线分支")).toBeNull();
  await user.click(screen.getByRole("button", { name: "保存工作空间" }));
  expect(fetcher).not.toHaveBeenCalled();
  expect(save).toHaveBeenCalledWith({
    name: "资料与服务",
    root: "/repo/app",
    description: "",
    id: "",
    revision: 1,
  });
});

it("renders batched PR status badges with direct links on TaskBoardPage", async () => {
  const fetcher = vi.fn(async (path: string) => {
    if (path === "/api/v1/tasks") {
      return Response.json({
        workspaces: { ws1: "远程仓库" },
        members: { m1: "成员甲" },
        needs_attention: [],
        tasks: [
          {
            task: {
              id: "t-pr-1",
              workspace_id: "ws1",
              title: "实现 PR 闭环",
              owner_member_id: "m1",
              status: "ready",
              current_revision: 1,
              updated_at: "2026-12-01T08:00:00Z",
              created_at: "2026-12-01T07:00:00Z",
              pr: {
                status: "draft",
                pr_number: 42,
                pr_url: "https://github.com/org/app/pull/42",
                branch_name: "cocogem/task-pr-1",
              },
            },
            revision: {
              task_id: "t-pr-1",
              revision: 1,
              goal: "实现 PR 闭环",
              acceptance: [],
            },
            pr_mode: true,
          },
        ],
      });
    }
    return Response.json({ items: [] });
  });
  vi.stubGlobal("fetch", fetcher);
  render(<TaskBoardPage onOpenTask={() => {}} />);

  const link = await screen.findByRole("link", { name: /Draft PR #42/ });
  expect(link).toHaveAttribute("href", "https://github.com/org/app/pull/42");
  // Strictly single batched GET /api/v1/tasks request (zero N+1 fetches).
  expect(fetcher).toHaveBeenCalledTimes(1);
});

it("edits PR draft, pushes PR and shows retry alert in TaskPRPanel", async () => {
  const fetcher = vi.fn(async (path: string, init?: RequestInit) => {
    if (path === "/api/v1/tasks/t1/pr-draft" && init?.method === "PATCH") {
      return Response.json({
        status: "draft_ready",
        branch_name: "cocogem/task-t1",
        draft: { title: "feat: edited", body: "updated body", draft: false },
      });
    }
    if (path === "/api/v1/tasks/t1/pr/push" && init?.method === "POST") {
      return Response.json({
        status: "open",
        pr_number: 77,
        pr_url: "https://github.com/org/app/pull/77",
        branch_name: "cocogem/task-t1",
      });
    }
    return Response.json({});
  });
  vi.stubGlobal("fetch", fetcher);

  const onChanged = vi.fn();
  const pr: TaskPRState = {
    status: "push_failed",
    provider: "github",
    branch_name: "cocogem/task-t1",
    base_branch: "main",
    head_commit_sha: "abcdef1234567",
    last_error: "gh auth expired",
    draft: {
      title: "feat: initial",
      body: "## Summary\n- Initial change",
      draft: true,
    },
  };
  render(
    <TaskPRPanel
      taskID="t1"
      revision={2}
      pr={pr}
      onChanged={onChanged}
      onRefresh={() => {}}
    />,
  );
  expect(screen.getByRole("alert")).toHaveTextContent("gh auth expired");
  const user = userEvent.setup();
  const titleInput = screen.getByLabelText("PR 标题");
  await user.clear(titleInput);
  await user.type(titleInput, "feat: edited");
  await user.click(screen.getByRole("button", { name: "保存草稿" }));
  expect(fetcher).toHaveBeenCalledWith(
    "/api/v1/tasks/t1/pr-draft",
    expect.objectContaining({
      method: "PATCH",
      headers: expect.objectContaining({ "If-Match": "2" }),
    }),
  );
  await user.click(screen.getByRole("button", { name: "重试推送 / 创建 PR" }));
  expect(fetcher).toHaveBeenCalledWith(
    "/api/v1/tasks/t1/pr/push",
    expect.objectContaining({ method: "POST" }),
  );
  expect(onChanged).toHaveBeenCalledWith(expect.stringContaining("#77"));
});

it("allows one-shot switch between mark_complete_only and merge_pr in TaskAcceptanceDialog", async () => {
  const submit = vi.fn().mockResolvedValue(undefined);
  render(
    <TaskAcceptanceDialog
      goal="交付功能"
      criteria={[
        { criterion_id: "outcome", statement: "交付功能", required: true },
      ]}
      candidates={[{ ref: "artifact:a1@v1", label: "交付报告 · v1" }]}
      prMode
      taskPR={{
        status: "draft",
        pr_number: 42,
        pr_url: "https://github.com/org/app/pull/42",
        head_commit_sha: "abc",
        pushed_commit_sha: "abc",
      }}
      effectivePRPolicy={{
        auto_push_on_qa_pass: false,
        pr_draft: true,
        on_accept_action: "mark_complete_only",
        merge_strategy: "squash",
      }}
      close={() => {}}
      submit={submit}
    />,
  );
  const user = userEvent.setup();
  await user.click(
    screen.getByRole("combobox", { name: /判断：交付满足上述任务目标/ }),
  );
  await user.click(screen.getByRole("option", { name: "通过" }));

  const markOnly = screen.getByRole("radio", { name: /仅标记完成/ });
  const mergePR = screen.getByRole("radio", { name: /验收并合并 PR/ });
  expect(markOnly).toBeChecked();
  await user.click(mergePR);
  expect(mergePR).toBeChecked();

  await user.click(screen.getByRole("button", { name: "提交验收" }));
  expect(submit).toHaveBeenCalledWith(
    expect.objectContaining({
      accept_action: "merge_pr",
    }),
  );
});

it("grants only the selected repository, branch, change and actions for future work", async () => {
  const user = userEvent.setup();
  const repository = "git@github.com:team/dashboard.git";
  const digest = "f".repeat(64);
  const earlier = {
    repo_url: repository,
    base_branch: "main",
    workflow_digest: digest,
    categories: ["presentation"],
    auto_push: true,
    auto_accept: false,
    auto_merge: false,
    effects_confirmed: true,
  };
  const settings = {
    ...baseSettings,
    delivery_automation: { accept_reports: false, repositories: [earlier] },
  };
  const fetcher = vi.fn(async (path: string, init?: RequestInit) => {
    if (path !== "/api/v1/settings") throw new Error("unexpected request");
    return Response.json(
      init?.method === "PATCH"
        ? { ...settings, ...JSON.parse(String(init.body)), revision: 4 }
        : settings,
    );
  });
  vi.stubGlobal("fetch", fetcher);
  const pr: TaskPRState = {
    status: "merged",
    provider: "github",
    pr_number: 85,
    pr_url: "https://github.com/team/dashboard/pull/85",
    repo_url: repository,
    base_branch: "main",
    assessment: { category: "verified_change", workflow_digest: digest },
  };
  render(
    <TaskPRPanel
      taskID="test"
      revision={1}
      pr={pr}
      onChanged={() => {}}
      onRefresh={() => {}}
    />,
  );
  expect(fetcher).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "此类任务的自动交付" }));
  const push = await screen.findByRole("switch", { name: "自动推送并提 PR" });
  const accept = screen.getByRole("switch", { name: "独立验证后自动验收" });
  const merge = screen.getByRole("switch", { name: "必要检查通过后自动合并" });
  expect(push).not.toBeChecked();
  expect(accept).not.toBeChecked();
  expect(merge).toBeDisabled();
  await user.click(push);
  await user.click(accept);
  await user.click(merge);
  const save = screen.getByRole("button", { name: "保存授权" });
  expect(save).toBeDisabled();
  await user.click(screen.getByRole("checkbox", { name: /我已核对/ }));
  await user.click(save);
  expect(await screen.findByRole("status")).toHaveTextContent(/已授权/);
  const writes = fetcher.mock.calls.filter(
    ([, init]) => init?.method === "PATCH",
  );
  expect(writes).toHaveLength(1);
  expect(JSON.parse(String(writes[0][1]?.body))).toEqual({
    delivery_automation: {
      accept_reports: false,
      repositories: [
        earlier,
        {
          ...earlier,
          auto_accept: true,
          auto_merge: true,
          categories: ["verified_change"],
        },
      ],
    },
  });
});

it("keeps automatic acceptance of internal reports separate from repository permissions", async () => {
  const save = vi.fn(async (patch) => ({
    ...baseSettings,
    ...patch,
    revision: 4,
  }));
  render(
    <SettingsPage
      system={baseSystem}
      setSystem={() => {}}
      lock={async () => {}}
      settings={baseSettings}
      saveSettings={save}
      initialTab="collaboration"
    />,
  );
  const user = userEvent.setup();
  await user.click(
    screen.getByRole("switch", { name: "自动验收已复核的内部研究报告" }),
  );
  expect(save).toHaveBeenCalledWith({
    delivery_automation: { accept_reports: true },
  });
});

it("does not expose credentials or executable links in delivery actions", () => {
  const pr: TaskPRState = {
    status: "open",
    pr_url: "javascript:alert(1)",
    provider: "github",
    repo_url: "https://name:token@example.com/team/app",
    head_commit_sha: "a".repeat(40),
    base_branch: "main",
    assessment: {
      category: "verified_change",
      workflow_digest: "f".repeat(64),
    },
  };
  render(
    <TaskPRPanel
      taskID="test"
      revision={1}
      pr={pr}
      onChanged={() => {}}
      onRefresh={() => {}}
    />,
  );
  expect(screen.queryByRole("link")).toBeNull();
  expect(screen.queryByText(/token/)).toBeNull();
  expect(
    screen.queryByRole("button", { name: "此类任务的自动交付" }),
  ).toBeNull();
  expect(screen.getByText("aaaaaaa")).not.toBeVisible();
});

it("lists affected services and disables merging until all current heads are pushed", () => {
  render(
    <TaskAcceptanceDialog
      goal="更新两个服务"
      criteria={[
        { criterion_id: "outcome", statement: "更新两个服务", required: true },
      ]}
      candidates={[{ ref: "message:one", label: "交付清单" }]}
      prMode
      prTargets={[
        {
          kind: "pr",
          task_id: "one",
          title: "Orders",
          base_branch: "main",
          pr_number: 21,
          url: "https://github.com/org/orders/pull/21",
          status: "open",
        },
        {
          kind: "pr",
          task_id: "two",
          title: "Stock",
          base_branch: "main",
          status: "draft_ready",
          needs_push: true,
        },
      ]}
      close={() => {}}
      submit={vi.fn()}
    />,
  );
  expect(screen.getByRole("link", { name: /Orders #21/ })).toHaveAttribute(
    "href",
    "https://github.com/org/orders/pull/21",
  );
  expect(screen.getByText("Stock")).toBeVisible();
  expect(screen.getByRole("radio", { name: /验收并合并 PR/ })).toBeDisabled();
  expect(screen.getByRole("radio", { name: /仅标记完成/ })).toBeChecked();
});
