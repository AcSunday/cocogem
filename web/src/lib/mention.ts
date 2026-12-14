import { useState, type KeyboardEvent } from "react";
import type { Agent } from "../api/client";

/** The "@query" being typed right before the caret, if any. */
export function mentionAt(text: string, caret: number) {
  const match = text.slice(0, caret).match(/(^|\s)@([^\s@]*)$/);
  if (!match) return null;
  return { start: caret - match[2].length - 1, query: match[2].toLowerCase() };
}

export function mentionMatches<
  Member extends Pick<Agent, "handle" | "display_name"> &
    Partial<Pick<Agent, "aliases">>,
>(agents: readonly Member[], query: string) {
  return agents.filter((agent) =>
    [agent.handle, agent.display_name, ...(agent.aliases ?? [])].some((name) =>
      name.toLowerCase().startsWith(query),
    ),
  );
}

/** A bare @ opens suggestions without selecting a recipient. */
export function useMentionMenu(query: string | undefined, count: number) {
  const [selected, setSelected] = useState<number>();
  const index = Math.min(selected ?? (query ? 0 : -1), count - 1);

  function handleKey(
    event: KeyboardEvent<HTMLTextAreaElement>,
    pick: (i: number) => void,
  ) {
    if (!count) return false;
    const { key, shiftKey } = event;
    if (key === "ArrowUp" || key === "ArrowDown") {
      const next =
        key === "ArrowDown" ? index + 1 : index <= 0 ? count - 1 : index - 1;
      setSelected(next % count);
    } else if (
      !shiftKey &&
      (key === "Tab" || (key === "Enter" && index >= 0))
    ) {
      pick(Math.max(0, index));
    } else {
      return false;
    }
    event.preventDefault();
    return true;
  }

  return { index, handleKey, reset: () => setSelected(undefined) };
}

/** Replace the typed "@query" with the member's handle and place the caret after it. */
export function applyMention(
  text: string,
  start: number,
  caret: number,
  handle: string,
) {
  const inserted = `@${handle} `;
  return {
    text: text.slice(0, start) + inserted + text.slice(caret),
    caret: start + inserted.length,
  };
}
