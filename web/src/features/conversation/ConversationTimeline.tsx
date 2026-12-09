import {
  terminal,
  type Agent,
  type Artifact,
  type Attempt,
  type Event,
  type Message,
  type Run,
  type Source,
  type Step,
  type ThreadView,
  type ToolPermissionRequest,
} from "../../api/client";
import type { ModalState } from "../../app/AppModals";
import { outstandingStepFailures, type RunTurn } from "../../lib/retry";
import { t } from "../../lib/i18n";
import {
  GOD_PERSPECTIVE,
  filterByPerspective,
  type Perspective,
} from "../../lib/visibility";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import layout from "../../styles/layout.module.css";
import conversation from "../../styles/conversation.module.css";
import panels from "../../styles/panels.module.css";
import {
  PermissionDecision,
  type PermissionGrantScope,
} from "../permissions/PermissionDecision";
import { ConversationTask } from "./ConversationTaskBar";
import { RunSegment } from "./RunSegment";

const cx = scoped(base, controls, layout, conversation, panels);

export function ConversationTimeline({
  view,
  runs,
  turns,
  inspectedRun,
  currentRun,
  threadID,
  workspaceID,
  agents,
  perspective = GOD_PERSPECTIVE,
  artifacts,
  messages,
  stepsByRun,
  attemptsByRun,
  connection,
  latestLiveness,
  events,
  busy,
  active,
  pendingPermissionsCount,
  messageCursor,
  messagePaging,
  onBrowseMessages,
  onConvertToTask,
  onRefreshThread,
  onNavigateTask,
  onSetModal,
  onOpenArtifact,
  onOpenSource,
  onRetry,
  onResume,
  permissionRequestFor,
  onDecidePermission,
}: {
  view?: ThreadView;
  runs: Run[];
  turns: RunTurn[];
  inspectedRun?: Run;
  currentRun?: Run;
  threadID: string;
  workspaceID: string;
  agents: Agent[];
  perspective?: Perspective;
  artifacts: Artifact[];
  messages: Message[];
  stepsByRun: Record<string, Step[]>;
  attemptsByRun: Record<string, Attempt[]>;
  connection: string;
  latestLiveness?: Event[];
  events: Event[];
  busy: boolean;
  active: boolean;
  pendingPermissionsCount: number;
  messageCursor: string;
  messagePaging: boolean;
  onBrowseMessages: (cursor: string) => void;
  onConvertToTask: () => void;
  onRefreshThread: (id: string) => void;
  onNavigateTask: (workspaceID: string, taskID: string) => void;
  onSetModal: (modal: ModalState) => void;
  onOpenArtifact: (artifact: Artifact) => void;
  onOpenSource: (source: Source | string) => void;
  onRetry: (runID: string, stepID: string) => void;
  onResume: (runID: string) => void;
  permissionRequestFor: (requestID: string) => ToolPermissionRequest | undefined;
  onDecidePermission: (
    requestID: string,
    decision: "allow_once" | "allow_conversation" | "deny",
    grantScope?: PermissionGrantScope,
  ) => Promise<void>;
}) {
  const visibleMessages = filterByPerspective(messages, perspective);
  const visibleArtifacts = filterByPerspective(artifacts, perspective);
  const visibleSources = filterByPerspective(view?.sources ?? [], perspective);
  const visibleStepsByRun: Record<string, Step[]> =
    perspective.kind === "god"
      ? stepsByRun
      : Object.fromEntries(
          Object.entries(stepsByRun).map(([runID, list]) => [
            runID,
            filterByPerspective(list, perspective),
          ]),
        );

  return (
    <div className={cx("timeline-inner")}>
      {view?.thread && (
        <div className={cx("conversation-task-bar")}>
          {view.thread.task_id ? (
            <ConversationTask
              taskID={view.thread.task_id}
              refreshKey={`${runs.map((run) => `${run.id}:${run.status}`).join("|")}|p:${pendingPermissionsCount}|q:${view.open_questions?.length ?? 0}`}
              hasOpenQuestions={Boolean(view.open_questions?.length)}
              onQuestionSync={() => onRefreshThread(view.thread.id)}
              onAdjustBudget={() => {
                if (view.thread.task_id)
                  onSetModal({
                    kind: "task-budget",
                    taskID: view.thread.task_id,
                  });
              }}
              onOpen={() => onNavigateTask(workspaceID, view.thread.task_id!)}
            />
          ) : (
            <button
              className={cx("small")}
              disabled={runs.some((run) => !terminal(run.status))}
              onClick={onConvertToTask}
            >
              {t("转为任务", "Convert to task")}
            </button>
          )}
        </div>
      )}
      {view && (messageCursor || view.messages.next_cursor) && (
        <div
          className={cx("timeline-paging")}
          role="group"
          aria-label={t("消息分页", "Message pagination")}
        >
          {messageCursor && (
            <button
              type="button"
              className={cx("ghost small")}
              disabled={messagePaging}
              onClick={() => onBrowseMessages("")}
            >
              {t("回到最新消息", "Back to latest messages")}
            </button>
          )}
          {view.messages.next_cursor && (
            <button
              type="button"
              className={cx("ghost small")}
              disabled={messagePaging}
              onClick={() => onBrowseMessages(view.messages.next_cursor)}
            >
              {t("加载更早的消息", "Load earlier messages")}
            </button>
          )}
          {messagePaging && (
            <small className={cx("muted")} role="status">
              {t("正在加载消息…", "Loading messages…")}
            </small>
          )}
        </div>
      )}
      {turns.map((turn, index) => {
        const turnRunIDs = new Set(turn.runs.map((item) => item.id));
        if (perspective.kind !== "god") {
          const hasMsg = visibleMessages.some((m) => turnRunIDs.has(m.run_id));
          const hasStep = turn.runs.some(
            (r) => (visibleStepsByRun[r.id]?.length ?? 0) > 0,
          );
          const hasArtifact = visibleArtifacts.some((a) =>
            turnRunIDs.has(a.run_id),
          );
          if (!hasMsg && !hasStep && !hasArtifact) {
            return null;
          }
        }
        // Each turn receives its own events so parallel and
        // retried runs never share one global "latest tool" line.
        const inspected = turn.runs.find((run) => run.id === inspectedRun?.id);
        const retries = turn.runs.slice(1).map((run) => ({
          run,
          steps: visibleStepsByRun[run.id],
          attempts: attemptsByRun[run.id],
        }));
        return (
          <RunSegment
            key={turn.root.id}
            run={turn.root}
            retries={retries}
            retryableSteps={outstandingStepFailures(
              turn.runs,
              visibleStepsByRun,
            )}
            index={index + 1}
            steps={visibleStepsByRun[turn.root.id]}
            attempts={attemptsByRun[turn.root.id]}
            messages={visibleMessages}
            sources={visibleSources}
            artifacts={visibleArtifacts}
            members={agents}
            perspective={perspective}
            connection={inspected ? connection : ""}
            liveness={inspected ? latestLiveness : undefined}
            events={inspected ? events : undefined}
            latest={turn.runs.some((run) => run.id === currentRun?.id)}
            busy={busy || active}
            onSnapshot={() =>
              onSetModal({
                kind: "snapshot",
                run: turn.runs.at(-1) ?? turn.root,
              })
            }
            onRetry={onRetry}
            onResume={onResume}
            onRefresh={() => onRefreshThread(threadID)}
            onSource={onOpenSource}
            onArtifact={onOpenArtifact}
            onOpenFile={(ref) =>
              onSetModal({
                kind: "file-viewer",
                threadID: turn.root.thread_id || threadID,
                path: ref.path,
                startLine: ref.startLine,
                endLine: ref.endLine,
                initialTab: ref.tab,
              })
            }
            onOpenImage={(preview) =>
              onSetModal({
                kind: "image-lightbox",
                src: preview.src,
                title: preview.title,
                downloadUrl: preview.downloadUrl,
              })
            }
            permissionSlot={(prompt) => (
              <PermissionDecision
                key={prompt.requestID || prompt.activityKey}
                prompt={prompt}
                request={permissionRequestFor(prompt.requestID)}
                onDecide={(decision, grantScope) =>
                  onDecidePermission(prompt.requestID, decision, grantScope)
                }
              />
            )}
            onAdjustTaskBudget={(budgetTaskID, highlight) =>
              onSetModal({
                kind: "task-budget",
                taskID: budgetTaskID,
                highlight,
              })
            }
            onOpenCollaborationSettings={() =>
              onSetModal({ kind: "settings", tab: "collaboration" })
            }
          />
        );
      })}
    </div>
  );
}
