import { Select } from "../../components/ui/Select";
import { useId, useRef, useState } from "react";
import type { System, Workspace } from "../../api/client";
import { t, useLanguage } from "../../lib/i18n";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import layout from "../../styles/layout.module.css";
import conversation from "../../styles/conversation.module.css";
import panels from "../../styles/panels.module.css";
import members from "../../styles/member-editor.module.css";
import settings from "../../styles/settings.module.css";
import { errorText } from "../../lib/presentation";
import { Modal } from "../../components/ui/Modal";
import { DirectoryPicker } from "./DirectoryPicker";

const cx = scoped(
  base,
  controls,
  layout,
  conversation,
  panels,
  members,
  settings,
);

export type WorkspaceFormValue = Pick<
  Workspace,
  "id" | "name" | "description" | "root" | "revision"
>;

function toFormValue(current?: Workspace): WorkspaceFormValue {
  return {
    id: current?.id ?? "",
    name: current?.name ?? "",
    description: current?.description ?? "",
    root: current?.root ?? "",
    revision: current?.revision ?? 1,
  };
}

export function WorkspaceForm({
  current,
  system,
  close,
  save,
  onDelete,
}: {
  current?: Workspace;
  system: System;
  close: () => void;
  save: (value: WorkspaceFormValue) => Promise<void>;
  onDelete?: () => void;
}) {
  useLanguage();
  const [value, setValue] = useState<WorkspaceFormValue>(() =>
    toFormValue(current),
  );
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  const [browsing, setBrowsing] = useState(false);
  const browseButton = useRef<HTMLButtonElement>(null);
  const [customRoot, setCustomRoot] = useState(
    !!current?.root && !system.roots.includes(current.root),
  );
  const rootHelpID = useId();
  function updateRoot(root: string) {
    setError("");
    setValue((previous) => ({ ...previous, root }));
  }

  return (
    <Modal
      title={
        current
          ? t("编辑工作空间", "Edit Project")
          : t("创建工作空间", "New Project")
      }
      close={close}
    >
      <form
        id="workspace-form"
        onSubmit={(event) => {
          event.preventDefault();
          if (saving || browsing) return;
          setSaving(true);
          void save(value)
            .catch((error) => setError(errorText(error)))
            .finally(() => setSaving(false));
        }}
      >
        <label>
          {t("名称", "Name")}
          <input
            autoFocus
            required
            maxLength={100}
            value={value.name}
            onChange={(event) =>
              setValue({ ...value, name: event.target.value })
            }
            placeholder={t("例如：我的研究室", "e.g., Research Lab")}
          />
        </label>
        <label>
          {t("说明", "Description")}
          <textarea
            value={value.description}
            onChange={(event) =>
              setValue({ ...value, description: event.target.value })
            }
            placeholder={t(
              "这个空间想一起完成什么？",
              "What do you want to accomplish in this project?",
            )}
          />
        </label>
        <div className={cx("directory-location")}>
          <label>
            {t("本地资料目录", "Local folder")}
            <Select
              disabled={saving || browsing}
              value={customRoot ? "custom-root" : value.root}
              onChange={(selected) => {
                setError("");
                setCustomRoot(selected === "custom-root");
                if (selected !== "custom-root") updateRoot(selected);
              }}
            >
              <option value="">{t("暂不选择", "None")}</option>
              {system.roots.map((root) => (
                <option key={root}>{root}</option>
              ))}
              <option value="custom-root">
                {t("输入目录路径…", "Enter directory path…")}
              </option>
            </Select>
          </label>
          <button
            type="button"
            className="cg-pill-btn"
            ref={browseButton}
            aria-expanded={browsing}
            disabled={saving}
            onClick={() => setBrowsing((current) => !current)}
          >
            {t("浏览目录", "Browse")}
          </button>
        </div>
        {browsing && (
          <DirectoryPicker
            initialPath={value.root}
            restricted={system.roots.length > 0}
            close={() => {
              setBrowsing(false);
              browseButton.current?.focus();
            }}
            choose={(root) => {
              updateRoot(root);
              setCustomRoot(!system.roots.includes(root));
              setBrowsing(false);
              browseButton.current?.focus();
            }}
          />
        )}
        {customRoot && (
          <>
            <label>
              {t("目录路径", "Directory path")}
              <input
                disabled={saving || browsing}
                value={value.root}
                maxLength={4096}
                spellCheck={false}
                autoComplete="off"
                aria-describedby={rootHelpID}
                placeholder={t(
                  "例如：/完整路径/项目目录",
                  "e.g., /full/path/to/project",
                )}
                onChange={(event) => updateRoot(event.target.value)}
              />
            </label>
            <small id={rootHelpID}>
              {t(
                "填写本机文件夹的完整路径，支持 ~/。",
                "Enter the full path to a local folder (supports ~/). ",
              )}
              {system.roots.length > 0
                ? t(
                    "请选择上列允许目录或其子目录。",
                    "Choose one of the allowed roots above or a subdirectory.",
                  )
                : t(
                    "保存时会检查目录是否存在、可读。",
                    "Verified for existence and read access on save.",
                  )}
            </small>
          </>
        )}
        <small className={cx("muted")}>
          {t(
            "可以选择研究资料或多个项目的父目录。只有需要修改项目时，成员才会定位对应仓库。",
            "Choose a research folder or a parent folder with several projects. Members locate the repository when a project needs edits.",
          )}
        </small>
      </form>
      {error && (
        <p className={cx("error")} role="alert">
          {error}
        </p>
      )}
      <div className={cx("form-actions workspace-save-actions")}>
        <button type="button" className="cg-pill-btn" onClick={close}>
          {t("取消", "Cancel")}
        </button>
        <button
          form="workspace-form"
          className="cg-pill-btn primary"
          disabled={saving || browsing}
        >
          {saving ? t("保存中…", "Saving…") : t("保存工作空间", "Save project")}
        </button>
      </div>
      {onDelete && (
        <section className={cx("danger-zone")}>
          <p className={cx("muted")}>
            {t(
              "删除后，此空间的成员关联、会话、来源和产物都会被永久移除。全局成员档案会保留。",
              "Deleting permanently removes this project's member links, conversations, sources, and deliverables. Global member profiles are kept.",
            )}
          </p>
          <button
            type="button"
            className="cg-pill-btn danger"
            onClick={onDelete}
          >
            {t("删除工作空间", "Delete project")}
          </button>
        </section>
      )}
    </Modal>
  );
}
