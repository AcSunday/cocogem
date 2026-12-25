import {
  useEffect,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
  type KeyboardEvent as ReactKeyboardEvent,
} from "react";
import { t, useLanguage } from "../../lib/i18n";
import { errorText } from "../../lib/presentation";
import { ConversationGrants } from "./PermissionDecision";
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
} from "../settings/useGlobalSettings";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import panels from "../../styles/panels.module.css";
import settingsStyles from "../../styles/settings.module.css";
import { Icon } from "../../components/ui/Icon";
import { InfoTip } from "../../components/ui/InfoTip";
import { ToggleSwitch } from "../../components/ui/ToggleSwitch";
import { AnimatedNumber } from "../shell/MotionPrimitives";

const cx = scoped(base, controls, panels, settingsStyles);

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
  const radioRefs = useRef<(HTMLButtonElement | null)[]>([]);
  const onRadioKeyDown = (
    event: ReactKeyboardEvent<HTMLButtonElement>,
    index: number,
  ) => {
    if (
      event.key !== "ArrowRight" &&
      event.key !== "ArrowDown" &&
      event.key !== "ArrowLeft" &&
      event.key !== "ArrowUp"
    ) {
      return;
    }
    event.preventDefault();
    const dir =
      event.key === "ArrowLeft" || event.key === "ArrowUp" ? -1 : 1;
    const nextIdx =
      (index + dir + executionModes.length) % executionModes.length;
    const nextOption = executionModes[nextIdx];
    radioRefs.current[nextIdx]?.focus();
    void choose(nextOption.value);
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
        {executionModes.map((option, index) => {
          const isSelected = selected === option.value;
          const isDanger = option.value === "full_access";
          return (
            <div
              key={option.value}
              className={cx(
                "permission-pill-wrap",
                isDanger ? "permission-pill-wrap-danger" : "permission-pill-wrap-jade",
              )}
              data-selected={isSelected || undefined}
            >
              <button
                ref={(node) => {
                  radioRefs.current[index] = node;
                }}
                type="button"
                role="radio"
                aria-checked={isSelected}
                tabIndex={isSelected ? 0 : -1}
                disabled={!!pending || loading}
                className={cx(
                  "permission-mode",
                  isDanger ? "permission-mode-danger" : "permission-mode-jade",
                )}
                data-selected={isSelected || undefined}
                onClick={() => void choose(option.value)}
                onKeyDown={(event) => onRadioKeyDown(event, index)}
              >
                <span className={cx("permission-mode-icon")} aria-hidden="true">
                  <Icon name={isDanger ? "unlock" : "shield"} size={17} />
                </span>
                <span className={cx("permission-mode-copy")}>
                  <span className={cx("permission-mode-title")}>
                    <strong>{option.label}</strong>
                    {option.value === "workspace_autonomous" && (
                      <span className={cx("permission-rec-tag")}>
                        {t("（推荐）", "(Recommended)")}
                      </span>
                    )}
                  </span>
                  <small>{option.summary}</small>
                </span>
              </button>
              <span className={cx("permission-mode-tip")}>
                <InfoTip
                  label={t(
                    `查看「${option.label}」说明`,
                    `Details about ${option.label}`,
                  )}
                  content={option.description}
                />
              </span>
            </div>
          );
        })}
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
type BudgetPolicyValue = BudgetPolicyFormValue;

export const budgetSliderDefaultMax: Record<BudgetFieldKey, number> = {
  rework_rounds: 20,
  max_handoffs: 200,
  auto_continuations: 300,
  parallel_branches: 24,
  writer_branches: 12,
  fix_rounds: 30,
  no_progress_failures: 16,
};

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
            Math.max(0, ((sliderVal - cfg.min) / (sliderMax - cfg.min)) * 100),
          );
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
          <div className={cx("budget-slider-controls")}>
            <span
              className={`${cx("budget-slider-readout", unlimited && "unlimited")} tabular`}
            >
              {unlimited ? (
                <>∞</>
              ) : (
                <AnimatedNumber value={value[key]} />
              )}
            </span>
            {cfg.allowUnlimited && (
              <ToggleSwitch
                compact
                checked={unlimited}
                label={t("∞ 不限制", "∞ Unlimited")}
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
              "--range-accent": "var(--prism-jade)",
            } as CSSProperties
          }
          onChange={(event) => {
            const raw = Number(event.target.value);
            const next =
              key === "writer_branches"
                ? Math.min(raw, value.parallel_branches)
                : raw;
            onChange({
              ...value,
              policy_version: BUDGET_POLICY_VERSION,
              [key]: next,
              ...(key === "parallel_branches" && next < value.writer_branches
                ? { writer_branches: next }
                : {}),
            });
          }}
        />
        <span className={cx("budget-field-hint")}>{description}</span>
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
            className={`${cx("budget-reset-btn")} cg-pill-btn`}
            onClick={() => {
              setSaved(false);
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
