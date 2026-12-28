import { useCallback, useMemo, useRef, useState } from "react";
import { getTaskBoard, type TaskBoard } from "../../api/client";
import { useLanguage } from "../../lib/i18n";
import { compareTasks, taskFocusMeta, taskTitle } from "../../lib/tasks";

export function indexTasks(board?: TaskBoard) {
  const rows = (board?.tasks ?? []).filter((item) => item?.task);
  const tasks = rows
    .filter((item) => !item.task.parent_id)
    .map((item) => {
      const { id, workspace_id: workspaceID, status } = item.task;
      const meta = taskFocusMeta(item, board?.needs_attention ?? []);
      if (
        !item.progress &&
        (status === "pending_accept" || status === "awaiting_acceptance")
      )
        meta.focus = "review";
      return {
        id,
        workspaceID,
        item,
        meta,
        focus: meta.focus,
        title: item.revision ? taskTitle(item) : item.task.title || "",
      };
    })
    .sort(compareTasks);
  const reviews = tasks.filter((row) => row.focus === "review");
  const decisions = tasks.filter((row) => row.focus === "attention");
  const decisionRoots = new Set(decisions.map((row) => row.id));
  const taskGateThreads = new Set(
    rows
      .filter(
        (item) =>
          (item.pending_permissions ?? 0) > 0 &&
          decisionRoots.has(item.task.root_task_id || item.task.id),
      )
      .map((item) => item.task.thread_id),
  );
  return { tasks, reviews, decisions, taskGateThreads };
}

// One snapshot feeds the badge, overview and command palette.
export function useTaskIndex() {
  const [board, setBoard] = useState<TaskBoard>();
  const [language] = useLanguage();
  const request = useRef(0);
  const updateBoard = useCallback((next: TaskBoard) => {
    request.current++;
    setBoard(next);
  }, []);
  const refresh = useCallback(async () => {
    const ticket = ++request.current;
    try {
      const next = await getTaskBoard();
      if (ticket === request.current) setBoard(next);
    } catch {
      // Keep the last successful snapshot while disconnected.
    }
  }, []);
  const index = useMemo(() => indexTasks(board), [board, language]);
  return { ...index, refresh, updateBoard };
}
