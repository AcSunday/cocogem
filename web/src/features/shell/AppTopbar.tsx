import type { MouseEvent } from "react";
import { BrandLogo } from "../../components/ui/BrandLogo";
import { Icon, RunSpinner } from "../../components/ui/Icon";
import { t, useLanguage } from "../../lib/i18n";
import shell from "../../styles/prism-shell.module.css";
import { SlidingTabs } from "./MotionPrimitives";

export type PrismDeck =
  "home" | "conversation" | "tasks" | "studio" | "insights";

export function AppTopbar({
  deck,
  onDeck,
  resolvedAppearance,
  onToggleAppearance,
  onOpenPalette,
  notifOpen,
  onToggleNotif,
  unreadNotifCount,
  pendingGateCount = 0,
  pendingAcceptCount = 0,
  runningThreadCount = 0,
}: {
  deck: PrismDeck;
  onDeck: (next: PrismDeck) => void;
  resolvedAppearance: "dark" | "light";
  onToggleAppearance: (event: MouseEvent<HTMLButtonElement>) => void;
  onOpenPalette: () => void;
  notifOpen: boolean;
  onToggleNotif: () => void;
  unreadNotifCount: number;
  pendingGateCount?: number;
  pendingAcceptCount?: number;
  runningThreadCount?: number;
}) {
  useLanguage();
  return (
    <header className={shell.topbar} data-tauri-drag-region>
      <div className={shell.topbarLeft} data-tauri-drag-region>
        <button
          type="button"
          className={shell.brandBtn}
          onClick={() => onDeck("home")}
          aria-label={t("Cocogem 首页", "Cocogem home")}
        >
          <BrandLogo size={22} />
          <span className={shell.brandWord}>Cocogem</span>
        </button>
      </div>

      <nav
        className={shell.topbarNav}
        aria-label={t("主视图导航", "Primary navigation")}
        data-tauri-drag-region
      >
        <SlidingTabs<PrismDeck>
          ariaLabel={t("切换工作视图", "Switch view")}
          value={deck}
          onChange={onDeck}
          items={[
            {
              id: "home",
              label: t("总览", "Overview"),
              icon: <Icon name="home" size={14} />,
            },
            {
              id: "conversation",
              label: t("会话", "Conversations"),
              icon:
                runningThreadCount > 0 ? (
                  <RunSpinner size={13} />
                ) : (
                  <Icon name="chat" size={14} />
                ),
              badge: pendingGateCount,
            },
            {
              id: "tasks",
              label: t("任务", "Tasks"),
              icon: <Icon name="tasks" size={14} />,
              badge: pendingAcceptCount,
            },
            {
              id: "studio",
              label: t("研发室", "Studio"),
              icon: <Icon name="studio" size={16} />,
            },
            {
              id: "insights",
              label: t("洞察", "Insights"),
              icon: <Icon name="usage" size={14} />,
            },
          ]}
        />
      </nav>

      <div className={shell.topbarRight} data-tauri-drag-region>
        <button
          type="button"
          className={shell.iconBtn}
          aria-label={t("快速跳转", "Quick jump")}
          onClick={onOpenPalette}
        >
          <Icon name="search" size={14} />
          <span className={`${shell.kbd} ${shell.kbdHint}`}>⌘K</span>
        </button>
        <button
          type="button"
          className={`${shell.iconBtn} ${shell.iconBtnSquare}`}
          aria-label={
            resolvedAppearance === "dark"
              ? t("切换为浅色模式", "Switch to light mode")
              : t("切换为深色模式", "Switch to dark mode")
          }
          onClick={onToggleAppearance}
        >
          <Icon
            name={resolvedAppearance === "dark" ? "sun" : "moon"}
            size={15}
          />
        </button>
        <button
          type="button"
          className={`${shell.iconBtn} ${shell.iconBtnSquare} ${notifOpen ? shell.iconBtnActive : ""}`}
          aria-label={t("打开通知中心", "Open notifications")}
          aria-expanded={notifOpen}
          data-testid="notif-bell-btn"
          onClick={onToggleNotif}
        >
          <Icon name="bell" size={15} />
          {unreadNotifCount > 0 && (
            <span
              className={shell.bellBadge}
              aria-label={t(
                `${unreadNotifCount} 条未读通知`,
                `${unreadNotifCount} unread notifications`,
              )}
            >
              {unreadNotifCount > 9 ? "9+" : unreadNotifCount}
            </span>
          )}
        </button>
      </div>
    </header>
  );
}
