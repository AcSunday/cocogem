import type {
  Agent,
  CandidateView,
  ThreadView,
  Workspace,
} from "../../api/client";
import type { PanelTab } from "../conversation/ContextPanel";
import type { ProjectView } from "./ProjectRail";
import type { Perspective } from "../../lib/visibility";
import { PerspectiveDock } from "../conversation/PerspectiveDock";
import { t } from "../../lib/i18n";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import layout from "../../styles/layout.module.css";
import conversation from "../../styles/conversation.module.css";
import panels from "../../styles/panels.module.css";
import { Avatar } from "../../components/ui/Avatar";
import { Icon } from "../../components/ui/Icon";

const cx = scoped(base, controls, layout, conversation, panels);

export function WorkspaceTopbar({
  hideWorkspaceSidebar,
  navOpen,
  onOpenNav,
  view,
  workspace,
  projectView,
  taskID,
  threadID,
  setTaskViewSwitchTarget,
  agents,
  activeCandidates,
  pendingChangedFiles,
  panelOpen,
  tab,
  perspective,
  onPerspective,
  hiddenMessages,
  onScrollTop,
  onScrollBottom,
  onOpenTask,
  onEditThread,
  onOpenAgents,
  onToggleChanges,
  onTogglePanel,
}: {
  hideWorkspaceSidebar: boolean;
  navOpen: boolean;
  onOpenNav: () => void;
  view?: ThreadView;
  workspace?: Workspace;
  projectView: ProjectView;
  taskID: string;
  threadID: string;
  setTaskViewSwitchTarget: (node: HTMLDivElement | null) => void;
  agents: Agent[];
  activeCandidates: CandidateView[];
  pendingChangedFiles: number;
  panelOpen: boolean;
  tab: PanelTab;
  perspective: Perspective;
  onPerspective: (next: Perspective) => void;
  hiddenMessages: number;
  onScrollTop: () => void;
  onScrollBottom: () => void;
  onOpenTask: (taskID: string) => void;
  onEditThread: () => void;
  onOpenAgents: () => void;
  onToggleChanges: () => void;
  onTogglePanel: () => void;
}) {
  return (
    <header
      className={cx("topbar")}
      data-view={threadID ? "chat" : taskID ? "detail" : projectView}
    >
      {!hideWorkspaceSidebar && (
        <button
          className={cx("icon-button mobile-only")}
          aria-label={t("打开导航", "Open navigation")}
          aria-expanded={navOpen}
          onClick={onOpenNav}
        >
          <Icon name="menu" size={20} />
        </button>
      )}
      <div className={cx("breadcrumb")}>
        {view ? (
          <>
            <span>
              {workspace?.name} / {t("协作会话", "Conversation")}
            </span>
            <h1>{view.thread.title}</h1>
          </>
        ) : (
          <strong>
            {projectView === "tasks"
              ? t("任务清单", "Tasks")
              : projectView === "usage"
                ? t("Tokens 用量", "Token usage")
                : projectView === "studio"
                  ? t("猫猫研发室", "Cat Studio")
                  : (workspace?.name ?? "Cocogem")}
          </strong>
        )}
      </div>
      <div className={cx("top-actions")}>
        {!taskID && !threadID && projectView === "tasks" && (
          <div ref={setTaskViewSwitchTarget} />
        )}
        {view?.thread.task_id && (
          <button
            className={cx("ghost desktop-only")}
            aria-label={t("任务详情", "Task details")}
            onClick={() => onOpenTask(view.thread.task_id!)}
          >
            <Icon name="target" size={14} />
            <span>{t("任务详情", "Task details")}</span>
          </button>
        )}
        {threadID && view?.thread && (
          <PerspectiveDock
            variant="topbar"
            perspective={perspective}
            members={agents}
            hiddenCount={hiddenMessages}
            onChange={onPerspective}
            onScrollTop={onScrollTop}
            onScrollBottom={onScrollBottom}
            suppressOpen={panelOpen || navOpen}
          />
        )}
        {threadID && (
          <button
            className={cx("icon-button")}
            aria-label={t("会话设置", "Conversation settings")}
            title={t("会话设置", "Conversation settings")}
            onClick={onEditThread}
          >
            <Icon name="settings" size={18} />
          </button>
        )}
        {!hideWorkspaceSidebar && (
          <>
            <button
              className={cx("ghost desktop-only members-trigger")}
              onClick={onOpenAgents}
              disabled={!workspace}
              aria-label={t(
                `成员 ${agents.length}`,
                `Members ${agents.length}`,
              )}
            >
              <span className={cx("avatar-stack")}>
                {agents.slice(0, 4).map((agent) => (
                  <Avatar
                    key={agent.id}
                    name={agent.display_name}
                    avatar={agent.avatar}
                    executor={agent.executor}
                    showBadge={false}
                    small
                  />
                ))}
              </span>
              {t(
                `${agents.length} 位成员`,
                `${agents.length} member${agents.length === 1 ? "" : "s"}`,
              )}
            </button>
            {activeCandidates.length > 0 && (
              <button
                type="button"
                className={cx("changes-trigger")}
                id="changes-toggle"
                data-active={
                  panelOpen && tab === "changes" ? "true" : undefined
                }
                aria-label={
                  panelOpen && tab === "changes"
                    ? t("收起变更面板", "Close changes panel")
                    : t("查看变更文件", "View changed files")
                }
                aria-expanded={panelOpen && tab === "changes"}
                aria-controls="collaboration-panel"
                onClick={onToggleChanges}
              >
                <span className={cx("changes-trigger-count")}>
                  {pendingChangedFiles || activeCandidates.length}
                </span>
                <span>{t("变更", "Changes")}</span>
              </button>
            )}
            <button
              className={cx("ghost panel-toggle")}
              id="context-toggle"
              aria-label={
                panelOpen
                  ? t("收起协作面板", "Close collaboration panel")
                  : t("打开协作面板", "Open collaboration panel")
              }
              aria-expanded={panelOpen}
              aria-controls="collaboration-panel"
              onClick={onTogglePanel}
            >
              <Icon name="panel" size={16} />
              <span>{t("协作", "Deliverables")}</span>
            </button>
          </>
        )}
      </div>
    </header>
  );
}
