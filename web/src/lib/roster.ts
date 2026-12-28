import type { Agent } from "../api/client";
export const CAT_ACCENTS = [
  "#5b8fe8",
  "#f09c4e",
  "#ee8a6b",
  "#38c9b0",
  "#c08bfa",
];
export const CLI_LABELS: Record<string, string> = {
  claude: "Claude Code",
  codex: "Codex",
  agy: "Antigravity",
  pi: "Pi",
  opencode: "OpenCode",
};

const order = [
  "cat:ragdoll",
  "cat:orange",
  "cat:maine",
  "cat:tuxedo",
  "cat:calico",
];
function rank(member: Agent) {
  const index = order.indexOf(member.avatar ?? "");
  return index < 0 ? order.length : index;
}

export function orderedCrew(crew: Agent[]) {
  return [...crew].sort((a, b) => rank(a) - rank(b));
}

export function roleSummary(agent: Agent) {
  return agent.role_description?.split(/[，。：:；\n]/)[0] || "";
}

export function catAccent(agent: Agent, index: number) {
  const preset = rank(agent);
  return CAT_ACCENTS[
    preset < order.length ? preset : index % CAT_ACCENTS.length
  ];
}
