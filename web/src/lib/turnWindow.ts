import type { Message } from "../api/client";
import type { RunTurn } from "./retry";

// The server pages messages, but returns the complete run index. Keep retries
// together, even at a page boundary, and budget the initial Markdown work.
const TURN_LIMIT = 10;
const CHARACTER_LIMIT = 32000;

type WindowOptions = {
  hasOlderPage: boolean;
  browsing: boolean;
  target?: string;
  firstVisibleID?: string;
  before?: number;
  latestRunID?: string;
};
export function turnWindow(
  turns: RunTurn[],
  messages: Message[],
  {
    hasOlderPage,
    browsing,
    target,
    firstVisibleID,
    before,
    latestRunID,
  }: WindowOptions,
) {
  const weights = new Map<string, number>();
  let targetRun = "";
  for (const message of messages) {
    weights.set(
      message.run_id,
      (weights.get(message.run_id) ?? 0) + (message.content?.length ?? 0),
    );
    if (target === "#message-" + encodeURIComponent(message.id))
      targetRun = message.run_id;
  }
  const hasMessage = (turn: RunTurn) =>
    turn.runs.some((run) => weights.has(run.id));
  const first = hasOlderPage ? Math.max(0, turns.findIndex(hasMessage)) : 0;
  let end = turns.length;
  if (browsing && weights.size) {
    while (end > first && !hasMessage(turns[end - 1])) end--;
  }
  const limit = before ?? end;
  let start = limit;
  let characters = 0;
  while (start > first && limit - start < TURN_LIMIT) {
    const cost = turns[start - 1].runs.reduce(
      (total, run) => total + (weights.get(run.id) ?? 0),
      0,
    );
    if (start < limit && characters + cost > CHARACTER_LIMIT) break;
    characters += cost;
    start--;
  }
  // A direct link or an explicitly revealed turn must remain reachable after
  // the next snapshot. The latest run can itself be a retry of an older turn.
  const latest = !browsing ? latestRunID : undefined;
  for (let i = first; i < start; i++) {
    const turn = turns[i];
    if (
      turn.root.id === firstVisibleID ||
      turn.runs.some((r) => r.id === targetRun || r.id === latest)
    ) {
      start = i;
      break;
    }
  }
  return { first, start, end };
}
