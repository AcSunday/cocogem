import { useLayoutEffect, useState } from "react";
import type { Agent, Settings, SettingsInput, System } from "../../api/client";
import type { Appearance } from "../../lib/appearance";
import { t, useLanguage } from "../../lib/i18n";
import ui from "../../styles/settings.module.css";
import { MemberProfile } from "../members/MemberProfile";
import { ApprovalHistory } from "../permissions/PermissionSettings";
import { CollaborationSettings } from "./CollaborationSettingsTab";
import { LearningSettingsTab } from "./LearningSettingsTab";
import { ServiceSettings } from "./ServiceSettingsTab";
import { SettingsOverview } from "./SettingsOverview";
import { SettingsStage } from "./SettingsStage";
import { settingsSections, type SettingsTab } from "./settingsSections";
import { SkillsSettings } from "./SkillsSettingsTab";
import { TrashSettings } from "./TrashSettingsTab";
import type { ExecutionMode, PatchSettingsOptions } from "./useGlobalSettings";

export { SnapshotDialog } from "./SnapshotDialog";
export type { SettingsTab } from "./settingsSections";

export type SettingsPageProps = {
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
  onAppearance?: (value: Appearance, origin?: { x: number; y: number }) => void;
  executionMode?: ExecutionMode;
  onExecutionModeChange?: (mode: ExecutionMode) => Promise<unknown>;
  permissionLoading?: boolean;
  permissionError?: string;
  permissionThreadID?: string;
  permissionThreadTitle?: string;
  initialTab?: SettingsTab;
};

type Location = SettingsTab | { member: string; created?: boolean };

export function SettingsPage(props: SettingsPageProps) {
  useLanguage();
  const {
    initialTab,
    settings,
    saveSettings,
    agents = [],
    saveAgent,
    system,
  } = props;
  const [location, navigate] = useState<Location | undefined>(initialTab);
  const back = () => navigate(undefined);
  useLayoutEffect(() => {
    if (initialTab) navigate(initialTab);
  }, [initialTab]);

  const editing = typeof location === "object";
  const entry = editing ? location.member || "new" : (location ?? "");
  const title = editing
    ? location.member || location.created
      ? t("编辑成员", "Edit member")
      : t("新建成员", "New member")
    : location === "permission"
      ? t("授权记录", "Approvals")
      : settingsSections(settings).find((row) => row.id === location)?.label;

  function detail() {
    switch (location) {
      case "permission":
        return (
          <ApprovalHistory
            settings={settings}
            threadID={props.permissionThreadID}
            threadTitle={props.permissionThreadTitle}
          />
        );
      case "skills":
        return (
          settings &&
          saveSettings && (
            <SkillsSettings
              system={system}
              settings={settings}
              save={saveSettings}
              refresh={props.refreshSettings}
            />
          )
        );
      case "learning":
        return <LearningSettingsTab agents={agents} />;
      case "service":
        return (
          <ServiceSettings
            system={system}
            setSystem={props.setSystem}
            lock={props.lock}
            settings={settings}
            saveSettings={saveSettings}
          />
        );
      case "trash":
        return (
          <TrashSettings
            settings={settings}
            saveSettings={saveSettings}
            onTrashChanged={props.onTrashChanged}
          />
        );
      default:
        return (
          editing &&
          saveAgent && (
            <MemberProfile
              global
              profiles={agents}
              catalog={agents}
              system={system}
              agent={agents.find((agent) => agent.id === location.member)}
              save={saveAgent}
              remove={props.deleteAgent}
              coordinator={
                settings && saveSettings
                  ? {
                      id: settings.default_coordinator_id,
                      set: (id) =>
                        saveSettings(
                          { default_coordinator_id: id },
                          { base: settings },
                        ),
                    }
                  : undefined
              }
              onBack={back}
              onSaved={() => {
                if (!location.member)
                  navigate((current) =>
                    current === location
                      ? { ...location, created: true }
                      : current,
                  );
              }}
            />
          )
        );
    }
  }

  return (
    <SettingsStage entry={entry} title={title} onBack={back}>
      {!location ? (
        <SettingsOverview
          {...props}
          open={navigate}
          edit={saveAgent ? (member) => navigate({ member }) : undefined}
        />
      ) : location === "collaboration" ? (
        settings && saveSettings ? (
          <CollaborationSettings settings={settings} save={saveSettings} />
        ) : (
          <p role="status">
            {t("正在读取协作设置…", "Loading collaboration settings…")}
          </p>
        )
      ) : (
        <div className={"cg-glass " + ui.detailPanel}>{detail()}</div>
      )}
    </SettingsStage>
  );
}
