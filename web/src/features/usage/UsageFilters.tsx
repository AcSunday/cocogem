import { useMemo } from "react";
import type { UsageReport } from "../../api/client";
import { Icon } from "../../components/ui/Icon";
import { Select } from "../../components/ui/Select";
import { t, useLanguage } from "../../lib/i18n";
import { scoped } from "../../styles/classes";
import usage from "../../styles/usage.module.css";
import { executorLabel } from "./usageFormat";

const cx = scoped(usage);
export const emptyUsageFilters = { workspaceID: "", agentID: "", executor: "" };

function byName(catalog: Record<string, string> | null | undefined) {
  return Object.entries(catalog ?? {}).sort((a, b) => a[1].localeCompare(b[1]));
}

export function UsageFilters({
  report,
  value,
  onChange,
  onRefresh,
  onReset,
  loading,
}: {
  report: UsageReport | null;
  value: typeof emptyUsageFilters;
  onChange: (value: typeof emptyUsageFilters) => void;
  onRefresh: () => void;
  onReset?: () => void;
  loading: boolean;
}) {
  useLanguage();
  const workspaceOptions = useMemo(
    () => byName(report?.workspaces),
    [report?.workspaces],
  );
  const memberOptions = useMemo(
    () => byName(report?.members),
    [report?.members],
  );
  return (
    <div
      className={cx("usage-options")}
      role="group"
      aria-label={t("筛选与统计口径", "Filters and reporting")}
    >
      <div className={cx("usage-filters")}>
        <Select
          className={cx("usage-select")}
          aria-label={t("按项目筛选", "Filter by project")}
          value={value.workspaceID}
          onChange={(workspaceID) => onChange({ ...value, workspaceID })}
        >
          <option value="">{t("全部项目", "All projects")}</option>
          {workspaceOptions.map(([id, name]) => (
            <option key={id} value={id}>
              {name}
            </option>
          ))}
        </Select>
        <Select
          className={cx("usage-select")}
          aria-label={t("按成员筛选", "Filter by member")}
          value={value.agentID}
          onChange={(agentID) => onChange({ ...value, agentID })}
        >
          <option value="">{t("全部成员", "All members")}</option>
          {memberOptions.map(([id, name]) => (
            <option key={id} value={id}>
              {name}
            </option>
          ))}
        </Select>
        <Select
          className={cx("usage-select")}
          aria-label={t("按 CLI 筛选", "Filter by CLI")}
          value={value.executor}
          onChange={(executor) => onChange({ ...value, executor })}
        >
          <option value="">{t("全部 CLI", "All CLIs")}</option>
          {(report?.executors ?? []).map((execName) => (
            <option key={execName} value={execName}>
              {executorLabel(execName)}
            </option>
          ))}
        </Select>
        <div className={cx("usage-actions")}>
          <button
            type="button"
            className={cx("usage-refresh")}
            aria-label={t("刷新", "Refresh")}
            title={t("刷新", "Refresh")}
            onClick={onRefresh}
            disabled={loading}
          >
            <Icon name="refresh" size={16} />
          </button>
          <button
            type="button"
            className={cx("usage-reset")}
            aria-label={t("重置筛选", "Reset filters")}
            title={t("重置筛选", "Reset filters")}
            disabled={!onReset}
            onClick={onReset}
          >
            {t("重置", "Reset")}
          </button>
        </div>
      </div>
      <p className={cx("usage-subtitle")}>
        <Icon name="info" size={14} />
        <span>
          {t(
            "用量含缓存命中和失败尝试。费用优先采用 CLI 实报，缺失时按模型定价表估算。",
            "Usage includes cache hits and failed attempts. Costs use CLI reports when available, otherwise pricing-table estimates.",
          )}
        </span>
      </p>
    </div>
  );
}
