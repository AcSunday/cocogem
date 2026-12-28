import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import type { Thread, Workspace } from "../../api/client";
import { Icon } from "../../components/ui/Icon";
import { t, useLanguage } from "../../lib/i18n";
import shell from "../../styles/prism-shell.module.css";
import { formatRelativeTime } from "../../lib/presentation";
import { workspaceLabel, workspaceAccent } from "../../lib/workspaceLabel";
import type { PrismDeck } from "./AppTopbar";

export function CommandPalette({
  open,
  workspaces,
  threadsByWorkspace,
  tasks = [],
  onSelectTask,
  onClose,
  onSelectDeck,
  onSelectWorkspace,
  onSelectThread,
}: {
  open: boolean;
  tasks?: { id: string; workspaceID: string; title: string }[];
  onSelectTask?: (workspaceID: string, id: string) => void;
  workspaces: Workspace[];
  threadsByWorkspace: Record<string, Thread[]>;
  onClose: () => void;
  onSelectDeck: (
    deck: PrismDeck,
    insightsTab?: "usage" | "learning" | "settings",
  ) => void;
  onSelectWorkspace: (workspaceID: string) => void;
  onSelectThread: (workspaceID: string, threadID: string) => void;
}) {
  useLanguage();
  const [query, setQuery] = useState("");
  const [activeIndex, setActiveIndex] = useState(-1);
  const itemRefs = useRef<(HTMLButtonElement | null)[]>([]);

  useEffect(() => {
    if (!open) {
      setQuery("");
      setActiveIndex(-1);
    }
  }, [open]);

  const items = useMemo(() => {
    const q = query.trim().toLowerCase();
    const list: {
      id: string;
      group: string;
      label: string;
      sub: string;
      keywords?: string;
      icon: ReactNode;
      action: () => void;
    }[] = [
      {
        id: "nav-home",
        group: t("视图", "View"),
        label: t("总览 · 项目首页", "Overview · Home"),
        sub: t("把问题交给一个团队。", "Bring a question to a team."),
        icon: <Icon name="home" size={15} />,
        action: () => onSelectDeck("home"),
      },
      {
        id: "nav-conv",
        group: t("视图", "View"),
        label: t("会话", "Conversations"),
        sub: t("按工作空间分组的协作会话", "Threads grouped by workspace"),
        icon: <Icon name="chat" size={15} />,
        action: () => onSelectDeck("conversation"),
      },
      {
        id: "nav-studio",
        group: t("视图", "View"),
        label: t("猫猫研发室", "Cat Lab"),
        sub: t("实时像素团队与 A2A 光轨", "Live pixel team and stations"),
        icon: <Icon name="studio" size={15} />,
        action: () => onSelectDeck("studio"),
      },
      {
        id: "nav-tasks",
        group: t("视图", "View"),
        label: t("持久任务清单", "Persistent tasks"),
        sub: t(
          tasks.length + " 个跨项目任务",
          tasks.length + " tasks across workspaces",
        ),
        icon: <Icon name="tasks" size={15} />,
        action: () => onSelectDeck("tasks"),
      },
      {
        id: "nav-usage",
        group: t("洞察", "Insights"),
        label: t(
          "洞察 · 用量 / 越用越好 / 设置",
          "Insights · Usage / Learning / Settings",
        ),
        sub: t("Tokens 图表与长期记忆", "Token charts and long-term memory"),
        icon: <Icon name="usage" size={15} />,
        action: () => onSelectDeck("insights", "usage"),
      },
      {
        id: "nav-learning",
        group: t("洞察", "Insights"),
        label: t("洞察 · 越用越好", "Insights · Learning"),
        sub: t("长期记忆与偏好条目", "Long-term memory and habits"),
        icon: <Icon name="sparkles" size={15} />,
        action: () => onSelectDeck("insights", "learning"),
      },
      {
        id: "nav-settings",
        group: t("洞察", "Insights"),
        label: t("洞察 · 设置", "Insights · Settings"),
        sub: t(
          "成员、权限、技能、外观与回收站",
          "Members, permissions, skills, appearance",
        ),
        icon: <Icon name="settings" size={15} />,
        action: () => onSelectDeck("insights", "settings"),
      },
      ...workspaces.map((ws, idx) => {
        const accent = workspaceAccent(idx);
        return {
          id: `ws-${ws.id}`,
          group: t("工作空间", "Workspace"),
          label: ws.name,
          sub: workspaceLabel(ws),
          icon: (
            <span
              className="cg-ws-dot"
              style={{ background: accent, color: accent }}
            />
          ),
          action: () => {
            onSelectWorkspace(ws.id);
          },
        };
      }),
      ...workspaces.flatMap((ws) =>
        (threadsByWorkspace[ws.id] ?? []).map((th) => ({
          id: `th-${th.id}`,
          group: t("会话", "Thread"),
          label: th.title,
          keywords: ws.name,
          sub: formatRelativeTime(th.updated_at),
          icon: <Icon name="chat" size={15} />,
          action: () => onSelectThread(ws.id, th.id),
        })),
      ),
      ...tasks.map((task) => ({
        id: "task-" + task.id,
        group: t("任务", "Tasks"),
        label: task.title,
        sub: workspaces.find((ws) => ws.id === task.workspaceID)?.name ?? "",
        icon: <Icon name="tasks" size={15} />,
        action: () => onSelectTask?.(task.workspaceID, task.id),
      })),
    ];
    if (!q)
      return list.filter(
        (item) =>
          !["nav-conv", "nav-learning", "nav-settings"].includes(item.id),
      );
    return list.filter(
      (item) =>
        item.label.toLowerCase().includes(q) ||
        item.sub.toLowerCase().includes(q) ||
        item.group.toLowerCase().includes(q) ||
        item.keywords?.toLowerCase().includes(q),
    );
  }, [
    query,
    tasks,
    onSelectTask,
    workspaces,
    threadsByWorkspace,
    onSelectDeck,
    onSelectWorkspace,
    onSelectThread,
  ]);

  if (!open) return null;

  const safeIndex =
    items.length > 0 ? Math.min(activeIndex, items.length - 1) : -1;

  const scrollToIndex = (index: number) => {
    itemRefs.current[index]?.scrollIntoView?.({ block: "nearest" });
  };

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
          <span style={{ color: "var(--ink-muted)", display: "inline-flex" }}>
            <Icon name="search" size={16} />
          </span>
          <input
            aria-label={t("快速跳转", "Quick jump")}
            autoFocus
            className={shell.paletteInput}
            value={query}
            onChange={(e) => {
              setQuery(e.target.value);
              setActiveIndex(0);
            }}
            onKeyDown={(e) => {
              if (e.nativeEvent.isComposing) return;
              if (e.key === "Escape") {
                e.preventDefault();
                onClose();
                return;
              }
              if (e.key === "ArrowDown") {
                e.preventDefault();
                if (items.length === 0) return;
                const next = (safeIndex + 1) % items.length;
                setActiveIndex(next);
                scrollToIndex(next);
                return;
              }
              if (e.key === "ArrowUp") {
                e.preventDefault();
                if (items.length === 0) return;
                const next = safeIndex <= 0 ? items.length - 1 : safeIndex - 1;
                setActiveIndex(next);
                scrollToIndex(next);
                return;
              }
              if (e.key === "Enter" && safeIndex >= 0 && items[safeIndex]) {
                e.preventDefault();
                items[safeIndex].action();
                onClose();
                setQuery("");
              }
            }}
            placeholder={t(
              "搜索工作空间、协作会话、任务或视图…",
              "Search workspaces, conversations, tasks or views…",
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
            items.map((item, idx) => {
              const isActive = idx === safeIndex;
              return (
                <button
                  key={item.id}
                  ref={(el) => {
                    itemRefs.current[idx] = el;
                  }}
                  type="button"
                  data-active={isActive ? "true" : undefined}
                  className={`${shell.paletteItem} ${isActive ? shell.paletteItemActive : ""}`}
                  onMouseEnter={() => setActiveIndex(idx)}
                  onMouseLeave={() => setActiveIndex(query.trim() ? 0 : -1)}
                  onClick={() => {
                    item.action();
                    onClose();
                    setQuery("");
                  }}
                >
                  <span
                    style={{
                      color: "var(--ink-secondary)",
                      display: "inline-flex",
                      alignItems: "center",
                      justifyContent: "center",
                      width: 16,
                      flexShrink: 0,
                    }}
                  >
                    {item.icon}
                  </span>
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
              );
            })
          )}
        </div>
      </div>
    </div>
  );
}
