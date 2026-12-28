import { useEffect, useState, type CSSProperties, type FormEvent } from "react";
import type { Agent } from "../../api/client";
import {
  getLearningSettings,
  rebuildLearningIndex,
  testLearningEmbedding,
  updateLearningSettings,
  type LearningSettings,
} from "../../api/learning";
import { Select } from "../../components/ui/Select";
import { ToggleSwitch } from "../../components/ui/ToggleSwitch";
import { t, useLanguage } from "../../lib/i18n";
import { errorText } from "../../lib/presentation";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import settingsStyles from "../../styles/settings.module.css";
import styles from "../../styles/learning.module.css";

const cx = scoped(base, controls, settingsStyles, styles);

const DEFAULT_CUSTOM_LIMIT = 2_000_000;

function formatTokenCount(tokens: number): string {
  if (!Number.isFinite(tokens) || tokens <= 0) return "";
  if (tokens >= 100_000_000) {
    return t(
      `${(tokens / 100_000_000).toFixed(tokens % 100_000_000 === 0 ? 0 : 1)} 亿 Tokens`,
      `${(tokens / 100_000_000).toFixed(1)}00M Tokens`,
    );
  }
  if (tokens >= 10_000) {
    const wan = tokens / 10_000;
    return t(
      `${Number.isInteger(wan) ? wan : wan.toFixed(1)} 万 Tokens`,
      `${(tokens / 1_000).toLocaleString()}k Tokens`,
    );
  }
  return `${tokens.toLocaleString()} Tokens`;
}

export function LearningSettingsTab({ agents = [] }: { agents?: Agent[] }) {
  useLanguage();
  const [loaded, setLoaded] = useState<LearningSettings>();
  const [autoLearning, setAutoLearning] = useState(true);
  const [limitEnabled, setLimitEnabled] = useState(false);
  const [dailyLimit, setDailyLimit] = useState(String(DEFAULT_CUSTOM_LIMIT));
  const [learnerAgentID, setLearnerAgentID] = useState("");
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
        setAutoLearning(!res.auto_learning_disabled);
        const cap = res.daily_token_limit ?? 0;
        if (cap > 0) {
          setLimitEnabled(true);
          setDailyLimit(String(cap));
        } else {
          setLimitEnabled(false);
          setDailyLimit(String(DEFAULT_CUSTOM_LIMIT));
        }
        setLearnerAgentID(res.learner_agent_id ?? "");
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
  const parsedPreview = Number.parseInt(dailyLimit.trim(), 10);

  const save = (event: FormEvent) => {
    event.preventDefault();
    if (saving || !loaded) return;
    let nextLimit = 0;
    if (limitEnabled) {
      const parsed = Number.parseInt(dailyLimit.trim(), 10);
      if (Number.isNaN(parsed) || parsed <= 0 || parsed > 1_000_000_000) {
        setError(
          t(
            "每日 Token 上限必须是 1 到 1,000,000,000 之间的整数。",
            "Daily token limit must be an integer between 1 and 1,000,000,000.",
          ),
        );
        return;
      }
      nextLimit = parsed;
    }
    setSaving(true);
    setError("");
    setStatusMsg("");
    void updateLearningSettings({
      ...(!loaded.auto_learning_disabled === autoLearning
        ? {}
        : { auto_learning_disabled: !autoLearning }),
      daily_token_limit: nextLimit,
      learner_agent_id: learnerAgentID,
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
        setAutoLearning(!res.auto_learning_disabled);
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
        <p className={cx("muted")}>{t("正在加载…", "Loading…")}</p>
      </section>
    );
  }

  return (
    <form className={cx("settings-form")} onSubmit={save}>
      <section className={cx("settings-section")}>
        <h3>{t("后台学习", "Background learning")}</h3>
        <div className={settingsStyles.deliveryOption}>
          <span>{t("自动学习", "Learn automatically")}</span>
          <ToggleSwitch
            ariaLabel={t("自动学习", "Learn automatically")}
            checked={autoLearning}
            disabled={!loaded || saving}
            onChange={(checked) => {
              setAutoLearning(checked);
              setStatusMsg("");
            }}
          />
        </div>
        <p>
          {t(
            "空闲时从反馈中学习。关闭后只处理你明确要求记住的内容，已保存的记忆仍可使用。",
            "Learn from feedback while idle. When off, only explicit requests to remember things are processed. Saved memories remain available.",
          )}
        </p>
        <div className={cx("field")}>
          <label htmlFor="learner-agent-select">
            {t("负责学习的成员", "Member for background learning")}
          </label>
          <Select
            id="learner-agent-select"
            aria-label={t("负责学习的成员", "Member for background learning")}
            value={learnerAgentID}
            onChange={(selected) => {
              setLearnerAgentID(selected);
              setStatusMsg("");
            }}
          >
            <option value="">
              {t(
                "自动选择（优先轻量成员）",
                "Auto-select (prefer lighter member)",
              )}
            </option>
            {enabledAgents.map((agent) => (
              <option key={agent.id} value={agent.id}>
                {agent.display_name} (@{agent.handle})
              </option>
            ))}
          </Select>
        </div>

        <div className={cx("field")}>
          <label>{t("每日 Token 上限", "Daily token limit")}</label>
          <div
            className={cx("intensityGrid")}
            role="radiogroup"
            aria-label={t("每日 Token 上限", "Daily token limit")}
          >
            <button
              type="button"
              role="radio"
              aria-checked={!limitEnabled}
              className={cx(
                "intensityCard",
                !limitEnabled && "intensityCardActive",
              )}
              onClick={() => {
                setLimitEnabled(false);
                setError("");
                setStatusMsg("");
              }}
            >
              <strong>{t("不限制（默认）", "Unlimited (default)")}</strong>
              <span>
                {t(
                  "不设每日硬上限，仅在空闲时后台学习，额度紧张时自动暂停。",
                  "No daily hard cap; learns when idle and pauses automatically on quota pressure.",
                )}
              </span>
            </button>
            <button
              type="button"
              role="radio"
              aria-checked={limitEnabled}
              className={cx(
                "intensityCard",
                limitEnabled && "intensityCardActive",
              )}
              onClick={() => {
                setLimitEnabled(true);
                setError("");
                setStatusMsg("");
              }}
            >
              <strong>{t("限制每日上限", "Set daily cap")}</strong>
              <span>
                {t(
                  "按当日学习消耗的输入 + 输出 Token 设硬上限，满额后当日暂停、次日自动恢复。",
                  "Caps daily input + output learning tokens; pauses until the next day when reached.",
                )}
              </span>
            </button>
          </div>

          {limitEnabled && (
            <div className={cx("field")}>
              <label htmlFor="learning-daily-limit">
                {t("每日上限（Tokens）", "Daily cap (Tokens)")}
              </label>
              {(() => {
                const sliderMin = 50_000;
                const safeVal =
                  Number.isFinite(parsedPreview) && parsedPreview > 0
                    ? parsedPreview
                    : DEFAULT_CUSTOM_LIMIT;
                const sliderMax = Math.min(
                  1_000_000_000,
                  Math.max(10_000_000, safeVal),
                );
                const clampedVal = Math.min(
                  sliderMax,
                  Math.max(sliderMin, safeVal),
                );
                const sliderPct = Math.min(
                  100,
                  Math.max(
                    0,
                    ((clampedVal - sliderMin) / (sliderMax - sliderMin)) * 100,
                  ),
                );
                return (
                  <div className={cx("dailyCapRow")}>
                    <input
                      type="range"
                      className="cg-range"
                      aria-label={t(
                        "调整每日 Token 上限滑块",
                        "Adjust daily token cap slider",
                      )}
                      min={sliderMin}
                      max={sliderMax}
                      step={50_000}
                      value={clampedVal}
                      style={
                        {
                          "--pct": `${sliderPct}%`,
                          "--range-accent": "var(--prism-jade)",
                        } as CSSProperties
                      }
                      onChange={(e) => {
                        setDailyLimit(e.currentTarget.value);
                        setError("");
                        setStatusMsg("");
                      }}
                    />
                    <input
                      id="learning-daily-limit"
                      type="number"
                      min={1}
                      max={1_000_000_000}
                      step={1}
                      value={dailyLimit}
                      onChange={(e) => {
                        setDailyLimit(e.currentTarget.value);
                        setError("");
                        setStatusMsg("");
                      }}
                    />
                  </div>
                );
              })()}
              <p className={cx("muted")}>
                {parsedPreview > 0
                  ? t(
                      `当前设为约 ${formatTokenCount(parsedPreview)}；仅统计后台学习的输入 + 输出 Token。`,
                      `About ${formatTokenCount(parsedPreview)}; counts background learning input + output tokens only.`,
                    )
                  : t(
                      "仅统计后台学习的输入 + 输出 Token。",
                      "Counts background learning input + output tokens only.",
                    )}
              </p>
            </div>
          )}
        </div>

        <details className={cx("advancedBlock")}>
          <summary>
            {t(
              "高级（外部语义检索与索引维护）",
              "Advanced (external embeddings & index maintenance)",
            )}
          </summary>
          <div className={cx("advancedBody")}>
            <div className={cx("settings-toggle-row")}>
              <div className={cx("settings-toggle-copy")}>
                <strong>
                  {t(
                    "外部语义检索（Embedding）",
                    "External semantic embeddings",
                  )}
                </strong>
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
              <label htmlFor="learning-emb-endpoint">
                {t("接口地址", "Endpoint URL")}
              </label>
              <input
                id="learning-emb-endpoint"
                type="url"
                value={embEndpoint}
                placeholder="http://127.0.0.1:11434/v1/embeddings"
                onChange={(e) => setEmbEndpoint(e.currentTarget.value)}
              />
            </div>

            <div className={cx("field")}>
              <label htmlFor="learning-emb-model">
                {t("模型名", "Model name")}
              </label>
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
                className="cg-pill-btn"
                disabled={testing || !embEndpoint.trim() || !embModel.trim()}
                onClick={runEmbeddingTest}
              >
                {testing
                  ? t("测试中…", "Testing…")
                  : t("测试连接", "Test connection")}
              </button>
              <button
                type="button"
                className="cg-pill-btn"
                disabled={rebuilding}
                onClick={() => {
                  setRebuilding(true);
                  setStatusMsg("");
                  void rebuildLearningIndex()
                    .then(() =>
                      setStatusMsg(
                        t("已重建本地索引。", "Local index rebuilt."),
                      ),
                    )
                    .catch((failure) => setError(errorText(failure)))
                    .finally(() => setRebuilding(false));
                }}
              >
                {rebuilding
                  ? t("重建中…", "Rebuilding…")
                  : t("重建本地索引", "Rebuild local index")}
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
          <button
            type="submit"
            className="cg-pill-btn primary"
            disabled={saving || !loaded}
          >
            {saving ? t("保存中…", "Saving…") : t("保存", "Save")}
          </button>
        </div>
      </section>
    </form>
  );
}
