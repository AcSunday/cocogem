import { useState } from "react";
import { t, useLanguage } from "../../lib/i18n";
import { errorText } from "../../lib/presentation";
import {
  BUDGET_POLICY_VERSION,
  budgetFieldConfigs,
  budgetFields,
  defaultBudgetPolicy,
  isBudgetPolicyValid,
  normalizeBudgetPolicy,
  type BudgetFieldKey,
  type BudgetPolicyFormValue,
  type SettingsState,
} from "./useGlobalSettings";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import panels from "../../styles/panels.module.css";
import settingsStyles from "../../styles/settings.module.css";
import { Icon } from "../../components/ui/Icon";
import { InfoTip } from "../../components/ui/InfoTip";
import { ToggleSwitch } from "../../components/ui/ToggleSwitch";

const cx = scoped(base, controls, panels, settingsStyles);

export function CollaborationBudget({
  settings,
  save,
}: {
  settings?: SettingsState["settings"];
  save: (policy: BudgetPolicyFormValue) => Promise<unknown>;
}) {
  useLanguage();
  const [value, setValue] = useState(() =>
    normalizeBudgetPolicy(settings?.collaboration_budget),
  );
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  function change(key: BudgetFieldKey, amount: number) {
    setValue((current) => ({ ...current, [key]: amount }));
  }
  const invalid = !isBudgetPolicyValid(value);
  return (
    <form
      className={cx("settings-form")}
      onSubmit={(event) => {
        event.preventDefault();
        if (saving || invalid) return;
        setSaving(true);
        setError("");
        void save({ ...value, policy_version: BUDGET_POLICY_VERSION })
          .catch((failure) => setError(errorText(failure)))
          .finally(() => setSaving(false));
      }}
    >
      <section className={cx("settings-section")}>
        <h3 className={cx("heading-with-tip")}>
          {t("协作预算", "Collaboration budget")}
          <InfoTip
            label={t("查看协作预算说明", "Collaboration budget details")}
            content={t(
              "新建主任务与无任务多成员协作的默认额度（子任务、修订与自动续办共用主任务额度）。单轮协作控制复核打回返工与成员委派/接力上限；长任务推进控制续办、并行/写代码分支、同问题自动修复与连续无进展暂停阈值。开启「不限制」则由成员自主收敛。",
              "Default allowance for new main tasks and taskless multi-member runs (subtasks, revisions, and auto-continuations share one allowance). Single-run limits govern review rework and member handoffs; long-running limits govern continuations, parallel/code-writing branches, per-issue auto-fixes, and no-progress pauses. Enable Unlimited to let members converge freely.",
            )}
          />
        </h3>
        <p>
          {t(
            "新建主任务的默认额度，已有任务可在任务详情随时调额。",
            "Default limits for new main tasks; adjust existing tasks anytime in Task Details.",
          )}
        </p>

        {budgetFields.map(([key, label, unit, description]) => {
          const config = budgetFieldConfigs[key];
          const unlimited = config.allowUnlimited && value[key] === 0;
          return (
            <div className={settingsStyles.budgetLimit} key={key}>
              <label title={description} htmlFor={"limit-" + key}>
                {t(label + "（" + unit + "）", label + " (" + unit + ")")}
              </label>
              {config.allowUnlimited && (
                <ToggleSwitch
                  disabled={saving}
                  compact
                  checked={unlimited}
                  label={t("不限制", "Unlimited")}
                  ariaLabel={t(label + "不限制", "Unlimited " + label)}
                  onChange={(checked) =>
                    change(key, checked ? 0 : defaultBudgetPolicy[key])
                  }
                />
              )}
              <input
                id={"limit-" + key}
                type="number"
                min={config.min}
                max={config.max}
                required
                value={
                  unlimited || !Number.isFinite(value[key]) ? "" : value[key]
                }
                disabled={saving || unlimited}
                onChange={(event) =>
                  change(key, event.currentTarget.valueAsNumber)
                }
              />
            </div>
          );
        })}
        {invalid && (
          <p className={cx("error")} role="alert">
            {t(
              "请填写合法范围内的整数；同时修改代码的分支数不能超过同时推进的分支总数。",
              "Enter valid integers within allowed ranges; concurrent code-writing branches cannot exceed parallel branches.",
            )}
          </p>
        )}
        {error && (
          <p role="alert" className={cx("error")}>
            {error}
          </p>
        )}
        <div className={cx("form-actions")}>
          <button
            type="button"
            disabled={saving}
            className={`${cx("budget-reset-btn")} cg-pill-btn`}
            onClick={() => {
              setValue(normalizeBudgetPolicy());
            }}
          >
            <Icon name="refresh" size={13} />
            {t("恢复推荐默认值", "Restore recommended defaults")}
          </button>
          <button
            type="submit"
            className="cg-pill-btn primary"
            disabled={saving || invalid}
          >
            {saving
              ? t("保存中…", "Saving…")
              : t("保存协作预算", "Save collaboration budget")}
          </button>
        </div>
      </section>
    </form>
  );
}
