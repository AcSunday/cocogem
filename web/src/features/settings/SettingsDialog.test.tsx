import {
  cleanup,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import type {
  Agent,
  Run,
  Settings,
  SettingsInput,
  System,
} from "../../api/client";
import { SettingsDialog, SnapshotDialog } from "./SettingsDialog";
import { LANGUAGE_STORAGE_KEY, setLanguage } from "../../lib/i18n";
import { chooseOption } from "../../test/select";

HTMLDialogElement.prototype.showModal = function () {
  this.setAttribute("open", "");
};
HTMLDialogElement.prototype.close = function () {
  this.removeAttribute("open");
};

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  localStorage.clear();
  setLanguage("zh-CN");
});

const savedSettings = (value: SettingsInput): Settings => ({
  revision: 2,
  default_coordinator_id: value.default_coordinator_id ?? "",
  retention_days: value.retention_days ?? undefined,
  // Saving collaboration must never move the permission boundary.
  execution_mode: "workspace_autonomous",
  permission_epoch: 1,
  skill_ids: value.skill_ids ?? null,
});

it("shows the recorded coordinator and exact shared skill versions", () => {
  const version = "123456789abc0123456789abcdef";
  const run = {
    id: "historical-run",
    created_at: "2026-10-24T00:00:00Z",
    coordinator_id: "coordinator",
    agents: [
      {
        id: "coordinator",
        display_name: "历史协调成员",
        handle: "coordinator",
        revision: 3,
        executor: "codex",
        model: "default",
      },
    ],
    skill_versions: { "independent-review": version },
  } as unknown as Run;
  render(<SnapshotDialog run={run} close={() => {}} />);
  expect(screen.getByText("本轮协调者：历史协调成员")).toBeVisible();
  expect(screen.getByText(/独立复核 ·/)).toBeVisible();
  expect(screen.getByTitle(version)).toHaveTextContent("123456789abc");
  // A legacy run without a policy must not be presented with today's defaults.
  expect(screen.getByText(/旧记录没有保存执行策略/)).toBeVisible();
  expect(screen.queryByText("首个有效响应")).toBeNull();
});

it("shows the frozen execution policy and run deadlines", () => {
  const run = {
    id: "policy-run",
    created_at: "2026-10-24T00:00:00Z",
    started_at: "2026-10-24T00:01:00Z",
    execution_policy: {
      run_timeout_ns: 0,
      step_timeout_ns: 0,
      first_response_ns: 600_000_000_000,
      stall_ns: 900_000_000_000,
      stall_action: "warn",
    },
    agents: [],
  } as unknown as Run;
  render(<SnapshotDialog run={run} close={() => {}} />);
  const row = (label: string) => screen.getByText(label).parentElement;
  expect(row("协作总期限")).toHaveTextContent("不设绝对期限");
  expect(row("单步期限")).toHaveTextContent("不设绝对期限");
  expect(row("首个有效响应")).toHaveTextContent("最多等待 10 分钟");
  expect(row("长时间无进展")).toHaveTextContent("15 分钟后仅提示（warn）");
  expect(screen.getByText(/开始时间：/)).toBeVisible();
  expect(screen.getByText("截止时间：不设绝对期限")).toBeVisible();
  expect(screen.getByText(/以上是本次协作创建时冻结的执行策略/)).toBeVisible();
});

it("explains multi-conversation concurrency in service settings", () => {
  const system = {
    csrf_token: "",
    limits: {
      parallel_runs: 6,
      thread_members: 32,
      transient_retries: 5,
      history_messages: 256,
      history_tokens: 120000,
    },
    roots: [],
    model_status: "configured",
    search_status: "not_configured",
    models: [],
    verified: {},
    executors: [],
  } as unknown as System;
  render(
    <SettingsDialog
      system={system}
      setSystem={() => {}}
      close={() => {}}
      lock={async () => {}}
    />,
  );
  expect(
    screen.getByText("超出并发上限自动排队，可随时停止。"),
  ).toBeVisible();
  expect(screen.getByText("最多同时执行 6 个会话")).toBeVisible();
  expect(screen.getByText("每个会话最多 32 位成员")).toBeVisible();
});

it("clears an unavailable member instead of saving the stale id", async () => {
  const system = {
    csrf_token: "",
    limits: {},
    roots: [],
    model_status: "configured",
    search_status: "not_configured",
    models: [],
    verified: {},
    executors: [],
  } as unknown as System;
  const agents: Agent[] = [
    {
      id: "one",
      workspace_id: "",
      display_name: "布偶猫",
      handle: "ragdoll",
      aliases: [],
      role_description: "",
      model: "default",
      disabled: false,
      revision: 1,
    },
  ];
  const settings: Settings = {
    revision: 1,
    default_coordinator_id: "gone",
    skill_ids: null,
  };
  const saveSettings = vi.fn(async (value: SettingsInput) =>
    savedSettings(value),
  );
  render(
    <SettingsDialog
      system={system}
      setSystem={() => {}}
      close={() => {}}
      lock={async () => {}}
      settings={settings}
      saveSettings={saveSettings}
      agents={agents}
    />,
  );
  const user = userEvent.setup();
  await user.click(screen.getByRole("tab", { name: "协作" }));
  expect(
    screen.getAllByText("原成员已停用或不存在，保存时清除").length,
  ).toBeGreaterThan(0);
  await user.click(screen.getByRole("button", { name: "保存协作默认" }));
  await waitFor(() => expect(saveSettings).toHaveBeenCalledOnce());
  // Field merge: the defaults form owns only the coordinator. Resending the
  // budget snapshot taken at mount would roll back a budget the budget form
  // saved in the meantime.
  expect(saveSettings).toHaveBeenCalledWith({ default_coordinator_id: "" });
  expect(saveSettings.mock.calls[0][0]).not.toHaveProperty(
    "collaboration_budget",
  );
});

it("saves only the default coordinator and the budget in collaboration settings", async () => {
  const system = {
    csrf_token: "",
    limits: {},
    roots: [],
    model_status: "configured",
    search_status: "not_configured",
    models: [],
    verified: {},
    executors: [],
  } as unknown as System;
  const agents: Agent[] = ["one", "two"].map((id) => ({
    id,
    workspace_id: "",
    display_name: id,
    handle: id,
    aliases: [],
    role_description: "",
    model: "default",
    disabled: false,
    revision: 1,
  }));
  const saveSettings = vi.fn(async (value: SettingsInput) =>
    savedSettings(value),
  );
  render(
    <SettingsDialog
      system={system}
      setSystem={() => {}}
      close={() => {}}
      lock={async () => {}}
      settings={{ revision: 1, default_coordinator_id: "", skill_ids: null }}
      saveSettings={saveSettings}
      agents={agents}
    />,
  );
  const user = userEvent.setup();
  await user.click(screen.getByRole("tab", { name: "协作" }));
  expect(screen.getByText(/未 @ 指定成员时由默认协调者统筹分工/)).toBeVisible();
  await chooseOption(user, screen.getByLabelText("默认协调者"), "one");
  await user.click(screen.getByRole("button", { name: "保存协作默认" }));
  await waitFor(() => expect(saveSettings).toHaveBeenCalledOnce());
  expect(saveSettings.mock.calls[0][0].default_coordinator_id).toBe("one");
});

it("shows only the settled run method without raw payloads", () => {
  const selected = {
    id: "selected-run",
    created_at: "2026-10-24T00:00:00Z",
    agents: [],
    method: "delegation",
  } as unknown as Run;
  const { rerender } = render(
    <SnapshotDialog run={selected} close={() => {}} />,
  );
  expect(screen.getByText("本轮方法：协作分工")).toBeVisible();
  // No assignment roles or raw IDs ever reach the visible snapshot.
  expect(
    screen.queryByText(/member-uuid|other-uuid|future_role|step-uuid/),
  ).toBeNull();

  rerender(
    <SnapshotDialog run={{ ...selected, method: "direct" }} close={() => {}} />,
  );
  expect(screen.getByText("本轮方法：直接回答")).toBeVisible();
  expect(screen.queryByText(/选择原因：/)).toBeNull();
});

it("shows empty shared skills state in SnapshotDialog when global skills are disabled", () => {
  const baseRun = {
    id: "disabled-skills-run",
    created_at: "2026-10-24T00:00:00Z",
    agents: [],
    method: "delegation",
  } as unknown as Run;

  // Modern run with global disable-all: skill_ids: [], skill_versions: {}
  const { rerender } = render(
    <SnapshotDialog
      run={{ ...baseRun, skill_ids: [], skill_versions: {} }}
      close={() => {}}
    />,
  );
  expect(screen.getByText("共享协作技能")).toBeVisible();
  expect(screen.getByText("本次协作未启用共享技能。")).toBeVisible();

  // Even if skill_versions is null on a run whose skill_ids is [], empty state still renders.
  rerender(
    <SnapshotDialog
      run={{ ...baseRun, skill_ids: [], skill_versions: null }}
      close={() => {}}
    />,
  );
  expect(screen.getByText("共享协作技能")).toBeVisible();
  expect(screen.getByText("本次协作未启用共享技能。")).toBeVisible();

  // Legacy run without either field hides the section.
  rerender(
    <SnapshotDialog
      run={{ ...baseRun, skill_ids: null, skill_versions: null }}
      close={() => {}}
    />,
  );
  expect(screen.queryByText("共享协作技能")).toBeNull();
});

const serviceSystem = () =>
  ({
    csrf_token: "",
    limits: {},
    roots: [],
    model_status: "configured",
    search_status: "not_configured",
    models: [],
    verified: {},
    executors: [
      {
        id: "claude",
        installed: true,
        version: "2.1",
        supported: true,
        reason: "",
        adapter: "claude-stream-json",
        isolation: "enforced",
        protocol: "runtime",
      },
      {
        id: "pi",
        installed: true,
        version: "old",
        supported: false,
        reason: "缺少安全工具模式",
        adapter: "pi-json",
        isolation: "unavailable",
        protocol: "runtime",
      },
    ],
  }) as unknown as System;

const trashItem = (
  id: string,
  title: string,
  revision: number,
  workspace = "研究室",
) => ({
  thread: {
    id,
    workspace_id: "ws",
    title,
    agent_ids: ["one"],
    coordinator_id: "one",
    revision,
    updated_at: "2026-10-01T00:00:00Z",
    deleted_at: "2026-10-01T09:30:00Z",
    purge_at: "2026-10-31T09:30:00Z",
  },
  workspace_name: workspace,
});

it("uses real tabs with roving focus and arrow-key navigation", async () => {
  render(
    <SettingsDialog
      system={serviceSystem()}
      setSystem={() => {}}
      close={() => {}}
      lock={async () => {}}
      settings={{ revision: 1, default_coordinator_id: "", skill_ids: null }}
      saveSettings={async (value) => savedSettings(value)}
      saveAgent={async (agent) => agent}
      executionMode="workspace_autonomous"
      onExecutionModeChange={async () => {}}
      appearance="system"
      onAppearance={() => {}}
    />,
  );
  const user = userEvent.setup();
  expect(screen.getByRole("tablist", { name: "设置分类" })).toBeVisible();
  const expectedOrder = ["成员", "权限", "协作", "技能", "学习与进化", "外观", "服务", "回收站"];
  expect(
    screen.getAllByRole("tab").map((tab) => tab.textContent?.trim()),
  ).toEqual(expectedOrder);

  const first = screen.getByRole("tab", { name: "成员" });
  first.focus();
  for (let i = 1; i < expectedOrder.length; i++) {
    await user.keyboard("{ArrowDown}");
    const next = screen.getByRole("tab", { name: expectedOrder[i] });
    expect(next).toHaveFocus();
    expect(next).toHaveAttribute("aria-selected", "true");
  }
  await user.keyboard("{Home}");
  expect(screen.getByRole("tab", { name: "成员" })).toHaveFocus();
  await user.keyboard("{End}");
  expect(screen.getByRole("tab", { name: "回收站" })).toHaveFocus();

  await user.click(screen.getByRole("tab", { name: "技能" }));
  expect(screen.getByRole("tabpanel")).toHaveAttribute(
    "aria-labelledby",
    "settings-tab-skills",
  );
});

it("shows install, execution and connection state independently", async () => {
  const user = userEvent.setup();
  render(
    <SettingsDialog
      system={serviceSystem()}
      setSystem={() => {}}
      close={() => {}}
      lock={async () => {}}
    />,
  );
  expect(screen.getByText(/已安装 · 2.1/)).toBeInTheDocument();
  expect(screen.getByText("可执行")).toBeInTheDocument();
  expect(screen.getAllByText(/连接未验证/).length).toBeGreaterThan(0);
  expect(screen.getByText(/不支持：缺少安全工具模式/)).toBeInTheDocument();
  await user.hover(screen.getByRole("button", { name: "查看服务运行说明" }));
  expect(screen.getByRole("tooltip")).toHaveTextContent(/已安装不代表模型连通/);
  expect(screen.getByText(/搜索不可用时仍可读取公开 URL/)).toBeVisible();
  expect(
    screen.getByRole("button", { name: "锁定工作空间" }),
  ).toBeInTheDocument();
});

it("keeps retention first and restores or purges selected entries only from the toolbar", async () => {
  const items = [
    trashItem("old", "旧会话", 7),
    trashItem("gone", "已清理会话", 8, "别的空间"),
  ];
  const fetcher = vi.fn(async (path: string) => {
    if (path === "/api/v1/trash") return Response.json({ items });
    return Response.json({ id: path.split("/")[4] });
  });
  vi.stubGlobal("fetch", fetcher);
  const onTrashChanged = vi.fn(async () => {});
  render(
    <SettingsDialog
      system={serviceSystem()}
      setSystem={() => {}}
      close={() => {}}
      lock={async () => {}}
      settings={{
        revision: 4,
        default_coordinator_id: "one",
        retention_days: 30,
        skill_ids: null,
      }}
      saveSettings={async (value) => savedSettings(value)}
      onTrashChanged={onTrashChanged}
    />,
  );
  const user = userEvent.setup();
  await user.click(screen.getByRole("tab", { name: "回收站" }));
  const retention = screen.getByRole("heading", { name: "保留周期" });
  const trash = screen.getByRole("heading", { name: "回收站" });
  expect(
    retention.compareDocumentPosition(trash) &
      Node.DOCUMENT_POSITION_FOLLOWING,
  ).not.toBe(0);
  expect(await screen.findByText("旧会话")).toBeVisible();
  expect(screen.getAllByText("研究室").length).toBeGreaterThan(0);
  expect(screen.getAllByText(/删除于 2026-10-01/).length).toBeGreaterThan(0);
  expect(
    screen.getAllByText(/计划于 2026-10-31.*自动清理/).length,
  ).toBeGreaterThan(0);
  expect(
    screen.queryByRole("button", { name: "恢复会话：旧会话" }),
  ).not.toBeInTheDocument();
  expect(
    screen.queryByRole("button", { name: "永久删除会话：旧会话" }),
  ).not.toBeInTheDocument();

  await user.click(screen.getByRole("checkbox", { name: "选择会话：旧会话" }));
  await user.click(screen.getByRole("button", { name: "恢复所选" }));
  await waitFor(() => expect(onTrashChanged).toHaveBeenCalledOnce());
  expect(fetcher).toHaveBeenCalledWith(
    "/api/v1/threads/old/restore",
    expect.objectContaining({
      method: "POST",
      headers: expect.objectContaining({ "If-Match": "7" }),
    }),
  );

  await user.click(
    screen.getByRole("checkbox", { name: "选择会话：已清理会话" }),
  );
  await user.click(screen.getByRole("button", { name: "永久删除所选" }));
  expect(
    screen.getByRole("alertdialog", { name: "确认永久删除 1 个会话" }),
  ).toHaveTextContent("无法恢复");
  await user.click(screen.getByRole("button", { name: "确认永久删除" }));
  await waitFor(() => expect(onTrashChanged).toHaveBeenCalledTimes(2));
  expect(fetcher).toHaveBeenCalledWith(
    "/api/v1/threads/gone/permanent",
    expect.objectContaining({
      method: "DELETE",
      headers: expect.objectContaining({ "If-Match": "8" }),
    }),
  );
});

it("restores multiple selected trash entries without a confirmation", async () => {
  const items = [
    trashItem("a", "会话 A", 3),
    trashItem("b", "会话 B", 4),
    trashItem("c", "会话 C", 5),
  ];
  const fetcher = vi.fn(async (path: string) => {
    if (path === "/api/v1/trash") return Response.json({ items });
    return Response.json({ id: path.split("/")[4] });
  });
  vi.stubGlobal("fetch", fetcher);
  const onTrashChanged = vi.fn(async () => {});
  render(
    <SettingsDialog
      system={serviceSystem()}
      setSystem={() => {}}
      close={() => {}}
      lock={async () => {}}
      settings={{
        revision: 4,
        default_coordinator_id: "one",
        retention_days: 30,
        skill_ids: null,
      }}
      saveSettings={async (value) => savedSettings(value)}
      onTrashChanged={onTrashChanged}
    />,
  );
  const user = userEvent.setup();
  await user.click(screen.getByRole("tab", { name: "回收站" }));
  expect(await screen.findByText("会话 A")).toBeVisible();
  const selectAll = screen.getByRole("checkbox", { name: "全选" });
  await user.click(screen.getByRole("checkbox", { name: "选择会话：会话 A" }));
  await waitFor(() =>
    expect(selectAll).toHaveProperty("indeterminate", true),
  );
  await user.click(screen.getByRole("checkbox", { name: "选择会话：会话 B" }));
  expect(screen.getByText("已选 2 项")).toBeVisible();

  await user.click(screen.getByRole("button", { name: "恢复所选" }));
  expect(screen.queryByRole("alertdialog")).toBeNull();
  await waitFor(() => expect(onTrashChanged).toHaveBeenCalledOnce());
  expect(fetcher).toHaveBeenCalledWith(
    "/api/v1/threads/a/restore",
    expect.objectContaining({
      method: "POST",
      headers: expect.objectContaining({ "If-Match": "3" }),
    }),
  );
  expect(fetcher).toHaveBeenCalledWith(
    "/api/v1/threads/b/restore",
    expect.objectContaining({
      method: "POST",
      headers: expect.objectContaining({ "If-Match": "4" }),
    }),
  );
  expect(fetcher).not.toHaveBeenCalledWith(
    "/api/v1/threads/c/restore",
    expect.anything(),
  );
  expect(await screen.findByText("已恢复 2 个会话。")).toBeVisible();
  expect(screen.queryByText("会话 A")).toBeNull();
  expect(screen.getByText("会话 C")).toBeVisible();
});

it("selects all trash entries and purges them only after confirmation", async () => {
  const items = [
    trashItem("a", "会话 A", 3),
    trashItem("b", "会话 B", 4),
    trashItem("c", "会话 C", 5),
  ];
  const fetcher = vi.fn(async (path: string) => {
    if (path === "/api/v1/trash") return Response.json({ items });
    return Response.json({ id: path.split("/")[4] });
  });
  vi.stubGlobal("fetch", fetcher);
  const onTrashChanged = vi.fn(async () => {});
  render(
    <SettingsDialog
      system={serviceSystem()}
      setSystem={() => {}}
      close={() => {}}
      lock={async () => {}}
      settings={{
        revision: 4,
        default_coordinator_id: "one",
        retention_days: 30,
        skill_ids: null,
      }}
      saveSettings={async (value) => savedSettings(value)}
      onTrashChanged={onTrashChanged}
    />,
  );
  const user = userEvent.setup();
  await user.click(screen.getByRole("tab", { name: "回收站" }));
  expect(await screen.findByText("会话 A")).toBeVisible();
  const selectAll = screen.getByRole("checkbox", { name: "全选" });
  await user.click(selectAll);
  expect(selectAll).toBeChecked();
  expect(screen.getByText("已选 3 项")).toBeVisible();

  await user.click(screen.getByRole("button", { name: "永久删除所选" }));
  const dialog = screen.getByRole("alertdialog", {
    name: "确认永久删除 3 个会话",
  });
  expect(dialog).toHaveTextContent("无法恢复");
  expect(fetcher).not.toHaveBeenCalledWith(
    expect.stringContaining("/permanent"),
    expect.anything(),
  );
  await user.click(screen.getByRole("button", { name: "确认永久删除" }));
  await waitFor(() => expect(onTrashChanged).toHaveBeenCalledOnce());
  for (const [id, revision] of [
    ["a", "3"],
    ["b", "4"],
    ["c", "5"],
  ]) {
    expect(fetcher).toHaveBeenCalledWith(
      `/api/v1/threads/${id}/permanent`,
      expect.objectContaining({
        method: "DELETE",
        headers: expect.objectContaining({ "If-Match": revision }),
      }),
    );
  }
  expect(await screen.findByText("回收站为空。")).toBeVisible();
});

it("saves retention with the existing collaboration defaults intact", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string) =>
      Response.json(path === "/api/v1/trash" ? { items: [] } : {}),
    ),
  );
  const settings: Settings = {
    revision: 5,
    default_coordinator_id: "one",
    retention_days: 30,
    skill_ids: null,
  };
  const saveSettings = vi.fn(async (value: SettingsInput) => ({
    ...savedSettings(value),
    revision: 6,
  }));
  render(
    <SettingsDialog
      system={serviceSystem()}
      setSystem={() => {}}
      close={() => {}}
      lock={async () => {}}
      settings={settings}
      saveSettings={saveSettings}
    />,
  );
  const user = userEvent.setup();
  await user.click(screen.getByRole("tab", { name: "回收站" }));
  expect(await screen.findByText("回收站为空。")).toBeVisible();
  const days = screen.getByLabelText("回收站保留天数");
  await user.clear(days);
  await user.type(days, "45");
  await user.click(screen.getByRole("button", { name: "保存保留周期" }));
  await waitFor(() => expect(saveSettings).toHaveBeenCalledOnce());
  expect(saveSettings).toHaveBeenCalledWith({
    retention_days: 45,
  });
  expect(
    await screen.findByText("保留周期已保存，回收站中的清理时间已同步更新。"),
  ).toBeVisible();
  expect(
    screen.getByText(/保存后会同步重算回收站内已有会话的清理时间/),
  ).toBeVisible();
});

it("shows a trash read failure with a working retry", async () => {
  let fail = true;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string) => {
      if (path !== "/api/v1/trash") return Response.json({});
      if (fail) throw new Error("trash unavailable");
      return Response.json({ items: [] });
    }),
  );
  render(
    <SettingsDialog
      system={serviceSystem()}
      setSystem={() => {}}
      close={() => {}}
      lock={async () => {}}
    />,
  );
  const user = userEvent.setup();
  await user.click(screen.getByRole("tab", { name: "回收站" }));
  expect(await screen.findByRole("alert")).toBeVisible();
  fail = false;
  await user.click(screen.getByRole("button", { name: "重试" }));
  expect(await screen.findByText("回收站为空。")).toBeVisible();
});

it("switches between Chinese and English in Settings → Appearance", async () => {
  render(
    <SettingsDialog
      system={serviceSystem()}
      setSystem={() => {}}
      close={() => {}}
      lock={async () => {}}
      settings={{ revision: 1, default_coordinator_id: "", skill_ids: null }}
      saveSettings={async (value) => savedSettings(value)}
      appearance="system"
      onAppearance={() => {}}
    />,
  );
  const user = userEvent.setup();
  await user.click(screen.getByRole("tab", { name: "外观" }));
  await chooseOption(user, screen.getByLabelText("界面语言"), "en");
  expect(localStorage.getItem(LANGUAGE_STORAGE_KEY)).toBe("en");
  expect(screen.getByRole("heading", { name: "Settings" })).toBeVisible();
  expect(screen.getByRole("tab", { name: "Skills" })).toBeVisible();
  expect(screen.getByRole("tab", { name: "Appearance" })).toHaveAttribute(
    "aria-selected",
    "true",
  );
  expect(screen.getByRole("tab", { name: "Service" })).toBeVisible();
  expect(screen.getByRole("tab", { name: "Trash" })).toBeVisible();

  await chooseOption(user, screen.getByLabelText("Language"), "zh-CN");
  expect(localStorage.getItem(LANGUAGE_STORAGE_KEY)).toBe("zh-CN");
  expect(screen.getByRole("heading", { name: "设置" })).toBeVisible();
  await user.click(screen.getByRole("tab", { name: "服务" }));
  expect(screen.getByText(/复用本机已安装的 CLI/)).toBeVisible();
  await user.hover(screen.getByRole("button", { name: "查看服务运行说明" }));
  expect(screen.getByRole("tooltip")).toHaveTextContent(/Antigravity \(agy\)/);
});

it("edits runtime execution limits in Settings → Service and refreshes system limits", async () => {
  const refreshedSystem = {
    ...serviceSystem(),
    limits: {
      parallel_runs: 10,
      queued_runs: 200,
      thread_members: 32,
      transient_retries: 0,
    },
  };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string) => {
      if (path === "/api/v1/system") return Response.json(refreshedSystem);
      return Response.json({});
    }),
  );
  const setSystem = vi.fn();
  const saveSettings = vi.fn(async (value: SettingsInput) => ({
    ...savedSettings(value),
    runtime_policy: value.runtime_policy ?? undefined,
  }));
  const user = userEvent.setup();
  render(
    <SettingsDialog
      system={serviceSystem()}
      setSystem={setSystem}
      close={() => {}}
      lock={async () => {}}
      settings={{
        revision: 1,
        default_coordinator_id: "",
        skill_ids: null,
        runtime_policy: {
          policy_version: 1,
          max_parallel_runs: 6,
          transient_retry_limit: 5,
          first_response_timeout_seconds: 600,
          stall_timeout_seconds: 900,
          stall_action: "warn",
          run_timeout_seconds: 0,
          step_timeout_seconds: 0,
          history_messages: 256,
          history_tokens: 120000,
        },
      }}
      saveSettings={saveSettings}
      initialTab="service"
    />,
  );

  const parallel = screen.getByLabelText("跨会话最大并发协作数");
  await user.clear(parallel);
  await user.type(parallel, "10");
  await user.click(screen.getByLabelText("关闭瞬态故障自动重试"));
  await user.click(screen.getByRole("button", { name: "保存执行限制" }));

  await waitFor(() => expect(saveSettings).toHaveBeenCalledOnce());
  expect(saveSettings).toHaveBeenCalledWith({
    runtime_policy: expect.objectContaining({
      policy_version: 1,
      max_parallel_runs: 10,
      transient_retry_limit: 0,
      history_messages: 256,
      history_tokens: 120000,
    }),
  });
  await waitFor(() => expect(setSystem).toHaveBeenCalledWith(refreshedSystem));
});

it("renders linked auto-apply and Git auto-commit switches in Settings → Collaboration", async () => {
  const saveSettings = vi.fn(async (value: SettingsInput) => ({
    ...savedSettings(value),
    auto_apply_on_accept: value.auto_apply_on_accept ?? true,
    auto_commit_on_accept: value.auto_commit_on_accept ?? true,
  }));
  const user = userEvent.setup();
  const { rerender } = render(
    <SettingsDialog
      system={serviceSystem()}
      setSystem={() => {}}
      close={() => {}}
      lock={async () => {}}
      settings={{
        revision: 1,
        default_coordinator_id: "",
        auto_apply_on_accept: true,
        auto_commit_on_accept: true,
        skill_ids: null,
      }}
      saveSettings={saveSettings}
      initialTab="collaboration"
    />,
  );

  const autoApply = screen.getByRole("switch", {
    name: "验收通过时自动应用代码变更",
  });
  const autoCommit = screen.getByRole("switch", {
    name: "Git 仓库中自动提交本次变更",
  });
  expect(autoApply).toBeChecked();
  expect(autoCommit).toBeChecked();
  expect(autoCommit).not.toBeDisabled();

  await user.click(autoCommit);
  await waitFor(() =>
    expect(saveSettings).toHaveBeenCalledWith({
      auto_commit_on_accept: false,
    }),
  );

  await user.click(autoApply);
  await waitFor(() =>
    expect(saveSettings).toHaveBeenCalledWith({
      auto_apply_on_accept: false,
    }),
  );

  rerender(
    <SettingsDialog
      system={serviceSystem()}
      setSystem={() => {}}
      close={() => {}}
      lock={async () => {}}
      settings={{
        revision: 2,
        default_coordinator_id: "",
        auto_apply_on_accept: false,
        auto_commit_on_accept: true,
        skill_ids: null,
      }}
      saveSettings={saveSettings}
      initialTab="collaboration"
    />,
  );
  const autoCommitDisabled = screen.getByRole("switch", {
    name: "Git 仓库中自动提交本次变更",
  });
  expect(autoCommitDisabled).toBeDisabled();
  expect(autoCommitDisabled).not.toBeChecked();
});
