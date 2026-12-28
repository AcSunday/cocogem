import type { Attempt, Event, Step } from "../api/client";

export type MemberTiming = { start: number; end?: number };

export function memberTimings(
  steps: Step[],
  attempts: Attempt[],
  events: Event[],
  runDone: boolean,
) {
  const times = new Map<string, MemberTiming>();
  const starts = new Map<string, number>();
  const ends = new Map<string, number>();
  function record(id: string, start?: string, end?: string) {
    const from = Date.parse(start ?? "");
    const to = Date.parse(end ?? "");
    if (Number.isFinite(from))
      starts.set(id, Math.min(starts.get(id) ?? Infinity, from));
    if (Number.isFinite(to)) ends.set(id, Math.max(ends.get(id) ?? 0, to));
  }
  for (const item of attempts)
    record(item.step_id, item.started_at, item.finished_at);
  for (const event of events) {
    if (!event.step_id) continue;
    if (event.type === "attempt_started" || event.type === "step_started")
      record(event.step_id, event.occurred_at);
    if (event.type === "step_finished" || event.type === "attempt_finished")
      record(event.step_id, undefined, event.occurred_at);
  }
  for (const step of steps) {
    // The engine stamps this only at first dispatch, after preflight, and
    // keeps it across retries. Concurrent calls therefore count only once.
    const dispatch = Date.parse(step.started_at ?? "");
    const start = Number.isFinite(dispatch) ? dispatch : starts.get(step.id);
    if (start === undefined) continue;
    const end = ends.get(step.id);
    if (!runDone && step.status === "running") times.set(step.id, { start });
    else if (end !== undefined && end >= start)
      times.set(step.id, { start, end });
  }
  return times;
}

export function formatElapsed(milliseconds: number): string {
  let seconds = Math.max(0, Math.floor(milliseconds / 1000));
  if (!Number.isFinite(seconds)) return "";
  const parts: string[] = [];
  for (const [span, unit] of [
    [604800, "w"],
    [86400, "d"],
    [3600, "h"],
    [60, "m"],
    [1, "s"],
  ] as const) {
    const count = Math.floor(seconds / span);
    if (count) parts.push(count + unit);
    seconds %= span;
  }
  return parts.join(" ") || "0s";
}
