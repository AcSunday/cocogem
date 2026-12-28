import { useEffect, useMemo, useRef, useState } from "react";
import type { Settings, SettingsInput, System } from "../../api/client";
import { getLearningOverview } from "../../api/learning";
import { SkillFiles } from "./SkillFiles";
import { ToggleSwitch } from "../../components/ui/ToggleSwitch";
import { t, useLanguage } from "../../lib/i18n";
import { errorText, skillLabel, skillSummary } from "../../lib/presentation";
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
 * Global shared-skill enablement tab. Default layer shows only plain Chinese
 * name, 1-sentence human summary, on/off switch, and soft personal-habit count.
 * All hashes, file paths, 3-way official updates, local overrides, and custom
 * global skills stay folded inside 「高级」.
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
  const allSkillIDs = useMemo(() => skills.map((skill) => skill.id), [skills]);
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
  const [habitCounts, setHabitCounts] = useState<Record<string, number>>({});

  const draftSeq = useRef(0);
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);

  useEffect(() => {
    let live = true;
    getLearningOverview()
      .then((ov) => {
        if (!live) return;
        setHabitCounts(ov.status?.skill_habit_counts ?? {});
      })
      .catch(() => {
        // Non-fatal: badge simply stays hidden if learning overview fails.
      });
    return () => {
      live = false;
    };
  }, []);

  const dirty = !sameSelection(draft, baseline);
  const allEnabled =
    allSkillIDs.length > 0 && draft.length === allSkillIDs.length;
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

  const handleConflict = async (submitSeq: number, fallback?: Settings) => {
    if (!mounted.current) return;
    setError(conflictMessage());
    let fresh: Settings | undefined;
    if (refresh) {
      try {
        fresh = await refresh();
      } catch {
        // Keep conflict error visible.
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
    <>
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
                  failure.latest && failure.latest.revision >= settings.revision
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
          <h3>{t("内置技能", "Built-in skills")}</h3>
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
                    className="cg-pill-btn"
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
                    className="cg-pill-btn"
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
                  const summary = skillSummary(skill.id);
                  const habitCount = habitCounts[skill.id] ?? 0;
                  return (
                    <div className={cx("settings-toggle-row")} key={skill.id}>
                      <div className={cx("settings-toggle-copy")}>
                        <div className={cx("skill-row-head")}>
                          <strong>{label}</strong>
                          {habitCount > 0 && (
                            <span className={cx("skillBadge")}>
                              {t(
                                `含 ${habitCount} 条个人习惯`,
                                `${habitCount} personal habit(s)`,
                              )}
                            </span>
                          )}
                        </div>
                        <p>{summary === skill.id ? label : summary}</p>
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
              {t("技能开关已保存。", "Skill settings saved.")}
            </p>
          )}

          <div className={cx("form-actions")}>
            <button
              type="submit"
              className="cg-pill-btn primary"
              disabled={saving || !dirty}
            >
              {saving ? t("保存中…", "Saving…") : t("保存", "Save")}
            </button>
          </div>
        </section>
      </form>
      <SkillFiles />
    </>
  );
}
