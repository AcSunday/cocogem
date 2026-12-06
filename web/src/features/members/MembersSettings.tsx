import { useEffect, useState } from "react";
import type { ComponentProps } from "react";
import {
  listGlobalAgents,
  saveWorkspaceMember,
  unlinkWorkspaceMember,
} from "../../api/client";
import type { Agent } from "../../api/client";
import { t, useLanguage } from "../../lib/i18n";
import { errorText } from "../../lib/presentation";
import { Modal } from "../../components/ui/Modal";
import { MembersForm } from "./MembersForm";

export function MembersSettings({
  refresh,
  ...props
}: ComponentProps<typeof MembersForm> & { refresh: () => Promise<void> }) {
  useLanguage();
  const [catalog, setCatalog] = useState<Agent[]>();
  const [error, setError] = useState("");
  const load = async () => {
    const result = await listGlobalAgents();
    setCatalog(result.items ?? []);
  };
  useEffect(() => {
    let canceled = false;
    void listGlobalAgents()
      .then((result) => {
        if (!canceled) setCatalog(result.items ?? []);
      })
      .catch((error) => {
        if (!canceled) setError(errorText(error));
      });
    return () => {
      canceled = true;
    };
  }, []);
  if (!catalog) {
    const loading = error ? (
      <p role="alert">{error}</p>
    ) : (
      <p role="status">
        {t("正在读取全局成员…", "Loading global members…")}
      </p>
    );
    return props.embedded ? (
      loading
    ) : (
      <Modal
        title={t("成员与称呼", "Members & Handles")}
        close={props.close}
      >
        {loading}
      </Modal>
    );
  }
  return (
    <MembersForm
      {...props}
      catalog={catalog}
      save={async (value) => {
        const saved = await props.save(value);
        await load();
        return saved;
      }}
      remove={
        props.remove
          ? async (agent) => {
              await props.remove!(agent);
              await refresh();
              try {
                await load();
              } catch (failure) {
                setError(errorText(failure));
              }
            }
          : undefined
      }
      saveMembership={
        props.workspaceID && !props.global
          ? async (agent, member, grant) => {
              await saveWorkspaceMember(
                props.workspaceID,
                agent.id,
                Boolean(member),
                { enabled: grant.enabled },
                member?.revision,
              );
              await refresh();
            }
          : undefined
      }
      unlink={
        props.workspaceID && !props.global
          ? async (member) => {
              await unlinkWorkspaceMember(
                props.workspaceID,
                member.agent_id,
                member.revision,
              );
              await refresh();
            }
          : undefined
      }
    />
  );
}
