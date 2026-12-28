import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeAll, expect, it, vi } from "vitest";
import type { ProjectTaskView } from "../../api/client";
import { TaskDeliveryReceipt } from "./TaskDeliveryReceipt";
import { taskFocusMeta } from "../../lib/tasks";
import { TaskDetail } from "./TaskDetail";

const { request } = vi.hoisted(() => ({ request: vi.fn() }));
vi.mock("../../api/http", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../api/http")>()),
  api: request,
}));

beforeAll(() => {
  HTMLDialogElement.prototype.showModal = function () {
    this.open = true;
  };
  HTMLDialogElement.prototype.close = function () {
    this.open = false;
  };
});

afterEach(() => {
  cleanup();
  request.mockReset();
});

async function choosePassed() {
  fireEvent.click(screen.getByRole("combobox", { name: "判断：结论有来源" }));
  fireEvent.click(await screen.findByRole("option", { name: "通过" }));
}

const baseView: ProjectTaskView = {
  task: {
    id: "task",
    workspace_id: "ws",
    thread_id: "thread",
    current_revision: 1,
    owner_member_id: "owner",
    owner_revision: 1,
    root_task_id: "task",
    root_control_epoch: 1,
    budget_account_id: "budget",
    collaboration_scope_id: "scope",
    status: "active",
    priority: 0,
    evaluation_generation: 1,
    evaluation_status: "incomplete",
    waiting_reason: "",
    created_at: "2026-11-04T00:00:00Z",
    updated_at: "2026-11-04T00:00:00Z",
  },
  revision: {
    task_id: "task",
    revision: 1,
    goal: "完成可追溯研究",
    scope: [],
    non_goals: [],
    constraint_refs: [],
    acceptance: [
      {
        criterion_id: "outcome",
        statement: "结论有来源",
        required: true,
        kind: "outcome",
        evidence_requirements: ["exact_candidate"],
        evaluation_policy: "all_required",
      },
    ],
    input_refs: [],
    allowed_actions: ["read"],
    source_message_id: "message",
    accepted_by: "user",
    acceptance_evidence: "message",
    created_at: "2026-11-04T00:00:00Z",
    digest: "goal-digest",
  },
  budget: {
    id: "budget",
    root_task_id: "task",
    policy: {
      policy_version: 2,
      rework_rounds: 5,
      max_handoffs: 50,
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
    revision: 3,
    used_continuations: 2,
    reserved_runs: 1,
    active_branches: 0,
    active_writers: 0,
    fix_rounds_by_issue: {},
    no_progress_by_branch: {},
    updated_at: "2026-11-04T00:00:00Z",
  },
  completions: [],
};

const artifact = {
  id: "report",
  version: 2,
  revision: 1,
  thread_id: "thread",
  run_id: "run",
  step_id: "step",
  type: "report",
  title: "研究报告",
  body: "正文",
  findings: [],
  source_ids: [],
  limitations: [],
  feedback: "",
  feedback_at: "",
  created_at: "2026-11-04T00:00:00Z",
  files: [
    {
      media_type: "text/plain",
      name: "report.txt",
      sha256: "sha",
      size: 2048,
      source_id: "file-source",
    },
  ],
};

const deliveredMessage = {
  id: "reply",
  thread_id: "thread",
  run_id: "run",
  step_id: "step",
  agent_id: "owner",
  agent_name: "研究员",
  role: "assistant",
  content: "研究结论与来源说明",
  status: "completed",
  created_at: "2026-11-04T00:00:00Z",
};

const succeededRun = {
  id: "run",
  task_id: "task",
  thread_id: "thread",
  status: "succeeded",
  coordinator_id: "owner",
  agents: [],
  error: "",
  created_at: "2026-11-04T00:00:00Z",
  started_at: "2026-11-04T00:00:00Z",
  finished_at: "2026-11-04T00:01:00Z",
  delivery: {
    message_ids: ["reply"],
    artifact_refs: [{ id: "report", version: 2 }],
  },
};

function makeView(change: (view: ProjectTaskView) => void = () => {}) {
  const view = structuredClone(baseView);
  change(view);
  return view;
}

function deliveries({
  runs = [],
  artifacts = [],
  messages = [],
}: {
  runs?: unknown[];
  artifacts?: unknown[];
  messages?: unknown[];
} = {}) {
  return {
    task_id: "task",
    runs,
    artifacts,
    messages,
  };
}

function mockRoutes({
  view = baseView,
  delivery = deliveries(),
  questions = [],
  tasks = [],
  childQuestions = {},
  runDetail,
  completionResponse,
}: {
  view?: ProjectTaskView;
  delivery?: ReturnType<typeof deliveries>;
  questions?: unknown[];
  tasks?: ProjectTaskView[];
  childQuestions?: Record<string, unknown[]>;
  runDetail?: unknown;
  completionResponse?: unknown;
} = {}) {
  request.mockImplementation(async (path: string, method?: string) => {
    if (path === "/api/v1/tasks/task" && !method) return structuredClone(view);
    if (path === "/api/v1/tasks/task/deliveries")
      return structuredClone(delivery);
    if (path === "/api/v1/tasks/task/questions") return { items: questions };
    if (path === "/api/v1/workspaces/ws/tasks") return { items: tasks };
    if (path === "/api/v1/runs/run") return runDetail;
    if (path === "/api/v1/tasks/task/start")
      return { id: "run", thread_id: "thread" };
    if (
      path === "/api/v1/tasks/task/completions" &&
      method === "POST" &&
      completionResponse !== undefined
    )
      return structuredClone(completionResponse);
    const child = path.match(/^\/api\/v1\/tasks\/([^/]+)\/questions$/);
    if (child) return { items: childQuestions[child[1]] ?? [] };
    return {};
  });
}

function requestedPaths() {
  return request.mock.calls.map(([path]) => String(path));
}

it("answers revision-bound questions without task settings or source requests", async () => {
  mockRoutes({
    questions: [
      {
        id: "question",
        task_id: "task",
        task_revision: 1,
        blocking_scope: "范围",
        body: "是否包含反证？",
        options: ["包含"],
        recommended: "包含",
        status: "open",
        created_at: "2026-11-04T00:00:00Z",
      },
    ],
  });
  const user = userEvent.setup();
  render(
    <TaskDetail
      taskID="task"
      agents={[]}
      onOpenThread={() => {}}
      onOpenArtifact={() => {}}
    />,
  );
  expect(
    await screen.findByRole("heading", { name: "完成可追溯研究" }),
  ).toBeVisible();
  await user.click(screen.getByRole("button", { name: "提交回答" }));
  expect(request).toHaveBeenCalledWith(
    "/api/v1/tasks/task/questions/question/answers",
    "POST",
    expect.objectContaining({ answer: "包含" }),
    { "If-Match": "1" },
  );

  expect(screen.queryByText("任务设置")).not.toBeInTheDocument();
  expect(screen.queryByText("补充与纠偏")).not.toBeInTheDocument();
  expect(screen.queryByText("目标版本")).not.toBeInTheDocument();
  expect(screen.queryByText("本任务协作预算")).not.toBeInTheDocument();
  expect(screen.queryByText("暂停任务")).not.toBeInTheDocument();
  expect(screen.queryByText("取消任务")).not.toBeInTheDocument();

  const paths = requestedPaths();
  expect(paths.some((path) => path.includes("/inbox"))).toBe(false);
  expect(paths.some((path) => path.includes("/revisions"))).toBe(false);
  expect(paths.some((path) => path.includes("/budget"))).toBe(false);
  expect(paths.some((path) => path.includes("/actions"))).toBe(false);
  expect(
    paths.some(
      (path) =>
        path.startsWith("/api/v1/threads/") && !path.endsWith("/candidates"),
    ),
  ).toBe(false);
});

it("opens a dedicated acceptance dialog and records an exact artifact version", async () => {
  const view = makeView((current) => {
    current.last_run_status = "succeeded";
    current.last_run_id = "run";
  });
  mockRoutes({
    view,
    delivery: deliveries({ runs: [succeededRun], artifacts: [artifact] }),
  });
  const user = userEvent.setup();
  render(
    <TaskDetail
      taskID="task"
      agents={[]}
      onOpenThread={() => {}}
      onOpenArtifact={() => {}}
    />,
  );
  await screen.findByRole("heading", { name: "完成可追溯研究" });
  await user.click(screen.getAllByRole("button", { name: "去验收" })[0]);

  expect(screen.getByRole("dialog", { name: "人工验收" })).toBeVisible();
  expect(screen.getByRole("radio", { name: "研究报告 · v2" })).toBeChecked();
  expect(screen.getByRole("checkbox", { name: "研究报告 · v2" })).toBeChecked();
  await choosePassed();
  await user.click(screen.getByRole("button", { name: "提交验收" }));

  await waitFor(() =>
    expect(request).toHaveBeenCalledWith(
      "/api/v1/tasks/task/completions",
      "POST",
      expect.objectContaining({
        evaluation_generation: 1,
        input_snapshot_digest: "goal-digest",
        candidate_refs: ["artifact:report@v2"],
        judge_member_id: "user",
        evidence_producer: "human_confirmed",
        results: [
          {
            criterion_id: "outcome",
            result: "passed",
            evidence: ["artifact:report@v2"],
            limitations: [],
          },
        ],
      }),
    ),
  );
  await waitFor(() =>
    expect(
      screen.queryByRole("dialog", { name: "人工验收" }),
    ).not.toBeInTheDocument(),
  );
});

it("cancels acceptance without saving a decision", async () => {
  const view = makeView((current) => {
    current.last_run_status = "succeeded";
    current.last_run_id = "run";
  });
  mockRoutes({
    view,
    delivery: deliveries({ runs: [succeededRun], artifacts: [artifact] }),
  });
  const user = userEvent.setup();
  render(
    <TaskDetail
      taskID="task"
      agents={[]}
      onOpenThread={() => {}}
      onOpenArtifact={() => {}}
    />,
  );
  await screen.findByRole("heading", { name: "完成可追溯研究" });
  await user.click(screen.getAllByRole("button", { name: "去验收" })[0]);
  await user.click(screen.getByRole("button", { name: "取消" }));

  expect(
    screen.queryByRole("dialog", { name: "人工验收" }),
  ).not.toBeInTheDocument();
  expect(request).not.toHaveBeenCalledWith(
    "/api/v1/tasks/task/completions",
    "POST",
    expect.anything(),
  );
});

it("keeps one save in flight despite dismiss and reopen attempts", async () => {
  const view = makeView((current) => {
    current.last_run_status = "succeeded";
    current.last_run_id = "run";
  });
  let finish: () => void = () => {};
  request.mockImplementation(async (path: string, method?: string) => {
    if (path === "/api/v1/tasks/task" && !method) return structuredClone(view);
    if (path === "/api/v1/tasks/task/deliveries")
      return deliveries({ runs: [succeededRun], artifacts: [artifact] });
    if (path === "/api/v1/tasks/task/questions") return { items: [] };
    if (path === "/api/v1/workspaces/ws/tasks") return { items: [] };
    if (path === "/api/v1/tasks/task/completions" && method === "POST")
      return new Promise<void>((resolve) => {
        finish = resolve;
      });
    return {};
  });
  const completionCalls = () =>
    request.mock.calls.filter(
      ([path, method]) =>
        path === "/api/v1/tasks/task/completions" && method === "POST",
    ).length;
  const user = userEvent.setup();
  render(
    <TaskDetail
      taskID="task"
      agents={[]}
      onOpenThread={() => {}}
      onOpenArtifact={() => {}}
    />,
  );
  await screen.findByRole("heading", { name: "完成可追溯研究" });
  await user.click(screen.getAllByRole("button", { name: "去验收" })[0]);
  const dialog = screen.getByRole("dialog", { name: "人工验收" });
  await choosePassed();
  await user.click(within(dialog).getByRole("button", { name: "提交验收" }));
  expect(completionCalls()).toBe(1);

  await user.click(screen.getByRole("button", { name: "关闭窗口" }));
  fireEvent(dialog, new Event("cancel", { cancelable: true }));
  fireEvent.pointerDown(dialog);
  fireEvent.click(dialog);
  fireEvent.click(screen.getAllByRole("button", { name: "去验收" })[0]);

  expect(screen.getByRole("dialog", { name: "人工验收" })).toBeVisible();
  expect(completionCalls()).toBe(1);

  finish();
  await waitFor(() =>
    expect(
      screen.queryByRole("dialog", { name: "人工验收" }),
    ).not.toBeInTheDocument(),
  );
  expect(completionCalls()).toBe(1);
});

it("freezes the acceptance basis when a poll changes the task revision", async () => {
  const initialView = makeView((current) => {
    current.last_run_status = "succeeded";
    current.last_run_id = "run";
  });
  const updatedView = structuredClone(initialView);
  updatedView.task.current_revision = 2;
  updatedView.task.evaluation_generation = 2;
  updatedView.revision.revision = 2;
  updatedView.revision.goal = "完成新一轮研究";
  updatedView.revision.acceptance = [
    {
      criterion_id: "outcome",
      statement: "新结论必须复核",
      required: true,
      kind: "outcome",
      evidence_requirements: ["exact_candidate"],
      evaluation_policy: "all_required",
    },
  ];
  updatedView.revision.digest = "new-digest";
  const updatedArtifact = { ...artifact, version: 3 };
  const updatedRun = {
    ...succeededRun,
    delivery: {
      ...succeededRun.delivery,
      artifact_refs: [{ id: "report", version: 3 }],
    },
  };
  let taskCalls = 0;
  let deliveryCalls = 0;
  request.mockImplementation(async (path: string) => {
    if (path === "/api/v1/tasks/task")
      return structuredClone(++taskCalls === 1 ? initialView : updatedView);
    if (path === "/api/v1/tasks/task/deliveries")
      return structuredClone(
        ++deliveryCalls === 1
          ? deliveries({ runs: [succeededRun], artifacts: [artifact] })
          : deliveries({ runs: [updatedRun], artifacts: [updatedArtifact] }),
      );
    if (path === "/api/v1/tasks/task/questions") return { items: [] };
    if (path === "/api/v1/workspaces/ws/tasks") return { items: [] };
    return {};
  });
  const user = userEvent.setup();
  render(
    <TaskDetail
      taskID="task"
      agents={[]}
      onOpenThread={() => {}}
      onOpenArtifact={() => {}}
    />,
  );
  await screen.findByRole("heading", { name: "完成可追溯研究" });
  await user.click(screen.getAllByRole("button", { name: "去验收" })[0]);
  const opened = screen.getByRole("dialog", { name: "人工验收" });
  await choosePassed();
  expect(
    within(opened).getByRole("radio", { name: "研究报告 · v2" }),
  ).toBeChecked();

  // The page polls every 3 seconds; the goal and exact candidate set change
  // while the dialog is still open.
  await new Promise((resolve) => setTimeout(resolve, 3300));
  await waitFor(
    () =>
      expect(
        within(screen.getByRole("dialog", { name: "人工验收" })).getByText(
          "验收依据已更新",
        ),
      ).toBeVisible(),
    { timeout: 3000 },
  );

  const stale = screen.getByRole("dialog", { name: "人工验收" });
  expect(within(stale).getByText(/结论有来源/)).toBeVisible();
  expect(within(stale).queryByText(/新结论必须复核/)).not.toBeInTheDocument();
  expect(
    within(stale).getByRole("button", { name: "验收依据已变化" }),
  ).toBeDisabled();
  fireEvent.submit(within(stale).getByRole("form", { name: "人工验收表单" }));
  expect(request).not.toHaveBeenCalledWith(
    "/api/v1/tasks/task/completions",
    "POST",
    expect.anything(),
  );

  await user.click(within(stale).getByRole("button", { name: "重新核对" }));
  const refreshed = screen.getByRole("dialog", { name: "人工验收" });
  expect(within(refreshed).getByText(/新结论必须复核/)).toBeVisible();
  expect(
    within(refreshed).getByRole("radio", { name: "研究报告 · v3" }),
  ).toBeChecked();
  expect(
    within(refreshed).getByRole("combobox", {
      name: "判断：新结论必须复核",
    }),
  ).toHaveValue("inconclusive");
}, 15000);

it("uses an exact successful Delivery reply as the acceptance candidate", async () => {
  const view = makeView((current) => {
    current.last_run_status = "succeeded";
    current.last_run_id = "run";
  });
  mockRoutes({
    view,
    delivery: deliveries({
      runs: [succeededRun],
      messages: [deliveredMessage],
    }),
  });
  const user = userEvent.setup();
  render(
    <TaskDetail
      taskID="task"
      agents={[]}
      onOpenThread={() => {}}
      onOpenArtifact={() => {}}
    />,
  );
  await screen.findByRole("heading", { name: "完成可追溯研究" });
  expect(screen.getByText(/研究结论与来源说明/)).toBeVisible();
  await user.click(screen.getAllByRole("button", { name: "去验收" })[0]);
  await choosePassed();
  await user.click(screen.getByRole("button", { name: "提交验收" }));

  await waitFor(() =>
    expect(request).toHaveBeenCalledWith(
      "/api/v1/tasks/task/completions",
      "POST",
      expect.objectContaining({
        candidate_refs: ["message:reply"],
        results: [
          expect.objectContaining({
            evidence: ["message:reply"],
            result: "passed",
          }),
        ],
      }),
    ),
  );
});

it("does not offer acceptance when this task has no exact delivery", async () => {
  const view = makeView((current) => {
    current.last_run_status = "succeeded";
    current.last_run_id = "run";
  });
  mockRoutes({
    view,
    delivery: deliveries({
      runs: [{ ...succeededRun, delivery: undefined }],
    }),
  });
  const openThread = vi.fn();
  const user = userEvent.setup();
  render(
    <TaskDetail
      taskID="task"
      agents={[]}
      onOpenThread={openThread}
      onOpenArtifact={() => {}}
    />,
  );
  await screen.findByRole("heading", { name: "完成可追溯研究" });
  expect(
    screen.queryByRole("button", { name: "去验收" }),
  ).not.toBeInTheDocument();
  expect(screen.getByText(/没有本任务成功交付的确切成果或回复/)).toBeVisible();
  await user.click(screen.getAllByRole("button", { name: "打开会话" })[0]);
  expect(openThread).toHaveBeenCalledWith("thread");
});

it("opens an on-demand budget modal for exhausted budget tasks and patches with If-Match", async () => {
  const view = makeView((current) => {
    current.task.status = "waiting";
    current.task.waiting_reason = "budget";
    current.last_run_status = "canceled";
    current.last_run_id = "run";
    current.revision.acceptance = [];
  });
  mockRoutes({ view });
  const openThread = vi.fn();
  const user = userEvent.setup();
  render(
    <TaskDetail
      taskID="task"
      agents={[]}
      onOpenThread={openThread}
      onOpenArtifact={() => {}}
    />,
  );
  await screen.findByRole("heading", { name: "完成可追溯研究" });
  expect(screen.queryByText("本任务协作预算")).not.toBeInTheDocument();
  expect(screen.getByRole("slider", { name: "自动续办" })).toHaveValue("20");
  expect(screen.getByRole("region", { name: "协作预算" })).toHaveTextContent(
    "2 / 20",
  );
  expect(screen.getByRole("slider", { name: "评审返工" })).toHaveValue("5");
  expect(screen.getByRole("slider", { name: "单轮交接" })).toHaveValue("50");
  expect(requestedPaths().some((path) => path.includes("/budget"))).toBe(false);

  await user.click(
    screen.getAllByRole("button", { name: "调整预算并继续" })[0],
  );
  expect(
    await screen.findByRole("heading", { name: "调整任务预算" }),
  ).toBeVisible();

  // Quick increment raises auto_continuations by 20 (20 -> 40) and toggle sets rework_rounds to unlimited (0).
  await user.click(screen.getByRole("button", { name: "+20 续办" }));
  await user.click(screen.getByLabelText("评审打回返工轮数不限制"));
  await user.click(screen.getByRole("button", { name: "保存任务预算" }));

  await waitFor(() =>
    expect(request).toHaveBeenCalledWith(
      "/api/v1/tasks/task/budget",
      "PATCH",
      {
        policy: {
          policy_version: 2,
          rework_rounds: 0,
          max_handoffs: 50,
          auto_continuations: 40,
          parallel_branches: 4,
          writer_branches: 2,
          fix_rounds: 3,
          no_progress_failures: 2,
        },
      },
      { "If-Match": "3" },
    ),
  );
  expect(openThread).not.toHaveBeenCalled();
});

it("shows one 已停止 fact and retries from the exact stopped step", async () => {
  const view = makeView((current) => {
    current.task.status = "ready";
    current.task.waiting_reason = "";
    current.last_run_status = "canceled";
    current.last_run_id = "run";
    current.revision.acceptance = [];
  });
  const stoppedRun = {
    ...succeededRun,
    status: "canceled",
    delivery: undefined,
  };
  mockRoutes({
    view,
    delivery: deliveries({ runs: [stoppedRun] }),
    runDetail: {
      run: stoppedRun,
      steps: [{ id: "step", status: "canceled" }],
      attempts: [],
      cursor: 0,
    },
  });
  const user = userEvent.setup();
  render(
    <TaskDetail
      taskID="task"
      agents={[]}
      onOpenThread={() => {}}
      onOpenArtifact={() => {}}
    />,
  );
  await screen.findByRole("heading", { name: "完成可追溯研究" });
  expect(screen.getAllByText("执行已停止").length).toBeGreaterThan(0);
  expect(screen.getByText("上次执行在完成前停止")).toBeVisible();

  await user.click(screen.getAllByRole("button", { name: "从停止处继续" })[0]);
  await waitFor(() =>
    expect(request).toHaveBeenCalledWith(
      "/api/v1/runs/run/retry",
      "POST",
      { step_id: "step" },
      { "Idempotency-Key": expect.any(String) },
    ),
  );
  expect(
    requestedPaths().some(
      (path) =>
        path.startsWith("/api/v1/threads/") && !path.endsWith("/candidates"),
    ),
  ).toBe(false);
});

it("retries an unstarted skipped root step on a canceled run without calling empty-body retry", async () => {
  const view = makeView((current) => {
    current.task.status = "ready";
    current.task.waiting_reason = "";
    current.last_run_status = "canceled";
    current.last_run_id = "run";
    current.revision.acceptance = [];
  });
  const canceledRun = {
    ...succeededRun,
    status: "canceled",
    delivery: undefined,
  };
  mockRoutes({
    view,
    delivery: deliveries({ runs: [canceledRun] }),
    runDetail: {
      run: canceledRun,
      steps: [
        { id: "root-step", status: "skipped", depends_on: [] },
        { id: "child-step", status: "skipped", depends_on: ["root-step"] },
      ],
      attempts: [],
      cursor: 0,
    },
  });
  const user = userEvent.setup();
  render(
    <TaskDetail
      taskID="task"
      agents={[]}
      onOpenThread={() => {}}
      onOpenArtifact={() => {}}
    />,
  );
  await screen.findByRole("heading", { name: "完成可追溯研究" });

  await user.click(screen.getAllByRole("button", { name: "从停止处继续" })[0]);
  await waitFor(() =>
    expect(request).toHaveBeenCalledWith(
      "/api/v1/runs/run/retry",
      "POST",
      { step_id: "root-step" },
      { "Idempotency-Key": expect.any(String) },
    ),
  );
});

it("surfaces an error and never sends an empty-body retry when no retryable step exists", async () => {
  const view = makeView((current) => {
    current.task.status = "ready";
    current.task.waiting_reason = "";
    current.last_run_status = "failed";
    current.last_run_id = "run";
    current.revision.acceptance = [];
  });
  const failedRun = {
    ...succeededRun,
    status: "failed",
    delivery: undefined,
  };
  mockRoutes({
    view,
    delivery: deliveries({ runs: [failedRun] }),
    runDetail: {
      run: failedRun,
      steps: [
        { id: "child-step", status: "skipped", depends_on: ["missing-root"] },
      ],
      attempts: [],
      cursor: 0,
    },
  });
  const user = userEvent.setup();
  render(
    <TaskDetail
      taskID="task"
      agents={[]}
      onOpenThread={() => {}}
      onOpenArtifact={() => {}}
    />,
  );
  await screen.findByRole("heading", { name: "完成可追溯研究" });

  await user.click(screen.getAllByRole("button", { name: "从停止处继续" })[0]);
  await screen.findByText("未找到可重试的步骤，请打开会话查看详情。");
  const retryCalls = request.mock.calls.filter(
    ([path]) => path === "/api/v1/runs/run/retry",
  );
  expect(retryCalls).toHaveLength(0);
});

it("ignores drafts, failed-run artifacts and other versions during acceptance", async () => {
  const view = makeView((current) => {
    current.last_run_status = "succeeded";
    current.last_run_id = "run";
  });
  const draftArtifact = {
    ...artifact,
    id: "draft",
    version: 1,
    title: "失败草稿",
  };
  const failedRun = {
    ...succeededRun,
    id: "failed-run",
    status: "failed",
    delivery: undefined,
    error: "failed",
  };
  mockRoutes({
    view,
    delivery: deliveries({
      runs: [succeededRun, failedRun],
      artifacts: [artifact, draftArtifact],
      messages: [
        deliveredMessage,
        {
          ...deliveredMessage,
          id: "draft-reply",
          content: "未完成的草稿",
          status: "draft",
        },
      ],
    }),
  });
  const user = userEvent.setup();
  render(
    <TaskDetail
      taskID="task"
      agents={[]}
      onOpenThread={() => {}}
      onOpenArtifact={() => {}}
    />,
  );
  await screen.findByRole("heading", { name: "完成可追溯研究" });
  expect(screen.getByText(/研究报告 · v2/)).toBeVisible();
  expect(screen.queryByText(/失败草稿/)).not.toBeInTheDocument();
  expect(screen.queryByText(/未完成的草稿/)).not.toBeInTheDocument();

  await user.click(screen.getAllByRole("button", { name: "去验收" })[0]);
  expect(screen.getByRole("radio", { name: "研究报告 · v2" })).toBeChecked();
  expect(
    screen.queryByRole("radio", { name: /失败草稿/ }),
  ).not.toBeInTheDocument();
  expect(screen.queryByRole("radio", { name: /会话交付/ })).toBeInTheDocument();
});

it("expands the full original goal without restoring goal editing", async () => {
  const goal = "完成可追溯研究。\n第一段保留全部约束。\n第二段说明原始目标。";
  const view = makeView((current) => {
    current.revision.goal = goal;
    current.last_run_status = "succeeded";
    current.last_run_id = "run";
  });
  mockRoutes({
    view,
    delivery: deliveries({ runs: [succeededRun], artifacts: [artifact] }),
  });
  const user = userEvent.setup();
  render(
    <TaskDetail
      taskID="task"
      agents={[]}
      onOpenThread={() => {}}
      onOpenArtifact={() => {}}
    />,
  );
  await screen.findByRole("heading", { name: /完成可追溯研究/ });
  const toggle = screen.getByText("展开完整要求");
  expect(screen.queryByText(/第二段说明原始目标/)).not.toBeInTheDocument();
  await user.click(toggle);
  expect(screen.getByText(/第二段说明原始目标/)).toBeVisible();
  expect(screen.getByText("收起完整要求")).toBeVisible();
  expect(screen.queryByText("编辑目标")).not.toBeInTheDocument();
  expect(screen.queryByText(/生成 v2/)).not.toBeInTheDocument();
});

it("opens the real delivered artifact without listing attachment rows outside the card", async () => {
  const view = makeView((current) => {
    current.last_run_status = "succeeded";
    current.last_run_id = "run";
  });
  mockRoutes({
    view,
    delivery: deliveries({ runs: [succeededRun], artifacts: [artifact] }),
  });
  const openArtifact = vi.fn();
  const user = userEvent.setup();
  render(
    <TaskDetail
      taskID="task"
      agents={[]}
      onOpenThread={() => {}}
      onOpenArtifact={openArtifact}
    />,
  );
  await screen.findByRole("heading", { name: "完成可追溯研究" });
  const deliverables = screen.getByRole("region", { name: "成果" });
  expect(within(deliverables).queryByText("report.txt")).toBeNull();
  await user.click(screen.getByRole("button", { name: /研究报告 · v2/ }));
  expect(openArtifact).toHaveBeenCalledWith(
    expect.objectContaining({
      id: "report",
      version: 2,
      files: artifact.files,
    }),
    "delivered",
  );
});

it("starts a task that has a conversation but no execution yet", async () => {
  const view = makeView((current) => {
    current.task.status = "ready";
    current.revision.acceptance = [];
  });
  mockRoutes({ view });
  const openThread = vi.fn();
  const user = userEvent.setup();
  render(
    <TaskDetail
      taskID="task"
      agents={[]}
      onOpenThread={openThread}
      onOpenArtifact={() => {}}
    />,
  );
  await screen.findByRole("heading", { name: "完成可追溯研究" });
  await user.click(screen.getAllByRole("button", { name: "开始执行" })[0]);
  await waitFor(() =>
    expect(request).toHaveBeenCalledWith(
      "/api/v1/tasks/task/start",
      "POST",
      {},
    ),
  );
  expect(openThread).toHaveBeenCalledWith("thread");
});

it("keeps current and historical acceptance records readable", async () => {
  const view = makeView((current) => {
    current.task.status = "completed";
    current.task.evaluation_status = "complete";
    current.completions = [
      {
        id: "current",
        task_id: "task",
        task_revision: 1,
        evaluation_generation: 1,
        input_snapshot_digest: "goal-digest",
        candidate_refs: ["artifact:report@v2"],
        results: [
          {
            criterion_id: "outcome",
            result: "passed",
            evidence: ["artifact:report@v2"],
            limitations: [],
          },
        ],
        unresolved: [],
        evidence_producer: "human_confirmed",
        judge_member_id: "user",
        subject_digest: "subject",
        validity: "current",
        created_at: "2026-11-04T01:00:00Z",
      },
      {
        id: "history",
        task_id: "task",
        task_revision: 0,
        evaluation_generation: 1,
        input_snapshot_digest: "old-digest",
        candidate_refs: [],
        results: [],
        unresolved: [],
        evidence_producer: "member_reported",
        judge_member_id: "owner",
        subject_digest: "old-subject",
        validity: "superseded",
        created_at: "2026-11-03T01:00:00Z",
      },
    ];
  });
  mockRoutes({ view });
  const user = userEvent.setup();
  render(
    <TaskDetail
      taskID="task"
      agents={[]}
      onOpenThread={() => {}}
      onOpenArtifact={() => {}}
    />,
  );
  await screen.findByRole("heading", { name: "完成可追溯研究" });
  expect(screen.getByText("2 条验收记录")).toBeVisible();
  await user.click(screen.getByText("2 条验收记录"));
  expect(screen.getByText("当前版本验收记录")).toBeVisible();
  expect(screen.getByText("历史验收 · 目标 v0")).toBeVisible();
});

it("shows display name and executor badge from globalAgents when owner has left the workspace", async () => {
  // The owner ID is NOT in agents (workspace members), but IS in globalAgents
  // (/api/v1/agents). TaskDetail must fall through to globalAgents so the
  // sidebar "负责人" shows the actual profile instead of the raw ID.
  const formerOwnerAgent = {
    id: "former-owner",
    display_name: "橘猫",
    avatar: "cat:orange",
    executor: "agy",
  };
  mockRoutes({
    view: makeView((v) => {
      v.task.owner_member_id = "former-owner";
    }),
  });
  render(
    <TaskDetail
      taskID="task"
      agents={[]}
      globalAgents={[formerOwnerAgent as never]}
      onOpenThread={() => {}}
      onOpenArtifact={() => {}}
    />,
  );
  await screen.findByRole("heading", { name: "完成可追溯研究" });

  // "负责人" dt + its dd must resolve from globalAgents.
  const ownerDt = screen.getByText("负责人");
  const ownerDd = ownerDt.nextElementSibling!;
  expect(ownerDd).toHaveTextContent("橘猫");
  expect(ownerDd).not.toHaveTextContent("former-owner");
  // The executor badge (data-cli) must be present for the agy executor.
  expect(ownerDd.querySelector('[data-cli="A"]')).not.toBeNull();
});

it("shows raw ID when owner is absent from both agents and globalAgents", async () => {
  // Neither workspace agents nor globalAgents has this ID — raw ID is the
  // intended degraded display.
  mockRoutes({
    view: makeView((v) => {
      v.task.owner_member_id = "unknown-agent";
    }),
  });
  render(
    <TaskDetail
      taskID="task"
      agents={[]}
      globalAgents={[]}
      onOpenThread={() => {}}
      onOpenArtifact={() => {}}
    />,
  );
  await screen.findByRole("heading", { name: "完成可追溯研究" });

  const ownerDt = screen.getByText("负责人");
  const ownerDd = ownerDt.nextElementSibling!;
  expect(ownerDd).toHaveTextContent("unknown-agent");
});

it("shows auto-apply and git commit summary in the acceptance notice when returned", async () => {
  const view = makeView((current) => {
    current.last_run_status = "succeeded";
    current.last_run_id = "run";
  });
  mockRoutes({
    view,
    delivery: deliveries({
      runs: [succeededRun],
      artifacts: [artifact],
      messages: [deliveredMessage],
    }),
    completionResponse: {
      id: "comp-1",
      task_id: "task",
      task_revision: 1,
      evaluation_generation: 1,
      input_snapshot_digest: "rev-digest",
      subject_digest: "sub-digest",
      candidate_refs: ["artifact:report@v2"],
      results: [
        {
          criterion_id: "outcome",
          result: "passed",
          evidence: ["artifact:report@v2"],
          limitations: [],
        },
      ],
      judge_member_id: "user",
      evidence_producer: "human_confirmed",
      validity: "current",
      unresolved: [],
      created_at: "2026-11-04T00:00:00Z",
      auto_delivery: {
        applied_files: 3,
        commit_sha: "abc1234",
      },
    },
  });
  const user = userEvent.setup();
  render(
    <TaskDetail
      taskID="task"
      agents={[]}
      onOpenThread={() => {}}
      onOpenArtifact={() => {}}
    />,
  );
  await screen.findByRole("heading", { name: "完成可追溯研究" });
  await user.click(screen.getAllByRole("button", { name: "去验收" })[0]);
  await choosePassed();
  await user.click(screen.getByRole("button", { name: "提交验收" }));
  expect(
    await screen.findByText("已验收，已应用并提交 3 个文件。"),
  ).toBeVisible();
});

it("keeps task deliverables compact without outer media players and opens the artifact on click", async () => {
  const user = userEvent.setup();
  const onOpenArtifact = vi.fn();
  const mediaArtifact = {
    ...artifact,
    title: "UI 验收报告",
    files: [
      {
        media_type: "image/png",
        name: "home.png",
        sha256: "sha-img",
        size: 1024,
        source_id: "src-img",
      },
      {
        media_type: "video/mp4",
        name: "demo.mp4",
        sha256: "sha-vid",
        size: 4096,
        source_id: "src-vid",
      },
      {
        media_type: "text/plain",
        name: "notes.txt",
        sha256: "sha-txt",
        size: 512,
        source_id: "src-txt",
      },
    ],
  };
  mockRoutes({
    view: makeView((current) => {
      current.last_run_status = "succeeded";
      current.last_run_id = "run";
    }),
    delivery: deliveries({
      runs: [succeededRun],
      artifacts: [mediaArtifact],
    }),
  });

  render(
    <TaskDetail
      taskID="task"
      agents={[]}
      onOpenThread={() => {}}
      onOpenArtifact={onOpenArtifact}
    />,
  );

  const deliverables = await screen.findByRole("region", { name: "成果" });
  expect(deliverables.querySelectorAll("img")).toHaveLength(0);
  expect(deliverables.querySelectorAll("video")).toHaveLength(0);
  expect(deliverables.querySelectorAll("ul")).toHaveLength(0);
  expect(within(deliverables).queryByText("home.png")).toBeNull();
  expect(within(deliverables).queryByText("demo.mp4")).toBeNull();
  expect(within(deliverables).queryByText("notes.txt")).toBeNull();

  const openButton = within(deliverables).getByRole("button", {
    name: /UI 验收报告/,
  });
  await user.click(openButton);
  expect(onOpenArtifact).toHaveBeenCalledWith(mediaArtifact, "delivered");
});

it("renders the immutable goal revision timeline v1..vN and adjusts budget via cg-range slider", async () => {
  const view = makeView((current) => {
    current.task.current_revision = 2;
    current.revision.revision = 2;
    current.revision.goal = "补齐回归测试与边界验证";
    current.revisions = [
      {
        ...current.revision,
        revision: 2,
        goal: "补齐回归测试与边界验证",
        created_at: "2026-11-04T02:00:00Z",
      },
      {
        ...current.revision,
        revision: 1,
        goal: "完成初版研究方案",
        created_at: "2026-11-04T00:00:00Z",
      },
    ];
  });
  mockRoutes({ view });
  const user = userEvent.setup();
  render(
    <TaskDetail
      taskID="task"
      agents={[]}
      onOpenThread={() => {}}
      onOpenArtifact={() => {}}
    />,
  );
  await screen.findByRole("heading", { name: /补齐回归测试与边界验证/ });

  await user.click(screen.getByText("历史目标 · 2 版"));
  const timeline = screen.getByRole("region", {
    name: "不可变目标修订时间轴",
  });
  expect(timeline).toHaveTextContent("共 2 版");
  expect(timeline).toHaveTextContent(/v2 · 用户确认/);
  expect(timeline).toHaveTextContent(/v1 · 用户确认/);
  expect(timeline).toHaveTextContent("完成初版研究方案");

  await user.click(screen.getByText("协作预算与限制"));
  await user.click(screen.getByRole("button", { name: "调整预算" }));
  const handoffSlider = await screen.findByRole("slider", {
    name: "单轮协作交接总数（次）",
  });
  fireEvent.change(handoffSlider, { target: { value: "120" } });
  await user.click(screen.getByRole("button", { name: "保存任务预算" }));

  await waitFor(() =>
    expect(request).toHaveBeenCalledWith(
      "/api/v1/tasks/task/budget",
      "PATCH",
      expect.objectContaining({
        policy: expect.objectContaining({
          max_handoffs: 120,
        }),
      }),
      { "If-Match": "3" },
    ),
  );
});

it("keeps the leading research finding next to its limitation", async () => {
  const view = makeView();
  view.progress = {
    phase: "review",
    action: { kind: "review", task_id: "task" },
    outcome: "召回率有所提高",
    limitation: "仅验证了短文本",
    results: [
      {
        kind: "research_report",
        task_id: "task",
        status: "delivered",
        artifact_id: "report",
        version: 2,
      },
    ],
  };
  mockRoutes({ view });
  render(
    <TaskDetail
      taskID="task"
      agents={[]}
      onOpenThread={vi.fn()}
      onOpenArtifact={vi.fn()}
    />,
  );
  expect(await screen.findByText("召回率有所提高")).toBeVisible();
  expect(screen.getByText("仅验证了短文本")).toBeVisible();
});

it("shows one concise issue, keeps each reviewer's evidence and folds resolved comments", async () => {
  const view = makeView();
  view.progress = {
    phase: "verification",
    action: { kind: "view", task_id: "task" },
    open_issues: 1,
    issues: [
      {
        id: "a",
        task_id: "trial",
        revision: 1,
        status: "retest",
        summary: "样本口径不一致",
        category: "bug",
        evidence: [
          {
            reviewer_id: "alice",
            reviewer_name: "复核甲",
            location: "table 1",
            evidence: "时间范围重叠",
            resolved: false,
          },
          {
            reviewer_id: "bob",
            reviewer_name: "复核乙",
            location: "table 2",
            evidence: "重复样本已移除",
            resolved: true,
          },
        ],
      },
      {
        id: "b",
        task_id: "task",
        revision: 1,
        status: "resolved",
        summary: "引用缺少页码",
        category: "missing_requirement",
        evidence: [],
      },
    ],
    milestones: [
      { kind: "started" },
      { kind: "returned", actor_name: "复核甲" },
    ],
  };
  const child = makeView((v) => {
    v.task.parent_id = "task";
    v.task.id = "trial";
    v.revision.goal = "核对样本";
  });
  history.replaceState({}, "", "#issues");
  mockRoutes({ view, tasks: [child] });
  const user = userEvent.setup(),
    open = vi.fn();
  render(
    <TaskDetail
      taskID="task"
      agents={[]}
      onOpenArtifact={vi.fn()}
      onOpenThread={vi.fn()}
      onOpenTask={open}
    />,
  );
  const issues = await screen.findByRole("region", { name: "复核问题" });
  history.replaceState({}, "", window.location.pathname);
  expect(issues).toHaveFocus();
  expect(within(issues).getByText("已修改，待复测")).toBeVisible();
  expect(screen.getByText("时间范围重叠")).not.toBeVisible();
  expect(screen.getByText("引用缺少页码")).not.toBeVisible();
  await user.click(screen.getByText("样本口径不一致"));
  expect(screen.getByText("复核乙")).toBeVisible();
  expect(screen.getByText("时间范围重叠")).toBeVisible();
  await user.click(screen.getByRole("button", { name: "打开相关子任务" }));
  expect(open).toHaveBeenCalledWith("trial");
  expect(requestedPaths()).not.toContain("/api/v1/tasks/trial/questions");
  await user.click(screen.getByText("历史问题 · 1"));
  expect(screen.getByText("引用缺少页码")).toBeVisible();
  expect(screen.getByText("提出阻塞问题")).toBeVisible();
});

it("prioritizes a blocking choice, hides stale options, and never offers an old result for review", async () => {
  const view = makeView();
  view.task.current_revision = 2;
  view.progress = {
    phase: "needs_answer",
    action: {
      kind: "answer",
      task_id: "task",
      question_id: "scope",
      prompt: "保留对照组吗？",
    },
    decisions: 2,
  };
  view.last_run_id = "run";
  const question = {
    status: "open",
    task_id: "task",
    task_revision: 2,
    blocking_scope: "branch",
    options: ["是"],
    recommended: "是",
  };
  mockRoutes({
    view,
    questions: [
      { ...question, id: "expired", task_revision: 1, body: "已失效的选项" },
      { ...question, id: "format", body: "需要附件吗？" },
      {
        ...question,
        id: "scope",
        blocking_scope: "task",
        body: "保留对照组吗？",
      },
    ],
    delivery: deliveries({
      runs: [{ ...succeededRun, task_revision: 1, evaluation_generation: 1 }],
      artifacts: [artifact],
    }),
  });
  const user = userEvent.setup();
  render(
    <TaskDetail
      taskID="task"
      agents={[]}
      onOpenArtifact={vi.fn()}
      onOpenThread={vi.fn()}
    />,
  );
  expect(
    await screen.findByRole("heading", { name: "保留对照组吗？" }),
  ).toBeVisible();
  expect(screen.queryByText("已失效的选项")).not.toBeInTheDocument();
  expect(screen.queryByText("需要附件吗？")).not.toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "另 1 项决定" }));
  expect(screen.getByText("需要附件吗？")).toBeVisible();
  expect(screen.getByText("历史成果 · 1")).toBeVisible();
  expect(
    screen.queryByRole("button", { name: "去验收" }),
  ).not.toBeInTheDocument();
});

it("keeps CI quiet and offers a versioned retry only for outstanding PRs", async () => {
  const waiting: ProjectTaskView = {
    ...baseView,
    progress: {
      phase: "delivering",
      activity: "waiting_checks",
      waiting_reason: "ci_pending",
      action: { task_id: "task", kind: "wait" },
    },
  };
  expect(taskFocusMeta(waiting)).toMatchObject({
    focus: "running",
    current: "等待必要检查通过",
  });
  const view: ProjectTaskView = {
    ...baseView,
    delivery_version: "frozen-subtree",
    progress: {
      phase: "delivery_issue",
      decisions: 1,
      action: { task_id: "task", kind: "view" },
      results: [
        { kind: "pr", task_id: "billing", title: "Billing", status: "merged" },
        { kind: "pr", task_id: "orders", title: "Orders", status: "open" },
      ],
    },
  };
  expect(taskFocusMeta(view)).toMatchObject({
    focus: "attention",
    label: "交付待确认",
  });
  const refresh = vi.fn().mockResolvedValue(undefined);
  request.mockResolvedValue({});
  const target = {
    task_id: "orders",
    task_revision: 1,
    evaluation_generation: 1,
    pr_number: 11,
    pr_url: "https://github.com/org/orders/pull/11",
    head_sha: "current-head",
    base_sha: "base",
    action: "merge_pr",
    status: "failed",
    error: "unfiltered internal path",
  };
  render(
    <TaskDeliveryReceipt
      item={view}
      refresh={refresh}
      record={{
        id: "decision",
        candidate_refs: ["message:reply"],
        created_at: "2026-12-01T09:00:00Z",
        task_id: "task",
        task_revision: 1,
        evaluation_generation: 1,
        evidence_producer: "human_confirmed",
        input_snapshot_digest: "revision",
        judge_member_id: "user",
        results: [],
        subject_digest: "result",
        unresolved: [],
        validity: "current",
        auto_delivery: {
          sequence: 2,
          version: "reviewed",
          targets: [
            {
              ...target,
              task_id: "billing",
              pr_number: 10,
              status: "confirmed",
              pr_merged: true,
              worktree_clean: true,
              pr_url: "https://github.com/org/billing/pull/10",
            },
            target,
          ],
        },
      }}
    />,
  );
  expect(screen.getByText(/1\/2 个 PR 已合并/)).toBeVisible();
  expect(screen.getByRole("link", { name: /Orders #11/ })).toHaveAttribute(
    "href",
    target.pr_url,
  );
  expect(screen.queryByText(/unfiltered|current-head/)).toBeNull();
  await userEvent
    .setup()
    .click(screen.getByRole("button", { name: "核对并继续合并" }));
  expect(request).toHaveBeenCalledWith(
    "/api/v1/tasks/task/retry-delivery",
    "POST",
    {
      completion_id: "decision",
      sequence: 2,
      delivery_version: "frozen-subtree",
    },
  );
  expect(refresh).toHaveBeenCalledOnce();
});
