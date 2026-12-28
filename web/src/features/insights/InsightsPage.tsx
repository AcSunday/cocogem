import type { Agent, Settings, SettingsInput, System } from "../../api/client";
import type { Appearance } from "../../lib/appearance";
import { Icon } from "../../components/ui/Icon";
import { t, useLanguage } from "../../lib/i18n";
import views from "../../styles/insights.module.css";
import { LearningPage } from "../learning/LearningPage";
import { SettingsPage, type SettingsTab } from "../settings/SettingsPage";
import type {
  ExecutionMode,
  PatchSettingsOptions,
} from "../settings/useGlobalSettings";
import { SlidingTabs } from "../shell/MotionPrimitives";
import { UsagePage } from "../usage/UsagePage";

export type InsightsTab = "usage" | "learning" | "settings";

export function InsightsPage({
  tab,
  onTab,
  settingsTab,
  workspaceID,
  agents,
  globalAgents = [],
  system,
  setSystem,
  lock,
  settings,
  saveSettings,
  refreshSettings,
  saveAgent,
  deleteAgent,
  onTrashChanged,
  appearance,
  onAppearance,
  executionMode,
  onExecutionModeChange,
  permissionLoading,
  permissionError,
  permissionThreadID,
  permissionThreadTitle,
  onOpenThread,
  onOpenTask,
}: {
  tab: InsightsTab;
  onTab: (next: InsightsTab) => void;
  settingsTab?: SettingsTab;
  workspaceID: string;
  agents: Agent[];
  globalAgents?: Pick<Agent, "id" | "avatar">[];
  system: System;
  setSystem: (value: System) => void;
  lock: () => Promise<void>;
  settings?: Settings;
  saveSettings?: (
    value: SettingsInput,
    options?: PatchSettingsOptions,
  ) => Promise<Settings>;
  refreshSettings?: () => Promise<Settings | undefined>;
  saveAgent?: (value: Agent) => Promise<Agent>;
  deleteAgent?: (value: Agent) => Promise<void>;
  onTrashChanged?: () => Promise<void> | void;
  appearance?: Appearance;
  onAppearance?: (value: Appearance, origin?: { x: number; y: number }) => void;
  executionMode?: ExecutionMode;
  onExecutionModeChange?: (mode: ExecutionMode) => Promise<unknown>;
  permissionLoading?: boolean;
  permissionError?: string;
  permissionThreadID?: string;
  permissionThreadTitle?: string;
  onOpenThread: (wsID: string, threadID: string) => void;
  onOpenTask: (wsID: string, taskID: string) => void;
}) {
  useLanguage();
  return (
    <div className={views.insightsPage}>
      <div className={views.insightsHeader}>
        <div>
          <h1
            style={{
              margin: 0,
              fontFamily: "var(--font-prism-display)",
              fontSize: 24,
              lineHeight: 1.55,
              fontWeight: 700,
              letterSpacing: "-0.025em",
              color: "var(--ink-primary)",
            }}
          >
            {t("观测与设置", "Insights & Settings")}
          </h1>
          <p
            style={{
              margin: "3px 0 0",
              fontSize: 13,
              color: "var(--ink-secondary)",
            }}
          >
            {t(
              "Tokens 用量、越用越好长期记忆与团队全局配置",
              "Token usage, learned habits & facts, and global settings",
            )}
          </p>
        </div>
        <SlidingTabs<InsightsTab>
          ariaLabel={t("洞察子视图", "Insights section")}
          value={tab}
          onChange={onTab}
          items={[
            {
              id: "usage",
              label: t("用量 Tokens", "Usage"),
              icon: <Icon name="usage" size={14} />,
            },
            {
              id: "learning",
              label: t("越用越好", "Learning"),
              icon: <Icon name="brain" size={14} />,
            },
            {
              id: "settings",
              label: t("设置", "Settings"),
              icon: <Icon name="settings" size={14} />,
            },
          ]}
        />
      </div>
      <div className={views.insightsBody}>
        {tab === "usage" && (
          <UsagePage
            globalAgents={globalAgents}
            onOpenThread={onOpenThread}
            onOpenTask={onOpenTask}
          />
        )}
        {tab === "learning" && (
          <LearningPage
            workspaceID={workspaceID}
            skills={system.skills ?? []}
            onOpenThread={onOpenThread}
            onOpenSettings={() => onTab("settings")}
          />
        )}
        {tab === "settings" && (
          <SettingsPage
            system={system}
            setSystem={setSystem}
            lock={lock}
            settings={settings}
            saveSettings={saveSettings}
            refreshSettings={refreshSettings}
            agents={agents}
            saveAgent={saveAgent}
            deleteAgent={deleteAgent}
            onTrashChanged={onTrashChanged}
            appearance={appearance}
            onAppearance={onAppearance}
            executionMode={executionMode}
            onExecutionModeChange={onExecutionModeChange}
            permissionLoading={permissionLoading}
            permissionError={permissionError}
            permissionThreadID={permissionThreadID}
            permissionThreadTitle={permissionThreadTitle}
            initialTab={settingsTab}
          />
        )}
      </div>
    </div>
  );
}
