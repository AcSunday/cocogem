import { useEffect, useState } from "react";
import { getTask, type ProjectTaskView } from "../../api/client";
import { taskFocusMeta, taskTitle } from "../../lib/tasks";
import { errorText } from "../../lib/presentation";
import { t, useLanguage } from "../../lib/i18n";
import { Icon } from "../../components/ui/Icon";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import layout from "../../styles/layout.module.css";
import conversation from "../../styles/conversation.module.css";
import panels from "../../styles/panels.module.css";

const cx = scoped(base, controls, layout, conversation, panels);

/**
 * The conversation's task capsule. It refreshes immediately whenever this
 * conversation's SSE run state changes, and keeps a slow fallback so a change
 * made in another window still lands without a manual reload.
 */
export function ConversationTask({
  taskID,
  refreshKey = "",
  hasOpenQuestions = false,
  onQuestionSync,
  onAdjustBudget,
  onOpen,
}: {
  taskID: string;
  refreshKey?: string;
  hasOpenQuestions?: boolean;
  onQuestionSync?: () => void;
  onAdjustBudget?: () => void;
  onOpen: () => void;
}) {
  useLanguage();
  const [task, setTask] = useState<ProjectTaskView>();
  const [error, setError] = useState("");
  const [popoverOpen, setPopoverOpen] = useState(false);
  useEffect(() => {
    let canceled = false;
    const load = () => {
      void getTask(taskID)
        .then((value) => {
          if (canceled) return;
          setTask(value);
          setError("");
          if (value.task.waiting_reason === "question" && !hasOpenQuestions) {
            onQuestionSync?.();
          }
        })
        .catch((failure) => {
          if (!canceled) setError(errorText(failure));
        });
    };
    load();
    const timer = window.setInterval(load, 30000);
    return () => {
      canceled = true;
      window.clearInterval(timer);
    };
  }, [taskID, refreshKey, hasOpenQuestions, onQuestionSync]);
  if (error) {
    return (
      <span className={cx("notice")} role="status">
        {t("关联任务状态暂不可用", "Linked task status temporarily unavailable")}
      </span>
    );
  }
  const meta = task ? taskFocusMeta(task) : undefined;
  return (
    <span
      style={{
        position: "relative",
        display: "inline-flex",
        alignItems: "center",
        gap: "4px",
      }}
    >
      <button className={cx("ghost small")} onClick={onOpen}>
        <Icon name="target" size={14} />
        {task && meta
          ? `${taskTitle(task)} · ${meta.label}`
          : t("关联任务", "Linked task")}{" "}
        <span>{t("查看任务 →", "View task →")}</span>
      </button>
      {task && meta && (
        <button
          type="button"
          className={cx("ghost small")}
          aria-expanded={popoverOpen}
          aria-label={t("展开关联任务摘要", "Toggle linked task summary")}
          title={t("查看关联任务摘要", "View linked task summary")}
          onClick={() => setPopoverOpen((open) => !open)}
        >
          {popoverOpen ? "▴" : "▾"}
        </button>
      )}
      {popoverOpen && task && meta && (
        <div
          role="dialog"
          aria-label={t("关联任务摘要", "Linked task summary")}
          style={{
            position: "absolute",
            top: "calc(100% + 6px)",
            right: 0,
            zIndex: 40,
            width: "280px",
            padding: "12px",
            borderRadius: "10px",
            border: "1px solid var(--border)",
            background: "var(--surface)",
            boxShadow: "0 8px 24px rgba(0, 0, 0, 0.12)",
            display: "grid",
            gap: "6px",
            fontSize: "12px",
          }}
        >
          <strong>{taskTitle(task)}</strong>
          <div>{t(`状态：${meta.label}`, `Status: ${meta.label}`)}</div>
          <div>{t(`当前：${meta.current}`, `Current: ${meta.current}`)}</div>
          <div>{t(`下一步：${meta.next}`, `Next: ${meta.next}`)}</div>
          <div
            style={{
              display: "flex",
              gap: "8px",
              marginTop: "4px",
              flexWrap: "wrap",
            }}
          >
            {meta.phase === "waiting_budget" && onAdjustBudget && (
              <button
                type="button"
                className={cx("primary small")}
                onClick={() => {
                  setPopoverOpen(false);
                  onAdjustBudget();
                }}
              >
                {t("调整预算", "Adjust budget")}
              </button>
            )}
            <button
              type="button"
              className={cx(
                meta.phase === "waiting_budget" && onAdjustBudget
                  ? "ghost small"
                  : "primary small",
              )}
              onClick={() => {
                setPopoverOpen(false);
                onOpen();
              }}
            >
              {meta.phase === "review" || meta.phase === "needs_revalidation"
                ? t("去验收", "Review")
                : t("查看详情", "View details")}
            </button>
            <button
              type="button"
              className={cx("ghost small")}
              onClick={() => setPopoverOpen(false)}
            >
              {t("关闭", "Close")}
            </button>
          </div>
        </div>
      )}
    </span>
  );
}
