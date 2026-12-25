import { useMemo, useState } from "react";
import type { Thread, Workspace } from "../../api/client";
import { Icon } from "../../components/ui/Icon";
import { t, useLanguage } from "../../lib/i18n";
import shell from "../../styles/prism-shell.module.css";
import type { PrismDeck } from "./AppTopbar";

export function CommandPalette({
  open,
  workspaces,
  threadsByWorkspace,
  onClose,
  onSelectDeck,
  onSelectWorkspace,
  onSelectThread,
}: {
  open: boolean;
  workspaces: Workspace[];
  threadsByWorkspace: Record<string, Thread[]>;
  onClose: () => void;
  onSelectDeck: (deck: PrismDeck, insightsTab?: "usage" | "learning" | "settings") => void;
  onSelectWorkspace: (workspaceID: string) => void;
  onSelectThread: (workspaceID: string, threadID: string) => void;
}) {
  useLanguage();
  const [query, setQuery] = useState("");

  const items = useMemo(() => {
    const q = query.trim().toLowerCase();
    const list: {
      id: string;
      group: string;
      label: string;
      sub: string;
      icon: "home" | "chat" | "tasks" | "sparkles" | "usage" | "settings" | "folder";
      action: () => void;
    }[] = [
      {
        id: "nav-home",
        group: t("视图", "View"),
        label: t("总览 · 项目首页", "Overview · Home"),
        sub: t("把问题交给一个团队。", "Bring a question to a team."),
        icon: "home",
        action: () => onSelectDeck("home"),
      },
      {
        id: "nav-conv",
        group: t("视图", "View"),
        label: t("会话", "Conversations"),
        sub: t("按工作空间分组的协作会话", "Threads grouped by workspace"),
        icon: "chat",
        action: () => onSelectDeck("conversation"),
      },
      {
        id: "nav-tasks",
        group: t("视图", "View"),
        label: t("持久任务", "Tasks"),
        sub: t("跨项目任务与预算控制台", "Cross-project tasks and budgets"),
        icon: "tasks",
        action: () => onSelectDeck("tasks"),
      },
      {
        id: "nav-studio",
        group: t("视图", "View"),
        label: t("猫猫研发室", "Cat Lab"),
        sub: t("实时像素团队与工位状态", "Live pixel team and stations"),
        icon: "sparkles",
        action: () => onSelectDeck("studio"),
      },
      {
        id: "nav-usage",
        group: t("洞察", "Insights"),
        label: t("洞察 · 用量 Tokens", "Insights · Usage"),
        sub: t("缓存命中率与模型分布", "Cache hit rate and model usage"),
        icon: "usage",
        action: () => onSelectDeck("insights", "usage"),
      },
      {
        id: "nav-learning",
        group: t("洞察", "Insights"),
        label: t("洞察 · 越用越好", "Insights · Learning"),
        sub: t("长期记忆与偏好条目", "Long-term memory and habits"),
        icon: "sparkles",
        action: () => onSelectDeck("insights", "learning"),
      },
      {
        id: "nav-settings",
        group: t("洞察", "Insights"),
        label: t("洞察 · 设置", "Insights · Settings"),
        sub: t("成员、权限、技能、外观与回收站", "Members, permissions, skills, appearance"),
        icon: "settings",
        action: () => onSelectDeck("insights", "settings"),
      },
      ...workspaces.map((ws) => ({
        id: `ws-${ws.id}`,
        group: t("工作空间", "Workspace"),
        label: ws.name,
        sub: ws.root || ws.description || "",
        icon: "folder" as const,
        action: () => {
          onSelectWorkspace(ws.id);
          onSelectDeck("home");
        },
      })),
      ...workspaces.flatMap((ws) =>
        (threadsByWorkspace[ws.id] ?? []).map((th) => ({
          id: `th-${th.id}`,
          group: t("会话", "Thread"),
          label: th.title,
          sub: ws.name,
          icon: "chat" as const,
          action: () => onSelectThread(ws.id, th.id),
        })),
      ),
    ];
    if (!q) return list;
    return list.filter(
      (item) =>
        item.label.toLowerCase().includes(q) ||
        item.sub.toLowerCase().includes(q) ||
        item.group.toLowerCase().includes(q),
    );
  }, [query, workspaces, threadsByWorkspace, onSelectDeck, onSelectWorkspace, onSelectThread]);

  if (!open) return null;

  return (
    <div className={shell.paletteOverlay}>
      <button
        type="button"
        className={shell.paletteBackdrop}
        aria-label={t("关闭快速跳转", "Close quick jump")}
        onClick={onClose}
      />
      <div
        role="dialog"
        aria-label={t("快速跳转", "Quick jump")}
        className={shell.paletteDialog}
      >
        <div className={shell.paletteSearchRow}>
          <Icon name="search" size={16} />
          <input
            autoFocus
            className={shell.paletteInput}
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Escape") onClose();
            }}
            placeholder={t(
              "搜索工作空间、会话或视图…",
              "Search workspaces, threads, or views…",
            )}
          />
          <span className={shell.kbd}>ESC</span>
        </div>
        <div className={shell.paletteList}>
          {items.length === 0 ? (
            <div
              style={{
                padding: "28px 16px",
                textAlign: "center",
                color: "var(--ink-muted)",
                fontSize: 13,
              }}
            >
              {t("没有找到匹配项", "No matching results")}
            </div>
          ) : (
            items.map((item) => (
              <button
                key={item.id}
                type="button"
                className={shell.paletteItem}
                onClick={() => {
                  item.action();
                  onClose();
                  setQuery("");
                }}
              >
                <Icon name={item.icon} size={15} />
                <div style={{ minWidth: 0, flex: 1 }}>
                  <div
                    style={{
                      fontSize: 13.5,
                      fontWeight: 500,
                      overflow: "hidden",
                      textOverflow: "ellipsis",
                      whiteSpace: "nowrap",
                    }}
                  >
                    {item.label}
                  </div>
                  {item.sub && (
                    <div
                      style={{
                        fontSize: 11.5,
                        color: "var(--ink-muted)",
                        overflow: "hidden",
                        textOverflow: "ellipsis",
                        whiteSpace: "nowrap",
                      }}
                    >
                      {item.sub}
                    </div>
                  )}
                </div>
                <span
                  style={{
                    fontSize: 10.5,
                    color: "var(--ink-muted)",
                    fontFamily: "var(--font-prism-mono)",
                  }}
                >
                  {item.group}
                </span>
              </button>
            ))
          )}
        </div>
      </div>
    </div>
  );
}
