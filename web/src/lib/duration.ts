/**
 * Formats a tool/process execution duration given in milliseconds.
 *
 * - < 1000 ms: whole milliseconds ("42 ms")
 * - < 59.995 s: seconds with two decimals ("4.98s")
 * - < 1 h: minutes and seconds ("1m 5s")
 * - < 1 d: hours and minutes ("1h 30m")
 * - otherwise: days and hours ("3d 5h")
 *
 * The input is normalised to integer milliseconds first. Every tier then rounds
 * half-up straight from those milliseconds to its own final precision (10 ms,
 * 1 s, 1 min, 1 h) using integer arithmetic only, so binary floating point never
 * decides a decimal midpoint and a lower tier never rounds twice. The tier is
 * picked from the rounded value, so a result can never read 60.00s, 60s, 60m or
 * 24h. Negative input clamps to 0 ms; NaN, Infinity and non-numbers yield an
 * empty string.
 */
export function formatToolDuration(ms: number): string {
  if (typeof ms !== "number" || !Number.isFinite(ms)) return "";
  const rounded = Math.max(0, Math.round(ms));
  if (rounded < 1000) return `${rounded} ms`;

  const centis = Math.floor((rounded + 5) / 10);
  if (centis < 6000) {
    const whole = Math.floor(centis / 100);
    const frac = String(centis % 100).padStart(2, "0");
    return `${whole}.${frac}s`;
  }

  const seconds = Math.floor((rounded + 500) / 1000);
  if (seconds < 3600) {
    const minutes = Math.floor(seconds / 60);
    const rest = seconds % 60;
    return rest ? `${minutes}m ${rest}s` : `${minutes}m`;
  }

  const totalMinutes = Math.floor((rounded + 30_000) / 60_000);
  if (totalMinutes < 1440) {
    const hours = Math.floor(totalMinutes / 60);
    const minutes = totalMinutes % 60;
    return minutes ? `${hours}h ${minutes}m` : `${hours}h`;
  }

  const totalHours = Math.floor((rounded + 1_800_000) / 3_600_000);
  const days = Math.floor(totalHours / 24);
  const hours = totalHours % 24;
  return hours ? `${days}d ${hours}h` : `${days}d`;
}
