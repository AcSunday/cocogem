import type {
  Agent,
  Artifact,
  Run,
  Settings,
  SettingsInput,
  Source,
  System,
  Thread,
  ThreadView,
  Workspace,
} from "../api/client";
import { ArtifactReader } from "../features/conversation/ArtifactReader";
import { ConfirmDialog } from "../components/ui/ConfirmDialog";
import { MediaLightbox } from "../components/ui/MediaLightbox";
import { FileViewerModal } from "../features/conversation/FileViewerModal";
import {
  SettingsDialog,
  SnapshotDialog,
  type SettingsTab,
} from "../features/settings/SettingsDialog";
import { TaskBudgetDialog } from "../features/tasks/TaskBudgetDialog";
import { ThreadForm } from "../features/conversation/ThreadForm";
import { ThreadRenameForm } from "../features/conversation/ThreadRenameForm";
import { WorkspaceForm } from "../features/workspace/WorkspaceForm";
import { WorkspaceMembersForm } from "../features/members/WorkspaceMembersForm";
import {
  createThread,
  deleteGlobalAgent,
  deleteWorkspace,
  getSettings,
  saveGlobalAgent,
  saveWorkspace,
  updateThread,
} from "../api/client";
import type { Appearance } from "../components/ui/AppearanceSelect";
import type {
  BudgetFieldKey,
  ExecutionMode,
  PatchSettingsOptions,
} from "../features/settings/useGlobalSettings";
import type { MediaPreview } from "../lib/fileRefs";
import { t, useLanguage } from "../lib/i18n";
import { errorText } from "../lib/presentation";

export type ModalState =
  | { kind: "workspace" | "edit-workspace" | "agents" }
  | { kind: "settings"; tab?: SettingsTab }
  | { kind: "task-budget"; taskID: string; highlight?: BudgetFieldKey }
  | { kind: "thread" }
  | { kind: "edit-thread"; thread?: Thread }
  | { kind: "snapshot"; run: Run }
  | { kind: "artifact" }
  | {
      kind: "file-viewer";
      threadID: string;
      path: string;
      startLine?: number;
      endLine?: number;
      initialTab?: "file" | "diff";
    }
  | { kind: "rename-thread"; thread: Thread }
  | { kind: "delete-workspace"; workspace: Workspace };

export function AppModals({
  modal,
  close,
  system,
  setSystem,
  workspace,
  workspaceID,
  agents,
  globalAgents,
  view,
  settings,
  setSettings,
  saveSettings,
  refreshSettings,
  executionMode,
  onExecutionModeChange,
  permissionLoading,
  permissionError,
  permissionThreadID,
  permissionThreadTitle,
  artifact,
  threads,
  lock,
  navigate,
  loadSpaces,
  loadMembers,
  loadThreads,
  loadGlobalAgents,
  setView,
  setArtifactRef,
  setPanelOpen,
  setError,
  openSource,
  saveFeedback,
  appearance,
  onAppearance,
  setModal,
  lightbox,
  closeLightbox,
  onOpenMedia,
}: {
  modal: ModalState | null;
  setModal: (value: ModalState | null) => void;
  close: () => void;
  lightbox?: MediaPreview | null;
  closeLightbox?: () => void;
  onOpenMedia?: (preview: MediaPreview) => void;
  system?: System;
  setSystem: (value: System) => void;
  workspace?: Workspace;
  workspaceID: string;
  agents: Agent[];
  globalAgents: Agent[];
  view?: ThreadView;
  settings?: Settings;
  setSettings: (value: Settings) => void;
  artifact?: Artifact;
  threads: Thread[];
  lock: () => Promise<void>;
  navigate: (ws: string, th?: string) => void;
  loadSpaces: () => Promise<Workspace[]>;
  loadMembers: (id: string) => Promise<void>;
  loadThreads: (id: string) => Promise<void>;
  loadGlobalAgents: () => Promise<void>;
  setView: (
    update: (current: ThreadView | undefined) => ThreadView | undefined,
  ) => void;
  setArtifactRef: (value?: Artifact) => void;
  setPanelOpen: (value: boolean) => void;
  setError: (value: string) => void;
  openSource: (value: Source | string) => void;
  saveFeedback: (value: string) => Promise<void>;
  appearance: Appearance;
  onAppearance: (value: Appearance) => void;
  /** Field-merge settings save shared with the Composer permission select. */
  saveSettings?: (
    value: SettingsInput,
    options?: PatchSettingsOptions,
  ) => Promise<Settings>;
  refreshSettings?: () => Promise<Settings | undefined>;
  executionMode?: ExecutionMode;
  onExecutionModeChange?: (mode: ExecutionMode) => Promise<unknown>;
  permissionLoading?: boolean;
  permissionError?: string;
  permissionThreadID?: string;
  permissionThreadTitle?: string;
}) {
  useLanguage();
  return (
    <>
      {(modal?.kind === "workspace" || modal?.kind === "edit-workspace") &&
        system && (
          <WorkspaceForm
            current={modal.kind === "edit-workspace" ? workspace : undefined}
            system={system}
            globalPRPolicy={settings?.pr_delivery_policy}
            close={close}
            onDelete={
              modal.kind === "edit-workspace" && workspace
                ? () => setModal({ kind: "delete-workspace", workspace })
                : undefined
            }
            save={async (value) => {
              const editing = modal.kind === "edit-workspace" ? workspace : undefined;
              const hadPR = Boolean(
                editing?.repo_url ||
                  editing?.base_branch ||
                  editing?.pr_provider ||
                  editing?.pr_custom_command ||
                  editing?.pr_delivery_override,
              );
              const hasPR = Boolean(
                value.repo_url ||
                  value.base_branch ||
                  value.pr_provider ||
                  value.pr_custom_command ||
                  value.pr_delivery_override,
              );
              const saved = await saveWorkspace(
                value.id,
                {
                  name: value.name,
                  description: value.description,
                  root: value.root,
                  ...(hadPR || hasPR
                    ? {
                        repo_url: value.repo_url ?? "",
                        base_branch: value.base_branch ?? "",
                        pr_provider: value.pr_provider ?? "",
                        pr_custom_command: value.pr_custom_command ?? "",
                        pr_delivery_override:
                          value.pr_delivery_override ?? null,
                      }
                    : {}),
                },
                value.revision,
              );
              await loadSpaces();
              close();
              if (!value.id) navigate(saved.id);
            }}
          />
        )}
      {modal?.kind === "agents" && workspaceID && (
        <WorkspaceMembersForm
          agents={agents}
          catalog={globalAgents}
          workspaceID={workspaceID}
          refresh={() => loadMembers(workspaceID)}
          close={close}
        />
      )}
      {(modal?.kind === "thread" || modal?.kind === "edit-thread") &&
        workspace && (
          <ThreadForm
            current={
              modal.kind === "edit-thread"
                ? (modal.thread ?? view?.thread)
                : undefined
            }
            agents={agents.filter((agent) => !agent.disabled)}
            defaultCoordinatorID={settings?.default_coordinator_id}
            maxMembers={system?.limits?.thread_members ?? 32}
            close={close}
            save={async (value) => {
              const th = value.id
                ? await updateThread(
                    value.id,
                    {
                      title: value.title,
                      agent_ids: value.agent_ids,
                      coordinator_id: value.coordinator_id,
                    },
                    value.revision,
                  )
                : await createThread(workspaceID, {
                    title: value.title,
                    agent_ids: value.agent_ids,
                    coordinator_id: value.coordinator_id,
                  });
              if (value.id)
                setView((current) =>
                  current?.thread.id === th.id
                    ? { ...current, thread: th }
                    : current,
                );
              close();
              await loadThreads(workspaceID);
              if (!value.id) navigate(workspaceID, th.id);
            }}
          />
        )}
      {modal?.kind === "snapshot" && (
        <SnapshotDialog run={modal.run} close={close} />
      )}
      {modal?.kind === "settings" && system && (
        <SettingsDialog
          key={modal.tab ?? "default"}
          initialTab={modal.tab}
          system={system}
          setSystem={setSystem}
          close={close}
          lock={lock}
          settings={settings}
          saveSettings={saveSettings}
          refreshSettings={refreshSettings}
          agents={globalAgents}
          saveAgent={async (value) => {
            const saved = await saveGlobalAgent(
              value.id,
              value,
              value.revision,
            );
            await loadGlobalAgents();
            if (workspaceID) await loadMembers(workspaceID);
            return saved;
          }}
          deleteAgent={async (agent) => {
            await deleteGlobalAgent(agent.id, agent.revision);
            // The profile is gone even if a follow-up refresh fails; keep the
            // delete confirmed and let the next navigation reload stale lists.
            await loadGlobalAgents().catch(() => {});
            if (workspaceID) await loadMembers(workspaceID).catch(() => {});
            setView((current) => {
              if (!current || !current.thread.agent_ids?.includes(agent.id))
                return current;
              const agentIDs = current.thread.agent_ids.filter(
                (id) => id !== agent.id,
              );
              return {
                ...current,
                thread: {
                  ...current.thread,
                  agent_ids: agentIDs,
                  coordinator_id:
                    current.thread.coordinator_id === agent.id
                      ? (agentIDs[0] ?? "")
                      : current.thread.coordinator_id,
                  revision: current.thread.revision + 1,
                },
              };
            });
            await getSettings()
              .then(setSettings)
              .catch(() => {});
          }}
          onTrashChanged={() => loadThreads(workspaceID)}
          appearance={appearance}
          onAppearance={onAppearance}
          executionMode={executionMode}
          onExecutionModeChange={onExecutionModeChange}
          permissionLoading={permissionLoading}
          permissionError={permissionError}
          permissionThreadID={permissionThreadID}
          permissionThreadTitle={permissionThreadTitle}
        />
      )}
      {modal?.kind === "task-budget" && (
        <TaskBudgetDialog
          taskID={modal.taskID}
          highlight={modal.highlight}
          close={close}
        />
      )}
      {modal?.kind === "artifact" && artifact && (
        <ArtifactReader
          artifact={artifact}
          sources={view?.sources ?? []}
          members={agents}
          messages={view?.messages.items}
          close={close}
          onFeedback={(value) => void saveFeedback(value)}
          onReference={() => {
            setArtifactRef(artifact);
            close();
            setPanelOpen(false);
            requestAnimationFrame(() =>
              document.getElementById("composer-input")?.focus(),
            );
          }}
          onSource={(id) => {
            close();
            openSource(id);
          }}
          onOpenMedia={onOpenMedia}
          onOpenFile={
            artifact.thread_id || view?.thread.id
              ? (ref) =>
                  setModal({
                    kind: "file-viewer",
                    threadID: artifact.thread_id || view?.thread.id || "",
                    path: ref.path,
                    startLine: ref.startLine,
                    endLine: ref.endLine,
                    initialTab: ref.tab,
                  })
              : undefined
          }
          onError={(error) => setError(errorText(error))}
        />
      )}
      {modal?.kind === "file-viewer" && (
        <FileViewerModal
          threadID={modal.threadID}
          path={modal.path}
          startLine={modal.startLine}
          endLine={modal.endLine}
          initialTab={modal.initialTab}
          onOpenMedia={onOpenMedia}
          close={close}
        />
      )}
      {modal?.kind === "rename-thread" && (
        <ThreadRenameForm
          thread={modal.thread}
          close={close}
          save={async (title) => {
            // The title-only update leaves members, coordinator and workflow untouched.
            const saved = await updateThread(
              modal.thread.id,
              { title },
              modal.thread.revision,
            );
            setView((current) =>
              current?.thread.id === saved.id
                ? { ...current, thread: saved }
                : current,
            );
            close();
            await loadThreads(workspaceID);
          }}
        />
      )}
      {modal?.kind === "delete-workspace" && (
        <ConfirmDialog
          title={t("删除工作空间", "Delete Project")}
          action={t("删除工作空间", "Delete Project")}
          close={close}
          confirm={async () => {
            await deleteWorkspace(modal.workspace.id);
            close();
            const spaces = await loadSpaces();
            navigate(spaces[0]?.id ?? "");
          }}
        >
          <p>
            {t(
              `“${modal.workspace.name}”及其中的 ${threads.length} 个会话、成员关联、来源和产物会被永久删除，无法恢复。全局成员档案会保留。`,
              `“${modal.workspace.name}” and its ${threads.length} conversation(s), member links, sources, and deliverables will be permanently deleted and cannot be recovered. Global member profiles will be kept.`,
            )}
          </p>
        </ConfirmDialog>
      )}
      {lightbox && closeLightbox && (
        <MediaLightbox preview={lightbox} close={closeLightbox} />
      )}
    </>
  );
}
