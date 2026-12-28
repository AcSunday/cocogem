import { useCallback, useMemo, useRef, useState } from "react";
import { getTaskBoard, type TaskBoard } from "../../api/client";
import { taskFocus, taskTitle } from "../../lib/tasks";

// One snapshot feeds the badge, overview and command palette.
export function useTaskIndex() {
  const [board, setBoard] = useState<TaskBoard>();
  const request = useRef(0);
  const refresh = useCallback(async () => {
    const ticket = ++request.current;
    try {
      const next = await getTaskBoard();
      if (ticket === request.current) setBoard(next);
    } catch {
      // Keep the last successful snapshot while disconnected.
    }
  }, []);
  const tasks = useMemo(
    () =>
      (board?.tasks ?? [])
        .filter((item) => item?.task && !item.task.parent_id)
        .map((item) => {
          const { id, workspace_id: workspaceID, status } = item.task;
          const focus =
            status === "pending_accept" || status === "awaiting_acceptance"
              ? "review"
              : item.revision
                ? taskFocus(item, board?.needs_attention ?? [])
                : status;
          return {
            id,
            workspaceID,
            focus,
            title: item.revision ? taskTitle(item) : item.task.title || "",
          };
        }),
    [board],
  );
  const reviews = useMemo(
    () => tasks.filter((item) => item.focus === "review"),
    [tasks],
  );
  return { tasks, reviews, refresh };
}
