import { useState, type CSSProperties } from "react";
import type { Notification } from "../../api/notifications";
import { GemIcon, Icon } from "../../components/ui/Icon";
import { t, useLanguage } from "../../lib/i18n";
import shell from "../../styles/prism-shell.module.css";
import { SlidingTabs } from "./MotionPrimitives";

type StaggerStyle = CSSProperties & { "--i": number };

function formatShortTime(iso: string): string {
  if (!iso) return "";
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return iso.slice(11, 16);
  const now = new Date();
  const sameDay =
    date.getFullYear() === now.getFullYear() &&
    date.getMonth() === now.getMonth() &&
    date.getDate() === now.getDate();
  const hh = String(date.getHours()).padStart(2, "0");
  const mm = String(date.getMinutes()).padStart(2, "0");
  if (sameDay) return `${hh}:${mm}`;
  return `${date.getMonth() + 1}/${date.getDate()} ${hh}:${mm}`;
}

function KindBadge({ kind }: { kind: string }) {
  if (kind === "gem") {
    return (
      <span
        className={`${shell.notifIcon} ${shell.notifIconGem}`}
        aria-hidden="true"
      >
        <GemIcon size={15} color="emerald" />
      </span>
    );
  }
  const cls =
    kind === "ok"
      ? `${shell.notifIcon} ${shell.notifIconOk}`
      : kind === "warn"
        ? `${shell.notifIcon} ${shell.notifIconWarn}`
        : kind === "cat"
          ? `${shell.notifIcon} ${shell.notifIconCat}`
          : shell.notifIcon;
  const icon =
    kind === "warn"
      ? "shield"
      : kind === "ok"
        ? "check"
        : kind === "cat"
          ? "heartFilled"
          : "bell";
  return (
    <span className={cls} aria-hidden="true">
      <Icon name={icon} size={14} />
    </span>
  );
}

export function NotificationDrawer({
  open,
  items,
  unreadCount,
  onClose,
  onMarkRead,
  onMarkAllRead,
  onClearAll,
  onAction,
}: {
  open: boolean;
  items: Notification[];
  unreadCount: number;
  onClose: () => void;
  onMarkRead: (id: string) => void;
  onMarkAllRead: () => void;
  onClearAll: () => void;
  onAction: (item: Notification) => void;
}) {
  useLanguage();
  const [filter, setFilter] = useState<"all" | "unread">("all");
  if (!open) return null;

  const visible = filter === "unread" ? items.filter((n) => !n.read) : items;

  return (
    <div className={shell.drawerOverlay}>
      <button
        type="button"
        className={shell.drawerBackdrop}
        aria-label={t("关闭通知侧栏", "Close notifications")}
        onClick={onClose}
      />
      <aside
        className={shell.drawerPanel}
        aria-label={t("通知中心", "Notification center")}
        data-testid="notification-drawer"
      >
        <div className={shell.drawerHeader}>
          <div className={shell.drawerTitleWrap}>
            <span style={{ color: "var(--prism-jade)", display: "inline-flex" }}>
              <Icon name="bell" size={16} />
            </span>
            <h3 className={shell.drawerTitle}>{t("通知中心", "Notifications")}</h3>
            {unreadCount > 0 && (
              <span className={`${shell.drawerCountPill} tabular`}>
                {t(`${unreadCount} 未读`, `${unreadCount} unread`)}
              </span>
            )}
          </div>
          <div style={{ display: "flex", alignItems: "center", gap: 6 }}>
            <button
              type="button"
              className={`${shell.iconBtn} ${shell.iconBtnSquare}`}
              title={t("全部标记已读", "Mark all read")}
              aria-label={t("全部标记已读", "Mark all read")}
              disabled={unreadCount === 0}
              onClick={onMarkAllRead}
            >
              <Icon name="checkAll" size={14} />
            </button>
            <button
              type="button"
              className={`${shell.iconBtn} ${shell.iconBtnSquare}`}
              title={t("清空通知", "Clear notifications")}
              aria-label={t("清空通知", "Clear notifications")}
              disabled={items.length === 0}
              onClick={onClearAll}
            >
              <Icon name="trash" size={14} />
            </button>
            <button
              type="button"
              className={`${shell.iconBtn} ${shell.iconBtnSquare}`}
              aria-label={t("关闭通知中心", "Close notification center")}
              onClick={onClose}
            >
              <Icon name="close" size={14} />
            </button>
          </div>
        </div>

        <div className={shell.drawerFilterBar}>
          <SlidingTabs<"all" | "unread">
            compact
            ariaLabel={t("通知筛选", "Filter notifications")}
            value={filter}
            onChange={setFilter}
            items={[
              {
                id: "all",
                label: t(`全部 (${items.length})`, `All (${items.length})`),
              },
              {
                id: "unread",
                label: t(`未读 (${unreadCount})`, `Unread (${unreadCount})`),
              },
            ]}
          />
          {unreadCount > 0 && (
            <button
              type="button"
              className={shell.notifActionBtn}
              onClick={onMarkAllRead}
            >
              {t("全部已读", "Mark all read")}
            </button>
          )}
        </div>

        <div className={shell.drawerBody}>
          {visible.length === 0 ? (
            <div className={shell.drawerEmpty}>
              <Icon name="bell" size={24} />
              <div style={{ fontSize: 13 }}>
                {filter === "unread"
                  ? t("没有未读通知", "No unread notifications")
                  : t("暂时没有通知记录", "No notifications yet")}
              </div>
              <div style={{ fontSize: 11.5 }}>
                {t(
                  "权限审批、运行完成、任务验收与猫猫互动都会汇总在这里",
                  "Approvals, finished runs, acceptances, and cat interactions appear here",
                )}
              </div>
            </div>
          ) : (
            visible.map((item, idx) => {
              const hasAction = Boolean(
                item.thread_id || item.task_id || item.workspace_id,
              );
              const staggerStyle: StaggerStyle = { "--i": Math.min(idx, 6) };
              return (
                <div
                  key={item.id}
                  role="article"
                  className={`${shell.notifCard} ${!item.read ? shell.notifCardUnread : ""} cg-stagger`}
                  style={staggerStyle}
                  onClick={() => {
                    if (!item.read) onMarkRead(item.id);
                  }}
                >
                  <KindBadge kind={item.kind} />
                  <div
                    style={{
                      minWidth: 0,
                      flex: 1,
                      display: "flex",
                      flexDirection: "column",
                      gap: 4,
                    }}
                  >
                    <div
                      style={{
                        display: "flex",
                        alignItems: "flex-start",
                        justifyContent: "space-between",
                        gap: 8,
                      }}
                    >
                      <div
                        style={{
                          fontSize: 13,
                          fontWeight: 600,
                          lineHeight: 1.38,
                        }}
                      >
                        {!item.read && (
                          <span
                            className={shell.notifDot}
                            aria-label={t("未读", "Unread")}
                          />
                        )}
                        {item.title}
                      </div>
                      <span
                        className="tabular"
                        style={{
                          fontSize: 10.5,
                          fontFamily: "var(--font-prism-mono)",
                          color: "var(--ink-muted)",
                          flexShrink: 0,
                        }}
                      >
                        {formatShortTime(item.created_at)}
                      </span>
                    </div>
                    {item.detail && (
                      <div
                        style={{
                          fontSize: 12,
                          color: "var(--ink-secondary)",
                          lineHeight: 1.48,
                          overflowWrap: "anywhere",
                        }}
                      >
                        {item.detail}
                      </div>
                    )}
                    {(item.source || hasAction) && (
                      <div
                        style={{
                          marginTop: 4,
                          display: "flex",
                          alignItems: "center",
                          justifyContent: "space-between",
                          gap: 8,
                        }}
                      >
                        <span
                          style={{
                            fontSize: 11,
                            color: "var(--ink-muted)",
                            fontFamily: "var(--font-prism-mono)",
                          }}
                        >
                          {item.source}
                        </span>
                        {hasAction && (
                          <button
                            type="button"
                            className={shell.notifActionBtn}
                            onClick={(e) => {
                              e.stopPropagation();
                              onAction(item);
                            }}
                          >
                            {item.action_label || t("前往查看", "Open")}
                            <Icon name="arrowRight" size={11} />
                          </button>
                        )}
                      </div>
                    )}
                  </div>
                </div>
              );
            })
          )}
        </div>
      </aside>
    </div>
  );
}
