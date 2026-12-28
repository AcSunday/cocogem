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

export type LearningEntryValue = {
  type: "habit" | "fact";
  scope: "global" | "skill" | "project";
  skill_id: string;
  title: string;
  body: string;
  pinned: boolean;
};

export function LearningEntryForm({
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
  onSave: (value: LearningEntryValue) => Promise<void>;
  onClose: () => void;
}) {
  useLanguage();
  const creating = mode === "create";
  const [entryType, setEntryType] = useState<LearningEntryValue["type"]>(
    entry?.type === "fact"
      ? "fact"
      : entry?.type === "habit"
        ? "habit"
        : defaultType,
  );
  const initialScope: "global" | "skill" | "project" =
    entry?.scope === "skill" ||
    entry?.scope === "project" ||
    entry?.scope === "global"
      ? entry.scope
      : entryType === "fact" && workspaceID
        ? "project"
        : "global";
  const [title, setTitle] = useState(entry?.title ?? "");
  const [body, setBody] = useState(entry?.body ?? "");
  const [scope, setScope] = useState<"global" | "skill" | "project">(
    initialScope,
  );
  const [skillID, setSkillID] = useState(
    entry?.skill_id || skills[0]?.id || "",
  );
  const [pinned, setPinned] = useState(entry?.pinned ?? false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");

  const dialogTitle =
    mode === "edit"
      ? entryType === "fact"
        ? t("编辑记住的信息", "Edit remembered fact")
        : t("编辑习惯", "Edit habit")
      : entryType === "fact"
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
        t(
          "请先选择一个项目再设为仅本项目。",
          "Select a project before choosing project scope.",
        ),
      );
      return;
    }
    setSaving(true);
    setError("");
    void onSave({
      type: entryType,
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

  const options = (
    <>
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
          {entryType === "habit" && skills.length > 0 && (
            <option value="skill">
              {t("特定技能（所有项目）", "Specific skill (all projects)")}
            </option>
          )}
          {workspaceID && (
            <option value="project">
              {t("仅当前项目", "Current project only")}
            </option>
          )}
        </Select>
      </div>

      {scope === "skill" && entryType === "habit" && skills.length > 0 && (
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
        {t(
          "置顶（长期未使用也不会自动降权）",
          "Pin (exempt from 60-day idle demotion)",
        )}
      </label>
    </>
  );
  const form = (
    <form className={cx("modalForm")} onSubmit={submit}>
      <div className={styles.entryTitle}>
        {creating && (
          <Select
            aria-label={t("类型", "Type")}
            value={entryType}
            onChange={(kind) => {
              if (kind !== "fact" && kind !== "habit") return;
              setEntryType(kind);
              if (kind === "fact" && scope === "skill") setScope("global");
            }}
          >
            <option value="habit">{t("习惯 (Habit)", "Habit")}</option>
            <option value="fact">{t("事实 (Fact)", "Fact")}</option>
          </Select>
        )}
        <div className={cx("field")}>
          <label
            className={creating ? cx("sr-only") : undefined}
            htmlFor="learning-entry-title"
          >
            {entryType === "fact"
              ? t("要点", "Summary")
              : t("一句话习惯", "Habit")}
          </label>
          <input
            id="learning-entry-title"
            type="text"
            value={title}
            maxLength={80}
            placeholder={t(
              "一句话概括要记住的规则或事实…",
              "Summarize the rule or fact…",
            )}
            onChange={(e) => setTitle(e.currentTarget.value)}
            autoFocus
          />
        </div>
      </div>

      <div className={cx("field")}>
        <label
          className={creating ? cx("sr-only") : undefined}
          htmlFor="learning-entry-body"
        >
          {t("补充说明（可选）", "Details (optional)")}
        </label>
        <textarea
          id="learning-entry-body"
          rows={creating ? 2 : 3}
          value={body}
          maxLength={400}
          placeholder={t(
            "补充触发条件或执行细节…",
            "Add details or when to apply it…",
          )}
          onChange={(e) => setBody(e.currentTarget.value)}
        />
      </div>

      {creating ? (
        <details className={styles.entryOptions}>
          <summary>
            {scope === "skill"
              ? skillLabel(skillID)
              : scope === "project"
                ? t("仅当前项目", "Current project")
                : t("所有项目", "All projects")}
            {pinned ? " · " + t("已置顶", "Pinned") : ""}
          </summary>
          {options}
        </details>
      ) : (
        options
      )}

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
        <button type="submit" className="cg-pill-btn primary" disabled={saving}>
          {saving
            ? t("保存中…", "Saving…")
            : creating
              ? t("保存记忆", "Save memory")
              : t("保存", "Save")}
        </button>
      </div>
    </form>
  );
  return mode === "create" ? (
    <section
      aria-label={dialogTitle}
      className={"cg-glass " + styles.createPanel}
    >
      {form}
    </section>
  ) : (
    <Modal title={dialogTitle} close={onClose}>
      {form}
    </Modal>
  );
}
