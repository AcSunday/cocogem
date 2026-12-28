import { useLayoutEffect, useRef, useState } from "react";
import {
  applyOfficialGlobalSkill,
  deleteCustomGlobalSkill,
  getGlobalSkills,
  ignoreOfficialGlobalSkillUpdate,
  openGlobalSkillsDir,
  restoreGlobalSkillBackup,
  saveGlobalSkill,
  type GlobalSkillsOverview,
} from "../../api/learning";
import { Icon } from "../../components/ui/Icon";
import { t } from "../../lib/i18n";
import { errorText, skillLabel } from "../../lib/presentation";
import ui from "../../styles/skill-files.module.css";

type SkillDraft = { id: string; content: string; isNew: boolean };

function reveal(node: HTMLElement | null) {
  node?.scrollIntoView?.({
    block: "nearest",
    behavior: window.matchMedia?.("(prefers-reduced-motion: reduce)")?.matches
      ? "instant"
      : "smooth",
  });
}

export function SkillFiles() {
  const panel = useRef<HTMLDetailsElement>(null);
  const editor = useRef<HTMLFormElement>(null);
  const feedback = useRef<HTMLParagraphElement>(null);
  const [files, setFiles] = useState<GlobalSkillsOverview>();
  const [draft, setDraft] = useState<SkillDraft>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const official =
    files?.skills?.filter(
      (item) =>
        item.update_available ||
        item.modified_locally ||
        item.has_backup ||
        item.local_error,
    ) ?? [];
  const custom = files?.custom_skills ?? [];

  // At the bottom of Settings, keep newly exposed controls within reach.
  const editing = !!draft;
  useLayoutEffect(() => {
    if (!panel.current?.open) return;
    reveal(feedback.current ?? editor.current ?? panel.current);
  }, [files, editing, error, notice]);

  const run = async (
    action: () => Promise<GlobalSkillsOverview | void>,
    success = "",
  ) => {
    if (busy) return;
    setBusy(true);
    setError("");
    setNotice("");
    try {
      const updated = await action();
      if (updated) setFiles(updated);
      setNotice(success);
      return true;
    } catch (cause) {
      setError(errorText(cause));
      return false;
    } finally {
      setBusy(false);
    }
  };
  const edit = (next?: SkillDraft) => {
    setError("");
    setNotice("");
    setDraft(next);
  };

  return (
    <details
      ref={panel}
      className={ui.files}
      onToggle={(event) => {
        if (!event.currentTarget.open) return;
        if (files) reveal(editor.current ?? event.currentTarget);
        else void run(getGlobalSkills);
      }}
    >
      <summary>
        <span className={ui.heading}>
          <strong>{t("高级", "Advanced")}</strong>
          <span>
            {t(
              "本地文件、官方更新与自定义技能",
              "Local files, official updates and custom skills",
            )}
          </span>
        </span>
        <Icon name="chevronDown" size={16} />
      </summary>
      <div className={ui.body}>
        <div className={ui.row}>
          <div>
            <h4>{t("全局技能目录", "Global skills folder")}</h4>
            <p>
              {t("项目中的 ", "Skills in a project’s ")}
              <code>.agents/skills</code>
              {t(
                " 始终可用，不受内置技能开关影响。",
                " folder stay available regardless of the built-in switches.",
              )}
            </p>
          </div>
          <button
            type="button"
            className="cg-pill-btn"
            disabled={busy}
            onClick={() =>
              void run(
                async () => {
                  await openGlobalSkillsDir();
                },
                t(
                  "已尝试打开本地技能目录。",
                  "Requested to open the local skills folder.",
                ),
              )
            }
          >
            <Icon name="folder" size={15} />
            {t("打开本地目录", "Open local folder")}
          </button>
        </div>
        {!files && busy && (
          <p role="status">{t("正在读取本地技能…", "Loading local skills…")}</p>
        )}
        {official.length > 0 && (
          <section className={ui.group}>
            <h4>
              {t("官方技能更新与本地改动", "Official updates & local edits")}
            </h4>
            {official.map((item) => (
              <div className={ui.change} key={item.skill_id}>
                <div className={ui.name}>
                  <strong>{skillLabel(item.skill_id)}</strong>
                  {item.modified_locally && (
                    <span>{t("本地已改", "Locally edited")}</span>
                  )}
                  {item.update_available && (
                    <span>{t("有官方新版", "Update available")}</span>
                  )}
                </div>
                {item.local_error && (
                  <p className={ui.error}>{item.local_error}</p>
                )}
                {item.official_diff && (
                  <pre className={ui.diffPreview}>{item.official_diff}</pre>
                )}
                <div className={ui.actions}>
                  {item.update_available && (
                    <>
                      <button
                        type="button"
                        className="cg-pill-btn primary"
                        disabled={busy || !!draft}
                        onClick={() =>
                          void run(
                            () => applyOfficialGlobalSkill(item.skill_id),
                            t("已应用官方新版。", "Applied official update."),
                          )
                        }
                      >
                        {t("应用官方新版", "Apply official update")}
                      </button>
                      <button
                        type="button"
                        className="cg-pill-btn"
                        disabled={busy || !!draft}
                        onClick={() =>
                          void run(
                            () =>
                              ignoreOfficialGlobalSkillUpdate(item.skill_id),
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
                      className="cg-pill-btn"
                      disabled={busy || !!draft}
                      onClick={() =>
                        void run(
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
                    className="cg-pill-btn"
                    disabled={busy || !!draft}
                    onClick={() =>
                      edit({
                        id: item.skill_id,
                        content: item.local_content ?? "",
                        isNew: false,
                      })
                    }
                  >
                    {t("编辑本地内容", "Edit local content")}
                  </button>
                </div>
              </div>
            ))}
          </section>
        )}
        {files && (
          <section className={ui.group}>
            <div className={ui.row}>
              <div>
                <h4>{t("自定义全局技能", "Custom global skills")}</h4>
                <p>
                  {t(
                    "新建的技能可在所有工作空间使用。",
                    "Available across all workspaces.",
                  )}
                </p>
              </div>
              <button
                type="button"
                className="cg-pill-btn"
                disabled={busy || !!draft}
                onClick={() =>
                  edit({
                    id: "",
                    isNew: true,
                    content:
                      "---\nname: my-skill\ndescription: Custom workflow.\n---\n\nWrite clear instructions.\n",
                  })
                }
              >
                <Icon name="plus" size={15} />
                {t("新建自定义技能", "New custom skill")}
              </button>
            </div>
            {custom.map((item) => (
              <div key={item.skill_id} className={ui.row}>
                <div>
                  <div className={ui.name}>
                    <strong>{item.name || item.skill_id}</strong>
                    {item.name && item.name !== item.skill_id && (
                      <span>{item.skill_id}</span>
                    )}
                  </div>
                  {item.local_error && (
                    <p className={ui.error}>{item.local_error}</p>
                  )}
                </div>
                <div className={ui.actions}>
                  <button
                    type="button"
                    className="cg-pill-btn"
                    disabled={busy || !!draft}
                    onClick={() =>
                      edit({
                        id: item.skill_id,
                        content: item.content ?? "",
                        isNew: false,
                      })
                    }
                  >
                    {t("编辑", "Edit")}
                  </button>
                  <button
                    type="button"
                    className="cg-pill-btn"
                    disabled={busy || !!draft}
                    onClick={() =>
                      void run(
                        () => deleteCustomGlobalSkill(item.skill_id),
                        t("已删除自定义技能。", "Deleted custom skill."),
                      )
                    }
                  >
                    {t("删除", "Delete")}
                  </button>
                </div>
              </div>
            ))}
          </section>
        )}
        {draft && (
          <form
            ref={editor}
            className={ui.editor}
            onSubmit={async (event) => {
              event.preventDefault();
              if (!draft.id.trim()) return;
              const saved = await run(
                () => saveGlobalSkill(draft.id.trim(), draft.content),
                t("已保存本地技能。", "Saved local skill."),
              );
              if (saved) setDraft(undefined);
            }}
          >
            {draft.isNew ? (
              <label>
                {t(
                  "技能标识（小写字母、数字或连字符）",
                  "Skill ID (lowercase letters, digits or hyphens)",
                )}
                <input
                  autoFocus
                  value={draft.id}
                  disabled={busy}
                  placeholder="my-workflow"
                  onChange={(event) =>
                    setDraft({ ...draft, id: event.currentTarget.value })
                  }
                />
              </label>
            ) : (
              <h4>
                {t("编辑", "Edit")} · {draft.id}
              </h4>
            )}
            <label>
              {t("技能内容", "Skill content")}
              <textarea
                className={ui.codeTextarea}
                autoFocus={!draft.isNew}
                disabled={busy}
                spellCheck={false}
                value={draft.content}
                onChange={(event) =>
                  setDraft({ ...draft, content: event.currentTarget.value })
                }
              />
            </label>
            <div className={ui.actions}>
              <button
                type="button"
                className="cg-pill-btn"
                disabled={busy}
                onClick={() => edit()}
              >
                {t("取消", "Cancel")}
              </button>
              <button
                type="submit"
                className="cg-pill-btn primary"
                disabled={!draft.id.trim() || busy}
              >
                {t("保存技能文件", "Save skill file")}
              </button>
            </div>
          </form>
        )}
        {error && (
          <p ref={feedback} role="alert" className={ui.error}>
            {error}
          </p>
        )}
        {notice && (
          <p ref={feedback} role="status">
            {notice}
          </p>
        )}
      </div>
    </details>
  );
}
