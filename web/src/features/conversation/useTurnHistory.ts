import {
  useCallback,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type RefObject,
} from "react";
import type { Run, ThreadView } from "../../api/client";
import { errorText } from "../../lib/presentation";
import { runTurns } from "../../lib/retry";
import { turnWindow } from "../../lib/turnWindow";

type HistoryOptions = {
  view?: ThreadView;
  timeline: RefObject<HTMLDivElement | null>;
  follows: RefObject<boolean>;
  messageCursor: string;
  refreshGeneration: RefObject<number>;
  loadTurnDetails: (
    thread: string,
    generation: number,
    runs: Run[],
  ) => Promise<void>;
  setError: (message: string) => void;
};

// Decide what to mount at page boundaries, never mid-stream while the user
// is reading a previous turn. Locally revealed history is scoped to one page.
export function useTurnHistory({
  view,
  timeline,
  follows,
  refreshGeneration,
  messageCursor,
  loadTurnDetails,
  setError,
}: HistoryOptions) {
  const [range, setRange] = useState({ first: 0, start: 0, end: 0 });
  const pinned = useRef<
    { thread: string; cursor: string; first: string } | undefined
  >(undefined);
  const anchor = useRef<{ node: Element; top: number } | undefined>(undefined);
  const turns = useMemo(() => runTurns(view?.runs ?? []), [view?.runs]);
  const visibleTurns = useMemo(
    () => turns.slice(range.start, range.end),
    [turns, range],
  );

  const showPage = useCallback(
    async (page: ThreadView, cursor: string, generation: number) => {
      const thread = page.thread.id;
      if (
        pinned.current?.thread !== thread ||
        pinned.current?.cursor !== cursor
      )
        pinned.current = undefined;
      const groups = runTurns(page.runs);
      const next = turnWindow(groups, page.messages.items, {
        hasOlderPage: !!page.messages.next_cursor,
        browsing: !!cursor,
        target: location.hash,
        firstVisibleID: pinned.current?.first,
        latestRunID: page.runs.at(-1)?.id,
      });
      setRange(next);
      await loadTurnDetails(
        thread,
        generation,
        groups.slice(next.start, next.end).flatMap((turn) => turn.runs),
      );
    },
    [loadTurnDetails],
  );

  const revealEarlier = useCallback(() => {
    if (!view || range.start <= range.first) return;
    const next = turnWindow(turns, view.messages.items, {
      hasOlderPage: !!view.messages.next_cursor,
      browsing: !!messageCursor,
      before: range.start,
    });
    const node = timeline.current?.querySelector("[data-turn-id]");
    if (node) anchor.current = { node, top: node.getBoundingClientRect().top };
    follows.current = false;
    const thread = view.thread.id;
    pinned.current = {
      thread,
      cursor: messageCursor,
      first: turns[next.start].root.id,
    };
    setRange(next);
    const newlyVisible = turns
      .slice(next.start, range.start)
      .flatMap((turn) => turn.runs);
    void loadTurnDetails(thread, refreshGeneration.current, newlyVisible).catch(
      (error) => setError(errorText(error)),
    );
  }, [
    view,
    range,
    turns,
    messageCursor,
    timeline,
    follows,
    loadTurnDetails,
    refreshGeneration,
    setError,
  ]);

  useLayoutEffect(() => {
    const before = anchor.current;
    if (!before) return;
    if (timeline.current && before.node.isConnected)
      timeline.current.scrollTop +=
        before.node.getBoundingClientRect().top - before.top;
    anchor.current = undefined;
  }, [range, timeline]);

  return {
    visibleTurns,
    turnOffset: range.start,
    earlierTurns: range.start - range.first,
    revealEarlier,
    showPage,
  };
}
