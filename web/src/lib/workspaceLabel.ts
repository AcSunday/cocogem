import type { Workspace } from "../api/client";

// Only present the repository and branch. Local directories stay in the editor.
export function workspaceLabel(workspace: Workspace): string {
  const repo = workspace.repo_url
    ?.replace(/\/$/, "")
    .replace(/\.git$/, "")
    .split(/[/:]/)
    .slice(-2)
    .join("/");
  const project = repo || workspace.root?.split(/[\\/]/).filter(Boolean).pop();
  return [project || workspace.description, workspace.base_branch]
    .filter(Boolean)
    .join(" · ");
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
