import { useCallback, useEffect, useRef, useState } from "react";
import {
  api,
  applyCandidate,
  candidateDiff,
  discardCandidate,
  exportCandidateBranch,
  threadCandidates,
  type Agent,
  type Artifact,
  type CandidateView,
  type CompletionRecord,
  type Message,
  type ProjectTaskView,
  type Question,
  type Run,
  type RunView,
} from "../api/client";
import {
  taskAcceptance,
  taskFailureText,
  taskFocusMeta,
  taskGoalSummary,
  taskTitle,
} from "../lib/tasks";
import {
  artifactTypeLabel,
  errorText,
  formatDateTime,
  formatRelativeTime,
} from "../lib/presentation";
import { isEnglish, t, useLanguage } from "../lib/i18n";
import { scoped } from "../styles/classes";
import base from "../styles/base.module.css";
import controls from "../styles/controls.module.css";
import styles from "../styles/project.module.css";
import { CandidateBar } from "./CandidateBar";
import { TaskPRPanel } from "./TaskPRPanel";
import { taskPRBadge } from "../lib/pr";
import { Avatar } from "./Avatar";
import { ConfirmDialog } from "./ConfirmDialog";
import { Icon } from "./Icon";
import { Modal } from "./Modal";
import {
  TaskAcceptanceDialog,
  type AcceptanceCandidate,
  type AcceptanceCriterion,
} from "./TaskAcceptanceDialog";
import { TaskBudgetDialog } from "./TaskBudgetDialog";
import { TaskCreateForm } from "./TaskCreateForm";
import { normalizeBudgetPolicy } from "../app/useGlobalSettings";
import { selectRetryableStep } from "../lib/retry";

const cx = scoped(base, controls, styles);

/**
 * The narrow task-delivery projection. It intentionally has no sources: the
 * detail page must not load a full ThreadView just to read deliveries.
 * Contract requested from the integrator as
 * `GET /api/v1/tasks/{id}/deliveries`.
 */
type TaskDeliveryPage = {
  task_id: string;
  runs: Run[];
  artifacts: Artifact[];
  messages: Message[];
};

type Snapshot = {
  view: ProjectTaskView;
  children: ProjectTaskView[];
  childQuestions: Record<string, Question[]>;
  questions: Question[];
  deliveries: TaskDeliveryPage;
};

/**
 * The acceptance form is frozen when it opens. A background poll can change
 * the goal digest, generation, revision or the legal candidate set; stale
 * judgements must never be submitted against the new basis.
 */
type AcceptanceSession = {
  id: string;
  taskID: string;
  goal: string;
  revision: number;
  evaluationGeneration: number;
  digest: string;
  criteria: AcceptanceCriterion[];
  candidates: AcceptanceCandidate[];
};

type BadgeTone =
  | "running"
  | "success"
  | "review"
  | "pending"
  | "failed"
  | "stopped"
  | "neutral";

const runStatusesZh: Record<string, { label: string; tone: BadgeTone }> = {
  queued: { label: "排队中", tone: "pending" },
  running: { label: "执行中", tone: "running" },
  canceling: { label: "正在停止", tone: "pending" },
  succeeded: { label: "已完成", tone: "success" },
  failed: { label: "失败", tone: "failed" },
  canceled: { label: "已停止", tone: "stopped" },
  interrupted: { label: "已中断", tone: "failed" },
  uncertain: { label: "待核实", tone: "pending" },
  yielded: { label: "已让出", tone: "pending" },
};

const runStatusesEn: Record<string, { label: string; tone: BadgeTone }> = {
  queued: { label: "Queued", tone: "pending" },
  running: { label: "Running", tone: "running" },
  canceling: { label: "Stopping", tone: "pending" },
  succeeded: { label: "Completed", tone: "success" },
  failed: { label: "Failed", tone: "failed" },
  canceled: { label: "Stopped", tone: "stopped" },
  interrupted: { label: "Interrupted", tone: "failed" },
  uncertain: { label: "Needs verification", tone: "pending" },
  yielded: { label: "Yielded", tone: "pending" },
};

function runStatus(status = "") {
  const dict = isEnglish() ? runStatusesEn : runStatusesZh;
  return (
    dict[status] ?? {
      label: status || t("未知", "Unknown"),
      tone: "neutral",
    }
  );
}

function phaseStatus(phase: string, tone: string, label: string) {
  const badge: BadgeTone =
    phase === "completed"
      ? "success"
      : phase === "canceled"
        ? "stopped"
        : phase === "review" || phase === "needs_revalidation"
          ? "review"
          : phase === "running"
            ? "running"
            : phase === "needs_answer"
              ? "pending"
              : phase === "needs_retry"
                ? tone === "failed"
                  ? "failed"
                  : "stopped"
                : phase === "paused"
                  ? "stopped"
                  : phase === "not_started"
                    ? "neutral"
                    : "pending";
  return { label, tone: badge };
}

function StatusBadge({ label, tone }: { label: string; tone: BadgeTone }) {
  return (
    <span className={cx("task-badge", `task-badge-${tone}`)}>
      <span className={cx("task-badge-dot")} aria-hidden="true" />
      {label}
    </span>
  );
}

const resultLabelsZh: Record<string, string> = {
  passed: "通过",
  failed: "未通过",
  inconclusive: "无法确认",
  not_run: "未验证",
  not_applicable: "不适用",
};

const resultLabelsEn: Record<string, string> = {
  passed: "Passed",
  failed: "Failed",
  inconclusive: "Inconclusive",
  not_run: "Not verified",
  not_applicable: "Not applicable",
};

const resultLabels: Record<string, string> = new Proxy(resultLabelsZh, {
  get(_target, prop: string) {
    const dict = isEnglish() ? resultLabelsEn : resultLabelsZh;
    return dict[prop];
  },
});

const producerLabelsZh: Record<string, string> = {
  human_confirmed: "人工确认",
  host_observed: "系统自动验证",
  member_reported: "成员报告",
};

const producerLabelsEn: Record<string, string> = {
  human_confirmed: "Human verified",
  host_observed: "System verified",
  member_reported: "Member reported",
};

const producerLabels: Record<string, string> = new Proxy(producerLabelsZh, {
  get(_target, prop: string) {
    const dict = isEnglish() ? producerLabelsEn : producerLabelsZh;
    return dict[prop];
  },
});

const failureStatuses = new Set([
  "failed",
  "interrupted",
  "uncertain",
  "canceled",
  "yielded",
]);

let acceptanceSequence = 0;
const nextAcceptanceID = () => `acceptance-${++acceptanceSequence}`;

const artifactRef = (item: Artifact) => `artifact:${item.id}@v${item.version}`;
const messageRef = (item: Message) => `message:${item.id}`;

function fileSize(bytes: number) {
  if (!bytes) return "";
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${Math.round(bytes / 1024)} KB`;
  return `${(bytes / 1024 / 1024).toFixed(1)} MB`;
}

function deliveryCount(run?: Run) {
  return run?.delivery?.message_ids?.length ?? 0;
}

/** A durable task brief: the decision, the goal, the evidence and the record. */
export function TaskDetail({
  taskID,
  agents,
  globalAgents,
  workspaceName,
  autoApplyOnAccept = true,
  autoCommitOnAccept = true,
  onOpenThread,
  onOpenArtifact,
  onOpenTask,
  onBack,
}: {
  taskID: string;
  agents: Agent[];
  /** Full /api/v1/agents roster; used as fallback when a member has left the workspace. */
  globalAgents?: Agent[];
  workspaceName?: string;
  autoApplyOnAccept?: boolean;
  autoCommitOnAccept?: boolean;
  onOpenThread: (threadID: string) => void;
  onOpenArtifact: (artifact: Artifact) => void;
  onOpenTask?: (taskID: string) => void;
  onBack?: () => void;
}) {
  useLanguage();
  const [creatingChild, setCreatingChild] = useState(false);
  const [editingBudget, setEditingBudget] = useState(false);
  const [goalOpen, setGoalOpen] = useState(false);
  const [snapshot, setSnapshot] = useState<Snapshot>();
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState("");
  const [answers, setAnswers] = useState<Record<string, string>>({});
  const [acceptance, setAcceptance] = useState<AcceptanceSession>();
  // Code candidates are operational state, not part of the frozen acceptance
  // basis: applying or discarding them never rewrites the judged deliveries.
  const [codeCandidates, setCodeCandidates] = useState<CandidateView[]>([]);
  const [confirmingRetry, setConfirmingRetry] = useState(false);
  const askRef = useRef<HTMLElement>(null);
  const deliverablesRef = useRef<HTMLElement>(null);

  const load = useCallback(async () => {
    try {
      const view = await api<ProjectTaskView>(`/api/v1/tasks/${taskID}`);
      const [deliveryPage, questionPage, taskPage] = await Promise.all([
        api<TaskDeliveryPage>(`/api/v1/tasks/${taskID}/deliveries`),
        api<{ items: Question[] }>(`/api/v1/tasks/${taskID}/questions`),
        api<{ items: ProjectTaskView[] }>(
          `/api/v1/workspaces/${view.task.workspace_id}/tasks`,
        ),
      ]);
      const candidates = view.task.thread_id
        ? await threadCandidates(view.task.thread_id).catch(() => [])
        : [];
      setCodeCandidates(candidates);
      const children = (taskPage.items ?? []).filter(
        (item) => item.task.parent_id === view.task.id,
      );
      const childQuestions: Record<string, Question[]> = {};
      await Promise.all(
        children.map(async (child) => {
          try {
            const page = await api<{ items: Question[] }>(
              `/api/v1/tasks/${child.task.id}/questions`,
            );
            childQuestions[child.task.id] = page.items ?? [];
          } catch {
            childQuestions[child.task.id] = [];
          }
        }),
      );
      setSnapshot({
        view,
        children,
        childQuestions,
        questions: questionPage.items ?? [],
        deliveries: {
          task_id: deliveryPage?.task_id ?? view.task.id,
          runs: deliveryPage?.runs ?? [],
          artifacts: deliveryPage?.artifacts ?? [],
          messages: deliveryPage?.messages ?? [],
        },
      });
      setError("");
    } catch (failure) {
      setError(errorText(failure));
    }
  }, [taskID]);

  useEffect(() => {
    setSnapshot(undefined);
    setGoalOpen(false);
    void load();
  }, [load]);

  useEffect(() => {
    const timer = window.setInterval(() => {
      if (document.visibilityState === "visible") void load();
    }, 3000);
    return () => window.clearInterval(timer);
  }, [load]);

  const mutate = async (
    name: string,
    action: () => Promise<unknown>,
    success = "",
  ) => {
    if (busy) return;
    setBusy(name);
    setError("");
    setNotice("");
    try {
      await action();
      if (success) setNotice(success);
      await load();
    } catch (failure) {
      setError(errorText(failure));
    } finally {
      setBusy("");
    }
  };

  if (!snapshot)
    return (
      <div className={cx("project-home")} role={error ? "alert" : "status"}>
        <p>
          {error ||
            t(
              "正在读取任务、执行记录和验收状态…",
              "Loading task, run records, and review status…",
            )}
        </p>
        {error && (
          <button onClick={() => void load()}>
            {t("重新加载任务", "Reload task")}
          </button>
        )}
      </div>
    );

  const { view, children, childQuestions, questions, deliveries } = snapshot;
  const { task, revision } = view;
  const completions = view.completions ?? [];
  const criteria = revision.acceptance ?? [];
  const taskRuns = [...deliveries.runs]
    .filter((run) => run.task_id === task.id)
    .sort((a, b) => a.created_at.localeCompare(b.created_at));
  const latestRun = taskRuns.at(-1);
  const latestRunStatus = latestRun?.status ?? view.last_run_status ?? "";
  const latestRunID = latestRun?.id ?? view.last_run_id ?? "";
  const latestRunFailureKind =
    latestRun?.failure_kind ?? view.last_run_failure_kind ?? "";
  const successfulRuns = taskRuns.filter((run) => run.status === "succeeded");
  const deliveredMessageIDs = new Set(
    successfulRuns.flatMap((run) => run.delivery?.message_ids ?? []),
  );
  const deliveredArtifactRefs = new Set(
    successfulRuns.flatMap(
      (run) =>
        run.delivery?.artifact_refs?.map(
          (item) => `${item.id}@v${item.version}`,
        ) ?? [],
    ),
  );
  // Defensive projection filter: the server remains authoritative, but drafts,
  // failed Runs, other Tasks and non-delivered versions never become candidates.
  const artifacts = deliveries.artifacts.filter((item) =>
    deliveredArtifactRefs.has(`${item.id}@v${item.version}`),
  );
  const deliveredMessages = deliveries.messages.filter(
    (message) =>
      deliveredMessageIDs.has(message.id) && message.status === "completed",
  );
  const member = (id: string) =>
    agents.find((agent) => agent.id === id)?.display_name ||
    globalAgents?.find((agent) => agent.id === id)?.display_name ||
    id;
  const memberAgent = (id: string) =>
    agents.find((agent) => agent.id === id) ||
    globalAgents?.find((agent) => agent.id === id);
  const openQuestions = questions.filter(
    (question) => question.status === "open",
  );
  const focus = taskFocusMeta(view, openQuestions);
  const focusBadge = phaseStatus(focus.phase, focus.tone, focus.label);
  const focusNext = focus.next;
  const budgetPolicy = normalizeBudgetPolicy(view.budget?.policy);
  const capText = (n: number) => (n === 0 ? t("不限制", "Unlimited") : String(n));
  const budgetItems = [
    t(
      `续办 ${view.budget?.used_continuations ?? 0}/${capText(budgetPolicy.auto_continuations)}`,
      `Continuations ${view.budget?.used_continuations ?? 0}/${capText(budgetPolicy.auto_continuations)}`,
    ),
    t(
      `返工 ${capText(budgetPolicy.rework_rounds)}`,
      `Rework ${capText(budgetPolicy.rework_rounds)}`,
    ),
    t(
      `交接 ${capText(budgetPolicy.max_handoffs)}`,
      `Handoffs ${capText(budgetPolicy.max_handoffs)}`,
    ),
  ];
  const progress = taskAcceptance(view);
  const currentCompletion = [...completions]
    .reverse()
    .find(
      (completion) =>
        completion.validity === "current" &&
        completion.task_revision === task.current_revision &&
        completion.evaluation_generation === task.evaluation_generation &&
        completion.input_snapshot_digest === revision.digest,
    );
  const candidateOptions: AcceptanceCandidate[] = [
    ...artifacts.map((item) => ({
      ref: artifactRef(item),
      label: `${item.title} · v${item.version}`,
    })),
    ...deliveredMessages.map((item) => ({
      ref: messageRef(item),
      label: t(
        `会话交付 · ${formatDateTime(item.created_at)}`,
        `Conversation reply · ${formatDateTime(item.created_at)}`,
      ),
    })),
  ];
  const criterionText = (statement: string) =>
    statement.trim() === revision.goal.trim()
      ? t("交付满足上述任务目标", "Deliverable meets the task objective above")
      : statement;
  const acceptanceAvailable =
    criteria.length > 0 &&
    candidateOptions.length > 0 &&
    focus.phase !== "completed" &&
    focus.phase !== "canceled";
  const frozenCriteria = criteria.map((criterion) => ({
    criterion_id: criterion.criterion_id,
    statement: criterion.statement,
    required: criterion.required,
  }));
  const acceptanceStale =
    !!acceptance &&
    (acceptance.taskID !== task.id ||
      acceptance.revision !== task.current_revision ||
      acceptance.evaluationGeneration !== task.evaluation_generation ||
      acceptance.digest !== revision.digest ||
      JSON.stringify(acceptance.criteria) !== JSON.stringify(frozenCriteria) ||
      acceptance.candidates.map((item) => item.ref).join("\n") !==
        candidateOptions.map((item) => item.ref).join("\n"));
  const freezeAcceptance = (): AcceptanceSession => ({
    id: nextAcceptanceID(),
    taskID: task.id,
    goal: revision.goal,
    revision: task.current_revision,
    evaluationGeneration: task.evaluation_generation,
    digest: revision.digest,
    criteria: frozenCriteria,
    candidates: candidateOptions.map((item) => ({ ...item })),
  });
  const openAcceptance = () => {
    // Reopening behind an active dialog must never replace the frozen basis.
    if (acceptance) return;
    setAcceptance(freezeAcceptance());
  };
  const refreshAcceptance = () => setAcceptance(freezeAcceptance());
  const closeAcceptance = (id: string) =>
    setAcceptance((current) => (current?.id === id ? undefined : current));
  const acceptSegments = Math.min(Math.max(progress.total, 4), 6);
  const acceptFilled = progress.total
    ? Math.round((progress.passed / progress.total) * acceptSegments)
    : 0;
  const canRetry = ["failed", "canceled", "interrupted"].includes(
    latestRunStatus,
  );
  const requiresRetryConfirmation =
    task.waiting_reason === "uncertain_effect" ||
    latestRunFailureKind === "process_uncertain";
  const completedChildren = children.filter(
    (child) =>
      child.task.status === "completed" &&
      child.task.evaluation_status !== "needs_revalidation",
  ).length;
  const latestRunBadge = runStatus(latestRunStatus);
  const latestRunText = (() => {
    if (!latestRunStatus) return "";
    if (latestRunStatus === "succeeded") {
      const count = deliveryCount(latestRun);
      return count
        ? t(
            `执行已完成，交付 ${count} 条回复。`,
            `Run completed with ${count} delivered repl${count === 1 ? "y" : "ies"}.`,
          )
        : t("执行已完成。", "Run completed.");
    }
    if (failureStatuses.has(latestRunStatus))
      return (
        taskFailureText(view) ||
        t("上次执行没有完成。", "Previous run did not finish.")
      );
    return t(
      "正在执行，完成后会进入待验收。",
      "Running now; moves to review once finished.",
    );
  })();
  const runNote = (run: Run) => {
    if (run.status === "succeeded") {
      const count = deliveryCount(run);
      return count
        ? t(`交付 ${count} 条回复`, `Delivered ${count} repl${count === 1 ? "y" : "ies"}`)
        : t("执行完成", "Completed");
    }
    if (run.status === "canceled") return t("已停止", "Stopped");
    if (run.status === "interrupted") return t("已中断", "Interrupted");
    if (run.status === "failed") return t("执行失败", "Failed");
    return "";
  };

  const resume = () =>
    void mutate(
      "resume",
      () =>
        api(`/api/v1/tasks/${taskID}/actions`, "POST", {
          action: "resume",
          request_id: crypto.randomUUID(),
        }),
      t("任务已恢复。", "Task resumed."),
    );

  const openExecution = () => {
    if (task.thread_id && (taskRuns.length || view.last_run_status)) {
      onOpenThread(task.thread_id);
      return;
    }
    void mutate(
      "start",
      async () => {
        const run = await api<Run>(`/api/v1/tasks/${taskID}/start`, "POST", {});
        onOpenThread(run.thread_id);
      },
      t("任务已开始执行。", "Task execution started."),
    );
  };

  const continueExecution = async () => {
    if (busy) return;
    if (!latestRunID) {
      openExecution();
      return;
    }
    if (!canRetry) {
      openExecution();
      return;
    }
    setBusy("continue");
    setError("");
    setNotice("");
    try {
      if (latestRunStatus === "interrupted") {
        await api(`/api/v1/runs/${latestRunID}/resume`, "POST", {});
        setNotice(t("已恢复执行。", "Execution resumed."));
      } else {
        const detail = await api<RunView>(`/api/v1/runs/${latestRunID}`);
        const run =
          detail.run ?? ({ id: latestRunID, status: latestRunStatus } as Run);
        const step = selectRetryableStep(run, detail.steps ?? [], taskRuns);
        if (!step) {
          throw new Error(
            t(
              "未找到可重试的步骤，请打开会话查看详情。",
              "No retryable step was found; open the conversation to inspect.",
            ),
          );
        }
        await api(
          `/api/v1/runs/${latestRunID}/retry`,
          "POST",
          { step_id: step.id },
          { "Idempotency-Key": crypto.randomUUID() },
        );
        setNotice(
          t(
            "已继续执行；只会补跑未完成的步骤。",
            "Continued execution; only unfinished steps will be re-run.",
          ),
        );
      }
      await load();
    } catch (failure) {
      setError(errorText(failure));
    } finally {
      setBusy("");
    }
  };

  const openDeliverables = () => {
    deliverablesRef.current?.scrollIntoView({
      behavior: "smooth",
      block: "start",
    });
  };

  const scrollToQuestions = () => {
    askRef.current?.scrollIntoView({
      behavior: "smooth",
      block: "start",
    });
  };

  const primaryAction = (() => {
    switch (focus.phase) {
      case "needs_answer":
        if ((view.pending_permissions ?? 0) > 0 && task.thread_id) {
          return { label: focus.action.label, run: () => onOpenThread(task.thread_id) };
        }
        return { label: focus.action.label, run: scrollToQuestions };
      case "needs_retry":
        return {
          label: focus.action.label,
          run: () =>
            requiresRetryConfirmation
              ? setConfirmingRetry(true)
              : void continueExecution(),
        };
      case "needs_revalidation":
      case "review":
        return acceptanceAvailable
          ? { label: focus.action.label, run: openAcceptance }
          : task.thread_id
            ? {
                label: t("打开会话", "Open conversation"),
                run: () => onOpenThread(task.thread_id),
              }
            : null;
      case "running":
        return { label: focus.action.label, run: openExecution };
      case "not_started":
        return { label: focus.action.label, run: openExecution };
      case "paused":
        return { label: focus.action.label, run: resume };
      case "waiting_budget":
        return {
          label: t("调整预算并继续", "Adjust budget & continue"),
          run: () => setEditingBudget(true),
        };
      case "waiting_other":
        return task.thread_id
          ? {
              label: t("打开会话", "Open conversation"),
              run: () => onOpenThread(task.thread_id),
            }
          : null;
      case "completed":
      case "canceled":
        return artifacts.length || deliveredMessages.length
          ? { label: focus.action.label, run: openDeliverables }
          : null;
    }
  })();

  const openThreadLabel = t("打开会话", "Open conversation");
  const secondaryOpen =
    !!task.thread_id &&
    focus.phase !== "running" &&
    focus.phase !== "waiting_other" &&
    primaryAction?.label !== openThreadLabel;

  return (
    <div className={cx("task-workspace", "task-detail", "task-brief")}>
      {onBack && (
        <button
          className={cx("ghost", "small", "task-brief-back")}
          onClick={onBack}
        >
          <Icon name="reply" size={14} />{" "}
          {t("返回任务清单", "Back to tasks")}
        </button>
      )}

      <header className={cx("task-brief-head")}>
        <div className={cx("task-brief-eyebrow")}>
          <StatusBadge label={focusBadge.label} tone={focusBadge.tone} />
          {workspaceName && (
            <>
              <span>{workspaceName}</span>
              <span aria-hidden="true">·</span>
            </>
          )}
          <span>{formatRelativeTime(task.updated_at)}</span>
        </div>
        <h1>{taskTitle(view)}</h1>
        <p className={cx("task-brief-sub")}>
          <span>
            {t("当前：", "Current: ")}
            {focus.current}
          </span>
          <span className={cx("task-brief-sep")} aria-hidden="true">
            ·
          </span>
          <span>
            {t("下一步：", "Next: ")}
            {focusNext}
          </span>
        </p>
        <div className={cx("task-brief-actions")}>
          {primaryAction && (
            <button
              className={cx("primary", "task-brief-action")}
              disabled={!!busy}
              onClick={primaryAction.run}
            >
              {primaryAction.label}
            </button>
          )}
          {secondaryOpen && (
            <button
              type="button"
              className={cx(
                "small",
                "task-brief-action",
                "task-brief-secondary",
              )}
              onClick={() => onOpenThread(task.thread_id)}
            >
              <Icon name="open" size={14} /> {openThreadLabel}
            </button>
          )}
        </div>
      </header>

      {notice && (
        <p className={cx("task-focus-notice")} role="status">
          {notice}
        </p>
      )}

      {error && (
        <p className={cx("error")} role="alert">
          {error}
        </p>
      )}

      <div className={cx("task-brief-grid")}>
        <div className={cx("task-brief-main")}>
          {openQuestions.length > 0 && (
            <section
              ref={askRef}
              className={cx("task-brief-ask-list")}
              aria-label={t("需要你决定", "Decision needed")}
            >
              {openQuestions.map((question) => {
                const answer =
                  answers[question.id] ?? question.recommended ?? "";
                return (
                  <article className={cx("task-brief-ask")} key={question.id}>
                    <div className={cx("task-brief-ask-label")}>
                      <span
                        className={cx(
                          "task-focus-dot",
                          "task-focus-dot-attention",
                        )}
                        aria-hidden="true"
                      />
                      {t("需要你决定", "Decision needed")}
                    </div>
                    <h2>{question.body}</h2>
                    <p className={cx("task-brief-ask-note")}>
                      {question.blocking_scope
                        ? t(
                            `影响：${question.blocking_scope}`,
                            `Affects: ${question.blocking_scope}`,
                          )
                        : t("影响任务继续", "Required to continue task")}{" "}
                      ·{" "}
                      {t(
                        "提交后将在当前步骤完成后生效",
                        "Takes effect after the current step finishes",
                      )}
                    </p>
                    {!!question.options?.length && (
                      <div
                        className={cx("task-brief-options")}
                        role="group"
                        aria-label={t("可选回答", "Suggested answers")}
                      >
                        {question.options.map((option) => (
                          <button
                            key={option}
                            type="button"
                            className={cx(
                              "task-brief-option",
                              answer === option && "selected",
                            )}
                            aria-pressed={answer === option}
                            onClick={() =>
                              setAnswers((current) => ({
                                ...current,
                                [question.id]: option,
                              }))
                            }
                          >
                            {option}
                            {option === question.recommended
                              ? t("（建议）", " (recommended)")
                              : ""}
                          </button>
                        ))}
                      </div>
                    )}
                    <label className={cx("task-brief-answer")}>
                      {t("回答", "Your answer")}
                      <textarea
                        value={answer}
                        onChange={(event) =>
                          setAnswers((current) => ({
                            ...current,
                            [question.id]: event.target.value,
                          }))
                        }
                        placeholder={t("写下你的决定…", "Write your decision…")}
                      />
                    </label>
                    <div className={cx("task-brief-ask-actions")}>
                      <button
                        className={cx("primary", "task-brief-action")}
                        disabled={!!busy || !answer.trim()}
                        onClick={() =>
                          void mutate(
                            `answer-${question.id}`,
                            () =>
                              api(
                                `/api/v1/tasks/${taskID}/questions/${question.id}/answers`,
                                "POST",
                                {
                                  answer,
                                  answer_ref: `user-answer:${crypto.randomUUID()}`,
                                },
                                { "If-Match": String(task.current_revision) },
                              ),
                            t(
                              "回答已提交，任务将随后继续推进。",
                              "Answer submitted; the task will continue shortly.",
                            ),
                          )
                        }
                      >
                        {t("提交回答", "Submit answer")}
                      </button>
                      <span className={cx("task-brief-ask-hint")}>
                        {t(
                          "提交后将在当前步骤完成后生效",
                          "Takes effect after the current step finishes",
                        )}
                      </span>
                    </div>
                  </article>
                );
              })}
            </section>
          )}

          {!view.pr_mode && codeCandidates.length > 0 && task.thread_id && (
            <CandidateBar
              items={codeCandidates}
              locked={
                latestRunStatus === "running" ||
                latestRunStatus === "queued" ||
                latestRunStatus === "canceling"
              }
              onApply={async (item) => {
                await applyCandidate(task.thread_id, item.execution.id);
                setCodeCandidates((current) =>
                  current.filter(
                    (entry) => entry.execution.id !== item.execution.id,
                  ),
                );
                await load();
              }}
              onDiscard={async (item) => {
                await discardCandidate(task.thread_id, item.execution.id);
                setCodeCandidates((current) =>
                  current.filter(
                    (entry) => entry.execution.id !== item.execution.id,
                  ),
                );
                await load();
              }}
              onDiff={(item) => candidateDiff(task.thread_id, item.execution.id)}
              onExportBranch={(item) =>
                exportCandidateBranch(task.thread_id, item.execution.id)
              }
            />
          )}

          {view.pr_mode && task.pr && (
            <TaskPRPanel
              taskID={task.id}
              revision={task.current_revision}
              pr={task.pr}
              locked={
                latestRunStatus === "running" ||
                latestRunStatus === "queued" ||
                latestRunStatus === "canceling"
              }
              onChanged={async (msg) => {
                setError("");
                setNotice(msg);
                await load();
              }}
              onRefresh={load}
            />
          )}

          <section
            className={cx("task-brief-section")}
            aria-label={t("最近进展", "Recent progress")}
          >
            <div className={cx("task-brief-section-head")}>
              <h2>{t("最近进展", "Recent progress")}</h2>
              {task.thread_id && (
                <button
                  type="button"
                  className={cx(
                    "small",
                    "task-brief-action",
                    "task-brief-secondary",
                  )}
                  onClick={() => onOpenThread(task.thread_id)}
                >
                  {t("查看执行过程", "View run")}{" "}
                  <Icon name="open" size={13} />
                </button>
              )}
            </div>
            {latestRunStatus ? (
              <div className={cx("task-brief-run")}>
                <div className={cx("task-brief-run-head")}>
                  <StatusBadge
                    label={latestRunBadge.label}
                    tone={latestRunBadge.tone}
                  />
                  <span className={cx("member-inline")}>
                    {(() => {
                      const coordId = latestRun?.coordinator_id || task.owner_member_id;
                      const a = memberAgent(coordId);
                      return (
                        <>
                          <Avatar
                            name={a?.display_name ?? member(coordId)}
                            avatar={a?.avatar}
                            executor={a?.executor}
                            small
                          />
                          <span className={cx("member-inline-name")}>{member(coordId)}</span>
                        </>
                      );
                    })()}
                  </span>
                  <span>
                    {formatRelativeTime(
                      latestRun?.created_at ?? view.last_run_started_at,
                    )}
                  </span>
                </div>
                <p className={cx("task-brief-run-text")}>{latestRunText}</p>
                {latestRun?.error && (
                  <details className={cx("task-advanced")}>
                    <summary>{t("技术详情", "Technical details")}</summary>
                    <p className={cx("section-note")}>{latestRun.error}</p>
                  </details>
                )}
                {taskRuns.length > 1 && (
                  <details className={cx("task-advanced")}>
                    <summary>
                      {t(
                        `${taskRuns.length} 次执行记录`,
                        `${taskRuns.length} run records`,
                      )}
                    </summary>
                    <ol className={cx("task-brief-activity")}>
                      {[...taskRuns]
                        .reverse()
                        .slice(0, 5)
                        .map((run) => {
                          const badge = runStatus(run.status);
                          return (
                            <li key={run.id}>
                              <time>{formatRelativeTime(run.created_at)}</time>
                              <div>
                                <StatusBadge
                                  label={badge.label}
                                  tone={badge.tone}
                                />{" "}
                                {runNote(run)}
                              </div>
                            </li>
                          );
                        })}
                    </ol>
                  </details>
                )}
              </div>
            ) : (
              <p className={cx("section-note")}>
                {t(
                  "还没有开始执行。开始后，结果会回到这里。",
                  "Not started yet. Results will appear here once execution begins.",
                )}
              </p>
            )}
          </section>

          <section
            className={cx("task-brief-section")}
            aria-label={t("目标与验收", "Goal & acceptance")}
          >
            <div className={cx("task-brief-section-head")}>
              <h2>{t("目标与验收", "Goal & acceptance")}</h2>
              <span className={cx("task-brief-section-meta")}>
                {progress.total
                  ? t(
                      `${progress.passed}/${progress.total} 通过`,
                      `${progress.passed}/${progress.total} passed`,
                    )
                  : t("未设置验收项", "No acceptance criteria")}
              </span>
            </div>
            {progress.total > 0 && (
              <div className={cx("task-accept-bar")} aria-hidden="true">
                {Array.from({ length: acceptSegments }, (_, index) => (
                  <span
                    key={index}
                    className={cx(index < acceptFilled ? "on" : "")}
                  />
                ))}
              </div>
            )}
            {!goalOpen && (
              <p className={cx("task-brief-goal")}>
                {taskGoalSummary(revision.goal)}
              </p>
            )}
            <details
              className={cx("task-brief-requirements")}
              open={goalOpen}
              onToggle={(event) => setGoalOpen(event.currentTarget.open)}
            >
              <summary>
                {goalOpen
                  ? t("收起完整要求", "Hide full requirements")
                  : t("展开完整要求", "Show full requirements")}
                <Icon name="chevron" size={14} />
              </summary>
              <p className={cx("task-brief-goal-full")}>{revision.goal}</p>
            </details>
            {criteria.length > 0 && (
              <ul className={cx("task-criteria-summary")}>
                {criteria.map((criterion) => {
                  const saved = currentCompletion?.results?.find(
                    (result) => result.criterion_id === criterion.criterion_id,
                  );
                  return (
                    <li key={criterion.criterion_id}>
                      <span>{criterionText(criterion.statement)}</span>
                      <span
                        className={cx(
                          "task-criterion-result",
                          saved?.result === "passed" && "passed",
                        )}
                      >
                        {saved
                          ? resultLabels[saved.result] || saved.result
                          : t("待验收", "Pending review")}
                      </span>
                    </li>
                  );
                })}
              </ul>
            )}
            {!acceptanceAvailable && (
              <p className={cx("section-note")}>
                {["completed", "canceled"].includes(focus.phase)
                  ? t(
                      "当前任务已结束；验收记录保留在下方。",
                      "This task has concluded; review records are preserved below.",
                    )
                  : criteria.length === 0
                    ? t(
                        "这个任务没有设置验收项；交付成果仍可在下方查看。",
                        "No acceptance criteria were configured for this task; deliverables can still be viewed below.",
                      )
                    : !latestRunStatus
                      ? t(
                          "开始执行后，交付成果会出现在这里，之后可以验收。",
                          "Deliverables will appear here for review once execution completes.",
                        )
                      : ["queued", "running", "canceling"].includes(
                            latestRunStatus,
                          )
                        ? t(
                            "正在执行中，完成后会在这里展示可验收的交付成果。",
                            "Running now; deliverables will appear here for review once finished.",
                          )
                        : failureStatuses.has(latestRunStatus)
                        ? t(
                            "上次执行在完成前停止，暂无可以验收的交付。",
                            "The previous run stopped before finishing, so no deliverables are ready for review yet.",
                          )
                        : candidateOptions.length === 0
                          ? t(
                              "没有本任务成功交付的确切成果或回复；请打开会话查看或继续执行，不能凭空验收。",
                              "No delivered artifacts or replies were found for this task yet; open the conversation to inspect or continue execution before reviewing.",
                            )
                          : t(
                              "执行已完成，但没有可展示的确切交付；请打开会话查看最终回复。",
                              "Execution finished without a standalone deliverable; open the conversation to view the final reply.",
                            )}
              </p>
            )}
            {!!completions.length && (
              <details className={cx("task-brief-records")}>
                <summary>
                  {t(
                    `${completions.length} 条验收记录`,
                    `${completions.length} review record(s)`,
                  )}
                </summary>
                <div className={cx("record-list")}>
                  {[...completions].reverse().map((item) => (
                    <article className={cx("project-record")} key={item.id}>
                      <strong>
                        {item.validity === "current" &&
                        item.task_revision === task.current_revision
                          ? t("当前版本验收记录", "Current revision review")
                          : t(
                              `历史验收 · 目标 v${item.task_revision}`,
                              `Historical review · Goal v${item.task_revision}`,
                            )}
                      </strong>
                      <span>
                        {producerLabels[item.evidence_producer] ||
                          item.evidence_producer}{" "}
                        ·{" "}
                        {(item.results ?? [])
                          .map((result) => {
                            const criterion = criteria.find(
                              (value) =>
                                value.criterion_id === result.criterion_id,
                            );
                            return `${
                              criterion
                                ? criterionText(criterion.statement)
                                : t("验收项", "Criterion")
                            }${t("：", ": ")}${
                              resultLabels[result.result] || result.result
                            }`;
                          })
                          .join(" · ")}{" "}
                        · {formatDateTime(item.created_at)}
                      </span>
                    </article>
                  ))}
                </div>
              </details>
            )}
          </section>

          <section
            ref={deliverablesRef}
            className={cx("task-brief-section")}
            aria-label={t("成果", "Deliverables")}
          >
            <div className={cx("task-brief-section-head")}>
              <h2>{t("成果", "Deliverables")}</h2>
              <span className={cx("task-brief-section-meta")}>
                {artifacts.length
                  ? t(`${artifacts.length} 份`, `${artifacts.length} item(s)`)
                  : deliveredMessages.length
                    ? t(
                        `${deliveredMessages.length} 条交付`,
                        `${deliveredMessages.length} repl${deliveredMessages.length === 1 ? "y" : "ies"}`,
                      )
                    : ""}
              </span>
            </div>
            {artifacts.length ? (
              <div className={cx("task-brief-artifacts")}>
                {artifacts.map((item) => (
                  <div
                    className={cx("task-brief-artifact-wrap")}
                    key={artifactRef(item)}
                  >
                    <button
                      type="button"
                      className={cx("task-brief-artifact")}
                      onClick={() => onOpenArtifact(item)}
                    >
                      <span className={cx("task-brief-artifact-icon")}>
                        {item.type === "report" ? "▤" : "▥"}
                      </span>
                      <span>
                        <strong>
                          {item.title} · v{item.version}
                        </strong>
                        <small>
                          {artifactTypeLabel(item.type) || item.type} ·{" "}
                          {formatDateTime(item.created_at)}
                        </small>
                      </span>
                      <span aria-hidden="true">→</span>
                    </button>
                    {!!item.files?.length && (
                      <ul className={cx("task-brief-files")}>
                        {item.files.map((file) => (
                          <li key={file.source_id}>
                            <span>{file.name}</span>
                            <span>{fileSize(file.size)}</span>
                          </li>
                        ))}
                      </ul>
                    )}
                  </div>
                ))}
              </div>
            ) : deliveredMessages.length ? (
              <div className={cx("task-brief-deliveries")}>
                {deliveredMessages.map((message) => (
                  <button
                    type="button"
                    className={cx("task-brief-artifact")}
                    key={message.id}
                    onClick={() => onOpenThread(task.thread_id)}
                  >
                    <span className={cx("task-brief-artifact-icon")}>▤</span>
                    <span>
                      <strong>
                        {t(
                          `${message.agent_name || "成员"} 的交付`,
                          `Delivery from ${message.agent_name || "member"}`,
                        )}
                      </strong>
                      <small>
                        {taskGoalSummary(message.content, 120)}
                        {" · "}
                        {formatDateTime(message.created_at)}
                      </small>
                    </span>
                    <span aria-hidden="true">→</span>
                  </button>
                ))}
              </div>
            ) : (
              <p className={cx("section-note")}>
                {!latestRunStatus
                  ? t(
                      "开始执行后，交付成果会出现在这里。",
                      "Deliverables will appear here once execution begins.",
                    )
                  : ["queued", "running", "canceling"].includes(latestRunStatus)
                    ? t(
                        "正在执行中，完成后会在这里展示交付成果。",
                        "Running now; deliverables will appear here once finished.",
                      )
                    : failureStatuses.has(latestRunStatus)
                    ? t(
                        "上次执行在完成前停止，暂无交付。",
                        "The previous run stopped before finishing; no deliverables yet.",
                      )
                    : t(
                        "执行已完成，但没有可展示的文件成果；请打开会话查看最终回复。",
                        "Execution finished without file deliverables; open the conversation to view the final reply.",
                      )}
              </p>
            )}
          </section>

          <section
            className={cx("task-brief-section")}
            aria-label={t("子任务", "Subtasks")}
          >
            <div className={cx("task-brief-section-head")}>
              <h2>
                {t(
                  `子任务 · ${completedChildren}/${children.length} 完成`,
                  `Subtasks · ${completedChildren}/${children.length} completed`,
                )}
              </h2>
              {!["paused", "canceled", "completed"].includes(task.status) && (
                <button
                  type="button"
                  className={cx("small", "ghost", "task-brief-action")}
                  onClick={() => setCreatingChild(true)}
                >
                  {t("＋ 拆分子任务", "＋ Add subtask")}
                </button>
              )}
            </div>
            {children.length ? (
              <div className={cx("task-brief-subtasks")}>
                {children.map((child) => {
                  const childMeta = taskFocusMeta(
                    child,
                    childQuestions[child.task.id] ?? [],
                  );
                  return (
                    <button
                      type="button"
                      className={cx("task-brief-subtask")}
                      key={child.task.id}
                      onClick={() => onOpenTask?.(child.task.id)}
                    >
                      <span
                        className={cx(
                          "task-focus-dot",
                          `task-focus-dot-${childMeta.tone}`,
                        )}
                        aria-hidden="true"
                      />
                      <span>
                        <strong>{taskTitle(child)}</strong>
                        <small>
                          {childMeta.label} ·{" "}
                          {(() => {
                            const a = memberAgent(child.task.owner_member_id);
                            return (
                              <span className={cx("member-inline")}>
                                <Avatar
                                  name={a?.display_name ?? member(child.task.owner_member_id)}
                                  avatar={a?.avatar}
                                  executor={a?.executor}
                                  small
                                />
                                <span className={cx("member-inline-name")}>{member(child.task.owner_member_id)}</span>
                              </span>
                            );
                          })()}
                        </small>
                      </span>
                      <span aria-hidden="true">→</span>
                    </button>
                  );
                })}
              </div>
            ) : (
              <p className={cx("section-note")}>
                {t(
                  "可以把独立工作拆给不同成员，进度与成果回到这里。",
                  "Break independent work into subtasks for different members; progress and deliverables roll up here.",
                )}
              </p>
            )}
          </section>
        </div>

        <aside
          className={cx("task-brief-facts")}
          aria-label={t("任务属性", "Task properties")}
        >
          <h2>{t("任务属性", "Task properties")}</h2>
          <dl>
            <div>
              <dt>{t("状态", "Status")}</dt>
              <dd>
                <StatusBadge label={focusBadge.label} tone={focusBadge.tone} />
              </dd>
            </div>
            <div>
              <dt>{t("负责人", "Owner")}</dt>
              <dd>
                {(() => {
                  const a = memberAgent(task.owner_member_id);
                  return (
                    <span className={cx("member-inline")}>
                      <Avatar
                        name={a?.display_name ?? member(task.owner_member_id)}
                        avatar={a?.avatar}
                        executor={a?.executor}
                        small
                      />
                      <span className={cx("member-inline-name")}>{member(task.owner_member_id)}</span>
                    </span>
                  );
                })()}
              </dd>
            </div>
            {workspaceName && (
              <div>
                <dt>{t("项目", "Project")}</dt>
                <dd>{workspaceName}</dd>
              </div>
            )}
            <div>
              <dt>{t("更新时间", "Updated")}</dt>
              <dd>{formatRelativeTime(task.updated_at)}</dd>
            </div>
            <div>
              <dt>{t("上次执行", "Last run")}</dt>
              <dd>
                {latestRunStatus ? (
                  <StatusBadge
                    label={latestRunBadge.label}
                    tone={latestRunBadge.tone}
                  />
                ) : (
                  t("尚未开始", "Not started")
                )}
              </dd>
            </div>
            <div>
              <dt>{t("关联会话", "Conversation")}</dt>
              <dd>
                {task.thread_id ? (
                  <button
                    type="button"
                    className={cx(
                      "small",
                      "task-brief-action",
                      "task-brief-secondary",
                    )}
                    onClick={() => onOpenThread(task.thread_id)}
                  >
                    {openThreadLabel} <Icon name="open" size={13} />
                  </button>
                ) : (
                  t("开始执行时创建", "Created when execution starts")
                )}
              </dd>
            </div>
            <div>
              <dt>{t("验收", "Review")}</dt>
              <dd>
                {progress.total
                  ? t(
                      `${progress.passed}/${progress.total} 通过`,
                      `${progress.passed}/${progress.total} passed`,
                    )
                  : t("未设置", "Not configured")}
              </dd>
            </div>
            {task.pr && (
              <div>
                <dt>PR</dt>
                <dd className={cx("task-pr-fact")}>
                  {(() => {
                    const badge = taskPRBadge(task.pr);
                    if (!badge) return task.pr.status;
                    return badge.href ? (
                      <a
                        href={badge.href}
                        target="_blank"
                        rel="noopener noreferrer"
                        className={cx("task-pr-link")}
                      >
                        {badge.label} ↗
                      </a>
                    ) : (
                      <span>{badge.label}</span>
                    );
                  })()}
                  {task.pr.branch_name && (
                    <code className={cx("task-pr-fact-branch")}>
                      {task.pr.branch_name}
                    </code>
                  )}
                </dd>
              </div>
            )}
            {view.budget && (
              <div>
                <dt>{t("预算", "Budget")}</dt>
                <dd className={cx("task-budget-fact")}>
                  <div className={cx("task-budget-pills")}>
                    {budgetItems.map((item) => (
                      <span key={item} className={cx("task-budget-pill")}>
                        {item}
                      </span>
                    ))}
                  </div>
                  <button
                    type="button"
                    className={cx(
                      "small",
                      "task-brief-action",
                      "task-brief-secondary",
                    )}
                    onClick={() => setEditingBudget(true)}
                  >
                    {t("调整预算", "Adjust budget")}
                  </button>
                </dd>
              </div>
            )}
          </dl>
        </aside>
      </div>

      {(primaryAction || secondaryOpen) && (
        <div className={cx("task-brief-mobile-bar")}>
          {secondaryOpen && (
            <button
              className={cx(
                "small",
                "task-brief-action",
                "task-brief-secondary",
              )}
              onClick={() => onOpenThread(task.thread_id)}
            >
              {openThreadLabel}
            </button>
          )}
          {primaryAction && (
            <button
              className={cx("primary", "task-brief-action")}
              disabled={!!busy}
              onClick={primaryAction.run}
            >
              {primaryAction.label}
            </button>
          )}
        </div>
      )}

      {creatingChild && (
        <Modal
          title={t("拆分子任务", "Add Subtask")}
          close={() => setCreatingChild(false)}
        >
          <TaskCreateForm
            workspaceID={task.workspace_id}
            workspaces={{
              [task.workspace_id]:
                workspaceName || t("当前工作空间", "Current project"),
            }}
            parentID={task.id}
            onCancel={() => setCreatingChild(false)}
            onCreated={(child, run) => {
              setCreatingChild(false);
              if (run) onOpenThread(run.thread_id);
              else onOpenTask?.(child.task.id);
              void load();
            }}
          />
        </Modal>
      )}

      {acceptance && acceptance.candidates.length > 0 && (
        <TaskAcceptanceDialog
          key={acceptance.id}
          goal={acceptance.goal}
          criteria={acceptance.criteria}
          candidates={acceptance.candidates}
          codeCandidates={view.pr_mode ? [] : codeCandidates}
          candidateLocked={
            latestRunStatus === "running" || latestRunStatus === "queued"
          }
          autoApplyOnAccept={autoApplyOnAccept}
          autoCommitOnAccept={autoCommitOnAccept}
          prMode={Boolean(view.pr_mode)}
          taskPR={task.pr}
          effectivePRPolicy={view.effective_pr_policy}
          onApplyCandidate={async (item) => {
            if (!task.thread_id) return;
            await applyCandidate(task.thread_id, item.execution.id);
            setCodeCandidates((current) =>
              current.filter(
                (entry) => entry.execution.id !== item.execution.id,
              ),
            );
            await load();
          }}
          onDiscardCandidate={async (item) => {
            if (!task.thread_id) return;
            await discardCandidate(task.thread_id, item.execution.id);
            setCodeCandidates((current) =>
              current.filter(
                (entry) => entry.execution.id !== item.execution.id,
              ),
            );
            await load();
          }}
          onDiffCandidate={(item) =>
            task.thread_id
              ? candidateDiff(task.thread_id, item.execution.id)
              : Promise.resolve("")
          }
          onExportCandidateBranch={(item) =>
            task.thread_id
              ? exportCandidateBranch(task.thread_id, item.execution.id)
              : Promise.resolve("")
          }
          expired={acceptanceStale}
          refresh={refreshAcceptance}
          close={() => closeAcceptance(acceptance.id)}
          submit={async (submission) => {
            if (acceptanceStale) {
              throw new Error(
                t(
                  "验收依据已更新，请重新核对后再提交。",
                  "The review basis was updated; please reload and review again before submitting.",
                ),
              );
            }
            const required = new Set(
              acceptance.criteria
                .filter((criterion) => criterion.required)
                .map((criterion) => criterion.criterion_id),
            );
            const unresolved = submission.results.some(
              (item) =>
                required.has(item.criterion_id) && item.result !== "passed",
            );
            const record = await api<CompletionRecord>(
              `/api/v1/tasks/${acceptance.taskID}/completions`,
              "POST",
              {
                evaluation_generation: acceptance.evaluationGeneration,
                input_snapshot_digest: acceptance.digest,
                candidate_refs: submission.candidate_refs,
                results: submission.results,
                judge_member_id: "user",
                evidence_producer: "human_confirmed",
                ...(submission.accept_action
                  ? { accept_action: submission.accept_action }
                  : {}),
                unresolved: unresolved
                  ? [
                      t(
                        "仍有必需验收未通过或未核实",
                        "Required acceptance criteria remain unverified or failed",
                      ),
                    ]
                  : [],
              },
            );
            const delivery = record?.auto_delivery;
            if (delivery?.applied_files || delivery?.worktree_clean) {
              setCodeCandidates([]);
            }
            if (unresolved) {
              setNotice(t("验收已记录。", "Review recorded."));
            } else if (delivery?.pr_merge_error) {
              setNotice(
                t(
                  `验收已记录，任务已完成；但 PR 合并失败，已保留本地分支与工作区：${delivery.pr_merge_error}`,
                  `Review recorded and task accepted; PR merge failed (local branch & worktree preserved): ${delivery.pr_merge_error}`,
                ),
              );
            } else if (delivery?.pr_merged) {
              const num = delivery.pr_number ? ` #${delivery.pr_number}` : "";
              setNotice(
                t(
                  `验收已记录，任务已完成；PR${num} 已合并${delivery.branch_deleted ? "并安全清理本地临时分支与工作区" : ""}。`,
                  `Review recorded and task accepted; PR${num} merged${delivery.branch_deleted ? " and local temporary branch/worktree cleaned up" : ""}.`,
                ),
              );
            } else if (
              delivery?.action === "mark_complete_only" &&
              delivery.worktree_clean
            ) {
              setNotice(
                t(
                  "验收已记录，任务已完成；已安全清理干净的本地工作区（保留本地分支与远端 PR）。",
                  "Review recorded and task accepted; clean local worktree removed (local branch & remote PR preserved).",
                ),
              );
            } else if (delivery?.applied_files && delivery.commit_error) {
              setNotice(
                t(
                  `验收已记录，任务已完成；已自动应用 ${delivery.applied_files} 个文件，但 Git 自动提交失败：${delivery.commit_error}`,
                  `Review recorded and task accepted; auto-applied ${delivery.applied_files} file(s), but Git auto-commit failed: ${delivery.commit_error}`,
                ),
              );
            } else if (delivery?.applied_files && delivery.commit_sha) {
              setNotice(
                t(
                  `验收已记录，任务已完成；已自动应用 ${delivery.applied_files} 个文件并提交到 Git（${delivery.commit_sha}）。`,
                  `Review recorded and task accepted; auto-applied ${delivery.applied_files} file(s) and committed to Git (${delivery.commit_sha}).`,
                ),
              );
            } else if (delivery?.applied_files) {
              setNotice(
                t(
                  `验收已记录，任务已完成；已自动应用 ${delivery.applied_files} 个文件到项目目录。`,
                  `Review recorded and task accepted; auto-applied ${delivery.applied_files} file(s) to the project directory.`,
                ),
              );
            } else {
              setNotice(
                t(
                  "验收已记录，任务已完成。",
                  "Review recorded; task marked as accepted.",
                ),
              );
            }
            await load();
          }}
        />
      )}

      {editingBudget && view.budget && (
        <TaskBudgetDialog
          taskID={task.id}
          initialBudget={view.budget}
          waitingReason={task.waiting_reason}
          close={() => setEditingBudget(false)}
          onSaved={async () => {
            setNotice(
              t(
                "任务预算已更新并实时生效。",
                "Task budget updated with immediate effect.",
              ),
            );
            await load();
          }}
        />
      )}

      {confirmingRetry && (
        <ConfirmDialog
          title={t("确认继续执行", "Confirm Continuing Execution")}
          action={t("继续执行", "Continue run")}
          close={() => setConfirmingRetry(false)}
          confirm={async () => {
            setConfirmingRetry(false);
            await continueExecution();
          }}
        >
          <p>
            {t(
              "上次执行可能产生了未核实的写入或命令结果。请先确认这些结果可以安全继续，再重试。",
              "The previous run may have produced unverified file writes or command side effects. Please confirm it is safe to proceed before continuing.",
            )}
          </p>
        </ConfirmDialog>
      )}
    </div>
  );
}
