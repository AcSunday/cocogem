import { formatToolDuration } from "../../lib/duration";
import type { UsageReport } from "../../api/client";
import { t, useLanguage } from "../../lib/i18n";
import styles from "../../styles/outcomes.module.css";
import { formatTokens, formatUSD } from "./usageFormat";

type Outcomes = NonNullable<UsageReport["task_outcomes"]>;

function rate(n: number, base: number) {
  if (!base) return "—";
  const percent = Math.round((n * 1000) / base) / 10;
  const label =
    n && !percent ? "<0.1" : n < base && percent === 100 ? ">99.9" : percent;
  return `${label}% · ${n}/${base}`;
}

export function GoalOutcomes({ data: g }: { data: Outcomes }) {
  useLanguage();
  if (!g.started) return null;
  const rows = [
    [t("人工介入", "Human intervention"), rate(g.intervened, g.started)],
    [t("自主完成", "Autonomous delivery"), rate(g.autonomous, g.started)],
    [t("返工", "Rework"), rate(g.reworked, g.started)],
    [
      t("自动验收通过", "Auto-acceptance"),
      rate(g.auto_accepted, g.auto_acceptance_scheduled),
    ],
    [t("自动合并完成", "Auto-merge"), rate(g.auto_merged, g.auto_merge_goals)],
    [t("复查发现遗漏", "Misses in user checks"), rate(g.missed, g.checked)],
    [
      t("启动到交付中位数", "Median start to delivery"),
      g.duration_samples
        ? `${formatToolDuration(g.median_duration_ms)} · ${g.duration_samples}/${g.delivered}`
        : "—",
    ],
    [
      t("决策互动总时长", "Active decision time"),
      g.decision_samples
        ? `${formatToolDuration(g.decision_active_ms)} · ${g.decision_samples}/${g.decisions}`
        : "—",
    ],
    [t("模型执行尝试", "Model attempts"), g.attempts_total],
    [
      t("已记录 Tokens", "Recorded tokens"),
      g.attempts_known
        ? `${formatTokens(g.total_tokens)} · ${g.attempts_known}/${g.attempts_total}`
        : "—",
    ],
    [
      t("已报告费用", "Reported cost"),
      g.attempts_with_cost
        ? `${formatUSD(g.reported_cost_usd)} · ${g.attempts_with_cost}/${g.attempts_total}`
        : "—",
    ],
    [
      t("另计估算费用", "Separate estimate"),
      g.attempts_estimated
        ? `${formatUSD(g.estimated_cost_usd)} · ${g.attempts_estimated}/${g.attempts_total}`
        : "—",
    ],
  ] as const;
  return (
    <details className={styles.outcomes}>
      <summary>
        {t(
          `任务成效 · 启动 ${g.started} 项，已交付 ${g.delivered} 项`,
          `Task outcomes · ${g.started} started, ${g.delivered} delivered`,
        )}
      </summary>
      <dl>
        {rows.map(([label, value]) => (
          <div key={label}>
            <dt>{label}</dt>
            <dd>{value}</dd>
          </div>
        ))}
      </dl>
      <details className={styles.method}>
        <summary>{t("这些数据怎么算？", "How we count")}</summary>
        <p>
          {t(
            "按本期启动的主任务统计，含进行中和取消的任务。子任务并入主任务。答疑、授权、人工验收或接手均属介入。返工按复核要求修改或验收失败计。",
            "Started goals include active and canceled work. Child work rolls up to the goal. Answers, approvals, manual reviews and takeovers count as interventions. Change requests and failed reviews count as rework.",
          )}
        </p>
        <p>
          {t(
            "自动验收和合并各按进入该环节的主任务计算。合并须全部成功，手动重试不计成功。遗漏仅统计用户复查过的交付。",
            "Each automated stage counts goals that entered it. All merges must succeed without a manual retry. Only user-checked deliveries count toward misses.",
          )}
        </p>
        <p>
          {t(
            "决策计时仅含答疑、授权和验收时的页面互动，不含后台和 30 秒以上的空闲。一次执行可能多次调用模型，费用和耗时旁标有样本覆盖率。— 表示暂无样本。",
            "Time covers interactions on answers, approvals and reviews. Background time and gaps of 30 seconds or more are excluded. One attempt can include multiple model calls. Durations, costs and tokens show sample coverage. — means no samples.",
          )}
        </p>
      </details>
    </details>
  );
}
