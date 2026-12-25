import { useState } from "react";
import type { Settings, SettingsInput, System } from "../../api/client";
import { getSystem, statusText, verifyExecutorModel } from "../../api/client";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import layout from "../../styles/layout.module.css";
import conversation from "../../styles/conversation.module.css";
import panels from "../../styles/panels.module.css";
import settings from "../../styles/settings.module.css";

const cx = scoped(base, controls, layout, conversation, panels, settings);
import { errorText, formatDateTime, limitLabel } from "../../lib/presentation";
import { t, useLanguage } from "../../lib/i18n";
import { RuntimePolicyForm } from "./RuntimePolicyForm";
import { InfoTip } from "../../components/ui/InfoTip";
import { Select } from "../../components/ui/Select";

export function ServiceSettings({
  system,
  setSystem,
  lock,
  settings,
  saveSettings,
}: {
  system: System;
  setSystem: (value: System) => void;
  lock: () => Promise<void>;
  settings?: Settings;
  saveSettings?: (value: SettingsInput) => Promise<Settings>;
}) {
  useLanguage();
  const [executor, setExecutor] = useState(
    system.executors?.find((item) => item.installed && item.supported !== false)
      ?.id ?? "claude",
  );
  const [model, setModel] = useState("");
  const [verifying, setVerifying] = useState(false);
  const [error, setError] = useState("");
  const key = `${executor}:${model.trim() || "default"}`;
  const runnable = system.executors?.some(
    (item) =>
      item.id === executor && item.installed && item.supported !== false,
  );
  return (
    <>
      <section className={cx("settings-section")}>
        <h3 className={cx("heading-with-tip")}>
          {t("服务状态", "Service status")}
          <InfoTip
            label={t("查看服务运行说明", "Service details")}
            content={t(
              "成员直接调用本机安装的 Claude、Codex、Antigravity (agy)、Pi 或 OpenCode CLI，复用你本机已配置的模型与登录认证，网页端不保存密钥。已安装不代表模型连通，可在下方「验证连接」测试。",
              "Members invoke locally installed Claude, Codex, Antigravity (agy), Pi, or OpenCode CLIs using your local model and auth setup; the web UI never stores credentials. Installed does not guarantee connectivity — use Verify connection below.",
            )}
          />
        </h3>
        <p>
          {t(
            "复用本机已安装的 CLI 与登录配置，网页端不保存密钥。",
            "Reuses your local CLIs and login credentials; the web UI stores no keys.",
          )}
        </p>
        <div className={cx("settings-grid")}>
          <div className={cx("settings-card")}>
            <h4>{t("当前生效限制", "Active limits")}</h4>
            <ul>
              {Object.entries(system.limits ?? {})
                .map(
                  ([name, value]) => [name, limitLabel(name, value)] as const,
                )
                .filter(([, label]) => label)
                .map(([name, label]) => (
                  <li key={name}>{label}</li>
                ))}
              <li>
                {t(
                  "超出并发上限自动排队，可随时停止。",
                  "Extra runs queue automatically; stop anytime.",
                )}
              </li>
            </ul>
          </div>
          <div className={cx("settings-card settings-card-wide")}>
            <h4>{t("本机 CLI", "Local CLIs")}</h4>
            <div className={cx("service-executors")}>
              {system.executors?.map((item) => {
                const runnable = item.installed && item.supported !== false;
                return (
                  <div key={item.id} className={cx("service-executor")}>
                    <div className={cx("service-executor-head")}>
                      <strong>{item.id}</strong>
                      <span
                        className={cx(
                          `service-badge ${runnable ? "runnable" : "unavailable"}`,
                        )}
                      >
                        {runnable
                          ? t("可执行", "Ready")
                          : item.installed
                            ? t("不可执行", "Not runnable")
                            : t("未安装", "Not installed")}
                      </span>
                    </div>
                    <p>
                      {item.installed
                        ? t(
                            `已安装 · ${item.version || "版本未知"}`,
                            `Installed · ${item.version || "Unknown version"}`,
                          )
                        : t("未检测到可执行文件", "Executable not found")}
                      {item.adapter
                        ? t(
                            ` · 调用方式 ${item.adapter}`,
                            ` · Adapter ${item.adapter}`,
                          )
                        : ""}
                    </p>
                    <p className={cx("muted")}>
                      {item.installed
                        ? t(
                            `工具隔离 ${
                              item.supported === false
                                ? "不可确认"
                                : item.isolation === "enforced"
                                  ? "探测通过"
                                  : item.isolation === "candidate"
                                    ? "待验证（首次执行前自动探测）"
                                    : "待确认"
                            }`,
                            `Tool isolation: ${
                              item.supported === false
                                ? "unverifiable"
                                : item.isolation === "enforced"
                                  ? "verified"
                                  : item.isolation === "candidate"
                                    ? "probed on first run"
                                    : "pending"
                            }`,
                          )
                        : t(
                            "安装后才可探测工具隔离",
                            "Install to check tool isolation",
                          )}
                      {" · "}
                      {item.protocol === "verified"
                        ? t("连接与模型已验证", "Connection & model verified")
                        : item.installed
                          ? t(
                              "连接未验证（运行时再检查协议）",
                              "Connection unverified (checked at runtime)",
                            )
                          : t("尚未连接", "Not connected")}
                    </p>
                    {item.reason && (
                      <p className={cx("muted")}>
                        {item.supported === false
                          ? t("不支持", "Unsupported")
                          : t("说明", "Note")}
                        {t("：", ": ")}
                        {item.reason}
                      </p>
                    )}
                  </div>
                );
              })}
              {!system.executors?.length && (
                <p className={cx("muted")}>
                  {t("未检测到本机 CLI。", "No local CLIs detected.")}
                </p>
              )}
            </div>
          </div>
          <div className={cx("settings-card")}>
            <h4>{t("在线搜索", "Web search")}</h4>
            <p>
              {statusText[system.search_status] ??
                system.search_status ??
                t("未配置", "Not configured")}
              {system.search_provider ? ` · ${system.search_provider}` : ""}
            </p>
            <p className={cx("muted")}>
              {system.search_status === "configured"
                ? t(
                    "查询会发送给已配置的搜索服务。",
                    "Queries are sent to the configured search provider.",
                  )
                : t(
                    "搜索不可用时仍可读取公开 URL 和本地资料。",
                    "Members can still read public URLs and local files.",
                  )}
            </p>
          </div>
          <div className={cx("settings-card")}>
            <h4>{t("资料目录范围", "Allowed root directories")}</h4>
            <pre className={cx("pre")}>
              {system.roots.join("\n") ||
                t("在各工作空间设置中指定", "Configured per project")}
            </pre>
          </div>
        </div>
      </section>
      {saveSettings && (
        <RuntimePolicyForm
          settings={settings}
          saveSettings={saveSettings}
          setSystem={setSystem}
        />
      )}
      <section className={cx("settings-section")}>
        <h3>{t("验证连接", "Verify connection")}</h3>
        <p>
          {t(
            "发送极短测试请求检查 CLI 连通性，模型留空则测默认模型（可能产生少量用量）。",
            "Send a brief test request to verify connectivity; leave model blank for the CLI default (may use a few tokens).",
          )}
        </p>
        <form
          className={cx("settings-form")}
          onSubmit={(event) => {
            event.preventDefault();
            setVerifying(true);
            setError("");
            void verifyExecutorModel({
              executor,
              model: model.trim() || "default",
            })
              .then(() => getSystem())
              .then(setSystem)
              .catch((error) => setError(errorText(error)))
              .finally(() => setVerifying(false));
          }}
        >
          <div className={cx("settings-fields")}>
            <label>
              {t("验证 CLI", "CLI to verify")}
              <Select
                value={executor}
                onChange={(selected) => {
                  setExecutor(selected);
                  setError("");
                }}
              >
                {(system.executors?.length
                  ? system.executors.map((item) => item.id)
                  : ["claude", "codex", "agy", "pi", "opencode"]
                ).map((id) => (
                  <option key={id} value={id}>
                    {id}
                  </option>
                ))}
              </Select>
            </label>
            <label>
              {t(
                "验证模型（留空使用 CLI 默认）",
                "Model to verify (leave blank for CLI default)",
              )}
              <input
                value={model}
                onChange={(event) => {
                  setModel(event.target.value);
                  setError("");
                }}
                placeholder={t("CLI 默认模型", "CLI default model")}
              />
            </label>
          </div>
          {error && (
            <p role="alert" className={cx("error")}>
              {error}
            </p>
          )}
          {system.verified[key] && (
            <p role="status">
              {t(
                `验证时间：${formatDateTime(system.verified[key])} · 该 CLI 与模型上次已验证`,
                `Verified at: ${formatDateTime(system.verified[key])} · CLI and model verified`,
              )}
            </p>
          )}
          <div className={cx("form-actions")}>
            <button
              type="submit"
              className="cg-pill-btn primary"
              disabled={verifying || !runnable}
            >
              {verifying
                ? t("正在验证…", "Verifying…")
                : t("验证连接", "Verify connection")}
            </button>
          </div>
        </form>
      </section>
      <section className={cx("settings-section")}>
        <h3>{t("锁定", "Lock")}</h3>
        <div className={cx("settings-security")}>
          <p className={cx("muted")}>
            {t(
              "离开时可锁定页面，正在进行的协作会继续运行。",
              "Lock the UI while away; active collaboration runs will continue in the background.",
            )}
          </p>
          <button
            type="button"
            className="cg-pill-btn"
            onClick={() => {
              void lock().catch((error) => setError(errorText(error)));
            }}
          >
            {t("锁定工作空间", "Lock workspace")}
          </button>
        </div>
      </section>
    </>
  );
}
