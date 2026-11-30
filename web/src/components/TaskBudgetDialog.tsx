import { useEffect, useState } from "react";
import { api, type BudgetAccount } from "../api/client";
import {
  BUDGET_POLICY_VERSION,
  budgetFieldConfigs,
  isBudgetPolicyValid,
  normalizeBudgetPolicy,
  type BudgetFieldKey,
  type BudgetPolicyFormValue,
} from "../app/useGlobalSettings";
import { t, useLanguage } from "../lib/i18n";
import { errorText } from "../lib/presentation";
import { scoped } from "../styles/classes";
import base from "../styles/base.module.css";
import controls from "../styles/controls.module.css";
import panels from "../styles/panels.module.css";
import settingsStyles from "../styles/settings.module.css";
import { Modal } from "./Modal";
import { BudgetPolicyFields } from "./PermissionSettings";

const cx = scoped(base, controls, panels, settingsStyles);

const formatCap = (limit: number) =>
  limit === 0 ? t("不限制", "Unlimited") : String(limit);

function highlightFromReason(
  waitingReason?: string,
  highlight?: BudgetFieldKey,
): BudgetFieldKey | undefined {
  if (highlight) return highlight;
  if (waitingReason === "budget") return "auto_continuations";
  if (waitingReason === "fix_limit") return "fix_rounds";
  if (waitingReason === "no_progress") return "no_progress_failures";
  return undefined;
}

/**
 * On-demand modal for inspecting and adjusting one root task's live budget
 * ledger (shared across subtasks and taking immediate effect on active Runs).
 */
export function TaskBudgetDialog({
  taskID,
  initialBudget,
  waitingReason,
  highlight,
  close,
  onSaved,
}: {
  taskID: string;
  initialBudget?: BudgetAccount;
  waitingReason?: string;
  highlight?: BudgetFieldKey;
  close: () => void;
  onSaved?: (account: BudgetAccount) => void | Promise<void>;
}) {
  useLanguage();
  const [account, setAccount] = useState<BudgetAccount | undefined>(
    initialBudget,
  );
  const [loading, setLoading] = useState(!initialBudget);
  const [value, setValue] = useState<BudgetPolicyFormValue>(() =>
    normalizeBudgetPolicy(initialBudget?.policy),
  );
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    if (initialBudget) {
      setAccount(initialBudget);
      setValue(normalizeBudgetPolicy(initialBudget.policy));
      setLoading(false);
      return;
    }
    let canceled = false;
    setLoading(true);
    setError("");
    void api<BudgetAccount>(`/api/v1/tasks/${encodeURIComponent(taskID)}/budget`)
      .then((loaded) => {
        if (canceled) return;
        setAccount(loaded);
        setValue(normalizeBudgetPolicy(loaded.policy));
      })
      .catch((failure) => {
        if (!canceled) setError(errorText(failure));
      })
      .finally(() => {
        if (!canceled) setLoading(false);
      });
    return () => {
      canceled = true;
    };
  }, [taskID, initialBudget]);

  const highlightKey = highlightFromReason(waitingReason, highlight);
  const invalid = !isBudgetPolicyValid(value);

  const bump = (key: BudgetFieldKey, delta: number) => {
    const cfg = budgetFieldConfigs[key];
    setValue((prev) => {
      if (prev[key] === 0 && cfg.allowUnlimited) return prev;
      return {
        ...prev,
        policy_version: BUDGET_POLICY_VERSION,
        [key]: Math.min(cfg.max, Math.max(cfg.min, prev[key] + delta)),
      };
    });
  };

  const maxIssueFixRounds = Object.values(
    account?.fix_rounds_by_issue ?? {},
  ).reduce((acc, n) => Math.max(acc, n), 0);
  const maxBranchNoProgress = Object.values(
    account?.no_progress_by_branch ?? {},
  ).reduce((acc, n) => Math.max(acc, n), 0);

  return (
    <Modal title={t("调整任务预算", "Adjust Task Budget")} close={close} wide>
      {loading && !account ? (
        <p className={cx("muted")} role="status">
          {t("正在读取当前任务预算…", "Loading task budget…")}
        </p>
      ) : (
        <form
          className={cx("settings-form")}
          onSubmit={(event) => {
            event.preventDefault();
            if (saving || invalid || !account) return;
            setSaving(true);
            setError("");
            void api<BudgetAccount>(
              `/api/v1/tasks/${encodeURIComponent(taskID)}/budget`,
              "PATCH",
              {
                policy: {
                  ...value,
                  policy_version: BUDGET_POLICY_VERSION,
                },
              },
              { "If-Match": String(account.revision) },
            )
              .then(async (updated) => {
                setAccount(updated);
                await onSaved?.(updated);
                close();
              })
              .catch((failure) => setError(errorText(failure)))
              .finally(() => setSaving(false));
          }}
        >
          <p className={cx("muted")}>
            {t(
              "保存后对本任务及子任务实时生效，因预算暂停的任务会自动恢复。",
              "Takes effect immediately for this task and its subtasks; paused tasks resume automatically.",
            )}
          </p>
          {account && (
            <div className={cx("budget-usage-grid")}>
              <span className={cx("budget-usage-chip")}>
                {t(
                  `续办已用 ${account.used_continuations}/${formatCap(account.policy.auto_continuations)}`,
                  `Continuations ${account.used_continuations}/${formatCap(account.policy.auto_continuations)}`,
                )}
              </span>
              <span className={cx("budget-usage-chip")}>
                {t(
                  `活跃分支 ${account.active_branches}/${account.policy.parallel_branches}（写代码 ${account.active_writers}/${account.policy.writer_branches}）`,
                  `Active branches ${account.active_branches}/${account.policy.parallel_branches} (writers ${account.active_writers}/${account.policy.writer_branches})`,
                )}
              </span>
              {maxIssueFixRounds > 0 && (
                <span className={cx("budget-usage-chip")}>
                  {t(
                    `单问题已修复 ${maxIssueFixRounds}/${formatCap(account.policy.fix_rounds)} 轮`,
                    `Max fix rounds ${maxIssueFixRounds}/${formatCap(account.policy.fix_rounds)}`,
                  )}
                </span>
              )}
              {maxBranchNoProgress > 0 && (
                <span className={cx("budget-usage-chip")}>
                  {t(
                    `连续无进展 ${maxBranchNoProgress}/${formatCap(account.policy.no_progress_failures)} 次`,
                    `No-progress streak ${maxBranchNoProgress}/${formatCap(account.policy.no_progress_failures)}`,
                  )}
                </span>
              )}
            </div>
          )}
          <div
            className={cx("budget-quick-actions")}
            aria-label={t("快捷加额", "Quick increments")}
          >
            <span className={cx("budget-quick-label")}>
              {t("快捷加额：", "Quick add:")}
            </span>
            <button
              type="button"
              className={cx("budget-quick-btn")}
              onClick={() => bump("auto_continuations", 20)}
            >
              {t("+20 续办", "+20 continuations")}
            </button>
            <button
              type="button"
              className={cx("budget-quick-btn")}
              onClick={() => bump("rework_rounds", 3)}
            >
              {t("+3 返工", "+3 rework")}
            </button>
            <button
              type="button"
              className={cx("budget-quick-btn")}
              onClick={() => bump("max_handoffs", 20)}
            >
              {t("+20 交接", "+20 handoffs")}
            </button>
            {highlightKey && budgetFieldConfigs[highlightKey].allowUnlimited && (
              <button
                type="button"
                className={cx("budget-quick-btn")}
                onClick={() =>
                  setValue((prev) => ({
                    ...prev,
                    policy_version: BUDGET_POLICY_VERSION,
                    [highlightKey]: 0,
                  }))
                }
              >
                {t("当前阻塞项设为不限制", "Set blocking limit to unlimited")}
              </button>
            )}
          </div>
          <div className={cx("budget-modal-scroll")}>
            <BudgetPolicyFields
              value={value}
              onChange={setValue}
              idPrefix="task-budget"
              highlightKey={highlightKey}
            />
          </div>
          {invalid && (
            <p className={cx("error")} role="alert">
              {t(
                "请填写合法范围内的整数；同时修改代码的分支数不能超过同时推进的分支总数。",
                "Enter valid integers within allowed ranges; concurrent code-writing branches cannot exceed parallel branches.",
              )}
            </p>
          )}
          {error && (
            <p className={cx("error")} role="alert">
              {error}
            </p>
          )}
          <div className={cx("form-actions")}>
            <button type="button" onClick={close}>
              {t("取消", "Cancel")}
            </button>
            <button
              className={cx("primary")}
              disabled={saving || invalid || !account}
            >
              {saving
                ? t("保存中…", "Saving…")
                : t("保存任务预算", "Save task budget")}
            </button>
          </div>
        </form>
      )}
    </Modal>
  );
}
