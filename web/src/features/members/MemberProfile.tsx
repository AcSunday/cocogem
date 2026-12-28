import { useState, type ComponentProps } from "react";
import type { Agent, System } from "../../api/client";
import { t } from "../../lib/i18n";
import { firstUnusedCatAvatar } from "../../lib/cats";
import { ConfirmDialog } from "../../components/ui/ConfirmDialog";
import { Icon } from "../../components/ui/Icon";
import ui from "../../styles/member-editor.module.css";
import { MemberEditor } from "./MemberEditor";

function blankProfile(
  system: System,
  existing: Agent[],
  workspaceID: string,
): Agent {
  const executor =
    system.executors?.find((item) => item.installed && item.supported !== false)
      ?.id ?? "claude";
  return {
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
  };
}

export function MemberProfile({
  agent,
  system,
  profiles,
  workspaceID = "",
  onBack,
  remove,
  onSaved,
  ...props
}: Omit<
  ComponentProps<typeof MemberEditor>,
  "agent" | "existingProfiles" | "onSaved"
> & {
  agent?: Agent;
  profiles: Agent[];
  workspaceID?: string;
  remove?: (agent: Agent) => Promise<void>;
  onSaved?: (agent: Agent) => void;
  onBack: () => void;
}) {
  const [profile, setProfile] = useState(
    () => agent ?? blankProfile(system, profiles, workspaceID),
  );
  const [deleting, setDeleting] = useState<Agent>();
  return (
    <>
      <MemberEditor
        {...props}
        system={system}
        existingProfiles={profiles}
        agent={profile}
        onSaved={(saved) => {
          setProfile(saved);
          onSaved?.(saved);
        }}
        actions={(busy) =>
          remove && profile.id ? (
            <button
              type="button"
              disabled={busy}
              className={ui["member-delete"]}
              aria-label={t(
                "删除成员 " + profile.display_name,
                "Delete member " + profile.display_name,
              )}
              title={t("删除成员", "Delete member")}
              onClick={() => setDeleting(profile)}
            >
              <Icon name="trash" size={15} />
            </button>
          ) : undefined
        }
      />
      {deleting && remove && (
        <ConfirmDialog
          title={t("删除成员", "Delete Member")}
          action={t("确认删除", "Confirm delete")}
          close={() => setDeleting(undefined)}
          confirm={async () => {
            await remove(deleting);
            setDeleting(undefined);
            onBack();
          }}
        >
          <p>
            {t(
              `删除成员「${deleting.display_name || "未命名成员"}」？`,
              `Delete member “${deleting.display_name || "Unnamed member"}”?`,
            )}
          </p>
          <p>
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
