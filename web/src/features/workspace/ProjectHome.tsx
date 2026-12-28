import type { ComponentProps, CSSProperties, ReactNode } from "react";
import type { Agent, Thread, Workspace } from "../../api/client";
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
};

function SummaryCard({
  icon,
  label,
  count,
  tone,
  detail,
  link,
  open,
}: SummaryCard) {
  const highlight = tone === "amber";
  const color =
    tone === "secondary" ? "var(--ink-secondary)" : "var(--prism-" + tone + ")";
  return (
    <button
      type="button"
      className={views.homeDigestCard}
      data-alert={highlight || undefined}
      onClick={open}
    >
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
      <span className={views.homeDigestLink}>
        {link} <Icon name="arrowRight" size={12} />
      </span>
    </button>
  );
}

type HomeProps = {
  workspace: Workspace;
  workspaces: Workspace[];
  onSelectWorkspace: (id: string) => void;
  children: ReactNode;
  crew: Agent[];
  threads: Thread[];
  pending: Thread[];
  reviews: { id: string; workspaceID: string; title: string }[];
  activeCount: number;
  onCreate: () => void;
  onQuickCreate: (name: string, description: string) => Promise<void>;
  onPick: ComponentProps<typeof Welcome>["onPick"];
  onOpenTasks: () => void;
  onOpenTask: (workspaceID: string, id: string) => void;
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
  const latest = threads[0];
  const count = pending.reduce(
    (total, thread) => total + (thread.pending_permissions ?? 0),
    0,
  );
  const digest = (
    <section
      className={views.homeDigestGrid + " cg-stagger"}
      aria-label={t("项目摘要", "Project summary")}
      style={{ "--i": 4 } as CSSProperties}
    >
      <SummaryCard
        icon="shield"
        label={t("高风险门禁", "Approval gates")}
        count={count}
        tone={gate ? "amber" : "secondary"}
        detail={
          gate
            ? gate.title
            : t("当前无挂起的高风险操作", "No pending high-risk operations")
        }
        link={t("前往拍板", "Review requests")}
        open={() =>
          onOpenThread(
            gate?.workspace_id || workspace.id,
            gate?.id || latest?.id || "",
          )
        }
      />
      <SummaryCard
        icon="sparkles"
        label={t("待验收交付", "Ready for review")}
        count={reviews.length}
        tone="jade"
        detail={
          review?.title ||
          t("所有交付物均已验收归档", "All deliveries reviewed")
        }
        link={t("审阅并凝结宝石", "Review and collect a gem")}
        open={() =>
          review ? onOpenTask(review.workspaceID, review.id) : onOpenTasks()
        }
      />
      <SummaryCard
        icon="tasks"
        label={t("当前项目推进中", "Active in workspace")}
        count={activeCount}
        tone="sapphire"
        detail={t(
          threads.length + " 条协作会话 · 点击继续跟进最新进度",
          threads.length + " conversations · Catch up on progress",
        )}
        link={t("进入协作时间轴", "Open timeline")}
        open={() =>
          latest ? onOpenThread(workspace.id, latest.id) : onOpenTasks()
        }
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
