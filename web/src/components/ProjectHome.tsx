import { useCallback, useEffect, useState } from "react";
import { api, type ProjectOverview, type Workspace } from "../api/client";
import { t, useLanguage } from "../lib/i18n";
import { taskFocus, taskPhase } from "../lib/tasks";
import { scoped } from "../styles/classes";
import base from "../styles/base.module.css";
import conversation from "../styles/conversation.module.css";
import styles from "../styles/project.module.css";
import { Welcome } from "./Welcome";

const cx = scoped(base, conversation, styles);

/** Main-branch welcome surface with a deliberately small durable summary. */
export function ProjectHome({
  workspace,
  members,
  onCreate,
  onPick,
  onOpenTasks,
  onEditWorkspace,
}: {
  workspace: Workspace;
  members: number;
  onCreate: () => void;
  onPick: (sample: string) => void;
  onOpenTasks: () => void;
  onEditWorkspace: () => void;
}) {
  useLanguage();
  const [summary, setSummary] = useState<ProjectOverview>();
  const [compact, setCompact] = useState(
    () => window.matchMedia?.("(max-width: 700px)")?.matches ?? false,
  );
  useEffect(() => {
    const media = window.matchMedia?.("(max-width: 700px)");
    if (!media) return;
    const update = () => setCompact(media.matches);
    update();
    media.addEventListener("change", update);
    return () => media.removeEventListener("change", update);
  }, []);
  const load = useCallback(async () => {
    try {
      setSummary(
        await api<ProjectOverview>(
          `/api/v1/workspaces/${workspace.id}/overview`,
        ),
      );
    } catch {
      // The welcome surface stays usable when the optional summary is offline.
    }
  }, [workspace.id]);
  useEffect(() => {
    setSummary(undefined);
    if (compact) return;
    void load();
  }, [compact, load]);
  useEffect(() => {
    if (compact) return;
    const timer = window.setInterval(() => {
      if (document.visibilityState === "visible") void load();
    }, 10000);
    return () => window.clearInterval(timer);
  }, [compact, load]);

  const tasks = summary?.tasks ?? [];
  const questions = summary?.needs_attention ?? [];
  const open = tasks.filter(
    (item) =>
      !["completed", "canceled"].includes(taskPhase(item, questions)),
  ).length;
  const completed = tasks.filter(
    (item) => taskPhase(item, questions) === "completed",
  ).length;
  const attention = tasks.filter(
    (item) => taskFocus(item, questions) === "attention",
  ).length;
  const goal = summary?.records?.find((record) =>
    ["goal", "decision", "constraint", "rule"].includes(record.kind),
  )?.content;

  return (
    <div className={cx("project-home-page")}>
      <Welcome
        workspace={workspace}
        members={members}
        onCreate={onCreate}
        onPick={onPick}
      />
      {!compact && summary && (
        <section
          className={cx("project-summary")}
          aria-label={t("项目摘要", "Project summary")}
        >
          <div className={cx("project-summary-main")}>
            <span className={cx("eyebrow")}>{t("项目摘要", "Project summary")}</span>
            <p>
              {goal ||
                workspace.description ||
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
            <button type="button" className={cx("small")} onClick={onEditWorkspace}>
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
