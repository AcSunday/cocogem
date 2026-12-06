import type { RefObject } from "react";
import type {
  Agent,
  Artifact,
  CompletionRecord,
  Message,
  ProjectTaskView,
  Question,
} from "../../api/client";
import {
  taskFocusMeta,
  taskGoalSummary,
  taskTitle,
} from "../../lib/tasks";
import { artifactTypeLabel, formatDateTime } from "../../lib/presentation";
import { t } from "../../lib/i18n";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import styles from "../../styles/project.module.css";
import { Avatar } from "../../components/ui/Avatar";
import { Icon } from "../../components/ui/Icon";
import {
  artifactRef,
  failureStatuses,
  fileSize,
  producerLabels,
  resultLabels,
} from "./taskDetailHelpers";

const cx = scoped(base, controls, styles);

type AcceptanceCriterionItem = NonNullable<
  ProjectTaskView["revision"]["acceptance"]
>[number];

export function TaskAcceptanceSection({
  task,
  revision,
  criteria,
  completions,
  currentCompletion,
  progress,
  acceptSegments,
  acceptFilled,
  goalOpen,
  onGoalOpenChange,
  acceptanceAvailable,
  focusPhase,
  latestRunStatus,
  candidateCount,
  criterionText,
}: {
  task: ProjectTaskView["task"];
  revision: ProjectTaskView["revision"];
  criteria: AcceptanceCriterionItem[];
  completions: CompletionRecord[];
  currentCompletion?: CompletionRecord;
  progress: { passed: number; total: number };
  acceptSegments: number;
  acceptFilled: number;
  goalOpen: boolean;
  onGoalOpenChange: (open: boolean) => void;
  acceptanceAvailable: boolean;
  focusPhase: string;
  latestRunStatus: string;
  candidateCount: number;
  criterionText: (statement: string) => string;
}) {
  return (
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
        onToggle={(event) => onGoalOpenChange(event.currentTarget.open)}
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
          {["completed", "canceled"].includes(focusPhase)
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
                : ["queued", "running", "canceling"].includes(latestRunStatus)
                  ? t(
                      "正在执行中，完成后会在这里展示可验收的交付成果。",
                      "Running now; deliverables will appear here for review once finished.",
                    )
                  : failureStatuses.has(latestRunStatus)
                    ? t(
                        "上次执行在完成前停止，暂无可以验收的交付。",
                        "The previous run stopped before finishing, so no deliverables are ready for review yet.",
                      )
                    : candidateCount === 0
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
                        (value) => value.criterion_id === result.criterion_id,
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
  );
}

export function TaskDeliverablesSection({
  sectionRef,
  threadID,
  artifacts,
  deliveredMessages,
  latestRunStatus,
  onOpenArtifact,
  onOpenThread,
}: {
  sectionRef: RefObject<HTMLElement | null>;
  threadID: string;
  artifacts: Artifact[];
  deliveredMessages: Message[];
  latestRunStatus: string;
  onOpenArtifact: (artifact: Artifact) => void;
  onOpenThread: (threadID: string) => void;
}) {
  return (
    <section
      ref={sectionRef}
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
              onClick={() => onOpenThread(threadID)}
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
  );
}

export function TaskSubtasksSection({
  taskStatus,
  children,
  completedChildren,
  childQuestions,
  member,
  memberAgent,
  onCreateChild,
  onOpenTask,
}: {
  taskStatus: string;
  children: ProjectTaskView[];
  completedChildren: number;
  childQuestions: Record<string, Question[]>;
  member: (id: string) => string;
  memberAgent: (id: string) => Agent | undefined;
  onCreateChild: () => void;
  onOpenTask?: (taskID: string) => void;
}) {
  return (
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
        {!["paused", "canceled", "completed"].includes(taskStatus) && (
          <button
            type="button"
            className={cx("small", "ghost", "task-brief-action")}
            onClick={onCreateChild}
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
            const agent = memberAgent(child.task.owner_member_id);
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
                    <span className={cx("member-inline")}>
                      <Avatar
                        name={
                          agent?.display_name ??
                          member(child.task.owner_member_id)
                        }
                        avatar={agent?.avatar}
                        executor={agent?.executor}
                        small
                      />
                      <span className={cx("member-inline-name")}>
                        {member(child.task.owner_member_id)}
                      </span>
                    </span>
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
  );
}
