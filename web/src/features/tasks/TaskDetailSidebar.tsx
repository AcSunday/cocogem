import type { Agent, ProjectTaskView } from "../../api/client";
import { formatRelativeTime } from "../../lib/presentation";
import { t } from "../../lib/i18n";
import { taskPRBadge } from "../../lib/pr";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import styles from "../../styles/project.module.css";
import { Avatar } from "../../components/ui/Avatar";
import { Icon } from "../../components/ui/Icon";
import { StatusBadge, type BadgeTone } from "./taskDetailHelpers";

const cx = scoped(base, controls, styles);

export type BudgetFactItem = {
  label: string;
  pct?: number;
  warn?: boolean;
};

export function TaskDetailSidebar({
  view,
  workspaceName,
  focusBadge,
  latestRunStatus,
  latestRunBadge,
  openThreadLabel,
  progress,
  budgetItems,
  member,
  memberAgent,
  onOpenThread,
  onEditBudget,
}: {
  view: ProjectTaskView;
  workspaceName?: string;
  focusBadge: { label: string; tone: BadgeTone };
  latestRunStatus: string;
  latestRunBadge: { label: string; tone: BadgeTone };
  openThreadLabel: string;
  progress: { passed: number; total: number };
  budgetItems: BudgetFactItem[];
  member: (id: string) => string;
  memberAgent: (id: string) => Agent | undefined;
  onOpenThread: (threadID: string) => void;
  onEditBudget: () => void;
}) {
  const { task } = view;
  const owner = memberAgent(task.owner_member_id);

  return (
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
            <span className={cx("member-inline")}>
              <Avatar
                name={owner?.display_name ?? member(task.owner_member_id)}
                avatar={owner?.avatar}
                executor={owner?.executor}
                small
                transparent
              />
              <span className={cx("member-inline-name")}>
                {member(task.owner_member_id)}
              </span>
            </span>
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
                  <span
                    key={item.label}
                    className={cx("task-budget-pill", item.warn && "warn")}
                  >
                    <span>{item.label}</span>
                    {item.pct !== undefined && (
                      <span
                        className={cx("task-budget-mini-track")}
                        aria-hidden="true"
                      >
                        <span
                          className={cx(
                            "task-budget-mini-fill",
                            item.warn && "warn",
                          )}
                          style={{
                            width: `${Math.min(100, Math.max(0, item.pct))}%`,
                          }}
                        />
                      </span>
                    )}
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
                onClick={onEditBudget}
              >
                {t("调整预算", "Adjust budget")}
              </button>
            </dd>
          </div>
        )}
      </dl>
    </aside>
  );
}
