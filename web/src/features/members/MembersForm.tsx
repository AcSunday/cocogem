import { useState } from "react";
import type { Agent, System, WorkspaceMember } from "../../api/client";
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
import { t, useLanguage } from "../../lib/i18n";
import { firstUnusedCatAvatar } from "../../lib/cats";
import { Avatar } from "../../components/ui/Avatar";
import { ConfirmDialog } from "../../components/ui/ConfirmDialog";
import { Icon } from "../../components/ui/Icon";
import { Modal } from "../../components/ui/Modal";
import { MemberEditor } from "./MemberEditor";

export function MembersForm({
  agents,
  system,
  workspaceID,
  catalog,
  global,
  embedded,
  saveMembership,
  unlink,
  close,
  save,
  remove,
}: {
  agents: Agent[];
  system: System;
  workspaceID: string;
  catalog?: Agent[];
  global?: boolean;
  embedded?: boolean;
  saveMembership?: (
    agent: Agent,
    member: WorkspaceMember | undefined,
    value: { enabled: boolean },
  ) => Promise<void>;
  unlink?: (member: WorkspaceMember) => Promise<void>;
  close: () => void;
  save: (value: Agent) => Promise<Agent>;
  remove?: (agent: Agent) => Promise<void>;
}) {
  useLanguage();
  const executor =
    system.executors?.find((item) => item.installed && item.supported !== false)
      ?.id ?? "claude";
  const blank = (existing: Agent[]): Agent => ({
    id: "",
    workspace_id: workspaceID,
    display_name: "",
    handle: "",
    avatar: firstUnusedCatAvatar(existing),
    aliases: [],
    role_description: "",
    executor,
    model: "default",
    disabled: false,
    revision: 1,
  });
  const [editing, setEditing] = useState<{ key: string; agent: Agent } | null>(
    null,
  );
  // Keep saved profiles visible on the list even before a parent refresh lands.
  const [savedProfiles, setSavedProfiles] = useState<Record<string, Agent>>({});
  const [deleted, setDeleted] = useState<Set<string>>(() => new Set());
  const [deleting, setDeleting] = useState<Agent>();
  // A parent refresh at the same or newer revision wins over the local copy.
  const profiles = (catalog ?? agents)
    .filter((agent) => !deleted.has(agent.id))
    .map((agent) => {
      const saved = savedProfiles[agent.id];
      return saved && saved.revision > agent.revision ? saved : agent;
    });
  for (const saved of Object.values(savedProfiles))
    if (!deleted.has(saved.id) && !profiles.some((agent) => agent.id === saved.id))
      profiles.push(saved);
  const body = editing ? (
    <MemberEditor
      key={editing.key}
      agent={editing.agent}
      existingProfiles={profiles}
      system={system}
      catalog={catalog}
      global={global}
      membership={
        agents.find((agent) => agent.id === editing.agent.id)?.membership ??
        undefined
      }
      saveMembership={saveMembership}
      unlink={unlink}
      save={save}
      onSaved={(agent) =>
        setSavedProfiles((current) => ({ ...current, [agent.id]: agent }))
      }
      onBack={() => setEditing(null)}
    />
  ) : (
    <div
      className={cx("member-list")}
      aria-label={t("成员列表", "Member list")}
    >
      {profiles.map((agent) => (
        <div className={cx("member-row")} key={agent.id}>
          <button
            type="button"
            className={cx("member-card")}
            onClick={() => setEditing({ key: agent.id, agent })}
          >
            <Avatar
              name={agent.display_name}
              avatar={agent.avatar}
              executor={agent.executor}
              size={40}
            />
            <span className={cx("member-info")}>
              <strong>
                {agent.display_name || t("未命名成员", "Unnamed member")}
              </strong>
              <span className={cx("member-handle")}>
                <span>@{agent.handle || t("未设置", "unset")}</span>
                {agent.executor ? <span> · {agent.executor}</span> : null}
              </span>
              <small>
                {agent.role_description || t("未填写职责", "No role description")}
                {catalog && !global
                  ? agents.some((item) => item.id === agent.id)
                    ? t(" · 已加入", " · Joined")
                    : t(" · 未加入", " · Not joined")
                  : ""}
              </small>
            </span>
          </button>
          {remove && (
            <button
              type="button"
              className={cx("member-delete")}
              aria-label={t(
                `删除成员 ${agent.display_name || "未命名成员"}`,
                `Delete member ${agent.display_name || "Unnamed member"}`,
              )}
              title={t("删除成员", "Delete member")}
              onClick={() => setDeleting(agent)}
            >
              <Icon name="trash" size={15} />
            </button>
          )}
        </div>
      ))}
      <button
        type="button"
        className={cx("member-card add-member")}
        onClick={() => setEditing({ key: "new", agent: blank(profiles) })}
      >
        {t("＋ 新成员", "＋ New member")}
      </button>
    </div>
  );
  return (
    <>
      {embedded ? (
        body
      ) : (
        <Modal
          title={t("成员与称呼", "Members & Handles")}
          close={close}
          wide
        >
          {body}
        </Modal>
      )}
      {deleting && remove && (
        <ConfirmDialog
          title={t("删除成员", "Delete Member")}
          action={t("确认删除", "Confirm delete")}
          close={() => setDeleting(undefined)}
          confirm={async () => {
            await remove(deleting);
            setDeleted((current) => new Set(current).add(deleting.id));
            setSavedProfiles((current) => {
              const next = { ...current };
              delete next[deleting.id];
              return next;
            });
            if (editing?.agent.id === deleting.id) setEditing(null);
            setDeleting(undefined);
          }}
        >
          <p>
            {t(
              `删除成员「${deleting.display_name || "未命名成员"}」？`,
              `Delete member “${deleting.display_name || "Unnamed member"}”?`,
            )}
          </p>
          <p className={cx("muted")}>
            {t(
              "该成员的全局档案和所有工作空间关系会被移除；历史消息、Run 快照和已完成任务记录保留不变。此操作无法撤销。",
              "This removes the member's global profile and project links; historical messages, run snapshots, and completed task records are preserved. This action cannot be undone.",
            )}
          </p>
        </ConfirmDialog>
      )}
    </>
  );
}
