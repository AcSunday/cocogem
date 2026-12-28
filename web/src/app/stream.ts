import {
  EVENT_WINDOW,
  eventMessage,
  mergeEvents,
  type Attempt,
  type Event,
  type Message,
  type Run,
  type Step,
} from "../api/client";
import {
  eventAttempt,
  eventBlindBatchUnsealed,
  eventRun,
  eventStep,
  mergeAttempt,
  mergeRun,
  mergeStep,
  type BlindBatchUnsealedEvent,
} from "./merge";

// Consecutive snapshots replace the same text. Retain the latest one for
// pre-tool narration, without retaining an entire growing body per token.
// Never cross a tool, attempt, message, or member boundary. The event history
// API, cursors and message reducer still receive every frame.
export function appendActivity(
  events: Event[],
  incoming: Event,
  limit: number,
): Event[] {
  const last = events.at(-1);
  if (
    last?.type === "message_delta" &&
    incoming.type === "message_delta" &&
    last.run_id === incoming.run_id &&
    last.step_id === incoming.step_id &&
    last.seq < incoming.seq
  ) {
    type Snapshot = { mode?: string; message?: Partial<Message> };
    const a = last.data as Snapshot | null;
    const b = incoming.data as Snapshot | null;
    if (
      a?.mode === "snapshot" &&
      b?.mode === "snapshot" &&
      a.message?.id &&
      a.message.id === b.message?.id &&
      a.message.attempt_id === b.message.attempt_id &&
      b.message.content &&
      b.message.content.length >= (a.message.content?.length ?? 0)
    ) {
      return [...events.slice(0, -1), incoming];
    }
  }
  return mergeEvents(events, incoming, limit);
}

/** One replay window projected into the objects the conversation renders. */
export type RunWindow = {
  events: Event[];
  messages: { seq: number; message: Message }[];
  steps: Step[];
  attempts: Attempt[];
  unsealedBatches: BlindBatchUnsealedEvent[];
  run?: Run;
  newest: number;
};

/**
 * Folds a page of run events into exactly one projection. The function is pure
 * so the replay rules can be tested without mounting the conversation.
 */
export function collectRunWindow(
  items: Event[],
  runID: string,
  limit = EVENT_WINDOW,
): RunWindow {
  let newest = 0;
  let events: Event[] = [];
  const messages: { seq: number; message: Message }[] = [];
  const steps = new Map<string, Step>();
  const attempts = new Map<string, Attempt>();
  const unsealedBatches: BlindBatchUnsealedEvent[] = [];
  let run: Run | undefined;
  for (const event of items) {
    newest = Math.max(newest, event.seq);
    events = appendActivity(events, event, limit);
    const unsealed = eventBlindBatchUnsealed(event);
    if (unsealed) unsealedBatches.push(unsealed);
    if (event.run_id !== runID) continue;
    const message = eventMessage(event);
    if (message && message.run_id === runID)
      messages.push({ seq: event.seq, message });
    const nextRun = eventRun(event);
    if (nextRun?.id === runID) run = run ? mergeRun(run, nextRun) : nextRun;
    const step = eventStep(event);
    if (step?.run_id === runID) {
      const previous = steps.get(step.id);
      steps.set(step.id, previous ? mergeStep(previous, step) : step);
    }
    const attempt = eventAttempt(event);
    if (attempt?.run_id === runID) {
      const previous = attempts.get(attempt.id);
      attempts.set(
        attempt.id,
        previous ? mergeAttempt(previous, attempt) : attempt,
      );
    }
  }
  return {
    events,
    messages,
    steps: [...steps.values()],
    attempts: [...attempts.values()],
    unsealedBatches,
    run,
    newest,
  };
}
