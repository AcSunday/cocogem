import type { Settings } from "../../api/client";
import type { IconName } from "../../components/ui/Icon";
import { t } from "../../lib/i18n";
import { normalizeBudgetPolicy } from "./useGlobalSettings";

export type SettingsSection =
  "collaboration" | "skills" | "learning" | "service" | "trash";
export type SettingsTab = SettingsSection | "permission";

type Shortcut = {
  id: SettingsSection;
  label: string;
  icon: IconName;
  summary: string;
};

export function settingsSections(settings?: Settings): Shortcut[] {
  const { rework_rounds: rounds, parallel_branches: branches } =
    normalizeBudgetPolicy(settings?.collaboration_budget);
  const days = settings?.retention_days ?? 7;
  return [
    {
      id: "collaboration",
      label: t("协作", "Collaboration"),
      icon: "layers",
      summary: [
        rounds
          ? t(
              "返工 " + rounds + " 轮",
              rounds + (rounds === 1 ? " rework round" : " rework rounds"),
            )
          : t("返工不限", "Unlimited rework"),
        t(
          "并行 " + branches + " 路",
          branches + (branches === 1 ? " branch" : " branches"),
        ),
      ].join(" · "),
    },
    {
      id: "skills",
      label: t("技能", "Skills"),
      icon: "zap",
      summary: t("内置技能", "Built-in skills"),
    },
    {
      id: "learning",
      label: t("学习", "Learning"),
      icon: "brain",
      summary: t("自动学习与每日用量", "Auto-learning and daily usage"),
    },
    {
      id: "service",
      label: t("服务", "Service"),
      icon: "settings",
      summary: t("连接与执行限制", "Connections and limits"),
    },
    {
      id: "trash",
      label: t("回收站", "Trash"),
      icon: "trash",
      summary: t(
        "保留 " + days + " 天",
        "Keep for " + days + (days === 1 ? " day" : " days"),
      ),
    },
  ];
}
