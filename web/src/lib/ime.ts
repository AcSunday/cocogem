import type { KeyboardEvent } from "react";

// macOS WebKit fires `compositionend` before the confirming Enter `keydown`
// (with `isComposing === false`). Ignore Enter briefly right after commit so
// choosing a Chinese/Japanese IME candidate does not submit the input.
export const IME_POST_COMPOSITION_GUARD_MS = 60;

export function isIMECommitKeyEvent(
  event: Pick<KeyboardEvent, "key" | "keyCode" | "nativeEvent">,
  composing: boolean,
  lastCompositionEndAt: number,
  now: number = performance.now(),
): boolean {
  if (composing || event.nativeEvent.isComposing || event.keyCode === 229) {
    return true;
  }
  return (
    event.key === "Enter" &&
    lastCompositionEndAt > 0 &&
    now - lastCompositionEndAt < IME_POST_COMPOSITION_GUARD_MS
  );
}
