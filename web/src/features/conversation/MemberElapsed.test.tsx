import { act, cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import type { Attempt, Step } from "../../api/client";
import { memberTimings, formatElapsed } from "../../lib/memberTiming";
import { MemberElapsed } from "./MemberElapsed";

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});
it("counts from dispatch each second and stops on completion", () => {
  vi.useFakeTimers();
  const start = Date.parse("2026-10-11T10:00:00Z");
  vi.setSystemTime(start + 59000);
  const { rerender } = render(<MemberElapsed timing={{ start }} />);
  expect(screen.getByText("59s")).toBeVisible();
  act(() => vi.advanceTimersByTime(1000));
  expect(screen.getByText("1m")).toBeVisible();
  act(() => vi.advanceTimersByTime(1000));
  expect(screen.getByText("1m 1s")).toBeVisible();
  rerender(<MemberElapsed timing={{ start, end: start + 62000 }} />);
  act(() => vi.advanceTimersByTime(10000));
  expect(screen.getByText("1m 2s")).toBeVisible();
  expect(vi.getTimerCount()).toBe(0);
});
it("keeps the first dispatch across attempts and never attributes another member's time", () => {
  const start = Date.parse("2026-10-11T10:00:00Z");
  const stamp = (seconds: number) =>
    new Date(start + seconds * 1000).toISOString();
  const steps = [
    { id: "a", started_at: stamp(1), status: "succeeded" },
  ] as Step[];
  const attempts = [
    { step_id: "a", started_at: stamp(4), finished_at: stamp(10) },
    { step_id: "a", started_at: stamp(13), finished_at: stamp(30) },
    { step_id: "b", started_at: stamp(1), finished_at: stamp(70) },
  ] as Attempt[];
  expect(memberTimings(steps, attempts, [], true).get("a")).toEqual({
    start: start + 1000,
    end: start + 30000,
  });
  expect(memberTimings(steps, [], [], true).size).toBe(0);
  expect(
    [0, 60, 3600, 86400, 604800, 694861].map((second) =>
      formatElapsed(second * 1000),
    ),
  ).toEqual(["0s", "1m", "1h", "1d", "1w", "1w 1d 1h 1m 1s"]);
});
