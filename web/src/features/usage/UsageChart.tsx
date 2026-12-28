import { useState, useEffect, useRef, useMemo } from "react";
import type { UsageBucket } from "../../api/client";
import { t } from "../../lib/i18n";
import { scoped } from "../../styles/classes";
import usageStyles from "../../styles/usage.module.css";
import {
  formatTokens,
  formatExactTokens,
  formatUSD,
  formatPercent,
  inputTokens,
} from "./usageFormat";

const cx = scoped(usageStyles);

export function UsageChart({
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
  const [available, setAvailable] = useState(680);
  useEffect(() => {
    const element = plot.current;
    if (!element) return;
    const measure = () => setAvailable(Math.max(220, element.clientWidth));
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

  // A fixed viewBox preserves the reference proportions. Narrow screens use
  // a local scale to keep short time labels and the numeric axis readable.
  const compact = available < 580;
  const width = compact ? available : 680;
  const height = 220;
  const padLeft = compact ? 56 : 24;
  const padRight = compact ? 18 : 24;
  const padTop = 20;
  const padBottom = compact ? 28 : 44;
  const plotW = Math.max(80, width - padLeft - padRight);
  const plotH = height - padTop - padBottom;
  const baseBottom = padTop + plotH;
  const count = Math.max(series.length, 1);
  const stepX = series.length > 1 ? plotW / (series.length - 1) : 0;
  const hitSlotW = series.length > 1 ? stepX : plotW;
  const labelEvery = Math.max(
    granularity === "hour" ? 3 : 1,
    Math.ceil(48 / Math.max(stepX, 1)),
  );
  const intervals = Math.min(maxTotal, 4);
  const ticks = compact
    ? Array.from({ length: intervals + 1 }, (_, i) => i / intervals)
    : [0.25, 0.5, 0.75];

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
                {compact && (
                  <text
                    className={cx("usage-axis-label")}
                    x={padLeft - 8}
                    y={y + 4}
                    textAnchor="end"
                  >
                    {formatTokens(value)}
                  </text>
                )}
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
          {linePath && <path className={cx("usage-line-total")} d={linePath} />}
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
            const hitX = Math.max(0, x - hitSlotW / 2);
            const hitW = Math.min(width, x + hitSlotW / 2) - hitX;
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
                  y={0}
                  width={hitW}
                  height={height}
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
                    y={height - 11}
                    textAnchor={
                      compact && series.length > 1 && idx === 0
                        ? "start"
                        : compact && series.length > 1 && idx === count - 1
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
