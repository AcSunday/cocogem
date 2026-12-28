import { useRef, useState } from "react";
import type { BudgetAccount } from "../../api/client";
import { t, useLanguage } from "../../lib/i18n";
import { errorText } from "../../lib/presentation";
import ui from "../../styles/insights.module.css";
import {
  BUDGET_POLICY_VERSION,
  budgetFieldConfigs,
  budgetFields,
  budgetSliderDefaultMax,
  normalizeBudgetPolicy,
  isBudgetPolicyValid,
  type BudgetFieldKey,
  type BudgetPolicyFormValue,
} from "./useGlobalSettings";

function labels(): Record<BudgetFieldKey, [string, string]> {
  return {
    rework_rounds: [
      t("评审返工", "Review rework"),
      t("单轮内复核打回上限", "Rework rounds allowed per run"),
    ],
    max_handoffs: [
      t("单轮交接", "Handoffs"),
      t("委派与接力次数", "Delegations and relays per run"),
    ],
    auto_continuations: [
      t("自动续办", "Auto-continuations"),
      t("长任务跨轮自动推进上限", "Automatic follow-up runs"),
    ],
    parallel_branches: [
      t("并行分支", "Parallel branches"),
      t("同时运行的分支数", "Concurrent branches"),
    ],
    writer_branches: [
      t("写分支", "Writers"),
      t("并发写入的分支数", "Concurrent writing branches"),
    ],
    fix_rounds: [
      t("修复轮次", "Fix rounds"),
      t("QA 失败后的自动修复上限", "Automatic fixes per issue"),
    ],
    no_progress_failures: [
      t("无进展失败", "No progress"),
      t("连续无进展时的暂停阈值", "Pause after repeated failures"),
    ],
  };
}

export function usedBudget(account: BudgetAccount, key: BudgetFieldKey) {
  switch (key) {
    case "auto_continuations":
      return account.used_continuations;
    case "parallel_branches":
      return account.active_branches;
    case "writer_branches":
      return account.active_writers;
    case "fix_rounds":
      return Math.max(0, ...Object.values(account.fix_rounds_by_issue ?? {}));
    case "no_progress_failures":
      return Math.max(0, ...Object.values(account.no_progress_by_branch ?? {}));
    default:
      return undefined;
  }
}

type Props = {
  policy?: Partial<BudgetPolicyFormValue>;
  account?: BudgetAccount;
  onSave: (policy: BudgetPolicyFormValue) => Promise<unknown>;
  onEdit?: () => void;
};

// Drag locally, then write a single revision on release or keyboard commit.
export function BudgetSliders({ policy, account, onSave, onEdit }: Props) {
  useLanguage();
  const [draft, setDraft] = useState<BudgetPolicyFormValue>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const pending = useRef<{
    value: BudgetPolicyFormValue;
    save: Props["onSave"];
  } | null>(null);
  const value = draft ?? normalizeBudgetPolicy(policy);
  const copy = labels();

  function change(key: BudgetFieldKey, amount: number) {
    const next = {
      ...value,
      [key]: amount,
      policy_version: BUDGET_POLICY_VERSION,
    };
    pending.current = { value: next, save: pending.current?.save ?? onSave };
    setDraft(next);
    setError("");
  }
  async function commit() {
    const request = pending.current;
    if (!request) return;
    pending.current = null;
    if (!isBudgetPolicyValid(request.value)) {
      setDraft(undefined);
      setError(
        t(
          "写分支数不能超过并行分支数。",
          "Writers cannot exceed parallel branches.",
        ),
      );
      return;
    }
    setBusy(true);
    try {
      await request.save(request.value);
    } catch (failure) {
      setError(errorText(failure));
    } finally {
      setBusy(false);
      setDraft(undefined);
    }
  }
  return (
    <section
      className={"cg-glass " + ui.panel}
      aria-label={t("协作预算", "Collaboration budget")}
    >
      <div className={ui.panelHead}>
        <h2>
          {account
            ? t("协作预算账本", "Budget ledger")
            : t("协作预算", "Collaboration budget")}
        </h2>
        {account ? (
          <button
            type="button"
            aria-label={t("调整预算", "Adjust budget")}
            onClick={onEdit}
            disabled={busy}
          >
            {t("0 = 不限制", "0 = unlimited")}
          </button>
        ) : (
          <div className={ui.budgetOptions}>
            <span>{t("用于新任务和新协作", "For new tasks and runs")}</span>
            {onEdit && (
              <button type="button" disabled={busy} onClick={onEdit}>
                {t("精确调整", "Edit limits")}
              </button>
            )}
          </div>
        )}
      </div>
      <div className={account ? ui.ledger : ui.budgetGrid}>
        {budgetFields.map(([key, , , description]) => {
          const config = budgetFieldConfigs[key];
          const [label, hint] = copy[key];
          const cap = value[key];
          const used = account ? usedBudget(account, key) : undefined;
          const min = config.allowUnlimited ? 0 : config.min;
          const max = Math.max(budgetSliderDefaultMax[key], cap);
          return (
            <div key={key} className={ui.field}>
              {account &&
                (key === "rework_rounds" || key === "auto_continuations") && (
                  <h3>
                    {key === "rework_rounds"
                      ? t("单轮协作边界", "Per run")
                      : t("长任务执行配额", "Long-running tasks")}
                  </h3>
                )}
              <label title={description}>
                <span>
                  {label}
                  <span>
                    {used !== undefined && (
                      <>
                        {used} <i>/</i>{" "}
                      </>
                    )}
                    {cap || t("不限制", "Unlimited")}
                  </span>
                </span>
                {account && <small>{hint}</small>}
                <input
                  type="range"
                  style={
                    account
                      ? {
                          background:
                            "linear-gradient(to right,var(--prism-jade) " +
                            (100 * (cap - min)) / Math.max(1, max - min) +
                            "%,var(--bg-hover) 0)",
                        }
                      : undefined
                  }
                  aria-label={(account ? "" : t("默认", "Default ")) + label}
                  min={min}
                  max={max}
                  value={cap}
                  disabled={busy}
                  onChange={(e) => change(key, e.currentTarget.valueAsNumber)}
                  onPointerUp={() => void commit()}
                  onPointerCancel={() => {
                    pending.current = null;
                    setDraft(undefined);
                  }}
                  onKeyUp={() => void commit()}
                  onBlur={() => void commit()}
                />
              </label>
            </div>
          );
        })}
      </div>
      {error && <span role="alert">{error}</span>}
    </section>
  );
}
