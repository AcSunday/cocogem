import { useState } from "react";
import type { UsageReport } from "../../api/client";
import { Icon } from "../../components/ui/Icon";
import { t, useLanguage } from "../../lib/i18n";
import { scoped } from "../../styles/classes";
import usageStyles from "../../styles/usage.module.css";
import {
  executorLabel,
  formatTokens,
  formatExactTokens,
  formatUSD,
} from "./usageFormat";

const cx = scoped(usageStyles);
const PAGE_SIZE = 10;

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

export function RecentAttempts({
  entries,
  onOpenTask,
  onOpenThread,
}: {
  entries: UsageReport["recent"];
  onOpenThread: (workspaceID: string, threadID: string) => void;
  onOpenTask: (workspaceID: string, taskID: string) => void;
}) {
  useLanguage();
  const [limit, setLimit] = useState(PAGE_SIZE);
  const visible = entries.slice(0, limit);
  return (
    <div className={cx("usage-card")}>
      <div className={cx("usage-card-head")}>
        <h2 className={cx("usage-card-title")}>
          {t("最近执行明细", "Recent attempts")}
        </h2>
        <span className={cx("usage-recent-count")}>
          <span aria-live="polite">
            {t("最近 " + visible.length + " 条", "Latest " + visible.length)}
          </span>
          {visible.length > PAGE_SIZE && (
            <button
              type="button"
              className={cx("usage-link-btn")}
              onClick={() => setLimit(PAGE_SIZE)}
            >
              {t("收起", "Show less")}
            </button>
          )}
        </span>
      </div>
      <ul
        className={cx("usage-recent-list")}
        aria-label={t("最近执行明细", "Recent attempts")}
      >
        {visible.map((entry) => {
          const pill = statusPill(entry.status);
          const title =
            entry.title ||
            (entry.task_id
              ? t("未命名任务", "Untitled task")
              : t("未命名会话", "Untitled conversation"));
          const unreported = !entry.usage_known && entry.total_tokens === 0;
          return (
            <li key={entry.attempt_id} className={cx("usage-recent-item")}>
              <details>
                <summary className={cx("usage-entry-line")}>
                  <span className={cx("usage-status", pill.cls)}>
                    {pill.label}
                  </span>
                  <span className={cx("usage-entry-title")}>
                    {entry.agent_name || "—"} ·{" "}
                    {entry.model || executorLabel(entry.executor ?? "")}
                  </span>
                  <span className={cx("usage-entry-total")}>
                    {unreported
                      ? t("未上报用量", "Unreported")
                      : formatTokens(entry.total_tokens)}
                    {entry.cost_known ? (
                      <>
                        {" "}
                        · <span>{formatUSD(entry.reported_cost_usd ?? 0)}</span>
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
                      {entry.workspace_name} · {title} ({t("回收站", "Trash")})
                    </span>
                  ) : (
                    <button
                      type="button"
                      className={cx("usage-link-btn")}
                      onClick={() =>
                        entry.task_id
                          ? onOpenTask(entry.workspace_id, entry.task_id)
                          : onOpenThread(entry.workspace_id, entry.thread_id)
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
      {visible.length < entries.length && (
        <button
          type="button"
          className={cx("usage-more")}
          onClick={() => setLimit((count) => count + PAGE_SIZE)}
        >
          {t("展示更多", "Show more")}
          <Icon name="chevronDown" size={14} />
        </button>
      )}
    </div>
  );
}
