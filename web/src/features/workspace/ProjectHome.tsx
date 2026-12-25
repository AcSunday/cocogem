import { type CSSProperties, type ReactNode, useEffect, useState } from "react";
import {
  getWorkspaceOverview,
  type Agent,
  type ProjectOverview,
  type Workspace,
} from "../../api/client";
import { Icon } from "../../components/ui/Icon";
import { t, useLanguage } from "../../lib/i18n";
import { taskFocus, taskPhase } from "../../lib/tasks";
import { AnimatedNumber } from "../shell/MotionPrimitives";
import { WorkspaceMenu } from "../shell/WorkspaceMenu";
import views from "../../styles/prism-views.module.css";
import { Welcome } from "./Welcome";

export function ProjectHome({
  workspace,
  workspaces,
  onSelectWorkspace,
  children,
  crew,
  threadCount = 0,
  onCreate,
  onPick,
  onOpenTasks,
  onEditWorkspace,
  onPetCat,
}: {
  workspace: Workspace;
  workspaces: Workspace[];
  onSelectWorkspace: (id: string) => void;
  children: ReactNode;
  crew?: Agent[];
  threadCount?: number;
  onCreate: () => void;
  onPick: (sample: string) => void;
  onOpenTasks: () => void;
  onEditWorkspace: () => void;
  onPetCat?: (agent: Agent) => void;
}) {
  useLanguage();
  const [summary, setSummary] = useState<ProjectOverview>();

  useEffect(() => {
    let disposed = false;
    let loading = false;
    async function refresh() {
      if (loading) return;
      loading = true;
      try {
        const overview = await getWorkspaceOverview(workspace.id);
        if (!disposed) setSummary(overview);
      } catch {
        // Keep the last successful summary while the project is offline.
      } finally {
        loading = false;
      }
    }
    void refresh();
    const timer = window.setInterval(() => {
      if (document.visibilityState === "visible") void refresh();
    }, 10000);
    return () => {
      disposed = true;
      window.clearInterval(timer);
    };
  }, [workspace.id]);

  const tasks = summary?.tasks ?? [];
  const questions = summary?.needs_attention ?? [];
  const open = tasks.filter(
    (item) => !["completed", "canceled"].includes(taskPhase(item, questions)),
  ).length;
  const review = tasks.filter(
    (item) => taskFocus(item, questions) === "review",
  ).length;
  const completed = tasks.filter(
    (item) => taskPhase(item, questions) === "completed",
  ).length;
  const attention = tasks.filter(
    (item) => taskFocus(item, questions) === "attention",
  ).length;
  const reviewOrDone = review > 0 ? review : completed;

  const digest = summary ? (
    <section
      className={`${views.homeDigestGrid} cg-stagger`}
      aria-label={t("项目摘要", "Project summary")}
      style={{ "--i": 4 } as CSSProperties}
    >
      <button
        type="button"
        className={`${views.homeDigestCard} ${attention > 0 ? views.homeDigestCardWarn : ""}`}
        onClick={onOpenTasks}
      >
        <div className={views.homeDigestHead}>
          <span
            className={views.homeDigestLabel}
            style={{
              color:
                attention > 0 ? "var(--prism-amber)" : "var(--ink-secondary)",
            }}
          >
            <Icon name="shield" size={14} />
            {t("需要你", "Needs you")}
          </span>
          <span
            className={views.homeDigestCount}
            style={{
              color:
                attention > 0 ? "var(--prism-amber)" : "var(--ink-muted)",
            }}
          >
            <AnimatedNumber value={attention} />
          </span>
        </div>
        <div className={views.homeDigestBody}>
          {attention > 0
            ? t(
                `有 ${attention} 项任务等待审批、回答或异常处理`,
                `${attention} task(s) waiting for approval, reply, or retry`,
              )
            : t("当前无挂起的高风险操作或待答问题", "No pending approvals or open questions")}
        </div>
        <span className={views.homeDigestLink}>
          {t("前往拍板", "Review")} <Icon name="arrowRight" size={12} />
        </span>
      </button>

      <button
        type="button"
        className={views.homeDigestCard}
        onClick={onOpenTasks}
      >
        <div className={views.homeDigestHead}>
          <span
            className={views.homeDigestLabel}
            style={{ color: "var(--prism-jade)" }}
          >
            <Icon name="sparkles" size={14} />
            {review > 0
              ? t("待验收交付", "Ready for review")
              : t("已验收归档", "Accepted")}
          </span>
          <span className={views.homeDigestCount}>
            <AnimatedNumber value={reviewOrDone} />
          </span>
        </div>
        <div className={views.homeDigestBody}>
          {review > 0
            ? t(
                `${review} 项任务已提交交付物，等待人工确认`,
                `${review} task(s) delivered and awaiting acceptance`,
              )
            : completed > 0
              ? t(
                  `已累计验收 ${completed} 项任务与交付记录`,
                  `${completed} accepted task(s) archived`,
                )
              : t(
                  "目标、任务和验收记录会在这里保留。",
                  "Objectives, tasks, and acceptance records are preserved here.",
                )}
        </div>
        <span className={views.homeDigestLink}>
          {t("打开任务清单", "Open tasks")} <Icon name="arrowRight" size={12} />
        </span>
      </button>

      <div className={`${views.homeDigestCard} ${views.homeDigestCardStatic}`}>
        <div className={views.homeDigestHead}>
          <span
            className={views.homeDigestLabel}
            style={{ color: "var(--prism-sapphire)" }}
          >
            <Icon name="tasks" size={14} />
            {t("当前项目推进中", "Active in workspace")}
          </span>
          <span className={views.homeDigestCount}>
            <AnimatedNumber value={open} />
          </span>
        </div>
        <div className={views.homeDigestBody}>
          {workspace.description ||
            t(
              `${threadCount} 条协作会话 · 点击继续跟进最新进度`,
              `${threadCount} conversation(s) · continue tracking progress`,
            )}
        </div>
        <div className={views.homeDigestActions}>
          <button
            type="button"
            className="cg-pill-btn"
            style={{ fontSize: 11.5, padding: "4px 10px" }}
            onClick={onEditWorkspace}
          >
            {t("编辑项目", "Edit project")}
          </button>
        </div>
      </div>
    </section>
  ) : null;

  return (
    <Welcome
      workspace={workspace}
      crew={crew}
      workspaceSelector={
        <WorkspaceMenu
          workspaces={workspaces}
          activeWorkspace={workspace}
          onSelect={onSelectWorkspace}
          onCreate={onCreate}
        />
      }
      digest={digest}
      onCreate={onCreate}
      onPick={onPick}
      onPetCat={onPetCat}
    >
      {children}
    </Welcome>
  );
}
