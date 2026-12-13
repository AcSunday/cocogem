import { type ReactNode, useEffect, useState } from "react";
import {
  getWorkspaceOverview,
  type Agent,
  type ProjectOverview,
  type Thread,
  type Workspace,
} from "../../api/client";
import { t, useLanguage } from "../../lib/i18n";
import { taskFocus, taskPhase } from "../../lib/tasks";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import conversation from "../../styles/conversation.module.css";
import styles from "../../styles/project.module.css";
import { useMedia, PHONE_QUERY } from "../../lib/media";
import { PhoneHome } from "./PhoneHome";
import { Welcome } from "./Welcome";

const cx = scoped(base, conversation, styles);

export function ProjectHome({
  workspace,
  children,
  threads,
  onThread,
  onOpenNav,
  members,
  crew,
  onCreate,
  onPick,
  onOpenTasks,
  onEditWorkspace,
}: {
  workspace: Workspace;
  children: ReactNode;
  threads: Thread[];
  onThread: (id: string) => void;
  onOpenNav: () => void;
  members: number;
  crew?: Agent[];
  onCreate: () => void;
  onPick: (sample: string) => void;
  onOpenTasks: () => void;
  onEditWorkspace: () => void;
}) {
  useLanguage();
  const [summary, setSummary] = useState<ProjectOverview>();
  const compact = useMedia(PHONE_QUERY);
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
  const completed = tasks.filter(
    (item) => taskPhase(item, questions) === "completed",
  ).length;
  const attention = tasks.filter(
    (item) => taskFocus(item, questions) === "attention",
  ).length;

  if (compact) {
    return (
      <>
        <PhoneHome
          workspace={workspace}
          threads={threads}
          crew={crew ?? []}
          members={members}
          counts={summary && { open, completed }}
          onThread={onThread}
          onOpenNav={onOpenNav}
        />
        {children}
      </>
    );
  }
  return (
    <div className={cx("project-home-page")}>
      <Welcome
        workspace={workspace}
        members={members}
        crew={crew}
        onCreate={onCreate}
        onPick={onPick}
      >
        {children}
      </Welcome>
      {summary && (
        <section
          className={cx("project-summary")}
          aria-label={t("项目摘要", "Project summary")}
        >
          <div className={cx("project-summary-main")}>
            <strong>{t("项目摘要", "Project summary")}</strong>
            <p>
              {workspace.description ||
                t(
                  "目标、任务和验收记录会在这里保留。",
                  "Objectives, tasks, and acceptance records are preserved here.",
                )}
            </p>
          </div>
          <div className={cx("project-summary-metrics")}>
            <span>
              <strong>{open}</strong> {t("未完成", "Open")}
            </span>
            <span className={attention ? cx("attention") : undefined}>
              <strong>{attention}</strong> {t("需要你", "Needs you")}
            </span>
            <span>
              <strong>{completed}</strong> {t("已验收", "Accepted")}
            </span>
            <i className={cx("project-summary-sep")} aria-hidden="true" />
            <button
              type="button"
              className={cx("ghost small")}
              onClick={onEditWorkspace}
            >
              {t("编辑项目", "Edit project")}
            </button>
            <button type="button" className={cx("small")} onClick={onOpenTasks}>
              {t("打开任务清单", "Open tasks")}
            </button>
          </div>
        </section>
      )}
    </div>
  );
}
