import { expect, it } from "vitest";
import type { Run, Message } from "../api/client";
import { runTurns } from "./retry";
import { turnWindow } from "./turnWindow";

const runs = Array.from({ length: 40 }, (_, i) => ({ id: "r" + i }) as Run);
const turns = runTurns(runs);
const messages = runs.map(
  (run, i) =>
    ({ id: "m" + i, run_id: run.id, content: "a".repeat(5000) }) as Message,
);
const latest = { hasOlderPage: false, browsing: false };
it("bounds Markdown work, and reveals earlier turns without hiding the newest reply", () => {
  expect(turnWindow(turns, messages, latest)).toEqual({
    first: 0,
    start: 34,
    end: 40,
  });
  expect(turnWindow(turns, messages, { ...latest, before: 34 })).toEqual({
    first: 0,
    start: 28,
    end: 40,
  });
  expect(
    turnWindow(turns, messages, { ...latest, firstVisibleID: "r28" }).start,
  ).toBe(28);
  expect(
    turnWindow(turns, messages, { ...latest, target: "#message-m3" }).start,
  ).toBe(3);
  expect(turnWindow(turns, [], latest).start).toBe(30);
});
it("respects server pages and the latest retry of an older question", () => {
  expect(
    turnWindow(turns, messages.slice(4, 22), {
      hasOlderPage: true,
      browsing: true,
    }),
  ).toEqual({ first: 4, start: 16, end: 22 });
  const retry = { id: "retry", input: { retry_of_run_id: "r1" } } as Run;
  expect(
    turnWindow(runTurns([...runs, retry]), messages, {
      ...latest,
      latestRunID: "retry",
    }).start,
  ).toBe(1);
});
