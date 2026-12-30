import { useDecisionClock } from "../../lib/useDecisionClock";
import type { OpenTaskArtifact } from "../../lib/tasks";
import { roleSummary } from "../../lib/roster";
import { useCallback, useEffect, useRef, useState } from "react";
import {
  updateTaskBudget,
  answerTaskQuestion,
  applyCandidate,
  candidateDiff,
  discardCandidate,
  exportCandidateBranch,
  getRun,
  getTask,
  getTaskDeliveries,
  listTaskQuestions,
  listWorkspaceTasks,
  recordTaskCompletion,
  resumeRun,
  retryRunStep,
  runTaskAction,
  startTask,
  threadCandidates,
  type Agent,
  type CandidateView,
  type Run,
} from "../../api/client";
import {
  taskAcceptance,
  taskFailureText,
  taskFocusMeta,
  taskPriorityLabel,
  taskTitle,
} from "../../lib/tasks";
import {
  errorText,
  formatDateTime,
  formatRelativeTime,
} from "../../lib/presentation";
import { t, useLanguage } from "../../lib/i18n";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import styles from "../../styles/project.module.css";
import { CandidateBar } from "../conversation/CandidateBar";
import { TaskResults } from "./TaskResults";
import { TaskIssues, TaskMilestones } from "./TaskEvidence";
import results from "../../styles/task-results.module.css";
import { TaskDeliveryReceipt } from "./TaskDeliveryReceipt";
import { TaskPRPanel } from "./TaskPRPanel";
import { Avatar, executorBadge } from "../../components/ui/Avatar";
import { ConfirmDialog } from "../../components/ui/ConfirmDialog";
import { Icon } from "../../components/ui/Icon";
import { Modal } from "../../components/ui/Modal";
import {
  TaskAcceptanceDialog,
  type AcceptanceCandidate,
} from "./TaskAcceptanceDialog";
import { TaskBudgetDialog } from "./TaskBudgetDialog";
import { TaskCreateForm } from "./TaskCreateForm";
import { BudgetSliders } from "../settings/BudgetSliders";
import { selectRetryableStep } from "../../lib/retry";
import {
  StatusBadge,
  artifactRef,
  deliveryCount,
  failureStatuses,
  messageRef,
  nextAcceptanceID,
  phaseStatus,
  runStatus,
  type AcceptanceSession,
  type Snapshot,
} from "./taskDetailHelpers";
import {
  TaskAcceptanceSection,
  TaskDeliverablesSection,
  TaskRevisionTimelineSection,
  TaskSubtasksSection,
} from "./TaskDetailSections";
import { TaskDetailSidebar } from "./TaskDetailSidebar";
import { TaskResourceWait } from "./TaskResourceWait";
import { DeliveryFeedback } from "./DeliveryFeedback";

const cx = scoped(base, controls, styles);

/** A durable task brief: the decision, the goal, the evidence and the record. */
export function TaskDetail({
  taskID,
  notificationFocus,
  origin,
  agents,
  globalAgents,
  workspaceName,
  autoApplyOnAccept = true,
  autoCommitOnAccept = true,
  onOpenThread,
  onOpenArtifact,
  onOpenTask,
  onBack,
  onAccepted,
}: {
  taskID: string;
  notificationFocus?: { anchor: string };
  origin?: { rect: DOMRect; at: number };
  agents: Agent[];
  /** Full /api/v1/agents roster; used as fallback when a member has left the workspace. */
  globalAgents?: Agent[];
  workspaceName?: string;
  autoApplyOnAccept?: boolean;
  autoCommitOnAccept?: boolean;
  onOpenThread: (threadID: string) => void;
  onOpenArtifact: OpenTaskArtifact;
  onOpenTask?: (taskID: string) => void;
  onBack?: () => void;
  onAccepted?: (label: string) => void;
}) {
  useLanguage();
  const [creatingChild, setCreatingChild] = useState(false);
  const [editingBudget, setEditingBudget] = useState(false);
  const [goalOpen, setGoalOpen] = useState(false);
  const [showQuestions, setShowQuestions] = useState(false);
  const [snapshot, setSnapshot] = useState<Snapshot>();
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState("");
  const [answers, setAnswers] = useState<Record<string, string>>({});
  const [acceptance, setAcceptance] = useState<AcceptanceSession>();
  const clock = useDecisionClock();
  // Code candidates are operational state, not part of the frozen acceptance
  // basis: applying or discarding them never rewrites the judged deliveries.
  const [codeCandidates, setCodeCandidates] = useState<CandidateView[]>([]);
  const [confirmingRetry, setConfirmingRetry] = useState(false);
  const retryKeys = useRef<Record<string, string>>({});
  const enterTitle = useCallback(
    (heading: HTMLHeadingElement | null) => {
      if (
        !heading ||
        !origin ||
        performance.now() - origin.at > 500 ||
        window.matchMedia?.("(prefers-reduced-motion: reduce)").matches
      )
        return;
      const end = heading.getBoundingClientRect();
      const dx = origin.rect.x - end.x;
      const dy = origin.rect.y - end.y;
      const easing = getComputedStyle(heading)
        .getPropertyValue("--spring-soft")
        .trim();
      const movement = heading.animate?.(
        [
          {
            transform: `translate(${dx}px, ${dy}px) scale(0.75)`,
            opacity: 0.55,
          },
          { transform: "none", opacity: 1 },
        ],
        { duration: 320, easing: easing || "ease-out" },
      );
      return () => movement?.cancel();
    },
    [origin],
  );
  const askRef = useRef<HTMLElement>(null);
  const deliverablesRef = useRef<HTMLElement>(null);

  const loadSerial = useRef(0);
  const load = useCallback(async () => {
    const ticket = ++loadSerial.current;
    try {
      const view = await getTask(taskID);
      const [deliveryPage, questionPage, taskPage] = await Promise.all([
        getTaskDeliveries(taskID),
        listTaskQuestions(taskID),
        listWorkspaceTasks(view.task.workspace_id),
      ]);
      const candidates = view.task.thread_id
        ? await threadCandidates(view.task.thread_id).catch(() => [])
        : [];
      if (ticket !== loadSerial.current) return;
      setCodeCandidates(candidates);
      const children = (taskPage.items ?? []).filter(
        (item) => item.task.parent_id === view.task.id,
      );
      setSnapshot({
        view,
        children,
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
      if (ticket === loadSerial.current) setError(errorText(failure));
    }
  }, [taskID]);

  useEffect(() => {
    setSnapshot(undefined);
    setGoalOpen(false);
    setShowQuestions(false);
    void load();
    return () => {
      loadSerial.current++;
    };
  }, [load]);

  const focused = useRef<typeof notificationFocus>(undefined);
  useEffect(() => {
    if (
      !notificationFocus ||
      focused.current === notificationFocus ||
      snapshot?.view.task.id !== taskID
    )
      return;
    const target =
      document.getElementById(notificationFocus.anchor) ??
      (notificationFocus.anchor === "task-pr" ? deliverablesRef.current : null);
    if (!target) return;
    focused.current = notificationFocus;
    target.scrollIntoView?.({ block: "start" });
    target.focus({ preventScroll: true });
  }, [notificationFocus, snapshot, taskID]);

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

  const { view, children, questions, deliveries } = snapshot;
  const { task, revision } = view;
  const completions = view.completions ?? [];
  const criteria = revision.acceptance ?? [];
  const taskRuns = [...deliveries.runs]
    .filter((run) => run.task_id === task.id)
    .sort((a, b) => a.created_at.localeCompare(b.created_at));
  const currentRuns = !view.progress
    ? taskRuns
    : taskRuns.filter(
        (run) =>
          run.task_revision === task.current_revision &&
          run.evaluation_generation === task.evaluation_generation &&
          run.id === view.last_run_id &&
          run.thread_id === task.thread_id,
      );
  const latestRun = currentRuns.at(-1);
  const latestRunStatus =
    latestRun?.status ??
    (view.progress?.phase === "not_started"
      ? ""
      : (view.last_run_status ?? ""));
  const latestRunID = latestRun?.id ?? view.last_run_id ?? "";
  const latestRunFailureKind =
    latestRun?.failure_kind ?? view.last_run_failure_kind ?? "";
  const successfulRuns = currentRuns.filter(
    (run) => run.status === "succeeded",
  );
  const previousRuns = taskRuns.filter(
    (run) => run.status === "succeeded" && !currentRuns.includes(run),
  );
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
  // An independently verified report is delivered by its author before
  // the following review run. Keep the exact accepted/reviewed artifact in view.
  if (task.status === "completed" || task.status === "ready") {
    for (const result of view.progress?.results ?? []) {
      if (
        result.task_id === task.id &&
        result.artifact_id &&
        result.version &&
        result.status === "delivered"
      )
        deliveredArtifactRefs.add(result.artifact_id + "@v" + result.version);
    }
  }
  // Defensive projection filter: the server remains authoritative, but drafts,
  // failed Runs, other Tasks and non-delivered versions never become candidates.
  const artifacts = deliveries.artifacts.filter((item) =>
    deliveredArtifactRefs.has(`${item.id}@v${item.version}`),
  );
  const deliveredMessages = deliveries.messages.filter(
    (message) =>
      deliveredMessageIDs.has(message.id) && message.status === "completed",
  );
  const olderArtifacts = deliveries.artifacts.filter(
    (item) =>
      !artifacts.includes(item) &&
      previousRuns.some((run) =>
        run.delivery?.artifact_refs?.some(
          (ref) => ref.id === item.id && ref.version === item.version,
        ),
      ),
  );
  const member = (id: string) =>
    agents.find((agent) => agent.id === id)?.display_name ||
    globalAgents?.find((agent) => agent.id === id)?.display_name ||
    id;
  const memberAgent = (id: string) =>
    agents.find((agent) => agent.id === id) ||
    globalAgents?.find((agent) => agent.id === id);
  const questionAnchor =
    notificationFocus?.anchor || window.location.hash.slice(1);
  const openQuestions = questions
    .filter(
      (question) =>
        question.status === "open" &&
        question.task_revision === task.current_revision &&
        question.task_id === task.id,
    )
    .sort(
      (a, b) =>
        Number("question-" + b.id === questionAnchor) -
          Number("question-" + a.id === questionAnchor) ||
        Number(b.id === view.progress?.action.question_id) -
          Number(a.id === view.progress?.action.question_id),
    );
  const focus = taskFocusMeta(view, openQuestions);
  const focusBadge = phaseStatus(focus.phase, focus.tone, focus.label);
  const focusNext = focus.next;
  const revisions = [
    ...(view.revisions && view.revisions.length > 0
      ? view.revisions
      : [revision]),
  ].sort((a, b) => b.revision - a.revision);
  const ownerAgent = memberAgent(task.owner_member_id);
  const ownerName = member(task.owner_member_id);
  const ownerCliBadge = executorBadge(ownerAgent?.executor);
  const prio = taskPriorityLabel(task.priority);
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
    (!view.progress || view.progress.phase === "review") &&
    focus.phase !== "completed" &&
    focus.phase !== "canceled";
  const frozenCriteria = criteria.map((criterion) => ({
    criterion_id: criterion.criterion_id,
    statement: criterion.statement,
    required: criterion.required,
  }));
  const acceptanceStale =
    !!acceptance &&
    ((!!view.progress && !acceptanceAvailable) ||
      acceptance.taskID !== task.id ||
      acceptance.revision !== task.current_revision ||
      acceptance.evaluationGeneration !== task.evaluation_generation ||
      acceptance.digest !== revision.digest ||
      acceptance.deliveryVersion !== view.delivery_version ||
      JSON.stringify(acceptance.criteria) !== JSON.stringify(frozenCriteria) ||
      acceptance.candidates.map((item) => item.ref).join("\n") !==
        candidateOptions.map((item) => item.ref).join("\n"));
  const freezeAcceptance = (): AcceptanceSession => ({
    id: nextAcceptanceID(),
    deliveryVersion: view.delivery_version,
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
    if (
      (acceptance && acceptance.candidates.length > 0) ||
      candidateOptions.length === 0
    )
      return;
    setAcceptance(freezeAcceptance());
  };
  const refreshAcceptance = () => {
    if (!acceptanceAvailable || candidateOptions.length === 0) {
      setAcceptance(undefined);
      return;
    }
    setAcceptance(freezeAcceptance());
  };
  const closeAcceptance = (id: string) =>
    setAcceptance((current) => (current?.id === id ? undefined : current));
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
      "正在执行，结果会显示在这里。",
      "In progress. Results will appear here.",
    );
  })();
  const runNote = (run: Run) => {
    if (run.status === "succeeded") {
      const count = deliveryCount(run);
      return count
        ? t(
            `交付 ${count} 条回复`,
            `Delivered ${count} repl${count === 1 ? "y" : "ies"}`,
          )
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
      () => runTaskAction(taskID, "resume", crypto.randomUUID()),
      t("任务已恢复。", "Task resumed."),
    );

  const startExecution = () =>
    void mutate(
      "start",
      async () => {
        const run = await startTask(taskID);
        onOpenThread(run.thread_id);
      },
      t("任务已开始执行。", "Task execution started."),
    );

  const openExecution = () => {
    if (task.thread_id && (taskRuns.length || view.last_run_status)) {
      onOpenThread(task.thread_id);
      return;
    }
    startExecution();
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
        await resumeRun(latestRunID);
        setNotice(t("已恢复执行。", "Execution resumed."));
      } else {
        const detail = await getRun(latestRunID);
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
        await retryRunStep(latestRunID, step.id, crypto.randomUUID());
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
    const target = view.progress?.action;
    if (target && target.task_id !== task.id && onOpenTask) {
      return {
        label: focus.action.label,
        run: () =>
          target.kind === "authorize" && target.thread_id
            ? onOpenThread(target.thread_id)
            : onOpenTask(target.task_id),
      };
    }
    switch (focus.phase) {
      case "needs_answer":
        if (
          (target
            ? target.kind === "authorize"
            : (view.pending_permissions ?? 0) > 0) &&
          task.thread_id
        ) {
          return {
            label: focus.action.label,
            run: () => onOpenThread(task.thread_id),
          };
        }
        return { label: focus.action.label, run: scrollToQuestions };
      case "delivery_issue":
        return {
          label: focus.action.label,
          run: () => {
            const target = document.getElementById("delivery-receipt");
            target?.focus();
            target?.scrollIntoView({ block: "center" });
          },
        };
      case "delivering":
        return null;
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
        return { label: focus.action.label, run: startExecution };
      case "paused":
        return { label: focus.action.label, run: resume };
      case "waiting_budget":
        return {
          label: t("调整预算并继续", "Adjust budget & continue"),
          run: () => setEditingBudget(true),
        };
      case "verification":
      case "waiting_resource":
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
    <div
      id="task-summary"
      tabIndex={-1}
      className={cx("task-workspace", "task-detail", "task-brief")}
    >
      <div className={cx("task-brief-topbar")}>
        <div className={cx("task-brief-topbar-left")}>
          {onBack && (
            <button
              type="button"
              className={`${cx("task-brief-back")} cg-pill-btn`}
              aria-label={t("返回任务列表", "Back to tasks")}
              onClick={onBack}
            >
              <Icon name="arrowLeft" size={14} />
              <span>{t("返回任务列表", "Back to tasks")}</span>
            </button>
          )}
          <span className={cx("task-brief-crumb-meta")}>
            {workspaceName ? `${workspaceName} / ` : ""}v
            {task.current_revision || 1}
          </span>
        </div>
        <StatusBadge label={focusBadge.label} tone={focusBadge.tone} />
      </div>

      <header className={`${cx("task-brief-head")} ${styles.taskHero}`}>
        <div className={cx("task-brief-hero-text")}>
          <div className={cx("task-brief-eyebrow")}>
            {prio && (
              <span
                className={cx("task-priority-pill", prio.urgent && "urgent")}
              >
                {prio.label}
              </span>
            )}
            {workspaceName && (
              <span className={cx("task-hero-ws")}>
                <span className="cg-ws-dot" aria-hidden="true" />
                {workspaceName}
              </span>
            )}
            <span className={cx("task-hero-rev-time")}>
              {t(
                `修订 v${task.current_revision || 1}`,
                `Rev v${task.current_revision || 1}`,
              )}{" "}
              · {t("更新于", "Updated")} {formatRelativeTime(task.updated_at)}
            </span>
          </div>
          <h1 ref={enterTitle}>{taskTitle(view)}</h1>
          <div className={cx("task-hero-owner")}>
            <Avatar
              name={ownerAgent?.display_name ?? ownerName}
              avatar={ownerAgent?.avatar}
              executor={ownerAgent?.executor}
              showBadge={false}
              size={30}
            />
            <span className={cx("task-hero-owner-name")}>{ownerName}</span>
            {ownerAgent?.role_description && (
              <span
                className={cx("task-hero-owner-role")}
                title={ownerAgent.role_description}
              >
                {roleSummary(ownerAgent)}
              </span>
            )}
            {ownerCliBadge && (
              <span
                className={cx("task-hero-cli-badge")}
                data-executor={ownerAgent?.executor?.toLowerCase()}
              >
                {ownerCliBadge.title}
              </span>
            )}
          </div>
          <p className={view.progress ? results.summary : cx("sr-only")}>
            <span>
              {t("当前", "Current")} <strong>{focus.current}</strong>
            </span>

            {view.progress?.limitation &&
              view.progress.outcome === focus.current &&
              (focus.phase === "review" || focus.phase === "completed") && (
                <span>
                  {t("局限", "Limitation")}{" "}
                  <strong>{view.progress.limitation}</strong>
                </span>
              )}
            <span>
              {t("下一步", "Next")} <strong>{focusNext}</strong>
            </span>
          </p>
          {view.progress && (
            <TaskResults
              item={view}
              onOpenTask={(id) =>
                id === task.id ? openDeliverables() : onOpenTask?.(id)
              }
              onOpenArtifact={onOpenArtifact}
              showIssues={false}
            />
          )}
        </div>
        {(primaryAction || secondaryOpen) && (
          <div className={cx("task-brief-actions")}>
            {primaryAction && (
              <button
                type="button"
                className="cg-pill-btn primary"
                disabled={!!busy}
                onClick={primaryAction.run}
              >
                {(focus.phase === "review" ||
                  focus.phase === "needs_revalidation") &&
                  acceptanceAvailable && <Icon name="check" size={14} />}
                <span>{primaryAction.label}</span>
              </button>
            )}
            {secondaryOpen && (
              <button
                type="button"
                className="cg-pill-btn sapphire"
                onClick={() => onOpenThread(task.thread_id)}
              >
                <span>{openThreadLabel}</span>
                <Icon name="arrowRight" size={13} />
              </button>
            )}
          </div>
        )}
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

      <div className={styles.taskDetailGrid}>
        <div className={cx("task-brief-main")}>
          {focus.phase === "waiting_resource" && task.resource_wait && (
            <TaskResourceWait
              key={JSON.stringify([
                task.resource_wait.pending_step_ref,
                task.resource_wait.replacement_agent_ids,
              ])}
              wait={task.resource_wait}
              member={member}
              busy={!!busy}
              retry={(replacement) => {
                const { run_id, pending_step_ref } = task.resource_wait!;
                const sig = `retry/${run_id}/${pending_step_ref}/${replacement ?? ""}`;
                const key = (retryKeys.current[sig] ??= crypto.randomUUID());
                void mutate(
                  sig,
                  () =>
                    retryRunStep(run_id, pending_step_ref, key, replacement),
                  replacement
                    ? t(
                        "已改派并重新开始该步骤。",
                        "Reassigned and restarted step.",
                      )
                    : t("已重新开始原步骤。", "Retried original step."),
                );
              }}
            />
          )}
          {openQuestions.length > 0 && (
            <section
              ref={askRef}
              className={cx("task-brief-ask-list")}
              aria-label={t("需要你决定", "Decision needed")}
            >
              {(showQuestions ? openQuestions : openQuestions.slice(0, 1)).map(
                (question) => {
                  const answer =
                    answers[question.id] ?? question.recommended ?? "";
                  return (
                    <article
                      {...clock.bind(question.id)}
                      id={"question-" + question.id}
                      tabIndex={-1}
                      className={cx("task-brief-ask")}
                      key={question.id}
                    >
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
                        {question.blocking_scope === "task"
                          ? t("影响整个任务", "Affects the whole task")
                          : t("仅影响当前分支", "Only affects this branch")}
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
                          placeholder={t(
                            "写下你的决定…",
                            "Write your decision…",
                          )}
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
                                answerTaskQuestion(
                                  taskID,
                                  question.id,
                                  {
                                    answer,
                                    decision_active_ms: clock.read(question.id),
                                    answer_ref: `user-answer:${crypto.randomUUID()}`,
                                  },
                                  task.current_revision,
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
                },
              )}
              {openQuestions.length > 1 && (
                <button
                  type="button"
                  aria-expanded={showQuestions}
                  className="cg-pill-btn"
                  onClick={() => setShowQuestions(!showQuestions)}
                >
                  {showQuestions
                    ? t("收起", "Show less")
                    : t(
                        `另 ${openQuestions.length - 1} 项决定`,
                        `${openQuestions.length - 1} more decisions`,
                      )}
                </button>
              )}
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
              onDiff={(item) =>
                candidateDiff(task.thread_id, item.execution.id)
              }
              onExportBranch={(item) =>
                exportCandidateBranch(task.thread_id, item.execution.id)
              }
            />
          )}

          {task.status === "completed" && currentCompletion?.auto_delivery && (
            <TaskDeliveryReceipt
              item={view}
              record={currentCompletion}
              refresh={load}
            />
          )}
          {task.status === "completed" &&
            task.evaluation_status === "current" &&
            task.root_task_id === task.id &&
            currentCompletion && (
              <DeliveryFeedback
                key={currentCompletion.id}
                record={currentCompletion}
                refresh={load}
              />
            )}
          <TaskAcceptanceSection
            task={task}
            revision={revision}
            criteria={criteria}
            completions={completions}
            currentCompletion={currentCompletion}
            progress={progress}
            goalOpen={goalOpen}
            onGoalOpenChange={setGoalOpen}
            acceptanceAvailable={acceptanceAvailable}
            focusPhase={focus.phase}
            latestRunStatus={latestRunStatus}
            candidateCount={candidateOptions.length}
            criterionText={criterionText}
          />

          {view.pr_mode && task.pr && (
            <TaskPRPanel
              taskID={task.id}
              revision={task.current_revision}
              pr={task.pr}
              locked={
                focus.phase === "delivering" ||
                focus.phase === "delivery_issue" ||
                latestRunStatus === "running" ||
                latestRunStatus === "queued" ||
                latestRunStatus === "canceling"
              }
              lockReason={
                focus.phase === "delivery_issue"
                  ? t(
                      "交付结果待确认，请先在上方核对交付记录后再操作 PR。",
                      "Delivery result needs confirmation; review the delivery receipt above before updating the PR.",
                    )
                  : focus.phase === "delivering"
                    ? t(
                        "当前任务正在自动交付中，请等待本轮完成后再操作 PR。",
                        "Delivery is currently in progress; wait for it to finish before updating the PR.",
                      )
                    : undefined
              }
              onChanged={async (msg) => {
                setError("");
                setNotice(msg);
                await load();
              }}
              onRefresh={load}
            />
          )}

          <TaskDeliverablesSection
            sectionRef={deliverablesRef}
            threadID={task.thread_id}
            artifacts={artifacts}
            deliveredMessages={deliveredMessages}
            latestRunStatus={latestRunStatus}
            onOpenArtifact={(item) => onOpenArtifact(item, "delivered")}
            onOpenThread={onOpenThread}
          />

          {olderArtifacts.length > 0 && (
            <details className={cx("task-brief-records")}>
              <summary>
                {t(
                  `历史成果 · ${olderArtifacts.length}`,
                  `Earlier results · ${olderArtifacts.length}`,
                )}
              </summary>
              {olderArtifacts.map((item) => (
                <button
                  key={artifactRef(item)}
                  type="button"
                  className={cx("task-brief-artifact")}
                  onClick={() => onOpenArtifact(item, "previous")}
                >
                  {item.title} · v{item.version}
                </button>
              ))}
            </details>
          )}
          <TaskIssues
            view={view}
            member={(id) => memberAgent(id)?.display_name}
            onOpenTask={onOpenTask}
          />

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
                  {t("查看执行过程", "View run")} <Icon name="open" size={13} />
                </button>
              )}
            </div>
            <TaskMilestones items={view.progress?.milestones} />
            {latestRunStatus ? (
              <details
                open={!view.progress?.milestones?.length || undefined}
                className={results.history}
              >
                <summary>{t("执行详情", "Run details")}</summary>
                <div className={cx("task-brief-run")}>
                  <div className={cx("task-brief-run-head")}>
                    <StatusBadge
                      label={latestRunBadge.label}
                      tone={latestRunBadge.tone}
                    />
                    <span className={cx("member-inline")}>
                      {(() => {
                        const coordId =
                          latestRun?.coordinator_id || task.owner_member_id;
                        const a = memberAgent(coordId);
                        return (
                          <>
                            <Avatar
                              name={a?.display_name ?? member(coordId)}
                              avatar={a?.avatar}
                              executor={a?.executor}
                              small
                            />
                            <span className={cx("member-inline-name")}>
                              {member(coordId)}
                            </span>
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
                  {latestRunText !== focus.current && (
                    <p className={cx("task-brief-run-text")}>{latestRunText}</p>
                  )}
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
                                <time>
                                  {formatRelativeTime(run.created_at)}
                                </time>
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
              </details>
            ) : (
              <p className={cx("section-note")}>
                {t(
                  "还没有开始执行。开始后，结果会回到这里。",
                  "Not started yet. Results will appear here once execution begins.",
                )}
              </p>
            )}
          </section>
          {revisions.length > 1 && (
            <details className={results.fold}>
              <summary>
                {t(
                  `历史目标 · ${revisions.length} 版`,
                  `Goal history · ${revisions.length} revisions`,
                )}
              </summary>
              <TaskRevisionTimelineSection
                currentRevision={task.current_revision}
                revisions={revisions}
              />
            </details>
          )}
        </div>

        <div className={cx("task-brief-rail")}>
          <TaskDetailSidebar
            view={view}
            workspaceName={workspaceName}
            focusBadge={focusBadge}
            latestRunStatus={latestRunStatus}
            latestRunBadge={latestRunBadge}
            openThreadLabel={openThreadLabel}
            progress={progress}
            member={member}
            memberAgent={memberAgent}
            onOpenThread={onOpenThread}
          />
          <TaskSubtasksSection
            taskStatus={task.status}
            children={children}
            completedChildren={completedChildren}
            member={member}
            memberAgent={memberAgent}
            onCreateChild={() => setCreatingChild(true)}
            onOpenTask={onOpenTask}
          />
          {view.budget && (
            <details
              className={results.fold}
              open={focus.phase === "waiting_budget" || undefined}
            >
              <summary>
                {t("协作预算与限制", "Collaboration budget and limits")}
              </summary>
              <BudgetSliders
                account={view.budget}
                policy={view.budget.policy}
                onEdit={() => setEditingBudget(true)}
                onSave={async (policy) => {
                  if (!view.budget) return;
                  try {
                    await updateTaskBudget(
                      task.id,
                      policy,
                      view.budget.revision,
                    );
                  } finally {
                    await load();
                  }
                }}
              />
            </details>
          )}
        </div>
      </div>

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
            latestRunStatus === "running" ||
            latestRunStatus === "queued" ||
            latestRunStatus === "canceling"
          }
          autoApplyOnAccept={autoApplyOnAccept}
          autoCommitOnAccept={autoCommitOnAccept}
          prMode={Boolean(view.pr_mode)}
          taskPR={task.pr}
          localTargets={view.progress?.results?.filter(
            (row) => row.kind === "local_git" && row.pending_acceptance,
          )}
          prTargets={view.progress?.results?.filter(
            (row) => row.kind === "pr" && row.pending_acceptance,
          )}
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
            const record = await recordTaskCompletion(acceptance.taskID, {
              decision_active_ms: submission.decision_active_ms,
              delivery_version: acceptance.deliveryVersion,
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
            });
            const delivery = record?.auto_delivery;
            if (delivery?.applied_files || delivery?.worktree_clean) {
              setCodeCandidates([]);
            }
            const incomplete =
              delivery?.pending ||
              delivery?.pr_merge_error ||
              delivery?.commit_error;
            if (!unresolved && !incomplete) onAccepted?.(taskTitle(view));
            if (unresolved) {
              setNotice(t("验收已记录。", "Review recorded."));
            } else if (incomplete) {
              setNotice(
                t(
                  "已验收，请查看交付进度。",
                  "Accepted. Check delivery progress.",
                ),
              );
            } else if (delivery?.pr_merged) {
              setNotice(t("已验收并合并。", "Accepted and merged."));
            } else if (delivery?.applied_files) {
              const count = delivery.applied_files;
              setNotice(
                delivery.commit_sha
                  ? t(
                      "已验收，已应用并提交 " + count + " 个文件。",
                      "Accepted. Applied and committed " + count + " files.",
                    )
                  : t(
                      "已验收，已应用 " + count + " 个文件。",
                      "Accepted. Applied " + count + " files.",
                    ),
              );
            } else {
              setNotice(t("已验收，任务完成。", "Accepted. Task complete."));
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
