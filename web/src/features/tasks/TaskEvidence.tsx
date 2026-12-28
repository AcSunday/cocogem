import { useEffect, useRef, useState } from "react";
import type {
  ProjectTaskView,
  TaskIssue,
  TaskProgress,
} from "../../api/client";
import { t } from "../../lib/i18n";
import { formatRelativeTime } from "../../lib/presentation";
import { scoped } from "../../styles/classes";
import project from "../../styles/project.module.css";
import styles from "../../styles/task-results.module.css";

const cx = scoped(project);

export function TaskIssues({
  view,
  member,
  onOpenTask,
}: {
  view: ProjectTaskView;
  member: (id: string) => string | undefined;
  onOpenTask?: (id: string) => void;
}) {
  const issues = view.progress?.issues ?? [];
  const section = useRef<HTMLElement>(null);
  const hasIssues = issues.length > 0;
  useEffect(() => {
    if (window.location.hash !== "#issues" || !hasIssues) return;
    section.current?.focus({ preventScroll: true });
    section.current?.scrollIntoView?.({ block: "start" });
  }, [view.task.id, hasIssues]);
  if (!hasIssues) return null;
  const open = issues.filter(
    (item) => item.status === "open" || item.status === "retest",
  );
  const history = issues.filter(
    (item) => item.status === "resolved" || item.status === "previous",
  );
  const issueRow = (issue: TaskIssue) => {
    const owner = issue.owner_id && member(issue.owner_id);
    const status = {
      open: owner
        ? t(`${owner} 负责处理`, `Assigned to ${owner}`)
        : t("待处理", "Open"),
      retest: t("已修改，待复测", "Updated, pending retest"),
      resolved: t("已解决", "Resolved"),
      previous: t(
        `旧版 v${issue.revision}`,
        `Previous revision v${issue.revision}`,
      ),
    }[issue.status];
    return (
      <details key={issue.id} className={styles.issueRow}>
        <summary>
          <span>{issue.summary}</span>
          <small>{status}</small>
        </summary>
        {issue.evidence?.map((proof, index) => (
          <div key={index}>
            <strong>
              {proof.reviewer_name ||
                member(proof.reviewer_id) ||
                t("复核人", "Reviewer")}
            </strong>
            {proof.resolved && <> · {t("已复测通过", "Retest passed")}</>}
            <p>{proof.evidence}</p>
            <code>{proof.location}</code>
          </div>
        ))}
        {issue.task_id !== view.task.id && onOpenTask && (
          <button
            type="button"
            className="cg-pill-btn"
            onClick={() => onOpenTask(issue.task_id)}
          >
            {t("打开相关子任务", "Open related subtask")}
          </button>
        )}
      </details>
    );
  };
  return (
    <section
      id="issues"
      ref={section}
      tabIndex={-1}
      className={cx("task-brief-section")}
      aria-label={t("复核问题", "Review issues")}
    >
      {open.length > 0 && (
        <>
          <div className={cx("task-brief-section-head")}>
            <h2>
              {t(`未解决问题 · ${open.length}`, `Open issues · ${open.length}`)}
            </h2>
          </div>
          {open.map(issueRow)}
        </>
      )}
      {history.length > 0 && (
        <details className={styles.history}>
          <summary>
            {t(
              `历史问题 · ${history.length}`,
              `Past issues · ${history.length}`,
            )}
          </summary>
          {history.map(issueRow)}
        </details>
      )}
    </section>
  );
}

export function TaskMilestones({
  items,
}: {
  items: TaskProgress["milestones"];
}) {
  const [expanded, setExpanded] = useState(false);
  if (!items?.length) return null;
  const labels = {
    started: t("开始执行", "Started"),
    handoff: t("接手任务", "Took over"),
    parallel: t("开始并行处理", "Parallel work started"),
    returned: t("提出阻塞问题", "Reported a blocker"),
    reviewed: t("提交复核结论", "Submitted a review"),
    delivered: t("提交成果", "Delivered"),
    accepted: t("完成验收", "Accepted"),
  };
  return (
    <>
      {items.length > 4 && (
        <button
          type="button"
          aria-expanded={expanded}
          className="cg-pill-btn"
          onClick={() => setExpanded(!expanded)}
        >
          {expanded
            ? t("收起", "Show less")
            : t(
                `更早的 ${items.length - 4} 项进展`,
                `${items.length - 4} earlier milestones`,
              )}
        </button>
      )}
      <ol className={cx("task-brief-activity")}>
        {(expanded ? items : items.slice(-4)).map((item, index) => (
          <li key={index}>
            <time dateTime={item.at}>
              {item.at && formatRelativeTime(item.at)}
            </time>
            <div>
              {item.actor_name && <strong>{item.actor_name} · </strong>}
              {labels[item.kind]}
            </div>
          </li>
        ))}
      </ol>
    </>
  );
}
