import { useState, type CSSProperties } from "react";
import type { Notification } from "../../api/notifications";
import { GemIcon, Icon } from "../../components/ui/Icon";
import { isEnglish, t, useLanguage } from "../../lib/i18n";
import shell from "../../styles/prism-shell.module.css";
import { SlidingTabs } from "./MotionPrimitives";

type StaggerStyle = CSSProperties & { "--i": number };

// Translate system copy only. User-authored titles and previews stay intact.
const translations: Record<string, string> = {
  会话: "Conversation",
  任务: "Task",
  权限: "Permission",
  会话有新回复: "New reply",
  已验收并凝结宝石: "Accepted & crystallized gem",
  成果反馈已更新: "Feedback updated",
  会话未能完成: "Reply interrupted",
  任务已交付: "Task delivered",
  任务验收已通过: "Task accepted",
  任务需要你处理: "Task needs your attention",
  交付需要核对: "Check this delivery",
  "已保留成果，请核对后再继续":
    "Your work is saved. Check the result before continuing.",
  "必要检查未通过，已保留改动":
    "Required checks failed. Changes are preserved.",
  暂时无法安排独立复核: "An independent review could not be scheduled.",
  独立验证的证据还不完整: "Independent verification is incomplete.",
  "推送结果不明，请先核对远端分支":
    "Push unconfirmed. Check the remote branch first.",
  "检查等待超时，请核对 PR": "Checks timed out. Review the PR.",
  自动处理已暂停: "Automatic work paused",
  验收未通过: "Review failed",
  "已验收，正在处理后续操作": "Accepted, finishing up",
  "已验收，合并待确认": "Accepted, check the merge",
  已验收并合并: "Accepted and merged",
  "已验收，本地更改待确认": "Accepted, check local changes",
  已验收并应用本地更改: "Accepted and applied locally",
  需要你决定: "Decision needed",
  需要你确认权限: "Permission needed",
  查看回复: "View reply",
  查看成果: "View result",
  查看问题: "View question",
  查看请求: "Review request",
  查看原因: "View reason",
  查看任务: "View task",
  请核对本次操作和访问范围: "Check the action and access scope.",
  "涉及敏感位置，请确认是否允许本次访问":
    "Review this request to access a sensitive location.",
  "成员额度已用完，可改派或稍后重试":
    "The member is out of quota. Reassign or retry later.",
  "执行中断，请先确认已完成的操作再继续":
    "Work was interrupted. Check completed actions before continuing.",
  "执行超时，可缩小范围或重试": "Work timed out. Narrow the scope or retry.",
  "未收到完整结果，请检查后重试":
    "The result is incomplete. Check it before retrying.",
  "本次未能完成，请查看原因再重试":
    "Work stopped. Check the cause before retrying.",
  "已用完自动继续次数，请确认是否调整额度":
    "No automatic attempts remain. Review the limit.",
  "已达到修复次数上限，请确认是否继续":
    "The repair limit was reached. Decide whether to continue.",
  "多次尝试没有新进展，请检查范围或补充信息":
    "Several attempts made no progress. Review the scope or add context.",
  请核对远端合并状态后再继续:
    "Check the remote merge status before continuing.",
  请核对本地更改和提交记录后再继续:
    "Check local changes and commits before continuing.",
};

function systemLabel(item: Notification, label: string) {
  return item.event_type && isEnglish() && Object.hasOwn(translations, label)
    ? translations[label]
    : label;
}

function notificationDetail(item: Notification) {
  if (!isEnglish() || item.kind !== "warn" || !item.event_type)
    return item.detail;
  const parts = item.detail.split(" · ");
  const advice = parts.pop() ?? "";
  if (item.event_type === "question_opened") {
    parts.push(advice.replace(/^建议选择 /, "Suggested choice · "));
  } else {
    parts.push(systemLabel(item, advice));
  }
  return parts.join(" · ");
}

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
            <span
              style={{ color: "var(--prism-jade)", display: "inline-flex" }}
            >
              <Icon name="bell" size={16} />
            </span>
            <h3 className={shell.drawerTitle}>
              {t("通知中心", "Notifications")}
            </h3>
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
                  "会话回复、任务成果和需要你决定的事项会出现在这里",
                  "Replies, task results, and decisions appear here",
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
                        {systemLabel(item, item.title)}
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
                    {(item.detail || item.target?.local_only) && (
                      <div
                        style={{
                          fontSize: 12,
                          color: "var(--ink-secondary)",
                          lineHeight: 1.48,
                          overflowWrap: "anywhere",
                        }}
                      >
                        {[
                          notificationDetail(item),
                          item.target?.local_only &&
                            t("仅本地，未提 PR", "Local only, no PR"),
                        ]
                          .filter(Boolean)
                          .join(" · ")}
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
                          {systemLabel(item, item.source)}
                          {item.previous && (
                            <strong> {t("历史版本", "Earlier version")}</strong>
                          )}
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
                            {item.previous
                              ? t("查看当前任务", "View current task")
                              : systemLabel(item, item.action_label ?? "") ||
                                t("前往查看", "Open")}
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
