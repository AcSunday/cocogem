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
import type { TaskBoard } from "../../api/client";
import { TaskBoardPage } from "./TaskBoardPage";

const { request } = vi.hoisted(() => ({ request: vi.fn() }));
vi.mock("../../api/http", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../api/http")>()),
  api: request,
}));

HTMLDialogElement.prototype.showModal = function () {
  this.open = true;
};
HTMLDialogElement.prototype.close = function () {
  this.open = false;
};

afterEach(() => {
  cleanup();
  request.mockReset();
  sessionStorage.clear();
});

const task = (
  id: string,
  workspaceID: string,
  status: string,
  lastRunStatus?: string,
) =>
  ({
    task: {
      id,
      workspace_id: workspaceID,
      thread_id: `thread-${id}`,
      current_revision: 1,
      owner_member_id: "owner",
      owner_revision: 1,
      root_task_id: id,
      root_control_epoch: 1,
      budget_account_id: `budget-${id}`,
      collaboration_scope_id: `scope-${id}`,
      status,
      priority: 0,
      evaluation_generation: 1,
      evaluation_status: "incomplete",
      created_at: "2026-11-04T00:00:00Z",
      updated_at: "2026-11-04T00:00:00Z",
    },
    revision: {
      task_id: id,
      revision: 1,
      goal: id,
      scope: [],
      non_goals: [],
      constraint_refs: [],
      acceptance: [],
      input_refs: [],
      allowed_actions: [],
      source_message_id: "message",
      accepted_by: "user",
      acceptance_evidence: "message",
      created_at: "2026-11-04T00:00:00Z",
      digest: id,
    },
    budget: {
      id: `budget-${id}`,
      root_task_id: id,
      policy: {
        auto_continuations: 20,
        parallel_branches: 4,
        writer_branches: 2,
        fix_rounds: 3,
        no_progress_failures: 2,
      },
      sources: {
        auto_continuations: "global",
        parallel_branches: "global",
        writer_branches: "global",
        fix_rounds: "global",
        no_progress_failures: "global",
      },
      revision: 1,
      used_continuations: 0,
      reserved_runs: 0,
      active_branches: 0,
      active_writers: 0,
      fix_rounds_by_issue: {},
      no_progress_by_branch: {},
      updated_at: "2026-11-04T00:00:00Z",
    },
    completions: [],
    last_run_status: lastRunStatus,
  }) as unknown as NonNullable<TaskBoard["tasks"]>[number];

it("shows tasks from every workspace and opens the owning project", async () => {
  request.mockResolvedValue({
    tasks: [
      task("订单幂等", "orders", "active", "running"),
      task("研究缓存", "research", "waiting"),
    ],
    workspaces: { orders: "订单系统", research: "缓存研究" },
    needs_attention: [],
  } satisfies TaskBoard);
  const open = vi.fn();
  const user = userEvent.setup();
  render(<TaskBoardPage onOpenTask={open} />);
  expect(
    await screen.findByRole("heading", { name: "持久任务" }),
  ).toBeVisible();
  expect(
    screen
      .getAllByText("订单系统")
      .find((element) => element.tagName !== "OPTION"),
  ).toBeVisible();
  expect(
    screen
      .getAllByText("缓存研究")
      .find((element) => element.tagName !== "OPTION"),
  ).toBeVisible();
  await user.click(screen.getByRole("button", { name: /研究缓存/ }));
  expect(open).toHaveBeenCalledWith("research", "研究缓存");
});

it("counts current acceptance evidence and excludes children that need revalidation from completed subtasks", async () => {
  const delivered = task("验收父任务", "orders", "ready", "succeeded");
  const criterion = (id: string) => ({
    criterion_id: id,
    statement: id,
    required: true,
    kind: "observable",
    evaluation_policy: "human_confirmed",
    evidence_requirements: [],
  });
  delivered.revision.acceptance = [criterion("a"), criterion("b")];
  delivered.completions = [
    {
      id: "current",
      task_id: delivered.task.id,
      task_revision: delivered.task.current_revision,
      evaluation_generation: delivered.task.evaluation_generation,
      input_snapshot_digest: delivered.revision.digest,
      validity: "current",
      evidence_producer: "human_confirmed",
      created_at: delivered.task.updated_at,
      results: [{ criterion_id: "a", result: "passed" }],
    },
  ] as typeof delivered.completions;
  const accepted = task("已完成的子任务", "orders", "completed", "succeeded");
  accepted.task.parent_id = delivered.task.id;
  const stale = task("需复验的子任务", "orders", "completed", "succeeded");
  stale.task.parent_id = delivered.task.id;
  stale.task.evaluation_status = "needs_revalidation";
  request.mockResolvedValue({
    tasks: [delivered, accepted, stale],
    workspaces: { orders: "订单系统" },
    needs_attention: [],
  } satisfies TaskBoard);

  render(<TaskBoardPage onOpenTask={() => {}} />);
  const parent = (
    await screen.findByRole("button", { name: "验收父任务" })
  ).closest("article")!;
  expect(within(parent).getByText("子任务 1/2")).toBeVisible();
  expect(
    within(parent).getByRole("progressbar", { name: "验收进度" }),
  ).toHaveAttribute("aria-valuetext", "1/2 通过");
});

it("filters by project and status, and keeps the view and filters on return", async () => {
  const delivered = task("等待验收", "orders", "ready", "succeeded");
  const accepted = task("已经验收", "orders", "completed", "succeeded");
  request.mockResolvedValue({
    tasks: [delivered, accepted],
    workspaces: { orders: "订单系统", research: "缓存研究" },
    needs_attention: [],
  } satisfies TaskBoard);
  const user = userEvent.setup();
  const first = render(<TaskBoardPage onOpenTask={() => {}} />);
  await screen.findByRole("heading", { name: "持久任务" });
  expect(screen.getByRole("button", { name: "等待验收" })).toBeVisible();
  expect(screen.getByRole("button", { name: "已经验收" })).toBeVisible();
  await user.click(screen.getByRole("button", { name: "搜索任务" }));
  expect(screen.getByRole("searchbox", { name: "搜索任务" })).toHaveFocus();
  await user.click(screen.getByRole("combobox", { name: "筛选项目" }));
  await user.click(screen.getByRole("option", { name: "订单系统" }));
  expect(screen.getByRole("combobox", { name: "筛选项目" })).toHaveTextContent(
    "订单系统",
  );
  expect(screen.getByRole("button", { name: "已经验收" })).toBeVisible();
  await user.click(screen.getByRole("tab", { name: "轨道" }));
  expect(screen.getByRole("tab", { name: "列表" })).toBeVisible();
  expect(screen.getByRole("region", { name: "待验收任务" })).toHaveTextContent(
    "等待验收",
  );

  await user.click(screen.getByRole("tab", { name: "列表" }));
  await user.click(screen.getByRole("combobox", { name: "筛选状态" }));
  await user.click(screen.getByRole("option", { name: "已验收" }));
  expect(screen.getByRole("button", { name: "已经验收" })).toBeVisible();
  expect(screen.queryByRole("button", { name: "等待验收" })).toBeNull();
  first.unmount();
  render(<TaskBoardPage onOpenTask={() => {}} />);
  await screen.findByRole("heading", { name: "持久任务" });
  expect(screen.getByRole("combobox", { name: "筛选状态" })).toHaveTextContent(
    "已验收",
  );
  expect(screen.getByRole("combobox", { name: "筛选项目" })).toHaveTextContent(
    "订单系统",
  );
  expect(screen.getByRole("tab", { name: "轨道" })).toBeVisible();
});

it("keeps a running task read-only without a manual pause control", async () => {
  const running = task("运行中的任务", "orders", "active", "running");
  request.mockResolvedValue({
    tasks: [running],
    workspaces: { orders: "订单系统" },
    needs_attention: [],
  } satisfies TaskBoard);
  const openThread = vi.fn();
  const user = userEvent.setup();
  render(<TaskBoardPage onOpenTask={() => {}} onOpenThread={openThread} />);
  await screen.findByRole("heading", { name: "持久任务" });
  expect(
    screen.queryByRole("button", { name: "暂停" }),
  ).not.toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "查看执行过程" }));
  expect(openThread).toHaveBeenCalledWith("orders", "thread-运行中的任务");
  expect(request).not.toHaveBeenCalledWith(
    expect.stringContaining("/actions"),
    "POST",
    expect.anything(),
  );
});

it("permanently deletes selected tasks only after confirmation", async () => {
  const first = task("任务甲", "orders", "waiting");
  const second = task("任务乙", "orders", "waiting");
  let board: TaskBoard = {
    tasks: [first, second],
    workspaces: { orders: "订单系统" },
    needs_attention: [],
  };
  request.mockImplementation(
    async (path: string, method?: string, body?: unknown) => {
      if (path === "/api/v1/tasks/delete") {
        expect(method).toBe("POST");
        expect(body).toEqual({
          task_ids: expect.arrayContaining(["任务甲", "任务乙"]),
        });
        board = { ...board, tasks: [] };
        return { deleted: ["任务甲", "任务乙"], count: 2 };
      }
      if (path === "/api/v1/tasks") return board;
      return { items: [] };
    },
  );
  const user = userEvent.setup();
  render(<TaskBoardPage onOpenTask={() => {}} />);
  await screen.findByRole("heading", { name: "持久任务" });
  await user.click(screen.getByRole("button", { name: "选择" }));
  await user.click(screen.getByRole("button", { name: "全选当前" }));
  expect(screen.getByText("已选 2 项")).toBeVisible();
  await user.click(screen.getByRole("button", { name: "永久删除所选" }));
  const dialog = screen.getByRole("dialog", { name: "确认永久删除任务" });
  expect(dialog).toHaveTextContent("无法恢复");
  await user.click(within(dialog).getByRole("button", { name: "永久删除" }));
  await waitFor(() =>
    expect(request).toHaveBeenCalledWith("/api/v1/tasks/delete", "POST", {
      task_ids: expect.arrayContaining(["任务甲", "任务乙"]),
    }),
  );
  expect(await screen.findByRole("status")).toHaveTextContent(
    "已永久删除 2 个任务",
  );
  expect(
    screen.queryByRole("button", { name: /任务甲/ }),
  ).not.toBeInTheDocument();
});

it("puts a stopped run in the attention stream with a real next action", async () => {
  const stopped = task("停止的任务", "orders", "ready", "canceled");
  request.mockResolvedValue({
    tasks: [stopped],
    workspaces: { orders: "订单系统" },
    needs_attention: [],
  } satisfies TaskBoard);
  render(<TaskBoardPage onOpenTask={() => {}} />);
  await screen.findByRole("heading", { name: "持久任务" });
  const attention = screen.getByRole("article");
  expect(attention).toHaveTextContent("执行已停止");
  // The compact row prints the real blocking reason on its one blocked line.
  expect(attention).toHaveTextContent("上次执行在完成前停止");
  expect(screen.queryByText(/满足条件后自动继续/)).not.toBeInTheDocument();
});

it("shows a completed task that needs revalidation as review work", async () => {
  const revalidating = task("需要复验", "orders", "completed", "succeeded");
  revalidating.task.evaluation_status = "needs_revalidation";
  request.mockResolvedValue({
    tasks: [revalidating],
    workspaces: { orders: "订单系统" },
    needs_attention: [],
  } satisfies TaskBoard);
  render(<TaskBoardPage onOpenTask={() => {}} />);
  await screen.findByRole("heading", { name: "持久任务" });
  const review = screen.getByRole("article");
  expect(review).toHaveTextContent("需要复验");
  expect(review).toHaveTextContent("待复验");
  expect(
    screen.queryByRole("region", { name: "已验收任务" }),
  ).not.toBeInTheDocument();
});

it("keeps the standalone task header controls aligned and switches views", async () => {
  request.mockResolvedValue({
    tasks: [task("看板任务", "orders", "active", "succeeded")],
    workspaces: { orders: "订单系统" },
    needs_attention: [],
  } satisfies TaskBoard);
  const user = userEvent.setup();
  render(<TaskBoardPage onOpenTask={() => {}} />);
  await screen.findByRole("heading", { name: "持久任务" });
  const select = screen.getByRole("button", { name: "选择" });
  const list = screen.getByRole("tab", { name: "列表" });
  const board = screen.getByRole("tab", { name: "轨道" });
  const create = screen.getByRole("button", { name: /新建任务/ });
  expect(select).toBeVisible();
  expect(create).toBeVisible();
  expect(list).toHaveAttribute("aria-selected", "true");
  expect(board).toHaveAttribute("aria-selected", "false");
  expect(
    screen.getByRole("tablist", { name: "任务视图切换" }),
  ).toContainElement(board);
  await user.click(board);
  expect(board).toHaveAttribute("aria-selected", "true");
  expect(list).toHaveAttribute("aria-selected", "false");
});

it("scopes the list to the current project and creates a task in place", async () => {
  request.mockResolvedValue({
    tasks: [task("订单", "a", "waiting"), task("缓存", "b", "waiting")],
    workspaces: { a: "订单系统", b: "研究" },
    needs_attention: [],
  });
  const user = userEvent.setup();
  render(<TaskBoardPage defaultWorkspaceID="a" onOpenTask={() => {}} />);
  await user.click(await screen.findByRole("tab", { name: "当前项目" }));
  expect(screen.getByRole("button", { name: "订单" })).toBeVisible();
  expect(screen.queryByRole("button", { name: "缓存" })).toBeNull();
  await user.click(screen.getByRole("button", { name: "新建任务" }));
  expect(screen.getByRole("textbox", { name: "任务标题" })).toHaveFocus();
  expect(screen.getByRole("button", { name: "订单" })).toBeVisible();
});

it("renders the workspace, title, status, owner and one primary card action", async () => {
  const review = task("看板任务", "orders", "active", "succeeded");
  review.task.title = "看板任务";
  review.revision.goal = "一段不应出现在卡片里的完整目标描述";
  const unowned = task("无主任务", "orders", "waiting");
  unowned.task.owner_member_id = "missing";
  request.mockResolvedValue({
    tasks: [review, unowned],
    workspaces: { orders: "订单系统" },
    members: { owner: "橘猫" },
    needs_attention: [],
  } satisfies TaskBoard);
  const user = userEvent.setup();
  render(<TaskBoardPage onOpenTask={() => {}} />);
  await screen.findByRole("heading", { name: "持久任务" });
  await user.click(screen.getByRole("tab", { name: "轨道" }));

  const card = screen
    .getByRole("button", { name: "打开任务：看板任务" })
    .closest("article")!;
  expect(card).toHaveTextContent("看板任务");
  expect(card).toHaveTextContent("待验收");
  expect(card).toHaveTextContent("橘猫");
  expect(within(card).getByText("订单系统")).toBeVisible();
  expect(within(card).queryByText(/不应出现在卡片里/)).not.toBeInTheDocument();
  expect(within(card).queryByText("当前")).not.toBeInTheDocument();
  expect(within(card).queryByText("下一步")).not.toBeInTheDocument();
  expect(within(card).queryByText(/验收 \d+\/\d+/)).not.toBeInTheDocument();
  const buttons = within(card).getAllByRole("button");
  expect(buttons).toHaveLength(2);
  for (const button of buttons) {
    expect(button.querySelector("button")).toBeNull();
  }
  expect(within(card).getByRole("button", { name: "去验收" })).toBeVisible();

  const noOwner = screen
    .getByRole("button", { name: "打开任务：无主任务" })
    .closest("article")!;
  expect(noOwner).toHaveTextContent("未分配");
  const empty = screen.getByRole("region", { name: "待办任务" });
  expect(empty).toHaveTextContent("暂无任务");
  expect(screen.getByRole("region", { name: "待验收任务" }).className).toMatch(
    /_task-column-review_/,
  );
  expect(
    screen.getByRole("region", { name: "等待处理任务" }).className,
  ).toMatch(/_task-column-waiting_/);
  expect(screen.getByRole("region", { name: "进行中任务" }).className).toMatch(
    /_task-column-active_/,
  );
});

it("keeps every one of 20 same-column cards in the board DOM for vertical scrolling", async () => {
  const tasks = Array.from({ length: 20 }, (_, index) =>
    task(`同列任务 ${index + 1}`, "orders", "active", "succeeded"),
  );
  request.mockResolvedValue({
    tasks,
    workspaces: { orders: "订单系统" },
    members: { owner: "橘猫" },
    needs_attention: [],
  } satisfies TaskBoard);
  const user = userEvent.setup();
  render(<TaskBoardPage onOpenTask={() => {}} />);
  await screen.findByRole("heading", { name: "持久任务" });
  await user.click(screen.getByRole("tab", { name: "轨道" }));
  const review = screen.getByRole("region", { name: "待验收任务" });
  const cards = within(review).getAllByRole("article");
  expect(cards).toHaveLength(20);
  for (const card of cards) {
    expect(
      within(card).getByRole("button", { name: /打开任务/ }),
    ).toBeVisible();
    expect(within(card).getByRole("button", { name: "去验收" })).toBeVisible();
  }
});

it("opens details from the title but executes a card action alone", async () => {
  const running = task("运行中的任务", "orders", "active", "running");
  request.mockResolvedValue({
    tasks: [running],
    workspaces: { orders: "订单系统" },
    members: { owner: "橘猫" },
    needs_attention: [],
  } satisfies TaskBoard);
  const openTask = vi.fn();
  const openThread = vi.fn();
  const user = userEvent.setup();
  render(<TaskBoardPage onOpenTask={openTask} onOpenThread={openThread} />);
  await screen.findByRole("heading", { name: "持久任务" });
  await user.click(screen.getByRole("tab", { name: "轨道" }));
  await user.click(screen.getByRole("button", { name: "查看执行过程" }));
  expect(openThread).toHaveBeenCalledWith("orders", "thread-运行中的任务");
  expect(openTask).not.toHaveBeenCalled();

  await user.click(
    screen.getByRole("button", { name: "打开任务：运行中的任务" }),
  );
  expect(openTask).toHaveBeenCalledWith("orders", "运行中的任务");
  expect(openThread).toHaveBeenCalledOnce();
});

it("labels an exhausted-budget task without a conversation as 调整预算", async () => {
  const waiting = task("预算耗尽无会话", "orders", "active");
  waiting.task.waiting_reason = "budget";
  waiting.task.thread_id = "";
  request.mockResolvedValue({
    tasks: [waiting],
    workspaces: { orders: "订单系统" },
    members: { owner: "橘猫" },
    needs_attention: [],
  } satisfies TaskBoard);
  const openTask = vi.fn();
  const openThread = vi.fn();
  const user = userEvent.setup();
  render(<TaskBoardPage onOpenTask={openTask} onOpenThread={openThread} />);
  await screen.findByRole("heading", { name: "持久任务" });
  await user.click(screen.getByRole("tab", { name: "轨道" }));
  expect(screen.getByRole("button", { name: "调整预算" })).toBeVisible();
  await user.click(screen.getByRole("button", { name: "调整预算" }));
  expect(openTask).toHaveBeenCalledWith("orders", "预算耗尽无会话");
  expect(openThread).not.toHaveBeenCalled();
});

it("leaves multi-select from the header without deleting anything", async () => {
  request.mockResolvedValue({
    tasks: [task("任务甲", "orders", "waiting")],
    workspaces: { orders: "订单系统" },
    needs_attention: [],
  } satisfies TaskBoard);
  const user = userEvent.setup();
  render(<TaskBoardPage onOpenTask={() => {}} />);
  await screen.findByRole("heading", { name: "持久任务" });
  await user.click(screen.getByRole("button", { name: "选择" }));
  expect(screen.getByRole("group", { name: "任务选择" })).toBeVisible();
  await user.click(screen.getByRole("button", { name: "退出选择" }));
  expect(
    screen.queryByRole("group", { name: "任务选择" }),
  ).not.toBeInTheDocument();
  expect(screen.getByRole("button", { name: "选择" })).toBeVisible();
  expect(
    screen.queryByRole("checkbox", { name: /选择任务/ }),
  ).not.toBeInTheDocument();
});

it("opens an exhausted-budget task detail to adjust its budget", async () => {
  const waiting = task("预算耗尽", "orders", "active");
  waiting.task.waiting_reason = "budget";
  request.mockResolvedValue({
    tasks: [waiting],
    workspaces: { orders: "订单系统" },
    members: { owner: "橘猫" },
    needs_attention: [],
  } satisfies TaskBoard);
  const openThread = vi.fn();
  const openTask = vi.fn();
  const user = userEvent.setup();
  render(<TaskBoardPage onOpenTask={openTask} onOpenThread={openThread} />);
  await screen.findByRole("heading", { name: "持久任务" });
  expect(screen.getByRole("button", { name: "调整预算" })).toBeVisible();
  await user.click(screen.getByRole("button", { name: "调整预算" }));
  expect(openTask).toHaveBeenCalledWith("orders", "预算耗尽");
  expect(openThread).not.toHaveBeenCalled();
  await user.click(screen.getByRole("tab", { name: "轨道" }));
  expect(screen.getByRole("button", { name: "调整预算" })).toBeVisible();
});

it("keeps a long card title complete and available to assistive tech", async () => {
  const title =
    "一个非常长的任务标题会占满看板卡片的三行空间但仍然保留完整的可访问名称";
  request.mockResolvedValue({
    tasks: [task(title, "orders", "active", "running")],
    workspaces: { orders: "订单系统" },
    members: { owner: "橘猫" },
    needs_attention: [],
  } satisfies TaskBoard);
  const user = userEvent.setup();
  render(<TaskBoardPage onOpenTask={() => {}} />);
  await screen.findByRole("heading", { name: "持久任务" });
  await user.click(screen.getByRole("tab", { name: "轨道" }));
  const open = screen.getByRole("button", { name: `打开任务：${title}` });
  expect(open).toHaveTextContent(title);
  expect(open).toHaveAttribute("title", title);
});

it("keeps only the header new-task action when the board has no tasks", async () => {
  request.mockResolvedValue({
    tasks: [],
    workspaces: {},
    needs_attention: [],
  } satisfies TaskBoard);
  render(<TaskBoardPage onOpenTask={() => {}} />);
  await screen.findByRole("heading", { name: "持久任务" });
  const create = screen.getAllByRole("button", { name: /新建任务/ });
  expect(create).toHaveLength(1);
  expect(create[0].closest("header")).not.toBeNull();
  expect(
    screen.getByText("还没有任务，用右上角的「新建任务」创建第一个任务。"),
  ).toBeVisible();
});

it("offers only filter recovery when a filter matches nothing", async () => {
  request.mockResolvedValue({
    tasks: [task("订单幂等", "orders", "active", "running")],
    workspaces: { orders: "订单系统" },
    needs_attention: [],
  } satisfies TaskBoard);
  const user = userEvent.setup();
  render(<TaskBoardPage onOpenTask={() => {}} />);
  await screen.findByRole("heading", { name: "持久任务" });
  await user.click(screen.getByRole("button", { name: "搜索任务" }));
  await user.type(
    screen.getByRole("searchbox", { name: "搜索任务" }),
    "不存在的任务",
  );
  await waitFor(() =>
    expect(screen.getByText("没有匹配的任务。")).toBeVisible(),
  );
  expect(screen.getAllByRole("button", { name: /新建任务/ })).toHaveLength(1);
  expect(screen.getByRole("button", { name: "清除筛选" })).toBeVisible();
});

it("shows completed tasks directly and supports selecting them", async () => {
  const archived = task("已经验收", "orders", "completed", "succeeded");
  request.mockResolvedValue({
    tasks: [archived],
    workspaces: { orders: "订单系统" },
    needs_attention: [],
  } satisfies TaskBoard);
  const user = userEvent.setup();
  render(<TaskBoardPage onOpenTask={() => {}} />);
  await screen.findByRole("heading", { name: "持久任务" });

  expect(screen.queryByText(/创建第一个任务/)).toBeNull();
  expect(screen.getByRole("button", { name: "已经验收" })).toBeVisible();
  const selectButton = screen.getByRole("button", { name: "选择" });
  expect(selectButton).toBeVisible();
  await user.click(selectButton);
  await user.click(
    screen.getByRole("checkbox", { name: "选择任务：已经验收" }),
  );
  expect(screen.getByText("已选 1 项")).toBeVisible();

  await user.click(screen.getByRole("button", { name: "退出选择" }));
  expect(screen.queryByText("已选 1 项")).toBeNull();
  expect(screen.getByRole("button", { name: "选择" })).toBeVisible();
});

it("exits selection mode and restores new-task action when polling removes the last visible task", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  try {
    request.mockResolvedValue({
      tasks: [task("唯一任务", "orders", "active", "running")],
      workspaces: { orders: "订单系统" },
      needs_attention: [],
    } satisfies TaskBoard);
    const user = userEvent.setup();
    render(<TaskBoardPage onOpenTask={() => {}} />);
    await screen.findByRole("heading", { name: "持久任务" });

    await user.click(screen.getByRole("button", { name: "选择" }));
    await user.click(
      screen.getByRole("checkbox", { name: "选择任务：唯一任务" }),
    );
    expect(screen.getByText("已选 1 项")).toBeVisible();
    await user.click(screen.getByRole("button", { name: "永久删除所选" }));
    expect(
      screen.getByRole("heading", { name: "确认永久删除任务" }),
    ).toBeVisible();
    expect(
      screen.queryByRole("button", { name: /新建任务/ }),
    ).not.toBeInTheDocument();

    request.mockResolvedValue({
      tasks: [],
      workspaces: { orders: "订单系统" },
      needs_attention: [],
    } satisfies TaskBoard);
    await vi.advanceTimersByTimeAsync(5000);

    await waitFor(() =>
      expect(
        screen.getByText("还没有任务，用右上角的「新建任务」创建第一个任务。"),
      ).toBeVisible(),
    );
    expect(screen.queryByText(/已选 \d+ 项/)).not.toBeInTheDocument();
    expect(
      screen.queryByRole("group", { name: "任务选择" }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole("heading", { name: "确认永久删除任务" }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "退出选择" }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "选择" }),
    ).not.toBeInTheDocument();
    const create = screen.getAllByRole("button", { name: /新建任务/ });
    expect(create).toHaveLength(1);
    expect(create[0].closest("header")).not.toBeNull();
  } finally {
    vi.useRealTimers();
  }
});

it("drops disappeared tasks from selection and closes stale confirmation on polling", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  try {
    const first = task("任务甲", "orders", "active", "running");
    const second = task("任务乙", "orders", "waiting");
    request.mockResolvedValue({
      tasks: [first, second],
      workspaces: { orders: "订单系统" },
      needs_attention: [],
    } satisfies TaskBoard);
    const user = userEvent.setup();
    render(<TaskBoardPage onOpenTask={() => {}} />);
    await screen.findByRole("heading", { name: "持久任务" });

    await user.click(screen.getByRole("button", { name: "选择" }));
    await user.click(
      screen.getByRole("checkbox", { name: "选择任务：任务甲" }),
    );
    await user.click(
      screen.getByRole("checkbox", { name: "选择任务：任务乙" }),
    );
    expect(screen.getByText("已选 2 项")).toBeVisible();
    await user.click(screen.getByRole("button", { name: "永久删除所选" }));
    expect(
      screen.getByRole("heading", { name: "确认永久删除任务" }),
    ).toBeVisible();

    request.mockResolvedValue({
      tasks: [second],
      workspaces: { orders: "订单系统" },
      needs_attention: [],
    } satisfies TaskBoard);
    await vi.advanceTimersByTimeAsync(5000);

    await waitFor(() => expect(screen.getByText("已选 1 项")).toBeVisible());
    expect(
      screen.queryByRole("heading", { name: "确认永久删除任务" }),
    ).not.toBeInTheDocument();
    expect(
      screen.getByRole("checkbox", { name: "选择任务：任务乙" }),
    ).toBeChecked();

    request.mockResolvedValue({
      tasks: [second, task("任务丙", "orders", "waiting")],
      workspaces: { orders: "订单系统" },
      needs_attention: [],
    } satisfies TaskBoard);
    await vi.advanceTimersByTimeAsync(5000);
    await waitFor(() =>
      expect(
        screen.getByRole("checkbox", { name: "选择任务：任务丙" }),
      ).toBeVisible(),
    );
    expect(screen.getByText("已选 1 项")).toBeVisible();

    request.mockResolvedValue({
      tasks: [task("任务丙", "orders", "waiting")],
      workspaces: { orders: "订单系统" },
      needs_attention: [],
    } satisfies TaskBoard);
    await vi.advanceTimersByTimeAsync(5000);
    await waitFor(() => expect(screen.getByText("已选 0 项")).toBeVisible());
    expect(screen.getByRole("button", { name: "退出选择" })).toBeVisible();
    expect(screen.getByRole("button", { name: "永久删除所选" })).toBeDisabled();
  } finally {
    vi.useRealTimers();
  }
});

it("ignores an older poll that answers after a newer one so a valid selection survives", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  try {
    const current = {
      tasks: [task("任务甲", "orders", "active", "running")],
      workspaces: { orders: "订单系统" },
      needs_attention: [],
    } satisfies TaskBoard;
    const stale = {
      tasks: [],
      workspaces: { orders: "订单系统" },
      needs_attention: [],
    } satisfies TaskBoard;
    const pending: Array<{ resolve: (value: TaskBoard) => void }> = [];
    request.mockImplementation(
      () =>
        new Promise<TaskBoard>((resolve) => {
          pending.push({ resolve });
        }),
    );
    const user = userEvent.setup();
    render(<TaskBoardPage onOpenTask={() => {}} />);
    expect(pending).toHaveLength(1);
    await act(async () => pending[0].resolve(current));
    await screen.findByRole("heading", { name: "持久任务" });

    // The 5s poll is still in flight while the next one answers with the board
    // the user is actually looking at.
    await vi.advanceTimersByTimeAsync(5000);
    expect(pending).toHaveLength(2);
    await vi.advanceTimersByTimeAsync(5000);
    expect(pending).toHaveLength(3);
    await act(async () => pending[2].resolve(current));

    await user.click(screen.getByRole("button", { name: "选择" }));
    await user.click(
      screen.getByRole("checkbox", { name: "选择任务：任务甲" }),
    );
    expect(screen.getByText("已选 1 项")).toBeVisible();
    await user.click(screen.getByRole("button", { name: "永久删除所选" }));
    expect(
      screen.getByRole("heading", { name: "确认永久删除任务" }),
    ).toBeVisible();

    // The older request answered last. Rolling the board back to its empty
    // snapshot would drop a selection that is still valid.
    await act(async () => pending[1].resolve(stale));

    expect(screen.getByText("已选 1 项")).toBeVisible();
    expect(
      screen.getByRole("checkbox", { name: "选择任务：任务甲" }),
    ).toBeChecked();
    expect(screen.getByRole("button", { name: "退出选择" })).toBeVisible();
    expect(
      screen.getByRole("heading", { name: "确认永久删除任务" }),
    ).toBeVisible();
    expect(
      screen.queryByRole("button", { name: "永久删除" }),
    ).toBeInTheDocument();
  } finally {
    vi.useRealTimers();
  }
});

it("does not refetch the board after the page unmounts while a deletion settles", async () => {
  const only = task("任务甲", "orders", "active", "running");
  const board = {
    tasks: [only],
    workspaces: { orders: "订单系统" },
    needs_attention: [],
  } satisfies TaskBoard;
  let settleDelete: (value: unknown) => void = () => {};
  let boardReads = 0;
  request.mockImplementation((path: string) => {
    if (path === "/api/v1/tasks") {
      boardReads += 1;
      return Promise.resolve(board);
    }
    if (path === "/api/v1/tasks/delete") {
      return new Promise((resolve) => {
        settleDelete = resolve;
      });
    }
    return Promise.resolve({ items: [] });
  });
  const user = userEvent.setup();
  const page = render(<TaskBoardPage onOpenTask={() => {}} />);
  await screen.findByRole("heading", { name: "持久任务" });
  expect(boardReads).toBe(1);

  await user.click(screen.getByRole("button", { name: "选择" }));
  await user.click(screen.getByRole("checkbox", { name: "选择任务：任务甲" }));
  await user.click(screen.getByRole("button", { name: "永久删除所选" }));
  await user.click(
    within(screen.getByRole("dialog", { name: "确认永久删除任务" })).getByRole(
      "button",
      { name: "永久删除" },
    ),
  );

  page.unmount();
  await act(async () => settleDelete({ deleted: ["任务甲"], count: 1 }));
  // The post-delete refresh belongs to a page that no longer exists.
  expect(boardReads).toBe(1);
});

it("keeps the newest board when a refresh started before the selection answers late", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  try {
    const first = task("任务甲", "orders", "active", "running");
    const second = task("任务乙", "orders", "waiting");
    const before = {
      tasks: [first, second],
      workspaces: { orders: "订单系统" },
      needs_attention: [],
    } satisfies TaskBoard;
    const pending: Array<{ resolve: (value: TaskBoard) => void }> = [];
    request.mockImplementation(
      (path: string) =>
        new Promise<TaskBoard>((resolve) => {
          if (path === "/api/v1/tasks") pending.push({ resolve });
        }),
    );
    const user = userEvent.setup();
    render(<TaskBoardPage onOpenTask={() => {}} />);
    await act(async () => pending[0].resolve(before));
    await screen.findByRole("heading", { name: "持久任务" });

    // The poll in flight is the newest request when it answers; entering
    // selection must not make the component ignore its own current refresh.
    await vi.advanceTimersByTimeAsync(5000);
    expect(pending).toHaveLength(2);
    await user.click(screen.getByRole("button", { name: "选择" }));
    await user.click(
      screen.getByRole("checkbox", { name: "选择任务：任务甲" }),
    );

    await act(async () => pending[1].resolve(before));
    expect(screen.getByText("已选 1 项")).toBeVisible();
    expect(
      screen.getByRole("checkbox", { name: "选择任务：任务甲" }),
    ).toBeChecked();
  } finally {
    vi.useRealTimers();
  }
});

it("ignores a stale poll failure after a newer response already succeeded", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  try {
    const current = {
      tasks: [task("任务甲", "orders", "active", "running")],
      workspaces: { orders: "订单系统" },
      needs_attention: [],
    } satisfies TaskBoard;
    const pending: Array<{
      resolve: (value: TaskBoard) => void;
      reject: (reason: unknown) => void;
    }> = [];
    request.mockImplementation(
      () =>
        new Promise<TaskBoard>((resolve, reject) => {
          pending.push({ resolve, reject });
        }),
    );
    const user = userEvent.setup();
    render(<TaskBoardPage onOpenTask={() => {}} />);
    await act(async () => pending[0].resolve(current));
    await screen.findByRole("heading", { name: "持久任务" });

    await vi.advanceTimersByTimeAsync(5000);
    expect(pending).toHaveLength(2);
    await vi.advanceTimersByTimeAsync(5000);
    expect(pending).toHaveLength(3);
    await act(async () => pending[2].resolve(current));

    await user.click(screen.getByRole("button", { name: "选择" }));
    await user.click(
      screen.getByRole("checkbox", { name: "选择任务：任务甲" }),
    );

    // A request the board already superseded must not resurrect its failure.
    await act(async () => pending[1].reject(new Error("连接已断开")));
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(screen.getByText("已选 1 项")).toBeVisible();
    expect(
      screen.getByRole("checkbox", { name: "选择任务：任务甲" }),
    ).toBeChecked();
  } finally {
    vi.useRealTimers();
  }
});

it("renders owner cat portrait without a badge in board card when member_profiles has a preset", async () => {
  const review = task("头像任务", "orders", "active", "succeeded");
  request.mockResolvedValue({
    tasks: [review],
    workspaces: { orders: "订单系统" },
    members: { owner: "橘猫" },
    member_profiles: {
      owner: { display_name: "橘猫", avatar: "cat:orange", executor: "agy" },
    },
    needs_attention: [],
  } satisfies TaskBoard);
  const user = userEvent.setup();
  render(<TaskBoardPage onOpenTask={() => {}} />);
  await screen.findByRole("heading", { name: "持久任务" });
  await user.click(screen.getByRole("tab", { name: "轨道" }));

  const card = screen
    .getByRole("button", { name: "打开任务：头像任务" })
    .closest("article")!;
  expect(card).toHaveTextContent("橘猫");
  expect(card.querySelector("[data-cli]")).toBeNull();
  expect(card.querySelector("img")).toHaveAttribute(
    "src",
    expect.stringContaining("portrait-orange"),
  );
});

it("renders owner portrait in the list without an executor badge when member_profiles has executor", async () => {
  const waiting = task("清单头像", "orders", "waiting");
  request.mockResolvedValue({
    tasks: [waiting],
    workspaces: { orders: "订单系统" },
    members: { owner: "橘猫" },
    member_profiles: {
      owner: { display_name: "橘猫", avatar: "cat:orange", executor: "agy" },
    },
    needs_attention: [],
  } satisfies TaskBoard);
  render(<TaskBoardPage onOpenTask={() => {}} />);
  await screen.findByRole("heading", { name: "持久任务" });

  const row = screen
    .getByRole("button", { name: /清单头像/ })
    .closest("article")!;
  expect(row).toHaveTextContent("橘猫");
  expect(row.querySelector("[data-cli]")).toBeNull();
  expect(row.querySelector("img")).toHaveAttribute(
    "src",
    expect.stringContaining("portrait-orange"),
  );
});

it("renders name-initial avatar and no executor badge when member_profiles is absent", async () => {
  const waiting = task("无档案任务", "orders", "waiting");
  request.mockResolvedValue({
    tasks: [waiting],
    workspaces: { orders: "订单系统" },
    members: { owner: "橘猫" },
    needs_attention: [],
  } satisfies TaskBoard);
  const user = userEvent.setup();
  render(<TaskBoardPage onOpenTask={() => {}} />);
  await screen.findByRole("heading", { name: "持久任务" });
  await user.click(screen.getByRole("tab", { name: "轨道" }));

  const card = screen
    .getByRole("button", { name: "打开任务：无档案任务" })
    .closest("article")!;
  expect(card).toHaveTextContent("橘猫");
  // No executor configured: no CLI badge.
  expect(card.querySelector("[data-cli]")).toBeNull();
  // The avatar renders a name initial, not an img.
  expect(card.querySelector("img")).toBeNull();
});

it("renders board card owner when member only exists in member_profiles (profile-only)", async () => {
  // This ID is absent from members but present in member_profiles — a member
  // that was added after the legacy table was frozen, or never in members at all.
  const profileOnly = task("仅档案任务", "orders", "waiting");
  profileOnly.task.owner_member_id = "profile-agent";
  request.mockResolvedValue({
    tasks: [profileOnly],
    workspaces: { orders: "订单系统" },
    member_profiles: {
      "profile-agent": {
        display_name: "档案成员",
        avatar: "cat:orange",
        executor: "claude",
      },
    },
    needs_attention: [],
  } satisfies TaskBoard);
  const user = userEvent.setup();
  render(<TaskBoardPage onOpenTask={() => {}} />);
  await screen.findByRole("heading", { name: "持久任务" });
  await user.click(screen.getByRole("tab", { name: "轨道" }));

  const card = screen
    .getByRole("button", { name: "打开任务：仅档案任务" })
    .closest("article")!;
  // Must not fall through to "未分配" just because members lacks this ID.
  expect(card).toHaveTextContent("档案成员");
  expect(card).not.toHaveTextContent("未分配");
  expect(card.querySelector("[data-cli]")).toBeNull();
  expect(card.querySelector("img")).toHaveAttribute(
    "src",
    expect.stringContaining("portrait-orange"),
  );
});

it("list row owner resolves from member_profiles when members table is absent for that ID", async () => {
  const profileOnly = task("清单仅档案", "orders", "waiting");
  profileOnly.task.owner_member_id = "profile-agent";
  request.mockResolvedValue({
    tasks: [profileOnly],
    workspaces: { orders: "订单系统" },
    member_profiles: {
      "profile-agent": { display_name: "档案成员", avatar: "cat:orange" },
    },
    needs_attention: [],
  } satisfies TaskBoard);
  render(<TaskBoardPage onOpenTask={() => {}} />);
  await screen.findByRole("heading", { name: "持久任务" });

  const row = screen
    .getByRole("button", { name: /清单仅档案/ })
    .closest("article")!;
  // Must not fall through to the "任务负责人" placeholder.
  expect(row).toHaveTextContent("档案成员");
  expect(row).not.toHaveTextContent("任务负责人");
});

it("selects only rendered tasks and reveals tasks beyond the first batch", async () => {
  request.mockResolvedValue({
    tasks: Array.from({ length: 45 }, (_, i) =>
      task("任务编号" + i, "w", "waiting"),
    ),
    workspaces: { w: "项目" },
    needs_attention: [],
  } satisfies TaskBoard);
  const user = userEvent.setup();
  render(<TaskBoardPage onOpenTask={() => {}} />);
  expect(
    await screen.findByRole("button", { name: "再显示 5 项任务" }),
  ).toBeVisible();
  expect(screen.queryByText("任务编号44")).toBeNull();
  await user.click(screen.getByRole("button", { name: "选择" }));
  await user.click(screen.getByRole("button", { name: "全选当前" }));
  expect(screen.getByText("已选 40 项")).toBeVisible();
  await user.click(screen.getByRole("button", { name: "再显示 5 项任务" }));
  expect(screen.getByText("已选 40 项")).toBeVisible();
  expect(screen.getAllByText("任务编号44")[0]).toBeVisible();
});

it("groups root actions before work, preserves priority on heartbeats, and jumps to the deciding subtask", async () => {
  const review = task("验收库存", "orders", "ready", "succeeded");
  review.progress = {
    phase: "review",
    action: { kind: "review", task_id: review.task.id },
    outcome: "已验证两个仓库",
  };
  const active = task("高优先级执行", "orders", "active", "running");
  active.task.priority = 3;
  active.progress = {
    phase: "running",
    action: { kind: "open_execution", task_id: active.task.id },
    activity: "rechecking",
    reviews: 2,
    approved: 1,
    open_issues: 1,
    issue_task_id: "child",
  };
  const child = task("保留旧格式", "orders", "waiting");
  const choices = ["先决定", "新请求", "紧急选择"].map((id, i) => {
    const item = task(id, "orders", "waiting");
    item.task.priority = i === 2 ? 3 : 2;
    item.task.updated_at = i === 1 ? "2030-01-01" : "2026-10-01";
    item.progress = {
      phase: "needs_answer",
      action: {
        kind: "answer",
        task_id: i === 0 ? "child" : id,
        prompt: id + "吗？",
        since: "2026-01-0" + (i + 1),
      },
      decisions: i === 0 ? 2 : 1,
    };
    return item;
  });
  child.task.parent_id = choices[0].task.id;
  request.mockResolvedValue({
    tasks: [active, review, child, ...choices.reverse()],
    needs_attention: [],
    workspaces: { orders: "订单" },
  } satisfies TaskBoard);
  const open = vi.fn();
  const user = userEvent.setup();
  render(<TaskBoardPage onOpenTask={open} />);
  const rows = await screen.findAllByRole("article");
  expect(rows.map((row) => row.dataset.taskId)).toEqual([
    "紧急选择",
    "先决定",
    "新请求",
    "验收库存",
    "高优先级执行",
  ]);
  expect(rows[0]).toHaveTextContent("P0");
  expect(rows[1]).toHaveTextContent("先决定吗？ · 另 1 项");
  expect(rows[3]).toHaveTextContent("已验证两个仓库");
  expect(rows[4]).toHaveTextContent("正在复测 · 2 位复核人中 1 位已通过");
  await user.click(within(rows[1]).getByRole("button", { name: "回答问题" }));
  expect(open).toHaveBeenCalledWith("orders", "child");
  await user.click(within(rows[4]).getByRole("button", { name: "1 个问题" }));
  expect(open).toHaveBeenLastCalledWith("orders", "child", "issues");
  await user.click(screen.getByRole("button", { name: "搜索任务" }));
  await user.type(screen.getByPlaceholderText("搜索任务…"), "保留旧");
  expect(screen.getByRole("article")).toHaveTextContent("保留旧格式");
});

it("opens the exact report version on demand and expands additional repositories without opening the task", async () => {
  const item = task("复现实验", "lab", "active", "running");
  item.progress = {
    phase: "running",
    action: { kind: "open_execution", task_id: item.task.id },
    results: [
      {
        task_id: "paper",
        kind: "research_report",
        status: "draft",
        artifact_id: "report",
        version: 3,
      },
      {
        task_id: "stock",
        kind: "pr",
        status: "open",
        title: "stock",
        pr_number: 47,
        url: "https://example.org/stock/pull/47",
      },
      {
        task_id: "orders",
        kind: "pr",
        status: "open",
        title: "orders",
        pr_number: 128,
        url: "https://example.org/orders/pull/128",
      },
    ],
  };
  request.mockResolvedValueOnce({
    tasks: [item],
    workspaces: { lab: "研究" },
    needs_attention: [],
  } satisfies TaskBoard);
  const artifact = { id: "report", version: 3, body: "尚待复核" };
  request.mockResolvedValue(artifact);
  const open = vi.fn(),
    report = vi.fn();
  const user = userEvent.setup();
  render(<TaskBoardPage onOpenTask={open} onOpenArtifact={report} />);
  const draft = await screen.findByRole("button", { name: "报告初稿 v3" });
  expect(request).toHaveBeenCalledTimes(1);
  await user.click(draft);
  expect(request).toHaveBeenCalledWith("/api/v1/artifacts/report/versions/3");
  expect(report).toHaveBeenCalledWith(artifact, "draft", "lab");
  expect(open).not.toHaveBeenCalled();
  expect(screen.getByRole("link", { name: "stock #47" })).toHaveAttribute(
    "href",
    "https://example.org/stock/pull/47",
  );
  expect(
    screen.queryByRole("link", { name: "orders #128" }),
  ).not.toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "另 1 项" }));
  expect(screen.getByRole("link", { name: "orders #128" })).toHaveAttribute(
    "target",
    "_blank",
  );
  request.mockResolvedValue({ ...artifact, version: 4 });
  await user.click(draft);
  expect(await screen.findByRole("alert")).toHaveTextContent("版本已变化");
  expect(report).toHaveBeenCalledTimes(1);
});
