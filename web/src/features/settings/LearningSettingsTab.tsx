import { useEffect, useState, type FormEvent } from "react";
import type { Agent } from "../../api/client";
import {
  getLearningSettings,
  rebuildLearningIndex,
  testLearningEmbedding,
  updateLearningSettings,
  type LearningSettings,
} from "../../api/learning";
import { ToggleSwitch } from "../../components/ui/ToggleSwitch";
import { t, useLanguage } from "../../lib/i18n";
import { errorText } from "../../lib/presentation";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import settingsStyles from "../../styles/settings.module.css";
import styles from "../../styles/learning.module.css";

const cx = scoped(base, controls, settingsStyles, styles);

type Intensity = "light" | "standard" | "active";

const INTENSITY_OPTIONS: {
  value: Intensity;
  zhLabel: string;
  enLabel: string;
  zhDesc: string;
  enDesc: string;
}[] = [
  {
    value: "light",
    zhLabel: "省",
    enLabel: "Light",
    zhDesc: "低消耗，只沉淀最明确的习惯",
    enDesc: "Minimal usage, saves only clear habits",
  },
  {
    value: "standard",
    zhLabel: "标准",
    enLabel: "Standard",
    zhDesc: "平衡质量与消耗，日常推荐",
    enDesc: "Balanced learning for everyday use",
  },
  {
    value: "active",
    zhLabel: "积极",
    enLabel: "Active",
    zhDesc: "更勤快地归纳偏好与经验",
    enDesc: "Learns preferences more eagerly",
  },
];

export function LearningSettingsTab({
  agents = [],
}: {
  agents?: Agent[];
}) {
  useLanguage();
  const [loaded, setLoaded] = useState<LearningSettings>();
  const [intensity, setIntensity] = useState<Intensity>("standard");
  const [learnerAgentID, setLearnerAgentID] = useState("");
  const [customLimit, setCustomLimit] = useState("");
  const [embEnabled, setEmbEnabled] = useState(false);
  const [embEndpoint, setEmbEndpoint] = useState("");
  const [embModel, setEmbModel] = useState("");
  const [embAPIKey, setEmbAPIKey] = useState("");
  const [clearAPIKey, setClearAPIKey] = useState(false);
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [testing, setTesting] = useState(false);
  const [rebuilding, setRebuilding] = useState(false);
  const [error, setError] = useState("");
  const [statusMsg, setStatusMsg] = useState("");
  const [testResult, setTestResult] = useState("");

  useEffect(() => {
    let live = true;
    getLearningSettings()
      .then((res) => {
        if (!live) return;
        setLoaded(res);
        setIntensity(
          res.intensity === "light" || res.intensity === "active"
            ? res.intensity
            : "standard",
        );
        setLearnerAgentID(res.learner_agent_id ?? "");
        setCustomLimit(
          res.custom_daily_token_limit && res.custom_daily_token_limit > 0
            ? String(res.custom_daily_token_limit)
            : "",
        );
        setEmbEnabled(!!res.embedding?.enabled);
        setEmbEndpoint(res.embedding?.endpoint ?? "");
        setEmbModel(res.embedding?.model ?? "");
        setLoading(false);
      })
      .catch((failure) => {
        if (!live) return;
        setError(errorText(failure));
        setLoading(false);
      });
    return () => {
      live = false;
    };
  }, []);

  const enabledAgents = agents.filter((a) => !a.disabled);

  const save = (event: FormEvent) => {
    event.preventDefault();
    if (saving) return;
    const parsedLimit = customLimit.trim() ? Number.parseInt(customLimit.trim(), 10) : 0;
    if (Number.isNaN(parsedLimit) || parsedLimit < 0) {
      setError(t("自定义每日上限必须是非负整数。", "Custom daily limit must be a non-negative integer."));
      return;
    }
    setSaving(true);
    setError("");
    setStatusMsg("");
    void updateLearningSettings({
      intensity,
      learner_agent_id: learnerAgentID,
      custom_daily_token_limit: parsedLimit,
      embedding: {
        enabled: embEnabled,
        endpoint: embEndpoint.trim(),
        model: embModel.trim(),
        ...(embAPIKey.trim() ? { api_key: embAPIKey.trim() } : {}),
        ...(clearAPIKey ? { clear_api_key: true } : {}),
      },
    })
      .then((res) => {
        setLoaded(res);
        setEmbAPIKey("");
        setClearAPIKey(false);
        setStatusMsg(t("学习设置已保存。", "Learning settings saved."));
      })
      .catch((failure) => setError(errorText(failure)))
      .finally(() => setSaving(false));
  };

  const runEmbeddingTest = () => {
    if (testing) return;
    setTesting(true);
    setTestResult("");
    setError("");
    void testLearningEmbedding({
      endpoint: embEndpoint.trim(),
      model: embModel.trim(),
      ...(embAPIKey.trim() ? { api_key: embAPIKey.trim() } : {}),
    })
      .then((reply) => {
        if (reply.ok) {
          setTestResult(
            t(
              `连接成功（维度 ${reply.dim ?? "-"}，耗时 ${reply.latency_ms} ms）`,
              `Connected (dim ${reply.dim ?? "-"}, ${reply.latency_ms} ms)`,
            ),
          );
        } else {
          setTestResult(
            t(
              `未连上，已自动使用本地关键词检索：${reply.error || "不可达"}`,
              `Unreachable, falling back to local search: ${reply.error || "unreachable"}`,
            ),
          );
        }
      })
      .catch((failure) => setError(errorText(failure)))
      .finally(() => setTesting(false));
  };

  if (loading) {
    return (
      <section className={cx("settings-section")}>
        <h3>{t("学习", "Learning")}</h3>
        <p className={cx("muted")}>{t("正在加载…", "Loading…")}</p>
      </section>
    );
  }

  return (
    <form className={cx("settings-form")} onSubmit={save}>
      <section className={cx("settings-section")}>
        <h3>{t("学习", "Learning")}</h3>
        <p>
          {t(
            "平时干活时，系统会在空闲间隙悄悄记住你的习惯，默认跨所有项目生效。",
            "During idle moments, Cocogem quietly remembers your habits across all projects.",
          )}
        </p>

        <div className={cx("field")}>
          <label>{t("学习力度", "Learning intensity")}</label>
          <div className={cx("intensityGrid")} role="radiogroup" aria-label={t("学习力度", "Learning intensity")}>
            {INTENSITY_OPTIONS.map((opt) => {
              const active = intensity === opt.value;
              return (
                <button
                  key={opt.value}
                  type="button"
                  role="radio"
                  aria-checked={active}
                  className={cx("intensityCard", active && "intensityCardActive")}
                  onClick={() => {
                    setIntensity(opt.value);
                    setStatusMsg("");
                  }}
                >
                  <strong>{t(opt.zhLabel, opt.enLabel)}</strong>
                  <span>{t(opt.zhDesc, opt.enDesc)}</span>
                </button>
              );
            })}
          </div>
        </div>

        <div className={cx("field")}>
          <label htmlFor="learner-agent-select">
            {t("负责学习的成员", "Member for background learning")}
          </label>
          <select
            id="learner-agent-select"
            value={learnerAgentID}
            onChange={(e) => {
              setLearnerAgentID(e.currentTarget.value);
              setStatusMsg("");
            }}
          >
            <option value="">{t("自动选择（优先轻量成员）", "Auto-select (prefer lighter member)")}</option>
            {enabledAgents.map((agent) => (
              <option key={agent.id} value={agent.id}>
                {agent.display_name} (@{agent.handle})
              </option>
            ))}
          </select>
        </div>

        <details className={cx("advancedBlock")}>
          <summary>
            {t("高级（预算上限与外部语义检索）", "Advanced (budget override & external embeddings)")}
          </summary>
          <div className={cx("advancedBody")}>
            <div className={cx("field")}>
              <label htmlFor="learning-custom-limit">
                {t("自定义每日 Token 上限（留空或填 0 跟随力度预设）", "Custom daily token limit (0 or blank uses preset)")}
              </label>
              <input
                id="learning-custom-limit"
                type="number"
                min={0}
                step={10000}
                value={customLimit}
                placeholder="0"
                onChange={(e) => setCustomLimit(e.currentTarget.value)}
              />
            </div>

            <div className={cx("settings-toggle-row")}>
              <div className={cx("settings-toggle-copy")}>
                <strong>{t("外部语义检索（Embedding）", "External semantic embeddings")}</strong>
                <p className={cx("muted")}>
                  {t(
                    "兼容 Ollama / OpenAI 的 /v1/embeddings。未开启或连接失败时自动降级为本地关键词检索。",
                    "Compatible with Ollama / OpenAI /v1/embeddings. Falls back to local search on failure.",
                  )}
                </p>
              </div>
              <ToggleSwitch
                checked={embEnabled}
                ariaLabel={t("启用外部语义检索", "Enable external embeddings")}
                onChange={(checked) => setEmbEnabled(checked)}
              />
            </div>

            <div className={cx("field")}>
              <label htmlFor="learning-emb-endpoint">{t("接口地址", "Endpoint URL")}</label>
              <input
                id="learning-emb-endpoint"
                type="url"
                value={embEndpoint}
                placeholder="http://127.0.0.1:11434/v1/embeddings"
                onChange={(e) => setEmbEndpoint(e.currentTarget.value)}
              />
            </div>

            <div className={cx("field")}>
              <label htmlFor="learning-emb-model">{t("模型名", "Model name")}</label>
              <input
                id="learning-emb-model"
                type="text"
                value={embModel}
                placeholder="bge-m3"
                onChange={(e) => setEmbModel(e.currentTarget.value)}
              />
            </div>

            <div className={cx("field")}>
              <label htmlFor="learning-emb-key">
                {t("API Key（可选）", "API key (optional)")}
                {loaded?.embedding?.has_api_key && !clearAPIKey
                  ? t(" · 已配置", " · configured")
                  : ""}
              </label>
              <input
                id="learning-emb-key"
                type="password"
                autoComplete="off"
                value={embAPIKey}
                placeholder={
                  loaded?.embedding?.has_api_key
                    ? t("留空保留当前密钥", "Leave blank to keep existing key")
                    : ""
                }
                onChange={(e) => {
                  setEmbAPIKey(e.currentTarget.value);
                  if (e.currentTarget.value) setClearAPIKey(false);
                }}
              />
              {loaded?.embedding?.has_api_key && !clearAPIKey && (
                <div>
                  <button
                    type="button"
                    className={cx("ghost small")}
                    onClick={() => {
                      setClearAPIKey(true);
                      setEmbAPIKey("");
                    }}
                  >
                    {t("清除已保存密钥", "Clear saved key")}
                  </button>
                </div>
              )}
            </div>

            <div className={cx("rowActions")}>
              <button
                type="button"
                disabled={testing || !embEndpoint.trim() || !embModel.trim()}
                onClick={runEmbeddingTest}
              >
                {testing ? t("测试中…", "Testing…") : t("测试连接", "Test connection")}
              </button>
              <button
                type="button"
                className={cx("ghost")}
                disabled={rebuilding}
                onClick={() => {
                  setRebuilding(true);
                  setStatusMsg("");
                  void rebuildLearningIndex()
                    .then(() => setStatusMsg(t("已重建本地索引。", "Local index rebuilt.")))
                    .catch((failure) => setError(errorText(failure)))
                    .finally(() => setRebuilding(false));
                }}
              >
                {rebuilding ? t("重建中…", "Rebuilding…") : t("重建本地索引", "Rebuild local index")}
              </button>
            </div>
            {testResult && <p role="status">{testResult}</p>}
          </div>
        </details>

        {error && (
          <p role="alert" className={cx("error")}>
            {error}
          </p>
        )}
        {statusMsg && <p role="status">{statusMsg}</p>}

        <div className={cx("form-actions")}>
          <button type="submit" className={cx("primary")} disabled={saving}>
            {saving ? t("保存中…", "Saving…") : t("保存", "Save")}
          </button>
        </div>
      </section>
    </form>
  );
}
