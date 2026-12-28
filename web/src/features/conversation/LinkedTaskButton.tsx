import type { OpenTaskArtifact } from "../../lib/tasks";
import { useEffect, useId, useRef, useState } from "react";
import { getTask, type ProjectTaskView, type Run } from "../../api/client";
import { Icon } from "../../components/ui/Icon";
import { t, useLanguage } from "../../lib/i18n";
import { useAnchoredOverlay } from "../../lib/overlay";
import { TaskResults } from "../tasks/TaskResults";
import { taskFocusMeta, taskPriorityLabel, taskTitle } from "../../lib/tasks";
import styles from "../../styles/conversation.module.css";

export function LinkedTaskButton({
  taskID,
  threadID,
  runs,
  openQuestionCount,
  pendingPermissionCount,
  onRefreshThread,
  onAdjustBudget,
  onOpen,
  onOpenArtifact,
}: {
  taskID: string;
  threadID: string;
  runs: Run[];
  openQuestionCount: number;
  pendingPermissionCount: number;
  onRefreshThread: (id: string) => void;
  onAdjustBudget: (id: string) => void;
  onOpen: (id: string, anchor?: "issues") => void;
  onOpenArtifact?: OpenTaskArtifact;
}) {
  useLanguage();
  const [task, setTask] = useState<ProjectTaskView>();
  const [unavailable, setUnavailable] = useState(false);
  const [open, setOpen] = useState(false);
  const trigger = useRef<HTMLButtonElement>(null);
  const popup = useRef<HTMLDivElement>(null);
  const popupID = useId();
  useAnchoredOverlay(open, trigger, popup, { minWidth: 300, alignEnd: true });

  // Refresh on status changes, not on every streamed token or draft edit.
  const runStates = runs.map((run) => [run.id, run.status].join(":")).join("|");
  useEffect(() => {
    let canceled = false;
    let timer: number | undefined;
    async function load() {
      try {
        const value = await getTask(taskID);
        if (canceled) return;
        setTask(value);
        setUnavailable(false);
        if (value.task.waiting_reason === "question" && !openQuestionCount) {
          onRefreshThread(threadID);
        }
      } catch {
        if (!canceled) setUnavailable(true);
      } finally {
        if (!canceled) timer = window.setTimeout(load, 30000);
      }
    }
    void load();
    return () => {
      canceled = true;
      window.clearTimeout(timer);
    };
  }, [
    taskID,
    threadID,
    runStates,
    pendingPermissionCount,
    openQuestionCount,
    onRefreshThread,
  ]);

  const meta = task && taskFocusMeta(task);
  const adjust = meta?.phase === "waiting_budget";
  const target = task?.progress?.action.task_id || taskID;
  const priority = taskPriorityLabel(task?.task.priority)?.label;
  const openTask = (id: string, anchor?: "issues") => {
    popup.current?.hidePopover();
    if (anchor) onOpen(id, anchor);
    else onOpen(id);
  };
  const needsAnswer =
    openQuestionCount > 0 ||
    pendingPermissionCount > 0 ||
    !!task?.progress?.decisions ||
    meta?.phase === "needs_answer";
  const label = t("查看关联任务", "Linked task");
  return (
    <div className={styles.linkedTask}>
      <button
        type="button"
        onClick={() => onOpen(taskID)}
        aria-label={
          needsAnswer ? label + " · " + t("需要你", "Needs you") : label
        }
      >
        <Icon name="tasks" size={13} />
        <span>
          {priority && priority + " · "}
          {needsAnswer ? t("需要你", "Needs you") : meta?.label || label}
        </span>
      </button>
      <button
        ref={trigger}
        type="button"
        aria-label={t("展开关联任务摘要", "Toggle linked task summary")}
        aria-expanded={open}
        aria-haspopup="dialog"
        popoverTarget={popupID}
      >
        <Icon name="chevronDown" size={13} />
      </button>
      <div
        ref={popup}
        id={popupID}
        className={styles.taskSummary}
        role="dialog"
        popover="auto"
        aria-label={t("关联任务摘要", "Linked task summary")}
        onToggle={(event) => setOpen(event.newState === "open")}
      >
        {!open ? null : unavailable ? (
          <span role="alert">
            {t("关联任务状态暂不可用", "Linked task status unavailable")}
          </span>
        ) : task && meta ? (
          <>
            <strong>
              {priority && priority + " · "}
              {taskTitle(task)}
            </strong>
            <span>
              {meta.label} · {meta.current}
            </span>
            <span>
              {t("下一步", "Next")} · {meta.next}
            </span>
            <TaskResults
              item={task}
              onOpenTask={openTask}
              onOpenArtifact={
                onOpenArtifact
                  ? (artifact, state, workspaceID) => {
                      popup.current?.hidePopover();
                      onOpenArtifact(artifact, state, workspaceID);
                    }
                  : undefined
              }
            />
            <div className={styles.taskSummaryActions}>
              {adjust && (
                <button
                  type="button"
                  className="cg-pill-btn primary"
                  onClick={() => {
                    popup.current?.hidePopover();
                    onAdjustBudget(target);
                  }}
                >
                  {t("调整预算", "Adjust budget")}
                </button>
              )}
              <button
                type="button"
                className={adjust ? "cg-pill-btn" : "cg-pill-btn primary"}
                onClick={() => openTask(target)}
              >
                {meta.phase === "review" ||
                meta.phase === "needs_revalidation" ||
                meta.phase === "needs_answer"
                  ? meta.action.label
                  : t("查看详情", "View details")}
              </button>
              <button
                type="button"
                className="cg-pill-btn"
                popoverTarget={popupID}
                popoverTargetAction="hide"
              >
                {t("关闭", "Close")}
              </button>
            </div>
          </>
        ) : (
          <span role="status">{t("正在读取任务…", "Loading task…")}</span>
        )}
      </div>
    </div>
  );
}
