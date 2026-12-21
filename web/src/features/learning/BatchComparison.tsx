import { useEffect, useState } from "react";
import {
  compareEvalBatches,
  type EvalBatch,
  type EvalBatchComparison,
} from "../../api/learning";
import { Select } from "../../components/ui/Select";
import { t } from "../../lib/i18n";
import { errorText } from "../../lib/presentation";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import styles from "../../styles/learning.module.css";

const cx = scoped(base, controls, styles);

function formatDelta(value: number, suffix = "") {
  if (value > 0) return `+${value}${suffix}`;
  return `${value}${suffix}`;
}

export function BatchComparison({ batches }: { batches: EvalBatch[] }) {
  const completed = batches.filter(
    (b) => b.state === "succeeded" || b.state === "failed" || b.state === "incomplete",
  );
  const [baselineID, setBaselineID] = useState("");
  const [candidateID, setCandidateID] = useState("");
  const [result, setResult] = useState<EvalBatchComparison>();
  const [error, setError] = useState("");

  useEffect(() => {
    if (completed.length >= 2 && !baselineID && !candidateID) {
      setCandidateID(completed[0].id);
      const match = completed.find(
        (b) => b.id !== completed[0].id && b.suite_digest === completed[0].suite_digest,
      );
      if (match) setBaselineID(match.id);
    }
  }, [completed, baselineID, candidateID]);

  async function runCompare() {
    if (!baselineID || !candidateID) return;
    setError("");
    try {
      const data = await compareEvalBatches(baselineID, candidateID);
      setResult(data);
    } catch (err) {
      setResult(undefined);
      setError(errorText(err));
    }
  }

  if (completed.length < 2) {
    return null;
  }

  return (
    <section className={cx("card")} aria-label={t("批次对比", "Batch comparison")}>
      <div className={cx("cardHead")}>
        <h3 className={cx("cardTitle")}>{t("并排批次对比", "Side-by-side comparison")}</h3>
      </div>
      <div className={cx("gridTwo")}>
        <div className={cx("field")}>
          <label>{t("基线批次", "Baseline batch")}</label>
          <Select
            aria-label={t("基线批次", "Baseline batch")}
            value={baselineID}
            onChange={(value) => {
              setBaselineID(value);
              setResult(undefined);
            }}
          >
            <option value="">{t("选择基线批次", "Select baseline")}</option>
            {completed.map((b) => (
              <option key={b.id} value={b.id}>
                {(b.label || b.id.slice(0, 8)) + ` (${b.passed}/${b.total})`}
              </option>
            ))}
          </Select>
        </div>
        <div className={cx("field")}>
          <label>{t("候选批次", "Candidate batch")}</label>
          <Select
            aria-label={t("候选批次", "Candidate batch")}
            value={candidateID}
            onChange={(value) => {
              setCandidateID(value);
              setResult(undefined);
            }}
          >
            <option value="">{t("选择候选批次", "Select candidate")}</option>
            {completed.map((b) => (
              <option key={b.id} value={b.id}>
                {(b.label || b.id.slice(0, 8)) + ` (${b.passed}/${b.total})`}
              </option>
            ))}
          </Select>
        </div>
      </div>
      <div className={cx("row")}>
        <button
          type="button"
          className={cx("primary")}
          disabled={!baselineID || !candidateID || baselineID === candidateID}
          onClick={() => void runCompare()}
        >
          {t("对比两批结果", "Compare batches")}
        </button>
      </div>
      {error && (
        <p className={cx("error")} role="alert">
          {error}
        </p>
      )}
      {result && (
        <div className={cx("section")}>
          <div className={cx("deltaGrid")}>
            <div className={cx("deltaCard")}>
              <span>{t("通过变化", "Pass delta")}</span>
              <strong>{formatDelta(result.delta_passed)}</strong>
            </div>
            <div className={cx("deltaCard")}>
              <span>{t("改进 / 回归", "Improved / Regressed")}</span>
              <strong>
                {result.improvements} / {result.regressions}
              </strong>
            </div>
            <div className={cx("deltaCard")}>
              <span>{t("Token 变化", "Token delta")}</span>
              <strong>{formatDelta(result.delta_tokens)}</strong>
            </div>
            <div className={cx("deltaCard")}>
              <span>{t("耗时变化", "Wall time delta")}</span>
              <strong>{formatDelta(result.delta_wall_ms, " ms")}</strong>
            </div>
          </div>
          <div className={cx("tableWrap")}>
            <table className={cx("table")}>
              <thead>
                <tr>
                  <th>{t("用例", "Case")}</th>
                  <th>{t("基线", "Baseline")}</th>
                  <th>{t("候选", "Candidate")}</th>
                  <th>{t("结论", "Verdict")}</th>
                  <th>{t("Token 差值", "Token Δ")}</th>
                </tr>
              </thead>
              <tbody>
                {result.per_case.map((row) => (
                  <tr key={row.case_id}>
                    <td>{row.case_title}</td>
                    <td>{row.baseline_status}</td>
                    <td>{row.candidate_status}</td>
                    <td>
                      <span
                        className={cx(
                          "badge",
                          row.verdict === "improved"
                            ? "badgeOk"
                            : row.verdict === "regressed"
                              ? "badgeBad"
                              : "",
                        )}
                      >
                        {row.verdict === "improved"
                          ? t("改进", "Improved")
                          : row.verdict === "regressed"
                            ? t("回归", "Regressed")
                            : t("持平", "Unchanged")}
                      </span>
                    </td>
                    <td>{formatDelta(row.delta_tokens)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      )}
    </section>
  );
}
