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
    await screen.findByRole("heading", { name: "任务清单" }),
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
  await screen.findByRole("heading", { name: "任务清单" });
  const review = screen.getByRole("region", { name: "待验收任务" });
  expect(review).toHaveTextContent("等待验收");
  expect(
    screen.queryByRole("button", { name: /已经验收/ }),
  ).not.toBeInTheDocument();

  await user.click(screen.getByRole("combobox", { name: "筛选项目" }));
  await user.click(screen.getByRole("option", { name: "订单系统" }));
  expect(screen.getByRole("combobox", { name: "筛选项目" })).toHaveTextContent(
    "订单系统",
  );
  expect(
    screen.queryByRole("region", { name: "已验收任务" }),
  ).not.toBeInTheDocument();
  expect(screen.getByRole("button", { name: /已归档 \d+ 项/ })).toBeVisible();

  await user.click(screen.getByRole("button", { name: "看板" }));
  expect(screen.getByRole("button", { name: "清单" })).toBeVisible();
  expect(screen.getByRole("region", { name: "待验收任务" })).toHaveTextContent(
    "等待验收",
  );

  await user.click(screen.getByRole("button", { name: "清单" }));
  await user.click(screen.getByRole("combobox", { name: "筛选状态" }));
  await user.click(screen.getByRole("option", { name: "已验收" }));
  const acceptedGroup = screen.getByRole("region", { name: "已验收任务" });
  expect(acceptedGroup).toHaveTextContent("已经验收");
  expect(
    screen.queryByRole("region", { name: "待验收任务" }),
  ).not.toBeInTheDocument();
  expect(
    screen.queryByRole("button", { name: /已归档 \d+ 项/ }),
  ).not.toBeInTheDocument();

  first.unmount();
  render(<TaskBoardPage onOpenTask={() => {}} />);
  await screen.findByRole("heading", { name: "任务清单" });
  expect(screen.getByRole("combobox", { name: "筛选状态" })).toHaveTextContent(
    "已验收",
  );
  expect(screen.getByRole("combobox", { name: "筛选项目" })).toHaveTextContent(
    "订单系统",
  );
  expect(screen.getByRole("button", { name: "看板" })).toBeVisible();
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
  await screen.findByRole("heading", { name: "任务清单" });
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
  await screen.findByRole("heading", { name: "任务清单" });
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
  await screen.findByRole("heading", { name: "任务清单" });
  const attention = screen.getByRole("region", { name: "需要你任务" });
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
  await screen.findByRole("heading", { name: "任务清单" });
  const review = screen.getByRole("region", { name: "待验收任务" });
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
  await screen.findByRole("heading", { name: "任务清单" });
  const select = screen.getByRole("button", { name: "选择" });
  const list = screen.getByRole("button", { name: "清单" });
  const board = screen.getByRole("button", { name: "看板" });
  const create = screen.getByRole("button", { name: /新建任务/ });
  for (const control of [select, list, board, create]) {
    expect(control.className).toMatch(/_task-head-control_/);
  }
  expect(list).toHaveAttribute("aria-pressed", "true");
  expect(board).toHaveAttribute("aria-pressed", "false");
  expect(screen.getByRole("group", { name: "任务视图" })).toContainElement(
    board,
  );
  await user.click(board);
  expect(board).toHaveAttribute("aria-pressed", "true");
  expect(list).toHaveAttribute("aria-pressed", "false");
  expect(
    document.querySelector('[class*="task-board-surface"]'),
  ).not.toBeNull();
});

it("renders the view switch in the supplied header and restores it after selection", async () => {
  request.mockResolvedValue({
    tasks: [task("看板任务", "orders", "waiting")],
    workspaces: { orders: "订单系统" },
    needs_attention: [],
  } satisfies TaskBoard);
  const target = document.createElement("div");
  document.body.append(target);
  const user = userEvent.setup();
  const page = render(
    <TaskBoardPage onOpenTask={() => {}} viewSwitchTarget={target} />,
  );
  await screen.findByRole("heading", { name: "任务清单" });

  const switchGroup = within(target).getByRole("group", { name: "任务视图" });
  await user.click(within(switchGroup).getByRole("button", { name: "看板" }));
  expect(
    within(switchGroup).getByRole("button", { name: "看板" }),
  ).toHaveAttribute("aria-pressed", "true");
  await user.click(within(switchGroup).getByRole("button", { name: "清单" }));
  await user.click(screen.getByRole("button", { name: "选择" }));
  expect(within(target).queryByRole("group", { name: "任务视图" })).toBeNull();
  await user.click(screen.getByRole("button", { name: "退出选择" }));
  expect(within(target).getByRole("group", { name: "任务视图" })).toBeVisible();

  page.unmount();
  expect(target).toBeEmptyDOMElement();
  target.remove();
});

it("renders board cards with only title, status, owner and one action", async () => {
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
  await screen.findByRole("heading", { name: "任务清单" });
  await user.click(screen.getByRole("button", { name: "看板" }));

  const card = screen
    .getByRole("button", { name: "打开任务：看板任务" })
    .closest("article")!;
  expect(card).toHaveTextContent("看板任务");
  expect(card).toHaveTextContent("待验收");
  expect(card).toHaveTextContent("橘猫");
  expect(within(card).queryByText("订单系统")).not.toBeInTheDocument();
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
  await screen.findByRole("heading", { name: "任务清单" });
  await user.click(screen.getByRole("button", { name: "看板" }));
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
  await screen.findByRole("heading", { name: "任务清单" });
  await user.click(screen.getByRole("button", { name: "看板" }));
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
  await screen.findByRole("heading", { name: "任务清单" });
  await user.click(screen.getByRole("button", { name: "看板" }));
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
  await screen.findByRole("heading", { name: "任务清单" });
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
  await screen.findByRole("heading", { name: "任务清单" });
  expect(screen.getByRole("button", { name: "调整预算" })).toBeVisible();
  await user.click(screen.getByRole("button", { name: "调整预算" }));
  expect(openTask).toHaveBeenCalledWith("orders", "预算耗尽");
  expect(openThread).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "看板" }));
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
  await screen.findByRole("heading", { name: "任务清单" });
  await user.click(screen.getByRole("button", { name: "看板" }));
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
  await screen.findByRole("heading", { name: "任务清单" });
  const create = screen.getAllByRole("button", { name: /新建任务/ });
  expect(create).toHaveLength(1);
  expect(create[0].className).toMatch(/_task-head-control_/);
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
  await screen.findByRole("heading", { name: "任务清单" });
  await user.type(screen.getByLabelText("搜索任务"), "不存在的任务");
  await waitFor(() =>
    expect(screen.getByText("没有匹配的任务。")).toBeVisible(),
  );
  expect(screen.getAllByRole("button", { name: /新建任务/ })).toHaveLength(1);
  expect(screen.getByRole("button", { name: "清除筛选" })).toBeVisible();
});

it("describes an archived-only list without pointing at a missing action", async () => {
  const archived = task("已经验收", "orders", "completed", "succeeded");
  request.mockResolvedValue({
    tasks: [archived],
    workspaces: { orders: "订单系统" },
    needs_attention: [],
  } satisfies TaskBoard);
  const user = userEvent.setup();
  render(<TaskBoardPage onOpenTask={() => {}} />);
  await screen.findByRole("heading", { name: "任务清单" });

  const footer = screen.getByRole("button", { name: /已归档 1 项/ });
  expect(footer).toBeVisible();
  // One archived task is not an empty board: the copy describes this list and
  // never points at a control that does not exist here.
  expect(screen.queryByText(/创建第一个任务/)).not.toBeInTheDocument();
  expect(screen.queryByText(/用右上角的/)).not.toBeInTheDocument();
  expect(
    screen.getByText("当前没有待推进的任务，已归档的任务可在下方查看。"),
  ).toBeVisible();
  // Nothing is selectable, so the selection entry must not open a dead mode.
  expect(
    screen.queryByRole("button", { name: "选择" }),
  ).not.toBeInTheDocument();
  const create = screen.getAllByRole("button", { name: /新建任务/ });
  expect(create).toHaveLength(1);
  expect(create[0].className).toMatch(/_task-head-control_/);

  await user.click(footer);
  expect(
    await screen.findByRole("button", { name: /已经验收/ }),
  ).toBeInTheDocument();

  const selectButton = screen.getByRole("button", { name: "选择" });
  expect(selectButton).toBeVisible();
  await user.click(selectButton);
  await user.click(
    screen.getByRole("checkbox", { name: "选择任务：已经验收" }),
  );
  expect(screen.getByText("已选 1 项")).toBeVisible();

  await user.click(screen.getByRole("button", { name: /已归档 1 项/ }));
  expect(screen.queryByText("已选 1 项")).not.toBeInTheDocument();
  expect(
    screen.queryByRole("button", { name: "选择" }),
  ).not.toBeInTheDocument();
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
    await screen.findByRole("heading", { name: "任务清单" });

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
    expect(create[0].className).toMatch(/_task-head-control_/);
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
    await screen.findByRole("heading", { name: "任务清单" });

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
    await screen.findByRole("heading", { name: "任务清单" });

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
  await screen.findByRole("heading", { name: "任务清单" });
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
    await screen.findByRole("heading", { name: "任务清单" });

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
    await screen.findByRole("heading", { name: "任务清单" });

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

it("renders owner cat avatar and executor badge in board card when member_profiles has a preset", async () => {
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
  await screen.findByRole("heading", { name: "任务清单" });
  await user.click(screen.getByRole("button", { name: "看板" }));

  const card = screen
    .getByRole("button", { name: "打开任务：头像任务" })
    .closest("article")!;
  expect(card).toHaveTextContent("橘猫");
  // The executor badge carries data-cli; a first-letter span would not have it.
  expect(card.querySelector('[data-cli="A"]')).not.toBeNull();
});

it("renders owner avatar in list row and shows executor badge when member_profiles has executor", async () => {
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
  await screen.findByRole("heading", { name: "任务清单" });

  const row = screen
    .getByRole("button", { name: /清单头像/ })
    .closest("article")!;
  expect(row).toHaveTextContent("橘猫");
  expect(row.querySelector('[data-cli="A"]')).not.toBeNull();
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
  await screen.findByRole("heading", { name: "任务清单" });
  await user.click(screen.getByRole("button", { name: "看板" }));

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
  await screen.findByRole("heading", { name: "任务清单" });
  await user.click(screen.getByRole("button", { name: "看板" }));

  const card = screen
    .getByRole("button", { name: "打开任务：仅档案任务" })
    .closest("article")!;
  // Must not fall through to "未分配" just because members lacks this ID.
  expect(card).toHaveTextContent("档案成员");
  expect(card).not.toHaveTextContent("未分配");
  expect(card.querySelector('[data-cli="C"]')).not.toBeNull();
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
  await screen.findByRole("heading", { name: "任务清单" });

  const row = screen
    .getByRole("button", { name: /清单仅档案/ })
    .closest("article")!;
  // Must not fall through to the "任务负责人" placeholder.
  expect(row).toHaveTextContent("档案成员");
  expect(row).not.toHaveTextContent("任务负责人");
});
