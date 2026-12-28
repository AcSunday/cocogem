import type { OpenTaskArtifact } from "../../lib/tasks";
import type { CSSProperties } from "react";
import type { ProjectTaskView, TaskBoard } from "../../api/client";
import { formatDateTime, formatRelativeTime } from "../../lib/presentation";
import { t } from "../../lib/i18n";
import { TaskResults } from "./TaskResults";
import {
  taskAcceptance,
  taskFocusFilters,
  taskPriorityLabel,
  taskTitle,
  type TaskFocus,
  type TaskFocusMeta,
} from "../../lib/tasks";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import taskBoard from "../../styles/task-board.module.css";
import styles from "../../styles/project.module.css";
import { Avatar } from "../../components/ui/Avatar";
import { Select } from "../../components/ui/Select";

const cx = scoped(base, controls, styles, taskBoard);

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
  onOpenTask: (workspaceID: string, taskID: string, anchor?: "issues") => void;
  onOpenArtifact?: OpenTaskArtifact;
  onPrimaryAction: (item: ProjectTaskView, meta: TaskFocusMeta) => void;
};

function TaskOwner({
  item,
  board,
  layout,
}: Pick<TaskItemRenderProps, "item" | "board"> & { layout: "row" | "card" }) {
  const ownerID = item.progress?.actor_id || item.task.owner_member_id;
  const profile = board.member_profiles?.[ownerID];
  const name =
    profile?.display_name ||
    board.members?.[ownerID] ||
    item.progress?.actor_name;
  const row = layout === "row";

  return (
    <span
      className={cx(
        row ? "task-focus-owner" : "task-card-owner",
        !name && "task-card-owner-empty",
      )}
    >
      {name ? (
        <>
          <Avatar
            name={name}
            avatar={profile?.avatar}
            executor={profile?.executor}
            size={row ? 26 : 20}
            showBadge={false}
          />
          <span className={cx("task-owner-name")}>{name}</span>
        </>
      ) : row ? (
        t("任务负责人", "Task owner")
      ) : (
        t("未分配", "Unassigned")
      )}
    </span>
  );
}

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
  onOpenArtifact,
}: TaskItemRenderProps) {
  const title = taskTitle(item);
  const prio = taskPriorityLabel(item.task.priority);
  const progress = taskAcceptance(item);
  const blocked = meta.focus === "attention";
  const workspace =
    board.workspaces?.[item.task.workspace_id] || t("工作空间", "Project");
  return (
    <article
      data-task-id={item.task.id}
      style={{ "--i": Math.min(index, 10) } as CSSProperties}
      className={`${cx(
        "task-focus-row",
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
      <div className={cx("task-focus-main")}>
        <div className={cx("task-focus-eyebrow")}>
          <span
            className={cx("task-status-pill", taskStatusPillClass(meta.tone))}
          >
            {meta.label}
          </span>
          <span className={cx("task-space-name")}>{workspace}</span>
          {subCount > 0 && (
            <>
              <span aria-hidden="true">·</span>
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
              aria-label={t(`选择任务：${title}`, `Select task: ${title}`)}
            />
          )}
          {prio && (
            <span
              className={cx("task-priority")}
              data-urgent={prio.urgent || undefined}
            >
              {prio.label}
            </span>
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
        <p className={cx("task-focus-goal")}>{meta.current}</p>
        {!activeSelecting && (
          <TaskResults
            item={item}
            onOpenTask={(id, anchor) =>
              onOpenTask(item.task.workspace_id, id, anchor)
            }
            onOpenArtifact={onOpenArtifact}
          />
        )}
        {progress.total > 0 && (
          <span
            className={cx("sr-only")}
            role="progressbar"
            aria-label={t("验收进度", "Acceptance progress")}
            aria-valuemin={0}
            aria-valuemax={progress.total}
            aria-valuenow={progress.passed}
            aria-valuetext={t(
              String(progress.passed) + "/" + progress.total + " 通过",
              String(progress.passed) + "/" + progress.total + " passed",
            )}
          />
        )}
      </div>
      <div className={cx("task-focus-tags")}>
        <TaskOwner item={item} board={board} layout="row" />
        <time
          className={`${cx("task-focus-time")} tabular`}
          title={formatDateTime(item.task.updated_at)}
          dateTime={item.task.updated_at}
        >
          {formatRelativeTime(item.task.updated_at)}
        </time>
        {!activeSelecting && (
          <button
            type="button"
            className={`${cx("small", "task-focus-action", blocked && "primary")} cg-pill-btn ${blocked ? "primary" : ""}`}
            disabled={busy}
            onClick={(event) => {
              event.stopPropagation();
              onPrimaryAction(item, meta);
            }}
          >
            {meta.action.label}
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
  onOpenArtifact,
}: Omit<TaskItemRenderProps, "subCount" | "subDone">) {
  const title = taskTitle(item);
  const priority = taskPriorityLabel(item.task.priority);
  return (
    <article
      style={{ "--i": Math.min(index, 10) } as CSSProperties}
      className={`${cx(
        "task-card",
        activeSelecting && selected && "task-card-selected",
      )} cg-stagger`}
      data-task-id={item.task.id}
      onClick={(event) => {
        if ((event.target as Element).closest("input, button, a")) return;
        if (activeSelecting) onToggleSelected(item.task.id);
        else onOpenTask(item.task.workspace_id, item.task.id);
      }}
    >
      <div className={cx("task-card-state")}>
        {priority && (
          <span
            className={cx("task-priority")}
            data-urgent={priority.urgent || undefined}
          >
            {priority.label}
          </span>
        )}
        <span
          className={cx("task-status-pill", taskStatusPillClass(meta.tone))}
        >
          {meta.label}
        </span>
        <span className={cx("task-space-name")}>
          {board.workspaces?.[item.task.workspace_id]}
        </span>
      </div>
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
      <div className={cx("task-card-summary")}>
        <p className={cx("task-focus-goal")}>{meta.current}</p>
        {!activeSelecting && (
          <TaskResults
            item={item}
            onOpenTask={(id, anchor) =>
              onOpenTask(item.task.workspace_id, id, anchor)
            }
            onOpenArtifact={onOpenArtifact}
          />
        )}
      </div>
      <div className={cx("task-card-footer")}>
        <TaskOwner item={item} board={board} layout="card" />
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
              onPrimaryAction(item, meta);
            }}
          >
            {meta.action.label}
          </button>
        )}
      </div>
    </article>
  );
}
