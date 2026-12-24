import type { Thread } from "../../api/client";
import { t, useLanguage } from "../../lib/i18n";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import layout from "../../styles/layout.module.css";
import { Icon, type IconName } from "../../components/ui/Icon";

const cx = scoped(base, layout);

export type ProjectView = "home" | "tasks" | "usage" | "learning" | "studio";

export function ProjectRail({
  active,
  pendingPermissions = 0,
  threads = [],
  variant = "sidebar",
  compact = false,
  onHome,
  onTasks,
  onUsage,
  onLearning,
  onStudio,
  onSettings,
}: {
  active: ProjectView;
  pendingPermissions?: number;
  threads?: Thread[];
  variant?: "sidebar" | "tabbar";
  compact?: boolean;
  onHome: () => void;
  onTasks: () => void;
  onUsage: () => void;
  onLearning?: () => void;
  onStudio: () => void;
  onSettings: () => void;
}) {
  useLanguage();
  const attention = new Set(
    threads.flatMap((thread) =>
      thread.task_id && (thread.pending_permissions || thread.open_questions)
        ? [thread.task_id]
        : [],
    ),
  ).size;
  const items: {
    view: ProjectView;
    icon: IconName;
    label: string;
    short: string;
    onClick: () => void;
  }[] = [
    {
      view: "home",
      icon: "home",
      label: t("项目首页", "Project home"),
      short: t("首页", "Home"),
      onClick: onHome,
    },
    {
      view: "tasks",
      icon: "tasks",
      label: t("任务清单", "Tasks"),
      short: t("任务", "Tasks"),
      onClick: onTasks,
    },
    {
      view: "usage",
      icon: "usage",
      label: t("Tokens 用量", "Token usage"),
      short: t("用量", "Usage"),
      onClick: onUsage,
    },
    ...(variant === "sidebar" && onLearning
      ? [
          {
            view: "learning" as ProjectView,
            icon: "layers" as IconName,
            label: t("越用越好", "Better Over Time"),
            short: t("更好", "Better"),
            onClick: onLearning,
          },
        ]
      : []),
    {
      view: "studio",
      icon: "studio",
      label: t("猫猫研发室", "Cat Studio"),
      short: t("研发室", "Studio"),
      onClick: onStudio,
    },
  ];
  const ordered =
    variant === "tabbar" ? [items[0], items[1], items[3], items[2]] : items;
  return (
    <nav
      className={cx(
        variant === "tabbar" ? "tabbar" : "project-nav",
        compact && "compact",
      )}
      aria-label={t("项目视图", "Project views")}
    >
      {ordered.map((item) => (
        <button
          key={item.view}
          type="button"
          className={cx(variant === "tabbar" ? "tab-item" : "nav-item")}
          aria-label={item.label}
          title={compact ? item.label : undefined}
          aria-current={active === item.view ? "page" : undefined}
          onClick={item.onClick}
        >
          <Icon name={item.icon} size={variant === "tabbar" ? 22 : 17} />
          <span className={cx("nav-label")} aria-hidden="true">
            {variant === "tabbar" ? item.short : item.label}
          </span>
          {item.view === "tasks" && attention > 0 && (
            <span
              className={cx("rail-count")}
              title={t(
                "当前项目需要处理的任务",
                "Tasks needing attention in this project",
              )}
            >
              {attention}
            </span>
          )}
          {item.view === "studio" && pendingPermissions > 0 && (
            <span className={cx("rail-badge-dot")} aria-hidden="true" />
          )}
        </button>
      ))}
      {variant === "tabbar" && (
        <button
          type="button"
          className={cx("tab-item")}
          aria-label={t("设置", "Settings")}
          onClick={onSettings}
        >
          <Icon name="gear" size={22} />
          <span className={cx("nav-label")} aria-hidden="true">
            {t("设置", "Settings")}
          </span>
        </button>
      )}
    </nav>
  );
}
