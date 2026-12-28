import { useState } from "react";
import { saveWorkspaceMember, unlinkWorkspaceMember } from "../../api/client";
import type { Agent, WorkspaceMember } from "../../api/client";
import { t, useLanguage } from "../../lib/i18n";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import conversation from "../../styles/conversation.module.css";
import panels from "../../styles/panels.module.css";
import members from "../../styles/member-editor.module.css";
import settings from "../../styles/settings.module.css";
import { errorText, memberLabel } from "../../lib/presentation";
import { Avatar } from "../../components/ui/Avatar";
import { InfoTip } from "../../components/ui/InfoTip";
import { Modal } from "../../components/ui/Modal";
import { ToggleSwitch } from "../../components/ui/ToggleSwitch";

const cx = scoped(base, controls, conversation, panels, members, settings);

/**
 * The top member entry manages this workspace's relationships only. Global
 * profile fields and new profiles belong to Settings → Team members.
 */
export function WorkspaceMembersForm({
  agents,
  catalog,
  workspaceID,
  refresh,
  close,
}: {
  agents: Agent[];
  catalog: Agent[];
  workspaceID: string;
  refresh: () => Promise<void>;
  close: () => void;
}) {
  useLanguage();
  const profiles = [
    ...new Set([...agents.map((agent) => agent.id), ...catalog.map((agent) => agent.id)]),
  ].flatMap((id) => {
    const member = agents.find((agent) => agent.id === id);
    const profile = catalog.find((agent) => agent.id === id) ?? member;
    return profile ? [{ profile, member }] : [];
  });
  const [selectedID, setSelectedID] = useState(
    agents[0]?.id ?? catalog[0]?.id ?? "",
  );
  const selected =
    profiles.find(({ profile }) => profile.id === selectedID) ?? profiles[0];
  return (
    <Modal title={t("工作空间成员", "Project Members")} close={close}>
      <p className={cx("heading-with-tip muted")}>
        {t(
          "管理本空间的成员加入与启用状态。",
          "Manage project membership and status.",
        )}
        <InfoTip
          label={t("查看工作空间成员说明", "Project membership details")}
          content={t(
            "成员的工具与命令边界由「设置 → 执行权限」统一决定。编辑全局档案请前往「设置 → 团队成员」。移出仅撤销本空间访问，保留全局档案和历史记录。",
            "Tool and command boundaries follow Settings → Execution permissions. Edit global profiles under Settings → Team members. Removing only unlinks this project while preserving the global profile and history.",
          )}
        />
      </p>
      <div className={cx("member-picker")}>
        {profiles.map(({ profile, member }) => (
          <button
            type="button"
            key={profile.id}
            aria-label={`${memberLabel(profile)} · ${
              member ? t("已加入", "Joined") : t("可加入", "Available")
            }`}
            aria-pressed={selected?.profile.id === profile.id}
            onClick={() => setSelectedID(profile.id)}
          >
            <Avatar
              name={profile.display_name}
              avatar={profile.avatar}
              small
            />
            <span className={cx("member-picker-identity")}>
              <strong title={profile.display_name}>{profile.display_name}</strong>
              <small title={`@${profile.handle}`}>@{profile.handle}</small>
            </span>
            <span
              className={cx(
                "member-picker-status",
                member ? "member-picker-status-joined" : "",
              )}
            >
              {member ? t("已加入", "Joined") : t("可加入", "Available")}
            </span>
          </button>
        ))}
      </div>
      {selected && (
        <MemberGrant
          key={`${workspaceID}:${selected.profile.id}`}
          profile={selected.profile}
          membership={selected.member?.membership ?? undefined}
          workspaceID={workspaceID}
          refresh={refresh}
        />
      )}
    </Modal>
  );
}

function MemberGrant({
  profile,
  membership,
  workspaceID,
  refresh,
}: {
  profile: Agent;
  membership?: WorkspaceMember;
  workspaceID: string;
  refresh: () => Promise<void>;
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
      .then(refresh)
      .then(() => setSaved(true))
      .catch((error) => setError(errorText(error)))
      .finally(() => setBusy(false));
  };
  return (
    <form
      onSubmit={(event) => {
        event.preventDefault();
        submit(async () => {
          await saveWorkspaceMember(
            workspaceID,
            profile.id,
            Boolean(membership),
            { enabled },
            membership?.revision,
          );
        });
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
            setSaved(false);
            setEnabled(checked);
          }}
        />
      </div>
      {profile.disabled && (
        <p className={cx("muted")}>
          {t(
            "该成员已在全局停用，加入本空间也不会执行。",
            "This member is globally disabled and will not run even if added to this project.",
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
          {t("本空间成员设置已保存。", "Project member settings saved.")}
        </p>
      )}
      <div className={cx("form-actions")}>
        {membership && (
          <button
            type="button"
            className={`${cx("action-left")} cg-pill-btn danger`}
            disabled={busy}
            onClick={() =>
              submit(async () => {
                await unlinkWorkspaceMember(
                  workspaceID,
                  profile.id,
                  membership.revision,
                );
              })
            }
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
