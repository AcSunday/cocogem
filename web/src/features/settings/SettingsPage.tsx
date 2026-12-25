import {
  useLayoutEffect,
  useRef,
  useState,
  type KeyboardEvent as ReactKeyboardEvent,
} from "react";
import type {
  Agent,
  Settings,
  SettingsInput,
  System,
} from "../../api/client";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import layout from "../../styles/layout.module.css";
import conversation from "../../styles/conversation.module.css";
import panels from "../../styles/panels.module.css";
import settingsStyles from "../../styles/settings.module.css";
import views from "../../styles/prism-views.module.css";
import { type Language, t, useLanguage } from "../../lib/i18n";
import { MembersSettings } from "../members/MembersSettings";
import { LearningSettingsTab } from "./LearningSettingsTab";
import { PermissionSettings } from "../permissions/PermissionSettings";
import type {
  ExecutionMode,
  PatchSettingsOptions,
} from "./useGlobalSettings";
import { CollaborationSettings } from "./CollaborationSettingsTab";
import { SkillsSettings } from "./SkillsSettingsTab";
import { ServiceSettings } from "./ServiceSettingsTab";
import { TrashSettings } from "./TrashSettingsTab";
import type { Appearance } from "../../lib/appearance";
import { Icon, type IconName } from "../../components/ui/Icon";
import { Select } from "../../components/ui/Select";

export { SnapshotDialog } from "./SnapshotDialog";

const cx = scoped(base, controls, layout, conversation, panels, settingsStyles);

export type SettingsTab =
  | "appearance"
  | "members"
  | "collaboration"
  | "skills"
  | "learning"
  | "permission"
  | "service"
  | "trash";

export function SettingsPage({
  system,
  setSystem,
  lock,
  settings,
  saveSettings,
  refreshSettings,
  agents = [],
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
  initialTab,
}: {
  system: System;
  setSystem: (value: System) => void;
  lock: () => Promise<void>;
  settings?: Settings;
  saveSettings?: (
    value: SettingsInput,
    options?: PatchSettingsOptions,
  ) => Promise<Settings>;
  refreshSettings?: () => Promise<Settings | undefined>;
  agents?: Agent[];
  saveAgent?: (value: Agent) => Promise<Agent>;
  deleteAgent?: (value: Agent) => Promise<void>;
  onTrashChanged?: () => Promise<void> | void;
  appearance?: Appearance;
  onAppearance?: (
    value: Appearance,
    origin?: { x: number; y: number },
  ) => void;
  executionMode?: ExecutionMode;
  onExecutionModeChange?: (mode: ExecutionMode) => Promise<unknown>;
  permissionLoading?: boolean;
  permissionError?: string;
  permissionThreadID?: string;
  permissionThreadTitle?: string;
  initialTab?: SettingsTab;
}) {
  useLanguage();
  const tabs: [SettingsTab, string, IconName][] = [];
  if (saveAgent) tabs.push(["members", t("成员", "Members"), "users"]);
  if (executionMode && onExecutionModeChange)
    tabs.push(["permission", t("权限", "Permissions"), "tools"]);
  if (settings && saveSettings) {
    tabs.push(["collaboration", t("协作", "Collaboration"), "layers"]);
    tabs.push(["skills", t("技能", "Skills"), "zap"]);
    tabs.push(["learning", t("学习", "Learning"), "usage"]);
  }
  if (appearance && onAppearance)
    tabs.push(["appearance", t("外观", "Appearance"), "appearance"]);
  tabs.push(["service", t("服务", "Service"), "settings"]);
  tabs.push(["trash", t("回收站", "Trash"), "trash"]);

  const resolvedInitialTab =
    initialTab && tabs.some(([key]) => key === initialTab)
      ? initialTab
      : tabs[0][0];
  const [tab, setTab] = useState<SettingsTab>(resolvedInitialTab);
  const tabRefs = useRef<(HTMLButtonElement | null)[]>([]);
  const bodyRef = useRef<HTMLDivElement>(null);

  useLayoutEffect(() => {
    if (initialTab && tabs.some(([key]) => key === initialTab)) {
      setTab(initialTab);
    }
  }, [initialTab]);

  const selectTab = (next: SettingsTab) => {
    setTab(next);
    bodyRef.current?.scrollTo?.({ top: 0 });
  };

  const move = (
    event: ReactKeyboardEvent<HTMLButtonElement>,
    index: number,
  ) => {
    const keys = [
      "ArrowDown",
      "ArrowRight",
      "ArrowUp",
      "ArrowLeft",
      "Home",
      "End",
    ];
    if (!keys.includes(event.key)) return;
    event.preventDefault();
    const next =
      event.key === "Home"
        ? 0
        : event.key === "End"
          ? tabs.length - 1
          : (index +
              (event.key === "ArrowUp" || event.key === "ArrowLeft" ? -1 : 1) +
              tabs.length) %
            tabs.length;
    selectTab(tabs[next][0]);
    tabRefs.current[next]?.focus();
  };

  return (
    <section
      className={views.settingsPageCard}
      aria-label={t("设置", "Settings")}
    >
      <div
        className={views.settingsNavRail}
        role="tablist"
        aria-label={t("设置分类", "Settings categories")}
        aria-orientation="vertical"
      >
        {tabs.map(([key, label, icon], index) => (
          <button
            key={key}
            ref={(node) => {
              tabRefs.current[index] = node;
            }}
            type="button"
            role="tab"
            id={`settings-tab-${key}`}
            className={cx(`settings-tab ${tab === key ? "active" : ""}`)}
            aria-selected={tab === key}
            aria-controls={`settings-panel-${key}`}
            tabIndex={tab === key ? 0 : -1}
            onClick={() => selectTab(key)}
            onKeyDown={(event) => move(event, index)}
          >
            <Icon name={icon} size={15} />
            {label}
          </button>
        ))}
      </div>
      <div ref={bodyRef} className={views.settingsContent}>
        {tabs.map(([key]) => (
          <div
            key={key}
            className={cx("settings-panel")}
            id={`settings-panel-${key}`}
            role="tabpanel"
            aria-labelledby={`settings-tab-${key}`}
            tabIndex={tab === key ? 0 : -1}
            hidden={tab !== key}
          >
            {tab === key && key === "members" && saveAgent && (
              <MembersSettings
                embedded
                global
                agents={[]}
                system={system}
                workspaceID=""
                refresh={async () => {}}
                close={() => {}}
                save={saveAgent}
                remove={deleteAgent}
              />
            )}
            {tab === key &&
              key === "appearance" &&
              appearance &&
              onAppearance && (
                <AppearanceSettings
                  appearance={appearance}
                  onChange={onAppearance}
                />
              )}
            {tab === key &&
              key === "permission" &&
              executionMode &&
              onExecutionModeChange && (
                <PermissionSettings
                  settings={settings}
                  onExecutionMode={onExecutionModeChange}
                  loading={permissionLoading}
                  error={permissionError}
                  threadID={permissionThreadID}
                  threadTitle={permissionThreadTitle}
                />
              )}
            {tab === key &&
              key === "collaboration" &&
              settings &&
              saveSettings && (
                <CollaborationSettings
                  agents={agents}
                  settings={settings}
                  save={saveSettings}
                />
              )}
            {tab === key && key === "skills" && settings && saveSettings && (
              <SkillsSettings
                system={system}
                settings={settings}
                save={saveSettings}
                refresh={refreshSettings}
              />
            )}
            {tab === key && key === "learning" && (
              <LearningSettingsTab agents={agents} />
            )}
            {tab === key && key === "service" && (
              <ServiceSettings
                system={system}
                setSystem={setSystem}
                lock={lock}
                settings={settings}
                saveSettings={saveSettings}
              />
            )}
            {tab === key && key === "trash" && (
              <TrashSettings
                settings={settings}
                saveSettings={saveSettings}
                onTrashChanged={onTrashChanged}
              />
            )}
          </div>
        ))}
      </div>
    </section>
  );
}

function AppearanceSettings({
  appearance,
  onChange,
}: {
  appearance: Appearance;
  onChange: (value: Appearance, origin?: { x: number; y: number }) => void;
}) {
  const [language, setLanguage] = useLanguage();
  const options: { id: Appearance; label: string; icon: IconName }[] = [
    { id: "dark", label: t("深邃黑曜", "Obsidian dark"), icon: "moon" },
    { id: "light", label: t("清透石英", "Quartz light"), icon: "sun" },
    { id: "system", label: t("跟随系统", "System"), icon: "settings" },
  ];
  return (
    <section
      className={cx("settings-section")}
      aria-labelledby="settings-appearance"
    >
      <h2 id="settings-appearance">{t("外观与语言", "Appearance & Language")}</h2>
      <p className={cx("muted")}>
        {t(
          "仅保存在当前浏览器，可随时切换。",
          "Saved in this browser; switch anytime.",
        )}
      </p>
      <div className={cx("settings-card")}>
        <h4>{t("外观主题", "Theme preset")}</h4>
        <div className={cx("settings-theme-pills")}>
          {options.map((opt) => (
            <button
              key={opt.id}
              type="button"
              className={`cg-pill-btn ${appearance === opt.id ? "primary" : ""}`}
              aria-pressed={appearance === opt.id}
              onClick={(event) => {
                const rect = event.currentTarget.getBoundingClientRect();
                onChange(opt.id, {
                  x: rect.left + rect.width / 2,
                  y: rect.top + rect.height / 2,
                });
              }}
            >
              <Icon name={opt.icon} size={14} />
              <span>{opt.label}</span>
            </button>
          ))}
        </div>
        <div className={cx("settings-fields", "settings-appearance-grid")}>
          <label className={cx("settings-appearance-select")}>
            {t("界面语言", "Language")}
            <Select
              aria-label={t("界面语言", "Language")}
              value={language}
              onChange={(selected) => setLanguage(selected as Language)}
            >
              <option value="zh-CN">简体中文</option>
              <option value="en">English</option>
            </Select>
          </label>
        </div>
      </div>
    </section>
  );
}
