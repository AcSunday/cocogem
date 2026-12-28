import { MemberElapsed } from "./MemberElapsed";
import { memberTimings } from "../../lib/memberTiming";
import type { EditMessage } from "./UserMessageActions";
import { useEffect, useRef, useState } from "react";
import {
  messageContent,
  statusText,
  terminal,
  type Agent,
  type Artifact,
  type Attempt,
  type Event,
  type Message,
  type MessageContentPage,
  type Run,
  type Source,
  type Step,
} from "../../api/client";
import {
  deliveredArtifacts,
  deliveredMessageIDs,
  deliveredRun,
  missingDeliveryMessages,
} from "../../lib/delivery";
import {
  projectToolActivity,
  splitProcessReply,
  type ToolActivity,
} from "../../lib/toolActivity";
import {
  filterMediaSources,
  type FileRef,
  type MediaPreview,
} from "../../lib/fileRefs";
import { t, useLanguage } from "../../lib/i18n";
import { GOD_PERSPECTIVE, type Perspective } from "../../lib/visibility";
import type { RetryRef } from "../../lib/retry";
import {
  errorText,
  messageModel,
  roleLabel,
  runDuration,
  runMethod,
  runUsageSummary,
  runUsageTokens,
  statusIconName,
} from "../../lib/presentation";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import layout from "../../styles/layout.module.css";
import conversation from "../../styles/conversation.module.css";
import { ArtifactCard } from "./ArtifactCard";
import { Avatar } from "../../components/ui/Avatar";
import { EventHistory } from "./EventHistory";
import { Icon } from "../../components/ui/Icon";
import { MemberToolActivity, ToolActivityBlock } from "./MemberToolActivity";
import { MessageCard, rememberCursor, type CursorStack } from "./MessageCard";
import type { ThreadLearningView } from "../../api/learning";
import { RunDivider } from "./RunDivider";
import { RunTrace } from "./RunTrace";
import { Markdown } from "../../components/ui/Markdown";

const cx = scoped(base, controls, layout, conversation);

type FinalPage = {
  page: MessageContentPage;
  index: number;
  stack: CursorStack;
};

/** The exact page whose request failed, so Retry never reloads a good page. */
type FinalPageError = { index: number; cursor: string; message: string };

const firstCursor = (): CursorStack => ({ base: 0, items: [""] });

/** Final messages outside the current page are read by exact id, never by paging all history. */
function MissingFinalResults({
  runID,
  threadID,
  messageIDs,
  agents = [],
  steps = [],
  sources,
  artifacts,
  messages,
  onOpenFile,
  onOpenMedia,
  onOpenSource,
  onOpenArtifact,
}: {
  runID: string;
  threadID?: string;
  messageIDs: string[];
  agents?: Agent[];
  steps?: Step[];
  sources?: Source[];
  artifacts?: Artifact[];
  messages?: Message[];
  onOpenFile?: (ref: FileRef) => void;
  onOpenMedia?: (preview: MediaPreview) => void;
  onOpenSource?: (id: string) => void;
  onOpenArtifact?: (artifact: Artifact) => void;
}) {
  useLanguage();
  const [open, setOpen] = useState(false);
  const [items, setItems] = useState<Record<string, FinalPage>>({});
  const [loading, setLoading] = useState<Record<string, boolean>>({});
  const [errors, setErrors] = useState<Record<string, FinalPageError>>({});
  // A newer request for a message supersedes an older response for it.
  const requests = useRef<Record<string, number>>({});

  const load = async (messageID: string, index: number, cursor: string) => {
    const request = (requests.current[messageID] ?? 0) + 1;
    requests.current[messageID] = request;
    setLoading((current) => ({ ...current, [messageID]: true }));
    setErrors((current) => {
      if (!(messageID in current)) return current;
      const next = { ...current };
      delete next[messageID];
      return next;
    });
    try {
      const page = await messageContent(runID, messageID, cursor);
      if (page.message_id !== messageID)
        throw new Error(
          t(
            "返回的最终结果与请求不一致",
            "Returned final result does not match the requested message",
          ),
        );
      if (requests.current[messageID] !== request) return;
      setItems((current) => ({
        ...current,
        [messageID]: {
          page,
          index,
          stack: rememberCursor(
            current[messageID]?.stack ?? firstCursor(),
            index,
            cursor,
          ),
        },
      }));
    } catch (failure) {
      if (requests.current[messageID] === request)
        setErrors((current) => ({
          ...current,
          [messageID]: {
            index,
            cursor,
            message: errorText(failure),
          },
        }));
    } finally {
      if (requests.current[messageID] === request)
        setLoading((current) => ({ ...current, [messageID]: false }));
    }
  };

  const expand = () => {
    const next = !open;
    setOpen(next);
    if (!next) return;
    // Loaded pages stay; only missing targets are retried on a fresh expand.
    for (const messageID of messageIDs)
      if (!items[messageID] && !loading[messageID]) void load(messageID, 0, "");
  };

  const cursorAt = (messageID: string, absolute: number) => {
    const stack = items[messageID]?.stack ?? firstCursor();
    const relative = absolute - stack.base;
    return relative >= 0 && relative < stack.items.length
      ? stack.items[relative]
      : "";
  };

  return (
    <div className={cx("final-results")}>
      <button
        type="button"
        className={cx("ghost small")}
        aria-expanded={open}
        onClick={expand}
      >
        {open
          ? t("收起最终结果", "Hide final result")
          : t("查看最终结果", "View final result")}
        {messageIDs.length > 1
          ? t(`（${messageIDs.length} 条）`, ` (${messageIDs.length})`)
          : ""}
      </button>
      {open &&
        messageIDs.map((messageID, position) => {
          const item = items[messageID];
          const failure = errors[messageID];
          const label =
            messageIDs.length > 1
              ? t(`最终结果 ${position + 1}`, `Final result ${position + 1}`)
              : t("最终结果", "Final result");
          if (!item) {
            return (
              <section
                key={messageID}
                className={cx("final-result")}
                aria-label={label}
              >
                {failure ? (
                  <span className={cx("error")} role="alert">
                    {failure.message}
                    <button
                      type="button"
                      className={cx("ghost small")}
                      disabled={loading[messageID]}
                      onClick={() =>
                        void load(messageID, failure.index, failure.cursor)
                      }
                    >
                      {t("重试", "Retry")}
                    </button>
                  </span>
                ) : (
                  <small className={cx("muted")} role="status">
                    {t("正在加载最终结果…", "Loading final result…")}
                  </small>
                )}
              </section>
            );
          }
          // Author and model come from the message's own snapshot. A legacy
          // response without that metadata stays visibly unlabelled.
          const meta = item.page.message;
          const agent = meta?.agent_id
            ? agents.find((candidate) => candidate.id === meta.agent_id)
            : undefined;
          const name =
            meta?.agent_name?.trim() || agent?.display_name?.trim() || "";
          const model = meta ? messageModel(meta) : "";
          const role = meta?.step_id
            ? steps.find((step) => step.id === meta.step_id)?.role
            : undefined;
          return (
            <section
              key={messageID}
              className={cx("final-result")}
              aria-label={label}
            >
              <div className={cx("message-meta")}>
                {name ? (
                  <>
                    <Avatar name={name} avatar={agent?.avatar} small />
                    <strong>{name}</strong>
                  </>
                ) : (
                  <strong>{t("历史最终回复", "Historical final reply")}</strong>
                )}
                {model && (
                  <small className={cx("message-model")}>
                    {t(`（${model}）`, `(${model})`)}
                  </small>
                )}
                {role && (
                  <span className={cx("role-chip")}>{roleLabel(role)}</span>
                )}
              </div>
              <Markdown
                text={
                  item.page.content ||
                  t("本次回复没有正文。", "This reply has no text content.")
                }
                members={agents}
                threadID={threadID}
                sources={sources}
                artifacts={artifacts}
                messages={messages}
                steps={steps}
                onOpenFile={onOpenFile}
                onOpenMedia={onOpenMedia}
                onOpenSource={onOpenSource}
                onOpenArtifact={onOpenArtifact}
              />
              {(item.page.has_more ||
                item.index > 0 ||
                loading[messageID] ||
                failure) && (
                <div className={cx("message-content-paging")}>
                  {(item.page.has_more || item.index > 0) && (
                    <small className={cx("muted")}>
                      {t(`第 ${item.index + 1} 页`, `Page ${item.index + 1}`)}
                    </small>
                  )}
                  {loading[messageID] && (
                    <small className={cx("muted")} role="status">
                      {t("正在加载…", "Loading…")}
                    </small>
                  )}
                  {failure && (
                    <span className={cx("error")} role="alert">
                      {failure.message}
                      <button
                        type="button"
                        className={cx("ghost small")}
                        disabled={loading[messageID]}
                        onClick={() =>
                          void load(messageID, failure.index, failure.cursor)
                        }
                      >
                        {t("重试", "Retry")}
                      </button>
                    </span>
                  )}
                  <span className={cx("paging-actions")}>
                    <button
                      type="button"
                      className={cx("ghost small")}
                      aria-label={t(
                        "查看上一页最终结果",
                        "Previous page of final result",
                      )}
                      disabled={
                        item.index === 0 ||
                        loading[messageID] ||
                        item.index - 1 < item.stack.base
                      }
                      onClick={() =>
                        void load(
                          messageID,
                          item.index - 1,
                          cursorAt(messageID, item.index - 1),
                        )
                      }
                    >
                      {t("上一页", "Previous")}
                    </button>
                    {item.index > 0 && item.index - 1 < item.stack.base && (
                      <button
                        type="button"
                        className={cx("ghost small")}
                        aria-label={t(
                          "回到第一页最终结果",
                          "First page of final result",
                        )}
                        disabled={loading[messageID]}
                        onClick={() => void load(messageID, 0, "")}
                      >
                        {t("第一页", "First page")}
                      </button>
                    )}
                    <button
                      type="button"
                      className={cx("ghost small")}
                      aria-label={t(
                        "查看下一页最终结果",
                        "Next page of final result",
                      )}
                      disabled={!item.page.has_more || loading[messageID]}
                      onClick={() =>
                        void load(
                          messageID,
                          item.index + 1,
                          item.page.next_cursor ?? "",
                        )
                      }
                    >
                      {t("下一页", "Next")}
                    </button>
                  </span>
                </div>
              )}
            </section>
          );
        })}
    </div>
  );
}

/** One member retry folded into the user turn it replaces. */
export type RetryRun = { run: Run; steps?: Step[]; attempts?: Attempt[] };

/** One user turn: the reader's request, the folded process and the final delivery. */
export function RunSegment({
  run,
  retries = [],
  index,
  steps,
  attempts = [],
  messages,
  sources = [],
  artifacts = [],
  members = [],
  perspective = GOD_PERSPECTIVE,
  connection,
  liveness,
  events,
  latest,
  busy,
  pendingStepIDs,
  onSnapshot,
  onRetry,
  retryableSteps = [],
  onResume,
  onStop,
  onRefresh,
  onSource,
  onArtifact,
  onOpenFile,
  onOpenMedia,
  onAdjustTaskBudget,
  onOpenCollaborationSettings,
  workspaceID = "",
  threadLearning,
  onEditMessage,
  onOpenThread,
  onLearningChanged,
}: {
  run: Run;
  retries?: RetryRun[];
  index: number;
  steps?: Step[];
  attempts?: Attempt[];
  messages: Message[];
  sources?: Source[];
  artifacts?: Artifact[];
  members?: Agent[];
  perspective?: Perspective;
  connection?: string;
  liveness?: Event[];
  events?: Event[];
  latest: boolean;
  busy: boolean;
  pendingStepIDs?: Set<string>;
  onSnapshot: () => void;
  onRetry: (runID: string, stepID: string) => void;
  retryableSteps?: RetryRef[];
  onResume: (runID: string) => void;
  onStop?: (runID: string) => void | Promise<void>;
  onRefresh?: () => void;
  onSource?: (id: string) => void;
  onArtifact?: (artifact: Artifact) => void;
  onOpenFile?: (ref: FileRef) => void;
  onOpenMedia?: (preview: MediaPreview) => void;
  onAdjustTaskBudget?: (
    taskID: string,
    highlight?: "rework_rounds" | "max_handoffs",
  ) => void;
  onOpenCollaborationSettings?: () => void;
  workspaceID?: string;
  threadLearning?: ThreadLearningView;
  onEditMessage?: EditMessage;
  onOpenThread?: (wsID: string, threadID: string) => void;
  onLearningChanged?: () => void;
}) {
  useLanguage();
  const groupRuns = [run, ...retries.map((item) => item.run)];
  const latestRun = retries.at(-1)?.run ?? run;
  // The latest retry owns the turn's visible lifecycle, while the original
  // run keeps its user message, workflow identity and roster.
  const displayRun: Run = retries.length
    ? {
        ...run,
        status: latestRun.status,
        error: latestRun.error,
        failure_kind: latestRun.failure_kind,
        finished_at: latestRun.finished_at,
        delivery: latestRun.delivery ?? run.delivery,
        recovery_count: latestRun.recovery_count,
        recovery_note: latestRun.recovery_note,
        agents: groupRuns
          .flatMap((item) => item.agents ?? [])
          .filter(
            (agent, index, all) =>
              all.findIndex((candidate) => candidate.id === agent.id) === index,
          ),
      }
    : run;
  const runsByID = new Map(groupRuns.map((item) => [item.id, item]));
  const superseded = new Set(
    retries.flatMap((item) =>
      item.run.retry_of_step_id
        ? [`${item.run.input?.retry_of_run_id}/${item.run.retry_of_step_id}`]
        : [],
    ),
  );
  const own = messages.filter((message) => runsByID.has(message.run_id));
  // A failed reply disappears when its exact retry is accepted. Keeping the
  // rule here also covers a stale page loaded before that replacement.
  const visibleOwn = own.filter(
    (message) =>
      message.role === "user" ||
      message.status === "completed" ||
      !superseded.has(`${message.run_id}/${message.step_id}`),
  );
  const finalIDs = new Set<string>();
  for (const item of groupRuns) {
    const scoped = visibleOwn.filter(
      (message) => message.run_id === item.id && message.role !== "user",
    );
    const runSteps =
      item.id === run.id
        ? (steps ?? [])
        : (retries.find((entry) => entry.run.id === item.id)?.steps ?? []);
    const stepByID = new Map(runSteps.map((step) => [step.id, step]));
    if (deliveredRun(item)) {
      const delivered = deliveredMessageIDs(item);
      for (const message of scoped)
        if (delivered.has(message.id)) finalIDs.add(message.id);
    } else if (!terminal(item.status)) {
      for (const message of scoped) {
        const step = stepByID.get(message.step_id);
        const hasDownstream =
          runSteps.length > 1 &&
          runSteps.some(
            (other) =>
              other.id !== message.step_id &&
              (other.from_step_id === message.step_id ||
                other.depends_on?.includes(message.step_id)),
          );
        const isProcessOnly =
          step?.role === "task_intake" ||
          item.task_promotion_step_id === message.step_id ||
          (hasDownstream && message.status === "completed");
        if (!isProcessOnly) finalIDs.add(message.id);
      }
    } else {
      const hasOtherReplies = visibleOwn.some(
        (candidate) =>
          candidate.role !== "user" && candidate.run_id !== item.id,
      );
      for (const message of scoped) {
        const step = stepByID.get(message.step_id);
        const isIntake =
          step?.role === "task_intake" ||
          item.task_promotion_step_id === message.step_id;
        if (isIntake && (scoped.length > 1 || hasOtherReplies)) continue;
        finalIDs.add(message.id);
      }
    }
  }
  // A retried member replaces its failed slot instead of moving to the end of
  // the turn. Steps that were completed peers keep their original order, and a
  // retry of a retry resolves back to the first accepted slot.
  const logicalOrder = new Map(
    (steps ?? []).map((step, position) => [step.id, position]),
  );
  let nextOrder = logicalOrder.size;
  // Preserve chronological placement of the source run's own steps even when
  // only the latest retry run's step list has been hydrated in the client.
  for (const message of visibleOwn) {
    if (
      message.run_id === run.id &&
      message.step_id &&
      !logicalOrder.has(message.step_id)
    ) {
      logicalOrder.set(message.step_id, nextOrder++);
    }
  }
  for (const item of retries)
    for (const step of item.steps ?? []) {
      const replaced = step.retry_of_step_id
        ? logicalOrder.get(step.retry_of_step_id)
        : undefined;
      logicalOrder.set(step.id, replaced ?? nextOrder++);
    }
  const ordered = visibleOwn.map((message, position) => ({
    message,
    position,
  }));
  const stepRank = (stepID: string) =>
    logicalOrder.get(stepID) ?? Number.MAX_SAFE_INTEGER;
  if (retries.length)
    ordered.sort((left, right) => {
      return (
        stepRank(left.message.step_id) - stepRank(right.message.step_id) ||
        left.position - right.position
      );
    });
  const finalMessages = ordered
    .map((item) => item.message)
    .filter((message) => message.role !== "user" && finalIDs.has(message.id));
  const processMessages = ordered
    .map((item) => item.message)
    .filter((message) => message.role !== "user" && !finalIDs.has(message.id));
  const finalArtifacts = groupRuns.flatMap((item) =>
    deliveredArtifacts(item, artifacts),
  );
  const finalRefs = groupRuns.flatMap((item) =>
    deliveredRun(item) ? (item.delivery?.artifact_refs ?? []) : [],
  );
  // Delivery refs are authoritative; an artifact page that has not caught up
  // must stay visible with a reload path instead of collapsing to nothing.
  // Under a non-God perspective filter, hidden artifacts are intentionally absent.
  const missingArtifacts =
    perspective.kind === "god"
      ? finalRefs.filter(
          (ref) =>
            !finalArtifacts.some(
              (artifact) =>
                artifact.id === ref.id && artifact.version === ref.version,
            ),
        )
      : [];
  const retriedSourceSteps = new Set(
    retries
      .map((item) => item.run.retry_of_step_id)
      .filter((id): id is string => !!id),
  );
  const allSteps = [
    ...(steps ?? []).filter((step) => !retriedSourceSteps.has(step.id)),
    ...retries
      .flatMap((item) => item.steps ?? [])
      .filter((step) => !retriedSourceSteps.has(step.id)),
  ].sort((left, right) => stepRank(left.id) - stepRank(right.id));
  const rawAttempts = [
    ...attempts,
    ...retries.flatMap((item) => item.attempts ?? []),
  ];
  const visibleStepIDs = new Set(allSteps.map((step) => step.id));
  const allAttempts =
    perspective.kind === "god"
      ? rawAttempts
      : rawAttempts.filter(
          (item) => !item.step_id || visibleStepIDs.has(item.step_id),
        );
  const visibleLiveness =
    perspective.kind === "god"
      ? liveness
      : liveness?.filter(
          (event) => !event.step_id || visibleStepIDs.has(event.step_id),
        );
  // Tool activity belongs to the member step that produced it. `events` is the
  // inspected run's live window; a retried attempt never pairs with an older
  // native call id because the projection keys run + step + attempt + call id.
  // The window may carry other runs' events, so scope it to this turn first.
  const scopedEvents = (events ?? []).filter(
    (event) =>
      runsByID.has(event.run_id) &&
      (perspective.kind === "god" ||
        !event.step_id ||
        visibleStepIDs.has(event.step_id)),
  );
  const timings = memberTimings(
    allSteps,
    allAttempts,
    scopedEvents,
    terminal(displayRun.status),
  );
  const rawActivityGroups = projectToolActivity(scopedEvents, {
    mode: "live",
    runStatus: displayRun.status,
  });
  const activityGroups =
    perspective.kind === "god"
      ? rawActivityGroups
      : rawActivityGroups.filter(
          (group) => !group.stepID || visibleStepIDs.has(group.stepID),
        );
  type LimitNotice = {
    kind: "rework_rounds" | "max_handoffs";
    used: number;
    limit: number;
    taskID: string;
  };
  const limitNotices = (() => {
    const byKind = new Map<LimitNotice["kind"], LimitNotice>();
    for (const event of scopedEvents) {
      const data =
        event.data && typeof event.data === "object"
          ? (event.data as Record<string, unknown>)
          : undefined;
      if (!data) continue;
      if (event.type === "collaboration_limit_reached") {
        const kind = data.limit_kind;
        if (kind !== "rework_rounds" && kind !== "max_handoffs") continue;
        byKind.set(kind, {
          kind,
          used: typeof data.used === "number" ? data.used : 0,
          limit: typeof data.limit === "number" ? data.limit : 0,
          taskID:
            (typeof data.task_id === "string" && data.task_id) ||
            displayRun.task_id ||
            "",
        });
      } else if (
        event.type === "review_verdict_submitted" &&
        data.rework_limit === true
      ) {
        const limit =
          typeof data.rework_rounds_limit === "number"
            ? data.rework_rounds_limit
            : 0;
        byKind.set("rework_rounds", {
          kind: "rework_rounds",
          used: limit,
          limit,
          taskID: displayRun.task_id || "",
        });
      }
    }
    return [...byKind.values()];
  })();
  // The run snapshot is authoritative for historical names and aliases; the
  // current workspace roster is only a fallback for legacy records.
  const mentionMembers = displayRun.agents?.length
    ? displayRun.agents
    : members;
  const memberName = (id: string) =>
    mentionMembers?.find((member) => member.id === id)?.display_name ?? id;
  const badgeStatusIcon = statusIconName(displayRun.status);
  const duration = runDuration(displayRun);
  const usage = runUsageTokens(displayRun, allAttempts);
  const [footerOpen, setFooterOpen] = useState(false);
  const [history, setHistory] = useState<{
    runID: string;
    after: number;
  } | null>(null);
  const footer = useRef<HTMLDivElement>(null);
  const footerPopover = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!footerOpen) return;
    footerPopover.current?.scrollIntoView?.({ block: "nearest" });
  }, [footerOpen]);
  useEffect(() => {
    if (!footerOpen) return;
    const dismiss = (event: PointerEvent | KeyboardEvent) => {
      if (event instanceof KeyboardEvent) {
        if (event.key !== "Escape") return;
      } else if (footer.current?.contains(event.target as Node)) {
        return;
      }
      setFooterOpen(false);
    };
    document.addEventListener("pointerdown", dismiss);
    document.addEventListener("keydown", dismiss);
    return () => {
      document.removeEventListener("pointerdown", dismiss);
      document.removeEventListener("keydown", dismiss);
    };
  }, [footerOpen]);
  const retryFor = (message: Message) =>
    message.role === "user"
      ? undefined
      : retryableSteps.find(
          (failure) =>
            failure.runID === message.run_id &&
            failure.step.id === message.step_id,
        );
  const activityAtStep = new Map(
    activityGroups
      .filter((group) => group.stepID)
      .map((group) => [group.stepID, group] as const),
  );
  // One block per step: the first rendered reply for that step carries it.
  const shownActivity = new Set<string>();
  const activeStepIDs = new Set(
    terminal(displayRun.status)
      ? []
      : allSteps
          .filter((step) => step.status === "running")
          .map((step) => step.id),
  );
  const artifactFileSourceIDs = new Set(
    finalArtifacts.flatMap((artifact) =>
      (artifact.files ?? []).map((file) => file.source_id),
    ),
  );
  const mediaSources = filterMediaSources(sources).filter(
    (src) => !(src.kind === "file_output" && artifactFileSourceIDs.has(src.id)),
  );
  const turnUserIDs = new Set(
    visibleOwn.filter((item) => item.role === "user").map((item) => item.id),
  );
  const turnReceipts =
    perspective.kind === "god" && threadLearning?.receipts?.length
      ? threadLearning.receipts.filter(
          (r) =>
            (r.source_message_id && turnUserIDs.has(r.source_message_id)) ||
            (!r.source_message_id && latest),
        )
      : [];
  const lastReply = new Map(
    [...processMessages, ...finalMessages].map((item) => [
      item.step_id,
      item.id,
    ]),
  );
  const lastFinalID = finalMessages.at(-1)?.id;
  const card = (message: Message, final = false) => {
    const failure = retryFor(message);
    const author = runsByID
      .get(message.run_id)
      ?.agents?.find((agent) => agent.id === message.agent_id);
    const step = allSteps.find((item) => item.id === message.step_id);
    const group =
      message.role === "user" ? undefined : activityAtStep.get(message.step_id);
    const attachGroup =
      group && !shownActivity.has(group.key) ? group : undefined;
    if (attachGroup) shownActivity.add(attachGroup.key);
    const isActive =
      !terminal(displayRun.status) &&
      (message.status === "processing" || step?.status === "running");
    const { visibleContent, showNarration } = splitProcessReply(
      message.content,
      message.content_truncated,
      message.status === "processing",
      attachGroup,
    );
    const displayMessage =
      visibleContent !== message.content
        ? { ...message, content: visibleContent }
        : message;
    const timing = timings.get(message.step_id);
    const activity = attachGroup ? (
      <ToolActivityBlock
        group={attachGroup}
        active={isActive}
        timing={timing?.end === undefined ? timing : undefined}
        showNarration={showNarration}
        sources={sources}
        onOpenFile={onOpenFile}
        onOpenMedia={onOpenMedia}
        onHistory={(item: ToolActivity) =>
          setHistory({
            runID: item.runID,
            after: Math.max(0, item.seq - 1),
          })
        }
      />
    ) : undefined;
    const stepVisualSources = mediaSources.filter((src) => {
      if (src.capture_step_id && message.step_id) {
        return src.capture_step_id === message.step_id;
      }
      return final && src.run_id === displayRun.id;
    });
    const msgReceipts =
      final && message.id === lastFinalID && turnReceipts.length > 0
        ? turnReceipts
        : undefined;
    const msgCitations =
      perspective.kind === "god" && threadLearning?.citations?.length
        ? threadLearning.citations.filter((c) => c.message_id === message.id)
        : undefined;
    return (
      <MessageCard
        key={message.id}
        message={displayMessage}
        workspaceID={workspaceID}
        learningReceipts={msgReceipts}
        learningCitations={msgCitations}
        onOpenThread={onOpenThread}
        onLearningChanged={onLearningChanged}
        avatar={author?.avatar}
        executor={author?.executor}
        role={step?.role}
        members={mentionMembers}
        threadID={run.thread_id}
        sources={sources}
        visualSources={stepVisualSources}
        artifacts={artifacts}
        messages={messages}
        steps={allSteps}
        onOpenFile={onOpenFile}
        onOpenMedia={onOpenMedia}
        onOpenSource={onSource}
        onOpenArtifact={onArtifact}
        final={final}
        runActive={!terminal(displayRun.status)}
        activity={activity}
        elapsed={
          timing &&
          lastReply.get(message.step_id) === message.id &&
          (timing.end !== undefined || !group) && (
            <MemberElapsed timing={timing} />
          )
        }
        retryLabel={failure?.step.agent_name}
        retryDisabled={busy}
        onRetry={
          failure ? () => onRetry(failure.runID, failure.step.id) : undefined
        }
      />
    );
  };
  const processCards = processMessages.map((message) => card(message));
  const finalCards = finalMessages.map((message) => card(message, true));
  const unattachedActivity = activityGroups.filter(
    (group) => !shownActivity.has(group.key),
  );
  const processCount =
    allSteps.length ||
    processMessages.length ||
    (finalMessages.length ? 0 : unattachedActivity.length);
  const missingFinal =
    perspective.kind === "god"
      ? groupRuns.flatMap((item) => {
          const messageIDs = missingDeliveryMessages(item, messages);
          return messageIDs.length ? [{ run: item, messageIDs }] : [];
        })
      : [];
  return (
    <div className={cx("run-segment")} data-turn-id={run.id}>
      {visibleOwn
        .filter((message) => message.role === "user")
        .map((message) => (
          <MessageCard
            key={message.id}
            message={message}
            onEditMessage={onEditMessage}
            readOnly={!!run.input?.plan_only}
            workspaceID={workspaceID}
            learningReceipts={
              finalMessages.length === 0 &&
              perspective.kind === "god" &&
              threadLearning?.receipts?.length
                ? threadLearning.receipts.filter(
                    (r) => r.source_message_id === message.id,
                  )
                : undefined
            }
            onLearningChanged={onLearningChanged}
            members={mentionMembers}
          />
        ))}
      <RunDivider
        run={displayRun}
        runsByID={runsByID}
        index={index}
        steps={allSteps}
        attempts={allAttempts}
        messages={messages}
        sources={sources}
        artifacts={artifacts}
        connection={connection}
        liveness={visibleLiveness}
        latest={latest}
        busy={busy}
        pendingStepIDs={pendingStepIDs}
        processCount={processCount}
        traceAction={
          perspective.kind === "god" && (
            <RunTrace key={run.id} runs={groupRuns} />
          )
        }
        onSnapshot={onSnapshot}
        onResume={() => onResume(displayRun.id)}
        onStop={onStop ? () => onStop(latestRun.id) : undefined}
        onSource={onSource}
        onArtifact={onArtifact}
      >
        {processCards}
        {allSteps.map((step) => {
          const timing = timings.get(step.id);
          if (
            !timing ||
            timing.end !== undefined ||
            lastReply.has(step.id) ||
            activityAtStep.has(step.id)
          )
            return null;
          return (
            <div className={cx("member-waking")} key={step.id}>
              {step.agent_name || memberName(step.agent_id)}{" "}
              <MemberElapsed timing={timing} />
            </div>
          );
        })}
        {unattachedActivity.length > 0 && (
          <MemberToolActivity
            groups={unattachedActivity}
            agents={mentionMembers}
            activeStepIDs={activeStepIDs}
            timings={timings}
            sources={sources}
            onOpenFile={onOpenFile}
            onOpenMedia={onOpenMedia}
            onHistory={(activity) =>
              setHistory({
                runID: activity.runID,
                after: Math.max(0, activity.seq - 1),
              })
            }
          />
        )}
      </RunDivider>
      {perspective.kind === "god" &&
        allSteps.map(
          ({ id, reassignment }) =>
            reassignment && (
              <p key={id} className={cx("muted")}>
                {t(
                  `已将 ${memberName(reassignment.from_agent_id)} 的未完成步骤改派给 ${memberName(reassignment.to_agent_id)}`,
                  `Reassigned the unfinished step from ${memberName(reassignment.from_agent_id)} to ${memberName(reassignment.to_agent_id)}`,
                )}
              </p>
            ),
        )}
      {limitNotices.length > 0 && (
        <div className={cx("run-limit-notices")} role="status">
          {limitNotices.map((notice) => {
            const title =
              notice.kind === "rework_rounds"
                ? notice.limit > 0
                  ? t(
                      `已达评审返工轮数上限（${notice.used}/${notice.limit} 轮）`,
                      `Review rework limit reached (${notice.used}/${notice.limit} rounds)`,
                    )
                  : t("已达评审返工轮数上限", "Review rework limit reached")
                : notice.limit > 0
                  ? t(
                      `已达单轮协作交接上限（${notice.used}/${notice.limit} 次）`,
                      `Single-run handoff limit reached (${notice.used}/${notice.limit})`,
                    )
                  : t(
                      "已达单轮协作交接上限",
                      "Single-run handoff limit reached",
                    );
            const detail =
              notice.kind === "rework_rounds"
                ? t(
                    "后续打回已被宿主拦停；你可以调高返工上限或设为不限制。",
                    "Further rework requests were capped by the host; you can raise the rework limit or set it to unlimited.",
                  )
                : t(
                    "本轮成员间委派与接力已达上限；你可以调高交接上限或设为不限制。",
                    "Delegations and relays hit this run's cap; you can raise the handoff limit or set it to unlimited.",
                  );
            return (
              <div key={notice.kind} className={cx("run-limit-notice")}>
                <div>
                  <strong>{title}</strong>
                  <div>{detail}</div>
                </div>
                {notice.taskID && onAdjustTaskBudget ? (
                  <button
                    type="button"
                    className={cx("small")}
                    onClick={() =>
                      onAdjustTaskBudget(notice.taskID, notice.kind)
                    }
                  >
                    {t("调整任务预算", "Adjust task budget")}
                  </button>
                ) : onOpenCollaborationSettings ? (
                  <button
                    type="button"
                    className={cx("small")}
                    onClick={onOpenCollaborationSettings}
                  >
                    {t("调整全局协作预算", "Adjust global budget")}
                  </button>
                ) : null}
              </div>
            );
          })}
        </div>
      )}
      {finalCards}
      {history && (
        <EventHistory
          key={`${history.runID}:${history.after}`}
          runID={history.runID}
          after={history.after}
          agents={mentionMembers}
          sources={sources}
          artifacts={artifacts}
          messages={messages}
          steps={allSteps}
          onSource={onSource}
          onArtifact={onArtifact}
          close={() => setHistory(null)}
        />
      )}
      {terminal(displayRun.status) && (
        <div
          className={cx("run-footer-badge-wrap")}
          ref={footer}
          data-open={footerOpen ? "true" : undefined}
        >
          <button
            type="button"
            className={cx("run-footer-badge")}
            aria-expanded={footerOpen}
            aria-label={t("查看协作摘要详情", "View run summary details")}
            onClick={() => setFooterOpen((current) => !current)}
          >
            <span className={cx("run-footer-identity")}>
              <span>{runMethod(displayRun).label}</span>
              {badgeStatusIcon && (
                <>
                  <span>·</span>
                  <span
                    className={cx(`thread-status ${displayRun.status}`)}
                    role="img"
                    aria-label={statusText[displayRun.status]}
                    title={statusText[displayRun.status]}
                  >
                    <Icon name={badgeStatusIcon} size={12} />
                  </span>
                </>
              )}
            </span>
            {(duration || usage) && (
              <span className={cx("run-footer-meta-sep")}>·</span>
            )}
            {duration && (
              <span className={cx("run-footer-duration")}>{duration}</span>
            )}
            {duration && usage && (
              <span className={cx("run-footer-sep")}>·</span>
            )}
            {usage && (
              <span className={cx("run-footer-usage")} title={usage}>
                {usage}
              </span>
            )}
            {!duration && !usage && (
              <span className={cx("run-footer-mobile-fallback")}>
                {statusText[displayRun.status]}
              </span>
            )}
          </button>
          <div className={cx("run-footer-popover")} ref={footerPopover}>
            <strong>
              {t(`第 ${index} 次协作`, `Run #${index}`)} ·{" "}
              {runMethod(displayRun).label}
            </strong>
            <div>
              {t("状态：", "Status: ")}
              {statusText[displayRun.status]}
            </div>
            {duration && (
              <div>
                {t("耗时：", "Duration: ")}
                {duration}
              </div>
            )}
            {runUsageSummary(displayRun, allAttempts) && (
              <div>{runUsageSummary(displayRun, allAttempts)}</div>
            )}
            {allSteps.length > 0 && (
              <div>
                {t(
                  `过程：共 ${allSteps.length} 步（${allSteps
                    .map((s) => s.agent_name)
                    .filter(Boolean)
                    .join("、")}）`,
                  `Steps: ${allSteps.length} (${allSteps
                    .map((s) => s.agent_name)
                    .filter(Boolean)
                    .join(", ")})`,
                )}
              </div>
            )}
            {displayRun.error && perspective.kind === "god" && (
              <div className={cx("error")}>
                {t("异常：", "Error: ")}
                {displayRun.error}
              </div>
            )}
            <small className={cx("muted")}>
              {t(
                "详细日志与交接记录已保存在右侧协作面板",
                "Detailed logs and handoff records are available in the collaboration panel",
              )}
            </small>
          </div>
        </div>
      )}
      {missingFinal.map(({ run: missingRun, messageIDs }) => (
        <MissingFinalResults
          key={`${missingRun.id}:${messageIDs.join(",")}`}
          runID={missingRun.id}
          threadID={run.thread_id}
          messageIDs={messageIDs}
          agents={displayRun.agents?.length ? displayRun.agents : members}
          steps={allSteps}
          sources={sources}
          artifacts={artifacts}
          messages={messages}
          onOpenFile={onOpenFile}
          onOpenMedia={onOpenMedia}
          onOpenSource={onSource}
          onOpenArtifact={onArtifact}
        />
      ))}
      {missingArtifacts.length > 0 && (
        <p className={cx("muted")} role="status">
          {finalArtifacts.length === 0
            ? t("最终产物正在加载…", "Loading final deliverables…")
            : t("部分最终产物正在加载…", "Loading remaining deliverables…")}
          {onRefresh && (
            <button
              type="button"
              className={cx("ghost small")}
              onClick={onRefresh}
            >
              {t("重新加载", "Reload")}
            </button>
          )}
        </p>
      )}
      <div
        className={cx("run-artifacts")}
        aria-label={t(`第 ${index} 次协作产物`, `Run #${index} deliverables`)}
      >
        {finalArtifacts.map((artifact) => (
          <ArtifactCard
            key={`${artifact.id}:${artifact.version}`}
            artifact={artifact}
            onOpen={(selected) => onArtifact?.(selected)}
          />
        ))}
      </div>
    </div>
  );
}
