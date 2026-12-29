import {
  executorLabel,
  formatTokens,
  formatExactTokens,
  formatUSD,
  formatPercent,
  inputTokens,
} from "./usageFormat";
import { RecentAttempts } from "./RecentAttempts";
import { UsageChart } from "./UsageChart";
import { GoalOutcomes } from "./GoalOutcomes";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  usageReport,
  type Agent,
  type UsageBreakdown,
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
import { emptyUsageFilters, UsageFilters } from "./UsageFilters";
import { SlidingTabs } from "../shell/MotionPrimitives";

const cx = scoped(base, controls, usageStyles);

type BreakdownTab = "model" | "executor" | "agent" | "workspace";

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
  const [filters, setFilters] = useState(emptyUsageFilters);
  const [tab, setTab] = useState<BreakdownTab>("model");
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
      const data = await usageReport({ range, ...filters });
      if (requestID === requestSeq.current) setReport(data);
    } catch (err) {
      if (requestID === requestSeq.current) setError(errorText(err));
    } finally {
      if (requestID === requestSeq.current) setLoading(false);
    }
  }, [range, filters]);

  useEffect(() => {
    void load();
    return () => {
      requestSeq.current += 1;
    };
  }, [load]);

  const hasFilter = Object.values(filters).some(Boolean);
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
      <div className={cx("usage-controls")}>
        <div className={cx("usage-head")}>
          <SlidingTabs<UsageRange>
            compact
            ariaLabel={t("时间范围", "Time range")}
            items={ranges.map(({ value, label }) => ({ id: value, label }))}
            value={range}
            onChange={setRange}
          />
          <SlidingTabs<BreakdownTab>
            compact
            ariaLabel={t("统计维度", "Breakdown dimension")}
            value={tab}
            onChange={setTab}
            items={[
              { id: "model", label: t("按模型", "Model") },
              { id: "executor", label: t("按 CLI", "CLI") },
              { id: "agent", label: t("按成员", "Member") },
              { id: "workspace", label: t("按工作空间", "Workspace") },
            ]}
          />
        </div>
        <UsageFilters
          report={report}
          value={filters}
          onChange={setFilters}
          onRefresh={load}
          loading={loading}
          onReset={hasFilter ? () => setFilters(emptyUsageFilters) : undefined}
        />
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
          {!error &&
            !loading &&
            report.range === range &&
            report.task_outcomes && (
              <GoalOutcomes data={report.task_outcomes} />
            )}
          <div className={cx("usage-kpi-grid")}>
            <div className={cx("usage-kpi")}>
              <span className={cx("usage-kpi-label")}>
                {t("输入 Tokens", "Input tokens")}
              </span>
              <strong
                className={cx("usage-kpi-value")}
                title={formatExactTokens(totalInput)}
              >
                {formatTokens(totalInput)}
              </strong>
              <div
                className={cx("usage-kpi-meta")}
                title={formatExactTokens(totals.total_tokens)}
              >
                {t("总计", "Total")} {formatTokens(totals.total_tokens)} Tokens
              </div>
            </div>
            <div className={cx("usage-kpi")}>
              <span className={cx("usage-kpi-label")}>
                {t("输出 Tokens", "Output tokens")}
              </span>
              <strong
                className={cx("usage-kpi-value")}
                title={formatExactTokens(totals.output_tokens)}
              >
                {formatTokens(totals.output_tokens)}
              </strong>
              <div className={cx("usage-kpi-meta")}>
                {t("输出占比", "Share")}{" "}
                {formatPercent(totals.output_tokens, totals.total_tokens)}
              </div>
            </div>
            <div className={cx("usage-kpi")}>
              <span className={cx("usage-kpi-label")}>
                {t("缓存命中率", "Cache read hits")}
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
                {totals.attempts_with_cost
                  ? t("上报成本", "Reported cost")
                  : t("估算成本", "Estimated cost")}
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
                          className={cx("usage-swatch usage-swatch-cache-line")}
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
                      {t("消耗分布明细", "Breakdown")}
                    </h2>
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
                  <div className={cx("usage-coverage")}>
                    <span className={cx("usage-kpi-label")}>
                      <Icon name="checkCircle" size={14} />
                      {t("执行尝试与完整度", "Attempts & coverage")}
                    </span>
                    <strong>{totals.attempts_total.toLocaleString()}</strong>
                    <div className={cx("usage-kpi-meta")}>
                      <span>
                        {t("已上报", "Reported")} {totals.attempts_known}/
                        {totals.attempts_total}
                      </span>
                      {totals.attempts_failed > 0 && (
                        <span className={cx("usage-kpi-failed")}>
                          {t("失败/停止", "Failed/stopped")}{" "}
                          {totals.attempts_failed}
                        </span>
                      )}
                      {totals.attempts_unknown > 0 && (
                        <span className={cx("usage-warn-pill")}>
                          {totals.attempts_unknown}{" "}
                          {t("次未上报", "unreported")}
                        </span>
                      )}
                    </div>
                  </div>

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

                <RecentAttempts
                  key={[
                    range,
                    filters.workspaceID,
                    filters.executor,
                    filters.agentID,
                  ].join(":")}
                  entries={report.recent}
                  onOpenTask={onOpenTask}
                  onOpenThread={onOpenThread}
                />
              </div>
            </>
          )}
        </>
      ) : null}
    </section>
  );
}
