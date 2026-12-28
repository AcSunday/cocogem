import { t } from "../../lib/i18n";
import type { UsageReport } from "../../api/client";

export function formatTokens(n: number): string {
  if (!Number.isFinite(n) || n <= 0) return "0";
  if (n >= 1_000_000_000) return `${(n / 1_000_000_000).toFixed(2)}B`;
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(2)}M`;
  if (n >= 10_000) return `${(n / 1_000).toFixed(1)}K`;
  if (n >= 1_000) return `${(n / 1_000).toFixed(2)}K`;
  return n.toLocaleString();
}

export function formatExactTokens(n: number): string {
  if (!Number.isFinite(n)) return "0";
  return Math.round(n).toLocaleString();
}

export function formatUSD(usd: number): string {
  if (!Number.isFinite(usd) || usd < 0) return "$0.00";
  if (usd === 0) return "$0.00";
  if (usd < 0.01) return `$${usd.toFixed(4)}`;
  if (usd < 1) return `$${usd.toFixed(3)}`;
  return `$${usd.toFixed(2)}`;
}

export function formatPercent(part: number, whole: number): string {
  if (whole <= 0 || part <= 0) return "0%";
  const pct = (part / whole) * 100;
  return pct >= 10 ? `${pct.toFixed(0)}%` : `${pct.toFixed(1)}%`;
}

export function inputTokens(
  usage: Pick<
    UsageReport["totals"],
    "input_tokens" | "cache_read_tokens" | "cache_creation_tokens"
  >,
) {
  return (
    usage.input_tokens + usage.cache_read_tokens + usage.cache_creation_tokens
  );
}

export function executorLabel(raw: string): string {
  switch (raw) {
    case "claude":
      return "Claude";
    case "codex":
      return "Codex";
    case "agy":
      return "Antigravity";
    case "pi":
      return "Pi";
    case "opencode":
      return "OpenCode";
    case "":
    case "unknown":
      return t("未知 CLI", "Unknown CLI");
    default:
      return raw;
  }
}
