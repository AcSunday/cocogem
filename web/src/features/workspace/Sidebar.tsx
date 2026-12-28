import { workspaceAccent } from "../../lib/workspaceLabel";
import {
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { createPortal } from "react-dom";
import type { Thread, Workspace } from "../../api/client";
import { statusText } from "../../api/client";
import { t, useLanguage } from "../../lib/i18n";
import { statusIconName, formatRelativeTime } from "../../lib/presentation";
import { useAnchoredOverlay } from "../../lib/overlay";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import layout from "../../styles/layout.module.css";
import panels from "../../styles/panels.module.css";
import views from "../../styles/sidebar.module.css";
import { Icon, RunSpinner } from "../../components/ui/Icon";
import { Collapse } from "../shell/MotionPrimitives";

const cx = scoped(base, layout, panels);

const DEFAULT_VISIBLE_THREADS = 5;

export function Sidebar({
  open,
  onToggleOpen,
  workspaces,
  threadsByWorkspace,
  activeWorkspaceID,
  activeThreadID,
  onSelectThread,
  onNewThread,
  onEditWorkspace,
  onManageMembers,
  onEditThread,
  onRenameThread,
  onToggleUnread,
  onDeleteThread,
  onCreateWorkspace,
}: {
  open: boolean;
  onToggleOpen: () => void;
  workspaces: Workspace[];
  threadsByWorkspace: Record<string, Thread[]>;
  activeWorkspaceID: string;
  activeThreadID: string;
  onSelectThread: (workspaceID: string, threadID: string) => void;
  onNewThread: (workspaceID: string) => void;
  onEditWorkspace: (workspace: Workspace) => void;
  onManageMembers: (workspace: Workspace) => void;
  onEditThread: (thread: Thread) => void;
  onRenameThread: (thread: Thread) => void;
  onToggleUnread: (thread: Thread) => void;
  onDeleteThread: (thread: Thread) => void;
  onCreateWorkspace: () => void;
}) {
  useLanguage();
  const [filter, setFilter] = useState("");
  const [collapsed, setCollapsed] = useState<Record<string, boolean>>({});
  const [expandedAll, setExpandedAll] = useState<Record<string, boolean>>({});
  const query = filter.trim().toLowerCase();

  const totalThreads = Object.values(threadsByWorkspace).reduce(
    (sum, list) => sum + list.length,
    0,
  );

  return (
    <>
      {open && (
        <button
          type="button"
          className={views.convSidebarBackdrop}
          aria-label={t("收起会话栏", "Collapse sidebar")}
          onClick={onToggleOpen}
        />
      )}
      <aside
        className={`${views.convSidebar} ${!open ? views.convSidebarClosed : ""}`}
        aria-label={t("会话导航", "Conversation sidebar")}
        aria-hidden={!open}
        inert={!open}
      >
        <div className={views.convSidebarInner}>
          <div className={views.convSidebarHead}>
            <div
              style={{
                display: "flex",
                alignItems: "center",
                gap: 7,
                minWidth: 0,
              }}
            >
              <span className={views.convSidebarTitle}>
                {t("会话", "Conversations")}
              </span>
              <span
                className="tabular"
                style={{
                  fontSize: 11,
                  fontFamily: "var(--font-prism-mono)",
                  color: "var(--ink-muted)",
                  padding: "1px 6px",
                  borderRadius: 999,
                  background: "var(--bg-hover)",
                }}
              >
                {totalThreads}
              </span>
            </div>
            <button
              type="button"
              className={views.convMiniBtn}
              aria-label={t("收起会话栏", "Collapse sidebar")}
              data-testid="conv-sidebar-collapse-btn"
              onClick={onToggleOpen}
            >
              <Icon name="sidebar" size={15} />
            </button>
          </div>

          <div className={views.convSearchWrap}>
            <label className={views.convSearchLabel}>
              <Icon name="search" size={13} />
              <input
                className={views.convSearchInput}
                aria-label={t("搜索会话", "Search conversations")}
                placeholder={t("搜索会话…", "Search conversations…")}
                value={filter}
                onChange={(event) => setFilter(event.target.value)}
              />
              {filter && (
                <button
                  type="button"
                  className={views.convMiniBtn}
                  aria-label={t("清除搜索", "Clear search")}
                  onClick={() => setFilter("")}
                >
                  <Icon name="close" size={12} />
                </button>
              )}
            </label>
          </div>

          <nav
            className={views.convGroupList}
            aria-label={t("会话列表", "Conversation list")}
          >
            {workspaces.map((ws, wsIdx) => {
              const wsColor = workspaceAccent(wsIdx);
              const allThreads = threadsByWorkspace[ws.id] ?? [];
              const matching = query
                ? allThreads.filter((th) =>
                    th.title.toLowerCase().includes(query),
                  )
                : allThreads;
              if (query && matching.length === 0) return null;

              const isCollapsed = !query && Boolean(collapsed[ws.id]);
              const isShowingAll = Boolean(expandedAll[ws.id] || query);
              const visibleThreads = isShowingAll
                ? matching
                : matching.slice(0, DEFAULT_VISIBLE_THREADS);
              const hiddenCount = Math.max(
                0,
                matching.length - visibleThreads.length,
              );

              return (
                <section
                  key={ws.id}
                  aria-label={ws.name}
                  data-workspace-group={ws.id}
                >
                  <div className={views.convWsHeader}>
                    <button
                      type="button"
                      className={views.convWsToggle}
                      aria-expanded={!isCollapsed}
                      onClick={() =>
                        setCollapsed((prev) => ({
                          ...prev,
                          [ws.id]: !prev[ws.id],
                        }))
                      }
                    >
                      <span
                        className={`${views.convWsChevron} ${isCollapsed ? views.convWsChevronCollapsed : ""}`}
                        aria-hidden="true"
                      >
                        <Icon name="chevronDown" size={12} />
                      </span>
                      <span
                        className="cg-ws-dot"
                        style={{
                          background: wsColor,
                          color: wsColor,
                          width: 6,
                          height: 6,
                        }}
                        aria-hidden="true"
                      />
                      <span
                        style={{
                          overflow: "hidden",
                          textOverflow: "ellipsis",
                          whiteSpace: "nowrap",
                        }}
                      >
                        {ws.name}
                      </span>
                    </button>
                    {/* Strict order: Count -> ··· workspace actions -> + new clean conversation */}
                    <span
                      className={`${views.convWsCount} tabular`}
                      data-testid={`ws-thread-count-${ws.id}`}
                    >
                      {allThreads.length}
                    </span>
                    <WorkspaceActionsMenu
                      workspace={ws}
                      threadCount={allThreads.length}
                      onEdit={() => onEditWorkspace(ws)}
                      onManageMembers={() => onManageMembers(ws)}
                      onNewThread={() => onNewThread(ws.id)}
                    />
                    <button
                      type="button"
                      className={`${views.convMiniBtn} ${views.convMiniBtnAccent}`}
                      aria-label={t(
                        `在 ${ws.name} 中新建会话`,
                        `New conversation in ${ws.name}`,
                      )}
                      title={t("新建会话", "New conversation")}
                      data-testid={`ws-new-thread-${ws.id}`}
                      onClick={() => {
                        setFilter("");
                        onNewThread(ws.id);
                      }}
                    >
                      <Icon name="plus" size={14} />
                    </button>
                  </div>

                  <Collapse open={!isCollapsed}>
                    <div className={views.convThreadList}>
                      {visibleThreads.map((thread) => {
                        const selected =
                          ws.id === activeWorkspaceID &&
                          thread.id === activeThreadID;
                        const unread = Boolean(thread.unread);
                        const pendingPerms = thread.pending_permissions ?? 0;
                        const openQuestions = thread.open_questions ?? 0;
                        const runState = threadRunStatus(thread);
                        const isRunning = Boolean(runState?.active);
                        const showRunningSpinner =
                          isRunning &&
                          pendingPerms === 0 &&
                          openQuestions === 0;
                        const runLabel =
                          statusText[runState?.status ?? "running"] ??
                          t("执行中", "Running");
                        const runStatusAria = t(
                          `运行状态：${runLabel}`,
                          `Run status: ${runLabel}`,
                        );
                        const spinnerTone: "jade" | "amber" =
                          runState?.status === "queued" ||
                          runState?.status === "canceling"
                            ? "amber"
                            : "jade";
                        return (
                          <div
                            key={thread.id}
                            className={`${views.convThreadRow} ${!selected && isRunning ? views.convThreadRowRunning : ""} ${selected ? views.convThreadRowSelected : ""}`}
                          >
                            <button
                              type="button"
                              className={views.convThreadBtn}
                              aria-label={thread.title}
                              aria-current={selected ? "page" : undefined}
                              onClick={() => {
                                setFilter("");
                                onSelectThread(ws.id, thread.id);
                              }}
                            >
                              <div className={views.convThreadTitleRow}>
                                {showRunningSpinner ? (
                                  <span
                                    className={views.convRunIndicator}
                                    role="status"
                                    aria-label={runStatusAria}
                                    title={runStatusAria}
                                    data-testid={`thread-running-spinner-${thread.id}`}
                                    data-run-status={
                                      runState?.status ?? "running"
                                    }
                                  >
                                    <RunSpinner
                                      size={13}
                                      tone={spinnerTone}
                                      slow={runState?.status === "queued"}
                                    />
                                  </span>
                                ) : (
                                  unread && (
                                    <span
                                      className={views.convUnreadDot}
                                      aria-label={t("未读", "Unread")}
                                      data-testid={`thread-unread-dot-${thread.id}`}
                                    />
                                  )
                                )}
                                <span
                                  className={`${views.convThreadTitle} ${unread || selected || showRunningSpinner ? views.convThreadTitleUnread : ""}`}
                                >
                                  {thread.title}
                                </span>
                                <time
                                  className={views.convTime}
                                  dateTime={thread.updated_at}
                                >
                                  {formatRelativeTime(thread.updated_at)}
                                </time>
                              </div>
                              <ThreadStatusCompact thread={thread} />
                            </button>
                            <ThreadMenu
                              thread={thread}
                              session={activeThreadID}
                              onEdit={() => onEditThread(thread)}
                              onRename={() => onRenameThread(thread)}
                              onToggleUnread={() => onToggleUnread(thread)}
                              onDelete={() => onDeleteThread(thread)}
                            />
                          </div>
                        );
                      })}
                      {!allThreads.length && (
                        <p
                          className={cx("empty-small")}
                          style={{ margin: "4px 8px" }}
                        >
                          {t("还没有会话", "No conversations yet")}
                        </p>
                      )}
                      {hiddenCount > 0 && (
                        <button
                          type="button"
                          className={views.convShowMoreBtn}
                          onClick={() =>
                            setExpandedAll((prev) => ({
                              ...prev,
                              [ws.id]: true,
                            }))
                          }
                        >
                          {t(
                            `展开更多 (${hiddenCount})`,
                            `Show more (${hiddenCount})`,
                          )}
                        </button>
                      )}
                      {!query &&
                        Boolean(expandedAll[ws.id]) &&
                        matching.length > DEFAULT_VISIBLE_THREADS && (
                          <button
                            type="button"
                            className={views.convShowMoreBtn}
                            onClick={() =>
                              setExpandedAll((prev) => ({
                                ...prev,
                                [ws.id]: false,
                              }))
                            }
                          >
                            {t("收起", "Show less")}
                          </button>
                        )}
                    </div>
                  </Collapse>
                </section>
              );
            })}
            {workspaces.length === 0 && (
              <p className={cx("empty-small")} style={{ padding: "12px 6px" }}>
                {t(
                  "创建工作空间后开始。",
                  "Create a workspace to get started.",
                )}
              </p>
            )}
          </nav>

          <div className={views.convSidebarFooter}>
            <button
              type="button"
              className={views.convNewWsBtn}
              data-testid="sidebar-new-workspace-btn"
              onClick={onCreateWorkspace}
            >
              <Icon name="folderPlus" size={14} />
              <span>{t("新建工作空间", "New workspace")}</span>
            </button>
          </div>
        </div>
      </aside>
    </>
  );
}

const activeRunStates = new Set(["queued", "running", "canceling"]);

function threadRunStatus(thread: Thread) {
  if (
    thread.active_run_id &&
    (thread.active_run_status
      ? activeRunStates.has(thread.active_run_status)
      : true)
  ) {
    return {
      status: thread.active_run_status || "running",
      active: true,
    };
  }
  if (thread.last_run_status) {
    return { status: thread.last_run_status, active: false };
  }
  return undefined;
}

function ThreadStatusCompact({ thread }: { thread: Thread }): ReactNode {
  const pendingPerms = thread.pending_permissions ?? 0;
  const openQuestions = thread.open_questions ?? 0;
  if (pendingPerms > 0) {
    return (
      <span
        style={{
          fontSize: 10.5,
          color: "var(--prism-amber)",
          fontFamily: "var(--font-prism-mono)",
        }}
      >
        {t(`待审批 ${pendingPerms}`, `Approval ${pendingPerms}`)}
      </span>
    );
  }
  if (openQuestions > 0) {
    return (
      <span
        style={{
          fontSize: 10.5,
          color: "var(--prism-sapphire)",
          fontFamily: "var(--font-prism-mono)",
        }}
      >
        {t(`待回答 ${openQuestions}`, `Answer ${openQuestions}`)}
      </span>
    );
  }
  return null;
}

/** Exported for existing unit tests / status badges. */
export function ThreadStatus({ thread }: { thread: Thread }) {
  if ((thread.pending_permissions ?? 0) > 0) {
    const label = t(
      `需要你审批（${thread.pending_permissions}）`,
      `Approval needed (${thread.pending_permissions})`,
    );
    return (
      <span
        className={cx("thread-status approval")}
        role="status"
        aria-label={label}
        title={label}
      >
        <Icon name="hand" size={12} />
        <span aria-hidden="true">
          {t(
            `需要你审批 ${thread.pending_permissions}`,
            `Approval ${thread.pending_permissions}`,
          )}
        </span>
      </span>
    );
  }
  if ((thread.open_questions ?? 0) > 0) {
    const label = t(
      `需要你回答（${thread.open_questions}）`,
      `Answer needed (${thread.open_questions})`,
    );
    return (
      <span
        className={cx("thread-status question")}
        role="status"
        aria-label={label}
        title={label}
      >
        <Icon name="hand" size={12} />
        <span aria-hidden="true">
          {t(
            `需要你回答 ${thread.open_questions}`,
            `Answer ${thread.open_questions}`,
          )}
        </span>
      </span>
    );
  }
  const state = threadRunStatus(thread);
  if (!state) {
    if (thread.task_status === "completed") {
      const label = t("任务状态：已验收", "Task status: Accepted");
      return (
        <span
          className={cx("thread-status accepted")}
          role="status"
          aria-label={label}
          title={label}
        >
          <Icon name="checkCircle" size={12} />
          <span aria-hidden="true">{t("已验收", "Accepted")}</span>
        </span>
      );
    }
    return null;
  }
  const label = statusText[state.status] ?? state.status;
  const icon = statusIconName(state.status);
  const statusAria = t(`运行状态：${label}`, `Run status: ${label}`);
  const quiet =
    !state.active &&
    (state.status === "succeeded" || state.status === "completed");
  return (
    <span
      className={cx(
        `thread-status ${quiet ? "done-quiet" : state.status} ${state.active ? "active" : ""}`,
      )}
      role="status"
      aria-label={statusAria}
      title={statusAria}
    >
      {state.active ? (
        <span className={cx("thread-spinner")} aria-hidden="true" />
      ) : (
        icon && <Icon name={icon} size={12} />
      )}
      <span aria-hidden="true">{label}</span>
    </span>
  );
}

function WorkspaceActionsMenu({
  workspace,
  threadCount,
  onEdit,
  onManageMembers,
  onNewThread,
}: {
  workspace: Workspace;
  threadCount: number;
  onEdit: () => void;
  onManageMembers: () => void;
  onNewThread: () => void;
}) {
  const [open, setOpen] = useState(false);
  const trigger = useRef<HTMLButtonElement>(null);
  const menu = useRef<HTMLDivElement>(null);
  useAnchoredOverlay(open, trigger, menu, { minWidth: 196, alignEnd: true });

  useEffect(() => {
    if (!open) return;
    const outside = (event: Event) => {
      const target = event.target as Node;
      if (menu.current?.contains(target) || trigger.current?.contains(target))
        return;
      setOpen(false);
    };
    const close = () => setOpen(false);
    document.addEventListener("pointerdown", outside);
    window.addEventListener("scroll", close, true);
    window.addEventListener("resize", close);
    return () => {
      document.removeEventListener("pointerdown", outside);
      window.removeEventListener("scroll", close, true);
      window.removeEventListener("resize", close);
    };
  }, [open]);

  return (
    <>
      <button
        ref={trigger}
        type="button"
        className={views.convMiniBtn}
        aria-label={t(
          `${workspace.name} 工作空间操作`,
          `Actions for workspace ${workspace.name}`,
        )}
        aria-haspopup="menu"
        aria-expanded={open}
        data-testid={`ws-menu-btn-${workspace.id}`}
        onClick={() => setOpen((v) => !v)}
      >
        <Icon name="more" size={14} />
      </button>
      {open &&
        createPortal(
          <div
            ref={menu}
            role="menu"
            className={cx("thread-menu")}
            aria-label={t(
              `${workspace.name} 操作菜单`,
              `${workspace.name} menu`,
            )}
          >
            <div
              style={{
                padding: "5px 10px 6px",
                fontSize: 11,
                color: "var(--ink-muted)",
                borderBottom: "1px solid var(--hairline)",
                marginBottom: 4,
              }}
            >
              {t(`${threadCount} 个会话`, `${threadCount} conversations`)}
            </div>
            <button
              type="button"
              role="menuitem"
              onClick={() => {
                setOpen(false);
                onEdit();
              }}
            >
              <Icon name="edit" size={13} />
              <span>{t("编辑工作空间", "Edit workspace")}</span>
            </button>
            <button
              type="button"
              role="menuitem"
              onClick={() => {
                setOpen(false);
                onManageMembers();
              }}
            >
              <Icon name="users" size={13} />
              <span>{t("管理成员", "Manage members")}</span>
            </button>
            <button
              type="button"
              role="menuitem"
              style={{ color: "var(--prism-jade)" }}
              onClick={() => {
                setOpen(false);
                onNewThread();
              }}
            >
              <Icon name="folderPlus" size={13} />
              <span>
                {t("在这个工作空间新增会话", "New conversation here")}
              </span>
            </button>
          </div>,
          document.body,
        )}
    </>
  );
}

function ThreadMenu({
  thread,
  session,
  onEdit,
  onRename,
  onToggleUnread,
  onDelete,
}: {
  thread: Thread;
  session: string;
  onEdit: () => void;
  onRename: () => void;
  onToggleUnread: () => void;
  onDelete: () => void;
}) {
  const [open, setOpen] = useState(false);
  const trigger = useRef<HTMLButtonElement>(null);
  const menu = useRef<HTMLDivElement>(null);
  useAnchoredOverlay(open, trigger, menu, { minWidth: 158, alignEnd: true });
  const dismiss = (refocus: boolean) => {
    setOpen(false);
    if (refocus) trigger.current?.focus({ preventScroll: true });
  };
  const choose = (action: () => void) => {
    dismiss(true);
    action();
  };
  useEffect(() => {
    setOpen(false);
  }, [session]);
  useLayoutEffect(() => {
    if (open)
      menu.current
        ?.querySelector<HTMLElement>('[role="menuitem"]')
        ?.focus({ preventScroll: true });
  }, [open]);
  useEffect(() => {
    if (!open) return;
    const outside = (event: Event) => {
      const target = event.target as Node;
      if (menu.current?.contains(target) || trigger.current?.contains(target))
        return;
      setOpen(false);
    };
    const close = (event: Event) => {
      if (event.target !== menu.current) setOpen(false);
    };
    document.addEventListener("pointerdown", outside);
    document.addEventListener("focusin", outside);
    window.addEventListener("scroll", close, true);
    window.addEventListener("resize", close);
    return () => {
      document.removeEventListener("pointerdown", outside);
      document.removeEventListener("focusin", outside);
      window.removeEventListener("scroll", close, true);
      window.removeEventListener("resize", close);
    };
  }, [open]);

  return (
    <div className={cx("thread-actions")}>
      <button
        ref={trigger}
        type="button"
        className={`${cx("icon-button small thread-more")} ${views.convRowMore}`}
        aria-label={t(
          `更多会话操作：${thread.title}`,
          `More actions for conversation: ${thread.title}`,
        )}
        aria-haspopup="menu"
        aria-expanded={open}
        onClick={() => setOpen((current) => !current)}
        onKeyDown={(event) => {
          if (event.key === "Escape" && open) {
            event.preventDefault();
            event.stopPropagation();
            dismiss(true);
          }
        }}
      >
        <Icon name="more" size={15} />
      </button>
      {open &&
        createPortal(
          <div
            ref={menu}
            role="menu"
            aria-label={t(
              `${thread.title} 的会话操作`,
              `Actions for ${thread.title}`,
            )}
            className={cx("thread-menu")}
            onKeyDown={(event) => {
              if (event.key === "Escape") {
                event.preventDefault();
                event.stopPropagation();
                dismiss(true);
                return;
              }
              if (!["ArrowDown", "ArrowUp", "Home", "End"].includes(event.key))
                return;
              event.preventDefault();
              const items = [
                ...(menu.current?.querySelectorAll<HTMLElement>(
                  '[role="menuitem"]',
                ) ?? []),
              ];
              const at = items.indexOf(document.activeElement as HTMLElement);
              const next =
                event.key === "Home"
                  ? 0
                  : event.key === "End"
                    ? items.length - 1
                    : (at + (event.key === "ArrowUp" ? -1 : 1) + items.length) %
                      items.length;
              items[next]?.focus();
            }}
          >
            <button
              type="button"
              role="menuitem"
              onClick={() => choose(onToggleUnread)}
            >
              {thread.unread ? (
                <Icon name="check" size={13} />
              ) : (
                <span className={views.convMenuUnreadDot} aria-hidden="true" />
              )}
              <span>
                {thread.unread
                  ? t("标为已读", "Mark as read")
                  : t("标为未读", "Mark as unread")}
              </span>
            </button>
            <button
              type="button"
              role="menuitem"
              onClick={() => choose(onEdit)}
            >
              <Icon name="edit" size={13} />
              <span>{t("编辑", "Edit")}</span>
            </button>
            <button
              type="button"
              role="menuitem"
              onClick={() => choose(onRename)}
            >
              <Icon name="edit" size={13} />
              <span>{t("重命名", "Rename")}</span>
            </button>
            <button
              type="button"
              role="menuitem"
              className={cx("danger")}
              onClick={() => choose(onDelete)}
            >
              <Icon name="trash" size={13} />
              <span>{t("删除", "Delete")}</span>
            </button>
          </div>,
          document.body,
        )}
    </div>
  );
}
