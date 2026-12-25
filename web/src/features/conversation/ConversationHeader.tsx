import {
  statusText,
  type Agent,
  type CandidateView,
  type ThreadView,
  type Workspace,
} from "../../api/client";
import type { PanelTab } from "./ContextPanel";
import type { Perspective } from "../../lib/visibility";
import { PerspectiveDock } from "./PerspectiveDock";
import { t, useLanguage } from "../../lib/i18n";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import layout from "../../styles/layout.module.css";
import conversation from "../../styles/conversation.module.css";
import panels from "../../styles/panels.module.css";
import views from "../../styles/prism-views.module.css";
import { Avatar } from "../../components/ui/Avatar";
import { Icon, RunSpinner } from "../../components/ui/Icon";

const cx = scoped(base, controls, layout, conversation, panels);

export function ConversationHeader({
  sidebarOpen,
  onExpandSidebar,
  view,
  workspace,
  threadID,
  agents,
  activeCandidates,
  pendingChangedFiles,
  panelOpen,
  tab,
  perspective,
  onPerspective,
  hiddenMessages,
  activeRunStatus,
  onScrollTop,
  onScrollBottom,
  onOpenTask,
  onEditThread,
  onOpenAgents,
  onToggleChanges,
  onTogglePanel,
}: {
  sidebarOpen: boolean;
  onExpandSidebar: () => void;
  view?: ThreadView;
  workspace?: Workspace;
  threadID: string;
  agents: Agent[];
  activeCandidates: CandidateView[];
  pendingChangedFiles: number;
  panelOpen: boolean;
  tab: PanelTab;
  perspective: Perspective;
  onPerspective: (next: Perspective) => void;
  hiddenMessages: number;
  activeRunStatus?: string;
  onScrollTop: () => void;
  onScrollBottom: () => void;
  onOpenTask: (taskID: string) => void;
  onEditThread: () => void;
  onOpenAgents: () => void;
  onToggleChanges: () => void;
  onTogglePanel: () => void;
}) {
  useLanguage();
  const isRunning = Boolean(activeRunStatus);
  const spinnerTone: "jade" | "amber" =
    activeRunStatus === "queued" || activeRunStatus === "canceling"
      ? "amber"
      : "jade";
  const runLabel = activeRunStatus
    ? (statusText[activeRunStatus] ?? t("执行中", "Running"))
    : "";
  return (
    <header
      className={cx("topbar")}
      data-view="chat"
    >
      {!sidebarOpen && (
        <button
          type="button"
          className={cx("icon-button sidebar-expand-btn")}
          aria-label={t("展开会话栏", "Expand sidebar")}
          aria-expanded={false}
          data-testid="conv-sidebar-expand-btn"
          onClick={onExpandSidebar}
        >
          <Icon name="sidebar" size={15} />
        </button>
      )}
      <div className={cx("breadcrumb")}>
        {view ? (
          <>
            <h1 style={{ display: "inline-flex", alignItems: "center", gap: 8 }}>
              {isRunning ? (
                <RunSpinner
                  size={14}
                  tone={spinnerTone}
                  slow={activeRunStatus === "queued"}
                />
              ) : (
                <span
                  className="cg-pulse-dot"
                  style={{
                    background: "var(--prism-jade)",
                    color: "var(--prism-jade)",
                    opacity: 0.55,
                  }}
                  aria-hidden="true"
                />
              )}
              <span
                style={{
                  overflow: "hidden",
                  textOverflow: "ellipsis",
                  whiteSpace: "nowrap",
                }}
              >
                {view.thread.title}
              </span>
            </h1>
            {workspace?.name && <span>{workspace.name}</span>}
            {isRunning && (
              <span
                className={`${views.convHeaderRunPill} ${spinnerTone === "amber" ? views.convHeaderRunPillAmber : ""}`}
                data-testid="conv-header-running-badge"
              >
                {runLabel}
              </span>
            )}
          </>
        ) : (
          <>
            <h1>{t("新会话", "New conversation")}</h1>
            {workspace?.name && <span>{workspace.name}</span>}
          </>
        )}
      </div>
      <div className={cx("top-actions")}>
        {view?.thread.task_id && (
          <button
            type="button"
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
            suppressOpen={panelOpen || !sidebarOpen}
          />
        )}
        {threadID && (
          <button
            type="button"
            className={cx("icon-button")}
            aria-label={t("会话设置", "Conversation settings")}
            title={t("会话设置", "Conversation settings")}
            onClick={onEditThread}
          >
            <Icon name="settings" size={18} />
          </button>
        )}
        <button
          type="button"
          className={cx("ghost desktop-only members-trigger")}
          onClick={onOpenAgents}
          disabled={!workspace}
          aria-label={t(`成员 ${agents.length}`, `Members ${agents.length}`)}
        >
          <span className={cx("avatar-stack")}>
            {agents.slice(0, 4).map((agent) => (
              <Avatar
                key={agent.id}
                name={agent.display_name}
                avatar={agent.avatar}
                executor={agent.executor}
                transparent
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
            data-active={panelOpen && tab === "changes" ? "true" : undefined}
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
          type="button"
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
      </div>
    </header>
  );
}
