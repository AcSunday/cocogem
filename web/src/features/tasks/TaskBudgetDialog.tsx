import { useEffect, useState, type CSSProperties } from "react";
import {
  getTaskBudget,
  updateTaskBudget,
  type BudgetAccount,
} from "../../api/client";
import { budgetSliderDefaultMax } from "../permissions/PermissionSettings";
import {
  BUDGET_POLICY_VERSION,
  budgetFieldConfigs,
  budgetFields,
  defaultBudgetPolicy,
  isBudgetPolicyValid,
  normalizeBudgetPolicy,
  type BudgetFieldKey,
  type BudgetPolicyFormValue,
} from "../settings/useGlobalSettings";
import { t, useLanguage } from "../../lib/i18n";
import { errorText } from "../../lib/presentation";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import panels from "../../styles/panels.module.css";
import settingsStyles from "../../styles/settings.module.css";
import { Modal } from "../../components/ui/Modal";
import { ToggleSwitch } from "../../components/ui/ToggleSwitch";
import { AnimatedNumber } from "../shell/MotionPrimitives";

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
    void getTaskBudget(taskID)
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

  const usedFor = (key: BudgetFieldKey): number => {
    switch (key) {
      case "auto_continuations":
        return account?.used_continuations ?? 0;
      case "parallel_branches":
        return account?.active_branches ?? 0;
      case "writer_branches":
        return account?.active_writers ?? 0;
      case "fix_rounds":
        return maxIssueFixRounds;
      case "no_progress_failures":
        return maxBranchNoProgress;
      default:
        return 0;
    }
  };

  const singleRunFields = budgetFields.filter(
    ([key]) => budgetFieldConfigs[key].group === "single_run",
  );
  const longTaskFields = budgetFields.filter(
    ([key]) => budgetFieldConfigs[key].group === "long_task",
  );

  const renderSliderField = (entry: (typeof budgetFields)[number]) => {
    const [key, label, unit, description] = entry;
    const cfg = budgetFieldConfigs[key];
    const unlimited = cfg.allowUnlimited && value[key] === 0;
    const baseMax = Math.min(
      cfg.max,
      Math.max(budgetSliderDefaultMax[key], value[key]),
    );
    const sliderMax =
      key === "writer_branches"
        ? Math.min(
            cfg.max,
            Math.max(cfg.min, value.parallel_branches, value.writer_branches),
          )
        : baseMax;
    const sliderVal = unlimited
      ? cfg.min
      : Math.min(sliderMax, Math.max(cfg.min, value[key]));
    const sliderPct = unlimited
      ? 0
      : sliderMax <= cfg.min
        ? 100
        : Math.min(
            100,
            Math.max(
              0,
              ((sliderVal - cfg.min) / Math.max(1, sliderMax - cfg.min)) * 100,
            ),
          );
    const used = usedFor(key);
    const warn =
      !unlimited && value[key] > 0 && used / value[key] >= 0.8;
    const inputID = `task-budget-${key}`;

    return (
      <div
        key={key}
        className={cx(
          "budget-field",
          highlightKey === key ? "budget-field-highlight" : "",
        )}
        data-unlimited={unlimited ? "true" : undefined}
      >
        <div className={cx("budget-field-head")}>
          <label htmlFor={inputID}>
            {t(`${label}（${unit}）`, `${label} (${unit})`)}
          </label>
          <div className={cx("budget-slider-controls")}>
            <span
              className={`${cx("budget-slider-readout", warn && "warn", unlimited && "unlimited")} tabular`}
            >
              {unlimited ? (
                <>∞ {t("不限制", "Unlimited")}</>
              ) : (
                <>
                  {used > 0 && (
                    <>
                      <span className={cx("budget-slider-used")}>{used}</span>
                      <span className={cx("budget-slider-slash")}>/</span>
                    </>
                  )}
                  <AnimatedNumber value={value[key]} />
                </>
              )}
            </span>
            {cfg.allowUnlimited && (
              <ToggleSwitch
                compact
                checked={unlimited}
                label={t("不限制", "Unlimited")}
                ariaLabel={t(`${label}不限制`, `Unlimited ${label}`)}
                onChange={(checked) => {
                  setValue((prev) => ({
                    ...prev,
                    policy_version: BUDGET_POLICY_VERSION,
                    [key]: checked ? 0 : defaultBudgetPolicy[key],
                  }));
                }}
              />
            )}
          </div>
        </div>
        <input
          id={inputID}
          type="range"
          className="cg-range"
          min={cfg.min}
          max={sliderMax}
          step={1}
          disabled={unlimited}
          value={sliderVal}
          style={
            {
              "--pct": `${sliderPct}%`,
              "--range-accent": warn
                ? "var(--prism-amber)"
                : "var(--prism-jade)",
            } as CSSProperties
          }
          onChange={(event) => {
            const next = Number(event.target.value);
            setValue((prev) => ({
              ...prev,
              policy_version: BUDGET_POLICY_VERSION,
              [key]:
                key === "parallel_branches" && next < prev.writer_branches
                  ? next
                  : next,
              ...(key === "parallel_branches" && next < prev.writer_branches
                ? { writer_branches: next }
                : {}),
            }));
          }}
        />
        <span className={cx("budget-field-hint")}>{description}</span>
      </div>
    );
  };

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
            void updateTaskBudget(
              taskID,
              {
                ...value,
                policy_version: BUDGET_POLICY_VERSION,
              },
              account.revision,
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
              className={`${cx("budget-quick-btn")} cg-pill-btn`}
              onClick={() => bump("auto_continuations", 20)}
            >
              {t("+20 续办", "+20 continuations")}
            </button>
            <button
              type="button"
              className={`${cx("budget-quick-btn")} cg-pill-btn`}
              onClick={() => bump("rework_rounds", 3)}
            >
              {t("+3 返工", "+3 rework")}
            </button>
            <button
              type="button"
              className={`${cx("budget-quick-btn")} cg-pill-btn`}
              onClick={() => bump("max_handoffs", 20)}
            >
              {t("+20 交接", "+20 handoffs")}
            </button>
            {highlightKey && budgetFieldConfigs[highlightKey].allowUnlimited && (
              <button
                type="button"
                className={`${cx("budget-quick-btn")} cg-pill-btn amber`}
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
            <div className={cx("budget-groups")}>
              <section
                className={cx("budget-group")}
                aria-labelledby="task-budget-group-single"
              >
                <h4
                  id="task-budget-group-single"
                  className={cx("budget-group-title")}
                >
                  {t("单轮协作", "Single-run collaboration")}
                </h4>
                <div className={cx("budget-fields-grid")}>
                  {singleRunFields.map(renderSliderField)}
                </div>
              </section>
              <section
                className={cx("budget-group")}
                aria-labelledby="task-budget-group-long"
              >
                <h4
                  id="task-budget-group-long"
                  className={cx("budget-group-title")}
                >
                  {t("长任务推进", "Long-running task progress")}
                </h4>
                <div className={cx("budget-fields-grid")}>
                  {longTaskFields.map(renderSliderField)}
                </div>
              </section>
            </div>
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
            <button type="button" className="cg-pill-btn" onClick={close}>
              {t("取消", "Cancel")}
            </button>
            <button
              type="submit"
              className={`${cx("primary")} cg-pill-btn primary`}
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
