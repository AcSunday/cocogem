import {
  useCallback,
  useEffect,
  useEffectEvent,
  useRef,
  type Dispatch,
  type MutableRefObject,
  type SetStateAction,
} from "react";
import {
  APIError,
  EVENT_WINDOW,
  applyMessageDelta,
  eventHistory,
  eventMessage,
  getRun,
  getSystem,
  mergeMessage,
  terminal,
  type Artifact,
  type Attempt,
  type Event,
  type Message,
  type Run,
  type Step,
  type ThreadView,
} from "../../api/client";
import {
  eventAttempt,
  eventBlindBatchUnsealed,
  eventRun,
  eventStep,
  mergeAttempt,
  mergeByID,
  mergeRun,
  mergeStep,
  unsealRecords,
  withRunWarnings,
  type BlindBatchUnsealedEvent,
} from "../../app/merge";
import { appendActivity, collectRunWindow } from "../../app/stream";
import { t } from "../../lib/i18n";
import {
  errorText,
  mergeAttemptLiveness,
  nextLiveness,
  seedLiveness,
} from "../../lib/presentation";

export type UseRunStreamParams = {
  inspectedRun: Run | undefined;
  messages?: Message[];
  seededRunID: string;
  setSeededRunID: Dispatch<SetStateAction<string>>;
  threadID: string;
  workspaceID: string;
  refreshThread: (id: string) => Promise<void>;
  loadThreads: (workspaceID: string) => Promise<void>;
  requestPermissions: () => Promise<void> | void;
  setView: Dispatch<SetStateAction<ThreadView | undefined>>;
  setArtifacts?: Dispatch<SetStateAction<Artifact[]>>;
  setStepsByRun: Dispatch<SetStateAction<Record<string, Step[]>>>;
  setAttemptsByRun: Dispatch<SetStateAction<Record<string, Attempt[]>>>;
  setEvents: Dispatch<SetStateAction<Event[]>>;
  setLivenessByRun: Dispatch<SetStateAction<Record<string, Event[]>>>;
  setConnection: Dispatch<SetStateAction<string>>;
  setError: Dispatch<SetStateAction<string>>;
  messageCursorRef: MutableRefObject<string>;
  confirmedSeq: MutableRefObject<Record<string, number>>;
  appliedDelta: MutableRefObject<Record<string, number>>;
  snapshotSeq: MutableRefObject<Record<string, number>>;
  messageWatermark: MutableRefObject<Record<string, number>>;
  livenessClearedAt?: MutableRefObject<Record<string, Map<string, number>>>;
  settledSteps: MutableRefObject<Set<string>>;
  onLearningUpdated?: () => void;
};

/**
 * Seeds the active run's snapshot/recent window and streams live SSE events
 * until the run reaches a terminal status.
 */
export function useRunStream({
  inspectedRun,
  messages,
  seededRunID,
  setSeededRunID,
  threadID,
  workspaceID,
  refreshThread,
  loadThreads,
  requestPermissions,
  setView,
  setArtifacts,
  setStepsByRun,
  setAttemptsByRun,
  setEvents,
  setLivenessByRun,
  setConnection,
  setError,
  messageCursorRef,
  confirmedSeq,
  appliedDelta,
  snapshotSeq,
  messageWatermark,
  livenessClearedAt: sharedLivenessClearedAt,
  settledSteps,
  onLearningUpdated,
}: UseRunStreamParams) {
  // Tracks per-step clear timestamps so an older HTTP snapshot cannot revive
  // a liveness warning that live SSE progress already cleared.
  const localLivenessClearedAt = useRef<Record<string, Map<string, number>>>(
    {},
  );
  const livenessClearedAt = sharedLivenessClearedAt ?? localLivenessClearedAt;
  const applyBlindUnseal = useCallback(
    (thread: string, unsealed: BlindBatchUnsealedEvent) => {
      const { blindBatchID, unsealedAt, messageIDs } = unsealed;
      const idSet = messageIDs.length ? new Set(messageIDs) : undefined;
      setView((current) => {
        if (!current || current.thread.id !== thread) return current;
        const nextMsgs = unsealRecords(
          current.messages.items,
          blindBatchID,
          unsealedAt,
          idSet,
        );
        const nextSrcs = unsealRecords(
          current.sources ?? [],
          blindBatchID,
          unsealedAt,
        );
        if (!nextMsgs.changed && !nextSrcs.changed) return current;
        return {
          ...current,
          messages: nextMsgs.changed
            ? { ...current.messages, items: nextMsgs.items }
            : current.messages,
          sources: nextSrcs.changed ? nextSrcs.items : current.sources,
        };
      });
      if (setArtifacts) {
        setArtifacts((current) => {
          const next = unsealRecords(current, blindBatchID, unsealedAt);
          return next.changed ? next.items : current;
        });
      }
      setStepsByRun((current) => {
        let changed = false;
        const next: Record<string, Step[]> = {};
        for (const [runKey, list] of Object.entries(current)) {
          const updated = unsealRecords(list, blindBatchID, unsealedAt);
          if (updated.changed) {
            changed = true;
            settledSteps.current.delete(runKey);
          }
          next[runKey] = updated.items;
        }
        return changed ? next : current;
      });
    },
    [setArtifacts, setStepsByRun, setView, settledSteps],
  );
  useEffect(() => {
    if (!inspectedRun) return;
    const id = inspectedRun.id;
    const thread = threadID;
    let canceled = false;
    async function seed() {
      // The run view cursor is the end of the replay window, not proof that the
      // loaded message page already contains those deltas. Apply the seed
      // snapshots first and only then advance the confirmed high-water mark.
      let cursor = 0;
      let snapshotWarnings: Event[] | undefined;
      try {
        const detail = await getRun(id);
        if (typeof detail.cursor === "number")
          cursor = Math.max(cursor, detail.cursor);
        if (canceled) return;
        if (detail.run?.id === id) {
          const snapshot = detail.run;
          setView((current) => {
            if (!current || current.thread.id !== thread) return current;
            const runs = current.runs.map((run) =>
              run.id === id ? mergeRun(run, snapshot) : run,
            );
            return runs.every((run, index) => run === current.runs[index])
              ? current
              : { ...current, runs };
          });
          if (terminal(snapshot.status)) settledSteps.current.add(id);
        }
        if (Array.isArray(detail.steps))
          setStepsByRun((current) => ({
            ...current,
            [id]: mergeByID(current[id], detail.steps ?? [], mergeStep),
          }));
        const detailAttempts = detail.attempts ?? [];
        if (Array.isArray(detail.attempts)) {
          setAttemptsByRun((current) => ({
            ...current,
            [id]: mergeByID(current[id], detailAttempts, mergeAttempt),
          }));
          // Snapshots restore warnings older than the recent event window and
          // a missing warning is the backend's clear signal, unless live SSE
          // has already moved past this snapshot's cursor.
          const snapshotStale =
            typeof detail.cursor === "number" &&
            detail.cursor < (confirmedSeq.current[id] ?? 0);
          if (detailAttempts.length && !snapshotStale) {
            const cleared = livenessClearedAt.current[id];
            snapshotWarnings = mergeAttemptLiveness(
              [],
              detailAttempts,
              id,
              cleared,
            );
            setLivenessByRun((current) =>
              withRunWarnings(
                current,
                id,
                mergeAttemptLiveness(
                  current[id] ?? [],
                  detailAttempts,
                  id,
                  cleared,
                ),
              ),
            );
          }
        }
      } catch (error) {
        if (canceled) return;
        setError(errorText(error));
      }
      if (canceled) return;
      // Seed only the recent window; full history stays in EventHistory.
      const after = Math.max(0, cursor - EVENT_WINDOW);
      try {
        const page = await eventHistory(
          id,
          after ? String(after) : "",
          EVENT_WINDOW,
        );
        if (canceled) return;
        const items = [...(page.items ?? [])].sort((a, b) => a.seq - b.seq);
        const window = collectRunWindow(items, id);
        const {
          events: seeded,
          messages,
          steps,
          attempts,
          unsealedBatches,
          run: runSnapshot,
          newest,
        } = window;
        setEvents(seeded);
        const warningsSnapshot = snapshotWarnings;
        setLivenessByRun((current) => {
          const runEvents = items.filter((event) => event.run_id === id);
          // Attempt snapshots were taken at cursor; older warnings in the
          // replay window are already reflected (or cleared) there.
          const warnings =
            warningsSnapshot !== undefined
              ? seedLiveness(
                  warningsSnapshot,
                  runEvents.filter((event) => event.seq > cursor),
                )
              : seedLiveness(current[id] ?? [], runEvents);
          return withRunWarnings(current, id, warnings);
        });
        if (messages.length)
          setView((current) => {
            if (!current || current.thread.id !== thread) return current;
            const index = new Map(
              current.messages.items.map((message, at) => [message.id, at]),
            );
            const next = current.messages.items.slice();
            for (const { message } of messages) {
              const at = index.get(message.id);
              if (at !== undefined) next[at] = mergeMessage(next[at], message);
              else if (messageCursorRef.current === "") {
                index.set(message.id, next.length);
                next.push(message);
              }
            }
            const changed =
              next.length !== current.messages.items.length ||
              next.some(
                (message, at) => message !== current.messages.items[at],
              );
            return changed
              ? { ...current, messages: { ...current.messages, items: next } }
              : current;
          });
        for (const { seq, message } of messages)
          messageWatermark.current[message.id] = Math.max(
            messageWatermark.current[message.id] ?? 0,
            seq,
          );
        if (runSnapshot)
          setView((current) => {
            if (!current || current.thread.id !== thread) return current;
            const runs = current.runs.map((run) =>
              run.id === id ? mergeRun(run, runSnapshot) : run,
            );
            return runs.every((run, index) => run === current.runs[index])
              ? current
              : { ...current, runs };
          });
        if (steps.length)
          setStepsByRun((current) => ({
            ...current,
            [id]: mergeByID(current[id], steps, mergeStep),
          }));
        if (attempts.length)
          setAttemptsByRun((current) => ({
            ...current,
            [id]: mergeByID(current[id], attempts, mergeAttempt),
          }));
        for (const unsealed of unsealedBatches) {
          applyBlindUnseal(thread, unsealed);
        }
        confirmedSeq.current[id] = Math.max(
          confirmedSeq.current[id] ?? 0,
          cursor,
          newest,
        );
        // Only events actually merged into the loaded page may suppress later
        // deltas; the run view cursor alone is not a message watermark.
        snapshotSeq.current[id] = Math.max(
          snapshotSeq.current[id] ?? 0,
          newest,
        );
      } catch (error) {
        if (canceled) return;
        // Streaming still starts from the snapshot high-water mark; older
        // events remain available through the on-demand history panel.
        setError(errorText(error));
        confirmedSeq.current[id] = Math.max(
          confirmedSeq.current[id] ?? 0,
          cursor,
        );
        // Initialize snapshotSeq from the run cursor on history failure so live
        // message_delta frames emitted after cursor are not dropped forever.
        snapshotSeq.current[id] = Math.max(
          snapshotSeq.current[id] ?? 0,
          cursor,
        );
      } finally {
        if (!canceled) {
          setSeededRunID(id);
          // One bounded refresh makes the thread snapshot agree with the run
          // view without polling; later frames still merge by message id.
          void refreshThread(thread).catch((error) =>
            setError(errorText(error)),
          );
        }
      }
    }
    void seed();
    return () => {
      canceled = true;
    };
  }, [
    inspectedRun?.id,
    threadID,
    refreshThread,
    setView,
    applyBlindUnseal,
    setStepsByRun,
    setAttemptsByRun,
    setEvents,
    setLivenessByRun,
    setSeededRunID,
    setError,
    messageCursorRef,
    confirmedSeq,
    snapshotSeq,
    messageWatermark,
    settledSteps,
  ]);

  // Read the current page without reconnecting the stream on every token.
  const isLocalProgress = useEffectEvent((event: Event) => {
    const data = event.data as Record<string, unknown> | undefined;
    if (!data) return false;
    if (event.type === "thinking_delta")
      return typeof data.text === "string" || data.truncated === true;
    if (event.type === "native_activity")
      return data.kind === "reasoning" || data.kind === "text_delta";
    if (event.type !== "message_delta" || !data.message_id) return false;
    if (
      !messages?.some(
        (message) =>
          message.id === data.message_id && message.run_id === event.run_id,
      )
    )
      return false;
    if (data.mode !== "snapshot")
      return (
        (data.mode === undefined || data.mode === "append") &&
        typeof data.text === "string"
      );
    const snapshot = data.message as Partial<Message> | undefined;
    return (
      snapshot?.id === data.message_id &&
      snapshot.run_id === event.run_id &&
      typeof snapshot.content === "string"
    );
  });

  useEffect(() => {
    if (!inspectedRun || seededRunID !== inspectedRun.id) return;
    // Finished runs have nothing to stream; their history stays paged.
    if (terminal(inspectedRun.status)) return;
    const id = inspectedRun.id;
    const thread = threadID;
    const after = confirmedSeq.current[id] ?? 0;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let disposed = false;
    let sseRefreshing = false;
    let sseRefreshQueued = false;
    const scheduleSSERefresh = () => {
      if (disposed) return;
      if (sseRefreshing) {
        sseRefreshQueued = true;
        return;
      }
      if (timer) return;
      timer = setTimeout(() => {
        timer = undefined;
        if (disposed) return;
        sseRefreshing = true;
        void refreshThread(thread)
          .catch((error) => setError(errorText(error)))
          .finally(() => {
            sseRefreshing = false;
            if (!disposed && sseRefreshQueued) {
              sseRefreshQueued = false;
              scheduleSSERefresh();
            }
          });
      }, 80);
    };
    const stream = new EventSource(
      `/api/v1/runs/${id}/events${after ? `?after=${after}` : ""}`,
    );
    setConnection(t("正在连接", "Connecting"));
    stream.onopen = () => setConnection(t("实时连接", "Live"));
    stream.onmessage = (message) => {
      const event = JSON.parse(message.data) as Event;
      // Replayed or cross-run frames must not move the cursor, apply a delta,
      // clear a warning, or trigger a reload.
      if (event.run_id !== id || event.seq <= (confirmedSeq.current[id] ?? 0))
        return;
      const contiguous = event.seq === (confirmedSeq.current[id] ?? 0) + 1;
      confirmedSeq.current[id] = event.seq;
      setEvents((current) => appendActivity(current, event, EVENT_WINDOW * 5));
      setLivenessByRun((current) => {
        const previous = current[event.run_id] ?? [];
        const next = nextLiveness(previous, event);
        if (next.length < previous.length) {
          const clearedMs = Math.max(
            Date.parse(event.occurred_at) || 0,
            Date.now(),
          );
          const map = (livenessClearedAt.current[event.run_id] ??= new Map());
          const key =
            event.type === "run_finished" ? "" : (event.step_id ?? "");
          map.set(key, Math.max(map.get(key) ?? 0, clearedMs));
        }
        return withRunWarnings(current, event.run_id, next);
      });
      // Run, permission, question and task lifecycle frames change sidebar &
      // header capsule projections; refresh them immediately instead of waiting
      // for background polling.
      if (
        event.type.startsWith("run_") ||
        event.type.startsWith("permission_") ||
        event.type.startsWith("question_") ||
        event.type.startsWith("task_")
      ) {
        void loadThreads(workspaceID);
        if (
          event.type.startsWith("permission_") ||
          event.type === "run_finished"
        ) {
          void requestPermissions();
        }
      }
      // Fold run/step/attempt/message lifecycle frames straight from SSE so
      // replying members and their chat bubbles appear immediately instead of
      // waiting for an HTTP refresh round-trip.
      const nextRun = eventRun(event);
      if (nextRun?.id === id) {
        setView((current) => {
          if (!current || current.thread.id !== thread) return current;
          const runs = current.runs.map((run) =>
            run.id === id ? mergeRun(run, nextRun) : run,
          );
          return runs.every((run, index) => run === current.runs[index])
            ? current
            : { ...current, runs };
        });
      }
      const unsealed = eventBlindBatchUnsealed(event);
      if (unsealed) {
        applyBlindUnseal(thread, unsealed);
      }
      const nextStep = eventStep(event);
      if (nextStep?.run_id === id) {
        setStepsByRun((current) => ({
          ...current,
          [id]: mergeByID(current[id], [nextStep], mergeStep),
        }));
      }
      const nextAttempt = eventAttempt(event);
      if (nextAttempt?.run_id === id) {
        setAttemptsByRun((current) => ({
          ...current,
          [id]: mergeByID(current[id], [nextAttempt], mergeAttempt),
        }));
      }
      if (
        event.type === "message_started" ||
        event.type === "message_finished"
      ) {
        const incoming = eventMessage(event);
        if (incoming && incoming.run_id === id) {
          messageWatermark.current[incoming.id] = Math.max(
            messageWatermark.current[incoming.id] ?? 0,
            event.seq,
          );
          setView((current) => {
            if (!current || current.thread.id !== thread) return current;
            const at = current.messages.items.findIndex(
              (item) => item.id === incoming.id,
            );
            if (at >= 0) {
              const merged = mergeMessage(current.messages.items[at], incoming);
              if (merged === current.messages.items[at]) return current;
              const items = current.messages.items.slice();
              items[at] = merged;
              return { ...current, messages: { ...current.messages, items } };
            }
            if (messageCursorRef.current !== "") return current;
            return {
              ...current,
              messages: {
                ...current.messages,
                items: [...current.messages.items, incoming],
              },
            };
          });
        }
      }
      // Replayed deltas predate the loaded snapshot; only newer ones update it.
      if (
        event.type === "message_delta" &&
        event.seq > (appliedDelta.current[event.run_id] ?? 0) &&
        event.seq >
          (snapshotSeq.current[event.run_id] ?? Number.MAX_SAFE_INTEGER)
      ) {
        appliedDelta.current[event.run_id] = event.seq;
        const data =
          event.data && typeof event.data === "object"
            ? (event.data as Record<string, unknown>)
            : {};
        const messageID =
          typeof data.message_id === "string" ? data.message_id : "";
        if (messageID) messageWatermark.current[messageID] = event.seq;
        const snapshotMessage = eventMessage(event);
        setView((current) => {
          if (!current) return current;
          const items = applyMessageDelta(current.messages.items, event);
          if (items !== current.messages.items) {
            return { ...current, messages: { ...current.messages, items } };
          }
          if (
            snapshotMessage &&
            snapshotMessage.run_id === id &&
            messageCursorRef.current === "" &&
            !current.messages.items.some(
              (item) => item.id === snapshotMessage.id,
            )
          ) {
            return {
              ...current,
              messages: {
                ...current.messages,
                items: [...current.messages.items, snapshotMessage],
              },
            };
          }
          return current;
        });
      }
      if (event.type === "learning_updated") {
        onLearningUpdated?.();
      }
      if (event.type === "run_finished") {
        stream.close();
        setConnection("");
        if (timer) {
          clearTimeout(timer);
          timer = undefined;
        }
        sseRefreshQueued = false;
        void refreshThread(thread);
        onLearningUpdated?.();
      } else if (!contiguous || !isLocalProgress(event)) {
        // Reconcile gaps, incomplete frames and lifecycle/resource changes.
        scheduleSSERefresh();
      }
    };
    stream.onerror = () => {
      setConnection(
        t("连接中断，正在重新连接", "Connection interrupted, reconnecting"),
      );
      void getSystem().catch((error) => {
        if (!(error instanceof APIError && error.status === 401))
          setError(errorText(error));
      });
    };
    return () => {
      disposed = true;
      stream.close();
      if (timer) clearTimeout(timer);
    };
  }, [
    inspectedRun?.id,
    inspectedRun?.status,
    seededRunID,
    threadID,
    workspaceID,
    refreshThread,
    loadThreads,
    requestPermissions,
    setView,
    applyBlindUnseal,
    setStepsByRun,
    setAttemptsByRun,
    setEvents,
    setLivenessByRun,
    setConnection,
    setError,
    messageCursorRef,
    confirmedSeq,
    appliedDelta,
    snapshotSeq,
    messageWatermark,
  ]);
}
