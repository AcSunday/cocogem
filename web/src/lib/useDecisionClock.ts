import { useEffect, useRef, type FocusEvent } from "react";

// Only count short spans between interactions on the same decision. The
// server receives one duration with the user's answer, never an event stream.
const idleMS = 30_000;

export function useDecisionClock() {
  const totals = useRef(new Map<string, number>());
  const last = useRef<{ id: string; time: number } | undefined>(undefined);

  useEffect(() => {
    const stop = () => {
      last.current = undefined;
    };
    window.addEventListener("blur", stop);
    document.addEventListener("visibilitychange", stop);
    return () => {
      window.removeEventListener("blur", stop);
      document.removeEventListener("visibilitychange", stop);
    };
  }, []);

  function touch(id: string) {
    if (document.hidden || !document.hasFocus()) {
      last.current = undefined;
      return;
    }
    const time = performance.now();
    const previous = last.current;
    last.current = { id, time };
    if (previous?.id !== id) return;
    const gap = time - previous.time;
    if (gap > 0 && gap < idleMS)
      totals.current.set(id, (totals.current.get(id) ?? 0) + gap);
  }

  function bind(id: string) {
    const active = () => touch(id);
    const stop = () => {
      if (last.current?.id === id) last.current = undefined;
    };
    return {
      onPointerEnter: active,
      onPointerDownCapture: active,
      onPointerMoveCapture: active,
      onKeyDownCapture: active,
      onInputCapture: active,
      onFocusCapture: active,
      onScrollCapture: active,
      onPointerLeave: stop,
      onBlurCapture: (event: FocusEvent) => {
        if (event.currentTarget.contains(event.relatedTarget as Node | null)) {
          return;
        }
        stop();
      },
    };
  }
  function read(id: string) {
    touch(id);
    last.current = undefined;
    return Math.round(totals.current.get(id) ?? 0) || undefined;
  }
  return { bind, read };
}
