import { useEffect, useMemo, useState } from "react";
import type { ToolPermissionRequest } from "../api/client";
import { t, useLanguage } from "../lib/i18n";
import { errorText } from "../lib/presentation";
import {
  ConversationGrants,
  type PermissionDecisionKind,
  submitPermissionDecision,
} from "./PermissionDecision";
import {
  BUDGET_POLICY_VERSION,
  budgetFieldConfigs,
  budgetFields,
  defaultBudgetPolicy,
  executionModeOf,
  executionModes,
  isBudgetPolicyValid,
  normalizeBudgetPolicy,
  type BudgetFieldKey,
  type BudgetPolicyFormValue,
  type ExecutionMode,
  type SettingsState,
} from "../app/useGlobalSettings";
import { scoped } from "../styles/classes";
import base from "../styles/base.module.css";
import controls from "../styles/controls.module.css";
import panels from "../styles/panels.module.css";
import settingsStyles from "../styles/settings.module.css";
import { Icon } from "./Icon";
import { InfoTip } from "./InfoTip";
import { ToggleSwitch } from "./ToggleSwitch";

const cx = scoped(base, controls, panels, settingsStyles);

/** One-line user-facing boundary per mode; never shows epoch/grant internals. */
export const modeSummaries: Record<ExecutionMode, string> = {
  get workspace_autonomous() {
    return executionModes[0].summary;
  },
  get full_access() {
    return executionModes[1].summary;
  },
};

/**
 * Settings → 权限. This is an independent category beside 成员/协作/外观 and
 * reads and writes the same global value as the Composer: only
 * `execution_mode` is patched, so saving the permission never clears the
 * collaboration defaults and saving collaboration never resets the permission.
 */
export function PermissionSettings({
  settings,
  onExecutionMode,
  loading,
  error,
  threadID,
  threadTitle,
}: {
  settings?: SettingsState["settings"];
  onExecutionMode: (mode: ExecutionMode) => Promise<unknown>;
  loading?: boolean;
  error?: string;
  threadID?: string;
  threadTitle?: string;
}) {
  useLanguage();
  const selected = executionModeOf(settings);
  const [pending, setPending] = useState<ExecutionMode | "">("");
  const [saveError, setSaveError] = useState("");
  const [saved, setSaved] = useState("");
  useEffect(() => {
    setPending("");
  }, [selected]);
  const choose = async (mode: ExecutionMode) => {
    if (pending || mode === selected) return;
    setPending(mode);
    setSaveError("");
    setSaved("");
    try {
      await onExecutionMode(mode);
      setSaved(
        mode === "full_access"
          ? t(
              "已切换为完全访问；新执行使用原生能力。",
              "Switched to Full access; new runs will use native CLI capabilities.",
            )
          : t(
              "已切换为沙箱自主；工作台内零弹窗，越界才申请。",
              "Switched to Sandboxed; actions inside the workspace run without prompts.",
            ),
      );
    } catch (failure) {
      setSaveError(errorText(failure));
    } finally {
      setPending("");
    }
  };
  return (
    <section aria-labelledby="settings-permission">
      <h2 id="settings-permission">{t("权限", "Permissions")}</h2>
      <p className={cx("muted")}>
        {t(
          "全局生效，与输入框下方的权限选择保持同步。",
          "Applies globally and stays synced with the selector below the composer.",
        )}
      </p>
      {loading && !settings && (
        <p className={cx("muted")} role="status">
          {t("正在读取全局权限…", "Loading global permissions…")}
        </p>
      )}
      <div
        className={cx("permission-modes")}
        role="radiogroup"
        aria-label={t("执行权限模式", "Execution permission mode")}
      >
        {executionModes.map((option) => (
          <label
            key={option.value}
            className={cx("permission-mode")}
            data-selected={selected === option.value || undefined}
          >
            <input
              type="radio"
              name="global-execution-mode"
              value={option.value}
              checked={selected === option.value}
              disabled={!!pending || loading}
              onChange={() => void choose(option.value)}
            />
            <span>
              <div className={cx("permission-mode-title")}>
                <strong>{option.label}</strong>
                <InfoTip
                  label={t(`查看「${option.label}」说明`, `Details about ${option.label}`)}
                  content={option.description}
                />
              </div>
              <small>{option.summary}</small>
            </span>
          </label>
        ))}
      </div>
      {!!pending && (
        <p className={cx("muted")} role="status">
          {t("正在保存权限…", "Saving permissions…")}
        </p>
      )}
      {(saveError || error) && (
        <p className={cx("error")} role="alert">
          {saveError || error}
        </p>
      )}
      {saved && !saveError && <p role="status">{saved}</p>}
      <p className={cx("muted")}>
        {t(
          "切换模式后，本会话已保存的持续授权会失效，任务与历史不受影响。",
          "Switching modes expires saved session-wide approvals; tasks and history are unaffected.",
        )}
      </p>
      <section
        className={cx("settings-section")}
        aria-labelledby="permission-grants"
      >
        <h3 id="permission-grants">
          {t("会话持续授权", "Session-wide approvals")}
        </h3>
        <p className={cx("muted")}>
          {t(
            "当前会话中点选「本会话持续允许」的操作会列在这里，撤销后立即生效。",
            "Operations approved with “Allow for this conversation” appear here; revoking takes effect immediately.",
          )}
        </p>
        <ConversationGrants
          threadID={threadID ?? ""}
          settings={settings}
          threadTitle={threadTitle}
        />
      </section>
    </section>
  );
}

/**
 * Settings → 协作 → 协作预算. Global defaults for future root tasks and
 * taskless multi-member runs; each root task keeps its own ledger and can also
 * be adjusted on demand from Task Details.
 */
export type BudgetPolicyValue = BudgetPolicyFormValue;

/** Shared 7-field grouped budget editor with per-field Unlimited toggles. */
export function BudgetPolicyFields({
  value,
  onChange,
  idPrefix = "budget",
  highlightKey,
}: {
  value: BudgetPolicyValue;
  onChange: (next: BudgetPolicyValue) => void;
  idPrefix?: string;
  highlightKey?: BudgetFieldKey;
}) {
  useLanguage();
  const singleRunFields = budgetFields.filter(
    ([key]) => budgetFieldConfigs[key].group === "single_run",
  );
  const longTaskFields = budgetFields.filter(
    ([key]) => budgetFieldConfigs[key].group === "long_task",
  );
  const renderField = (entry: (typeof budgetFields)[number]) => {
    const [key, label, unit] = entry;
    const cfg = budgetFieldConfigs[key];
    const unlimited = cfg.allowUnlimited && value[key] === 0;
    const inputID = `${idPrefix}-${key}`;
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
          {cfg.allowUnlimited && (
            <ToggleSwitch
              compact
              checked={unlimited}
              label={t("不限制", "Unlimited")}
              ariaLabel={t(`${label}不限制`, `Unlimited ${label}`)}
              onChange={(checked) => {
                onChange({
                  ...value,
                  policy_version: BUDGET_POLICY_VERSION,
                  [key]: checked ? 0 : defaultBudgetPolicy[key],
                });
              }}
            />
          )}
        </div>
        <input
          id={inputID}
          type="number"
          min={cfg.min}
          max={cfg.max}
          step={1}
          disabled={unlimited}
          value={unlimited ? "" : value[key]}
          placeholder={unlimited ? t("∞ 不限制", "∞ Unlimited") : undefined}
          onChange={(event) => {
            onChange({
              ...value,
              policy_version: BUDGET_POLICY_VERSION,
              [key]: Number(event.target.value),
            });
          }}
        />
      </div>
    );
  };
  return (
    <div className={cx("budget-groups")}>
      <section
        className={cx("budget-group")}
        aria-labelledby={`${idPrefix}-group-single`}
      >
        <h4 id={`${idPrefix}-group-single`} className={cx("budget-group-title")}>
          {t("单轮协作", "Single-run collaboration")}
        </h4>
        <div className={cx("budget-fields-grid")}>
          {singleRunFields.map(renderField)}
        </div>
      </section>
      <section
        className={cx("budget-group")}
        aria-labelledby={`${idPrefix}-group-long`}
      >
        <h4 id={`${idPrefix}-group-long`} className={cx("budget-group-title")}>
          {t("长任务推进", "Long-running task progress")}
        </h4>
        <div className={cx("budget-fields-grid")}>
          {longTaskFields.map(renderField)}
        </div>
      </section>
    </div>
  );
}

export function CollaborationBudget({
  settings,
  save,
}: {
  settings?: SettingsState["settings"];
  save: (policy: BudgetPolicyValue) => Promise<unknown>;
}) {
  useLanguage();
  const current = useMemo<BudgetPolicyValue>(
    () => normalizeBudgetPolicy(settings?.collaboration_budget),
    [settings?.collaboration_budget],
  );
  const [value, setValue] = useState(current);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [saved, setSaved] = useState(false);
  useEffect(() => setValue(current), [current]);
  const invalid = !isBudgetPolicyValid(value);
  return (
    <form
      className={cx("settings-form")}
      onSubmit={(event) => {
        event.preventDefault();
        if (saving || invalid) return;
        setSaving(true);
        setError("");
        setSaved(false);
        void save({ ...value, policy_version: BUDGET_POLICY_VERSION })
          .then(() => setSaved(true))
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
        <BudgetPolicyFields
          value={value}
          onChange={(next) => {
            setSaved(false);
            setValue(next);
          }}
        />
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
        {saved && (
          <p role="status">
            {t(
              "协作预算已保存；对新建主任务和后续无任务协作生效。",
              "Collaboration budget saved; applies to new main tasks and future taskless runs.",
            )}
          </p>
        )}
        <div className={cx("form-actions")}>
          <button
            type="button"
            className={cx("budget-reset-btn")}
            onClick={() => {
              setSaved(false);
              setValue(normalizeBudgetPolicy());
            }}
          >
            <Icon name="refresh" size={13} />
            {t("恢复推荐默认值", "Restore recommended defaults")}
          </button>
          <button className={cx("primary")} disabled={saving || invalid}>
            {saving
              ? t("保存中…", "Saving…")
              : t("保存协作预算", "Save collaboration budget")}
          </button>
        </div>
      </section>
    </form>
  );
}

/** The revoke path for a still-visible permission card needs the same error text. */
export function decisionErrorText(failure: unknown) {
  return errorText(failure);
}

/**
 * Decide one pending request. Kept here so the App and the Settings page can
 * share the exact same HTTP semantics.
 */
export async function decidePending(
  request: ToolPermissionRequest,
  decision: PermissionDecisionKind,
) {
  return submitPermissionDecision(request, decision);
}
