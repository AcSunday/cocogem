import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { Settings, System, TaskPRState } from "../../api/client";
import { SettingsDialog } from "../settings/SettingsDialog";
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
    <SettingsDialog
      system={baseSystem}
      setSystem={() => {}}
      close={() => {}}
      lock={async () => {}}
      settings={baseSettings}
      saveSettings={saveSettings}
      initialTab="collaboration"
    />,
  );
  const user = userEvent.setup();
  const autoPushSwitch = screen.getByRole("switch", {
    name: "QA 通过后自动推送并创建 PR",
  });
  expect(autoPushSwitch).not.toBeChecked();
  await user.click(autoPushSwitch);
  expect(saveSettings).toHaveBeenCalledWith({
    pr_delivery_policy: {
      auto_push_on_qa_pass: true,
      pr_draft: true,
      on_accept_action: "mark_complete_only",
      merge_strategy: "squash",
    },
  });
});

it("auto-detects Git remote in WorkspaceForm and supports project-level PR override", async () => {
  const save = vi.fn().mockResolvedValue(undefined);
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string) => {
      if (path.startsWith("/api/v1/directories/git-info")) {
        return Response.json({
          is_git: true,
          has_commits: true,
          repo_url: "https://github.com/org/app.git",
          base_branch: "main",
          provider: "github",
        });
      }
      return Response.json({ items: [] });
    }),
  );
  render(
    <WorkspaceForm
      system={baseSystem}
      globalPRPolicy={baseSettings.pr_delivery_policy}
      close={() => {}}
      save={save}
    />,
  );
  const user = userEvent.setup();
  await user.type(screen.getByLabelText("名称"), "远程项目");
  await user.click(screen.getByRole("combobox", { name: "本地资料目录" }));
  await user.click(screen.getByRole("option", { name: "/repo/app" }));

  const repoInput = await screen.findByLabelText("远程仓库地址（可选）");
  await waitFor(() =>
    expect(repoInput).toHaveValue("https://github.com/org/app.git"),
  );
  expect(screen.getByLabelText("目标基线分支")).toHaveValue("main");

  await user.click(
    screen.getByRole("switch", { name: "按项目覆盖全局 PR 交付策略" }),
  );
  await user.click(
    screen.getByRole("switch", {
      name: "项目覆盖：QA 通过后自动推送并创建 PR",
    }),
  );
  await user.click(screen.getByRole("button", { name: "保存工作空间" }));
  expect(save).toHaveBeenCalledWith(
    expect.objectContaining({
      name: "远程项目",
      root: "/repo/app",
      repo_url: "https://github.com/org/app.git",
      base_branch: "main",
      pr_provider: "auto",
      pr_delivery_override: expect.objectContaining({
        auto_push_on_qa_pass: true,
        pr_draft: true,
      }),
    }),
  );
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
