import { describe, expect, it } from "vitest";
import { formatToolDuration } from "./duration";

describe("formatToolDuration", () => {
  it.each([
    [0, "0 ms"],
    [1, "1 ms"],
    [42, "42 ms"],
    [999, "999 ms"],
    [999.4, "999 ms"],
  ])("keeps %s below one second in ms", (input, expected) => {
    expect(formatToolDuration(input)).toBe(expected);
  });

  it.each([
    [1000, "1.00s"],
    [1500, "1.50s"],
    [4981, "4.98s"],
    [10000, "10.00s"],
    [59500, "59.50s"],
    [59994, "59.99s"],
    [999.6, "1.00s"],
  ])("shows %s as seconds with two decimals", (input, expected) => {
    expect(formatToolDuration(input)).toBe(expected);
  });

  it.each([
    [60000, "1m"],
    [65000, "1m 5s"],
    [119000, "1m 59s"],
    [3540000, "59m"],
  ])("shows %s with minutes and seconds", (input, expected) => {
    expect(formatToolDuration(input)).toBe(expected);
  });

  it.each([
    [3600000, "1h"],
    [3661000, "1h 1m"],
    [5400000, "1h 30m"],
    [82800000, "23h"],
  ])("shows %s with hours and minutes", (input, expected) => {
    expect(formatToolDuration(input)).toBe(expected);
  });

  it.each([
    [86400000, "1d"],
    [90061000, "1d 1h"],
    [3 * 86400000 + 5 * 3600000, "3d 5h"],
    [10 * 86400000, "10d"],
  ])("shows %s with days and hours", (input, expected) => {
    expect(formatToolDuration(input)).toBe(expected);
  });

  it.each([
    [59995, "1m"],
    [59999, "1m"],
    [3599499, "59m 59s"],
    [3599500, "1h"],
    [3599999, "1h"],
    [86399999, "1d"],
  ])("carries the rounded value %s into the next unit", (input, expected) => {
    expect(formatToolDuration(input)).toBe(expected);
  });

  it("never renders 60.00s, 60m or 24h", () => {
    for (const input of [59995, 59999, 3599999, 86399999]) {
      expect(formatToolDuration(input)).not.toMatch(/60\.00s|\b60m\b|\b24h\b/);
    }
  });

  it("clamps negative durations to zero", () => {
    expect(formatToolDuration(-1)).toBe("0 ms");
    expect(formatToolDuration(-5000)).toBe("0 ms");
  });

  it("returns an empty string for non-finite or non-numeric input", () => {
    expect(formatToolDuration(Number.NaN)).toBe("");
    expect(formatToolDuration(Infinity)).toBe("");
    expect(formatToolDuration(-Infinity)).toBe("");
    expect(formatToolDuration(undefined as unknown as number)).toBe("");
    expect(formatToolDuration("42" as unknown as number)).toBe("");
  });
});

describe("formatToolDuration rounding precision", () => {
  it.each([
    [1004, "1.00s"],
    [1005, "1.01s"],
    [1006, "1.01s"],
    [4984, "4.98s"],
    [4985, "4.99s"],
    [10005, "10.01s"],
    [59994, "59.99s"],
    [59995, "1m"],
  ])("rounds %s ms to 10 ms in decimal, not binary (%s)", (input, expected) => {
    expect(formatToolDuration(input)).toBe(expected);
  });

  it.each([
    [59999, "1m"],
    [90499, "1m 30s"],
    [119499, "1m 59s"],
    [119500, "2m"],
    [3599499, "59m 59s"],
    [3599500, "1h"],
  ])("rounds minute-range %s ms straight to seconds (%s)", (input, expected) => {
    expect(formatToolDuration(input)).toBe(expected);
  });

  it.each([
    [3629999, "1h"],
    [3630000, "1h 1m"],
    [86369500, "23h 59m"],
    [86369999, "23h 59m"],
    [86370000, "1d"],
  ])("rounds hour-range %s ms straight to minutes (%s)", (input, expected) => {
    expect(formatToolDuration(input)).toBe(expected);
  });

  it.each([
    [88199999, "1d"],
    [88200000, "1d 1h"],
    [2 * 86400000 + 5399999, "2d 1h"],
    [2 * 86400000 + 5400000, "2d 2h"],
  ])("rounds day-range %s ms straight to hours (%s)", (input, expected) => {
    expect(formatToolDuration(input)).toBe(expected);
  });

  it("never rolls over early or renders an out-of-range unit", () => {
    for (const input of [59999, 3599999, 86369999, 86399999, 88199999]) {
      expect(formatToolDuration(input)).not.toMatch(
        /60\.00s|\b60m\b|\b60s\b|\b24h\b/,
      );
    }
  });
});
