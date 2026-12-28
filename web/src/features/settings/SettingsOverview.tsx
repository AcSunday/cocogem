import { TeamMembers } from "../members/TeamMembers";
import { Icon } from "../../components/ui/Icon";
import { Select } from "../../components/ui/Select";
import { type Language, t, useLanguage } from "../../lib/i18n";
import ui from "../../styles/settings-overview.module.css";
import { PermissionSettings } from "../permissions/PermissionSettings";
import type { SettingsPageProps } from "./SettingsPage";
import { settingsSections, type SettingsTab } from "./settingsSections";

type Props = Pick<
  SettingsPageProps,
  | "agents"
  | "settings"
  | "saveSettings"
  | "appearance"
  | "onAppearance"
  | "executionMode"
  | "onExecutionModeChange"
  | "permissionLoading"
  | "permissionError"
> & {
  open: (tab: SettingsTab) => void;
  edit?: (id: string) => void;
};

export function SettingsOverview({
  agents = [],
  settings,
  saveSettings,
  appearance,
  onAppearance,
  executionMode,
  onExecutionModeChange,
  permissionLoading,
  permissionError,
  open,
  edit,
}: Props) {
  const [language, setLanguage] = useLanguage();
  const themes = [
    ["light", t("浅色", "Light"), "sun"],
    ["dark", t("深色", "Dark"), "moon"],
    ["system", t("跟随系统", "System"), null],
  ] as const;
  return (
    <div className={ui.overview}>
      {(onAppearance || onExecutionModeChange) && (
        <div className={ui.pair}>
          {onAppearance && (
            <section
              className={"cg-glass " + ui.panel}
              aria-labelledby="settings-appearance"
            >
              <div className={ui.heading}>
                <h2 id="settings-appearance">
                  {t("外观与语言", "Appearance & language")}
                </h2>
                <Select
                  containerClassName={ui.language}
                  aria-label={t("界面语言", "Language")}
                  value={language}
                  onChange={(next) => setLanguage(next as Language)}
                >
                  <option value="zh-CN">简体中文</option>
                  <option value="en">English</option>
                </Select>
              </div>
              <div className={ui.options}>
                {themes.map(([id, label, icon]) => (
                  <button
                    type="button"
                    key={id}
                    aria-pressed={id === appearance}
                    onClick={(e) => {
                      const rect = e.currentTarget.getBoundingClientRect();
                      onAppearance(id, {
                        x: rect.x + rect.width / 2,
                        y: rect.y + rect.height / 2,
                      });
                    }}
                  >
                    {icon && <Icon name={icon} size={16} />}
                    {label}
                  </button>
                ))}
              </div>
            </section>
          )}
          {onExecutionModeChange && executionMode && (
            <PermissionSettings
              selected={executionMode}
              onExecutionMode={onExecutionModeChange}
              loading={permissionLoading}
              error={permissionError}
              onHistory={() => open("permission")}
            />
          )}
        </div>
      )}
      {edit && (
        <TeamMembers
          agents={agents}
          coordinator={settings?.default_coordinator_id}
          edit={edit}
        />
      )}
      <nav
        className={"cg-glass " + ui.menu}
        aria-label={t("设置快捷入口", "Settings shortcuts")}
      >
        {settingsSections(settings).map(({ id, label, icon, summary }) => (
          <button
            key={id}
            type="button"
            data-entry={id}
            aria-label={label}
            aria-description={summary}
            disabled={
              (!settings || !saveSettings) &&
              (id === "collaboration" || id === "skills")
            }
            onClick={() => open(id)}
          >
            <span className={ui.icon}>
              <Icon name={icon} size={16} />
            </span>
            <strong>{label}</strong>
            <span>{summary}</span>
            <Icon name="chevronRight" size={16} />
          </button>
        ))}
      </nav>
    </div>
  );
}
