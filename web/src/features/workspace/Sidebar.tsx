import { Select } from "../../components/ui/Select";
import {
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type PointerEvent as ReactPointerEvent,
  type ReactNode,
} from "react";
import { createPortal } from "react-dom";
import type { Thread, Workspace } from "../../api/client";
import { statusText } from "../../api/client";
import { t, useLanguage } from "../../lib/i18n";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import layout from "../../styles/layout.module.css";
import panels from "../../styles/panels.module.css";
import settings from "../../styles/settings.module.css";
import { formatDateTime, statusIconName } from "../../lib/presentation";
import { useAnchoredOverlay } from "../../lib/overlay";
import { BrandLogo } from "../../components/ui/BrandLogo";
import { Icon } from "../../components/ui/Icon";

const cx = scoped(base, layout, panels, settings);

export function Sidebar({
  open,
  close,
  navigation,
  compact = false,
  workspaces,
  workspaceID,
  workspace,
  threads,
  threadID,
  onWorkspace,
  onHome,
  onThread,
  onNewThread,
  onEditThread,
  onRenameThread,
  onDeleteThread,
  onCreateWorkspace,
  onEditWorkspace,
  onSettings,
}: {
  open: boolean;
  close: () => void;
  navigation?: ReactNode;
  compact?: boolean;
  workspaces: Workspace[];
  workspaceID: string;
  workspace?: Workspace;
  threads: Thread[];
  threadID: string;
  onWorkspace: (id: string) => void;
  onHome: () => void;
  onThread: (id: string) => void;
  onNewThread: () => void;
  onEditThread: (thread: Thread) => void;
  onRenameThread: (thread: Thread) => void;
  onDeleteThread: (thread: Thread) => void;
  onCreateWorkspace: () => void;
  onEditWorkspace: () => void;
  onSettings?: () => void;
}) {
  useLanguage();
  const [filter, setFilter] = useState("");
  const [timeTip, setTimeTip] = useState<{
    label: string;
    top: number;
    left: number;
  }>();
  const query = filter.trim().toLowerCase();
  const shown = threads.filter((thread) =>
    thread.title.toLowerCase().includes(query),
  );
  const chooseThread = (id: string) => {
    setFilter("");
    onThread(id);
  };
  const startThread = () => {
    setFilter("");
    onNewThread();
  };
  useEffect(() => setTimeTip(undefined), [threadID, workspaceID]);
  useEffect(() => {
    if (!timeTip) return;
    const clear = () => setTimeTip(undefined);
    window.addEventListener("pointerdown", clear, true);
    window.addEventListener("keydown", clear, true);
    window.addEventListener("blur", clear);
    return () => {
      window.removeEventListener("pointerdown", clear, true);
      window.removeEventListener("keydown", clear, true);
      window.removeEventListener("blur", clear);
    };
  }, [timeTip]);
  const showTime = (
    event: ReactPointerEvent<HTMLDivElement>,
    updatedAt: string,
  ) => {
    const label = formatDateTime(updatedAt);
    if (!label) {
      setTimeTip(undefined);
      return;
    }
    const rect = event.currentTarget.getBoundingClientRect();
    setTimeTip({
      label: t(`更新于 ${label}`, `Updated ${label}`),
      top: Math.min(Math.max(28, rect.top + rect.height / 2), innerHeight - 28),
      left: Math.min(rect.right + 8, innerWidth - 180),
    });
  };
  return (
    <aside
      className={cx(
        `sidebar ${open ? "open" : ""} ${compact ? "compact" : ""}`,
      )}
      aria-label={t("导航", "Navigation")}
    >
      <div className={cx("sidebar-head")}>
        <a
          className={cx("brand")}
          href="/"
          aria-label="Cocogem"
          title="Cocogem"
          onClick={(event) => {
            event.preventDefault();
            onHome();
          }}
        >
          <span className={cx("brand-mark")}>
            <BrandLogo size={20} />
          </span>
        </a>
        {!compact && (
          <div className={cx("sidebar-controls")}>
            <Select
              id="workspace-switch"
              aria-label={t("切换工作空间", "Switch project")}
              value={workspaceID}
              onChange={(selected) => {
                setFilter("");
                onWorkspace(selected);
              }}
            >
              {!workspaceID && (
                <option value="">{t("选择工作空间", "Select project")}</option>
              )}
              {workspaces.map((ws) => (
                <option key={ws.id} value={ws.id}>
                  {ws.name}
                </option>
              ))}
            </Select>
          </div>
        )}
        <button
          className={cx("icon-button sidebar-close")}
          aria-label={t("关闭导航", "Close navigation")}
          onClick={close}
        >
          <Icon name="close" size={18} />
        </button>
      </div>
      {navigation}
      {!compact && (
        <label className={cx("search")}>
          <Icon name="search" size={14} />
          <input
            aria-label={t("搜索会话", "Search conversations")}
            placeholder={t("搜索会话标题", "Search conversation titles")}
            value={filter}
            onChange={(event) => setFilter(event.target.value)}
          />
        </label>
      )}
      {!compact && (
        <>
          <div className={cx("section-label")}>
            <span className={cx("section-label-title")}>
              {t("会话", "Conversations")}
              <span className={cx("section-count")}>{threads.length}</span>
            </span>
            <button
              type="button"
              className={cx("section-add")}
              aria-label={t("新建会话", "New conversation")}
              title={t("新建会话", "New conversation")}
              onClick={startThread}
              disabled={!workspace}
            >
              <Icon name="plus" size={14} />
            </button>
          </div>
          <nav
            className={cx("thread-list")}
            aria-label={t("会话列表", "Conversation list")}
            onScroll={() => setTimeTip(undefined)}
          >
            {shown.map((thread) => (
              <div
                key={thread.id}
                className={cx(
                  `thread-item ${thread.id === threadID ? "selected" : ""}`,
                )}
                onPointerEnter={(event) => showTime(event, thread.updated_at)}
                onPointerLeave={() => setTimeTip(undefined)}
                onClick={() => setTimeTip(undefined)}
              >
                <button
                  className={cx("thread")}
                  aria-label={thread.title}
                  aria-current={thread.id === threadID ? "page" : undefined}
                  onClick={() => chooseThread(thread.id)}
                >
                  <strong>{thread.title}</strong>
                  <span className={cx("thread-meta")}>
                    <ThreadStatus thread={thread} />
                  </span>
                </button>
                <ThreadMenu
                  thread={thread}
                  session={threadID}
                  onEdit={() => onEditThread(thread)}
                  onRename={() => onRenameThread(thread)}
                  onDelete={() => onDeleteThread(thread)}
                />
              </div>
            ))}
            {!threads.length && (
              <p className={cx("empty-small")}>
                {workspace
                  ? t(
                      "还没有会话，从一个问题开始。",
                      "No conversations yet. Start with a question.",
                    )
                  : t(
                      "创建工作空间后开始。",
                      "Create a project to get started.",
                    )}
              </p>
            )}
            {threads.length > 0 && !shown.length && (
              <p className={cx("empty-small")}>
                {t("没有匹配的会话。", "No matching conversations.")}
              </p>
            )}
          </nav>
        </>
      )}
      <div className={cx("sidebar-footer")}>
        {onSettings && (
          <button
            type="button"
            className={cx("ghost small sidebar-settings")}
            aria-label={t("设置", "Settings")}
            title={t("设置", "Settings")}
            onClick={() => {
              close();
              onSettings();
            }}
          >
            <Icon name="gear" size={15} />
            <span className={cx("nav-label")} aria-hidden="true">
              {t("设置", "Settings")}
            </span>
          </button>
        )}
        {!compact && (
          <>
            <span className={cx("sidebar-footer-spacer")} />
            <button
              type="button"
              className={cx("icon-button small")}
              aria-label={t("创建工作空间", "New project")}
              title={t("创建工作空间", "New project")}
              onClick={onCreateWorkspace}
            >
              <Icon name="plus" size={15} />
            </button>
            <button
              type="button"
              className={cx("icon-button small")}
              aria-label={t("编辑工作空间", "Edit project")}
              title={t("编辑工作空间", "Edit project")}
              disabled={!workspace}
              onClick={onEditWorkspace}
            >
              <Icon name="edit" size={15} />
            </button>
          </>
        )}
      </div>
      {timeTip && (
        <div
          className={cx("thread-time-tip")}
          role="tooltip"
          style={{ top: timeTip.top, left: timeTip.left }}
        >
          {timeTip.label}
        </div>
      )}
    </aside>
  );
}

const activeRunStates = new Set(["queued", "running", "canceling"]);

/** A list snapshot's active run wins; an untouched new thread has no state. */
function threadRunStatus(thread: Thread) {
  if (
    thread.active_run_id &&
    (thread.active_run_status
      ? activeRunStates.has(thread.active_run_status)
      : true)
  )
    return {
      status: thread.active_run_status || "running",
      active: true,
    };
  if (thread.last_run_status)
    return { status: thread.last_run_status, active: false };
  return undefined;
}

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

/** One row's actions; switching conversations drops every stale menu. */
function ThreadMenu({
  thread,
  session,
  onEdit,
  onRename,
  onDelete,
}: {
  thread: Thread;
  session: string;
  onEdit: () => void;
  onRename: () => void;
  onDelete: () => void;
}) {
  const [open, setOpen] = useState(false);
  const trigger = useRef<HTMLButtonElement>(null);
  const menu = useRef<HTMLDivElement>(null);
  useAnchoredOverlay(open, trigger, menu, { minWidth: 152, alignEnd: true });
  const dismiss = (refocus: boolean) => {
    setOpen(false);
    if (refocus) trigger.current?.focus({ preventScroll: true });
  };
  const choose = (action: () => void) => {
    // Focus the trigger first so the dialog restores focus to this row.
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
    // Fixed positioning would detach from the anchor if the list scrolls.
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
        className={cx("icon-button small thread-more")}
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
        <Icon name="more" size={16} />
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
              onClick={() => choose(onEdit)}
            >
              {t("编辑", "Edit")}
            </button>
            <button
              type="button"
              role="menuitem"
              onClick={() => choose(onRename)}
            >
              {t("重命名", "Rename")}
            </button>
            <button
              type="button"
              role="menuitem"
              className={cx("danger")}
              onClick={() => choose(onDelete)}
            >
              {t("删除", "Delete")}
            </button>
          </div>,
          document.body,
        )}
    </div>
  );
}
