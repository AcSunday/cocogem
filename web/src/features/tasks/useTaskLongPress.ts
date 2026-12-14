import { useEffect, useRef, type HTMLAttributes } from "react";

const holdMs = 500;
const moveTolerance = 10;

/** One gesture for the list and board, leaving nested action buttons alone. */
export function useTaskLongPress(
  enabled: boolean,
  select: (taskID: string) => void,
): HTMLAttributes<HTMLDivElement> {
  const press = useRef<{ timer: number; x: number; y: number } | null>(null);
  const consumeClick = useRef(false);

  function cancel() {
    if (press.current) window.clearTimeout(press.current.timer);
    press.current = null;
  }
  useEffect(() => cancel, [enabled]);

  return {
    onPointerDown(event) {
      cancel();
      consumeClick.current = false;
      if (!enabled || !event.isPrimary || event.button !== 0) return;
      const target = event.target as Element;
      if (target.closest("button:not([data-task-title]), input, a")) return;
      const row = target.closest<HTMLElement>("[data-task-id]");
      const id = row?.dataset.taskId;
      if (!row || !id) return;
      press.current = {
        x: event.clientX,
        y: event.clientY,
        timer: window.setTimeout(() => {
          press.current = null;
          if (!row.isConnected) return;
          consumeClick.current = true;
          select(id);
        }, holdMs),
      };
    },
    onPointerMove(event) {
      const start = press.current;
      if (
        start &&
        Math.hypot(event.clientX - start.x, event.clientY - start.y) >
          moveTolerance
      )
        cancel();
    },
    onPointerCancel: cancel,
    onPointerLeave: cancel,
    onPointerUp: cancel,
    onContextMenu(event) {
      if (press.current || consumeClick.current) event.preventDefault();
    },
    onClickCapture(event) {
      // Touch browsers may synthesize a click after the selection UI has moved.
      if (!consumeClick.current || event.detail === 0) return;
      consumeClick.current = false;
      event.preventDefault();
      event.stopPropagation();
    },
    onKeyDown(event) {
      if (!enabled || !event.shiftKey || event.key !== " ") return;
      const id = (event.target as HTMLElement).dataset.taskTitle;
      if (!id) return;
      event.preventDefault();
      select(id);
    },
  };
}
