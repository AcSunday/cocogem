import { chooseOption } from "../test/select";
import {
  act,
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import type {
  Agent,
  Artifact,
  Attempt,
  Message,
  Run,
  RunInput,
  Step,
  System,
  Thread,
} from "../api/client";
import { App } from "./App";

const system: System = {
  models: ["default"],
  roots: [],
  model_status: "configured",
  search_status: "not_configured",
  verified: {},
  csrf_token: "test",
  limits: {},
  executors: [
    {
      id: "claude",
      installed: true,
      version: "1",
      supported: true,
      reason: "",
      adapter: "claude-stream-json",
      isolation: "enforced",
      protocol: "runtime",
    },
    {
      id: "codex",
      installed: true,
      version: "1",
      supported: true,
      reason: "只读工具范围由 Cocogem 管理",
      adapter: "codex-exec-json",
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
};
HTMLDialogElement.prototype.showModal = function () {
  this.setAttribute("open", "");
};
HTMLDialogElement.prototype.close = function () {
  this.removeAttribute("open");
};
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  localStorage.clear();
  sessionStorage.clear();
  delete document.documentElement.dataset.appearance;
  history.replaceState({}, "", "/");
});

async function openSettings(user: ReturnType<typeof userEvent.setup>) {
  await user.click(await screen.findByRole("tab", { name: "洞察" }));
  await user.click(await screen.findByRole("tab", { name: "设置" }));
  await screen.findByRole("navigation", { name: "设置快捷入口" });
}

async function openEditWorkspace(user: ReturnType<typeof userEvent.setup>) {
  await user.click(await screen.findByRole("tab", { name: "会话" }));
  await user.click(await screen.findByTestId("ws-menu-btn-ws"));
  await user.click(
    await screen.findByRole("menuitem", { name: "编辑工作空间" }),
  );
}

function appearancePanel() {
  return within(screen.getByRole("region", { name: "外观与语言" }));
}

async function openAppearance(user: ReturnType<typeof userEvent.setup>) {
  await openSettings(user);
  return appearancePanel().findByRole("button", { name: "跟随系统" });
}

it("applies and saves the appearance, including when browser storage is unavailable", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string) =>
      Response.json(path === "/api/v1/system" ? system : { items: [] }),
    ),
  );
  render(<App />);
  const user = userEvent.setup();
  const systemBtn = await openAppearance(user);
  const darkBtn = appearancePanel().getByRole("button", { name: "深色" });
  const lightBtn = appearancePanel().getByRole("button", { name: "浅色" });
  expect(systemBtn).toHaveAttribute("aria-pressed", "true");
  await user.click(darkBtn);
  expect(darkBtn).toHaveAttribute("aria-pressed", "true");
  expect(document.documentElement).toHaveAttribute("data-appearance", "dark");
  expect(localStorage.getItem("cocogem-appearance")).toBe("dark");
  vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
    throw new DOMException("Storage is disabled", "SecurityError");
  });
  await user.click(lightBtn);
  expect(lightBtn).toHaveAttribute("aria-pressed", "true");
  expect(document.documentElement).toHaveAttribute("data-appearance", "light");
  await user.click(systemBtn);
  expect(systemBtn).toHaveAttribute("aria-pressed", "true");
  expect(document.documentElement).toHaveAttribute("data-appearance", "system");
});

it("keeps the loading animation and retries while the local service starts", async () => {
  let attempts = 0;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string) => {
      if (path === "/api/v1/system") {
        attempts++;
        return attempts < 3
          ? new Response("", { status: 500 })
          : Response.json(system);
      }
      return Response.json({ items: [] });
    }),
  );
  render(<App />);
  expect(
    screen.getByRole("status", { name: "正在连接工作空间" }),
  ).toBeInTheDocument();
  const user = userEvent.setup();
  await screen.findByRole("tab", { name: "洞察" }, { timeout: 4000 });
  expect(await openAppearance(user)).toBeInTheDocument();
  expect(attempts).toBe(3);
});

it("keeps the reply and linked task stable while editing a draft", async () => {
  history.replaceState({}, "", "/w/ws/t/thread");
  const thread = {
    id: "thread",
    workspace_id: "ws",
    title: "持续协作",
    task_id: "task",
    agent_ids: [],
  };
  const run = {
    id: "run",
    agents: [],
    status: "succeeded",
    delivery: { message_ids: ["reply"], artifact_refs: [] },
  };
  const reply = {
    id: "reply",
    run_id: run.id,
    agent_name: "成员",
    role: "assistant",
    content: "处理完成 `result`",
    status: "completed",
    created_at: "2026-10-20T00:00:00Z",
  };
  let taskReads = 0;
  vi.stubGlobal("fetch", async (path: string) => {
    if (path === "/api/v1/system") return Response.json(system);
    if (path === "/api/v1/workspaces")
      return Response.json({ items: [{ id: "ws", name: "空间" }] });
    if (path.startsWith("/api/v1/workspaces/ws/threads"))
      return Response.json({ items: [thread] });
    if (path.startsWith("/api/v1/threads/thread?"))
      return Response.json({
        thread,
        messages: { items: [reply] },
        runs: [run],
        sources: [],
      });
    if (path === "/api/v1/runs/run") return Response.json({ run, steps: [] });
    if (path === "/api/v1/tasks/task") {
      taskReads++;
      return Response.json({
        task: { id: "task", status: "completed", title: "整理结果" },
        revision: { acceptance: [] },
      });
    }
    return Response.json({ items: [] });
  });
  render(<App />);
  await screen.findByRole("button", { name: "展开关联任务摘要" });
  const user = userEvent.setup();
  const input = screen.getByLabelText("输入问题");
  await user.click(input);
  const code = screen.getByText("result", { selector: "code" });
  const reads = taskReads;
  await user.keyboard("draft");
  expect(input).toHaveValue("draft");
  expect(taskReads).toBe(reads);
  expect(screen.getByText("result", { selector: "code" })).toBe(code);
});

it("streams into one reply without rebuilding history or fetching a snapshot per chunk", async () => {
  history.replaceState({}, "", "/w/ws/t/thread");
  const thread = {
    id: "thread",
    workspace_id: "ws",
    title: "实时任务",
    agent_ids: [],
  };
  const runs = ["earlier", "run"].map((id) => ({
    id,
    agents: [],
    thread_id: thread.id,
    status: id === "earlier" ? "succeeded" : "running",
    created_at: "2026-10-20T00:00:00Z",
  }));
  const items = runs.map(({ id }) => ({
    id,
    run_id: id,
    role: "assistant",
    agent_name: "成员",
    content: id === "earlier" ? "参考 `readme.md:2`" : "初稿",
    status: id === "earlier" ? "completed" : "processing",
    created_at: "2026-10-20T00:00:00Z",
  }));
  const streams: { onmessage?: (event: MessageEvent) => void }[] = [];
  vi.stubGlobal(
    "EventSource",
    class {
      onmessage?: (event: MessageEvent) => void;
      constructor() {
        streams.push(this);
      }
      close() {}
    },
  );
  let reads = 0;
  vi.stubGlobal("fetch", async (path: string) => {
    if (path === "/api/v1/system") return Response.json(system);
    if (path === "/api/v1/workspaces")
      return Response.json({ items: [{ id: "ws", name: "空间" }] });
    if (path.startsWith("/api/v1/workspaces/ws/threads"))
      return Response.json({ items: [thread] });
    if (path.startsWith("/api/v1/threads/thread?")) {
      reads++;
      return Response.json({ thread, messages: { items }, runs, sources: [] });
    }
    const run = runs.find((r) => path === "/api/v1/runs/" + r.id);
    return Response.json(run ? { run, steps: [], cursor: 0 } : { items: [] });
  });
  render(<App />);
  await waitFor(() => expect(streams[0]?.onmessage).toBeDefined());
  await waitFor(() => expect(reads).toBe(2));
  const file = await screen.findByRole("button", { name: "readme.md:2" });
  file.focus();
  const emit = (seq: number, type: string, data: unknown) =>
    act(() => {
      streams[0].onmessage?.(
        new MessageEvent("message", {
          data: JSON.stringify({ run_id: "run", type, seq, data }),
        }),
      );
    });
  vi.useFakeTimers();
  try {
    emit(1, "message_delta", { message_id: "run", text: "更新" });
    expect(screen.getByText("初稿更新")).toBeVisible();
    items[1].content = "已完成更新";
    emit(2, "message_delta", {
      message_id: "run",
      mode: "snapshot",
      message: items[1],
    });
    emit(3, "thinking_delta", { text: "读取" });
    emit(4, "native_activity", { kind: "text_delta" });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(250);
    });
    expect(screen.getByText("已完成更新")).toBeVisible();
    expect(reads).toBe(2);
    expect(file).toHaveFocus();
    // Sequence gaps, unrecognised messages and new resources need reconciliation.
    emit(6, "thinking_delta", { text: "后续" });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(250);
    });
    expect(reads).toBe(3);
    emit(7, "message_delta", { message_id: "absent", text: "未知" });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(250);
    });
    expect(reads).toBe(4);
    emit(8, "source_captured", {});
    await act(async () => {
      await vi.advanceTimersByTimeAsync(250);
    });
    expect(reads).toBe(5);
    expect(streams).toHaveLength(1);
  } finally {
    vi.useRealTimers();
  }
});

it("keeps linked drafts and exact artifact versions through theme and stream updates", async () => {
  history.replaceState({}, "", "/w/ws/t/thread");
  const thread = {
    id: "thread",
    workspace_id: "ws",
    title: "持续协作",
    agent_ids: ["one"],
    revision: 1,
  };
  const agent: Agent = {
    id: "one",
    workspace_id: "ws",
    display_name: "布偶猫",
    handle: "ragdoll",
    aliases: [],
    role_description: "",
    model: "default",
    executor: "claude",
    disabled: false,
    revision: 1,
  };
  const run = {
    id: "run",
    agents: [agent],
    status: "running",
    created_at: "2026-10-20T00:00:00Z",
  } as unknown as Run;
  const artifacts: Artifact[] = [1, 2].map((version) => ({
    id: "report",
    run_id: "run",
    title: "协作笔记",
    type: "note",
    version,
    body: `第 ${version} 版正文`,
    feedback: version === 1 ? "dismissed" : "accepted",
    source_ids: [],
    findings: [],
    limitations: [],
    created_at: "2026-10-20T00:00:00Z",
    feedback_at: "",
    revision: 1,
    step_id: "step",
    thread_id: "thread",
  }));
  let content = "第一段回复";
  const streams: { onmessage?: (event: MessageEvent) => void }[] = [];
  vi.stubGlobal(
    "EventSource",
    class {
      constructor() {
        streams.push(this);
      }
      onmessage?: (event: MessageEvent) => void;
      close() {}
    },
  );
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string) => {
      if (path === "/api/v1/system") return Response.json(system);
      if (path === "/api/v1/workspaces")
        return Response.json({ items: [{ id: "ws", name: "研究室" }] });
      if (path.endsWith("/agents")) return Response.json({ items: [agent] });
      if (path.startsWith("/api/v1/workspaces/ws/threads"))
        return Response.json({ items: [thread], next_cursor: "" });
      if (path.startsWith("/api/v1/threads/thread?"))
        return Response.json({
          thread,
          messages: {
            items: [
              {
                id: "message",
                run_id: "run",
                agent_id: "one",
                agent_name: "布偶猫",
                role: "assistant",
                status: "completed",
                content,
                created_at: "2026-10-20T00:00:00Z",
              },
            ],
            next_cursor: "",
          },
          runs: [run],
          sources: [],
        });
      if (path.endsWith("/artifacts"))
        return Response.json({ items: artifacts });
      if (path === "/api/v1/runs/run") return Response.json({ run, steps: [] });
      return Response.json({ items: [] });
    }),
  );
  const { unmount } = render(<App />);
  const user = userEvent.setup();
  await screen.findByText("第一段回复");
  await user.type(
    screen.getByLabelText("输入问题"),
    "保留我的草稿 https://example.com/research",
  );
  await openAppearance(user);
  await user.click(appearancePanel().getByRole("button", { name: "深色" }));
  const priorStreams = streams.length;
  await user.click(screen.getByRole("tab", { name: "会话" }));
  await waitFor(() => expect(streams.length).toBeGreaterThan(priorStreams));
  await screen.findByText("第一段回复");
  content = "第二段流式回复";
  act(() =>
    streams.at(-1)?.onmessage?.({
      data: JSON.stringify({ run_id: "run", seq: 1, type: "message_delta" }),
    } as MessageEvent),
  );
  await screen.findByText(content);
  expect(screen.getByLabelText("输入问题")).toHaveValue(
    "保留我的草稿 https://example.com/research",
  );
  expect(screen.queryByLabelText("资料链接")).not.toBeInTheDocument();
  const results = within(screen.getByLabelText("第 1 次协作产物"));
  await user.click(results.getByRole("button", { name: /v1/ }));
  expect(screen.getByRole("dialog")).toHaveTextContent("第 1 版正文");
  expect(screen.getByRole("button", { name: "已搁置" })).toHaveAttribute(
    "aria-pressed",
    "true",
  );
  await user.click(screen.getByRole("button", { name: "关闭窗口" }));
  await user.click(results.getByRole("button", { name: /v2/ }));
  expect(screen.getByRole("dialog")).toHaveTextContent("第 2 版正文");
  expect(screen.getByRole("button", { name: "已接受" })).toHaveAttribute(
    "aria-pressed",
    "true",
  );
  expect(sessionStorage.getItem("cocogem-drafts")).toContain("保留我的草稿");
  unmount();
  render(<App />);
  expect(await screen.findByLabelText("输入问题")).toHaveValue(
    "保留我的草稿 https://example.com/research",
  );
});

it("verifies the selected local CLI and exact model, with unsupported versions disabled", async () => {
  const info = structuredClone(system);
  const fetcher = vi.fn(async (path: string, options?: RequestInit) => {
    if (path === "/api/v1/system/verify") {
      const input = JSON.parse(String(options?.body));
      info.verified[`${input.executor}:${input.model}`] =
        "2026-10-19T00:00:00Z";
      return Response.json({ ...input, verified_at: "2026-10-19T00:00:00Z" });
    }
    return Response.json(path === "/api/v1/system" ? info : { items: [] });
  });
  vi.stubGlobal("fetch", fetcher);
  render(<App />);
  const user = userEvent.setup();
  await openSettings(user);
  await user.click(screen.getByRole("button", { name: "服务" }));
  await user.hover(screen.getByRole("button", { name: "查看服务运行说明" }));
  expect(screen.getByRole("tooltip")).toHaveTextContent(/已安装不代表模型连通/);
  await chooseOption(user, screen.getByLabelText("验证 CLI"), "codex");
  expect(
    screen.getByText(/说明：只读工具范围由 Cocogem 管理/),
  ).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "验证连接" })).toBeEnabled();
  expect(
    screen.getByLabelText("验证模型"),
  ).not.toBeRequired();
  await user.click(screen.getByRole("button", { name: "验证连接" }));
  await waitFor(() =>
    expect(fetcher).toHaveBeenCalledWith(
      "/api/v1/system/verify",
      expect.objectContaining({
        body: JSON.stringify({ executor: "codex", model: "default" }),
      }),
    ),
  );
  await screen.findByText(/该 CLI 与模型上次已验证/);
  await user.type(
    screen.getByLabelText("验证模型"),
    "chosen-model",
  );
  await user.click(screen.getByRole("button", { name: "验证连接" }));
  await waitFor(() =>
    expect(fetcher).toHaveBeenCalledWith(
      "/api/v1/system/verify",
      expect.objectContaining({
        method: "POST",
        body: JSON.stringify({ executor: "codex", model: "chosen-model" }),
      }),
    ),
  );
  expect(
    await screen.findByText(/该 CLI 与模型上次已验证/),
  ).toBeInTheDocument();
  await chooseOption(user, screen.getByLabelText("验证 CLI"), "pi");
  expect(screen.getByRole("button", { name: "验证连接" })).toBeDisabled();
  expect(screen.getByText(/不支持：缺少安全工具模式/)).toBeInTheDocument();
});

it("applies edited collaboration defaults to a new conversation without losing the draft", async () => {
  const agents: Agent[] = ["one", "two", "three"].map((id) => ({
    id,
    workspace_id: "ws",
    display_name: id,
    handle: id,
    aliases: [],
    role_description: "",
    model: "default",
    executor: "codex",
    disabled: false,
    revision: 1,
  }));
  let settings = {
    revision: 1,
    default_coordinator_id: "one",
  };
  const thread = {
    id: "new-thread",
    workspace_id: "ws",
    title: "新会话",
    agent_ids: ["three", "one", "two"],
    coordinator_id: "three",
    revision: 1,
    updated_at: "",
  };
  let createBody: Record<string, unknown> | undefined;
  const fetcher = vi.fn(async (path: string, options?: RequestInit) => {
    if (path === "/api/v1/system") return Response.json(system);
    if (path === "/api/v1/workspaces")
      return Response.json({ items: [{ id: "ws", name: "工作空间" }] });
    if (path === "/api/v1/agents") return Response.json({ items: agents });
    if (path === "/api/v1/workspaces/ws/agents")
      return Response.json({ items: agents });
    if (path === "/api/v1/settings" && options?.method === "PATCH") {
      const input = JSON.parse(String(options.body));
      settings = { revision: settings.revision + 1, ...input };
      return Response.json(settings);
    }
    if (path === "/api/v1/settings") return Response.json(settings);
    if (
      path === "/api/v1/workspaces/ws/threads" &&
      options?.method === "POST"
    ) {
      createBody = JSON.parse(String(options.body));
      return Response.json(thread);
    }
    if (path.startsWith("/api/v1/workspaces/ws/threads"))
      return Response.json({ items: [], next_cursor: "" });
    if (path.startsWith("/api/v1/threads/new-thread?"))
      return Response.json({
        thread,
        messages: { items: [], next_cursor: "" },
        runs: [],
        sources: [],
      });
    return Response.json({ items: [] });
  });
  vi.stubGlobal("fetch", fetcher);
  render(<App />);
  const user = userEvent.setup();
  const draft = "先写好的问题，不能因打开设置丢失";
  await user.type(await screen.findByLabelText("输入问题"), draft);
  await screen.findByText("协调者：one");
  await openSettings(user);
  await user.click(screen.getByRole("button", { name: /@three/ }));
  const coordinator = screen.getByRole("switch", { name: "默认协调者" });
  await user.click(coordinator);
  await waitFor(() => expect(coordinator).toBeChecked());
  const saved = fetcher.mock.calls.find(
    ([path, options]) =>
      path === "/api/v1/settings" &&
      (options as RequestInit | undefined)?.method === "PATCH",
  );
  expect(JSON.parse(String((saved?.[1] as RequestInit).body))).toMatchObject({
    default_coordinator_id: "three",
  });
  await user.click(screen.getByRole("tab", { name: "总览" }));
  await screen.findByText("协调者：three");
  expect(screen.getByLabelText("输入问题")).toHaveValue(draft);
  await user.click(screen.getByRole("button", { name: "发送" }));
  await waitFor(() => expect(createBody).toBeTruthy());
  expect(createBody?.agent_ids).toEqual(["three", "one", "two"]);
  // Omitting the coordinator lets the server apply the saved default.
  expect(createBody).not.toHaveProperty("coordinator_id");
});

it("shows a visible coordinator fallback when the global default is unavailable", async () => {
  const agents: Agent[] = ["one", "two"].map((id) => ({
    id,
    workspace_id: "ws",
    display_name: id,
    handle: id,
    aliases: [],
    role_description: "",
    model: "default",
    executor: "codex",
    disabled: false,
    revision: 1,
  }));
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string) => {
      if (path === "/api/v1/system") return Response.json(system);
      if (path === "/api/v1/workspaces")
        return Response.json({ items: [{ id: "ws", name: "工作空间" }] });
      if (path === "/api/v1/workspaces/ws/agents")
        return Response.json({ items: agents });
      if (path === "/api/v1/agents") return Response.json({ items: agents });
      if (path === "/api/v1/settings")
        return Response.json({
          revision: 1,
          default_coordinator_id: "gone",
        });
      if (path.startsWith("/api/v1/workspaces/ws/threads"))
        return Response.json({ items: [], next_cursor: "" });
      return Response.json({ items: [] });
    }),
  );
  render(<App />);
  expect(await screen.findByText("默认协调者不可用，使用two")).toBeVisible();
});

it.each([
  { search: "configured", question: "比较协作的取舍" },
  { search: "not_configured", question: "研究 https://example.org/topic" },
])(
  "submits directly with no preset workflow or role assignments ($search, $question)",
  async ({ search, question }) => {
    history.replaceState({}, "", "/w/ws/t/two");
    const agents: Agent[] = ["one", "two"].map((id) => ({
      id,
      workspace_id: "ws",
      display_name: id,
      handle: id,
      aliases: [],
      role_description: "",
      model: "default",
      executor: "codex",
      disabled: false,
      revision: 1,
    }));
    const thread = {
      id: "two",
      workspace_id: "ws",
      title: "双成员研究",
      agent_ids: ["one", "two"],
      coordinator_id: "two",
      revision: 1,
      updated_at: "",
    };
    const submissions: RunInput[] = [];
    const fetcher = vi.fn(async (path: string, options?: RequestInit) => {
      if (path === "/api/v1/system")
        return Response.json({ ...system, search_status: search });
      if (path === "/api/v1/workspaces")
        return Response.json({ items: [{ id: "ws", name: "工作空间" }] });
      if (path === "/api/v1/workspaces/ws/agents")
        return Response.json({ items: agents });
      if (path === "/api/v1/settings")
        return Response.json({ revision: 1, default_coordinator_id: "two" });
      if (path.startsWith("/api/v1/workspaces/ws/threads"))
        return Response.json({ items: [thread], next_cursor: "" });
      if (path.startsWith("/api/v1/threads/two?"))
        return Response.json({
          thread,
          messages: { items: [], next_cursor: "" },
          runs: [],
          sources: [],
        });
      if (path === "/api/v1/threads/two/runs" && options?.method === "POST") {
        submissions.push(JSON.parse(String(options.body)));
        return Response.json({});
      }
      return Response.json({ items: [] });
    });
    vi.stubGlobal("fetch", fetcher);
    render(<App />);
    const user = userEvent.setup();
    await screen.findByRole("heading", { name: "双成员研究" });
    // The preset workflow selector, slash menu and role slots are gone.
    expect(screen.queryByLabelText("工作方式")).not.toBeInTheDocument();
    expect(screen.queryByText("研究协作")).not.toBeInTheDocument();
    expect(screen.queryByLabelText(/^成员与分工/)).not.toBeInTheDocument();
    await user.type(screen.getByLabelText("输入问题"), question);
    await user.click(screen.getByRole("button", { name: "发送" }));
    await waitFor(() => expect(submissions).toHaveLength(1));
    expect(submissions[0].message).toBe(question);
    expect(submissions[0]).not.toHaveProperty("workflow");
    expect(submissions[0]).not.toHaveProperty("assignments");
    expect(submissions[0]).not.toHaveProperty("proposal_id");
  },
);

it("loads persisted handoffs and stops their whole collaboration with the composer control", async () => {
  history.replaceState({}, "", "/w/ws/t/thread");
  const agents: Agent[] = ["coordinator", "researcher"].map((id) => ({
    id,
    workspace_id: "",
    display_name: id === "coordinator" ? "协调成员" : "研究成员",
    handle: id,
    aliases: [],
    role_description: "",
    model: "default",
    executor: "codex",
    disabled: false,
    revision: 1,
  }));
  const thread = {
    id: "thread",
    workspace_id: "ws",
    title: "持续交接",
    agent_ids: agents.map((agent) => agent.id),
    coordinator_id: "coordinator",
    revision: 1,
    updated_at: "",
  };
  const run = {
    id: "run",
    agents,
    status: "running",
    created_at: "2026-10-24T00:00:00Z",
  } as unknown as Run;
  const steps: Step[] = [
    {
      id: "parent",
      run_id: "run",
      agent_id: "coordinator",
      agent_name: "协调成员",
      instruction: "安排工作",
      role: "coordinator",
      depends_on: [],
      status: "succeeded",
      error: "",
    },
    {
      id: "child",
      run_id: "run",
      agent_id: "researcher",
      agent_name: "研究成员",
      instruction: "检索当前资料并记录来源。",
      role: "researcher",
      kind: "handoff",
      from_agent_id: "coordinator",
      from_step_id: "parent",
      depends_on: ["parent"],
      status: "running",
      error: "",
    },
    {
      id: "return",
      run_id: "run",
      agent_id: "coordinator",
      agent_name: "协调成员",
      instruction: "接收研究结果后汇总",
      role: "coordinator",
      kind: "continuation",
      depends_on: ["child"],
      status: "pending",
      error: "",
    },
  ];
  vi.stubGlobal(
    "EventSource",
    class {
      close() {}
    },
  );
  const fetcher = vi.fn(async (path: string, options?: RequestInit) => {
    if (path === "/api/v1/system") return Response.json(system);
    if (path === "/api/v1/workspaces")
      return Response.json({ items: [{ id: "ws", name: "协作空间" }] });
    if (path === "/api/v1/workspaces/ws/agents")
      return Response.json({ items: agents });
    if (path.startsWith("/api/v1/workspaces/ws/threads"))
      return Response.json({ items: [thread], next_cursor: "" });
    if (path.startsWith("/api/v1/threads/thread?"))
      return Response.json({
        thread,
        messages: { items: [], next_cursor: "" },
        runs: [run],
        sources: [],
      });
    if (path === "/api/v1/runs/run") return Response.json({ run, steps });
    if (path === "/api/v1/runs/run/cancel" && options?.method === "POST") {
      run.status = "canceled";
      for (const step of steps)
        if (step.status !== "succeeded") step.status = "canceled";
      return Response.json(run);
    }
    return Response.json({ items: [] });
  });
  vi.stubGlobal("fetch", fetcher);
  const { unmount } = render(<App />);
  const user = userEvent.setup();
  // A running collaboration keeps its process visible without a click.
  await screen.findByTestId("run-process");
  const tasks = within(await screen.findByRole("list", { name: "协作任务" }));
  expect(tasks.getByText("协调成员 →")).toBeVisible();
  expect(tasks.getByText("等待结果")).toBeVisible();
  await user.click(tasks.getByText("研究成员", { selector: "strong" }));
  expect(tasks.getByText("检索当前资料并记录来源。")).toBeVisible();
  await user.click(screen.getByRole("button", { name: "停止协作" }));
  await waitFor(() =>
    expect(screen.getByTestId("run-status")).toHaveTextContent("已停止"),
  );
  expect(fetcher).toHaveBeenCalledWith(
    "/api/v1/runs/run/cancel",
    expect.objectContaining({ method: "POST" }),
  );
  expect(tasks.queryByText("等待结果")).not.toBeInTheDocument();
  unmount();
  render(<App />);
  expect(await screen.findByTestId("run-status")).toHaveTextContent("已停止");
  expect(
    await screen.findByRole("list", { name: "协作任务" }),
  ).toHaveTextContent("研究成员");
});

it("uses the run's member snapshot for message avatars, not the current profile", async () => {
  history.replaceState({}, "", "/w/ws/t/thread");
  const snapshotAvatar =
    "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nGP4z8DwHwAFAAH/iZk9HQAAAABJRU5ErkJggg==";
  const currentAvatar =
    "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nGNgYPj/HwADAgH/5ncLrgAAAABJRU5ErkJggg==";
  const current: Agent = {
    id: "one",
    workspace_id: "ws",
    display_name: "布偶猫",
    handle: "ragdoll",
    aliases: [],
    role_description: "",
    model: "default",
    executor: "codex",
    disabled: false,
    revision: 2,
    avatar: currentAvatar,
  };
  const thread = {
    id: "thread",
    workspace_id: "ws",
    title: "头像快照",
    agent_ids: ["one"],
    coordinator_id: "one",
    revision: 1,
    updated_at: "",
  };
  const run = {
    id: "run",
    agents: [{ ...current, avatar: snapshotAvatar, revision: 1 }],
    status: "succeeded",
    created_at: "2026-10-24T00:00:00Z",
  } as unknown as Run;
  const message = {
    id: "message",
    thread_id: "thread",
    run_id: "run",
    step_id: "step",
    agent_id: "one",
    agent_name: "布偶猫",
    role: "assistant",
    content: "历史回复",
    status: "completed",
    created_at: "2026-10-24T00:00:01Z",
  } as Message;
  const fetcher = vi.fn(async (path: string) => {
    if (path === "/api/v1/system") return Response.json(system);
    if (path === "/api/v1/workspaces")
      return Response.json({ items: [{ id: "ws", name: "协作空间" }] });
    if (path === "/api/v1/workspaces/ws/agents")
      return Response.json({ items: [current] });
    if (path.startsWith("/api/v1/workspaces/ws/threads"))
      return Response.json({ items: [thread], next_cursor: "" });
    if (path.startsWith("/api/v1/threads/thread?"))
      return Response.json({
        thread,
        messages: { items: [message], next_cursor: "" },
        runs: [run],
        sources: [],
      });
    if (path === "/api/v1/runs/run")
      return Response.json({ run, steps: [], attempts: [] });
    return Response.json({ items: [] });
  });
  vi.stubGlobal("fetch", fetcher);
  render(<App />);
  const timeline = await screen.findByTestId("conversation-timeline");
  expect(await within(timeline).findByText("历史回复")).toBeVisible();
  expect(timeline.querySelector("img")).toHaveAttribute("src", snapshotAvatar);
  expect(timeline.querySelector(`img[src="${currentAvatar}"]`)).toBeNull();
});

it("keeps the conversation content when the same sidebar conversation is clicked again", async () => {
  history.replaceState({}, "", "/w/ws");
  const agent = {
    id: "one",
    workspace_id: "ws",
    display_name: "布偶猫",
    handle: "ragdoll",
    aliases: [],
    role_description: "",
    model: "default",
    executor: "codex",
    disabled: false,
    revision: 1,
  };
  const thread = {
    id: "repeat",
    workspace_id: "ws",
    title: "重复会话",
    agent_ids: ["one"],
    coordinator_id: "one",
    revision: 1,
    updated_at: "2026-10-24T00:00:00Z",
  };
  const run = {
    id: "run",
    agents: [agent],
    status: "succeeded",
    created_at: "2026-10-24T00:00:00Z",
  } as unknown as Run;
  const message = {
    id: "message",
    thread_id: "repeat",
    run_id: "run",
    step_id: "step",
    agent_id: "one",
    agent_name: "布偶猫",
    role: "assistant",
    content: "重复点击后仍然可见",
    status: "completed",
    created_at: "2026-10-24T00:00:01Z",
  } as Message;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string) => {
      if (path === "/api/v1/system") return Response.json(system);
      if (path === "/api/v1/workspaces")
        return Response.json({ items: [{ id: "ws", name: "空间" }] });
      if (path === "/api/v1/workspaces/ws/agents")
        return Response.json({ items: [agent] });
      if (path === "/api/v1/settings")
        return Response.json({
          revision: 1,
          default_coordinator_id: "one",
          retention_days: 7,
        });
      if (path.startsWith("/api/v1/workspaces/ws/threads"))
        return Response.json({ items: [thread], next_cursor: "" });
      if (path.startsWith("/api/v1/threads/repeat?"))
        return Response.json({
          thread,
          messages: { items: [message], next_cursor: "" },
          runs: [run],
          sources: [],
        });
      if (path === "/api/v1/runs/run")
        return Response.json({ run, steps: [], attempts: [] });
      if (path.endsWith("/artifacts")) return Response.json({ items: [] });
      return Response.json({ items: [] });
    }),
  );
  render(<App />);
  const user = userEvent.setup();
  await user.click(await screen.findByRole("tab", { name: "会话" }));
  await user.click(await screen.findByRole("button", { name: "重复会话" }));
  expect(await screen.findByText("重复点击后仍然可见")).toBeVisible();
  expect(location.pathname).toBe("/w/ws/t/repeat");

  await user.click(screen.getByRole("button", { name: "重复会话" }));
  expect(screen.getByText("重复点击后仍然可见")).toBeVisible();
  expect(location.pathname).toBe("/w/ws/t/repeat");
});

it("edits workspace without skill_ids and manages global shared skills in Settings -> Skills", async () => {
  history.replaceState({}, "", "/w/ws");
  const workspace = {
    id: "ws",
    name: "技能空间",
    description: "",
    root: "",
    skill_ids: ["task-handoff"],
    revision: 2,
    created_at: "",
  };
  let currentSettings = {
    revision: 1,
    default_coordinator_id: "",
    execution_mode: "workspace_autonomous",
    permission_epoch: 1,
    skill_ids: null as string[] | null,
  };
  const fetcher = vi.fn(async (path: string, options?: RequestInit) => {
    if (path === "/api/v1/system")
      return Response.json({
        ...system,
        skills: [
          {
            id: "task-handoff",
            name: "task-handoff",
            description: "按任务交接",
            version: "version-one",
          },
        ],
      });
    if (
      path === "/api/v1/settings" &&
      (!options?.method || options.method === "GET")
    )
      return Response.json(currentSettings);
    if (path === "/api/v1/settings" && options?.method === "PATCH") {
      const patch = JSON.parse(String(options.body));
      currentSettings = {
        ...currentSettings,
        ...patch,
        revision: currentSettings.revision + 1,
      };
      return Response.json(currentSettings);
    }
    if (path === "/api/v1/workspaces")
      return Response.json({ items: [workspace] });
    if (path === "/api/v1/workspaces/ws" && options?.method === "PATCH")
      return Response.json({
        ...workspace,
        ...JSON.parse(String(options.body)),
      });
    return Response.json({ items: [] });
  });
  vi.stubGlobal("fetch", fetcher);
  render(<App />);
  const user = userEvent.setup();
  await openEditWorkspace(user);
  expect(screen.queryByText("共享协作技能")).toBeNull();
  await user.click(screen.getByRole("button", { name: "保存工作空间" }));
  await waitFor(() =>
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
  );
  expect(fetcher).toHaveBeenCalledWith(
    "/api/v1/workspaces/ws",
    expect.objectContaining({
      method: "PATCH",
      body: JSON.stringify({
        name: "技能空间",
        description: "",
        root: "",
      }),
    }),
  );

  // Manage shared skills globally in Settings -> 技能.
  await openSettings(user);
  await user.click(screen.getByRole("button", { name: "技能" }));
  await user.click(screen.getByRole("switch", { name: "任务交接" }));
  await user.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() =>
    expect(fetcher).toHaveBeenCalledWith(
      "/api/v1/settings",
      expect.objectContaining({
        method: "PATCH",
        body: JSON.stringify({ skill_ids: [] }),
      }),
    ),
  );
});

it("preserves the current conversation while saving coordinator and workspace directory changes", async () => {
  history.replaceState({}, "", "/w/ws/t/thread");
  let workspace = {
    id: "ws",
    name: "研究室",
    description: "",
    root: "",
    skill_ids: null,
    revision: 1,
    created_at: "",
  };
  let thread = {
    id: "thread",
    workspace_id: "ws",
    title: "保留原会话",
    agent_ids: ["one", "two"],
    coordinator_id: "one",
    revision: 1,
    updated_at: "2026-10-24T00:00:00Z",
  };
  const agents: Agent[] = ["one", "two"].map((id) => ({
    id,
    workspace_id: "ws",
    display_name: id === "one" ? "研究成员" : "协调成员",
    handle: id,
    aliases: [],
    role_description: "",
    model: "default",
    executor: "codex",
    disabled: false,
    revision: 1,
  }));
  const run = {
    id: "saved-run",
    agents,
    status: "succeeded",
    created_at: "2026-10-24T00:00:00Z",
  } as unknown as Run;
  const requests: string[] = [];
  vi.stubGlobal(
    "EventSource",
    class {
      close() {}
    },
  );
  const fetcher = vi.fn(async (path: string, options?: RequestInit) => {
    requests.push(`${options?.method ?? "GET"} ${path}`);
    if (path === "/api/v1/system") return Response.json(system);
    if (path === "/api/v1/workspaces")
      return Response.json({ items: [workspace] });
    if (path === "/api/v1/workspaces/ws" && options?.method === "PATCH") {
      workspace = {
        ...workspace,
        ...JSON.parse(String(options.body)),
        revision: workspace.revision + 1,
      };
      return Response.json(workspace);
    }
    if (path.endsWith("/agents")) return Response.json({ items: agents });
    if (path.startsWith("/api/v1/workspaces/ws/threads"))
      return Response.json({ items: [thread], next_cursor: "" });
    if (path === "/api/v1/threads/thread" && options?.method === "PATCH") {
      thread = {
        ...thread,
        ...JSON.parse(String(options.body)),
        revision: thread.revision + 1,
      };
      return Response.json(thread);
    }
    if (path.startsWith("/api/v1/threads/thread?"))
      return Response.json({
        thread,
        messages: {
          items: [
            {
              id: "retained-message",
              run_id: run.id,
              agent_id: "one",
              agent_name: "研究成员",
              role: "assistant",
              status: "completed",
              content: "之前的研究结论必须一直保留",
              created_at: "2026-10-24T00:00:00Z",
            },
          ],
          next_cursor: "",
        },
        runs: [run],
        sources: [],
      });
    if (path.endsWith("/artifacts")) return Response.json({ items: [] });
    if (path === "/api/v1/runs/saved-run")
      return Response.json({ run, steps: [] });
    return Response.json({ items: [] });
  });
  vi.stubGlobal("fetch", fetcher);
  const user = userEvent.setup();
  render(<App />);
  await screen.findByText("之前的研究结论必须一直保留");
  await user.type(
    screen.getByLabelText("输入问题"),
    "还没发送的草稿 https://example.com/retained",
  );
  await user.click(screen.getByRole("button", { name: "会话设置" }));
  await chooseOption(
    user,
    screen.getByRole("combobox", { name: "协调者" }),
    "two",
  );
  expect(screen.getByText("之前的研究结论必须一直保留")).toBeInTheDocument();
  expect(requests.some((request) => request.startsWith("PATCH"))).toBe(false);
  const push = vi.spyOn(history, "pushState");
  await user.click(screen.getByRole("button", { name: "保存会话" }));
  await waitFor(() =>
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
  );
  expect(screen.getByText("之前的研究结论必须一直保留")).toBeInTheDocument();
  expect(screen.getByLabelText("输入问题")).toHaveValue(
    "还没发送的草稿 https://example.com/retained",
  );
  expect(screen.queryByLabelText("资料链接")).not.toBeInTheDocument();
  expect(screen.getByTestId("run-status")).toHaveTextContent("已完成");
  expect(location.pathname).toBe("/w/ws/t/thread");
  expect(push).not.toHaveBeenCalled();
  expect(requests.filter((request) => request.startsWith("PATCH"))).toEqual([
    "PATCH /api/v1/threads/thread",
  ]);
  expect(requests.some((request) => request.startsWith("POST"))).toBe(false);
  await user.click(screen.getByRole("button", { name: "会话设置" }));
  expect(screen.getByRole("combobox", { name: "协调者" })).toHaveValue("two");
  await user.click(screen.getByRole("button", { name: "关闭窗口" }));
  await user.click(await screen.findByTestId("ws-menu-btn-ws"));
  await user.click(
    await screen.findByRole("menuitem", { name: "编辑工作空间" }),
  );
  await chooseOption(
    user,
    screen.getByRole("combobox", { name: "本地资料目录" }),
    "custom-root",
  );
  await user.type(screen.getByLabelText("目录路径"), "/public/sources");
  await user.click(screen.getByRole("button", { name: "保存工作空间" }));
  await waitFor(() =>
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
  );
  expect(workspace.root).toBe("/public/sources");
  expect(screen.getByText("之前的研究结论必须一直保留")).toBeInTheDocument();
  expect(screen.getByLabelText("输入问题")).toHaveValue(
    "还没发送的草稿 https://example.com/retained",
  );
  expect(screen.queryByLabelText("资料链接")).not.toBeInTheDocument();
  expect(location.pathname).toBe("/w/ws/t/thread");
  expect(push).not.toHaveBeenCalled();
});

it("renames a conversation with If-Match, keeps its members and retains a failed draft", async () => {
  history.replaceState({}, "", "/w/ws/t/thread");
  const workspace = {
    id: "ws",
    name: "研究室",
    description: "",
    root: "",
    skill_ids: null,
    revision: 1,
    created_at: "",
  };
  let thread = {
    id: "thread",
    workspace_id: "ws",
    title: "保留原会话",
    agent_ids: ["one", "two"],
    coordinator_id: "two",
    revision: 4,
    updated_at: "2026-10-24T00:00:00Z",
  };
  const agents: Agent[] = ["one", "two"].map((id) => ({
    id,
    workspace_id: "ws",
    display_name: id,
    handle: id,
    aliases: [],
    role_description: "",
    model: "default",
    executor: "codex",
    disabled: false,
    revision: 1,
  }));
  const patches: { body: Record<string, unknown>; options?: RequestInit }[] =
    [];
  let conflict = true;
  vi.stubGlobal(
    "EventSource",
    class {
      close() {}
    },
  );
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string, options?: RequestInit) => {
      if (path === "/api/v1/system") return Response.json(system);
      if (path === "/api/v1/workspaces")
        return Response.json({ items: [workspace] });
      if (path.endsWith("/agents")) return Response.json({ items: agents });
      if (path.startsWith("/api/v1/workspaces/ws/threads"))
        return Response.json({ items: [thread], next_cursor: "" });
      if (path === "/api/v1/threads/thread" && options?.method === "PATCH") {
        const body = JSON.parse(String(options.body));
        patches.push({ body, options });
        if (conflict) {
          conflict = false;
          return Response.json(
            { error: { message: "会话已在别处更新，请重新打开后再试" } },
            { status: 412 },
          );
        }
        thread = { ...thread, ...body, revision: thread.revision + 1 };
        return Response.json(thread);
      }
      if (path.startsWith("/api/v1/threads/thread?"))
        return Response.json({
          thread,
          messages: { items: [], next_cursor: "" },
          runs: [],
          sources: [],
        });
      return Response.json({ items: [] });
    }),
  );
  const user = userEvent.setup();
  render(<App />);
  const trigger = await screen.findByRole("button", {
    name: "更多会话操作：保留原会话",
  });
  await user.click(trigger);
  await user.click(screen.getByRole("menuitem", { name: "重命名" }));
  const input = screen.getByLabelText("会话标题");
  expect(input).toHaveValue("保留原会话");
  await user.clear(input);
  await user.type(input, "新的标题");
  await user.click(screen.getByRole("button", { name: "保存名称" }));
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "会话已在别处更新，请重新打开后再试",
  );
  expect(input).toHaveValue("新的标题");
  await user.click(screen.getByRole("button", { name: "保存名称" }));
  await waitFor(() =>
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument(),
  );
  expect(patches).toHaveLength(2);
  for (const patch of patches) {
    expect(patch.options?.headers).toEqual(
      expect.objectContaining({ "If-Match": "4" }),
    );
    expect(patch.body).toEqual({ title: "新的标题" });
  }
  expect(
    screen.getByRole("button", { name: "更多会话操作：新的标题" }),
  ).toBeInTheDocument();
  expect(screen.getByRole("heading", { name: "新的标题" })).toBeInTheDocument();
});

it("clears a stale tool-wait warning after confirmed progress", async () => {
  history.replaceState({}, "", "/w/ws/t/thread");
  const agent = {
    id: "one",
    workspace_id: "ws",
    display_name: "合成成员",
    handle: "synthetic",
    aliases: [],
    role_description: "",
    model: "default",
    executor: "claude",
    disabled: false,
    revision: 1,
  } as Agent;
  const thread = {
    id: "thread",
    workspace_id: "ws",
    title: "合成进度测试",
    agent_ids: ["one"],
    revision: 1,
  };
  const run = {
    id: "run",
    agents: [agent],
    status: "running",
    created_at: "2026-10-26T00:00:00Z",
  } as unknown as Run;
  let content = "工具执行前";
  const streams: { onmessage?: (event: MessageEvent) => void }[] = [];
  vi.stubGlobal(
    "EventSource",
    class {
      constructor() {
        streams.push(this);
      }
      onmessage?: (event: MessageEvent) => void;
      close() {}
    },
  );
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string) => {
      if (path === "/api/v1/system") return Response.json(system);
      if (path === "/api/v1/workspaces")
        return Response.json({ items: [{ id: "ws", name: "合成工作区" }] });
      if (path.endsWith("/agents")) return Response.json({ items: [agent] });
      if (path.startsWith("/api/v1/workspaces/ws/threads"))
        return Response.json({ items: [thread], next_cursor: "" });
      if (path.startsWith("/api/v1/threads/thread?"))
        return Response.json({
          thread,
          messages: {
            items: [
              {
                id: "message",
                run_id: "run",
                agent_id: "one",
                agent_name: "合成成员",
                role: "assistant",
                status: "processing",
                content,
                created_at: "2026-10-26T00:00:00Z",
              },
            ],
            next_cursor: "",
          },
          runs: [run],
          sources: [],
        });
      if (path.endsWith("/artifacts")) return Response.json({ items: [] });
      if (path === "/api/v1/runs/run")
        return Response.json({ run, steps: [], attempts: [] });
      return Response.json({ items: [] });
    }),
  );
  render(<App />);
  await screen.findByText("工具执行前");
  await waitFor(() => expect(streams.at(-1)).toBeTruthy());
  act(() =>
    streams.at(-1)?.onmessage?.({
      data: JSON.stringify({
        run_id: "run",
        seq: 1,
        type: "liveness_warning",
        data: { state: "waiting_tool", silence_seconds: 1 },
      }),
    } as MessageEvent),
  );
  await screen.findByText("等待工具 · 已 1 秒");
  content = "工具已完成且模型继续回复";
  act(() => {
    streams.at(-1)?.onmessage?.({
      data: JSON.stringify({
        run_id: "run",
        seq: 2,
        type: "tool_finished",
        data: { status: "ok" },
      }),
    } as MessageEvent);
    streams.at(-1)?.onmessage?.({
      data: JSON.stringify({
        run_id: "run",
        seq: 3,
        type: "message_delta",
        data: { message_id: "message", mode: "append", text: content },
      }),
    } as MessageEvent);
  });
  await screen.findByText(content);
  expect(screen.queryByText("等待工具 · 已 1 秒")).toBeNull();
});

it("pages conversation history one page at a time without accumulating it", async () => {
  history.replaceState({}, "", "/w/ws/t/thread");
  const thread = {
    id: "thread",
    workspace_id: "ws",
    title: "长会话",
    agent_ids: ["one"],
    revision: 1,
  };
  const agent: Agent = {
    id: "one",
    workspace_id: "ws",
    display_name: "布偶猫",
    handle: "ragdoll",
    aliases: [],
    role_description: "",
    model: "default",
    executor: "claude",
    disabled: false,
    revision: 1,
  };
  const reply = (id: string, content: string) => ({
    id,
    thread_id: "thread",
    run_id: "run",
    step_id: "step",
    agent_id: "one",
    agent_name: "布偶猫",
    role: "assistant",
    content,
    status: "completed",
    created_at: "2026-10-20T00:00:00Z",
  });
  const run = {
    id: "run",
    agents: [agent],
    status: "succeeded",
    created_at: "2026-10-20T00:00:00Z",
  } as unknown as Run;
  vi.stubGlobal(
    "EventSource",
    class {
      onmessage?: (event: MessageEvent) => void;
      close() {}
    },
  );
  const fetcher = vi.fn(async (path: string) => {
    if (path === "/api/v1/system") return Response.json(system);
    if (path === "/api/v1/workspaces")
      return Response.json({ items: [{ id: "ws", name: "研究室" }] });
    if (path === "/api/v1/workspaces/ws/agents")
      return Response.json({ items: [agent] });
    if (path.startsWith("/api/v1/workspaces/ws/threads"))
      return Response.json({ items: [thread], next_cursor: "" });
    if (path.startsWith("/api/v1/threads/thread?")) {
      if (path.includes("cursor=older"))
        return Response.json({
          thread,
          messages: { items: [reply("old", "更早的回复")], next_cursor: "" },
          runs: [run],
          sources: [],
        });
      return Response.json({
        thread,
        messages: {
          items: [reply("latest", "最新的回复")],
          next_cursor: "older",
        },
        runs: [run],
        sources: [],
      });
    }
    if (path === "/api/v1/runs/run")
      return Response.json({ run, steps: [], attempts: [], cursor: 0 });
    return Response.json({ items: [] });
  });
  vi.stubGlobal("fetch", fetcher);
  render(<App />);
  const user = userEvent.setup();
  expect(await screen.findByText("最新的回复")).toBeVisible();
  await user.click(screen.getByRole("button", { name: "加载更早的消息" }));
  expect(await screen.findByText("更早的回复")).toBeVisible();
  expect(screen.queryByText("最新的回复")).not.toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "回到最新消息" }));
  expect(await screen.findByText("最新的回复")).toBeVisible();
  expect(screen.queryByText("更早的回复")).not.toBeInTheDocument();
  const threadCalls = fetcher.mock.calls.filter((call) =>
    String(call[0]).startsWith("/api/v1/threads/thread?"),
  );
  // Initial load, one bounded seed refresh, then the two explicit page loads.
  expect(threadCalls).toHaveLength(4);
  expect(String(threadCalls.at(-1)?.[0])).toContain("limit=100");
});

it("keeps a liveness warning after activity events evict it from the window", async () => {
  history.replaceState({}, "", "/w/ws/t/thread");
  const agent = {
    id: "one",
    workspace_id: "ws",
    display_name: "合成成员",
    handle: "synthetic",
    aliases: [],
    role_description: "",
    model: "default",
    executor: "claude",
    disabled: false,
    revision: 1,
  } as Agent;
  const thread = {
    id: "thread",
    workspace_id: "ws",
    title: "合成进度测试",
    agent_ids: ["one"],
    revision: 1,
  };
  const run = {
    id: "run",
    agents: [agent],
    status: "running",
    created_at: "2026-10-26T00:00:00Z",
  } as unknown as Run;
  const streams: { onmessage?: (event: MessageEvent) => void }[] = [];
  vi.stubGlobal(
    "EventSource",
    class {
      constructor() {
        streams.push(this);
      }
      onmessage?: (event: MessageEvent) => void;
      close() {}
    },
  );
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string) => {
      if (path === "/api/v1/system") return Response.json(system);
      if (path === "/api/v1/workspaces")
        return Response.json({ items: [{ id: "ws", name: "合成工作区" }] });
      if (path.endsWith("/agents")) return Response.json({ items: [agent] });
      if (path.startsWith("/api/v1/workspaces/ws/threads"))
        return Response.json({ items: [thread], next_cursor: "" });
      if (path.startsWith("/api/v1/threads/thread?"))
        return Response.json({
          thread,
          messages: {
            items: [
              {
                id: "message",
                run_id: "run",
                agent_id: "one",
                agent_name: "合成成员",
                role: "assistant",
                status: "processing",
                content: "正在准备回复",
                created_at: "2026-10-26T00:00:00Z",
              },
            ],
            next_cursor: "",
          },
          runs: [run],
          sources: [],
        });
      if (path === "/api/v1/runs/run")
        return Response.json({ run, steps: [], attempts: [], cursor: 0 });
      return Response.json({ items: [] });
    }),
  );
  render(<App />);
  await screen.findByText("正在准备回复");
  await waitFor(() => expect(streams.at(-1)).toBeTruthy());
  act(() =>
    streams.at(-1)?.onmessage?.({
      data: JSON.stringify({
        run_id: "run",
        seq: 1,
        type: "liveness_warning",
        data: { state: "waiting_tool", silence_seconds: 5 },
      }),
    } as MessageEvent),
  );
  await screen.findByText("等待工具 · 已 5 秒");
  act(() => {
    for (let seq = 2; seq <= 540; seq++)
      streams.at(-1)?.onmessage?.({
        data: JSON.stringify({
          run_id: "run",
          seq,
          type: "native_notice",
          data: { kind: "status" },
        }),
      } as MessageEvent);
  });
  expect(screen.getByText("等待工具 · 已 5 秒")).toBeVisible();

  // Once confirmed progress clears it, replaying the evicted warning must not
  // bring it back.
  act(() =>
    streams.at(-1)?.onmessage?.({
      data: JSON.stringify({
        run_id: "run",
        seq: 541,
        type: "tool_finished",
        data: { tool_call_id: "call", name: "read_file", status: "ok" },
      }),
    } as MessageEvent),
  );
  await waitFor(() =>
    expect(screen.queryByText("等待工具 · 已 5 秒")).toBeNull(),
  );
  act(() =>
    streams.at(-1)?.onmessage?.({
      data: JSON.stringify({
        run_id: "run",
        seq: 1,
        type: "liveness_warning",
        data: { state: "waiting_tool", silence_seconds: 5 },
      }),
    } as MessageEvent),
  );
  expect(screen.queryByText("等待工具 · 已 5 秒")).toBeNull();
});

it("restores a warning outside the 500-event window from the attempt snapshot and clears a nil snapshot", async () => {
  history.replaceState({}, "", "/w/ws/t/thread");
  const agent = {
    id: "one",
    workspace_id: "ws",
    display_name: "合成成员",
    handle: "synthetic",
    aliases: [],
    role_description: "",
    model: "default",
    executor: "claude",
    disabled: false,
    revision: 1,
  } as Agent;
  const thread = {
    id: "thread",
    workspace_id: "ws",
    title: "持久告警测试",
    agent_ids: ["one"],
    revision: 1,
  };
  const run = {
    id: "run",
    agents: [agent],
    status: "running",
    created_at: "2026-10-26T00:00:00Z",
  } as unknown as Run;
  let warning: Attempt["liveness_warning"] = {
    state: "stalled",
    silence_seconds: 900,
    last_event_type: "usage",
    process_alive: true,
    tool_active: false,
    observed_at: new Date().toISOString(),
  };
  const attempts = () => [
    {
      id: "attempt",
      run_id: "run",
      step_id: "step",
      number: 1,
      status: "running",
      started_at: "2026-10-26T00:00:00Z",
      liveness_warning: warning,
    },
  ];
  // The bounded window holds 500 ordinary events and no warning at all.
  const windowEvents = Array.from({ length: 500 }, (_, index) => ({
    schema_version: 1,
    run_id: "run",
    seq: index + 101,
    type: "native_notice",
    occurred_at: "",
    data: { kind: "status" },
  }));
  const streams: { onmessage?: (event: MessageEvent) => void }[] = [];
  vi.stubGlobal(
    "EventSource",
    class {
      constructor() {
        streams.push(this);
      }
      onmessage?: (event: MessageEvent) => void;
      close() {}
    },
  );
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string) => {
      if (path === "/api/v1/system") return Response.json(system);
      if (path === "/api/v1/workspaces")
        return Response.json({ items: [{ id: "ws", name: "合成工作区" }] });
      if (path.endsWith("/agents")) return Response.json({ items: [agent] });
      if (path.startsWith("/api/v1/workspaces/ws/threads"))
        return Response.json({ items: [thread], next_cursor: "" });
      if (path.startsWith("/api/v1/threads/thread?"))
        return Response.json({
          thread,
          messages: { items: [], next_cursor: "" },
          runs: [run],
          sources: [],
        });
      if (path === "/api/v1/runs/run")
        return Response.json({
          run,
          steps: [],
          attempts: attempts(),
          cursor: 600,
        });
      if (path.startsWith("/api/v1/runs/run/event-history"))
        return Response.json({ items: windowEvents, next_cursor: "" });
      return Response.json({ items: [] });
    }),
  );
  render(<App />);
  expect(await screen.findByText("长时间无进展 · 已 900 秒")).toBeVisible();
  await waitFor(() => expect(streams.at(-1)).toBeTruthy());

  // A non-clearing frame triggers a refresh; the nil snapshot is authoritative.
  warning = null;
  act(() =>
    streams.at(-1)?.onmessage?.({
      data: JSON.stringify({
        run_id: "run",
        seq: 601,
        type: "usage_updated",
        data: { known: false },
      }),
    } as MessageEvent),
  );
  await waitFor(() =>
    expect(screen.queryByText("长时间无进展 · 已 900 秒")).toBeNull(),
  );
});

it("loads source bodies from the source endpoint instead of the metadata list", async () => {
  history.replaceState({}, "", "/w/ws/t/thread");
  const thread = {
    id: "thread",
    workspace_id: "ws",
    title: "来源测试",
    agent_ids: [],
    revision: 1,
  };
  const fetcher = vi.fn(async (path: string) => {
    if (path === "/api/v1/system") return Response.json(system);
    if (path === "/api/v1/workspaces")
      return Response.json({ items: [{ id: "ws", name: "研究室" }] });
    if (path === "/api/v1/workspaces/ws/agents")
      return Response.json({ items: [] });
    if (path.startsWith("/api/v1/workspaces/ws/threads"))
      return Response.json({ items: [thread], next_cursor: "" });
    if (path.startsWith("/api/v1/threads/thread?"))
      return Response.json({
        thread,
        messages: { items: [], next_cursor: "" },
        runs: [],
        sources: [
          {
            id: "src",
            kind: "web",
            title: "公开资料",
            url: "https://example.com/source",
            path: "",
            content: "",
            captured_at: "2026-10-20T00:00:00Z",
            truncated: false,
          },
        ],
      });
    if (path === "/api/v1/sources/src")
      return Response.json({
        id: "src",
        kind: "web",
        title: "公开资料",
        url: "https://example.com/source",
        path: "",
        content: "捕获的完整正文",
        captured_at: "2026-10-20T00:00:00Z",
        truncated: false,
      });
    return Response.json({ items: [] });
  });
  vi.stubGlobal("fetch", fetcher);
  render(<App />);
  const user = userEvent.setup();
  await screen.findByRole("heading", { name: "来源测试" });
  await user.click(screen.getByRole("button", { name: "打开协作面板" }));
  expect(screen.getByRole("tab", { name: /产物/ })).toHaveAttribute(
    "aria-selected",
    "true",
  );
  expect(screen.queryByRole("tab", { name: "成员" })).not.toBeInTheDocument();
  await user.click(screen.getByRole("tab", { name: /来源/ }));
  await user.click(screen.getByRole("button", { name: /公开资料/ }));
  expect(await screen.findByText("捕获的完整正文")).toBeVisible();
  expect(fetcher).toHaveBeenCalledWith(
    "/api/v1/sources/src",
    expect.objectContaining({ method: "GET" }),
  );
});

it("loads one page of run event history only when asked", async () => {
  history.replaceState({}, "", "/w/ws/t/thread");
  const agent = {
    id: "one",
    workspace_id: "ws",
    display_name: "合成成员",
    handle: "synthetic",
    aliases: [],
    role_description: "",
    model: "default",
    executor: "claude",
    disabled: false,
    revision: 1,
  } as Agent;
  const thread = {
    id: "thread",
    workspace_id: "ws",
    title: "历史事件测试",
    agent_ids: ["one"],
    revision: 1,
  };
  const run = {
    id: "run",
    agents: [agent],
    status: "running",
    created_at: "2026-10-26T00:00:00Z",
  } as unknown as Run;
  // Tool activity renders next to the member reply that produced it.
  const reply = {
    id: "reply",
    run_id: "run",
    thread_id: "thread",
    agent_id: "one",
    agent_name: "合成成员",
    role: "assistant",
    step_id: "step",
    status: "processing",
    content: "正在读取",
    created_at: "2026-10-26T00:00:01Z",
  } as Message;
  vi.stubGlobal(
    "EventSource",
    class {
      onmessage?: (event: MessageEvent) => void;
      close() {}
    },
  );
  const fetcher = vi.fn(async (path: string) => {
    if (path === "/api/v1/system") return Response.json(system);
    if (path === "/api/v1/workspaces")
      return Response.json({ items: [{ id: "ws", name: "合成工作区" }] });
    if (path.endsWith("/agents")) return Response.json({ items: [agent] });
    if (path.startsWith("/api/v1/workspaces/ws/threads"))
      return Response.json({ items: [thread], next_cursor: "" });
    if (path.startsWith("/api/v1/threads/thread?"))
      return Response.json({
        thread,
        messages: { items: [reply], next_cursor: "" },
        runs: [run],
        sources: [],
      });
    if (path === "/api/v1/runs/run")
      return Response.json({
        run,
        steps: [{ id: "step", run_id: "run", agent_id: "one" }],
        attempts: [],
        cursor: 600,
      });
    if (path.startsWith("/api/v1/runs/run/event-history")) {
      // The initial seed only covers the recent window; older events stay on
      // the explicit history page.
      if (path.includes("limit=500"))
        return Response.json({
          items: [
            {
              schema_version: 1,
              run_id: "run",
              seq: 900,
              type: "tool_started",
              occurred_at: "",
              agent_id: "one",
              step_id: "step",
              data: {
                tool_call_id: "call-seed",
                name: "read_file",
                input: { path: "a.go" },
              },
            },
            {
              schema_version: 1,
              run_id: "run",
              seq: 901,
              type: "tool_finished",
              occurred_at: "",
              agent_id: "one",
              step_id: "step",
              data: {
                tool_call_id: "call-seed",
                status: "ok",
                duration_ms: 4,
              },
            },
          ],
          next_cursor: "",
        });
      return Response.json({
        items: [
          {
            schema_version: 1,
            run_id: "run",
            seq: 2,
            type: "tool_started",
            occurred_at: "",
            agent_id: "one",
            step_id: "step",
            data: { tool_call_id: "call", name: "read_file", input: {} },
          },
          {
            schema_version: 1,
            run_id: "run",
            seq: 3,
            type: "tool_finished",
            occurred_at: "",
            agent_id: "one",
            step_id: "step",
            data: {
              tool_call_id: "call",
              status: "ok",
              duration_ms: 5,
              output: "历史结果",
            },
          },
        ],
        next_cursor: "",
      });
    }
    return Response.json({ items: [] });
  });
  vi.stubGlobal("fetch", fetcher);
  render(<App />);
  const user = userEvent.setup();
  await screen.findByRole("heading", { name: "历史事件测试" });
  // D08/A15: there is no "过程" tab any more; tool activity is part of the
  // conversation body, and the sidebar only offers sources/artifacts.
  await user.click(screen.getByRole("button", { name: "打开协作面板" }));
  expect(screen.queryByRole("tab", { name: "过程" })).not.toBeInTheDocument();
  expect(screen.queryByRole("tab", { name: "工具" })).not.toBeInTheDocument();
  expect(screen.getByRole("tab", { name: "来源" })).toBeVisible();
  // The seeded window renders the member's own activity block with the real
  // tool receipt (not a global "latest tool" line).
  expect(await screen.findByTestId("tool-activity")).toBeVisible();
  expect(screen.getByText(/读取 1 个文件/)).toBeVisible();
  const paths = fetcher.mock.calls.map((call) => String(call[0]));
  expect(paths.filter((path) => path.includes("event-history"))).toEqual([
    "/api/v1/runs/run/event-history?limit=500&after=100",
  ]);
  // The explicit history page is never loaded just to show the collapsed block.
  expect(paths).not.toContain("/api/v1/runs/run/event-history?limit=100");
});

it("seeds the recent event window and resumes live from the snapshot cursor", async () => {
  history.replaceState({}, "", "/w/ws/t/thread");
  const agent = {
    id: "one",
    workspace_id: "ws",
    display_name: "合成成员",
    handle: "synthetic",
    aliases: [],
    role_description: "",
    model: "default",
    executor: "claude",
    disabled: false,
    revision: 1,
  } as Agent;
  const thread = {
    id: "thread",
    workspace_id: "ws",
    title: "种子测试",
    agent_ids: ["one"],
    revision: 1,
  };
  const run = {
    id: "run",
    agents: [agent],
    status: "running",
    created_at: "2026-10-26T00:00:00Z",
  } as unknown as Run;
  const reply = {
    id: "reply-seed",
    run_id: "run",
    thread_id: "thread",
    agent_id: "one",
    agent_name: "合成成员",
    role: "assistant",
    step_id: "step",
    status: "processing",
    content: "正在读取",
    created_at: "2026-10-26T00:00:01Z",
  } as Message;
  const streams: string[] = [];
  vi.stubGlobal(
    "EventSource",
    class {
      constructor(url: string) {
        streams.push(url);
      }
      onmessage?: (event: MessageEvent) => void;
      close() {}
    },
  );
  const fetcher = vi.fn(async (path: string) => {
    if (path === "/api/v1/system") return Response.json(system);
    if (path === "/api/v1/workspaces")
      return Response.json({ items: [{ id: "ws", name: "合成工作区" }] });
    if (path.endsWith("/agents")) return Response.json({ items: [agent] });
    if (path.startsWith("/api/v1/workspaces/ws/threads"))
      return Response.json({ items: [thread], next_cursor: "" });
    if (path.startsWith("/api/v1/threads/thread?"))
      return Response.json({
        thread,
        messages: { items: [reply], next_cursor: "" },
        runs: [run],
        sources: [],
      });
    if (path === "/api/v1/runs/run")
      return Response.json({
        run,
        steps: [{ id: "step", run_id: "run", agent_id: "one" }],
        attempts: [],
        cursor: 620,
      });
    if (path.startsWith("/api/v1/runs/run/event-history"))
      return Response.json({
        items: [
          {
            schema_version: 1,
            run_id: "run",
            seq: 600,
            type: "tool_started",
            occurred_at: "",
            agent_id: "one",
            step_id: "step",
            data: { tool_call_id: "call", name: "read_file", input: {} },
          },
        ],
        next_cursor: "",
      });
    return Response.json({ items: [] });
  });
  vi.stubGlobal("fetch", fetcher);
  render(<App />);
  const user = userEvent.setup();
  await screen.findByRole("heading", { name: "种子测试" });
  await waitFor(() => expect(streams).toHaveLength(1));
  // P4/D08: no global "latest tool" line survives; the running call belongs to
  // the member's own collapsed activity block.
  expect(screen.queryByTestId("latest-tool")).not.toBeInTheDocument();
  expect(screen.queryByText(/最近工具/)).not.toBeInTheDocument();
  const block = await screen.findByTestId("tool-activity");
  expect(block).toHaveTextContent("读取 1 个文件");
  // The collapsed summary still marks a live call as running.
  expect(block).toHaveAttribute("data-running", "true");
  expect(block).toHaveTextContent("执行中");
  expect(streams[0]).toBe("/api/v1/runs/run/events?after=620");
  const paths = fetcher.mock.calls.map((call) => String(call[0]));
  expect(paths).toContain("/api/v1/runs/run/event-history?limit=500&after=120");
  // The sidebar no longer carries a tools tab; a running call is body-content.
  await user.click(screen.getByRole("button", { name: "打开协作面板" }));
  expect(screen.queryByRole("tab", { name: "过程" })).not.toBeInTheDocument();
  expect(screen.getByRole("tab", { name: "来源" })).toBeVisible();
});

it("merges a bounded seed history into the run view without repeating or dropping steps", async () => {
  history.replaceState({}, "", "/w/ws/t/thread");
  const agent = {
    id: "one",
    workspace_id: "ws",
    display_name: "合成成员",
    handle: "synthetic",
    aliases: [],
    role_description: "",
    model: "default",
    executor: "claude",
    disabled: false,
    revision: 1,
  } as Agent;
  const thread = {
    id: "thread",
    workspace_id: "ws",
    title: "合并去重",
    agent_ids: ["one"],
    revision: 1,
  };
  const run = {
    id: "run",
    agents: [agent],
    status: "succeeded",
    created_at: "2026-10-26T00:00:00Z",
    finished_at: "2026-10-26T00:05:00Z",
    error: "",
  } as unknown as Run;
  const names = ["成员一", "成员二", "成员三", "成员四", "成员五"];
  const steps = names.map(
    (name, index) =>
      ({
        id: `step-${index}`,
        run_id: "run",
        agent_id: "one",
        agent_name: name,
        instruction: `${name}的任务`,
        role: "researcher",
        depends_on: [],
        status: "succeeded",
        error: "",
      }) as Step,
  );
  const attempts = steps.map(
    (step, index) =>
      ({
        id: `attempt-${index}`,
        run_id: "run",
        step_id: step.id,
        number: 1,
        status: "succeeded",
        executor: "claude",
      }) as Attempt,
  );
  const event = (seq: number, type: string, data: unknown, step: number) => ({
    schema_version: 1,
    run_id: "run",
    seq,
    type,
    occurred_at: "",
    agent_id: "one",
    step_id: steps[step].id,
    data,
  });
  // The recent window only covers the last two steps; earlier steps must
  // survive from the run snapshot instead of being swallowed by the merge.
  const recent = [
    event(1, "step_started", { ...steps[3], status: "running" }, 3),
    event(2, "attempt_started", attempts[3], 3),
    event(3, "attempt_finished", attempts[3], 3),
    event(4, "step_finished", steps[3], 3),
    event(5, "step_started", { ...steps[4], status: "running" }, 4),
    event(6, "attempt_started", attempts[4], 4),
    event(7, "attempt_finished", attempts[4], 4),
    event(8, "step_finished", steps[4], 4),
    // task_submitted carries a Step body, and a malformed step event may miss
    // its id; neither may become an extra task card.
    event(9, "task_submitted", { ...steps[0], id: "task-child" }, 0),
    event(10, "step_started", { ...steps[0], id: "" }, 0),
  ];
  const detail = vi.fn(async () =>
    Response.json({ run, steps, attempts, cursor: 8 }),
  );
  vi.stubGlobal(
    "EventSource",
    class {
      onmessage?: (event: MessageEvent) => void;
      close() {}
    },
  );
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string) => {
      if (path === "/api/v1/system") return Response.json(system);
      if (path === "/api/v1/workspaces")
        return Response.json({ items: [{ id: "ws", name: "合成工作区" }] });
      if (path.endsWith("/agents")) return Response.json({ items: [agent] });
      if (path.startsWith("/api/v1/workspaces/ws/threads"))
        return Response.json({ items: [thread], next_cursor: "" });
      if (path.startsWith("/api/v1/threads/thread?"))
        return Response.json({
          thread,
          messages: { items: [], next_cursor: "" },
          runs: [run],
          sources: [],
        });
      if (path === "/api/v1/runs/run") return detail();
      if (path.startsWith("/api/v1/runs/run/event-history"))
        return Response.json({ items: recent, next_cursor: "" });
      return Response.json({ items: [] });
    }),
  );
  render(<App />);
  await screen.findByTestId("run-process");
  const list = await screen.findByRole("list", { name: "协作任务" });
  const tasks = within(list);
  await waitFor(() => expect(detail).toHaveBeenCalled());
  await waitFor(() => expect(tasks.getAllByText(/1 次尝试/)).toHaveLength(5));
  expect(Array.from(list.children)).toHaveLength(5);
  for (const summary of list.querySelectorAll("summary"))
    await userEvent.click(summary);
  await waitFor(() => expect(tasks.getAllByText(/第 1 次/)).toHaveLength(5));
  for (const name of names) expect(tasks.getByText(name)).toBeVisible();
});

it("applies a terminal seed snapshot before one bounded refresh replaces the page", async () => {
  history.replaceState({}, "", "/w/ws/t/thread");
  const agent = {
    id: "one",
    workspace_id: "ws",
    display_name: "合成成员",
    handle: "synthetic",
    aliases: [],
    role_description: "",
    model: "default",
    executor: "claude",
    disabled: false,
    revision: 1,
  } as Agent;
  const thread = {
    id: "thread",
    workspace_id: "ws",
    title: "终态种子",
    agent_ids: ["one"],
    revision: 1,
  };
  const runningRun = {
    id: "run",
    agents: [agent],
    status: "running",
    created_at: "2026-10-26T00:00:00Z",
  } as unknown as Run;
  const finishedRun = {
    ...runningRun,
    status: "succeeded",
    finished_at: "2026-10-26T00:05:00Z",
    error: "",
  } as unknown as Run;
  const step = {
    id: "step",
    run_id: "run",
    agent_id: "one",
    agent_name: "合成成员",
    instruction: "完成收尾",
    role: "researcher",
    depends_on: [],
    status: "succeeded",
    error: "",
    started_at: "2026-10-26T00:00:00Z",
    deadline_at: "2026-10-26T00:10:00Z",
  } as Step;
  const message = (content: string, status: string) => ({
    id: "message",
    thread_id: "thread",
    run_id: "run",
    step_id: "step",
    agent_id: "one",
    agent_name: "合成成员",
    role: "assistant",
    status,
    content,
    created_at: "2026-10-26T00:00:00Z",
  });
  let threadCalls = 0;
  let releaseRefresh = () => {};
  const refreshGate = new Promise<void>((resolve) => {
    releaseRefresh = resolve;
  });
  let streams = 0;
  vi.stubGlobal(
    "EventSource",
    class {
      constructor() {
        streams++;
      }
      onmessage?: (event: MessageEvent) => void;
      close() {}
    },
  );
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string) => {
      if (path === "/api/v1/system") return Response.json(system);
      if (path === "/api/v1/workspaces")
        return Response.json({ items: [{ id: "ws", name: "合成工作区" }] });
      if (path.endsWith("/agents")) return Response.json({ items: [agent] });
      if (path.startsWith("/api/v1/workspaces/ws/threads"))
        return Response.json({ items: [thread], next_cursor: "" });
      if (path.startsWith("/api/v1/threads/thread?")) {
        threadCalls++;
        if (threadCalls > 1) await refreshGate;
        const terminal = threadCalls > 1;
        return Response.json({
          thread,
          messages: {
            items: [
              message(
                terminal ? "新的完整回复" : "旧的回复",
                terminal ? "completed" : "processing",
              ),
            ],
            next_cursor: "",
          },
          runs: [terminal ? finishedRun : runningRun],
          sources: [],
        });
      }
      if (path.endsWith("/artifacts")) return Response.json({ items: [] });
      if (path === "/api/v1/runs/run")
        return Response.json({
          run: finishedRun,
          steps: [step],
          attempts: [],
          cursor: 2,
        });
      if (path.startsWith("/api/v1/runs/run/event-history"))
        return Response.json({
          items: [
            {
              schema_version: 1,
              run_id: "run",
              seq: 1,
              type: "message_delta",
              occurred_at: "",
              agent_id: "one",
              step_id: "step",
              data: {
                message_id: "message",
                mode: "snapshot",
                message: message("新的完整回复", "completed"),
              },
            },
            {
              schema_version: 1,
              run_id: "run",
              seq: 2,
              type: "run_finished",
              occurred_at: "",
              data: finishedRun,
            },
          ],
          next_cursor: "",
        });
      return Response.json({ items: [] });
    }),
  );
  render(<App />);
  const user = userEvent.setup();
  await waitFor(() => expect(threadCalls).toBe(2));
  expect((await screen.findAllByText("新的完整回复")).length).toBeGreaterThan(
    0,
  );
  expect(screen.getByTestId("run-status")).toHaveTextContent("已完成");
  expect(screen.queryByText("生成中")).toBeNull();
  expect(streams).toBe(0);

  releaseRefresh();
  await act(async () => {
    await refreshGate;
  });
  expect(screen.getAllByText("新的完整回复").length).toBeGreaterThan(0);
  expect(screen.getByTestId("run-status")).toHaveTextContent("已完成");
  await screen.findByTestId("run-process");
  const tasks = within(screen.getByRole("list", { name: "协作任务" }));
  expect(tasks.getByText("已完成")).toBeVisible();
  await user.click(tasks.getByText("合成成员", { selector: "strong" }));
  expect(tasks.getByText(/开始：/)).toBeVisible();
  expect(tasks.getByText(/截止：/)).toBeVisible();
});

it("keeps newer streamed text when an earlier thread refresh resolves late", async () => {
  history.replaceState({}, "", "/w/ws/t/thread");
  const agent = {
    id: "one",
    workspace_id: "ws",
    display_name: "合成成员",
    handle: "synthetic",
    aliases: [],
    role_description: "",
    model: "default",
    executor: "claude",
    disabled: false,
    revision: 1,
  } as Agent;
  const thread = {
    id: "thread",
    workspace_id: "ws",
    title: "延迟快照",
    agent_ids: ["one"],
    revision: 1,
  };
  const run = {
    id: "run",
    agents: [agent],
    status: "running",
    created_at: "2026-10-26T00:00:00Z",
  } as unknown as Run;
  const message = {
    id: "message",
    thread_id: "thread",
    run_id: "run",
    step_id: "step",
    agent_id: "one",
    agent_name: "合成成员",
    role: "assistant",
    status: "processing",
    content: "旧回复",
    created_at: "2026-10-26T00:00:00Z",
  };
  const page = (content: string, status: string) =>
    Response.json({
      thread,
      messages: { items: [{ ...message, content, status }], next_cursor: "" },
      runs: [run],
      sources: [],
    });
  let threadCalls = 0;
  let releaseStale = () => {};
  const staleGate = new Promise<void>((resolve) => {
    releaseStale = resolve;
  });
  const streams: { onmessage?: (event: MessageEvent) => void }[] = [];
  vi.stubGlobal(
    "EventSource",
    class {
      constructor() {
        streams.push(this);
      }
      onmessage?: (event: MessageEvent) => void;
      close() {}
    },
  );
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string) => {
      if (path === "/api/v1/system") return Response.json(system);
      if (path === "/api/v1/workspaces")
        return Response.json({ items: [{ id: "ws", name: "合成工作区" }] });
      if (path.endsWith("/agents")) return Response.json({ items: [agent] });
      if (path.startsWith("/api/v1/workspaces/ws/threads"))
        return Response.json({ items: [thread], next_cursor: "" });
      if (path.startsWith("/api/v1/threads/thread?")) {
        threadCalls++;
        if (threadCalls === 1) return page("旧回复", "processing");
        if (threadCalls === 2) {
          // This response snapshot predates the delta it will deliver after.
          const stale = page("旧回复", "processing");
          await staleGate;
          return stale;
        }
        return page("最新预览", "completed");
      }
      if (path.endsWith("/artifacts")) return Response.json({ items: [] });
      if (path === "/api/v1/runs/run")
        return Response.json({ run, steps: [], attempts: [], cursor: 0 });
      if (path.startsWith("/api/v1/runs/run/event-history"))
        return Response.json({ items: [], next_cursor: "" });
      return Response.json({ items: [] });
    }),
  );
  render(<App />);
  expect(await screen.findByText("旧回复")).toBeVisible();
  await waitFor(() => expect(threadCalls).toBe(2));
  await waitFor(() => expect(streams.at(-1)).toBeTruthy());
  act(() =>
    streams.at(-1)?.onmessage?.({
      data: JSON.stringify({
        run_id: "run",
        seq: 1,
        type: "message_delta",
        data: {
          message_id: "message",
          mode: "snapshot",
          message: {
            id: "message",
            content: "最新预览",
            content_bytes: 12,
            status: "completed",
          },
        },
      }),
    } as MessageEvent),
  );
  expect(await screen.findByText("最新预览")).toBeVisible();
  expect(screen.queryByText("生成中")).toBeNull();

  releaseStale();
  await act(async () => {
    await staleGate;
  });
  expect(screen.getByText("最新预览")).toBeVisible();
  expect(screen.queryByText("旧回复")).toBeNull();
  expect(screen.queryByText("生成中")).toBeNull();
});

it("discards steps loaded by a refresh generation that started earlier", async () => {
  history.replaceState({}, "", "/w/ws/t/thread");
  const agent = {
    id: "one",
    workspace_id: "ws",
    display_name: "合成成员",
    handle: "synthetic",
    aliases: [],
    role_description: "",
    model: "default",
    executor: "claude",
    disabled: false,
    revision: 1,
  } as Agent;
  const thread = {
    id: "thread",
    workspace_id: "ws",
    title: "旧代次",
    agent_ids: ["one"],
    revision: 1,
  };
  const runningRun = {
    id: "run",
    agents: [agent],
    status: "running",
    created_at: "2026-10-26T00:00:00Z",
  } as unknown as Run;
  const finishedRun = {
    ...runningRun,
    status: "succeeded",
    finished_at: "2026-10-26T00:05:00Z",
    error: "",
  } as unknown as Run;
  const step = (instruction: string, status: string) =>
    ({
      id: "step",
      run_id: "run",
      agent_id: "one",
      agent_name: "合成成员",
      instruction,
      role: "researcher",
      depends_on: [],
      status,
      error: "",
    }) as Step;
  let detailCalls = 0;
  let releaseOldDetail = () => {};
  const detailGate = new Promise<void>((resolve) => {
    releaseOldDetail = resolve;
  });
  let threadCalls = 0;
  vi.stubGlobal(
    "EventSource",
    class {
      onmessage?: (event: MessageEvent) => void;
      close() {}
    },
  );
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string) => {
      if (path === "/api/v1/system") return Response.json(system);
      if (path === "/api/v1/workspaces")
        return Response.json({ items: [{ id: "ws", name: "合成工作区" }] });
      if (path.endsWith("/agents")) return Response.json({ items: [agent] });
      if (path.startsWith("/api/v1/workspaces/ws/threads"))
        return Response.json({ items: [thread], next_cursor: "" });
      if (path.startsWith("/api/v1/threads/thread?")) {
        threadCalls++;
        const terminal = threadCalls > 1;
        return Response.json({
          thread,
          messages: { items: [], next_cursor: "" },
          runs: [terminal ? finishedRun : runningRun],
          sources: [],
        });
      }
      if (path.endsWith("/artifacts")) return Response.json({ items: [] });
      if (path === "/api/v1/runs/run") {
        detailCalls++;
        if (detailCalls === 1) {
          const stale = Response.json({
            run: runningRun,
            steps: [step("旧版任务说明", "running")],
            attempts: [],
            cursor: 0,
          });
          await detailGate;
          return stale;
        }
        return Response.json({
          run: finishedRun,
          steps: [step("新版任务说明", "succeeded")],
          attempts: [],
          cursor: 2,
        });
      }
      if (path.startsWith("/api/v1/runs/run/event-history"))
        return Response.json({ items: [], next_cursor: "" });
      return Response.json({ items: [] });
    }),
  );
  render(<App />);
  await waitFor(() => expect(threadCalls).toBe(2));
  releaseOldDetail();
  await act(async () => {
    await detailGate;
  });
  await screen.findByTestId("run-process");
  const tasks = within(await screen.findByRole("list", { name: "协作任务" }));
  await userEvent.click(tasks.getByText("合成成员", { selector: "strong" }));
  expect(await tasks.findByText("新版任务说明")).toBeVisible();
  expect(tasks.queryByText("旧版任务说明")).toBeNull();
});

it("ignores replayed and cross-run SSE frames without regressing state", async () => {
  history.replaceState({}, "", "/w/ws/t/thread");
  const agent = {
    id: "one",
    workspace_id: "ws",
    display_name: "合成成员",
    handle: "synthetic",
    aliases: [],
    role_description: "",
    model: "default",
    executor: "claude",
    disabled: false,
    revision: 1,
  } as Agent;
  const thread = {
    id: "thread",
    workspace_id: "ws",
    title: "过期帧测试",
    agent_ids: ["one"],
    revision: 1,
  };
  const run = {
    id: "run",
    agents: [agent],
    status: "running",
    created_at: "2026-10-26T00:00:00Z",
  } as unknown as Run;
  let content = "现有回复";
  const streams: { onmessage?: (event: MessageEvent) => void }[] = [];
  vi.stubGlobal(
    "EventSource",
    class {
      constructor() {
        streams.push(this);
      }
      onmessage?: (event: MessageEvent) => void;
      close() {}
    },
  );
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string) => {
      if (path === "/api/v1/system") return Response.json(system);
      if (path === "/api/v1/workspaces")
        return Response.json({ items: [{ id: "ws", name: "合成工作区" }] });
      if (path.endsWith("/agents")) return Response.json({ items: [agent] });
      if (path.startsWith("/api/v1/workspaces/ws/threads"))
        return Response.json({ items: [thread], next_cursor: "" });
      if (path.startsWith("/api/v1/threads/thread?"))
        return Response.json({
          thread,
          messages: {
            items: [
              {
                id: "message",
                run_id: "run",
                agent_id: "one",
                agent_name: "合成成员",
                role: "assistant",
                status: "processing",
                content,
                created_at: "2026-10-26T00:00:00Z",
              },
            ],
            next_cursor: "",
          },
          runs: [run],
          sources: [],
        });
      if (path === "/api/v1/runs/run")
        return Response.json({ run, steps: [], attempts: [], cursor: 0 });
      if (path.startsWith("/api/v1/runs/run/event-history"))
        return Response.json({ items: [], next_cursor: "" });
      return Response.json({ items: [] });
    }),
  );
  render(<App />);
  await screen.findByText("现有回复");
  await waitFor(() => expect(streams.at(-1)).toBeTruthy());
  act(() =>
    streams.at(-1)?.onmessage?.({
      data: JSON.stringify({
        run_id: "run",
        seq: 10,
        type: "liveness_warning",
        data: { state: "waiting_tool", silence_seconds: 5 },
      }),
    } as MessageEvent),
  );
  await screen.findByText("等待工具 · 已 5 秒");
  act(() =>
    streams.at(-1)?.onmessage?.({
      data: JSON.stringify({
        run_id: "run",
        seq: 11,
        type: "tool_finished",
        data: { tool_call_id: "call", name: "read_file", status: "ok" },
      }),
    } as MessageEvent),
  );
  await waitFor(() =>
    expect(screen.queryByText("等待工具 · 已 5 秒")).toBeNull(),
  );

  // Replayed warning and an outdated snapshot must not roll state back.
  act(() =>
    streams.at(-1)?.onmessage?.({
      data: JSON.stringify({
        run_id: "run",
        seq: 10,
        type: "liveness_warning",
        data: { state: "waiting_tool", silence_seconds: 5 },
      }),
    } as MessageEvent),
  );
  act(() =>
    streams.at(-1)?.onmessage?.({
      data: JSON.stringify({
        run_id: "run",
        seq: 9,
        type: "message_delta",
        data: {
          message_id: "message",
          mode: "snapshot",
          message: {
            id: "message",
            content: "过期回复",
            content_bytes: 12,
            status: "completed",
          },
        },
      }),
    } as MessageEvent),
  );
  expect(screen.queryByText("等待工具 · 已 5 秒")).toBeNull();
  expect(screen.queryByText("过期回复")).toBeNull();

  // A frame belonging to another run is ignored as well.
  act(() =>
    streams.at(-1)?.onmessage?.({
      data: JSON.stringify({
        run_id: "other",
        seq: 12,
        type: "liveness_warning",
        data: { state: "stalled", silence_seconds: 30 },
      }),
    } as MessageEvent),
  );
  expect(screen.queryByText(/长时间无进展/)).toBeNull();

  content = "现有回复新正文";
  act(() =>
    streams.at(-1)?.onmessage?.({
      data: JSON.stringify({
        run_id: "run",
        seq: 12,
        type: "message_delta",
        data: { message_id: "message", mode: "append", text: "新正文" },
      }),
    } as MessageEvent),
  );
  expect(await screen.findByText(/现有回复新正文/)).toBeVisible();
});

it("submits engineering as auto without an analysis/development selector", async () => {
  history.replaceState({}, "", "/w/ws/t/eng");
  const agents: Agent[] = ["dev", "review"].map((id) => ({
    id,
    workspace_id: "ws",
    display_name: id === "dev" ? "开发者" : "复核者",
    handle: id,
    aliases: [],
    role_description: "",
    model: "default",
    executor: "codex",
    disabled: false,
    revision: 1,
  }));
  const thread = {
    id: "eng",
    workspace_id: "ws",
    title: "工程会话",
    agent_ids: ["dev", "review"],
    coordinator_id: "review",
    revision: 1,
    updated_at: "",
  };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string) => {
      if (path === "/api/v1/system") return Response.json(system);
      if (path === "/api/v1/workspaces")
        return Response.json({ items: [{ id: "ws", name: "工作空间" }] });
      if (path === "/api/v1/workspaces/ws/agents")
        return Response.json({ items: agents });
      if (path.startsWith("/api/v1/workspaces/ws/threads"))
        return Response.json({ items: [thread], next_cursor: "" });
      if (path.startsWith("/api/v1/threads/eng?"))
        return Response.json({
          thread,
          messages: { items: [], next_cursor: "" },
          runs: [],
          sources: [],
        });
      return Response.json({ items: [] });
    }),
  );
  render(<App />);
  await screen.findByRole("heading", { name: "工程会话" });
});

it("moves a conversation to the trash without a confirmation dialog", async () => {
  history.replaceState({}, "", "/w/ws");
  const keep = {
    id: "keep",
    workspace_id: "ws",
    title: "待删除会话",
    agent_ids: ["one"],
    coordinator_id: "one",
    revision: 4,
    updated_at: "2026-10-20T00:00:00Z",
    last_run_id: "run",
    last_run_status: "succeeded",
  };
  const agent = {
    id: "one",
    workspace_id: "ws",
    display_name: "布偶猫",
    handle: "ragdoll",
    aliases: [],
    role_description: "",
    model: "default",
    executor: "claude",
    disabled: false,
    revision: 1,
  };
  let deleted = false;
  let method = "";
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string, options?: RequestInit) => {
      if (path === "/api/v1/system") return Response.json(system);
      if (path === "/api/v1/workspaces")
        return Response.json({ items: [{ id: "ws", name: "空间" }] });
      if (path.endsWith("/agents")) return Response.json({ items: [agent] });
      if (path === "/api/v1/settings")
        return Response.json({
          revision: 2,
          default_coordinator_id: "one",
          retention_days: 45,
        });
      if (path.startsWith("/api/v1/workspaces/ws/threads"))
        return Response.json({
          items: deleted ? [] : [keep],
          next_cursor: "",
        });
      if (path === "/api/v1/threads/keep" && options?.method === "DELETE") {
        deleted = true;
        method = options.method;
        return Response.json({
          id: "keep",
          purge_at: "2026-12-04T00:00:00Z",
        });
      }
      return Response.json({ items: [] });
    }),
  );
  render(<App />);
  const user = userEvent.setup();
  await user.click(await screen.findByRole("tab", { name: "会话" }));
  await screen.findByRole("button", { name: "待删除会话" });
  await user.click(
    screen.getByRole("button", { name: "更多会话操作：待删除会话" }),
  );
  await user.click(screen.getByRole("menuitem", { name: "删除" }));
  expect(screen.queryByRole("dialog", { name: "删除会话" })).toBeNull();
  await waitFor(() => expect(deleted).toBe(true));
  expect(method).toBe("DELETE");
  expect(screen.queryByRole("button", { name: "待删除会话" })).toBeNull();
  expect(await screen.findByText("还没有会话")).toBeVisible();
});

it("keeps the conversation and reports why an immediate trash move was refused", async () => {
  history.replaceState({}, "", "/w/ws");
  const keep = {
    id: "keep",
    workspace_id: "ws",
    title: "待删除会话",
    agent_ids: ["one"],
    coordinator_id: "one",
    revision: 4,
    updated_at: "2026-10-20T00:00:00Z",
    active_run_id: "run",
    active_run_status: "running",
  };
  const agent = {
    id: "one",
    workspace_id: "ws",
    display_name: "布偶猫",
    handle: "ragdoll",
    aliases: [],
    role_description: "",
    model: "default",
    executor: "claude",
    disabled: false,
    revision: 1,
  };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string, options?: RequestInit) => {
      if (path === "/api/v1/system") return Response.json(system);
      if (path === "/api/v1/workspaces")
        return Response.json({ items: [{ id: "ws", name: "空间" }] });
      if (path.endsWith("/agents")) return Response.json({ items: [agent] });
      if (path === "/api/v1/settings")
        return Response.json({
          revision: 2,
          default_coordinator_id: "one",
          retention_days: 7,
        });
      if (path.startsWith("/api/v1/workspaces/ws/threads"))
        return Response.json({ items: [keep], next_cursor: "" });
      if (path === "/api/v1/threads/keep" && options?.method === "DELETE")
        return new Response(
          JSON.stringify({
            error: { message: "有协作正在进行，请先停止再删除" },
          }),
          { status: 409, headers: { "Content-Type": "application/json" } },
        );
      return Response.json({ items: [] });
    }),
  );
  render(<App />);
  const user = userEvent.setup();
  await user.click(await screen.findByRole("tab", { name: "会话" }));
  await screen.findByRole("button", { name: "待删除会话" });
  await user.click(
    screen.getByRole("button", { name: "更多会话操作：待删除会话" }),
  );
  await user.click(screen.getByRole("menuitem", { name: "删除" }));
  expect(
    await screen.findByText("有协作正在进行，请先停止再删除"),
  ).toBeVisible();
  expect(screen.getByRole("button", { name: "待删除会话" })).toBeVisible();
});

it("refreshes the visible sidebar from bounded polling", async () => {
  history.replaceState({}, "", "/w/ws?view=conversation");
  Object.defineProperty(document, "visibilityState", {
    configurable: true,
    value: "visible",
  });
  let threads: Thread[] = [
    {
      id: "status",
      workspace_id: "ws",
      title: "状态会话",
      agent_ids: ["one"],
      coordinator_id: "one",
      revision: 1,
      updated_at: "2026-10-20T00:00:00Z",
      active_run_id: "run",
      active_run_status: "running",
    },
  ];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string) => {
      if (path === "/api/v1/system") return Response.json(system);
      if (path === "/api/v1/workspaces")
        return Response.json({ items: [{ id: "ws", name: "空间" }] });
      if (path.startsWith("/api/v1/workspaces/ws/threads"))
        return Response.json({ items: threads, next_cursor: "" });
      return Response.json({ items: [] });
    }),
  );
  let poll: (() => void) | undefined;
  vi.spyOn(globalThis, "setInterval").mockImplementation((handler) => {
    poll = handler as () => void;
    return 1 as unknown as ReturnType<typeof setInterval>;
  });
  render(<App />);
  expect(
    await screen.findByRole("status", { name: "运行状态：执行中" }),
  ).toBeVisible();
  threads = [
    {
      ...threads[0],
      active_run_id: undefined,
      active_run_status: undefined,
      last_run_id: "run",
      last_run_status: "succeeded",
      unread: true,
    },
  ];
  expect(poll).toBeTruthy();
  await act(async () => {
    poll?.();
    await Promise.resolve();
  });
  await waitFor(() => {
    expect(
      screen.queryByRole("status", { name: "运行状态：执行中" }),
    ).toBeNull();
    expect(screen.getByTestId("thread-unread-dot-status")).toBeVisible();
  });
});

it("saves retention with the current revision and keeps collaboration settings", async () => {
  history.replaceState({}, "", "/w/ws");
  const settings = {
    revision: 7,
    default_coordinator_id: "one",
    retention_days: 30,
  };
  let patch: { headers: Headers; body: Record<string, unknown> } | undefined;
  const agent = {
    id: "one",
    workspace_id: "ws",
    display_name: "布偶猫",
    handle: "ragdoll",
    aliases: [],
    role_description: "",
    model: "default",
    executor: "claude",
    disabled: false,
    revision: 1,
  };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string, options?: RequestInit) => {
      if (path === "/api/v1/system") return Response.json(system);
      if (path === "/api/v1/workspaces")
        return Response.json({ items: [{ id: "ws", name: "空间" }] });
      if (path.endsWith("/agents")) return Response.json({ items: [agent] });
      if (path === "/api/v1/settings" && options?.method === "PATCH") {
        patch = {
          headers: new Headers(options.headers),
          body: JSON.parse(String(options.body)),
        };
        return Response.json({
          ...settings,
          ...patch.body,
          revision: 8,
        });
      }
      if (path === "/api/v1/settings") return Response.json(settings);
      if (path === "/api/v1/trash") return Response.json({ items: [] });
      if (path === "/api/v1/agents") return Response.json({ items: [agent] });
      return Response.json({ items: [] });
    }),
  );
  render(<App />);
  const user = userEvent.setup();
  await openSettings(user);
  await user.click(screen.getByRole("button", { name: "回收站" }));
  expect(await screen.findByText("回收站为空。")).toBeVisible();
  const days = screen.getByLabelText("回收站保留天数");
  await user.clear(days);
  await user.type(days, "60");
  await user.click(screen.getByRole("button", { name: "保存保留周期" }));
  await waitFor(() => expect(patch).toBeTruthy());
  expect(patch?.headers.get("If-Match")).toBe("7");
  expect(patch?.body).toEqual({
    retention_days: 60,
  });
});

it("restores a selected trashed conversation, refreshes the sidebar and keeps settings open", async () => {
  history.replaceState({}, "", "/w/ws");
  const restoredThread = {
    id: "restored",
    workspace_id: "ws",
    title: "已恢复会话",
    agent_ids: ["one"],
    coordinator_id: "one",
    revision: 9,
    updated_at: "2026-10-20T00:00:00Z",
  };
  let restored = false;
  const agent = {
    id: "one",
    workspace_id: "ws",
    display_name: "布偶猫",
    handle: "ragdoll",
    aliases: [],
    role_description: "",
    model: "default",
    executor: "claude",
    disabled: false,
    revision: 1,
  };
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string, options?: RequestInit) => {
      if (path === "/api/v1/system") return Response.json(system);
      if (path === "/api/v1/workspaces")
        return Response.json({ items: [{ id: "ws", name: "空间" }] });
      if (path.endsWith("/agents")) return Response.json({ items: [agent] });
      if (path === "/api/v1/settings")
        return Response.json({
          revision: 2,
          default_coordinator_id: "one",
          retention_days: 30,
        });
      if (path === "/api/v1/trash")
        return Response.json({
          items: [
            {
              thread: {
                ...restoredThread,
                revision: 8,
                deleted_at: "2026-10-01T00:00:00Z",
                purge_at: "2026-10-31T00:00:00Z",
              },
              workspace_name: "空间",
            },
          ],
        });
      if (
        path === "/api/v1/threads/restored/restore" &&
        options?.method === "POST"
      ) {
        restored = true;
        return Response.json(restoredThread);
      }
      if (path.startsWith("/api/v1/workspaces/ws/threads"))
        return Response.json({
          items: restored ? [restoredThread] : [],
          next_cursor: "",
        });
      if (path.startsWith("/api/v1/threads/restored?"))
        return Response.json({
          thread: restoredThread,
          messages: { items: [], next_cursor: "" },
          runs: [],
          sources: [],
        });
      if (path.endsWith("/artifacts")) return Response.json({ items: [] });
      return Response.json({ items: [] });
    }),
  );
  render(<App />);
  const user = userEvent.setup();
  await openSettings(user);
  await user.click(screen.getByRole("button", { name: "回收站" }));
  await user.click(
    await screen.findByRole("checkbox", { name: "选择会话：已恢复会话" }),
  );
  await user.click(screen.getByRole("button", { name: "恢复所选" }));
  expect(await screen.findByText("回收站为空。")).toBeVisible();
  expect(screen.getByRole("region", { name: "设置" })).toBeVisible();
  expect(location.pathname).toBe("/w/ws");
  await user.click(screen.getByRole("tab", { name: "会话" }));
  expect(
    await screen.findByRole("button", { name: "已恢复会话" }),
  ).toBeVisible();
});

it("shows an unapplied candidate and applies it only after confirmation", async () => {
  history.replaceState({}, "", "/w/ws/t/thread");
  const thread = {
    id: "thread",
    workspace_id: "ws",
    title: "候选变更测试",
    agent_ids: ["one"],
    revision: 1,
  };
  const agent: Agent = {
    id: "one",
    workspace_id: "ws",
    display_name: "布偶猫",
    handle: "ragdoll",
    aliases: [],
    role_description: "",
    model: "default",
    executor: "claude",
    disabled: false,
    revision: 1,
  };
  const run = {
    id: "run",
    agents: [agent],
    status: "succeeded",
    created_at: "2026-11-16T00:00:00Z",
  } as unknown as Run;
  const execution = {
    id: "execution-one",
    workspace_id: "ws",
    thread_id: "thread",
    kind: "git_worktree",
    path: "/data/worktrees/thread-run",
    canonical_root: "/projects/cocogem",
    base_revision: "abc123",
    tree_digest: "tree-digest",
    owner_member_id: "one",
    lease_owner: "server",
    lease_epoch: 1,
    lease_expires_at: "2026-11-16T10:00:00Z",
    status: "completed",
    observation_completeness: "candidate_tree_only",
    created_at: "2026-11-16T09:00:00Z",
    updated_at: "2026-11-16T09:30:00Z",
  };
  let candidates = [
    {
      execution,
      verification: {
        state: "verified",
        changed_paths: ["internal/execution/manager.go"],
        diff_source_ids: ["diff-1"],
        test_source_ids: ["test-1"],
        tree_digest: "tree-digest",
      },
    },
  ];
  const applied: string[] = [];
  const fetcher = vi.fn(async (path: string, options?: RequestInit) => {
    if (path === "/api/v1/system") return Response.json(system);
    if (path === "/api/v1/workspaces")
      return Response.json({ items: [{ id: "ws", name: "研究室" }] });
    if (path.endsWith("/agents")) return Response.json({ items: [agent] });
    if (path.startsWith("/api/v1/workspaces/ws/threads"))
      return Response.json({ items: [thread], next_cursor: "" });
    if (path.startsWith("/api/v1/threads/thread?"))
      return Response.json({
        thread,
        messages: { items: [], next_cursor: "" },
        runs: [run],
        sources: [],
      });
    if (path === "/api/v1/threads/thread/candidates")
      return Response.json({ items: candidates });
    if (path === "/api/v1/threads/thread/candidates/execution-one/diff")
      return Response.json({
        id: "execution-one",
        diff: [
          "diff --git a/internal/execution/manager.go b/internal/execution/manager.go",
          "index 1111111..2222222 100644",
          "--- a/internal/execution/manager.go",
          "+++ b/internal/execution/manager.go",
          "@@ -1,1 +1,2 @@",
          " package execution",
          "+// updated",
        ].join("\n"),
      });
    if (
      path === "/api/v1/threads/thread/candidates/execution-one/apply" &&
      options?.method === "POST"
    ) {
      applied.push(path);
      candidates = [];
      return Response.json({ ...execution, status: "applied" });
    }
    if (path.endsWith("/artifacts")) return Response.json({ items: [] });
    return Response.json({ items: [] });
  });
  vi.stubGlobal("fetch", fetcher);
  render(<App />);
  const user = userEvent.setup();

  // Pending changes live in the right collaboration sidebar, not above the composer.
  const panel = await screen.findByTestId("candidate-changes-panel");
  expect(panel).toBeVisible();
  expect(screen.getByRole("tab", { name: /变更/ })).toHaveAttribute(
    "aria-selected",
    "true",
  );
  expect(screen.getByRole("button", { name: "收起变更面板" })).toBeVisible();
  expect(
    within(screen.getByRole("main")).queryByLabelText("候选变更"),
  ).toBeNull();
  expect(within(panel).getByText("已验证")).toBeVisible();
  expect(within(panel).getByText("manager.go")).toBeVisible();
  expect(within(panel).getByText("internal/execution")).toBeVisible();
  expect(applied).toHaveLength(0);

  await user.click(
    within(panel).getByRole("button", { name: "应用到项目目录" }),
  );
  expect(applied).toHaveLength(0);
  await user.click(within(panel).getByRole("button", { name: "确认应用" }));

  await waitFor(() => expect(applied).toHaveLength(1));
  await waitFor(() =>
    expect(
      screen.queryByTestId("candidate-changes-panel"),
    ).not.toBeInTheDocument(),
  );
  expect(
    screen.queryByRole("button", { name: /变更面板|查看变更文件/ }),
  ).not.toBeInTheDocument();
});

it("renders a replying member's chat card, thinking chain, and collapsed tools immediately from SSE", async () => {
  history.replaceState({}, "", "/w/ws/t/thread");
  const agent = {
    id: "orange",
    workspace_id: "ws",
    display_name: "橘猫",
    handle: "orange",
    aliases: [],
    role_description: "",
    model: "default",
    executor: "claude",
    disabled: false,
    revision: 1,
  } as Agent;
  const thread = {
    id: "thread",
    workspace_id: "ws",
    title: "实时流式测试",
    agent_ids: ["orange"],
    revision: 1,
  };
  const run = {
    id: "run",
    workspace_id: "ws",
    thread_id: "thread",
    agents: [agent],
    status: "running",
    created_at: "2026-10-26T00:00:00Z",
  } as unknown as Run;
  const streams: { onmessage?: (event: MessageEvent) => void }[] = [];
  vi.stubGlobal(
    "EventSource",
    class {
      constructor() {
        streams.push(this);
      }
      onmessage?: (event: MessageEvent) => void;
      close() {}
    },
  );
  // Thread page never returns the new message over HTTP to prove SSE alone renders it immediately.
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string) => {
      if (path === "/api/v1/system") return Response.json(system);
      if (path === "/api/v1/workspaces")
        return Response.json({ items: [{ id: "ws", name: "工作区" }] });
      if (path.endsWith("/agents")) return Response.json({ items: [agent] });
      if (path.startsWith("/api/v1/workspaces/ws/threads"))
        return Response.json({ items: [thread], next_cursor: "" });
      if (path.startsWith("/api/v1/threads/thread?"))
        return Response.json({
          thread,
          messages: { items: [], next_cursor: "" },
          runs: [run],
          sources: [],
        });
      if (path === "/api/v1/runs/run")
        return Response.json({ run, steps: [], attempts: [], cursor: 0 });
      if (path.startsWith("/api/v1/runs/run/event-history"))
        return Response.json({ items: [], next_cursor: "" });
      return Response.json({ items: [] });
    }),
  );
  render(<App />);
  await screen.findByRole("heading", { name: "实时流式测试" });
  await waitFor(() => expect(streams).toHaveLength(1));

  act(() => {
    const emit = (payload: Record<string, unknown>) =>
      streams[0].onmessage?.({
        data: JSON.stringify({
          schema_version: 1,
          run_id: "run",
          occurred_at: "2026-10-26T00:00:01Z",
          ...payload,
        }),
      } as MessageEvent);
    emit({
      seq: 1,
      type: "step_started",
      step_id: "step-1",
      agent_id: "orange",
      data: {
        id: "step-1",
        run_id: "run",
        agent_id: "orange",
        agent_name: "橘猫",
        role: "responder",
        status: "running",
      },
    });
    emit({
      seq: 2,
      type: "message_started",
      step_id: "step-1",
      agent_id: "orange",
      data: {
        id: "msg-1",
        run_id: "run",
        thread_id: "thread",
        step_id: "step-1",
        agent_id: "orange",
        agent_name: "橘猫",
        role: "assistant",
        status: "processing",
        content: "",
        created_at: "2026-10-26T00:00:01Z",
      },
    });
    emit({
      seq: 3,
      type: "thinking_delta",
      step_id: "step-1",
      agent_id: "orange",
      data: { attempt_id: "att-1", block_id: "b1", text: "正在分析任务依赖" },
    });
    emit({
      seq: 4,
      type: "tool_started",
      step_id: "step-1",
      agent_id: "orange",
      data: {
        tool_call_id: "call-1",
        name: "read_file",
        input: { path: "README.md" },
      },
    });
  });

  // Chat card + live chronological process appear immediately from SSE.
  const block = await screen.findByTestId("tool-activity");
  expect(within(block).getByText("正在分析任务依赖")).toBeVisible();
  const toolButton = within(block).getByRole("button", {
    name: /读取文件 · README\.md/,
  });
  expect(toolButton).toHaveAttribute("aria-expanded", "false");
});

it("still applies live SSE message_delta and thinking_delta after event-history fails during seed", async () => {
  history.replaceState({}, "", "/w/ws/t/thread");
  const agent = {
    id: "orange",
    workspace_id: "ws",
    display_name: "橘猫",
    handle: "orange",
    aliases: [],
    role_description: "",
    model: "default",
    executor: "claude",
    disabled: false,
    revision: 1,
  } as Agent;
  const thread = {
    id: "thread",
    workspace_id: "ws",
    title: "降级重连测试",
    agent_ids: ["orange"],
    revision: 1,
  };
  const run = {
    id: "run",
    workspace_id: "ws",
    thread_id: "thread",
    agents: [agent],
    status: "running",
    created_at: "2026-10-26T00:00:00Z",
  } as unknown as Run;
  const initialMsg = {
    id: "msg-live",
    run_id: "run",
    thread_id: "thread",
    step_id: "step-1",
    agent_id: "orange",
    agent_name: "橘猫",
    role: "assistant",
    status: "processing",
    content: "",
    created_at: "2026-10-26T00:00:01Z",
  } as Message;
  const streams: { url: string; onmessage?: (event: MessageEvent) => void }[] =
    [];
  vi.stubGlobal(
    "EventSource",
    class {
      url: string;
      constructor(url: string) {
        this.url = url;
        streams.push(this);
      }
      onmessage?: (event: MessageEvent) => void;
      close() {}
    },
  );
  let threadCalls = 0;
  vi.stubGlobal(
    "fetch",
    vi.fn(async (path: string) => {
      if (path === "/api/v1/system") return Response.json(system);
      if (path === "/api/v1/workspaces")
        return Response.json({ items: [{ id: "ws", name: "工作区" }] });
      if (path.endsWith("/agents")) return Response.json({ items: [agent] });
      if (path.startsWith("/api/v1/workspaces/ws/threads"))
        return Response.json({ items: [thread], next_cursor: "" });
      if (path.startsWith("/api/v1/threads/thread?")) {
        threadCalls++;
        // Block background refreshes after the initial load + seed refresh so
        // the assertions below prove SSE applied the delta directly without HTTP.
        if (threadCalls > 2) return new Promise<Response>(() => {});
        return Response.json({
          thread,
          messages: { items: [initialMsg], next_cursor: "" },
          runs: [run],
          sources: [],
        });
      }
      if (path === "/api/v1/runs/run")
        return Response.json({
          run,
          steps: [
            {
              id: "step-1",
              run_id: "run",
              agent_id: "orange",
              agent_name: "橘猫",
              status: "running",
            },
          ],
          attempts: [],
          cursor: 10,
        });
      if (path.startsWith("/api/v1/runs/run/event-history"))
        return new Response(
          JSON.stringify({ error: { message: "temporary history error" } }),
          {
            status: 500,
            headers: { "Content-Type": "application/json" },
          },
        );
      return Response.json({ items: [] });
    }),
  );
  render(<App />);
  await screen.findByRole("heading", { name: "降级重连测试" });
  await waitFor(() => expect(streams).toHaveLength(1));
  expect(streams[0].url).toBe("/api/v1/runs/run/events?after=10");

  // Live frames arriving after cursor=10 must NOT be dropped even though event-history failed.
  act(() => {
    streams[0].onmessage?.({
      data: JSON.stringify({
        schema_version: 1,
        run_id: "run",
        seq: 11,
        type: "thinking_delta",
        step_id: "step-1",
        agent_id: "orange",
        occurred_at: "2026-10-26T00:00:02Z",
        data: { attempt_id: "a1", block_id: "b1", text: "重连后继续思考" },
      }),
    } as MessageEvent);
    streams[0].onmessage?.({
      data: JSON.stringify({
        schema_version: 1,
        run_id: "run",
        seq: 12,
        type: "message_delta",
        step_id: "step-1",
        agent_id: "orange",
        occurred_at: "2026-10-26T00:00:03Z",
        data: {
          message_id: "msg-live",
          mode: "snapshot",
          activity: true,
          message: { ...initialMsg, content: "降级后依然实时流式输出。" },
        },
      }),
    } as MessageEvent);
  });

  const liveArticle = screen
    .getAllByRole("article")
    .find((item) => item.textContent?.includes("降级后依然实时流式输出。"));
  expect(liveArticle).toBeDefined();
  expect(within(liveArticle!).getByText("重连后继续思考")).toBeVisible();
  expect(
    within(liveArticle!).getByText("降级后依然实时流式输出。"),
  ).toBeVisible();
});
