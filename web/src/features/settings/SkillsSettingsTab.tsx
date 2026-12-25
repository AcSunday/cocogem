import { useEffect, useMemo, useRef, useState } from "react";
import type { Settings, SettingsInput, System } from "../../api/client";
import {
  applyOfficialGlobalSkill,
  deleteCustomGlobalSkill,
  getGlobalSkills,
  getLearningOverview,
  ignoreOfficialGlobalSkillUpdate,
  openGlobalSkillsDir,
  restoreGlobalSkillBackup,
  saveGlobalSkill,
  type GlobalSkillItem,
  type GlobalSkillsOverview,
} from "../../api/learning";
import { ToggleSwitch } from "../../components/ui/ToggleSwitch";
import { t, useLanguage } from "../../lib/i18n";
import { errorText, skillLabel, skillSummary } from "../../lib/presentation";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import layout from "../../styles/layout.module.css";
import panels from "../../styles/panels.module.css";
import settingsStyles from "../../styles/settings.module.css";
import learningStyles from "../../styles/learning.module.css";
import { scoped } from "../../styles/classes";
import {
  normalizeSkillIDsKey,
  SettingsConflictError,
  type PatchSettingsOptions,
} from "./useGlobalSettings";

const cx = scoped(base, controls, layout, panels, settingsStyles, learningStyles);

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

  // Advanced section state (lazy-loaded on expand).
  const [advOpen, setAdvOpen] = useState(false);
  const [globalSkills, setGlobalSkills] = useState<GlobalSkillsOverview>();
  const [advLoading, setAdvLoading] = useState(false);
  const [advBusy, setAdvBusy] = useState("");
  const [advError, setAdvError] = useState("");
  const [advNotice, setAdvNotice] = useState("");
  const [editingSkill, setEditingSkill] = useState<{
    id: string;
    isNew: boolean;
    content: string;
  }>();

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

  const loadGlobalSkills = async () => {
    setAdvLoading(true);
    setAdvError("");
    try {
      const ov = await getGlobalSkills();
      if (mounted.current) setGlobalSkills(ov);
    } catch (failure) {
      if (mounted.current) setAdvError(errorText(failure));
    } finally {
      if (mounted.current) setAdvLoading(false);
    }
  };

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

  const runAdvAction = async (
    key: string,
    fn: () => Promise<GlobalSkillsOverview>,
    okMsg: string,
  ) => {
    setAdvBusy(key);
    setAdvError("");
    setAdvNotice("");
    try {
      const ov = await fn();
      if (mounted.current) {
        setGlobalSkills(ov);
        setAdvNotice(okMsg);
      }
    } catch (failure) {
      if (mounted.current) setAdvError(errorText(failure));
    } finally {
      if (mounted.current) setAdvBusy("");
    }
  };

  const officialWithNotice = (globalSkills?.skills ?? []).filter(
    (item: GlobalSkillItem) =>
      item.update_available || item.modified_locally || item.has_backup || item.local_error,
  );
  const customSkills = globalSkills?.custom_skills ?? [];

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
        <h3>{t("技能", "Skills")}</h3>
        <p>
          {t(
            "按需启用或停用内置协作技能。你的个人习惯会以柔和方式附加上去，不会改写官方技能。",
            "Enable or disable built-in collaboration skills. Personal habits attach gently without modifying official skills.",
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
                            {t(`含 ${habitCount} 条个人习惯`, `${habitCount} personal habit(s)`)}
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

        <details
          className={cx("advancedBlock")}
          open={advOpen}
          onToggle={(e) => {
            const nextOpen = (e.currentTarget as HTMLDetailsElement).open;
            setAdvOpen(nextOpen);
            if (nextOpen && !globalSkills && !advLoading) {
              void loadGlobalSkills();
            }
          }}
        >
          <summary>
            {t("高级（本地文件、官方更新与自定义技能）", "Advanced (local files, official updates & custom skills)")}
          </summary>
          <div className={cx("advancedBody")}>
            <p className={cx("muted")}>
              {t(
                "项目目录下的 .agents/skills/<id>/SKILL.md 始终可用，不受此处开关控制。",
                "Project skills under .agents/skills/<id>/SKILL.md are always available and are not controlled by these toggles.",
              )}
            </p>
            <div className={cx("rowActions")}>
              <button
                type="button"
                className="cg-pill-btn"
                disabled={advBusy === "open-dir"}
                onClick={() => {
                  setAdvBusy("open-dir");
                  setAdvError("");
                  void openGlobalSkillsDir()
                    .then(() => setAdvNotice(t("已尝试打开本地技能目录。", "Opened local skills directory.")))
                    .catch((failure) => setAdvError(errorText(failure)))
                    .finally(() => setAdvBusy(""));
                }}
              >
                {t("打开本地目录", "Open local folder")}
              </button>
              <button
                type="button"
                className="cg-pill-btn"
                onClick={() =>
                  setEditingSkill({
                    id: "",
                    isNew: true,
                    content: "---\nname: my-skill\ndescription: Custom workflow.\n---\n\nWrite clear instructions.\n",
                  })
                }
              >
                {t("新建自定义技能", "New custom skill")}
              </button>
            </div>

            {advError && (
              <p role="alert" className={cx("error")}>
                {advError}
              </p>
            )}
            {advNotice && <p role="status">{advNotice}</p>}
            {advLoading && <p className={cx("muted")}>{t("正在读取本地技能…", "Loading local skills…")}</p>}

            {officialWithNotice.length > 0 && (
              <div className={cx("section")}>
                <strong>{t("官方技能更新与本地改动", "Official updates & local edits")}</strong>
                {officialWithNotice.map((item) => (
                  <div key={item.skill_id} className={cx("settings-card")}>
                    <div className={cx("rowTitleLine")}>
                      <strong>{skillLabel(item.skill_id)}</strong>
                      {item.modified_locally && (
                        <span className={cx("tag")}>{t("本地已改", "Locally edited")}</span>
                      )}
                      {item.update_available && (
                        <span className={cx("tag", "tagWarn")}>
                          {t("有官方新版", "Update available")}
                        </span>
                      )}
                    </div>
                    {item.local_error && (
                      <p className={cx("error")}>{item.local_error}</p>
                    )}
                    {item.official_diff && (
                      <pre className={cx("diffPreview")}>{item.official_diff}</pre>
                    )}
                    <div className={cx("rowActions")}>
                      {item.update_available && (
                        <>
                          <button
                            type="button"
                            className={cx("primary")}
                            disabled={advBusy === `apply:${item.skill_id}`}
                            onClick={() =>
                              void runAdvAction(
                                `apply:${item.skill_id}`,
                                () => applyOfficialGlobalSkill(item.skill_id),
                                t("已应用官方新版。", "Applied official update."),
                              )
                            }
                          >
                            {t("应用官方新版", "Apply official update")}
                          </button>
                          <button
                            type="button"
                            className={cx("ghost")}
                            disabled={advBusy === `ignore:${item.skill_id}`}
                            onClick={() =>
                              void runAdvAction(
                                `ignore:${item.skill_id}`,
                                () => ignoreOfficialGlobalSkillUpdate(item.skill_id),
                                t("已忽略此次更新。", "Ignored this update."),
                              )
                            }
                          >
                            {t("忽略此次更新", "Ignore update")}
                          </button>
                        </>
                      )}
                      {item.has_backup && (
                        <button
                          type="button"
                          className={cx("ghost")}
                          disabled={advBusy === `restore:${item.skill_id}`}
                          onClick={() =>
                            void runAdvAction(
                              `restore:${item.skill_id}`,
                              () => restoreGlobalSkillBackup(item.skill_id),
                              t("已恢复备份。", "Restored backup."),
                            )
                          }
                        >
                          {t("恢复备份", "Restore backup")}
                        </button>
                      )}
                      <button
                        type="button"
                        className={cx("ghost")}
                        onClick={() =>
                          setEditingSkill({
                            id: item.skill_id,
                            isNew: false,
                            content: item.local_content ?? "",
                          })
                        }
                      >
                        {t("编辑本地内容", "Edit local content")}
                      </button>
                    </div>
                  </div>
                ))}
              </div>
            )}

            <div className={cx("section")}>
              <strong>{t("自定义全局技能", "Custom global skills")}</strong>
              {customSkills.length === 0 ? (
                <p className={cx("muted")}>
                  {t("暂无自定义全局技能。", "No custom global skills yet.")}
                </p>
              ) : (
                customSkills.map((custom) => (
                  <div key={custom.skill_id} className={cx("settings-card")}>
                    <div className={cx("rowTitleLine")}>
                      <strong>{custom.name || custom.skill_id}</strong>
                      {custom.name && custom.name !== custom.skill_id && (
                        <span className={cx("tag")}>{custom.skill_id}</span>
                      )}
                    </div>
                    {custom.local_error && (
                      <p className={cx("error")}>{custom.local_error}</p>
                    )}
                    <div className={cx("rowActions")}>
                      <button
                        type="button"
                        className={cx("ghost small")}
                        onClick={() =>
                          setEditingSkill({
                            id: custom.skill_id,
                            isNew: false,
                            content: custom.content ?? "",
                          })
                        }
                      >
                        {t("编辑", "Edit")}
                      </button>
                      <button
                        type="button"
                        className={cx("ghost small")}
                        disabled={advBusy === `del:${custom.skill_id}`}
                        onClick={() =>
                          void runAdvAction(
                            `del:${custom.skill_id}`,
                            () => deleteCustomGlobalSkill(custom.skill_id),
                            t("已删除自定义技能。", "Deleted custom skill."),
                          )
                        }
                      >
                        {t("删除", "Delete")}
                      </button>
                    </div>
                  </div>
                ))
              )}
            </div>

            {editingSkill && (
              <div className={cx("settings-card")}>
                <strong>
                  {editingSkill.isNew
                    ? t("新建自定义技能", "New custom skill")
                    : t(`编辑：${editingSkill.id}`, `Edit: ${editingSkill.id}`)}
                </strong>
                {editingSkill.isNew && (
                  <div className={cx("field")}>
                    <label htmlFor="custom-skill-id">{t("技能标识（小写字母/数字/连字符）", "Skill ID")}</label>
                    <input
                      id="custom-skill-id"
                      type="text"
                      value={editingSkill.id}
                      placeholder="my-workflow"
                      onChange={(e) =>
                        setEditingSkill({ ...editingSkill, id: e.currentTarget.value })
                      }
                    />
                  </div>
                )}
                <textarea
                  className={cx("codeTextarea")}
                  aria-label={t("技能内容", "Skill content")}
                  value={editingSkill.content}
                  onChange={(e) =>
                    setEditingSkill({ ...editingSkill, content: e.currentTarget.value })
                  }
                />
                <div className={cx("rowActions")}>
                  <button
                    type="button"
                    className="cg-pill-btn primary"
                    disabled={!editingSkill.id.trim() || advBusy === "save-skill"}
                    onClick={() =>
                      void runAdvAction(
                        "save-skill",
                        () => saveGlobalSkill(editingSkill.id.trim(), editingSkill.content),
                        t("已保存本地技能。", "Saved local skill."),
                      ).then(() => setEditingSkill(undefined))
                    }
                  >
                    {t("保存技能文件", "Save skill file")}
                  </button>
                  <button
                    type="button"
                    className="cg-pill-btn"
                    onClick={() => setEditingSkill(undefined)}
                  >
                    {t("取消", "Cancel")}
                  </button>
                </div>
              </div>
            )}
          </div>
        </details>
      </section>
    </form>
  );
}
