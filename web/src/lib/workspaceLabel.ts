import type { Workspace } from "../api/client";

// A workspace may be a reading room or the parent of many repositories.
export function workspaceLabel(workspace: Workspace): string {
  return (
    workspace.description ||
    workspace.root?.split(/[\\/]/).filter(Boolean).pop() ||
    ""
  );
}

const workspaceColors = [
  "jade",
  "sapphire",
  "coral",
  "violet",
  "amber",
] as const;

export function workspaceAccent(index: number) {
  return "var(--prism-" + workspaceColors[index % workspaceColors.length] + ")";
}

export function activeWorkspaceFirst(
  workspaces: Workspace[],
  activeID: string,
) {
  const active = workspaces.findIndex((item) => item.id === activeID);
  if (active <= 0) return workspaces;
  return [
    workspaces[active],
    ...workspaces.slice(0, active),
    ...workspaces.slice(active + 1),
  ];
}
