import type {
  ProjectTaskView,
  Question,
  TaskBoard,
  TaskPRState,
} from "../../api/client";
import { formatDateTime, formatRelativeTime } from "../../lib/presentation";
import { t } from "../../lib/i18n";
import { taskPRBadge } from "../../lib/pr";
import {
  taskAcceptance,
  taskFocusFilters,
  taskFocusMeta,
  taskTitle,
  type TaskFocus,
} from "../../lib/tasks";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import styles from "../../styles/project.module.css";
import { Avatar } from "../../components/ui/Avatar";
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
      {badge.label}
    </span>
  );
}

export type TaskItemRenderProps = {
  item: ProjectTaskView;
  board: TaskBoard;
  questions: Question[];
  subCount: number;
  subDone: number;
  busy: boolean;
  selecting: boolean;
  activeSelecting: boolean;
  selected: boolean;
  onToggleSelected: (id: string) => void;
  onOpenTask: (workspaceID: string, taskID: string) => void;
  onPrimaryAction: (item: ProjectTaskView, phase: string) => void;
  actionLabel: (item: ProjectTaskView, phase: string) => string;
};

export function TaskFocusRow({
  item,
  board,
  questions,
  subCount,
  subDone,
  busy,
  selecting,
  activeSelecting,
  selected,
  onToggleSelected,
  onOpenTask,
  onPrimaryAction,
  actionLabel,
}: TaskItemRenderProps) {
  const meta = taskFocusMeta(item, questions);
  const progress = taskAcceptance(item);
  const segments = Math.min(Math.max(progress.total, 4), 6);
  const filled = progress.total
    ? Math.round((progress.passed / progress.total) * segments)
    : 0;
  const dotTone =
    meta.focus === "review"
      ? "done"
      : meta.tone === "failed"
        ? "failed"
        : meta.tone;
  const workspace =
    board.workspaces?.[item.task.workspace_id] || t("工作空间", "Project");
  const ownerProfile = board.member_profiles?.[item.task.owner_member_id];
  const ownerName =
    ownerProfile?.display_name ?? board.members?.[item.task.owner_member_id];
  const ownerKnown = !!(ownerProfile || board.members?.[item.task.owner_member_id]);

  return (
    <article
      className={cx(
        "task-focus-row",
        meta.focus === "attention" && "task-focus-row-attention",
        meta.tone === "failed" && "task-focus-row-failed",
        ["waiting", "review", "completed", "canceled"].includes(meta.focus) &&
          "task-focus-row-quiet",
        activeSelecting && "task-focus-row-selecting",
        activeSelecting && selected && "task-focus-row-selected",
      )}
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
        className={cx("task-focus-dot", `task-focus-dot-${dotTone}`)}
        aria-hidden="true"
      />
      <div className={cx("task-focus-main")}>
        <div className={cx("task-focus-titleline")}>
          {activeSelecting && (
            <input
              type="checkbox"
              className={cx("task-focus-select")}
              checked={selected}
              onChange={() => onToggleSelected(item.task.id)}
              onClick={(event) => event.stopPropagation()}
              aria-label={t(
                `选择任务：${taskTitle(item)}`,
                `Select task: ${taskTitle(item)}`,
              )}
            />
          )}
          <button
            type="button"
            className={cx("task-focus-title")}
            onClick={(event) => {
              if (activeSelecting) {
                event.stopPropagation();
                onToggleSelected(item.task.id);
                return;
              }
              onOpenTask(item.task.workspace_id, item.task.id);
            }}
          >
            {taskTitle(item)}
          </button>
          <span
            className={cx("task-focus-time")}
            title={formatDateTime(item.task.updated_at)}
          >
            {formatRelativeTime(item.task.updated_at)}
          </span>
        </div>
        <div className={cx("task-focus-meta")}>
          <span>{workspace}</span>
          <span aria-hidden="true">·</span>
          <span>
            {ownerKnown ? (
              <span className={cx("member-inline")}>
                <Avatar
                  name={ownerProfile?.display_name ?? ownerName!}
                  avatar={ownerProfile?.avatar}
                  executor={ownerProfile?.executor}
                  small
                />
                <span className={cx("member-inline-name")}>
                  {t(`负责人 ${ownerName}`, `Owner ${ownerName}`)}
                </span>
              </span>
            ) : (
              t("任务负责人", "Task owner")
            )}
          </span>
          {subCount > 0 && (
            <>
              <span aria-hidden="true">·</span>
              <span>
                {t(`子任务 ${subDone}/${subCount}`, `Subtasks ${subDone}/${subCount}`)}
              </span>
            </>
          )}
        </div>
        {/* Normal rows stay a compact two-line layout. Only an attention or
            failed row prints its real blocking reason, on one line. */}
        {(meta.focus === "attention" || meta.tone === "failed") && (
          <div className={cx("task-focus-blocker")}>{meta.current}</div>
        )}
      </div>
      <div className={cx("task-focus-side")}>
        <div className={cx("task-focus-side-top")}>
          {progress.total > 0 && (
            <div className={cx("task-progress")}>
              <span className={cx("task-progress-segments")}>
                {Array.from({ length: segments }, (_, index) => (
                  <span
                    key={index}
                    className={cx(
                      "task-progress-segment",
                      index < filled && "on",
                    )}
                  />
                ))}
              </span>
              <span className={cx("task-progress-text")}>
                {progress.passed}/{progress.total}
              </span>
            </div>
          )}
          <TaskPRPill pr={item.task.pr} />
          {[
            "review",
            "needs_revalidation",
            "needs_retry",
            "paused",
            "completed",
            "canceled",
          ].includes(meta.phase) && (
            <span
              className={cx("task-status-pill", taskStatusPillClass(meta.tone))}
            >
              {meta.label}
            </span>
          )}
        </div>
        {!selecting && (
          <div className={cx("task-focus-actions")}>
            <button
              type="button"
              className={cx(
                "small",
                ["attention", "review", "waiting"].includes(meta.focus) &&
                  meta.phase !== "waiting_other"
                  ? "primary"
                  : "ghost",
              )}
              disabled={busy}
              onClick={(event) => {
                event.stopPropagation();
                onPrimaryAction(item, meta.phase);
              }}
            >
              {actionLabel(item, meta.phase)}
            </button>
            {meta.phase === "paused" && (
              <button
                type="button"
                className={cx("small", "ghost")}
                disabled={busy}
                onClick={(event) => {
                  event.stopPropagation();
                  onOpenTask(item.task.workspace_id, item.task.id);
                }}
              >
                {t("打开", "Open")}
              </button>
            )}
          </div>
        )}
      </div>
    </article>
  );
}

export function TaskBoardCard({
  item,
  board,
  questions,
  busy,
  onOpenTask,
  onPrimaryAction,
  actionLabel,
}: Pick<
  TaskItemRenderProps,
  | "item"
  | "board"
  | "questions"
  | "busy"
  | "onOpenTask"
  | "onPrimaryAction"
  | "actionLabel"
>) {
  const meta = taskFocusMeta(item, questions);
  const title = taskTitle(item);
  const ownerProfile = board.member_profiles?.[item.task.owner_member_id];
  const ownerName =
    ownerProfile?.display_name ?? board.members?.[item.task.owner_member_id];
  const ownerKnown = !!(ownerProfile || board.members?.[item.task.owner_member_id]);

  return (
    <article className={cx("task-card", `task-card-${meta.column}`)}>
      <button
        type="button"
        className={cx("task-card-open")}
        aria-label={t(`打开任务：${title}`, `Open task: ${title}`)}
        title={title}
        onClick={() => onOpenTask(item.task.workspace_id, item.task.id)}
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
              />
              <span className={cx("member-inline-name")}>{ownerName}</span>
            </span>
          ) : (
            t("未分配", "Unassigned")
          )}
        </span>
        <button
          type="button"
          className={cx(
            "small",
            ["attention", "review", "waiting"].includes(meta.focus) &&
              meta.phase !== "waiting_other"
              ? "primary"
              : "ghost",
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
      </div>
    </article>
  );
}
