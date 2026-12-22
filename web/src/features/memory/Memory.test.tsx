import { act, cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import type { Artifact, Message } from "../../api/client";
import { chooseOption } from "../../test/select";
import { MemoryContext, type MemoryProject } from "./MemoryContext";
import { MemoryActions } from "./MemoryActions";
import { Learning, MemoryList } from "./MemoryList";
import { TaskDeliverablesSection } from "../tasks/TaskDetailSections";

HTMLDialogElement.prototype.showModal = function () {
  this.setAttribute("open", "");
};
HTMLDialogElement.prototype.close = function () {
  this.removeAttribute("open");
};
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const workspace = { id: "main", name: "数据" };
const context: MemoryProject = {
  workspace,
  workspaces: [workspace, { id: "other", name: "商业" }],
  members: [
    { id: "a", display_name: "阿月" },
    { id: "b", display_name: "小薇" },
  ],
  memoryEnabled: true,
  setMemoryEnabled: async () => {},
};
const message: Message = {
  id: "m",
  thread_id: "th",
  run_id: "run",
  step_id: "step",
  attempt_id: "current",
  agent_id: "a",
  agent_name: "阿月",
  role: "assistant",
  content: "导出 UTF-8 CSV",
  status: "completed",
  created_at: "2026-12-16T07:10:00Z",
};
const entry = {
  id: "mem",
  workspace_id: workspace.id,
  revision: 2,
  generation: 6,
  digest: "abc",
  topic: "导出",
  kind: "knowledge",
  body: message.content,
  scope: "workspace",
  source_thread_id: "th",
  source_message_id: "m",
  recipient_ids: ["a", "b"],
  author_id: "user",
  status: "proposed",
  created_at: message.created_at,
};
const page = { items: [], partial: false };
const record = { ...entry, status: "active", current_revision: 2 };
const history = {
  items: [record],
  affected_threads: 2,
  affected_runs: 3,
  partial: false,
};
function responses(...items: unknown[]) {
  const mock = vi.fn();
  for (const item of items) {
    if (item instanceof Error) mock.mockRejectedValueOnce(item);
    else
      mock.mockResolvedValueOnce(
        item instanceof Response ? item : Response.json(item),
      );
  }
  vi.stubGlobal("fetch", mock);
  return mock;
}

it("makes no background requests and hides actions when memory is disabled or message is restricted", () => {
  const fetch = responses();
  render(
    <>
      <MemoryActions message={message} />
      <MemoryContext value={{ ...context, memoryEnabled: false }}>
        <MemoryActions message={message} />
      </MemoryContext>
      <MemoryContext value={context}>
        <MemoryActions message={{ ...message, audience: "private" }} />
        <MemoryActions
          message={{
            ...message,
            audience: "blind",
            unsealed_at: message.created_at,
          }}
        />
        <MemoryActions message={{ ...message, status: "processing" }} />
      </MemoryContext>
    </>,
  );
  expect(screen.queryAllByRole("button")).toHaveLength(0);
  expect(fetch).not.toHaveBeenCalled();
});

it("toggles workspace long-term memory from Learning settings", async () => {
  const user = userEvent.setup();
  const setMemoryEnabled = vi.fn(async () => {});
  responses(page, page);
  render(
    <MemoryContext value={{ ...context, memoryEnabled: false, setMemoryEnabled }}>
      <Learning />
    </MemoryContext>,
  );
  const toggle = await screen.findByRole("switch", {
    name: "启用本项目长期记忆",
  });
  expect(toggle).not.toBeChecked();
  expect(screen.getByText("已关闭")).toBeVisible();
  await user.click(toggle);
  expect(setMemoryEnabled).toHaveBeenCalledWith(true);
});

it("shows error when toggling workspace memory fails", async () => {
  const user = userEvent.setup();
  const setMemoryEnabled = vi.fn(async () => {
    throw new Error("保存失败");
  });
  responses(page);
  render(
    <MemoryContext value={{ ...context, memoryEnabled: false, setMemoryEnabled }}>
      <Learning />
    </MemoryContext>,
  );
  await user.click(
    await screen.findByRole("switch", { name: "启用本项目长期记忆" }),
  );
  expect(await screen.findByRole("alert")).toHaveTextContent("保存失败");
});

it("requires an explicit confirmation for all revisions and hides forgotten text even on delayed cleanup", async () => {
  const user = userEvent.setup();
  const forgotten = {
    id: entry.id,
    status: "forgotten",
    generation: 7,
    revision: 2,
    cleanup_pending: true,
  };
  const fetch = responses(
    history,
    history,
    forgotten,
    { ...page, items: [forgotten] },
    page,
  );
  render(
    <MemoryContext value={context}>
      <MemoryList />
    </MemoryContext>,
  );
  await user.click(await screen.findByText("导出"));
  await user.click(screen.getByRole("button", { name: "历史" }));
  await user.click(await screen.findByRole("button", { name: "遗忘" }));
  expect(screen.getByText(/2 个会话.*3 次运行/)).toBeVisible();
  expect(screen.getByText(/无法追回/)).toBeVisible();
  const confirm = screen.getByRole("button", { name: "确认遗忘" });
  expect(confirm).toBeDisabled();
  expect(fetch.mock.calls.filter(([, o]) => o.method === "POST")).toHaveLength(
    0,
  );
  await user.click(screen.getByLabelText("永久遗忘全部版本"));
  await user.click(confirm);
  expect(await screen.findByText(/本机已阻断/)).toBeVisible();
  expect(await screen.findByText(/正在清理/)).toBeVisible();
  expect(screen.queryByText(entry.body)).toBeNull();
  expect(screen.queryByText("导出")).toBeNull();
  expect(JSON.parse(fetch.mock.calls[2][1].body)).toMatchObject({
    action: "forget",
    confirm_forget: true,
    revision: 2,
    digest: entry.digest,
  });
});

it("reviews a corrected version without granting any new recipients", async () => {
  const user = userEvent.setup();
  const updated = {
    ...entry,
    revision: 3,
    current_revision: 2,
    body: "使用 JSON",
    generation: 7,
  };
  const fetch = responses(history, history, updated);
  render(
    <MemoryContext value={context}>
      <MemoryActions message={message} />
    </MemoryContext>,
  );
  await user.click(screen.getByRole("button", { name: "记住" }));
  await user.click(await screen.findByRole("button", { name: "历史" }));
  await user.click(await screen.findByRole("button", { name: "纠正" }));
  const input = screen.getByLabelText("更正后的摘录");
  expect(input).toHaveValue(entry.body);
  await user.clear(input);
  await user.type(input, updated.body);
  await user.click(screen.getByRole("button", { name: "提交更正" }));
  expect(await screen.findByText(/仍使用 v2/)).toBeVisible();
  expect(screen.getByRole("button", { name: "批准使用" })).toBeVisible();
  const command = JSON.parse(fetch.mock.calls[2][1].body);
  expect(command).toMatchObject({
    action: "correct",
    revision: entry.revision,
    digest: entry.digest,
    correction: { topic: entry.topic, body: updated.body },
  });
  expect(command.correction).not.toHaveProperty("recipient_ids");
  expect(fetch.mock.calls.filter(([, o]) => o.method === "POST")).toHaveLength(
    1,
  );
});

it("binds a source and explicit recipients, retries the same proposal and approves only the returned revision", async () => {
  const user = userEvent.setup();
  const fetch = responses(page, Error("断网"), entry, {
    ...entry,
    status: "active",
  });
  render(
    <MemoryContext value={context}>
      <MemoryActions message={message} />
    </MemoryContext>,
  );
  expect(fetch).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "记住" }));
  expect(fetch.mock.calls[0][0]).toContain("source_message_id=m");
  expect(screen.getByLabelText("摘录")).toHaveValue(message.content);
  await user.type(screen.getByLabelText("主题"), entry.topic);
  await user.click(screen.getByRole("button", { name: "保存提案" }));
  expect(await screen.findByRole("alert")).toHaveTextContent("断网");
  await user.click(screen.getByRole("button", { name: "保存提案" }));
  const sent = JSON.parse(fetch.mock.calls[1][1].body);
  expect(sent).toMatchObject({
    scope: "workspace",
    recipient_ids: ["a", "b"],
    source_message_id: "m",
    source_thread_id: "th",
    request_id: expect.any(String),
  });
  expect(sent.workspace_ids).toBeUndefined();
  expect(JSON.parse(fetch.mock.calls[2][1].body)).toEqual(sent);
  expect(fetch).toHaveBeenCalledTimes(3);
  await user.click(await screen.findByRole("button", { name: "批准使用" }));
  expect(JSON.parse(fetch.mock.calls[3][1].body)).toMatchObject({
    action: "approve",
    revision: 2,
    digest: "abc",
  });
  expect(fetch.mock.calls[3][1].headers["If-Match"]).toBe("6");
  expect(await screen.findByText("已生效")).toBeVisible();
});

it("reads approved excerpts only for the exact attempt and distinguishes a read from a claim", async () => {
  const user = userEvent.setup();
  const use = {
    ...entry,
    run_id: "run",
    step_id: "step",
    member_id: "a",
    attempt_id: "current",
    memory_id: "mem",
    match_reason: "中文短词",
    event: "read",
    excerpt: "核准内容",
  };
  const fetch = responses({
    items: [
      use,
      { ...use, attempt_id: "old", excerpt: "旧回复" },
      { ...use, member_id: "b", excerpt: "别人" },
      { ...use, step_id: "other", excerpt: "不同步骤" },
    ],
  });
  render(
    <MemoryContext value={context}>
      <MemoryActions message={message} />
    </MemoryContext>,
  );
  expect(fetch).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "本次记忆" }));
  expect(await screen.findByText("核准内容")).toBeVisible();
  expect(screen.getByText(/中文短词/)).toBeVisible();
  expect(screen.getByText("已读取")).toBeVisible();
  expect(screen.queryByText(/旧回复|别人|不同步骤|已采纳|声明采用/)).toBeNull();
  expect(screen.getByRole("link", { name: "查看原消息" })).toHaveAttribute(
    "href",
    "/w/main/t/th#message-m",
  );
});

it("keeps cross-project sharing explicit and unavailable for copied messages", async () => {
  const user = userEvent.setup();
  responses(page);
  render(
    <MemoryContext value={context}>
      <MemoryActions message={message} />
    </MemoryContext>,
  );
  await user.click(screen.getByRole("button", { name: "记住" }));
  await user.click(screen.getByLabelText("适用范围"));
  expect(screen.queryByRole("option", { name: "跨项目" })).toBeNull();
});

it("shows saved scope, refreshes stale decisions and never silently retries them", async () => {
  const user = userEvent.setup();
  const fetch = responses(
    { items: [entry] },
    new Response(null, { status: 412 }),
    { items: [{ ...entry, status: "rejected" }] },
  );
  render(
    <MemoryContext value={context}>
      <MemoryList />
    </MemoryContext>,
  );
  await user.click(await screen.findByText("导出"));
  expect(screen.getByText(/阿月、 小薇|阿月、小薇/)).toBeVisible();
  await user.click(screen.getByRole("button", { name: "批准使用" }));
  expect(await screen.findByRole("alert")).toHaveTextContent(/已变化/);
  await user.click(screen.getByRole("button", { name: "重新读取" }));
  expect(
    await screen.findByRole("button", { name: /导出.*已拒绝/ }),
  ).toBeVisible();
  expect(
    fetch.mock.calls.filter(([, opts]) => opts.method === "POST"),
  ).toHaveLength(1);
});

it("drops late responses and pagination when the query changes", async () => {
  const user = userEvent.setup();
  let release!: (response: Response) => void;
  const fetch = vi
    .fn()
    .mockReturnValueOnce(
      new Promise<Response>((resolve) => {
        release = resolve;
      }),
    )
    .mockResolvedValueOnce(Response.json(page));
  vi.stubGlobal("fetch", fetch);
  render(
    <MemoryContext value={context}>
      <MemoryList />
    </MemoryContext>,
  );
  await chooseOption(user, screen.getByLabelText("筛选状态"), "active");
  await act(async () =>
    release(Response.json({ items: [entry], next_cursor: "secret" })),
  );
  expect(fetch.mock.calls[1][0]).toContain("status=active");
  expect(screen.queryByText(entry.topic)).toBeNull();
  expect(screen.queryByRole("button", { name: "下一页" })).toBeNull();
});

it("requires explicit cross-project consent for the exact proposal and removes it on edits", async () => {
  const user = userEvent.setup();
  const fetch = responses(page, {
    ...entry,
    workspace_id: "",
    source_thread_id: "",
    source_message_id: "",
    scope: "user",
    workspace_ids: ["other"],
  });
  render(
    <MemoryContext value={context}>
      <MemoryList />
    </MemoryContext>,
  );
  await user.click(screen.getByRole("button", { name: "新建记忆" }));
  await user.type(screen.getByLabelText("主题"), "导出");
  await user.type(screen.getByLabelText("摘录"), "使用 CSV");
  await chooseOption(user, screen.getByLabelText("适用范围"), "user");
  await user.click(screen.getByLabelText("商业"));
  await user.click(screen.getByLabelText("小薇"));
  const consent = screen.getByLabelText(/确认向所选项目/);
  const save = screen.getByRole("button", { name: "保存提案" });
  expect(save).toBeDisabled();
  await user.click(consent);
  expect(save).toBeEnabled();
  await user.type(screen.getByLabelText("摘录"), " 文件");
  expect(save).toBeDisabled();
  await user.click(consent);
  await user.click(save);
  const [url, opts] = fetch.mock.calls[1];
  expect(url).toBe("/api/v1/me/memories");
  expect(JSON.parse(opts.body)).toMatchObject({
    scope: "user",
    workspace_ids: ["other"],
    recipient_ids: ["b"],
  });
});

it("offers no direct approval for inferred evidence and requires a reason to defer", async () => {
  const user = userEvent.setup();
  const fetch = responses(
    {
      items: [{ ...entry, author_id: "member:a", evidence_grade: "inference" }],
    },
    { ...entry, status: "deferred" },
    page,
  );
  render(
    <MemoryContext value={context}>
      <MemoryList />
    </MemoryContext>,
  );
  await user.click(await screen.findByText("导出"));
  expect(screen.queryByRole("button", { name: "批准使用" })).toBeNull();
  await user.click(screen.getByRole("button", { name: "推迟" }));
  const confirm = screen.getByRole("button", { name: "确认推迟" });
  expect(confirm).toBeDisabled();
  await user.type(screen.getByLabelText("重新审核条件"), "完成复验");
  await user.click(confirm);
  expect(JSON.parse(fetch.mock.calls[1][1].body)).toMatchObject({
    action: "defer",
    reason: "完成复验",
  });
});

it("compares conflicting claims without presenting either as in use", async () => {
  const user = userEvent.setup();
  const conflict = { ...entry, match_reason: "conflict" };
  const old = {
    ...conflict,
    id: "original",
    body: "导出 JSON",
    status: "active",
  };
  responses({ items: [conflict] }, { items: [conflict, old] });
  render(
    <MemoryContext value={context}>
      <MemoryList />
    </MemoryContext>,
  );
  await user.click(await screen.findByText("导出"));
  expect(await screen.findByText(old.body)).toBeVisible();
  expect(screen.getByText(/新旧要求冲突，暂未使用/)).toBeVisible();
  expect(screen.queryByRole("button", { name: "批准使用" })).toBeNull();
  expect(screen.getByRole("button", { name: "拒绝" })).toBeVisible();
});

it("remembers the delivered message even when the delivery includes a file", async () => {
  const user = userEvent.setup();
  responses(page);
  render(
    <MemoryContext value={context}>
      <TaskDeliverablesSection
        sectionRef={{ current: null }}
        threadID={message.thread_id}
        artifacts={[
          {
            id: "a",
            version: 1,
            title: "文档",
            type: "report",
            created_at: message.created_at,
          } as Artifact,
        ]}
        deliveredMessages={[message]}
        latestRunStatus="succeeded"
        onOpenArtifact={() => {}}
        onOpenThread={() => {}}
      />
    </MemoryContext>,
  );
  await user.click(screen.getByRole("button", { name: "记住交付" }));
  expect(await screen.findByLabelText("摘录")).toHaveValue(message.content);
});

it("removes already-open excerpts on a local revocation and rechecks on the next read", async () => {
  const user = userEvent.setup();
  const active = { ...entry, status: "active" };
  const use = {
    ...entry,
    run_id: "run",
    step_id: "step",
    member_id: "a",
    attempt_id: "current",
    memory_id: "mem",
    event: "read",
    excerpt: "旧内容",
  };
  responses(
    { items: [active] },
    { items: [use] },
    { ...active, status: "revoked" },
    page,
    page,
  );
  render(
    <MemoryContext value={context}>
      <MemoryActions message={message} />
      <MemoryList />
    </MemoryContext>,
  );
  await user.click(screen.getByRole("button", { name: "本次记忆" }));
  expect(await screen.findByText("旧内容")).toBeVisible();
  await user.click(screen.getByText("导出"));
  await user.click(screen.getByRole("button", { name: "撤回" }));
  await user.click(screen.getByRole("button", { name: "确认撤回" }));
  expect(screen.queryByText("旧内容")).toBeNull();
  await user.click(screen.getByRole("button", { name: "本次记忆" }));
  expect(await screen.findByText("这次回复没有记忆记录。")).toBeVisible();
});
