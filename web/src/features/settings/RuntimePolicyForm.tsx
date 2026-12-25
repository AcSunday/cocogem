import { useEffect, useState, type CSSProperties } from "react";
import type { Settings, SettingsInput, System } from "../../api/client";
import { getSystem } from "../../api/client";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import layout from "../../styles/layout.module.css";
import conversation from "../../styles/conversation.module.css";
import panels from "../../styles/panels.module.css";
import settings from "../../styles/settings.module.css";

const cx = scoped(base, controls, layout, conversation, panels, settings);
import {
  errorText,
  formatPolicySeconds,
} from "../../lib/presentation";
import { t, useLanguage } from "../../lib/i18n";
import {
  RUNTIME_POLICY_VERSION,
  defaultRuntimePolicy,
  isRuntimePolicyValid,
  normalizeRuntimePolicy,
  type RuntimePolicyFormValue,
} from "./useGlobalSettings";
import { Icon } from "../../components/ui/Icon";
import { InfoTip } from "../../components/ui/InfoTip";
import { Select } from "../../components/ui/Select";
import { ToggleSwitch } from "../../components/ui/ToggleSwitch";

export function RuntimePolicyForm({
  settings,
  saveSettings,
  setSystem,
}: {
  settings?: Settings;
  saveSettings: (value: SettingsInput) => Promise<Settings>;
  setSystem: (value: System) => void;
}) {
  useLanguage();
  const [value, setValue] = useState<RuntimePolicyFormValue>(() =>
    normalizeRuntimePolicy(settings?.runtime_policy),
  );
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [saved, setSaved] = useState(false);

  useEffect(() => {
    setValue(normalizeRuntimePolicy(settings?.runtime_policy));
  }, [settings?.revision, settings?.runtime_policy]);

  const invalid = !isRuntimePolicyValid(value);

  const pctOf = (current: number, min: number, max: number) =>
    max <= min
      ? 100
      : Math.min(100, Math.max(0, ((current - min) / (max - min)) * 100));

  const timeoutField = (
    key:
      | "first_response_timeout_seconds"
      | "stall_timeout_seconds"
      | "run_timeout_seconds"
      | "step_timeout_seconds",
    label: string,
    min: number,
    max: number,
    comfortableMax: number,
    defaultWhenEnabled: number,
    disableLabel: string,
    isUnlimited: boolean,
  ) => {
    const disabled = value[key] === 0;
    const sliderMax = Math.min(max, Math.max(comfortableMax, value[key]));
    const sliderVal = disabled
      ? min
      : Math.min(sliderMax, Math.max(min, value[key]));
    const sliderPct = disabled ? 0 : pctOf(sliderVal, min, sliderMax);
    const inputID = `runtime-${key}`;
    return (
      <div
        className={cx("budget-field")}
        data-unlimited={disabled ? "true" : undefined}
      >
        <div className={cx("budget-field-head")}>
          <label htmlFor={inputID}>
            {t(`${label}（秒）`, `${label} (s)`)}
          </label>
          <div className={cx("budget-slider-controls")}>
            <span
              className={`${cx("budget-slider-readout", disabled && "unlimited")} tabular`}
            >
              {disabled
                ? isUnlimited
                  ? "∞"
                  : disableLabel
                : formatPolicySeconds(value[key])}
            </span>
            <ToggleSwitch
              compact
              checked={disabled}
              label={isUnlimited ? `∞ ${disableLabel}` : disableLabel}
              ariaLabel={t(`${label}${disableLabel}`, `${disableLabel} ${label}`)}
              onChange={(checked) => {
                setSaved(false);
                setValue((prev) => ({
                  ...prev,
                  [key]: checked ? 0 : defaultWhenEnabled,
                }));
              }}
            />
          </div>
        </div>
        <input
          id={inputID}
          type="range"
          className="cg-range"
          min={min}
          max={sliderMax}
          step={1}
          disabled={disabled}
          value={sliderVal}
          style={
            {
              "--pct": `${sliderPct}%`,
              "--range-accent": "var(--prism-jade)",
            } as CSSProperties
          }
          onChange={(event) => {
            setSaved(false);
            setValue((prev) => ({
              ...prev,
              [key]: Number(event.target.value),
            }));
          }}
        />
        <span className={cx("budget-field-hint")}>
          {disabled
            ? isUnlimited
              ? `∞ ${disableLabel}`
              : t(`已${disableLabel}`, disableLabel)
            : `${value[key].toLocaleString()}s · ≈ ${formatPolicySeconds(value[key])}`}
        </span>
      </div>
    );
  };

  return (
    <section className={cx("settings-section")}>
      <h3>{t("执行限制", "Execution limits")}</h3>
      <p>
        {t(
          "全局并发、重试、超时与历史窗口；保存后立即热生效，并优先于启动环境变量默认值。",
          "Global concurrency, retries, timeouts, and fallback history; hot-reloads immediately and overrides startup env defaults.",
        )}
      </p>
      <form
        className={cx("settings-form")}
        onSubmit={(event) => {
          event.preventDefault();
          if (saving || invalid) return;
          setSaving(true);
          setError("");
          setSaved(false);
          void saveSettings({
            runtime_policy: {
              ...value,
              policy_version: RUNTIME_POLICY_VERSION,
            },
          })
            .then(() => {
              setSaved(true);
              return getSystem()
                .then(setSystem)
                .catch(() => {});
            })
            .catch((failure) => setError(errorText(failure)))
            .finally(() => setSaving(false));
        }}
      >
        <div className={cx("budget-groups")}>
          <section
            className={cx("budget-group")}
            aria-labelledby="runtime-group-scheduling"
          >
            <h4
              id="runtime-group-scheduling"
              className={cx("budget-group-title")}
            >
              {t("调度与重试", "Scheduling & retries")}
            </h4>
            <div className={cx("budget-fields-grid")}>
              <div className={cx("budget-field")}>
                <div className={cx("budget-field-head")}>
                  <label htmlFor="runtime-max_parallel_runs">
                    {t("跨会话最大并发协作数", "Max concurrent runs")}
                  </label>
                  <span className={`${cx("budget-slider-readout")} tabular`}>
                    {value.max_parallel_runs}
                  </span>
                </div>
                <input
                  id="runtime-max_parallel_runs"
                  type="range"
                  className="cg-range"
                  min={1}
                  max={32}
                  step={1}
                  value={Math.min(32, Math.max(1, value.max_parallel_runs))}
                  style={
                    {
                      "--pct": `${pctOf(Math.min(32, Math.max(1, value.max_parallel_runs)), 1, 32)}%`,
                      "--range-accent": "var(--prism-jade)",
                    } as CSSProperties
                  }
                  onChange={(event) => {
                    setSaved(false);
                    setValue((prev) => ({
                      ...prev,
                      max_parallel_runs: Number(event.target.value),
                    }));
                  }}
                />
              </div>
              <div
                className={cx("budget-field")}
                data-unlimited={
                  value.transient_retry_limit === 0 ? "true" : undefined
                }
              >
                <div className={cx("budget-field-head")}>
                  <label htmlFor="runtime-transient_retry_limit">
                    {t("瞬态故障自动重试次数", "Transient retry limit")}
                  </label>
                  <div className={cx("budget-slider-controls")}>
                    <span
                      className={`${cx("budget-slider-readout", value.transient_retry_limit === 0 && "unlimited")} tabular`}
                    >
                      {value.transient_retry_limit === 0
                        ? t("关闭", "Off")
                        : value.transient_retry_limit}
                    </span>
                    <ToggleSwitch
                      compact
                      checked={value.transient_retry_limit === 0}
                      label={t("关闭", "Off")}
                      ariaLabel={t(
                        "关闭瞬态故障自动重试",
                        "Disable transient retries",
                      )}
                      onChange={(checked) => {
                        setSaved(false);
                        setValue((prev) => ({
                          ...prev,
                          transient_retry_limit: checked
                            ? 0
                            : defaultRuntimePolicy.transient_retry_limit,
                        }));
                      }}
                    />
                  </div>
                </div>
                <input
                  id="runtime-transient_retry_limit"
                  type="range"
                  className="cg-range"
                  min={1}
                  max={20}
                  step={1}
                  disabled={value.transient_retry_limit === 0}
                  value={
                    value.transient_retry_limit === 0
                      ? 1
                      : Math.min(20, Math.max(1, value.transient_retry_limit))
                  }
                  style={
                    {
                      "--pct": `${
                        value.transient_retry_limit === 0
                          ? 0
                          : pctOf(
                              Math.min(20, Math.max(1, value.transient_retry_limit)),
                              1,
                              20,
                            )
                      }%`,
                      "--range-accent": "var(--prism-jade)",
                    } as CSSProperties
                  }
                  onChange={(event) => {
                    setSaved(false);
                    setValue((prev) => ({
                      ...prev,
                      transient_retry_limit: Number(event.target.value),
                    }));
                  }}
                />
              </div>
            </div>
          </section>

          <section
            className={cx("budget-group")}
            aria-labelledby="runtime-group-timeouts"
          >
            <h4
              id="runtime-group-timeouts"
              className={cx("budget-group-title")}
            >
              {t("超时与卡死检测", "Timeouts & stall detection")}
            </h4>
            <div className={cx("budget-fields-grid")}>
              {timeoutField(
                "first_response_timeout_seconds",
                t("首个有效响应超时", "First response timeout"),
                10,
                86400,
                3600,
                defaultRuntimePolicy.first_response_timeout_seconds,
                t("关闭", "Off"),
                false,
              )}
              {timeoutField(
                "stall_timeout_seconds",
                t("无进展卡死检测", "Stall detection timeout"),
                30,
                86400,
                3600,
                defaultRuntimePolicy.stall_timeout_seconds,
                t("关闭", "Off"),
                false,
              )}
              <div className={cx("budget-field")}>
                <div className={cx("budget-field-head")}>
                  <label htmlFor="runtime-stall_action">
                    {t("卡死处理动作", "Stall action")}
                  </label>
                </div>
                <Select
                  id="runtime-stall_action"
                  aria-label={t("卡死处理动作", "Stall action")}
                  value={value.stall_action}
                  disabled={value.stall_timeout_seconds === 0}
                  onChange={(selected) => {
                    setSaved(false);
                    setValue((prev) => ({
                      ...prev,
                      stall_action: selected === "stop" ? "stop" : "warn",
                    }));
                  }}
                >
                  <option value="warn">
                    {t("仅提示（warn）", "Warn only (warn)")}
                  </option>
                  <option value="stop">
                    {t("超时停止（stop）", "Stop run (stop)")}
                  </option>
                </Select>
              </div>
              {timeoutField(
                "run_timeout_seconds",
                t("单次协作总超时", "Overall run timeout"),
                60,
                604800,
                28800,
                3600,
                t("不限制", "Unlimited"),
                true,
              )}
              {timeoutField(
                "step_timeout_seconds",
                t("单步执行总超时", "Per-step timeout"),
                30,
                604800,
                14400,
                1800,
                t("不限制", "Unlimited"),
                true,
              )}
            </div>
          </section>

          <section
            className={cx("budget-group")}
            aria-labelledby="runtime-group-history"
          >
            <h4
              id="runtime-group-history"
              className={cx("budget-group-title heading-with-tip")}
            >
              {t("历史消息兜底", "Fallback inline history")}
              <InfoTip
                label={t("查看历史消息兜底说明", "Fallback history details")}
                content={t(
                  "仅在成员未单独配置上下文预算时生效，用于限制默认内联的最近消息条数与 Token 上限；更早的消息仍可通过归档工具按需查阅。",
                  "Used only when a member has no custom context budget to cap inlined recent messages and tokens; older messages remain accessible via archive tools.",
                )}
              />
            </h4>
            <div className={cx("budget-fields-grid")}>
              {(() => {
                const msgMax = Math.min(
                  2000,
                  Math.max(1000, value.history_messages),
                );
                const msgVal = Math.min(
                  msgMax,
                  Math.max(1, value.history_messages),
                );
                const tokMax = Math.min(
                  2000000,
                  Math.max(500000, value.history_tokens),
                );
                const tokVal = Math.min(
                  tokMax,
                  Math.max(1024, value.history_tokens),
                );
                return (
                  <>
                    <div className={cx("budget-field")}>
                      <div className={cx("budget-field-head")}>
                        <label htmlFor="runtime-history_messages">
                          {t("默认内联历史条数", "Default history messages")}
                        </label>
                        <span className={`${cx("budget-slider-readout")} tabular`}>
                          {value.history_messages.toLocaleString()}
                        </span>
                      </div>
                      <input
                        id="runtime-history_messages"
                        type="range"
                        className="cg-range"
                        min={1}
                        max={msgMax}
                        step={1}
                        value={msgVal}
                        style={
                          {
                            "--pct": `${pctOf(msgVal, 1, msgMax)}%`,
                            "--range-accent": "var(--prism-jade)",
                          } as CSSProperties
                        }
                        onChange={(event) => {
                          setSaved(false);
                          setValue((prev) => ({
                            ...prev,
                            history_messages: Number(event.target.value),
                          }));
                        }}
                      />
                    </div>
                    <div className={cx("budget-field")}>
                      <div className={cx("budget-field-head")}>
                        <label htmlFor="runtime-history_tokens">
                          {t("默认内联历史 Tokens", "Default history tokens")}
                        </label>
                        <span className={`${cx("budget-slider-readout")} tabular`}>
                          {value.history_tokens.toLocaleString()}
                        </span>
                      </div>
                      <input
                        id="runtime-history_tokens"
                        type="range"
                        className="cg-range"
                        min={1024}
                        max={tokMax}
                        step={1}
                        value={tokVal}
                        style={
                          {
                            "--pct": `${pctOf(tokVal, 1024, tokMax)}%`,
                            "--range-accent": "var(--prism-jade)",
                          } as CSSProperties
                        }
                        onChange={(event) => {
                          setSaved(false);
                          setValue((prev) => ({
                            ...prev,
                            history_tokens: Number(event.target.value),
                          }));
                        }}
                      />
                    </div>
                  </>
                );
              })()}
            </div>
          </section>
        </div>

        {invalid && (
          <p className={cx("error")} role="alert">
            {t(
              "请检查各项执行限制是否在合法整数范围内。",
              "Please ensure all execution limits are valid integers within allowed ranges.",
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
              "执行限制已保存并立即生效（超时策略将用于后续新协作）。",
              "Execution limits saved and applied immediately (timeout policy applies to new runs).",
            )}
          </p>
        )}
        <div className={cx("form-actions")}>
          <button
            type="button"
            className={`${cx("budget-reset-btn")} cg-pill-btn`}
            onClick={() => {
              setSaved(false);
              setValue(normalizeRuntimePolicy());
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
              : t("保存执行限制", "Save execution limits")}
          </button>
        </div>
      </form>
    </section>
  );
}
