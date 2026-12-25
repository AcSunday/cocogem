import { useState } from "react";
import type { Agent, WorkspaceMember } from "../../api/client";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import layout from "../../styles/layout.module.css";
import conversation from "../../styles/conversation.module.css";
import panels from "../../styles/panels.module.css";
import members from "../../styles/member-editor.module.css";
import settings from "../../styles/settings.module.css";

const cx = scoped(
  base,
  controls,
  layout,
  conversation,
  panels,
  members,
  settings,
);
import { errorText } from "../../lib/presentation";
import { t } from "../../lib/i18n";
import { ToggleSwitch } from "../../components/ui/ToggleSwitch";

export function WorkspaceMembershipForm({
  agent,
  membership,
  save,
  unlink,
}: {
  agent: Agent;
  membership?: WorkspaceMember;
  save: (value: { enabled: boolean }) => Promise<void>;
  unlink: () => Promise<void>;
}) {
  const [enabled, setEnabled] = useState(membership?.enabled ?? true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [saved, setSaved] = useState(false);
  const submit = (action: () => Promise<void>) => {
    setBusy(true);
    setError("");
    setSaved(false);
    void action()
      .then(() => setSaved(true))
      .catch((failure) => setError(errorText(failure)))
      .finally(() => setBusy(false));
  };
  return (
    <form
      className={cx("membership-form")}
      onSubmit={(event) => {
        event.preventDefault();
        submit(() => save({ enabled }));
      }}
    >
      <div className={cx("status-toggle-card")}>
        <div className={cx("status-toggle-copy")}>
          <strong>{t("在本工作空间启用", "Enabled in this project")}</strong>
          <small>
            {enabled
              ? t(
                  "已启用 · 可参与本空间会话与任务",
                  "Active · Participates in this project",
                )
              : t(
                  "已暂停 · 保留关联但暂不执行",
                  "Paused · Linked but won't run here",
                )}
          </small>
        </div>
        <ToggleSwitch
          checked={enabled}
          disabled={busy}
          ariaLabel={t("在本工作空间启用", "Enabled in this project")}
          onChange={(checked) => {
            setEnabled(checked);
            setSaved(false);
          }}
        />
      </div>
      <p className={cx("member-note")}>
        {agent.disabled
          ? t(
              "该成员已在全局停用，加入本空间也不会执行。",
              "This member is globally disabled and will not run even if added to this project.",
            )
          : t(
              "成员的工具与命令边界由设置中的全局权限决定；此处只管理是否加入与是否启用。",
              "Tool and command boundaries follow the global permission mode; manage project membership and enabled state here.",
            )}
        {t(
          "移出仅撤销本空间访问，保留全局档案与历史记录。",
          " Removing only unlinks this project while preserving the global profile and history.",
        )}
      </p>
      {error && (
        <p role="alert" className={cx("error")}>
          {error}
        </p>
      )}
      {saved && (
        <p role="status">
          {t("本空间成员设置已保存。", "Project member settings saved.")}
        </p>
      )}
      <div className={cx("form-actions")}>
        {membership && (
          <button
            type="button"
            className={`${cx("action-left")} cg-pill-btn danger`}
            disabled={busy}
            onClick={() => submit(unlink)}
          >
            {t("移出本工作空间", "Remove from project")}
          </button>
        )}
        <button type="submit" className="cg-pill-btn primary" disabled={busy}>
          {busy
            ? t("保存中…", "Saving…")
            : membership
              ? t("保存本空间设置", "Save project settings")
              : t("加入本工作空间", "Add to project")}
        </button>
      </div>
    </form>
  );
}
