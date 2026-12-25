import { memo, useCallback, useMemo, type ComponentProps } from "react";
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
} from "../../api/client";
import type { ModalState } from "../../app/AppModals";
import type { FileRef, MediaPreview } from "../../lib/fileRefs";
import { outstandingStepFailures, type RunTurn } from "../../lib/retry";
import { t, useLanguage } from "../../lib/i18n";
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
import { ConversationTask } from "./ConversationTaskBar";
import { RunSegment } from "./RunSegment";
import type { ThreadLearningView } from "../../api/learning";

const cx = scoped(base, controls, layout, conversation, panels);

export const ConversationTimeline = memo(function ConversationTimeline({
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
  pendingPermissionCount,
  pendingStepIDs,
  messageCursor,
  messagePaging,
  onBrowseMessages,
  onConvertToTask,
  onRefreshThread,
  onNavigateTask,
  onSetModal,
  onOpenMedia,
  onOpenArtifact,
  onOpenSource,
  onRetry,
  onResume,
  onStop,
  threadLearning,
  onOpenThread,
  onRefreshThreadLearning,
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
  pendingPermissionCount: number;
  pendingStepIDs?: Set<string>;
  messageCursor: string;
  messagePaging: boolean;
  onBrowseMessages: (cursor: string) => void;
  onConvertToTask: () => void;
  onRefreshThread: (id: string) => void;
  onNavigateTask: (workspaceID: string, taskID: string) => void;
  onSetModal: (modal: ModalState) => void;
  onOpenMedia?: (preview: MediaPreview) => void;
  onOpenArtifact: (artifact: Artifact) => void;
  onOpenSource: (source: Source | string) => void;
  onRetry: (runID: string, stepID: string) => void;
  onResume: (runID: string) => void;
  onStop?: (runID: string) => void | Promise<void>;
  threadLearning?: ThreadLearningView;
  onOpenThread?: (wsID: string, threadID: string) => void;
  onRefreshThreadLearning?: () => void;
}) {
  useLanguage();
  const syncQuestions = useCallback(
    () => onRefreshThread(threadID),
    [onRefreshThread, threadID],
  );
  const visibleMessages = useMemo(
    () => filterByPerspective(messages, perspective),
    [messages, perspective],
  );
  const visibleArtifacts = useMemo(
    () => filterByPerspective(artifacts, perspective),
    [artifacts, perspective],
  );
  const visibleSources = useMemo(
    () => filterByPerspective(view?.sources ?? [], perspective),
    [view?.sources, perspective],
  );
  const visibleStepsByRun = useMemo(
    () =>
      perspective.kind === "god"
        ? stepsByRun
        : Object.fromEntries(
            Object.entries(stepsByRun).map(([runID, list]) => [
              runID,
              filterByPerspective(list, perspective),
            ]),
          ),
    [stepsByRun, perspective],
  );

  return (
    <div className={cx("timeline-inner")}>
      {view?.thread && (view.thread.task_id || messages.length > 0 || runs.length > 0) && (
        <div className={cx("conversation-task-bar")}>
          {view.thread.task_id ? (
            <ConversationTask
              taskID={view.thread.task_id}
              refreshKey={`${runs.map((run) => `${run.id}:${run.status}`).join("|")}|p:${pendingPermissionCount}|q:${view.open_questions?.length ?? 0}`}
              hasOpenQuestions={Boolean(view.open_questions?.length)}
              onQuestionSync={syncQuestions}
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
              className="cg-pill-btn"
              style={{ fontSize: 12, padding: "5px 12px" }}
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
        return (
          <TimelineTurn
            key={turn.root.id}
            turn={turn}
            threadID={threadID}
            stepsByRun={visibleStepsByRun}
            attemptsByRun={attemptsByRun}
            onSetModal={onSetModal}
            index={index + 1}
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
            pendingStepIDs={pendingStepIDs}
            onRetry={onRetry}
            onResume={onResume}
            onStop={onStop}
            onRefresh={syncQuestions}
            onSource={onOpenSource}
            onArtifact={onOpenArtifact}
            onOpenMedia={onOpenMedia}
            workspaceID={workspaceID}
            threadLearning={threadLearning}
            onOpenThread={onOpenThread}
            onLearningChanged={onRefreshThreadLearning}
          />
        );
      })}
    </div>
  );
});

type TurnProps = Omit<
  ComponentProps<typeof RunSegment>,
  "run" | "onSnapshot"
> & {
  turn: RunTurn;
  threadID: string;
  stepsByRun: Record<string, Step[]>;
  attemptsByRun: Record<string, Attempt[]>;
  onSetModal: (modal: ModalState) => void;
};

function sameTurn(previous: TurnProps, next: TurnProps) {
  if (Object.keys(previous).length !== Object.keys(next).length) return false;
  for (const key of Object.keys(next) as (keyof TurnProps)[]) {
    if (key !== "messages" && previous[key] !== next[key]) return false;
  }
  if (previous.messages === next.messages) return true;
  if (previous.messages.length !== next.messages.length) return false;
  // Other runs supply labels to Markdown. Only explicit handoffs read their bodies.
  return next.messages.every((message, i) => {
    const old = previous.messages[i];
    if (message === old) return true;
    if (
      message.id !== old.id ||
      message.run_id !== old.run_id ||
      message.step_id !== old.step_id ||
      message.role !== old.role ||
      message.agent_name !== old.agent_name
    )
      return false;
    return !next.turn.runs.some(
      (run) =>
        run.id === message.run_id ||
        next.stepsByRun[run.id]?.some(
          (step) =>
            step.id === message.step_id ||
            step.context_refs?.includes(message.id),
        ),
    );
  });
}

const TimelineTurn = memo(function TimelineTurn({
  turn,
  threadID,
  stepsByRun,
  attemptsByRun,
  onSetModal,
  ...props
}: TurnProps) {
  const fileThreadID = turn.root.thread_id || threadID;
  const openFile = useCallback(
    (ref: FileRef) =>
      onSetModal({
        kind: "file-viewer",
        threadID: fileThreadID,
        path: ref.path,
        startLine: ref.startLine,
        endLine: ref.endLine,
        initialTab: ref.tab,
      }),
    [onSetModal, fileThreadID],
  );
  const retries = turn.runs.slice(1).map((run) => ({
    run,
    steps: stepsByRun[run.id],
    attempts: attemptsByRun[run.id],
  }));
  return (
    <RunSegment
      {...props}
      run={turn.root}
      retries={retries}
      retryableSteps={outstandingStepFailures(turn.runs, stepsByRun)}
      steps={stepsByRun[turn.root.id]}
      attempts={attemptsByRun[turn.root.id]}
      onOpenFile={openFile}
      onSnapshot={() =>
        onSetModal({ kind: "snapshot", run: turn.runs.at(-1) ?? turn.root })
      }
      onAdjustTaskBudget={(taskID, highlight) =>
        onSetModal({ kind: "task-budget", taskID, highlight })
      }
      onOpenCollaborationSettings={() =>
        onSetModal({ kind: "settings", tab: "collaboration" })
      }
    />
  );
}, sameTurn);
