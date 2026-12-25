import type { CSSProperties } from "react";
import type { ProjectTaskView, TaskBoard, TaskPRState } from "../../api/client";
import { formatDateTime, formatRelativeTime } from "../../lib/presentation";
import { t } from "../../lib/i18n";
import { taskPRBadge } from "../../lib/pr";
import {
  taskAcceptance,
  taskFocusFilters,
  taskGoalLead,
  taskPriorityLabel,
  taskTitle,
  type TaskFocus,
  type TaskFocusMeta,
} from "../../lib/tasks";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import styles from "../../styles/project.module.css";
import { Avatar } from "../../components/ui/Avatar";
import { Icon } from "../../components/ui/Icon";
import { Select } from "../../components/ui/Select";

const cx = scoped(base, controls, styles);

export const TASK_FILTERS_STORAGE_KEY = "cocogem-task-filters-v2";

export const defaultTaskFilters = {
  query: "",
  workspace: "",
  owner: "",
  status: "" as TaskFocus | "",
  view: "list" as "list" | "board",
};

export type TaskFilters = typeof defaultTaskFilters;

export function savedTaskFilters(): TaskFilters {
  try {
    const raw = JSON.parse(
      sessionStorage.getItem(TASK_FILTERS_STORAGE_KEY) || "{}",
    ) as Partial<TaskFilters>;
    return {
      query: typeof raw.query === "string" ? raw.query : "",
      workspace: typeof raw.workspace === "string" ? raw.workspace : "",
      owner: typeof raw.owner === "string" ? raw.owner : "",
      status: taskFocusFilters.some((option) => option.value === raw.status)
        ? (raw.status ?? "")
        : "",
      view: raw.view === "board" ? "board" : "list",
    };
  } catch {
    return { ...defaultTaskFilters };
  }
}

export function taskStatusPillClass(tone: string) {
  switch (tone) {
    case "failed":
      return "task-status-failed";
    case "review":
      return "task-status-review";
    case "done":
      return "task-status-done";
    case "running":
      return "task-status-running";
    case "waiting":
      return "task-status-waiting";
    case "paused":
    case "canceled":
      return "task-status-canceled";
    default:
      return "task-status-attention";
  }
}

export function FilterMenu({
  label,
  value,
  options,
  onChange,
}: {
  label: string;
  value: string;
  options: readonly { value: string; label: string }[];
  onChange: (value: string) => void;
}) {
  return (
    <div className={cx("task-filter")}>
      <Select
        aria-label={label}
        className={cx("task-filter-button", value && "task-filter-active")}
        value={value}
        onChange={onChange}
      >
        {options.map((option) => (
          <option key={option.value} value={option.value}>
            {option.label}
          </option>
        ))}
      </Select>
    </div>
  );
}

export function TaskPRPill({ pr }: { pr?: TaskPRState | null }) {
  const badge = taskPRBadge(pr);
  if (!badge) return null;
  if (badge.href) {
    return (
      <a
        href={badge.href}
        target="_blank"
        rel="noopener noreferrer"
        className={cx(
          "task-status-pill",
          "task-pr-pill",
          taskStatusPillClass(badge.tone),
        )}
        title={badge.title}
        onClick={(event) => event.stopPropagation()}
      >
        <Icon name="branch" size={12} />
        {badge.label} ↗
      </a>
    );
  }
  return (
    <span
      className={cx(
        "task-status-pill",
        "task-pr-pill",
        taskStatusPillClass(badge.tone),
      )}
      title={badge.title}
    >
      <Icon name="branch" size={12} />
      {badge.label}
    </span>
  );
}

export type TaskItemRenderProps = {
  index?: number;
  item: ProjectTaskView;
  board: TaskBoard;
  meta: TaskFocusMeta;
  subCount: number;
  subDone: number;
  busy: boolean;
  longPress: boolean;
  activeSelecting: boolean;
  selected: boolean;
  onToggleSelected: (id: string) => void;
  onOpenTask: (workspaceID: string, taskID: string) => void;
  onPrimaryAction: (item: ProjectTaskView, phase: string) => void;
  actionLabel: (item: ProjectTaskView, phase: string) => string;
};

export function TaskFocusRow({
  index = 0,
  item,
  board,
  meta,
  subCount,
  subDone,
  busy,
  longPress,
  activeSelecting,
  selected,
  onToggleSelected,
  onOpenTask,
  onPrimaryAction,
  actionLabel,
}: TaskItemRenderProps) {
  const title = taskTitle(item);
  const goalSummary = item.revision?.goal
    ? taskGoalLead(item.revision.goal, 140)
    : "";
  const showGoalSummary =
    Boolean(goalSummary) && goalSummary.trim() !== title.trim();
  const prio = taskPriorityLabel(item.task.priority);
  const progress = taskAcceptance(item);
  const segments = Math.min(progress.total, 6);
  const filled = progress.total
    ? Math.floor((progress.passed / progress.total) * segments)
    : 0;
  const blocked = meta.focus === "attention";
  const workspace =
    board.workspaces?.[item.task.workspace_id] || t("工作空间", "Project");
  const ownerProfile = board.member_profiles?.[item.task.owner_member_id];
  const ownerName =
    ownerProfile?.display_name ?? board.members?.[item.task.owner_member_id];
  const ownerKnown = !!(
    ownerProfile || board.members?.[item.task.owner_member_id]
  );

  return (
    <article
      data-task-id={item.task.id}
      style={{ "--i": Math.min(index, 10) } as CSSProperties}
      className={`${cx(
        "task-focus-row",
        blocked && "task-focus-row-attention",
        meta.tone === "failed" && "task-focus-row-failed",
        ["waiting", "review", "completed", "canceled"].includes(meta.focus) &&
          "task-focus-row-quiet",
        activeSelecting && "task-focus-row-selecting",
        activeSelecting && selected && "task-focus-row-selected",
      )} cg-stagger`}
      onClick={(event) => {
        if (activeSelecting) {
          if ((event.target as Element).closest("input, button, a")) return;
          onToggleSelected(item.task.id);
          return;
        }
        if ((event.target as Element).closest("button, a")) return;
        onOpenTask(item.task.workspace_id, item.task.id);
      }}
    >
      <span
        className={cx("task-focus-dot", `task-focus-dot-${meta.tone}`)}
        aria-hidden="true"
      />
      <div className={cx("task-focus-main")}>
        <div className={cx("task-focus-eyebrow")}>
          <span
            className={cx("task-status-pill", taskStatusPillClass(meta.tone))}
          >
            {meta.label}
          </span>
          {prio && (
            <span
              className={cx("task-priority-pill", prio.urgent && "urgent")}
            >
              {prio.label}
            </span>
          )}
          <TaskPRPill pr={item.task.pr} />
          <span className={cx("task-focus-meta-project")}>{workspace}</span>
          <span className={cx("task-focus-sep")} aria-hidden="true">
            ·
          </span>
          <span className={cx("task-rev-badge")}>
            v{item.task.current_revision || 1}
          </span>
          {subCount > 0 && (
            <>
              <span className={cx("task-focus-sep")} aria-hidden="true">
                ·
              </span>
              <span>
                {t(
                  `子任务 ${subDone}/${subCount}`,
                  `Subtasks ${subDone}/${subCount}`,
                )}
              </span>
            </>
          )}
        </div>
        <div className={cx("task-focus-titleline")}>
          {activeSelecting && (
            <input
              type="checkbox"
              className={cx("task-focus-select")}
              checked={selected}
              onChange={() => onToggleSelected(item.task.id)}
              onClick={(event) => event.stopPropagation()}
              aria-label={t(
                `选择任务：${title}`,
                `Select task: ${title}`,
              )}
            />
          )}
          <button
            type="button"
            className={cx("task-focus-title")}
            aria-keyshortcuts={longPress ? "Shift+Space" : undefined}
            data-task-title={item.task.id}
            onClick={(event) => {
              if (activeSelecting) {
                event.stopPropagation();
                onToggleSelected(item.task.id);
                return;
              }
              onOpenTask(item.task.workspace_id, item.task.id);
            }}
          >
            {title}
          </button>
        </div>
        {showGoalSummary && (
          <p className={cx("task-focus-goal")}>{goalSummary}</p>
        )}
      </div>
      <div className={cx("task-focus-progress-col")}>
        {progress.total > 0 && (
          <div
            className={cx("task-progress")}
            role="progressbar"
            aria-label={t("验收进度", "Acceptance progress")}
            aria-valuemin={0}
            aria-valuemax={progress.total}
            aria-valuenow={progress.passed}
            aria-valuetext={t(
              `${progress.passed}/${progress.total} 通过`,
              `${progress.passed}/${progress.total} passed`,
            )}
          >
            <span className={cx("task-progress-segments")} aria-hidden="true">
              {Array.from({ length: segments }, (_, idx) => (
                <span
                  key={idx}
                  className={cx(
                    "task-progress-segment",
                    idx < filled && "on",
                  )}
                />
              ))}
            </span>
            <span className={cx("task-progress-text")}>
              {progress.passed}/{progress.total}
            </span>
          </div>
        )}
      </div>
      <div className={cx("task-focus-tags")}>
        <span className={cx("task-focus-owner")}>
          {ownerKnown ? (
            <span className={cx("member-inline")}>
              <Avatar
                name={ownerProfile?.display_name ?? ownerName!}
                avatar={ownerProfile?.avatar}
                executor={ownerProfile?.executor}
                small
                transparent
              />
              <span className={cx("member-inline-name")}>{ownerName}</span>
            </span>
          ) : (
            t("任务负责人", "Task owner")
          )}
        </span>
        <time
          className={`${cx("task-focus-time")} tabular`}
          title={formatDateTime(item.task.updated_at)}
          dateTime={item.task.updated_at}
        >
          {formatRelativeTime(item.task.updated_at)}
        </time>
      </div>
      <div className={cx("task-focus-decision")}>
        {blocked && (
          <div className={cx("task-focus-blocker")}>
            <Icon name={meta.tone === "failed" ? "alert" : "hand"} size={14} />
            <span>{meta.current}</span>
          </div>
        )}
        {!activeSelecting && (
          <button
            type="button"
            className={`${cx("small", "task-focus-action", blocked && "primary")} cg-pill-btn ${blocked ? "primary" : ""}`}
            disabled={busy}
            onClick={(event) => {
              event.stopPropagation();
              onPrimaryAction(item, meta.phase);
            }}
          >
            {actionLabel(item, meta.phase)}
          </button>
        )}
      </div>
    </article>
  );
}

export function TaskBoardCard({
  index = 0,
  item,
  board,
  meta,
  busy,
  activeSelecting,
  selected,
  longPress,
  onToggleSelected,
  onOpenTask,
  onPrimaryAction,
  actionLabel,
}: Omit<TaskItemRenderProps, "subCount" | "subDone">) {
  const title = taskTitle(item);
  const ownerProfile = board.member_profiles?.[item.task.owner_member_id];
  const ownerName =
    ownerProfile?.display_name ?? board.members?.[item.task.owner_member_id];
  const ownerKnown = !!(
    ownerProfile || board.members?.[item.task.owner_member_id]
  );

  return (
    <article
      style={{ "--i": Math.min(index, 10) } as CSSProperties}
      className={`${cx(
        "task-card",
        `task-card-${meta.column}`,
        activeSelecting && selected && "task-card-selected",
      )} cg-stagger`}
      data-task-id={item.task.id}
      onClick={(event) => {
        if (
          activeSelecting &&
          !(event.target as Element).closest("input, button, a")
        )
          onToggleSelected(item.task.id);
      }}
    >
      <button
        type="button"
        className={cx("task-card-open")}
        data-task-title={item.task.id}
        aria-keyshortcuts={longPress ? "Shift+Space" : undefined}
        aria-label={
          activeSelecting
            ? title
            : t(`打开任务：${title}`, `Open task: ${title}`)
        }
        title={title}
        onClick={() =>
          activeSelecting
            ? onToggleSelected(item.task.id)
            : onOpenTask(item.task.workspace_id, item.task.id)
        }
      >
        <strong className={cx("task-card-title")}>{title}</strong>
      </button>
      <div className={cx("task-card-footer")}>
        <span
          className={cx("task-status-pill", taskStatusPillClass(meta.tone))}
        >
          {meta.label}
        </span>
        <TaskPRPill pr={item.task.pr} />
        <span
          className={cx(
            "task-card-owner",
            !ownerKnown && "task-card-owner-empty",
          )}
        >
          {ownerKnown ? (
            <span className={cx("member-inline")}>
              <Avatar
                name={ownerProfile?.display_name ?? ownerName!}
                avatar={ownerProfile?.avatar}
                executor={ownerProfile?.executor}
                small
                transparent
              />
              <span className={cx("member-inline-name")}>{ownerName}</span>
            </span>
          ) : (
            t("未分配", "Unassigned")
          )}
        </span>
        <span className={cx("task-rev-badge")}>
          v{item.task.current_revision || 1}
        </span>
        {activeSelecting ? (
          <input
            type="checkbox"
            className={cx("task-focus-select")}
            checked={selected}
            onChange={() => onToggleSelected(item.task.id)}
            aria-label={t(`选择任务：${title}`, `Select task: ${title}`)}
          />
        ) : (
          <button
            type="button"
            className={cx(
              "small",
              meta.focus === "attention" ? "primary" : undefined,
              "task-card-action",
            )}
            disabled={busy}
            onClick={(event) => {
              event.stopPropagation();
              onPrimaryAction(item, meta.phase);
            }}
          >
            {actionLabel(item, meta.phase)}
          </button>
        )}
      </div>
    </article>
  );
}
