import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import {
  usageReport,
  type Agent,
  type UsageBreakdown,
  type UsageBucket,
  type UsageRange,
  type UsageReport,
} from "../../api/client";
import { t, useLanguage } from "../../lib/i18n";
import { errorText, formatDateTime } from "../../lib/presentation";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import usageStyles from "../../styles/usage.module.css";
import { Avatar } from "../../components/ui/Avatar";
import { Icon } from "../../components/ui/Icon";
import { Select } from "../../components/ui/Select";
import { SlidingTabs } from "../shell/MotionPrimitives";

const cx = scoped(base, controls, usageStyles);

type BreakdownTab = "model" | "executor" | "agent" | "workspace";

function UsageRangeGroup({
  range,
  ranges,
  onChange,
}: {
  range: UsageRange;
  ranges: { value: UsageRange; label: string }[];
  onChange: (next: UsageRange) => void;
}) {
  const containerRef = useRef<HTMLDivElement>(null);
  const btnRefs = useRef<Record<string, HTMLButtonElement | null>>({});
  const [thumb, setThumb] = useState<{
    left: number;
    width: number;
    ready: boolean;
  }>({ left: 0, width: 0, ready: false });

  useLayoutEffect(() => {
    const measure = () => {
      const container = containerRef.current;
      const active = btnRefs.current[range];
      if (!container || !active) return;
      const cRect = container.getBoundingClientRect();
      const bRect = active.getBoundingClientRect();
      setThumb({
        left: bRect.left - cRect.left,
        width: bRect.width,
        ready: bRect.width > 0,
      });
    };
    measure();
    const ro =
      typeof ResizeObserver !== "undefined"
        ? new ResizeObserver(measure)
        : null;
    if (containerRef.current && ro) ro.observe(containerRef.current);
    window.addEventListener("resize", measure);
    return () => {
      ro?.disconnect();
      window.removeEventListener("resize", measure);
    };
  }, [range, ranges.length]);

  return (
    <div
      ref={containerRef}
      className={cx("usage-range-group")}
      data-thumb-ready={thumb.ready ? "true" : undefined}
      role="group"
      aria-label={t("时间范围", "Time range")}
    >
      <span
        aria-hidden="true"
        className={cx("usage-range-thumb")}
        style={{
          width: thumb.width,
          transform: `translate3d(${thumb.left}px, 0, 0)`,
          opacity: thumb.ready ? 1 : 0,
        }}
      />
      {ranges.map((item) => (
        <button
          key={item.value}
          ref={(el) => {
            btnRefs.current[item.value] = el;
          }}
          type="button"
          className={cx("usage-range-btn")}
          aria-pressed={range === item.value}
          onClick={() => onChange(item.value)}
        >
          {item.label}
        </button>
      ))}
    </div>
  );
}

function QuotaWaits({ rows }: { rows: UsageReport["resource_quotas"] }) {
  if (!rows?.length) return null;
  const count = rows.reduce((sum, row) => sum + row.waiting_tasks, 0);
  return (
    <details className={cx("usage-waits")}>
      <summary>
        {t(
          `当前有 ${count} 个任务等待额度恢复`,
          `Tasks waiting for quota: ${count}`,
        )}
      </summary>
      {rows.map((row, index) => {
        const remaining = !row.subscription_known
          ? t("订阅归属未知", "Subscription unknown")
          : row.remaining == null
            ? t("剩余额度未知", "Quota unknown")
            : t(
                `剩余额度 ${row.remaining}`,
                `Remaining quota: ${row.remaining}`,
              );
        const reset = formatDateTime(row.reset_at);
        return (
          <p key={index}>
            {row.provider || t("未知连接", "Unknown connection")} ·{" "}
            {t(`${row.waiting_tasks} 个任务`, `Tasks: ${row.waiting_tasks}`)} ·{" "}
            {remaining} ·{" "}
            {reset
              ? t(`预计 ${reset} 恢复`, `Resets at ${reset}`)
              : t("恢复时间暂时未知", "Reset time unknown")}
            <br />
            {row.source === "adapter"
              ? t("连接回报", "Adapter report")
              : t("最近记录", "Last record")}{" "}
            {formatDateTime(row.observed_at)}
          </p>
        );
      })}
    </details>
  );
}

function formatTokens(n: number): string {
  if (!Number.isFinite(n) || n <= 0) return "0";
  if (n >= 1_000_000_000) return `${(n / 1_000_000_000).toFixed(2)}B`;
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(2)}M`;
  if (n >= 10_000) return `${(n / 1_000).toFixed(1)}K`;
  if (n >= 1_000) return `${(n / 1_000).toFixed(2)}K`;
  return n.toLocaleString();
}

function formatExactTokens(n: number): string {
  if (!Number.isFinite(n)) return "0";
  return Math.round(n).toLocaleString();
}

function formatUSD(usd: number): string {
  if (!Number.isFinite(usd) || usd < 0) return "$0.00";
  if (usd === 0) return "$0.00";
  if (usd < 0.01) return `$${usd.toFixed(4)}`;
  if (usd < 1) return `$${usd.toFixed(3)}`;
  return `$${usd.toFixed(2)}`;
}

function formatPercent(part: number, whole: number): string {
  if (whole <= 0 || part <= 0) return "0%";
  const pct = (part / whole) * 100;
  return pct >= 10 ? `${pct.toFixed(0)}%` : `${pct.toFixed(1)}%`;
}

function inputTokens(
  usage: Pick<
    UsageReport["totals"],
    "input_tokens" | "cache_read_tokens" | "cache_creation_tokens"
  >,
) {
  return (
    usage.input_tokens + usage.cache_read_tokens + usage.cache_creation_tokens
  );
}

function formatAttemptTime(iso: string): string {
  if (!iso) return "—";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  const mm = String(d.getMonth() + 1).padStart(2, "0");
  const dd = String(d.getDate()).padStart(2, "0");
  const hh = String(d.getHours()).padStart(2, "0");
  const mi = String(d.getMinutes()).padStart(2, "0");
  return `${mm}-${dd} ${hh}:${mi}`;
}

function executorLabel(raw: string): string {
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

function statusPill(status: string): { label: string; cls: string } {
  switch (status) {
    case "succeeded":
      return { label: t("已完成", "Succeeded"), cls: "usage-status-ok" };
    case "failed":
      return { label: t("失败", "Failed"), cls: "usage-status-fail" };
    case "canceled":
      return { label: t("已停止", "Canceled"), cls: "usage-status-warn" };
    case "interrupted":
      return { label: t("已中断", "Interrupted"), cls: "usage-status-warn" };
    case "running":
      return { label: t("运行中", "Running"), cls: "usage-status-neutral" };
    case "blocked":
      return { label: t("已阻塞", "Blocked"), cls: "usage-status-warn" };
    default:
      return { label: status || "—", cls: "usage-status-neutral" };
  }
}

function UsageChart({
  series,
  granularity,
}: {
  series: UsageBucket[];
  granularity: string;
}) {
  const [hovered, setHovered] = useState("");
  const [focused, setFocused] = useState("");
  const [selected, setSelected] = useState("");
  const plot = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(560);
  useEffect(() => {
    const element = plot.current;
    if (!element) return;
    const measure = () => setWidth(Math.max(220, element.clientWidth));
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(measure);
    observer.observe(element);
    return () => observer.disconnect();
  }, []);
  const maxTotal = useMemo(
    () =>
      series.reduce(
        (max, bucket) =>
          Math.max(max, bucket.total_tokens, bucket.cache_read_tokens),
        1,
      ),
    [series],
  );
  const activeIndex = series.findIndex(
    (bucket) => bucket.key === (hovered || focused || selected),
  );
  const activeBucket = series[activeIndex];

  const height = 236;
  const padLeft = 56;
  const padRight = 18;
  const padTop = 20;
  const padBottom = 28;
  const plotW = Math.max(80, width - padLeft - padRight);
  const plotH = height - padTop - padBottom;
  const baseBottom = padTop + plotH;
  const count = Math.max(series.length, 1);
  const stepX = series.length > 1 ? plotW / (series.length - 1) : 0;
  const hitSlotW = Math.max(24, series.length > 1 ? stepX : plotW);
  const labelEvery = Math.max(
    granularity === "hour" ? 3 : 1,
    Math.ceil(48 / Math.max(stepX, 32)),
  );
  const intervals = Math.min(maxTotal, 4);
  const ticks = Array.from({ length: intervals + 1 }, (_, i) => i / intervals);

  const points = useMemo(
    () =>
      series.map((bucket, idx) => {
        const x =
          series.length > 1 ? padLeft + idx * stepX : padLeft + plotW / 2;
        const yTotal = baseBottom - (bucket.total_tokens / maxTotal) * plotH;
        const yCache =
          baseBottom - (bucket.cache_read_tokens / maxTotal) * plotH;
        return { bucket, idx, x, yTotal, yCache };
      }),
    [series, padLeft, plotW, stepX, baseBottom, plotH, maxTotal],
  );

  const linePath =
    points.length > 1
      ? points
          .map(
            (pt, i) =>
              `${i === 0 ? "M" : "L"} ${pt.x.toFixed(1)} ${pt.yTotal.toFixed(1)}`,
          )
          .join(" ")
      : "";
  const areaPath =
    points.length > 1
      ? `${linePath} L ${points[points.length - 1].x.toFixed(1)} ${baseBottom.toFixed(1)} L ${points[0].x.toFixed(1)} ${baseBottom.toFixed(1)} Z`
      : "";
  const cachePath =
    points.length > 1
      ? points
          .map(
            (pt, i) =>
              `${i === 0 ? "M" : "L"} ${pt.x.toFixed(1)} ${pt.yCache.toFixed(1)}`,
          )
          .join(" ")
      : "";
  const activePoint = activeIndex >= 0 ? points[activeIndex] : undefined;

  return (
    <div
      className={cx("usage-chart")}
      onKeyDown={(event) => {
        if (event.key === "Escape") {
          setHovered("");
          setFocused("");
          setSelected("");
        }
      }}
    >
      <div
        className={cx(
          "usage-chart-readout",
          activeIndex >= Math.floor(count / 2) && "usage-chart-readout-leading",
        )}
        aria-live="polite"
      >
        {activeBucket && (
          <>
            <div className={cx("usage-readout-head")}>
              <strong>
                {activeBucket.key} · {activeBucket.attempts}{" "}
                {t("次执行", "attempts")}
              </strong>
            </div>
            <span className={cx("usage-readout-row")}>
              {t("总计", "Total")}:{" "}
              <strong className={cx("usage-readout-jade")}>
                {formatExactTokens(activeBucket.total_tokens)}
              </strong>
            </span>
            <span className={cx("usage-readout-row")}>
              {t("新输入", "Input")}:{" "}
              <strong>{formatExactTokens(activeBucket.input_tokens)}</strong>
            </span>
            <span className={cx("usage-readout-row")}>
              {t("缓存读取", "Cache read")}:{" "}
              <strong className={cx("usage-readout-sapphire")}>
                {formatExactTokens(activeBucket.cache_read_tokens)}
              </strong>
            </span>
            <span className={cx("usage-readout-row")}>
              {t("缓存命中率", "Cache hit rate")}:{" "}
              <strong className={cx("usage-readout-violet")}>
                {formatPercent(
                  activeBucket.cache_read_tokens,
                  inputTokens(activeBucket),
                )}
              </strong>
            </span>
            {activeBucket.cache_creation_tokens > 0 && (
              <span className={cx("usage-readout-row")}>
                {t("缓存写入", "Cache write")}:{" "}
                <strong>
                  {formatExactTokens(activeBucket.cache_creation_tokens)}
                </strong>
              </span>
            )}
            <span className={cx("usage-readout-row")}>
              {t("输出", "Output")}:{" "}
              <strong>{formatExactTokens(activeBucket.output_tokens)}</strong>
            </span>
            {activeBucket.reported_cost_usd > 0 && (
              <span className={cx("usage-readout-row")}>
                {t("实报费用", "Reported")}:{" "}
                <strong className={cx("usage-readout-cost")}>
                  {formatUSD(activeBucket.reported_cost_usd)}
                </strong>
              </span>
            )}
            {(activeBucket.estimated_cost_usd ?? 0) > 0 && (
              <span
                className={cx("usage-readout-row")}
                title={t(
                  "定价表估算，非 CLI 实报",
                  "Estimated from pricing table, not natively reported",
                )}
              >
                {t("估算费用", "Estimated")}:{" "}
                <strong>
                  ~{formatUSD(activeBucket.estimated_cost_usd ?? 0)}
                </strong>
              </span>
            )}
          </>
        )}
      </div>
      <div className={cx("usage-chart-wrap")} ref={plot}>
        <svg
          className={cx("usage-chart-svg")}
          viewBox={`0 0 ${width} ${height}`}
          role="group"
          aria-label={t("Tokens 消耗趋势图", "Token usage trend chart")}
        >
          <defs>
            <linearGradient id="prismUsageAreaGrad" x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" stopColor="#38c9b0" stopOpacity="0.32" />
              <stop offset="100%" stopColor="#38c9b0" stopOpacity="0.01" />
            </linearGradient>
          </defs>
          {ticks.map((ratio) => {
            const y = padTop + plotH * (1 - ratio);
            const value = Math.round(maxTotal * ratio);
            return (
              <g key={ratio}>
                <line
                  className={cx("usage-grid-line")}
                  x1={padLeft}
                  x2={width - padRight}
                  y1={y}
                  y2={y}
                />
                <text
                  className={cx("usage-axis-label")}
                  x={padLeft - 8}
                  y={y + 4}
                  textAnchor="end"
                >
                  {formatTokens(value)}
                </text>
              </g>
            );
          })}
          {areaPath && (
            <path
              className={cx("usage-area-fill")}
              d={areaPath}
              fill="url(#prismUsageAreaGrad)"
            />
          )}
          {cachePath && (
            <path className={cx("usage-line-cache")} d={cachePath} />
          )}
          {linePath && (
            <path className={cx("usage-line-total")} d={linePath} />
          )}
          {activePoint && (
            <line
              className={cx("usage-hover-guide")}
              x1={activePoint.x}
              x2={activePoint.x}
              y1={padTop}
              y2={baseBottom}
            />
          )}
          {points.map(({ bucket, idx, x, yTotal, yCache }) => {
            const showLabel =
              idx === 0 ||
              idx === count - 1 ||
              (idx % labelEvery === 0 && count - 1 - idx >= labelEvery);
            const isActive = activeIndex === idx;
            const hitX = Math.max(padLeft - 8, x - hitSlotW / 2);
            const hitW = Math.min(width - padRight - hitX + 8, hitSlotW);
            return (
              <g
                key={bucket.key}
                role="button"
                tabIndex={0}
                aria-label={`${bucket.key} · ${formatExactTokens(bucket.total_tokens)} tokens`}
                aria-pressed={selected === bucket.key}
                onMouseEnter={() => setHovered(bucket.key)}
                onMouseLeave={() => setHovered("")}
                onFocus={() => setFocused(bucket.key)}
                onBlur={() => setFocused("")}
                onClick={() =>
                  setSelected(bucket.key === selected ? "" : bucket.key)
                }
                onKeyDown={(event) => {
                  if (event.key === " " || event.key === "Enter") {
                    event.preventDefault();
                    setSelected(bucket.key === selected ? "" : bucket.key);
                  }
                }}
              >
                <rect
                  className={cx(
                    isActive ? "usage-bar-hit-active" : "usage-bar-hit",
                  )}
                  x={hitX}
                  y={padTop}
                  width={Math.max(12, hitW)}
                  height={plotH}
                  rx={4}
                />
                <circle
                  className={cx("usage-dot-cache")}
                  cx={x}
                  cy={yCache}
                  r={isActive ? 4.5 : 2.5}
                />
                <circle
                  className={cx("usage-dot-total")}
                  cx={x}
                  cy={yTotal}
                  r={isActive ? 6 : 3.5}
                />
                {showLabel && (
                  <text
                    className={cx(
                      isActive ? "usage-axis-label-active" : "usage-axis-label",
                    )}
                    x={x}
                    y={height - 8}
                    textAnchor={
                      series.length > 1 && idx === 0
                        ? "start"
                        : series.length > 1 && idx === count - 1
                          ? "end"
                          : "middle"
                    }
                  >
                    {bucket.label}
                  </text>
                )}
              </g>
            );
          })}
        </svg>
      </div>
    </div>
  );
}

/** Global Tokens & cost dashboard reachable from the far-left rail. */
export function UsagePage({
  globalAgents = [],
  onOpenThread,
  onOpenTask,
}: {
  globalAgents?: Pick<Agent, "id" | "avatar">[];
  onOpenThread: (workspaceID: string, threadID: string) => void;
  onOpenTask: (workspaceID: string, taskID: string) => void;
}) {
  useLanguage();
  const [range, setRange] = useState<UsageRange>("7d");
  const [workspaceID, setWorkspaceID] = useState("");
  const [executor, setExecutor] = useState("");
  const [agentID, setAgentID] = useState("");
  const [tab, setTab] = useState<BreakdownTab>("agent");
  const avatars = useMemo(
    () => new Map(globalAgents.map(({ id, avatar }) => [id, avatar])),
    [globalAgents],
  );
  const [report, setReport] = useState<UsageReport | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const requestSeq = useRef(0);

  const load = useCallback(async () => {
    const requestID = ++requestSeq.current;
    setLoading(true);
    setError("");
    try {
      const data = await usageReport({
        range,
        workspaceID: workspaceID || undefined,
        executor: executor || undefined,
        agentID: agentID || undefined,
      });
      if (requestID === requestSeq.current) setReport(data);
    } catch (err) {
      if (requestID === requestSeq.current) setError(errorText(err));
    } finally {
      if (requestID === requestSeq.current) setLoading(false);
    }
  }, [range, workspaceID, executor, agentID]);

  useEffect(() => {
    void load();
    return () => {
      requestSeq.current += 1;
    };
  }, [load]);

  const hasFilter = !!(workspaceID || executor || agentID);
  const totals = report?.totals;
  const totalInput = totals ? inputTokens(totals) : 0;

  const breakdownRows: UsageBreakdown[] = useMemo(() => {
    if (!report) return [];
    switch (tab) {
      case "model":
        return report.by_model;
      case "executor":
        return report.by_executor;
      case "agent":
        return report.by_agent;
      case "workspace":
        return report.by_workspace;
    }
  }, [report, tab]);

  const workspaceOptions = useMemo(
    () =>
      Object.entries(report?.workspaces ?? {}).sort((a, b) =>
        a[1].localeCompare(b[1]),
      ),
    [report],
  );

  const memberOptions = useMemo(
    () =>
      Object.entries(report?.members ?? {}).sort((a, b) =>
        a[1].localeCompare(b[1]),
      ),
    [report],
  );

  const ranges: { value: UsageRange; label: string }[] = [
    { value: "today", label: t("今天", "Today") },
    { value: "7d", label: t("近 7 天", "7d") },
    { value: "30d", label: t("近 30 天", "30d") },
    { value: "all", label: t("全部", "All") },
  ];

  return (
    <section
      className={cx("usage-page")}
      aria-label={t("Tokens 用量统计", "Token usage dashboard")}
    >
      <div className={cx("usage-head")}>
        <p className={cx("usage-subtitle")}>
          {t(
            "统计各项目、成员与 CLI 的真实 Token 消耗（含缓存命中与失败尝试）；费用优先展示 CLI 原生回报金额，未回报时按模型定价表估算。",
            "Tracks real token usage across projects, members and CLIs (including cache hits and failed attempts); USD cost prioritizes native CLI reports and falls back to model pricing-table estimates.",
          )}
        </p>
        <div className={cx("usage-controls")}>
          <UsageRangeGroup
            range={range}
            ranges={ranges}
            onChange={setRange}
          />
          <button
            type="button"
            className={cx("usage-refresh")}
            aria-label={t("刷新", "Refresh")}
            title={t("刷新", "Refresh")}
            onClick={() => void load()}
            disabled={loading}
          >
            <Icon name="refresh" size={16} />
          </button>
        </div>
      </div>

      <div className={cx("usage-filters")}>
        <Select
          containerClassName={cx("usage-filter-slot")}
          className={cx("usage-select")}
          aria-label={t("按项目筛选", "Filter by project")}
          value={workspaceID}
          onChange={setWorkspaceID}
        >
          <option value="">{t("全部项目", "All projects")}</option>
          {workspaceOptions.map(([id, name]) => (
            <option key={id} value={id}>
              {name}
            </option>
          ))}
        </Select>
        <Select
          containerClassName={cx("usage-filter-slot")}
          className={cx("usage-select")}
          aria-label={t("按 CLI 筛选", "Filter by CLI")}
          value={executor}
          onChange={setExecutor}
        >
          <option value="">{t("全部 CLI", "All CLIs")}</option>
          {(report?.executors ?? []).map((execName) => (
            <option key={execName} value={execName}>
              {executorLabel(execName)}
            </option>
          ))}
        </Select>
        <Select
          containerClassName={cx("usage-filter-slot")}
          className={cx("usage-select")}
          aria-label={t("按成员筛选", "Filter by member")}
          value={agentID}
          onChange={setAgentID}
        >
          <option value="">{t("全部成员", "All members")}</option>
          {memberOptions.map(([id, name]) => (
            <option key={id} value={id}>
              {name}
            </option>
          ))}
        </Select>
        {hasFilter && (
          <button
            type="button"
            className={cx("ghost small")}
            onClick={() => {
              setWorkspaceID("");
              setExecutor("");
              setAgentID("");
            }}
          >
            {t("重置筛选", "Reset filters")}
          </button>
        )}
      </div>

      {error && (
        <div className={cx("usage-error")} role="alert">
          <span>{error}</span>
          <button
            type="button"
            className={cx("ghost small")}
            onClick={() => void load()}
          >
            {t("重试", "Retry")}
          </button>
        </div>
      )}

      {loading && !report ? (
        <div className={cx("usage-card")}>
          <div className={cx("usage-empty")}>
            {t("正在加载 Token 用量数据…", "Loading token usage…")}
          </div>
        </div>
      ) : report && totals ? (
        <>
          <QuotaWaits rows={report.resource_quotas} />
          <div className={cx("usage-kpi-grid")}>
            <div className={cx("usage-kpi")}>
              <span className={cx("usage-kpi-label")}>
                <Icon name="zap" size={14} />
                {t("总 Tokens", "Total tokens")}
              </span>
              <strong
                className={cx("usage-kpi-value")}
                title={formatExactTokens(totals.total_tokens)}
              >
                {formatTokens(totals.total_tokens)}
              </strong>
              <div className={cx("usage-kpi-meta")}>
                <span>
                  {t("新输入", "Input")} {formatTokens(totals.input_tokens)}
                </span>
                <span>
                  {t("输出", "Output")} {formatTokens(totals.output_tokens)}
                </span>
              </div>
            </div>

            <div className={cx("usage-kpi")}>
              <span className={cx("usage-kpi-label")}>
                <Icon name="database" size={14} />
                {t("缓存读取命中", "Cache read hits")}
              </span>
              <strong
                className={cx("usage-kpi-value")}
                title={formatExactTokens(totals.cache_read_tokens)}
              >
                {totalInput > 0
                  ? formatPercent(totals.cache_read_tokens, totalInput)
                  : "—"}
              </strong>
              <div className={cx("usage-kpi-meta")}>
                <span>
                  {t("读取", "Read")} {formatTokens(totals.cache_read_tokens)}
                </span>
                {totals.cache_creation_tokens > 0 && (
                  <span>
                    {t("写入", "Write")}{" "}
                    {formatTokens(totals.cache_creation_tokens)}
                  </span>
                )}
              </div>
            </div>

            <div className={cx("usage-kpi")}>
              <span className={cx("usage-kpi-label")}>
                <Icon name="checkCircle" size={14} />
                {t("执行尝试与完整度", "Attempts & coverage")}
              </span>
              <strong className={cx("usage-kpi-value")}>
                {totals.attempts_total.toLocaleString()}
              </strong>
              <div className={cx("usage-kpi-meta")}>
                <span>
                  {t("已上报", "Reported")} {totals.attempts_known}/
                  {totals.attempts_total}
                </span>
                {totals.attempts_failed > 0 && (
                  <span className={cx("usage-kpi-failed")}>
                    {t("失败/停止", "Failed/stopped")} {totals.attempts_failed}
                  </span>
                )}
                {totals.attempts_unknown > 0 && (
                  <span className={cx("usage-warn-pill")}>
                    {totals.attempts_unknown} {t("次未上报", "unreported")}
                  </span>
                )}
              </div>
            </div>

            <div className={cx("usage-kpi")}>
              <span className={cx("usage-kpi-label")}>
                <Icon name="coin" size={14} />
                {t("费用", "Cost")}
              </span>
              <strong className={cx("usage-kpi-value")}>
                {totals.attempts_with_cost > 0
                  ? formatUSD(totals.reported_cost_usd)
                  : (totals.attempts_estimated ?? 0) > 0
                    ? `~${formatUSD(totals.estimated_cost_usd ?? 0)}`
                    : "—"}
              </strong>
              <div className={cx("usage-kpi-meta")}>
                {totals.attempts_with_cost > 0 && (
                  <span>
                    {t("实报", "Reported")} {totals.attempts_with_cost}/
                    {totals.attempts_total}
                  </span>
                )}
                {(totals.attempts_estimated ?? 0) > 0 && (
                  <span>
                    ~{formatUSD(totals.estimated_cost_usd ?? 0)}{" "}
                    {t("定价估算", "est.")}
                  </span>
                )}
                {totals.attempts_with_cost === 0 &&
                  (totals.attempts_estimated ?? 0) === 0 && (
                    <span>
                      {t("模型未在定价表中", "Model not in pricing table")}
                    </span>
                  )}
              </div>
            </div>
          </div>

          {totals.attempts_total === 0 ? (
            <div className={cx("usage-card")}>
              <div className={cx("usage-empty")}>
                <strong>
                  {hasFilter
                    ? t(
                        "当前筛选条件下暂无执行记录",
                        "No attempts match the current filters",
                      )
                    : t(
                        "当前时间范围暂无 Token 消耗记录",
                        "No token usage yet in this range",
                      )}
                </strong>
                <span>
                  {hasFilter
                    ? t(
                        "可以切换时间范围或重置筛选条件查看其他记录。",
                        "Try switching the time range or resetting filters.",
                      )
                    : t(
                        "在任意项目中发起协作会话或任务后，真实 Token 消耗与缓存命中会自动记录在这里。",
                        "Real token counts and prompt cache hits will appear here automatically once you run conversations or tasks.",
                      )}
                </span>
              </div>
            </div>
          ) : (
            <>
              <div className={cx("usage-two-col", "usage-main-grid")}>
                <div className={cx("usage-card")}>
                  <div className={cx("usage-card-head")}>
                    <h2 className={cx("usage-card-title")}>
                      {report.granularity === "hour"
                        ? t("今日分时消耗趋势", "Today hourly trend")
                        : t("每日消耗趋势", "Daily token trend")}
                    </h2>
                    <div className={cx("usage-legend")}>
                      <span className={cx("usage-legend-item")}>
                        <i className={cx("usage-swatch usage-swatch-total")} />
                        {t("总计（输入+输出）", "Total (in + out)")}
                      </span>
                      <span className={cx("usage-legend-item")}>
                        <i
                          className={cx(
                            "usage-swatch usage-swatch-cache-line",
                          )}
                        />
                        {t("缓存读取", "Cache read")}
                      </span>
                    </div>
                  </div>
                  <UsageChart
                    key={report.granularity}
                    series={report.series}
                    granularity={report.granularity}
                  />
                </div>

                <div className={cx("usage-card")}>
                  <div className={cx("usage-card-head")}>
                    <h2 className={cx("usage-card-title")}>
                      {t("维度分布", "Breakdown")}
                    </h2>
                    <SlidingTabs<BreakdownTab>
                      compact
                      ariaLabel={t("分布维度", "Breakdown dimension")}
                      value={tab}
                      onChange={setTab}
                      items={[
                        { id: "agent", label: t("按成员", "Member") },
                        { id: "model", label: t("按模型", "Model") },
                        { id: "executor", label: t("按 CLI", "CLI") },
                        { id: "workspace", label: t("按项目", "Project") },
                      ]}
                    />
                  </div>
                  <div className={cx("usage-breakdown-list")}>
                    {breakdownRows.map((row) => {
                      const share =
                        totals.total_tokens > 0
                          ? (row.total_tokens / totals.total_tokens) * 100
                          : 0;
                      const rowTotal = Math.max(1, row.total_tokens);
                      const wIn = (row.input_tokens / rowTotal) * share;
                      const wCR = (row.cache_read_tokens / rowTotal) * share;
                      const wCW =
                        (row.cache_creation_tokens / rowTotal) * share;
                      const wOut = (row.output_tokens / rowTotal) * share;
                      const displayLabel =
                        tab === "executor"
                          ? executorLabel(row.label)
                          : row.label;
                      return (
                        <div
                          key={row.key}
                          className={cx("usage-breakdown-row")}
                        >
                          <span className={cx("usage-breakdown-name")}>
                            {tab === "agent" && (
                              <Avatar
                                name={displayLabel}
                                avatar={avatars.get(row.key)}
                                small
                              />
                            )}
                            <span
                              className={cx("usage-breakdown-label")}
                              title={displayLabel}
                            >
                              {displayLabel}
                            </span>
                            {row.secondary && (
                              <span className={cx("usage-badge")}>
                                {executorLabel(row.secondary)}
                              </span>
                            )}
                          </span>
                          <span className={cx("usage-breakdown-val")}>
                            {formatTokens(row.total_tokens)}
                            <span className={cx("usage-pct")}>
                              {formatPercent(
                                row.total_tokens,
                                totals.total_tokens,
                              )}
                            </span>
                          </span>
                          <div
                            className={cx("usage-bar-track")}
                            aria-hidden="true"
                          >
                            {wIn > 0 && (
                              <span
                                className={cx(
                                  "usage-bar-seg usage-bar-fill usage-swatch-input",
                                )}
                                style={{ width: `${wIn}%` }}
                              />
                            )}
                            {wCR > 0 && (
                              <span
                                className={cx(
                                  "usage-bar-seg usage-bar-fill usage-swatch-cache-read",
                                )}
                                style={{ width: `${wCR}%` }}
                              />
                            )}
                            {wCW > 0 && (
                              <span
                                className={cx(
                                  "usage-bar-seg usage-bar-fill usage-swatch-cache-write",
                                )}
                                style={{ width: `${wCW}%` }}
                              />
                            )}
                            {wOut > 0 && (
                              <span
                                className={cx(
                                  "usage-bar-seg usage-bar-fill usage-swatch-output",
                                )}
                                style={{ width: `${wOut}%` }}
                              />
                            )}
                          </div>
                          <div className={cx("usage-breakdown-meta")}>
                            <span>
                              {t("输入", "In")} {formatTokens(row.input_tokens)}
                            </span>
                            <span>
                              {t("缓存", "Cache")}{" "}
                              {formatTokens(row.cache_read_tokens)}
                            </span>
                            <span>
                              {t("输出", "Out")}{" "}
                              {formatTokens(row.output_tokens)}
                            </span>
                            <span>
                              {row.attempts} {t("次", "runs")}
                            </span>
                            {row.attempts_with_cost > 0 && (
                              <span>{formatUSD(row.reported_cost_usd)}</span>
                            )}
                            {(row.attempts_estimated ?? 0) > 0 && (
                              <span className={cx("usage-muted")}>
                                {row.attempts_with_cost > 0 ? "+~" : "~"}
                                {formatUSD(row.estimated_cost_usd ?? 0)}
                              </span>
                            )}
                          </div>
                        </div>
                      );
                    })}
                  </div>
                </div>
              </div>

              <div className={cx("usage-two-col", "usage-lower-grid")}>
                <div className={cx("usage-card")}>
                  <div className={cx("usage-card-head")}>
                    <h2 className={cx("usage-card-title")}>
                      {t("高消耗会话与任务", "Top conversations & tasks")}
                    </h2>
                  </div>
                  <div
                    className={cx("usage-target-list")}
                    role="group"
                    aria-label={t(
                      "高消耗会话与任务",
                      "Top conversations & tasks",
                    )}
                  >
                    {report.top_targets.map((target) => {
                      const title =
                        target.title ||
                        (target.task_id
                          ? t("未命名任务", "Untitled task")
                          : t("未命名会话", "Untitled conversation"));
                      const input = inputTokens(target);
                      const cost = [
                        target.attempts_with_cost > 0
                          ? formatUSD(target.reported_cost_usd)
                          : "",
                        target.estimated_cost_usd
                          ? `~${formatUSD(target.estimated_cost_usd)}`
                          : "",
                      ]
                        .filter(Boolean)
                        .join(" + ");
                      const key = target.task_id
                        ? `task:${target.task_id}`
                        : `thread:${target.thread_id}`;
                      return (
                        <button
                          key={key}
                          type="button"
                          className={cx("usage-target-item")}
                          title={[target.workspace_name, title, cost]
                            .filter(Boolean)
                            .join(" · ")}
                          disabled={target.deleted}
                          onClick={() => {
                            if (target.deleted) return;
                            if (target.task_id) {
                              onOpenTask(target.workspace_id, target.task_id);
                            } else {
                              onOpenThread(
                                target.workspace_id,
                                target.thread_id,
                              );
                            }
                          }}
                        >
                          <span className={cx("usage-entry-line")}>
                            <span
                              className={cx(
                                "usage-status",
                                "usage-status-neutral",
                              )}
                            >
                              {target.task_id
                                ? t("任务", "Task")
                                : t("会话", "Thread")}
                            </span>
                            <span className={cx("usage-entry-title")}>
                              {title}
                            </span>
                            <span className={cx("usage-entry-total")}>
                              {formatTokens(target.total_tokens)}
                            </span>
                          </span>
                          <span className={cx("usage-target-meta")}>
                            {t(
                              `${target.attempts} 次执行`,
                              `${target.attempts} attempts`,
                            )}
                            {input > 0 &&
                              ` · ${t("缓存", "Cache")} ${formatPercent(target.cache_read_tokens, input)}`}
                            {target.deleted && (
                              <span className={cx("usage-warn-pill")}>
                                {t("已在回收站", "In trash")}
                              </span>
                            )}
                          </span>
                          <span className={cx("sr-only")}>
                            {target.workspace_name} {cost}
                          </span>
                        </button>
                      );
                    })}
                  </div>
                </div>

                <div className={cx("usage-card", "usage-recent")}>
                  <div className={cx("usage-card-head")}>
                    <h2 className={cx("usage-card-title")}>
                      {t("最近执行明细", "Recent attempts")}
                    </h2>
                    <span className={cx("usage-muted")}>
                      {t(
                        `展示最近 ${report.recent.length} 条记录`,
                        `Showing latest ${report.recent.length} attempts`,
                      )}
                    </span>
                  </div>
                  <ul className={cx("usage-recent-list")}>
                    {report.recent.map((entry) => {
                      const pill = statusPill(entry.status);
                      const title =
                        entry.title ||
                        (entry.task_id
                          ? t("未命名任务", "Untitled task")
                          : t("未命名会话", "Untitled conversation"));
                      const unreported =
                        !entry.usage_known && entry.total_tokens === 0;
                      return (
                        <li
                          key={entry.attempt_id}
                          className={cx("usage-recent-item")}
                        >
                          <details>
                            <summary className={cx("usage-entry-line")}>
                              <span className={cx("usage-status", pill.cls)}>
                                {pill.label}
                              </span>
                              <span className={cx("usage-entry-title")}>
                                {entry.agent_name || "—"} ·{" "}
                                {entry.model ||
                                  executorLabel(entry.executor ?? "")}
                              </span>
                              <span className={cx("usage-entry-total")}>
                                {unreported
                                  ? t("未上报用量", "Unreported")
                                  : formatTokens(entry.total_tokens)}
                                {entry.cost_known ? (
                                  <>
                                    {" "}
                                    ·{" "}
                                    <span>
                                      {formatUSD(entry.reported_cost_usd ?? 0)}
                                    </span>
                                  </>
                                ) : entry.estimated_cost_usd ? (
                                  <>
                                    {" "}
                                    ·{" "}
                                    <span
                                      title={t(
                                        "定价表估算，非 CLI 实报",
                                        "Estimated from pricing table, not natively reported",
                                      )}
                                    >
                                      ~{formatUSD(entry.estimated_cost_usd)}
                                    </span>
                                  </>
                                ) : null}
                              </span>
                            </summary>
                            <div className={cx("usage-recent-target")}>
                              {entry.deleted ? (
                                <span>
                                  {entry.workspace_name} · {title} (
                                  {t("回收站", "Trash")})
                                </span>
                              ) : (
                                <button
                                  type="button"
                                  className={cx("usage-link-btn")}
                                  onClick={() =>
                                    entry.task_id
                                      ? onOpenTask(
                                          entry.workspace_id,
                                          entry.task_id,
                                        )
                                      : onOpenThread(
                                          entry.workspace_id,
                                          entry.thread_id,
                                        )
                                  }
                                >
                                  {entry.workspace_name} · {title}
                                </button>
                              )}
                              <time dateTime={entry.started_at}>
                                {formatAttemptTime(entry.started_at)}
                              </time>
                            </div>
                            <div className={cx("usage-breakdown-meta")}>
                              <span>{executorLabel(entry.executor ?? "")}</span>
                              {!unreported && (
                                <>
                                  <span>
                                    {t("新输入", "Input")}{" "}
                                    {formatExactTokens(entry.input_tokens)}
                                  </span>
                                  <span>
                                    {t("缓存读", "Cache read")}{" "}
                                    {formatExactTokens(entry.cache_read_tokens)}
                                  </span>
                                  <span>
                                    {t("输出", "Output")}{" "}
                                    {formatExactTokens(entry.output_tokens)}
                                  </span>
                                </>
                              )}
                            </div>
                          </details>
                        </li>
                      );
                    })}
                  </ul>
                </div>
              </div>
            </>
          )}
        </>
      ) : null}
    </section>
  );
}
