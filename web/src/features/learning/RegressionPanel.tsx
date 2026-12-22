import { useCallback, useEffect, useState } from "react";
import type { Agent } from "../../api/client";
import {
  addEvalCase,
  cancelEvalBatch,
  createEvalSuite,
  listEvalBatches,
  listEvalSuites,
  startEvalBatch,
  type EvalBatch,
  type EvalSuite,
} from "../../api/learning";
import { Select } from "../../components/ui/Select";
import { t } from "../../lib/i18n";
import { errorText, formatDateTime } from "../../lib/presentation";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import styles from "../../styles/learning.module.css";
import { BatchComparison } from "./BatchComparison";

const cx = scoped(base, controls, styles);

function batchBadgeClass(state: string) {
  switch (state) {
    case "succeeded":
      return "badgeOk";
    case "running":
    case "queued":
      return "badgeInfo";
    case "incomplete":
    case "canceled":
      return "badgeWarn";
    case "failed":
      return "badgeBad";
    default:
      return "";
  }
}

export function RegressionPanel({
  workspaceID,
  members,
}: {
  workspaceID: string;
  members: Pick<Agent, "id" | "display_name">[];
}) {
  const [suites, setSuites] = useState<EvalSuite[]>([]);
  const [batches, setBatches] = useState<EvalBatch[]>([]);
  const [selectedSuiteID, setSelectedSuiteID] = useState("");
  const [selectedMemberID, setSelectedMemberID] = useState(members[0]?.id ?? "");
  const [suiteName, setSuiteName] = useState("");
  const [caseTitle, setCaseTitle] = useState("");
  const [caseGoal, setCaseGoal] = useState("");
  const [graderKind, setGraderKind] = useState<"artifact_match" | "go_test">(
    "artifact_match",
  );
  const [requiredText, setRequiredText] = useState("");
  const [testPattern, setTestPattern] = useState("");
  const [batchLabel, setBatchLabel] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  const load = useCallback(async () => {
    try {
      const [suiteList, batchList] = await Promise.all([
        listEvalSuites(workspaceID),
        listEvalBatches(workspaceID),
      ]);
      const nextSuites = suiteList.items ?? [];
      setSuites(nextSuites);
      setBatches(batchList.items ?? []);
      setSelectedSuiteID((prev) =>
        prev && nextSuites.some((s) => s.id === prev)
          ? prev
          : (nextSuites[0]?.id ?? ""),
      );
    } catch (err) {
      setError(errorText(err));
    }
  }, [workspaceID]);

  useEffect(() => {
    void load();
  }, [load]);

  useEffect(() => {
    if (!selectedMemberID && members[0]?.id) {
      setSelectedMemberID(members[0].id);
    }
  }, [members, selectedMemberID]);

  const hasActiveBatch = batches.some(
    (b) => b.state === "queued" || b.state === "running",
  );
  useEffect(() => {
    if (!hasActiveBatch) return;
    const timer = window.setInterval(() => void load(), 1500);
    return () => window.clearInterval(timer);
  }, [hasActiveBatch, load]);

  async function handleCreateSuite() {
    if (!suiteName.trim() || busy) return;
    setBusy(true);
    setError("");
    try {
      const created = await createEvalSuite(workspaceID, suiteName.trim());
      setSuiteName("");
      setSelectedSuiteID(created.id);
      await load();
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleAddCase() {
    if (!selectedSuiteID || !caseTitle.trim() || !caseGoal.trim() || busy) return;
    setBusy(true);
    setError("");
    try {
      const grader =
        graderKind === "go_test"
          ? { kind: "go_test", test_pattern: testPattern.trim() }
          : {
              kind: "artifact_match",
              required_substrings: requiredText
                .split(",")
                .map((s) => s.trim())
                .filter(Boolean),
            };
      await addEvalCase(selectedSuiteID, {
        title: caseTitle.trim(),
        goal: caseGoal.trim(),
        grader,
      });
      setCaseTitle("");
      setCaseGoal("");
      setRequiredText("");
      setTestPattern("");
      await load();
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleStartBatch() {
    if (!selectedSuiteID || busy) return;
    const submittedLabel = batchLabel.trim();
    setBusy(true);
    setError("");
    try {
      await startEvalBatch(workspaceID, {
        request_id: crypto.randomUUID(),
        suite_id: selectedSuiteID,
        profile_id: selectedMemberID || undefined,
        label: submittedLabel || undefined,
      });
      setBatchLabel((prev) => (prev.trim() === submittedLabel ? "" : prev));
      await load();
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleCancelBatch(id: string) {
    setError("");
    try {
      await cancelEvalBatch(id);
      await load();
    } catch (err) {
      setError(errorText(err));
    }
  }

  const activeSuite = suites.find((s) => s.id === selectedSuiteID);

  return (
    <div className={cx("section")}>
      {error && (
        <p className={cx("error")} role="alert">
          {error}
        </p>
      )}

      <div className={cx("gridTwo")}>
        <section className={cx("card")}>
          <h3 className={cx("cardTitle")}>{t("回归套件", "Regression Suites")}</h3>
          <div className={cx("row")}>
            <div className={cx("field")} style={{ flex: 1 }}>
              <input
                aria-label={t("新建套件名称", "New suite name")}
                value={suiteName}
                onChange={(e) => setSuiteName(e.target.value)}
                placeholder={t("输入套件名称…", "Suite name…")}
              />
            </div>
            <button
              type="button"
              className={cx("primary")}
              disabled={busy || !suiteName.trim()}
              onClick={() => void handleCreateSuite()}
            >
              {t("创建套件", "Create suite")}
            </button>
          </div>
          {suites.length > 0 && (
            <div className={cx("field")}>
              <label>{t("当前套件", "Active suite")}</label>
              <Select
                aria-label={t("当前套件", "Active suite")}
                value={selectedSuiteID}
                onChange={setSelectedSuiteID}
              >
                {suites.map((s) => (
                  <option key={s.id} value={s.id}>
                    {`${s.name} (v${s.version} · ${s.cases.length})`}
                  </option>
                ))}
              </Select>
            </div>
          )}
          {activeSuite && (
            <p className={cx("muted")}>
              {t("快照摘要：", "Digest: ")}
              {activeSuite.digest.slice(0, 14)} · {activeSuite.cases.length}{" "}
              {t("个用例", "cases")}
            </p>
          )}
        </section>

        <section className={cx("card")}>
          <h3 className={cx("cardTitle")}>{t("运行隔离批次", "Run Isolated Batch")}</h3>
          <div className={cx("field")}>
            <label>{t("执行成员", "Member profile")}</label>
            <Select
              aria-label={t("执行成员", "Member profile")}
              value={selectedMemberID}
              onChange={setSelectedMemberID}
            >
              {members.map((m) => (
                <option key={m.id} value={m.id}>
                  {m.display_name}
                </option>
              ))}
            </Select>
          </div>
          <div className={cx("field")}>
            <label>{t("批次标签（可选）", "Batch label (optional)")}</label>
            <input
              aria-label={t("批次标签", "Batch label")}
              value={batchLabel}
              onChange={(e) => setBatchLabel(e.target.value)}
              placeholder={t("例如 baseline / candidate", "e.g. baseline / candidate")}
            />
          </div>
          <div className={cx("row")}>
            <button
              type="button"
              className={cx("primary")}
              disabled={busy || !activeSuite || activeSuite.cases.length === 0 || hasActiveBatch}
              onClick={() => void handleStartBatch()}
            >
              {t("运行回归批次", "Run regression batch")}
            </button>
          </div>
        </section>
      </div>

      {activeSuite && (
        <section className={cx("card")}>
          <h3 className={cx("cardTitle")}>{t("新增回归用例", "Add Regression Case")}</h3>
          <div className={cx("gridTwo")}>
            <div className={cx("field")}>
              <label>{t("用例标题", "Case title")}</label>
              <input
                aria-label={t("用例标题", "Case title")}
                value={caseTitle}
                onChange={(e) => setCaseTitle(e.target.value)}
                placeholder={t("例如 CSV UTF-8 BOM 导出", "e.g. CSV UTF-8 BOM export")}
              />
            </div>
            <div className={cx("field")}>
              <label>{t("断言方式", "Grader type")}</label>
              <Select
                aria-label={t("断言方式", "Grader type")}
                value={graderKind}
                onChange={(v) => setGraderKind(v as "artifact_match" | "go_test")}
              >
                <option value="artifact_match">{t("产物/回复包含断言", "Artifact / output match")}</option>
                <option value="go_test">{t("Go 单元测试", "Go unit test")}</option>
              </Select>
            </div>
          </div>
          <div className={cx("field")}>
            <label>{t("任务目标", "Case goal")}</label>
            <textarea
              rows={2}
              aria-label={t("任务目标", "Case goal")}
              value={caseGoal}
              onChange={(e) => setCaseGoal(e.target.value)}
              placeholder={t("描述要在隔离沙箱中执行的回归任务…", "Describe the regression task to run in isolation…")}
            />
          </div>
          {graderKind === "go_test" ? (
            <div className={cx("field")}>
              <label>{t("测试函数正则（go test -run）", "Test pattern (go test -run)")}</label>
              <input
                aria-label={t("测试函数正则", "Test pattern")}
                value={testPattern}
                onChange={(e) => setTestPattern(e.target.value)}
                placeholder="^TestExport$"
              />
            </div>
          ) : (
            <div className={cx("field")}>
              <label>{t("必须包含的文本（逗号分隔）", "Required substrings (comma-separated)")}</label>
              <input
                aria-label={t("必须包含的文本", "Required substrings")}
                value={requiredText}
                onChange={(e) => setRequiredText(e.target.value)}
                placeholder="EVAL_PASS_UTF8_BOM"
              />
            </div>
          )}
          <div className={cx("row")}>
            <button
              type="button"
              disabled={
                busy ||
                !caseTitle.trim() ||
                !caseGoal.trim() ||
                (graderKind === "artifact_match" && !requiredText.trim())
              }
              onClick={() => void handleAddCase()}
            >
              {t("加入当前套件", "Add case to suite")}
            </button>
          </div>
        </section>
      )}

      <BatchComparison batches={batches} />

      <div className={cx("sectionHead")}>
        <h2>{t("回归批次记录", "Regression Batches")}</h2>
        <button type="button" onClick={() => void load()}>
          {t("刷新", "Refresh")}
        </button>
      </div>

      {batches.length === 0 ? (
        <div className={cx("empty")}>
          {t("尚未运行过回归批次。", "No regression batches run yet.")}
        </div>
      ) : (
        batches.map((batch) => (
          <article key={batch.id} className={cx("card")}>
            <div className={cx("cardHead")}>
              <div className={cx("row")}>
                <h3 className={cx("cardTitle")}>
                  {batch.label || batch.id.slice(0, 8)}
                </h3>
                <span className={cx("badge", batchBadgeClass(batch.state))}>
                  {batch.state}
                </span>
                <span className={cx("muted")}>
                  {batch.passed}/{batch.total} {t("通过", "passed")} · {batch.total_tokens} tokens · {batch.total_wall_ms} ms · {t("返工", "rework")} {batch.total_rework}
                </span>
              </div>
              <div className={cx("row")}>
                <span className={cx("muted")}>{formatDateTime(batch.created_at)}</span>
                {(batch.state === "queued" || batch.state === "running") && (
                  <button type="button" onClick={() => void handleCancelBatch(batch.id)}>
                    {t("取消", "Cancel")}
                  </button>
                )}
              </div>
            </div>
            <div className={cx("tableWrap")}>
              <table className={cx("table")}>
                <thead>
                  <tr>
                    <th>{t("用例", "Case")}</th>
                    <th>{t("状态", "Status")}</th>
                    <th>{t("返工", "Rework")}</th>
                    <th>Tokens</th>
                    <th>{t("耗时", "Wall ms")}</th>
                    <th>{t("说明", "Reason")}</th>
                  </tr>
                </thead>
                <tbody>
                  {batch.assignments.map((a) => (
                    <tr key={a.case_id}>
                      <td>{a.case_title}</td>
                      <td>
                        <span
                          className={cx(
                            "badge",
                            a.status === "passed"
                              ? "badgeOk"
                              : a.status === "failed" ||
                                  a.status === "grader_error" ||
                                  a.status === "environment_error"
                                ? "badgeBad"
                                : a.status === "interrupted" ||
                                    a.status === "canceled"
                                  ? "badgeWarn"
                                  : "badgeInfo",
                          )}
                        >
                          {a.status}
                        </span>
                      </td>
                      <td>{a.rework_count}</td>
                      <td>{a.total_tokens}</td>
                      <td>{a.wall_ms}</td>
                      <td>{a.reason || a.output_preview || "—"}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </article>
        ))
      )}
    </div>
  );
}
