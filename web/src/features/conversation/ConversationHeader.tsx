import type { OpenTaskArtifact } from "../../lib/tasks";
import {
  statusText,
  type Agent,
  type CandidateView,
  type ThreadView,
  type Workspace,
} from "../../api/client";
import type { PanelTab } from "./ContextPanel";
import type { Perspective } from "../../lib/visibility";
import { useMedia, SIDEBAR_DRAWER_QUERY } from "../../lib/media";
import { LinkedTaskButton } from "./LinkedTaskButton";
import { PerspectiveDock } from "./PerspectiveDock";
import { t, useLanguage } from "../../lib/i18n";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import layout from "../../styles/layout.module.css";
import conversation from "../../styles/conversation.module.css";
import panels from "../../styles/panels.module.css";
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
  onOpenArtifact,
  onConvertToTask,
  onRefreshThread,
  onAdjustBudget,
  pendingPermissionCount,
  onEditThread,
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
  onConvertToTask?: () => void;
  onRefreshThread: (threadID: string) => void;
  onAdjustBudget: (taskID: string) => void;
  pendingPermissionCount: number;
  onOpenTask: (taskID: string, anchor?: "issues") => void;
  onOpenArtifact?: OpenTaskArtifact;
  onEditThread: () => void;
  onToggleChanges: () => void;
  onTogglePanel: () => void;
}) {
  useLanguage();
  const drawer = useMedia(SIDEBAR_DRAWER_QUERY);
  // A conversation's roster is independent of the loaded page of messages.
  const participants = agents.filter((agent) =>
    view?.thread.agent_ids?.includes(agent.id),
  );
  const linkedTaskID = view?.thread.task_id;
  const isRunning = Boolean(activeRunStatus);
  const spinnerTone: "jade" | "amber" =
    activeRunStatus === "queued" || activeRunStatus === "canceling"
      ? "amber"
      : "jade";
  const runLabel = activeRunStatus
    ? (statusText[activeRunStatus] ?? t("执行中", "Running"))
    : "";
  return (
    <header className={cx("topbar")}>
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
            <h1 className={conversation.threadTitle}>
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
              <span className={conversation.threadTitleText}>
                {view.thread.title}
              </span>
            </h1>
            {workspace?.name && (
              <span className={layout.workspaceName}>{workspace.name}</span>
            )}
            {isRunning && (
              <span
                className={`${conversation.convHeaderRunPill} ${spinnerTone === "amber" ? conversation.convHeaderRunPillAmber : ""}`}
                data-testid="conv-header-running-badge"
              >
                {runLabel}
              </span>
            )}
          </>
        ) : (
          <>
            <h1>{t("新会话", "New conversation")}</h1>
            {workspace?.name && (
              <span className={layout.workspaceName}>{workspace.name}</span>
            )}
          </>
        )}
      </div>
      {threadID && view?.thread && (
        <div className={conversation.participants}>
          <PerspectiveDock
            perspective={perspective}
            members={agents}
            hiddenCount={hiddenMessages}
            onChange={onPerspective}
            onScrollTop={onScrollTop}
            onScrollBottom={onScrollBottom}
            suppressOpen={panelOpen || (drawer && sidebarOpen)}
          />
          {participants.length > 0 && (
            <div
              className={conversation.memberStack}
              role="group"
              aria-label={t("会话成员", "Conversation members")}
            >
              {participants.slice(0, 3).map((agent) => {
                const active =
                  perspective.kind === "member" &&
                  perspective.memberId === agent.id;
                const label = t("只看 ", "Only ") + agent.display_name;
                return (
                  <button
                    key={agent.id}
                    type="button"
                    className={conversation.memberFace}
                    aria-pressed={active}
                    aria-label={label}
                    title={label}
                    onClick={() =>
                      onPerspective(
                        active
                          ? { kind: "god" }
                          : { kind: "member", memberId: agent.id },
                      )
                    }
                  >
                    <span className={conversation.memberPortrait}>
                      <Avatar
                        name={agent.display_name}
                        avatar={agent.avatar}
                        showBadge={false}
                        size={24}
                      />
                    </span>
                  </button>
                );
              })}
              {participants.length > 3 && (
                <button
                  type="button"
                  className={conversation.memberCount}
                  onClick={onEditThread}
                  title={t("查看会话成员", "View conversation members")}
                >
                  {t(
                    participants.length + " 位成员",
                    participants.length + " members",
                  )}
                </button>
              )}
            </div>
          )}
        </div>
      )}
      <div className={cx("top-actions")}>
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
        {view && linkedTaskID ? (
          <LinkedTaskButton
            key={linkedTaskID}
            taskID={linkedTaskID}
            threadID={threadID}
            runs={view.runs}
            pendingPermissionCount={pendingPermissionCount}
            openQuestionCount={view.open_questions?.length ?? 0}
            onRefreshThread={onRefreshThread}
            onAdjustBudget={onAdjustBudget}
            onOpen={onOpenTask}
            onOpenArtifact={onOpenArtifact}
          />
        ) : view && (view.messages.items.length > 0 || view.runs.length > 0) ? (
          <button
            type="button"
            className={"cg-pill-btn " + layout.convertAction}
            title={t("转为任务", "Convert to task")}
            aria-label={t("转为任务", "Convert to task")}
            disabled={!onConvertToTask}
            onClick={onConvertToTask}
          >
            <Icon name="tasks" size={13} />
            <span>{t("转为任务", "Convert to task")}</span>
          </button>
        ) : null}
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
          title={t("资料", "Materials")}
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
          <span>{t("资料", "Materials")}</span>
        </button>
      </div>
    </header>
  );
}
