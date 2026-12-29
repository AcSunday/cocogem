import type {
  Artifact,
  ProjectTaskView,
  Question,
  TaskProgress,
} from "../api/client";
import { deliveryReason } from "./deliveryPolicy";
import { isEnglish, t } from "./i18n";

export type TaskArtifactState = "draft" | "delivered" | "previous";
export type OpenTaskArtifact = (
  artifact: Artifact,
  state?: TaskArtifactState,
  workspaceID?: string,
) => void;

export const taskColumns = [
  {
    id: "todo",
    get label() {
      return t("待办", "To do");
    },
    icon: "○",
  },
  {
    id: "active",
    get label() {
      return t("进行中", "In progress");
    },
    icon: "◐",
  },
  {
    id: "waiting",
    get label() {
      return t("等待处理", "Waiting");
    },
    icon: "◷",
  },
  {
    id: "review",
    get label() {
      return t("待验收", "Ready for review");
    },
    icon: "◉",
  },
  {
    id: "completed",
    get label() {
      return t("已验收", "Accepted");
    },
    icon: "✓",
  },
  {
    id: "canceled",
    get label() {
      return t("已取消", "Canceled");
    },
    icon: "×",
  },
] as const;

export type TaskBoardColumn = (typeof taskColumns)[number]["id"];

/** The user-visible phase. Every surface derives its copy and action from this. */
export type TaskPhase = TaskProgress["phase"];

/** The four focus groups plus the two archived filters. */
export type TaskFocus =
  "attention" | "running" | "waiting" | "review" | "completed" | "canceled";

export type TaskTone =
  | "attention"
  | "failed"
  | "running"
  | "waiting"
  | "paused"
  | "review"
  | "done"
  | "canceled";

export type TaskActionKind = TaskProgress["action"]["kind"];

export type TaskAction = {
  kind: TaskActionKind;
  label: string;
};

export const taskFocusGroups: {
  id: TaskFocus;
  label: string;
  hint: string;
  filterLabel: string;
  ariaLabel: string;
}[] = [
  {
    id: "attention",
    get label() {
      return t("需要你决定", "Needs your decision");
    },
    get hint() {
      return t("回答、继续或处理失败", "Answer, resume, or handle failures");
    },
    get filterLabel() {
      return t("需要你", "Needs you");
    },
    get ariaLabel() {
      return t("需要你任务", "Tasks needing attention");
    },
  },
  {
    id: "review",
    get label() {
      return t("待验收", "Ready for review");
    },
    get hint() {
      return t(
        "运行成功不等于已完成",
        "Verify deliverables before marking accepted",
      );
    },
    get filterLabel() {
      return t("待验收", "Ready for review");
    },
    get ariaLabel() {
      return t("待验收任务", "Tasks ready for review");
    },
  },
  {
    id: "running",
    get label() {
      return t("推进中", "In progress");
    },
    get hint() {
      return t("按优先级排序", "Sorted by priority");
    },
    get filterLabel() {
      return t("进行中", "In progress");
    },
    get ariaLabel() {
      return t("进行中任务", "In-progress tasks");
    },
  },
  {
    id: "waiting",
    get label() {
      return t("待推进", "Up next");
    },
    get hint() {
      return t(
        "未开始、暂停或等待条件",
        "Not started, paused, or waiting on conditions",
      );
    },
    get filterLabel() {
      return t("待推进", "Up next");
    },
    get ariaLabel() {
      return t("待推进任务", "Up-next tasks");
    },
  },
  {
    id: "completed",
    get label() {
      return t("最近完成", "Recently completed");
    },
    hint: "",
    get filterLabel() {
      return t("已验收", "Accepted");
    },
    get ariaLabel() {
      return t("已验收任务", "Accepted tasks");
    },
  },
  {
    id: "canceled",
    get label() {
      return t("已取消", "Canceled");
    },
    hint: "",
    get filterLabel() {
      return t("已取消", "Canceled");
    },
    get ariaLabel() {
      return t("已取消任务", "Canceled tasks");
    },
  },
];

export const taskFocusFilters: { value: TaskFocus | ""; label: string }[] = [
  {
    value: "",
    get label() {
      return t("当前任务", "Active tasks");
    },
  },
  ...taskFocusGroups.map((group) => ({
    value: group.id,
    get label() {
      return group.filterLabel;
    },
  })),
];

const waitingLabelsZh: Record<string, string> = {
  budget: "等待预算",
  fix_limit: "等待修复额度",
  no_progress: "等待新进展",
  question: "等待你的回答",
  external: "等待外部条件",
  dependency: "等待依赖任务",
  subtasks: "等待子任务完成",
  environment: "等待环境",
  uncertain_effect: "等待副作用核实",
};

const waitingLabelsEn: Record<string, string> = {
  budget: "Waiting for budget",
  fix_limit: "Waiting for fix allowance",
  no_progress: "Waiting for progress",
  question: "Waiting for your answer",
  external: "Waiting for external condition",
  dependency: "Waiting for dependency",
  subtasks: "Waiting for subtasks",
  environment: "Waiting for environment",
  uncertain_effect: "Waiting for side-effect verification",
};

export const waitingLabels: Record<string, string> = new Proxy(
  waitingLabelsZh,
  {
    get(_target, prop: string) {
      const dict = isEnglish() ? waitingLabelsEn : waitingLabelsZh;
      return dict[prop];
    },
  },
);

const activeRuns = new Set(["queued", "running", "canceling"]);
const retryRuns = new Set(["failed", "interrupted", "canceled"]);

const failureLabelsZh: Record<string, string> = {
  network: "无法连接本机 CLI 的端点",
  authentication: "本机 CLI 认证失败",
  quota: "额度或频率受限",
  context_overflow: "上下文超出限制",
  host_input_limit: "输入超出限制",
  first_response_timeout: "模型长时间没有响应",
  stall_timeout: "执行超时",
  permissions: "当前授权不足",
  tool_unavailable: "本机 CLI 缺少所需能力",
  model_unavailable: "本机 CLI 或模型不可用",
  provider_transient: "模型服务暂时不可用",
  process: "执行进程异常结束",
  process_uncertain: "上次执行可能产生了未核实结果",
  protocol: "本机 CLI 输出异常",
  unknown: "上次执行失败",
};

const failureLabelsEn: Record<string, string> = {
  network: "Could not connect to the local CLI endpoint",
  authentication: "Local CLI authentication failed",
  quota: "Quota or rate limit reached",
  context_overflow: "Context window limit exceeded",
  host_input_limit: "Input size limit exceeded",
  first_response_timeout: "Model did not respond in time",
  stall_timeout: "Execution timed out",
  permissions: "Insufficient permissions",
  tool_unavailable: "Local CLI is missing required capabilities",
  model_unavailable: "Local CLI or model is unavailable",
  provider_transient: "Model service is temporarily unavailable",
  process: "Execution process exited unexpectedly",
  process_uncertain: "Previous run may have unverified side effects",
  protocol: "Unexpected output from local CLI",
  unknown: "Previous run failed",
};

const failureLabels: Record<string, string> = new Proxy(failureLabelsZh, {
  get(_target, prop: string) {
    const dict = isEnglish() ? failureLabelsEn : failureLabelsZh;
    return dict[prop];
  },
});

export function taskTitle(view: ProjectTaskView) {
  return view.task.title || view.revision.goal.split("\n")[0].slice(0, 100);
}

export function openQuestions(questions: Question[], taskID: string) {
  return questions.filter(
    (question) => question.task_id === taskID && question.status === "open",
  );
}

/** A bounded, deterministic summary of the accepted goal. */
export function taskGoalSummary(goal: string, max = 180) {
  const text = goal.trim().replace(/\s+/g, " ");
  if (text.length <= max) return text;
  const slice = text.slice(0, max);
  const boundary = Math.max(
    slice.lastIndexOf("。"),
    slice.lastIndexOf("；"),
    slice.lastIndexOf(". "),
    slice.lastIndexOf("; "),
    slice.lastIndexOf("，"),
    slice.lastIndexOf(", "),
  );
  const cutoff = boundary > max * 0.45 ? boundary + 1 : max;
  return `${slice.slice(0, cutoff).trim()}…`;
}

/** First-line lead summary of an accepted goal so multi-paragraph details stay collapsed. */
export function taskGoalLead(goal: string, max = 160) {
  const firstLine =
    goal
      .split(/\r?\n/)
      .map((line) => line.trim())
      .find(Boolean) ?? "";
  return taskGoalSummary(firstLine, max);
}

/** Maps a positive numeric task priority into a compact P0/P1/P2 badge descriptor. */
export function taskPriorityLabel(
  priority?: number,
): { label: string; urgent: boolean } | null {
  if (!priority || priority <= 0) return null;
  if (priority >= 3) return { label: "P0", urgent: true };
  if (priority === 2) return { label: "P1", urgent: false };
  return { label: "P2", urgent: false };
}

/** A one-line, user-facing explanation of the latest terminal run. */
export function taskFailureText(view: ProjectTaskView) {
  const kind = view.last_run_failure_kind ?? "";
  if (failureLabels[kind]) return failureLabels[kind];
  const error = view.last_run_error ?? "";
  if (/network|connection|connect|endpoint/i.test(error)) {
    return failureLabels.network;
  }
  if (/auth|unauthor|forbidden|401|403/i.test(error)) {
    return failureLabels.authentication;
  }
  if (/quota|rate limit|429/i.test(error)) {
    return failureLabels.quota;
  }
  if (/timeout|timed out/i.test(error)) {
    return failureLabels.stall_timeout;
  }
  if (view.task.waiting_reason === "uncertain_effect") {
    return failureLabels.process_uncertain;
  }
  switch (view.last_run_status) {
    case "canceled":
      return t("上次执行在完成前停止", "Previous run stopped before finishing");
    case "yielded":
      return t(
        "上次执行主动让出，尚未完成",
        "Previous run paused to wait for follow-up",
      );
    case "interrupted":
      return t("上次执行被中断", "Previous run was interrupted");
    case "failed":
      return failureLabels.unknown;
    default:
      return "";
  }
}

/** The single phase classifier shared by the list, board and detail. */
export function taskPhase(
  view: ProjectTaskView,
  questions: Question[] = [],
): TaskPhase {
  if (view.progress) return view.progress.phase;
  if (view.task.status === "completed") {
    return view.task.evaluation_status === "needs_revalidation"
      ? "needs_revalidation"
      : "completed";
  }
  if (view.task.status === "canceled") return "canceled";

  const hasQuestion =
    (view.open_questions ?? 0) > 0 ||
    openQuestions(questions, view.task.id).length > 0 ||
    view.task.waiting_reason === "question";
  if (hasQuestion) return "needs_answer";
  // A pending authorization is the same "needs you" state as a question.
  if ((view.pending_permissions ?? 0) > 0) return "needs_answer";
  if (view.task.status === "paused") return "paused";

  const reason = view.task.waiting_reason ?? "";
  if (reason === "budget" || reason === "fix_limit" || reason === "no_progress")
    return "waiting_budget";
  if (reason === "uncertain_effect") return "needs_retry";
  if (view.task.status === "waiting" && view.task.resource_wait)
    return "waiting_resource";
  if (reason) return "waiting_other";

  const runStatus = view.last_run_status ?? "";
  if (activeRuns.has(runStatus)) return "running";
  if (retryRuns.has(runStatus)) return "needs_retry";
  if (runStatus === "yielded") return "waiting_other";
  if (view.task.evaluation_status === "needs_revalidation") {
    return "needs_revalidation";
  }
  // A parent with unfinished children has not converged: its own success never
  // means the objective is ready for review.
  if ((view.active_children_count ?? 0) > 0) {
    return runStatus === "succeeded" ? "running" : "waiting_other";
  }
  if (runStatus === "succeeded") return "review";
  if (view.task.status === "active") {
    return runStatus ? "needs_retry" : "running";
  }
  if (view.task.status === "waiting") return "waiting_other";
  if (!runStatus) return "not_started";
  return "waiting_other";
}

export type TaskPhaseMeta = {
  phase: TaskPhase;
  group: TaskFocus;
  column: TaskBoardColumn;
  label: string;
  tone: TaskTone;
  current: string;
  next: string;
  action: TaskAction;
};

function truncate(text: string, max: number) {
  return text.length > max ? `${text.slice(0, max).trim()}…` : text;
}

/** The copy and primary action for every user-visible phase. */
export function taskPhaseMeta(
  view: ProjectTaskView,
  questions: Question[] = [],
): TaskPhaseMeta {
  const phase = taskPhase(view, questions);
  const p = view.progress;
  const meta = phaseCopy(phase, view, questions);
  if (!p) return meta;
  const decision = (p.decisions ?? 0) > 0;
  if (decision) {
    meta.group = "attention";
    meta.tone = "attention";
    if (p.action.prompt) meta.current = p.action.prompt;
    const more = (p.decisions ?? 0) - 1;
    if (more > 0) meta.current += t(` · 另 ${more} 项`, ` · ${more} more`);
  } else if (
    ["waiting_resource", "waiting_other", "needs_revalidation"].includes(phase)
  ) {
    meta.group = "running";
    meta.tone = "waiting";
    meta.column = "active";
  }
  if (!decision) meta.current = progressLine(p, meta.current);
  const reason = p.waiting_reason ?? "";
  if (
    phase === "review" &&
    (reason === "risk" ||
      reason.startsWith("risk_") ||
      reason === "joint_check")
  ) {
    meta.group = "attention";
    meta.tone = "attention";
    meta.current = deliveryReason(reason) || meta.current;
  }
  meta.action.kind = p.action.kind;
  return meta;
}

function phaseCopy(
  phase: TaskPhase,
  view: ProjectTaskView,
  questions: Question[],
): TaskPhaseMeta {
  const question = view.progress
    ? undefined
    : openQuestions(questions, view.task.id)[0];
  const reason =
    view.progress?.waiting_reason ?? view.task.waiting_reason ?? "";
  switch (phase) {
    case "needs_answer": {
      // An authorization request is answered by the approval card, not by a
      // question answer; the label stays honest about which one it is.
      const pending = view.progress
        ? view.progress.action.kind === "authorize"
        : (view.pending_permissions ?? 0) > 0;
      return {
        phase,
        group: "attention",
        column: "waiting",
        label: t("需要你", "Needs you"),
        tone: "attention",
        current: pending
          ? view.progress
            ? t("等待你确认操作权限", "Waiting for permission")
            : t(
                `等待你授权 ${view.pending_permissions} 个操作`,
                `Waiting for your approval on ${view.pending_permissions} action(s)`,
              )
          : question
            ? t(
                `等待你回答：${truncate(question.body, 60)}`,
                `Waiting for your answer: ${truncate(question.body, 60)}`,
              )
            : t("等待你的回答", "Waiting for your answer"),
        next: pending
          ? t("在会话中批准或拒绝", "Approve or deny in conversation")
          : t("回答后继续", "Continue after answering"),
        action: {
          kind: pending ? "open_execution" : "answer",
          label: pending
            ? t("去审批", "Review request")
            : t("回答问题", "Answer question"),
        },
      };
    }
    case "delivering": {
      const activity = view.progress?.activity;
      const status: Record<string, string> = {
        checking: t("正在核对交付条件", "Checking delivery requirements"),
        verifying: t("正在安排独立复核", "Arranging independent review"),
        publishing: t("正在推送并创建 PR", "Pushing changes and opening a PR"),
        waiting_checks: t("正在核对远端检查", "Checking remote status"),
        finishing: t(
          "已验收，正在确认交付结果",
          "Accepted, confirming delivery",
        ),
      };
      return {
        phase,
        group: "running",
        column: "active",
        label: t("交付中", "Delivering"),
        tone: "running",
        current:
          deliveryReason(reason) ||
          status[activity ?? ""] ||
          t("正在交付", "Delivery in progress"),
        next: t(
          "无需操作，完成后会通知你",
          "No action needed. You’ll be notified when it finishes.",
        ),
        action: { kind: "wait", label: t("查看进度", "View progress") },
      };
    }
    case "delivery_issue":
      return {
        phase,
        group: "attention",
        column: "waiting",
        label: t("交付待确认", "Check delivery"),
        tone: "attention",
        current:
          reason === "apply_failed"
            ? t(
                "已验收，本地应用结果待确认",
                "Accepted, local changes unconfirmed",
              )
            : t(
                "已验收，仍有 PR 未确认合并",
                "Accepted, some merges are unconfirmed",
              ),
        next:
          reason === "apply_failed"
            ? t(
                "核对本地文件，避免重复应用",
                "Check local files before reapplying",
              )
            : t(
                "核对远端状态，再决定是否继续合并",
                "Check remote status before resuming",
              ),
        action: { kind: "view", label: t("核对交付", "Check delivery") },
      };
    case "needs_retry": {
      const failed =
        view.last_run_status === "failed" || reason === "uncertain_effect";
      const interrupted = view.last_run_status === "interrupted";
      return {
        phase,
        group: "attention",
        column: "waiting",
        label: failed
          ? t("执行失败", "Failed")
          : interrupted
            ? t("执行已中断", "Interrupted")
            : t("执行已停止", "Stopped"),
        tone: failed ? "failed" : "paused",
        current:
          view.progress && view.progress.action.task_id !== view.task.id
            ? t(
                "子任务已停止，需要确认如何继续",
                "A subtask stopped and needs your input",
              )
            : taskFailureText(view) ||
              t("上次执行没有完成", "Previous run did not finish"),
        next:
          reason === "uncertain_effect"
            ? t("先核实副作用再继续", "Verify side effects before continuing")
            : interrupted
              ? t("恢复未完成的执行", "Resume unfinished run")
              : t("只补跑未完成步骤", "Re-run only unfinished steps"),
        action: {
          kind: "retry",
          label: interrupted
            ? t("恢复执行", "Resume run")
            : t("从停止处继续", "Continue from stop"),
        },
      };
    }
    case "needs_revalidation":
      return {
        phase,
        group: "review",
        column: "review",
        label: t("待复验", "Needs re-check"),
        tone: "review",
        current: t(
          "输入或依赖已变化，结果需要复核",
          "Inputs or dependencies changed; results need re-verification",
        ),
        next: t(
          "重新核对成果并记录验收",
          "Re-verify deliverables and record acceptance",
        ),
        action: {
          kind: "revalidate",
          label: t("去复验", "Re-verify"),
        },
      };
    case "running":
      return {
        phase,
        group: "running",
        column: "active",
        label: t("进行中", "In progress"),
        tone: "running",
        current: t("正在执行", "Running"),
        next: t("查看当前进展", "Check current progress"),
        action: {
          kind: "open_execution",
          label: t("查看执行过程", "View run"),
        },
      };
    case "not_started":
      return {
        phase,
        group: "waiting",
        column: "todo",
        label: t("待开始", "Not started"),
        tone: "waiting",
        current: t("尚未开始", "Not started yet"),
        next: t("创建会话并开始执行", "Open conversation and start run"),
        action: {
          kind: "start",
          label: t("开始执行", "Start run"),
        },
      };
    case "paused":
      return {
        phase,
        group: "waiting",
        column: "waiting",
        label: t("已暂停", "Paused"),
        tone: "paused",
        current: t("任务已暂停", "Task is paused"),
        next: t("恢复后继续", "Resume to continue"),
        action: {
          kind: "resume",
          label: t("恢复任务", "Resume task"),
        },
      };
    case "waiting_budget": {
      if (reason === "fix_limit") {
        return {
          phase,
          group: "waiting",
          column: "waiting",
          label: t("等待修复额度", "Waiting for fix allowance"),
          tone: "waiting",
          current: t(
            "同一问题已达自动修复轮数上限",
            "Reached automatic fix-round limit for this issue",
          ),
          next: t(
            "调高修复额度或改为不限制后继续",
            "Raise fix allowance or set unlimited to continue",
          ),
          action: {
            kind: "budget",
            label: t("调整预算", "Adjust budget"),
          },
        };
      }
      if (reason === "no_progress") {
        return {
          phase,
          group: "waiting",
          column: "waiting",
          label: t("等待新进展", "Waiting for progress"),
          tone: "waiting",
          current: t(
            "连续失败且无新进展，已自动暂停",
            "Paused after consecutive failures without progress",
          ),
          next: t(
            "调整无进展阈值或查看原因后继续",
            "Adjust no-progress threshold or inspect reason to continue",
          ),
          action: {
            kind: "budget",
            label: t("调整预算", "Adjust budget"),
          },
        };
      }
      return {
        phase,
        group: "waiting",
        column: "waiting",
        label: t("等待预算", "Waiting for budget"),
        tone: "waiting",
        current: t(
          "自动续办或协作额度已用尽",
          "Automatic continuation or collaboration budget reached",
        ),
        next: t("调整预算后继续", "Adjust budget to continue"),
        action: {
          kind: "budget",
          label: t("调整预算", "Adjust budget"),
        },
      };
    }
    case "waiting_resource": {
      const wait = view.task.resource_wait;
      const reasons: Record<string, string> = {
        quota: t("订阅暂时限流", "Rate limited"),
        quota_exhausted: t("订阅额度已用完", "Subscription quota exhausted"),
        network: t("网络连接中断", "Network interrupted"),
        authentication: t("连接认证失败", "Connection authentication failed"),
        model_unavailable: t("模型不可用", "Model unavailable"),
        capability_blocked: t("成员能力不符", "Capability unavailable"),
        connection_blocked: t("连接不可用", "Connection unavailable"),
      };
      const label =
        reasons[wait?.reason ?? reason] ??
        t("服务暂不可用", "Service unavailable");
      return {
        phase,
        group: "attention",
        column: "waiting",
        tone: "attention",
        label,
        current: t(`${label}，进度已保存`, `${label}. Progress saved.`),
        next: wait?.replacement_agent_ids?.length
          ? t(
              "等待恢复或改派未完成步骤",
              "Wait for recovery or reassign the unfinished step",
            )
          : wait?.resume_condition ||
            t("查看恢复条件", "Check when work can resume"),
        action: { kind: "wait", label: t("查看任务", "View task") },
      };
    }
    case "waiting_other": {
      if (!view.task.waiting_reason && view.last_run_status === "yielded") {
        return {
          phase,
          group: "waiting",
          column: "waiting",
          label: t("已让出", "Yielded"),
          tone: "waiting",
          current: t(
            "上次执行主动让出，尚未完成",
            "Previous run paused to wait for follow-up",
          ),
          next: t("查看执行过程", "View run"),
          action: { kind: "wait", label: t("查看任务", "View task") },
        };
      }
      return {
        phase,
        group: "waiting",
        column: "waiting",
        label: reason
          ? waitingLabels[reason] || t("等待条件", "Waiting on condition")
          : t("等待推进", "Waiting to proceed"),
        tone: "waiting",
        current:
          waitingLabels[reason] || t("等待下一步", "Waiting for next step"),
        next: reason
          ? t("满足条件后自动继续", "Continues automatically once met")
          : t(
              "查看任务说明或打开会话",
              "View task details or open conversation",
            ),
        action: { kind: "wait", label: t("查看任务", "View task") },
      };
    }
    case "verification":
      return {
        phase,
        group: "running",
        column: "active",
        label: t("待核实", "Needs verification"),
        tone: "waiting",
        current:
          deliveryReason(reason) ||
          t("交付证据尚不完整", "Delivery evidence is incomplete"),
        next:
          reason === "ci_failed"
            ? t(
                "查看失败的检查，让负责人修复后复测",
                "Check the failure and ask the owner to fix and retest",
              )
            : t("核对交付与检查记录", "Check delivery and review records"),
        action: { kind: "view", label: t("查看详情", "View details") },
      };
    case "review":
      return {
        phase,
        group: "review",
        column: "review",
        label: t("待验收", "Ready for review"),
        tone: "review",
        current: t("已交付，等待验收", "Delivered, awaiting acceptance"),
        next: t(
          "核对成果并记录验收",
          "Verify deliverables and record acceptance",
        ),
        action: { kind: "review", label: t("去验收", "Review") },
      };
    case "completed":
      return {
        phase,
        group: "completed",
        column: "completed",
        label: t("已验收", "Accepted"),
        tone: "done",
        current: t("目标已验收", "Objective accepted"),
        next: t(
          "查看成果与验收记录",
          "View deliverables and acceptance record",
        ),
        action: { kind: "view", label: t("查看成果", "View deliverables") },
      };
    case "canceled":
      return {
        phase,
        group: "canceled",
        column: "canceled",
        label: t("已取消", "Canceled"),
        tone: "canceled",
        current: t("任务已取消", "Task canceled"),
        next: t("只读，不再唤醒", "Read-only; will not resume"),
        action: { kind: "view", label: t("查看任务", "View task") },
      };
  }
}

function progressLine(p: TaskProgress, fallback: string) {
  const reviews = p.reviews ?? 0,
    approved = p.approved ?? 0;
  const check =
    reviews > 0
      ? t(
          `${reviews} 位复核人中 ${approved} 位已通过`,
          `${approved} of ${reviews} reviewers approved`,
        )
      : "";
  const activity: Record<string, string> = {
    reviewing: t("正在独立复核", "Independent review in progress"),
    researching: t("正在调研", "Research in progress"),
    repairing: t("正在修复", "Fix in progress"),
    rechecking: t("正在复测", "Retest in progress"),
    retest: t("已修改，待复测", "Updated, awaiting retest"),
  };
  if (p.phase === "running" || p.phase === "verification") {
    const stage =
      activity[p.activity ?? ""] ||
      (p.open_issues ? t("仍有问题待处理", "Issues remain open") : "");
    if (p.activity === "researching" && p.captured_sources && !check) {
      const n = p.captured_sources;
      return [
        stage,
        t(
          `本轮已获取 ${n} 份资料`,
          `${n} ${n === 1 ? "source" : "sources"} collected this run`,
        ),
      ].join(" · ");
    }
    if (stage || check) return [stage, check].filter(Boolean).join(" · ");
  }
  if (
    p.phase === "waiting_other" &&
    p.children &&
    p.waiting_reason === "subtasks"
  ) {
    const c = p.children;
    return [
      t(
        `子任务已交付 ${c.delivered}/${c.total}`,
        `Subtasks delivered ${c.delivered}/${c.total}`,
      ),
      c.canceled
        ? t(`${c.canceled} 项已取消`, `${c.canceled} canceled`)
        : fallback,
    ].join(" · ");
  }
  if (p.phase === "review" && deliveryReason(p.waiting_reason)) {
    if (
      p.outcome &&
      ["scope", "criteria", "reserved"].includes(p.waiting_reason ?? "")
    )
      return p.outcome;
    return deliveryReason(p.waiting_reason);
  }
  if (p.phase === "completed" || p.phase === "review")
    return p.outcome || check || fallback;
  return fallback;
}

export type TaskRow = { item: ProjectTaskView; meta: TaskFocusMeta };
const stableTaskOrder = new Intl.Collator(undefined, { numeric: true });
export function compareTasks(a: TaskRow, b: TaskRow) {
  const rank = (group: TaskFocus) =>
    taskFocusGroups.findIndex((g) => g.id === group);
  const group = rank(a.meta.focus) - rank(b.meta.focus);
  if (group) return group;
  const left = a.item.task,
    right = b.item.task;
  const at = a.item.progress?.action.since,
    bt = b.item.progress?.action.since;
  const historical = ["completed", "canceled"].includes(a.meta.focus);
  if (historical)
    return (
      (right.updated_at || "").localeCompare(left.updated_at || "") ||
      stableTaskOrder.compare(left.id, right.id)
    );
  const priority = (value: number) => Math.max(0, Math.min(3, value || 0));
  return (
    priority(right.priority) - priority(left.priority) ||
    Number(!at) - Number(!bt) ||
    (at || "").localeCompare(bt || "") ||
    (right.created_at || "").localeCompare(left.created_at || "") ||
    stableTaskOrder.compare(left.id, right.id)
  );
}

/** Backwards-compatible group projection used by filters and summaries. */
export function taskFocus(
  view: ProjectTaskView,
  questions: Question[] = [],
): TaskFocus {
  return taskPhaseMeta(view, questions).group;
}

export type TaskFocusMeta = {
  focus: TaskFocus;
  phase: TaskPhase;
  column: TaskBoardColumn;
  label: string;
  tone: TaskTone;
  current: string;
  next: string;
  action: TaskAction;
};

/** Backwards-compatible meta projection with the canonical phase attached. */
export function taskFocusMeta(
  view: ProjectTaskView,
  questions: Question[] = [],
): TaskFocusMeta {
  const meta = taskPhaseMeta(view, questions);
  return {
    focus: meta.group,
    phase: meta.phase,
    column: meta.column,
    label: meta.label,
    tone: meta.tone,
    current: meta.current,
    next: meta.next,
    action: meta.action,
  };
}

/** Current accepted criteria for the displayed goal revision. */
export function taskAcceptance(view: ProjectTaskView) {
  const criteria = view.revision.acceptance ?? [];
  const ids = new Set(criteria.map((criterion) => criterion.criterion_id));
  const completions = view.completions ?? [];
  const current = [...completions]
    .reverse()
    .find(
      (completion) =>
        completion.validity === "current" &&
        completion.task_revision === view.task.current_revision &&
        completion.evaluation_generation === view.task.evaluation_generation &&
        completion.input_snapshot_digest === view.revision.digest,
    );
  const passed =
    current?.results?.filter(
      (result) => ids.has(result.criterion_id) && result.result === "passed",
    ).length ?? 0;
  return { passed, total: criteria.length };
}

export function taskColumn(view: ProjectTaskView, questions: Question[] = []) {
  return taskPhaseMeta(view, questions).column;
}
