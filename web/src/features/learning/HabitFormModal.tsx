import { useState, type FormEvent } from "react";
import type { System } from "../../api/client";
import type { LearningEntry } from "../../api/learning";
import { Modal } from "../../components/ui/Modal";
import { Select } from "../../components/ui/Select";
import { t, useLanguage } from "../../lib/i18n";
import { errorText, skillLabel } from "../../lib/presentation";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import styles from "../../styles/learning.module.css";

const cx = scoped(base, controls, styles);

export type HabitFormValue = {
  type: "habit" | "fact";
  scope: "global" | "skill" | "project";
  skill_id: string;
  title: string;
  body: string;
  pinned: boolean;
};

export function HabitFormModal({
  mode,
  defaultType,
  workspaceID,
  skills = [],
  entry,
  onSave,
  onClose,
}: {
  mode: "create" | "edit";
  defaultType: "habit" | "fact";
  workspaceID: string;
  skills?: NonNullable<System["skills"]>;
  entry?: LearningEntry;
  onSave: (value: HabitFormValue) => Promise<void>;
  onClose: () => void;
}) {
  useLanguage();
  const initialType =
    (entry?.type === "fact" ? "fact" : entry?.type === "habit" ? "habit" : defaultType);
  const initialScope: "global" | "skill" | "project" =
    entry?.scope === "skill" || entry?.scope === "project" || entry?.scope === "global"
      ? entry.scope
      : initialType === "fact" && workspaceID
        ? "project"
        : "global";
  const [title, setTitle] = useState(entry?.title ?? "");
  const [body, setBody] = useState(entry?.body ?? "");
  const [scope, setScope] = useState<"global" | "skill" | "project">(initialScope);
  const [skillID, setSkillID] = useState(entry?.skill_id || skills[0]?.id || "");
  const [pinned, setPinned] = useState(entry?.pinned ?? false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");

  const dialogTitle =
    mode === "edit"
      ? initialType === "fact"
        ? t("编辑记住的信息", "Edit remembered fact")
        : t("编辑习惯", "Edit habit")
      : initialType === "fact"
        ? t("手动记住一条", "Remember a fact")
        : t("告诉它一个习惯", "Teach a habit");

  const submit = (event: FormEvent) => {
    event.preventDefault();
    const trimmed = title.trim();
    if (!trimmed) {
      setError(t("请先填写标题。", "Please enter a title."));
      return;
    }
    if (scope === "skill" && !skillID) {
      setError(t("请选择对应的技能。", "Please select a skill."));
      return;
    }
    if (scope === "project" && !workspaceID) {
      setError(
        t("请先选择一个项目再设为仅本项目。", "Select a project before choosing project scope."),
      );
      return;
    }
    setSaving(true);
    setError("");
    void onSave({
      type: initialType,
      scope,
      skill_id: scope === "skill" ? skillID : "",
      title: trimmed,
      body: body.trim(),
      pinned,
    })
      .then(() => onClose())
      .catch((failure) => {
        setError(errorText(failure));
        setSaving(false);
      });
  };

  return (
    <Modal title={dialogTitle} close={onClose}>
      <form className={cx("modalForm")} onSubmit={submit}>
        <div className={cx("field")}>
          <label htmlFor="learning-entry-title">
            {initialType === "fact" ? t("要点", "Summary") : t("一句话习惯", "Habit")}
          </label>
          <input
            id="learning-entry-title"
            type="text"
            value={title}
            maxLength={80}
            placeholder={
              initialType === "fact"
                ? t("例如：这个仓库使用 pnpm 安装依赖", "e.g. This repo uses pnpm")
                : t("例如：交付 CSV 前检查 UTF-8 BOM", "e.g. Check UTF-8 BOM before delivering CSV")
            }
            onChange={(e) => setTitle(e.currentTarget.value)}
            autoFocus
          />
        </div>

        <div className={cx("field")}>
          <label htmlFor="learning-entry-body">
            {t("补充说明（可选）", "Details (optional)")}
          </label>
          <textarea
            id="learning-entry-body"
            rows={3}
            value={body}
            maxLength={400}
            placeholder={
              initialType === "fact"
                ? t("写清适用范围或注意事项", "Add context or caveats")
                : t("写清具体做法", "Describe how to follow it")
            }
            onChange={(e) => setBody(e.currentTarget.value)}
          />
        </div>

        <div className={cx("field")}>
          <label htmlFor="learning-entry-scope">{t("生效范围", "Scope")}</label>
          <Select
            id="learning-entry-scope"
            aria-label={t("生效范围", "Scope")}
            value={scope}
            onChange={(selected) =>
              setScope(selected as "global" | "skill" | "project")
            }
          >
            <option value="global">{t("所有项目", "All projects")}</option>
            {initialType === "habit" && skills.length > 0 && (
              <option value="skill">{t("特定技能（所有项目）", "Specific skill (all projects)")}</option>
            )}
            {workspaceID && (
              <option value="project">{t("仅当前项目", "Current project only")}</option>
            )}
          </Select>
        </div>

        {scope === "skill" && initialType === "habit" && skills.length > 0 && (
          <div className={cx("field")}>
            <label htmlFor="learning-entry-skill">{t("对应技能", "Skill")}</label>
            <Select
              id="learning-entry-skill"
              aria-label={t("对应技能", "Skill")}
              value={skillID}
              onChange={setSkillID}
            >
              {skills.map((skill) => (
                <option key={skill.id} value={skill.id}>
                  {skillLabel(skill.id)}
                </option>
              ))}
            </Select>
          </div>
        )}

        <label className={cx("checkRow")}>
          <input
            type="checkbox"
            checked={pinned}
            onChange={(e) => setPinned(e.currentTarget.checked)}
          />
          {t("置顶（长期未使用也不会自动降权）", "Pin (exempt from 60-day idle demotion)")}
        </label>

        {error && (
          <p role="alert" className={cx("error")}>
            {error}
          </p>
        )}

        <div className={cx("modalActions")}>
          <button
            type="button"
            className="cg-pill-btn"
            onClick={onClose}
            disabled={saving}
          >
            {t("取消", "Cancel")}
          </button>
          <button
            type="submit"
            className="cg-pill-btn primary"
            disabled={saving}
          >
            {saving ? t("保存中…", "Saving…") : t("保存", "Save")}
          </button>
        </div>
      </form>
    </Modal>
  );
}
