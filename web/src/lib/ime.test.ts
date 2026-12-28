import { describe, expect, it } from "vitest";
import { IME_POST_COMPOSITION_GUARD_MS, isIMECommitKeyEvent } from "./ime";

function keyEvent(
  key: string,
  overrides: { isComposing?: boolean; keyCode?: number } = {},
) {
  return {
    key,
    keyCode: overrides.keyCode ?? (key === "Enter" ? 13 : 0),
    nativeEvent: { isComposing: overrides.isComposing ?? false } as KeyboardEvent,
  };
}

describe("isIMECommitKeyEvent", () => {
  it("allows a normal Enter outside composition", () => {
    expect(isIMECommitKeyEvent(keyEvent("Enter"), false, 0, 1000)).toBe(false);
  });

  it("ignores keys while composing or with keyCode 229", () => {
    expect(isIMECommitKeyEvent(keyEvent("Enter"), true, 0, 1000)).toBe(true);
    expect(
      isIMECommitKeyEvent(
        keyEvent("Enter", { isComposing: true }),
        false,
        0,
        1000,
      ),
    ).toBe(true);
    expect(
      isIMECommitKeyEvent(keyEvent("Enter", { keyCode: 229 }), false, 0, 1000),
    ).toBe(true);
  });

  it("ignores confirming Enter immediately after WebKit compositionend", () => {
    expect(isIMECommitKeyEvent(keyEvent("Enter"), false, 1000, 1012)).toBe(
      true,
    );
    expect(
      isIMECommitKeyEvent(
        keyEvent("Enter"),
        false,
        1000,
        1000 + IME_POST_COMPOSITION_GUARD_MS - 1,
      ),
    ).toBe(true);
  });

  it("does not block non-Enter keys or Enter after the guard window", () => {
    expect(isIMECommitKeyEvent(keyEvent("a"), false, 1000, 1012)).toBe(false);
    expect(
      isIMECommitKeyEvent(
        keyEvent("Enter"),
        false,
        1000,
        1000 + IME_POST_COMPOSITION_GUARD_MS,
      ),
    ).toBe(false);
  });
});
