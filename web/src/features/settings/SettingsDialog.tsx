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
import settings from "../../styles/settings.module.css";

const cx = scoped(base, controls, layout, conversation, panels, settings);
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
import { AppearanceSelect, type Appearance } from "../../components/ui/AppearanceSelect";
import { Icon, type IconName } from "../../components/ui/Icon";
import { Modal } from "../../components/ui/Modal";
import { Select } from "../../components/ui/Select";

export { SnapshotDialog } from "./SnapshotDialog";

export type SettingsTab =
  | "appearance"
  | "members"
  | "collaboration"
  | "skills"
  | "learning"
  | "permission"
  | "service"
  | "trash";

export function SettingsDialog({
  system,
  setSystem,
  close,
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
  close: () => void;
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
  onAppearance?: (value: Appearance) => void;
  /** The global choice; omitted hides the permission category. */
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
    const reveal = () =>
      tabRefs.current
        .find((node) => node?.getAttribute("aria-selected") === "true")
        ?.scrollIntoView?.({ block: "nearest", inline: "nearest" });
    reveal();
    window.addEventListener("resize", reveal);
    return () => window.removeEventListener("resize", reveal);
  }, [tab]);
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
    <Modal title={t("设置", "Settings")} close={close} wide flush>
      <div className={cx("settings-container")}>
        <div
          className={cx("settings-tabs")}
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
        <div ref={bodyRef} className={cx("settings-body")}>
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
                  close={close}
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
      </div>
    </Modal>
  );
}

/** Appearance is a local preference and never changes model permissions. */
function AppearanceSettings({
  appearance,
  onChange,
}: {
  appearance: Appearance;
  onChange: (value: Appearance) => void;
}) {
  const [language, setLanguage] = useLanguage();
  return (
    <section aria-labelledby="settings-appearance">
      <h2 id="settings-appearance">{t("外观", "Appearance")}</h2>
      <p className={cx("muted")}>
        {t(
          "仅保存在当前浏览器，可随时切换。",
          "Saved in this browser; switch anytime.",
        )}
      </p>
      <label className={cx("settings-appearance-select")}>
        {t("外观模式", "Appearance mode")}
        <AppearanceSelect
          variant="field"
          value={appearance}
          onChange={onChange}
        />
      </label>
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
    </section>
  );
}
