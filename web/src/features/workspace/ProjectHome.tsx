import type { OpenTaskArtifact } from "../../lib/tasks";
import type { ComponentProps, CSSProperties, ReactNode } from "react";
import type {
  Agent,
  ProjectTaskView,
  Thread,
  Workspace,
} from "../../api/client";
import { taskPriorityLabel, type TaskFocusMeta } from "../../lib/tasks";
import { TaskResults } from "../tasks/TaskResults";
import { Icon } from "../../components/ui/Icon";
import { t, useLanguage } from "../../lib/i18n";
import { AnimatedNumber } from "../shell/MotionPrimitives";
import { WorkspaceMenu } from "../shell/WorkspaceMenu";
import views from "../../styles/home.module.css";
import { Welcome } from "./Welcome";

type SummaryCard = {
  icon: ComponentProps<typeof Icon>["name"];
  label: string;
  count: number;
  tone: "amber" | "secondary" | "jade" | "sapphire";
  detail: string;
  link: string;
  open: () => void;
  results?: ReactNode;
  current?: string;
};

function SummaryCard({
  icon,
  label,
  count,
  tone,
  detail,
  link,
  open,
  results,
  current,
}: SummaryCard) {
  const highlight = tone === "amber";
  const color =
    tone === "secondary" ? "var(--ink-secondary)" : "var(--prism-" + tone + ")";
  return (
    <article
      className={views.homeDigestCard}
      data-alert={highlight || undefined}
    >
      <button className={views.homeDigestAction} type="button" onClick={open}>
        <span className={views.homeDigestHead}>
          <span className={views.homeDigestLabel} style={{ color }}>
            <Icon name={icon} size={14} />
            {label}
          </span>
          <span
            className={views.homeDigestCount}
            style={{
              color: highlight
                ? color
                : tone === "secondary"
                  ? "var(--ink-muted)"
                  : undefined,
            }}
          >
            <AnimatedNumber value={count} />
          </span>
        </span>
        <span className={views.homeDigestBody}>{detail}</span>
        {current && <span className={views.homeDigestCurrent}>{current}</span>}
        <span className={views.homeDigestLink}>
          {link} <Icon name="arrowRight" size={12} />
        </span>
      </button>
      {results}
    </article>
  );
}

type HomeTask = {
  id: string;
  title: string;
  workspaceID: string;
  item?: ProjectTaskView;
  meta?: TaskFocusMeta;
};

type HomeProps = {
  workspace: Workspace;
  workspaces: Workspace[];
  onSelectWorkspace: (id: string) => void;
  children: ReactNode;
  crew: Agent[];
  threads: Thread[];
  pending: Thread[];
  reviews: HomeTask[];
  decisions?: HomeTask[];
  activeTasks?: HomeTask[];
  onOpenArtifact?: OpenTaskArtifact;
  activeCount: number;
  onCreate: () => void;
  onQuickCreate: (name: string, description: string) => Promise<void>;
  onPick: ComponentProps<typeof Welcome>["onPick"];
  onOpenTasks: () => void;
  onOpenTask: (workspaceID: string, id: string, anchor?: "issues") => void;
  onOpenThread: (workspaceID: string, id: string) => void;
  onEditWorkspace: () => void;
  onPetCat: (agent: Agent) => void;
};

export function ProjectHome({
  workspace,
  workspaces,
  onSelectWorkspace,
  children,
  crew,
  threads,
  pending,
  reviews,
  decisions = [],
  activeTasks = [],
  onOpenArtifact,
  activeCount,
  onCreate,
  onQuickCreate,
  onPick,
  onOpenTasks,
  onOpenTask,
  onOpenThread,
  onEditWorkspace,
  onPetCat,
}: HomeProps) {
  useLanguage();
  const gate = pending[0];
  const review = reviews[0];
  const decision = decisions[0];
  const active = activeTasks[0];
  const latest = threads[0];
  const count = pending.reduce(
    (total, thread) => total + (thread.pending_permissions ?? 0),
    0,
  );
  const taskCard = (
    row: HomeTask | undefined,
    fallback: Pick<SummaryCard, "detail" | "open" | "link">,
  ) => {
    if (!row) return fallback;
    const { meta, item, workspaceID } = row;
    const priority = taskPriorityLabel(item?.task.priority)?.label;
    const target = item?.progress?.action;
    return {
      detail: [priority, row.title].filter(Boolean).join(" · "),
      current: meta && [meta.label, meta.current].join(" · "),
      results: item && (
        <TaskResults
          item={item}
          onOpenArtifact={onOpenArtifact}
          onOpenTask={(id, anchor) => onOpenTask(workspaceID, id, anchor)}
        />
      ),
      link: meta?.action.label || fallback.link,
      open: () => {
        if (
          target?.thread_id &&
          (target.kind === "authorize" || target.kind === "open_execution")
        ) {
          onOpenThread(workspaceID, target.thread_id);
        } else {
          onOpenTask(workspaceID, target?.task_id || row.id);
        }
      },
    };
  };
  const digest = (
    <section
      className={views.homeDigestGrid + " cg-stagger"}
      aria-label={t("项目摘要", "Project summary")}
      style={{ "--i": 4 } as CSSProperties}
    >
      <SummaryCard
        icon="shield"
        label={
          decision || !gate
            ? t("需要你决定", "Needs your decision")
            : t("高风险门禁", "Approval gates")
        }
        count={decisions.length + count}
        tone={decision || gate ? "amber" : "secondary"}
        {...taskCard(decision, {
          detail: gate
            ? gate.title
            : t("没有待处理的决定", "No pending decisions"),
          link: gate
            ? t("前往拍板", "Review requests")
            : t("查看任务", "View tasks"),
          open: () =>
            gate
              ? onOpenThread(gate.workspace_id || workspace.id, gate.id)
              : onOpenTasks(),
        })}
      />
      <SummaryCard
        icon="sparkles"
        label={t("待验收交付", "Ready for review")}
        count={reviews.length}
        tone="jade"
        {...taskCard(review, {
          detail: t("暂无需要验收的成果", "No results awaiting review"),
          link: review ? t("去验收", "Review") : t("查看任务", "View tasks"),
          open: onOpenTasks,
        })}
      />
      <SummaryCard
        icon="tasks"
        label={t("当前项目推进中", "Active in workspace")}
        count={activeCount}
        tone="sapphire"
        {...taskCard(active, {
          detail: t(
            threads.length + " 条协作会话 · 点击继续跟进最新进度",
            threads.length + " conversations · Catch up on progress",
          ),
          link: t("进入协作时间轴", "Open timeline"),
          open: () =>
            latest ? onOpenThread(workspace.id, latest.id) : onOpenTasks(),
        })}
      />
    </section>
  );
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
          onQuickCreate={onQuickCreate}
          onEdit={onEditWorkspace}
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
