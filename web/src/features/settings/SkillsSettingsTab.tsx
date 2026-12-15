import { useEffect, useMemo, useRef, useState } from "react";
import type { Settings, SettingsInput, System } from "../../api/client";
import { ToggleSwitch } from "../../components/ui/ToggleSwitch";
import { t, useLanguage } from "../../lib/i18n";
import { errorText, skillLabel } from "../../lib/presentation";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import layout from "../../styles/layout.module.css";
import panels from "../../styles/panels.module.css";
import settingsStyles from "../../styles/settings.module.css";
import { scoped } from "../../styles/classes";
import {
  normalizeSkillIDsKey,
  SettingsConflictError,
  type PatchSettingsOptions,
} from "./useGlobalSettings";

const cx = scoped(base, controls, layout, panels, settingsStyles);

function resolveSelected(
  skillIDs: string[] | null | undefined,
  allIDs: string[],
): string[] {
  if (skillIDs == null) return [...allIDs];
  const allowed = new Set(skillIDs);
  return allIDs.filter((id) => allowed.has(id));
}

function sameSelection(left: string[], right: string[]): boolean {
  if (left.length !== right.length) return false;
  const set = new Set(left);
  return right.every((id) => set.has(id));
}

/**
 * Global shared-skill enablement tab. Built-in skills come from `system.skills`
 * (`GET /api/v1/system`); `settings.skill_ids == null` means every built-in is
 * enabled, `[]` disables all of them, and submitting the full built-in set
 * normalizes back to `null` on the server.
 */
export function SkillsSettings({
  system,
  settings,
  save,
  refresh,
}: {
  system: System;
  settings: Settings;
  save: (
    value: SettingsInput,
    options?: PatchSettingsOptions,
  ) => Promise<Settings>;
  refresh?: () => Promise<Settings | undefined>;
}) {
  useLanguage();
  const skills = useMemo(() => system.skills ?? [], [system.skills]);
  const allSkillIDs = useMemo(
    () => skills.map((skill) => skill.id),
    [skills],
  );
  // Keep the full starting Settings snapshot for the current draft. While the
  // user has unsaved edits (`dirty`), background refreshes must never silently
  // advance this baseline, otherwise a later Save would submit with the remote
  // window's revision and overwrite its skill selection.
  const [baselineSettings, setBaselineSettings] = useState<Settings>(settings);
  const baseline = useMemo(
    () => resolveSelected(baselineSettings.skill_ids, allSkillIDs),
    [baselineSettings.skill_ids, allSkillIDs],
  );
  const [draft, setDraft] = useState<string[]>(() =>
    resolveSelected(settings.skill_ids, allSkillIDs),
  );
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [saved, setSaved] = useState(false);
  const draftSeq = useRef(0);
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);

  const dirty = !sameSelection(draft, baseline);
  const allEnabled = allSkillIDs.length > 0 && draft.length === allSkillIDs.length;
  const noneEnabled = draft.length === 0;

  useEffect(() => {
    if (settings.revision <= baselineSettings.revision) return;
    if (dirty) return;
    setBaselineSettings(settings);
    setDraft(resolveSelected(settings.skill_ids, allSkillIDs));
  }, [settings, baselineSettings.revision, allSkillIDs, dirty]);

  const toggleSkill = (id: string, checked: boolean) => {
    draftSeq.current++;
    setSaved(false);
    setError("");
    setDraft((current) => {
      const next = checked
        ? [...current, id]
        : current.filter((item) => item !== id);
      const selected = new Set(next);
      return allSkillIDs.filter((skillID) => selected.has(skillID));
    });
  };

  const conflictMessage = () =>
    t(
      "其他窗口已修改该设置，已自动刷新为最新值，请核对后重试。",
      "Another window changed this setting. Refreshing to the latest value—please review and try again.",
    );

  const handleConflict = async (
    submitSeq: number,
    fallback?: Settings,
  ) => {
    if (!mounted.current) return;
    setError(conflictMessage());
    let fresh: Settings | undefined;
    if (refresh) {
      try {
        fresh = await refresh();
      } catch {
        // Keep the conflict error visible; fall back to any newer snapshot we already hold.
      }
    }
    if (!mounted.current) return;
    const synced =
      fresh && (!fallback || fresh.revision >= fallback.revision)
        ? fresh
        : fallback;
    if (synced && draftSeq.current === submitSeq) {
      setBaselineSettings(synced);
      setDraft(resolveSelected(synced.skill_ids, allSkillIDs));
    }
  };

  return (
    <form
      className={cx("settings-form")}
      onSubmit={(event) => {
        event.preventDefault();
        if (saving) return;
        const submitSeq = draftSeq.current;
        const submitBase = baselineSettings;
        const payload = [...draft];
        setSaving(true);
        setError("");
        setSaved(false);
        void (async () => {
          try {
            // If a background refresh already updated `skill_ids` since this
            // draft started, refuse to overwrite the other window's choice.
            if (
              settings.revision > submitBase.revision &&
              normalizeSkillIDsKey(settings.skill_ids, allSkillIDs) !==
                normalizeSkillIDsKey(submitBase.skill_ids, allSkillIDs)
            ) {
              await handleConflict(submitSeq, settings);
              return;
            }
            const next = await save(
              { skill_ids: payload },
              { base: submitBase, allSkillIDs },
            );
            if (!mounted.current) return;
            if (draftSeq.current === submitSeq) {
              setBaselineSettings(next);
              setDraft(resolveSelected(next.skill_ids, allSkillIDs));
            }
            setSaved(true);
          } catch (failure) {
            if (failure instanceof SettingsConflictError) {
              const fallback =
                failure.latest &&
                failure.latest.revision >= settings.revision
                  ? failure.latest
                  : settings.revision > submitBase.revision
                    ? settings
                    : undefined;
              await handleConflict(submitSeq, fallback);
              return;
            }
            if (mounted.current) setError(errorText(failure));
          } finally {
            if (mounted.current) setSaving(false);
          }
        })();
      }}
    >
      <section className={cx("settings-section")}>
        <h3>{t("共享协作技能", "Shared collaboration skills")}</h3>
        <p>
          {t(
            "全局生效。新建执行采用最新选择；已在途与历史执行保留其提交时的快照。",
            "Applies globally. New runs use the latest selection; in-flight and historical runs keep the snapshot captured at submission.",
          )}
        </p>
        <p className={cx("muted")}>
          {t(
            "项目目录下 .agents/skills/<id>/SKILL.md 的技能始终可用，不受此处控制。",
            "Project skills under .agents/skills/<id>/SKILL.md are always available and are not controlled here.",
          )}
        </p>

        {skills.length > 0 ? (
          <>
            <div className={cx("skills-toolbar")}>
              <span className={cx("skills-count")}>
                {t(
                  `已启用 ${draft.length} / ${skills.length} 项`,
                  `${draft.length} / ${skills.length} enabled`,
                )}
              </span>
              <div className={cx("skills-bulk-actions")}>
                <button
                  type="button"
                  disabled={saving || allEnabled}
                  onClick={() => {
                    draftSeq.current++;
                    setSaved(false);
                    setError("");
                    setDraft([...allSkillIDs]);
                  }}
                >
                  {t("全部启用", "Enable all")}
                </button>
                <button
                  type="button"
                  disabled={saving || noneEnabled}
                  onClick={() => {
                    draftSeq.current++;
                    setSaved(false);
                    setError("");
                    setDraft([]);
                  }}
                >
                  {t("全部停用", "Disable all")}
                </button>
              </div>
            </div>

            <div className={cx("settings-toggle-list")}>
              {skills.map((skill) => {
                const label = skillLabel(skill.id);
                return (
                  <div className={cx("settings-toggle-row")} key={skill.id}>
                    <div className={cx("settings-toggle-copy")}>
                      <div className={cx("skill-row-head")}>
                        <strong>{label}</strong>
                        <code
                          className={cx("skill-version-badge")}
                          title={skill.version}
                        >
                          {skill.version.slice(0, 8)}
                        </code>
                      </div>
                      <p>{skill.description}</p>
                    </div>
                    <ToggleSwitch
                      checked={draft.includes(skill.id)}
                      disabled={saving}
                      ariaLabel={label}
                      onChange={(checked) => toggleSkill(skill.id, checked)}
                    />
                  </div>
                );
              })}
            </div>
          </>
        ) : (
          <p className={cx("muted")}>
            {t(
              "当前服务未返回内置共享技能。",
              "No built-in shared skills were returned by the server.",
            )}
          </p>
        )}

        {error && (
          <p role="alert" className={cx("error")}>
            {error}
          </p>
        )}
        {saved && (
          <p role="status">
            {t(
              "共享协作技能已保存，新建执行将使用最新选择。",
              "Shared collaboration skills saved; new runs will use this selection.",
            )}
          </p>
        )}

        <div className={cx("form-actions")}>
          <button
            type="submit"
            className={cx("primary")}
            disabled={saving || !dirty}
          >
            {saving ? t("保存中…", "Saving…") : t("保存", "Save")}
          </button>
        </div>
      </section>
    </form>
  );
}
