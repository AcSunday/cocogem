import { useDecisionClock } from "../../lib/useDecisionClock";
import { useRef, useState, type FormEvent } from "react";
import type {
  CandidateView,
  PRDeliveryPolicy,
  TaskPRState,
  TaskResult,
} from "../../api/client";
import { t, useLanguage } from "../../lib/i18n";
import {
  hasUnpushedPRCommit,
  mergeStrategyLabel,
  externalPRLink,
  taskPRBadge,
} from "../../lib/pr";
import { errorText } from "../../lib/presentation";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import acceptance from "../../styles/task-acceptance.module.css";
import { CandidateBar } from "../conversation/CandidateBar";
import { GemIcon } from "../../components/ui/Icon";
import { Modal } from "../../components/ui/Modal";
import { Select } from "../../components/ui/Select";

const cx = scoped(base, controls, acceptance);

export type AcceptanceCandidate = {
  ref: string;
  label: string;
};

export type AcceptanceCriterion = {
  criterion_id: string;
  statement: string;
  required: boolean;
};

export type AcceptanceResult = {
  criterion_id: string;
  result: string;
  evidence: string[];
  limitations: string[];
};

export type AcceptanceSubmission = {
  decision_active_ms?: number;
  candidate_refs: string[];
  results: AcceptanceResult[];
  accept_action?: "mark_complete_only" | "merge_pr";
};

function isOutcome(criterion: AcceptanceCriterion, goal: string) {
  return (
    criterion.criterion_id === "outcome" ||
    criterion.statement.trim() === goal.trim()
  );
}

/**
 * Human acceptance is a dedicated dialog: closing or pressing Escape never
 * saves anything, a candidate is always an exact artifact version or exact
 * successful Delivery message, and a failed submission keeps every input.
 */
export function TaskAcceptanceDialog({
  goal,
  criteria,
  candidates,
  codeCandidates,
  candidateLocked = false,
  autoApplyOnAccept = true,
  autoCommitOnAccept = true,
  prMode = false,
  taskPR,
  prTargets = [],
  localTargets = [],
  effectivePRPolicy,
  onApplyCandidate,
  onDiscardCandidate,
  onDiffCandidate,
  onExportCandidateBranch,
  expired = false,
  refresh,
  close,
  submit,
}: {
  goal: string;
  criteria: AcceptanceCriterion[];
  candidates: AcceptanceCandidate[];
  /**
   * Unapplied code candidates of this task's conversation. When global
   * auto-apply is enabled, passing acceptance applies them automatically.
   */
  codeCandidates?: CandidateView[];
  candidateLocked?: boolean;
  autoApplyOnAccept?: boolean;
  autoCommitOnAccept?: boolean;
  prMode?: boolean;
  taskPR?: TaskPRState | null;
  prTargets?: TaskResult[];
  localTargets?: TaskResult[];
  effectivePRPolicy?: PRDeliveryPolicy | null;
  onApplyCandidate?: (item: CandidateView) => Promise<void>;
  onDiscardCandidate?: (item: CandidateView) => Promise<void>;
  onDiffCandidate?: (item: CandidateView) => Promise<string>;
  onExportCandidateBranch?: (item: CandidateView) => Promise<string>;
  expired?: boolean;
  refresh?: () => void;
  close: () => void;
  submit: (submission: AcceptanceSubmission) => Promise<void>;
}) {
  useLanguage();
  const clock = useDecisionClock();
  const judgementOptions = [
    { value: "inconclusive", label: t("无法确认", "Inconclusive") },
    { value: "passed", label: t("通过", "Passed") },
    { value: "failed", label: t("未通过", "Failed") },
    { value: "not_run", label: t("未验证", "Not verified") },
    { value: "not_applicable", label: t("不适用", "Not applicable") },
  ];
  const initialCandidate = candidates[0]?.ref ?? "";
  const [candidate, setCandidate] = useState(initialCandidate);
  const needsPush =
    prTargets.some((row) => row.needs_push || !row.pr_number || !row.url) ||
    Boolean(
      taskPR &&
      (!taskPR.pr_number || !taskPR.pr_url || hasUnpushedPRCommit(taskPR)),
    );
  const hasDraft =
    prTargets.some((row) => row.status === "draft") ||
    taskPR?.status === "draft";
  const defaultAcceptAction: "mark_complete_only" | "merge_pr" =
    !needsPush &&
    !hasDraft &&
    prTargets.length <= 1 &&
    effectivePRPolicy?.on_accept_action === "merge_pr"
      ? "merge_pr"
      : "mark_complete_only";
  const [acceptAction, setAcceptAction] = useState<
    "mark_complete_only" | "merge_pr"
  >(defaultAcceptAction);
  const [results, setResults] = useState<Record<string, string>>({});
  const [evidence, setEvidence] = useState<Record<string, string[]>>(() =>
    criteria.reduce<Record<string, string[]>>((current, criterion) => {
      if (initialCandidate && isOutcome(criterion, goal))
        current[criterion.criterion_id] = [initialCandidate];
      return current;
    }, {}),
  );
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const submitting = useRef(false);
  // Modal's top X, Escape and backdrop all route through this close. Once a
  // save starts, no dismissal may unmount the instance and allow a re-submit.
  const requestClose = () => {
    if (submitting.current) return;
    close();
  };

  const criterionText = (statement: string) =>
    statement.trim() === goal.trim()
      ? t("交付满足上述任务目标", "Deliverable meets the task objective above")
      : statement;
  const resultFor = (criterion: AcceptanceCriterion) =>
    results[criterion.criterion_id] || "inconclusive";
  const evidenceFor = (criterion: AcceptanceCriterion) =>
    evidence[criterion.criterion_id] ?? [];
  const missingEvidence = criteria.some(
    (criterion) =>
      resultFor(criterion) === "passed" && evidenceFor(criterion).length === 0,
  );
  const unresolved = criteria.filter(
    (criterion) => criterion.required && resultFor(criterion) !== "passed",
  ).length;

  const chooseCandidate = (value: string) => {
    setCandidate(value);
    setEvidence((current) => {
      const next = { ...current };
      for (const criterion of criteria) {
        if (isOutcome(criterion, goal)) next[criterion.criterion_id] = [value];
      }
      return next;
    });
  };

  const onQuickAccept = () => {
    if (!candidate || expired || submitting.current) return;
    submitting.current = true;
    setBusy(true);
    setError("");
    void submit({
      decision_active_ms: clock.read("accept"),
      candidate_refs: [candidate],
      results: criteria.map((c) => ({
        criterion_id: c.criterion_id,
        result: "passed",
        evidence: [candidate],
        limitations: [],
      })),
      ...(prMode ? { accept_action: acceptAction } : {}),
    })
      .then(close)
      .catch((failure) => {
        setError(errorText(failure));
      })
      .finally(() => {
        submitting.current = false;
        setBusy(false);
      });
  };

  const onFormSubmit = (event: FormEvent) => {
    event.preventDefault();
    if (!candidate || missingEvidence || expired || submitting.current) return;
    submitting.current = true;
    setBusy(true);
    setError("");
    void submit({
      decision_active_ms: clock.read("accept"),
      candidate_refs: [candidate],
      results: criteria.map((criterion) => ({
        criterion_id: criterion.criterion_id,
        result: resultFor(criterion),
        evidence: evidenceFor(criterion),
        limitations: [],
      })),
      ...(prMode ? { accept_action: acceptAction } : {}),
    })
      .then(close)
      .catch((failure) => {
        // A failed save keeps the exact candidate, judgements and evidence.
        setError(errorText(failure));
      })
      .finally(() => {
        submitting.current = false;
        setBusy(false);
      });
  };

  return (
    <Modal title={t("人工验收", "Human Review")} close={requestClose} wide>
      <form
        {...clock.bind("accept")}
        className={cx("acceptance-form")}
        aria-label={t("人工验收表单", "Human review form")}
        onSubmit={onFormSubmit}
      >
        {expired && (
          <div className={cx("acceptance-expired")} role="alert">
            <strong>{t("验收依据已更新", "Review basis updated")}</strong>
            <p>
              {t(
                "任务目标、版本或可验收交付在弹窗打开后发生变化。旧判断不会套用到新版本；请重新核对。",
                "The task objective, revision, or available deliverables changed while this dialog was open. Please reload and review the latest version.",
              )}
            </p>
            {refresh && (
              <button
                type="button"
                className="cg-pill-btn amber"
                onClick={refresh}
                disabled={busy}
              >
                {t("重新核对", "Reload & review")}
              </button>
            )}
          </div>
        )}
        {!expired && localTargets.length > 0 && (
          <p className={cx("acceptance-note")}>
            <strong>
              {localTargets
                .map((item) => item.title)
                .filter(Boolean)
                .join(" · ")}{" "}
              {t(
                "没有可用远端，本次不提 PR。",
                "No usable remote. No PR will be opened.",
              )}
            </strong>{" "}
            {autoApplyOnAccept
              ? autoCommitOnAccept
                ? t(
                    "验收后应用并提交到本地仓库。",
                    "Acceptance applies and commits changes locally.",
                  )
                : t(
                    "验收后只应用到本地目录。",
                    "Acceptance applies changes locally.",
                  )
              : t(
                  "验收后改动保留在工作副本。",
                  "Acceptance leaves changes in the worktree.",
                )}
          </p>
        )}
        {Boolean(candidate) && !expired && (
          <div className={cx("acceptance-quick-banner")}>
            <div className={cx("acceptance-quick-copy")}>
              <strong>
                {t("快速通过当前候选成果", "Quick-accept selected deliverable")}
              </strong>
              <span>
                {t(
                  "将当前选中的候选成果绑定至全部验收项并立即完成验收。",
                  "Marks all acceptance criteria passed with the selected deliverable.",
                )}
              </span>
            </div>
            <button
              type="button"
              className={`${cx("acceptance-quick-btn")} cg-pill-btn primary`}
              disabled={busy}
              onClick={onQuickAccept}
            >
              <GemIcon size={15} color="emerald" />
              <span>
                {t(
                  "一键验收通过 · 凝结宝石",
                  "1-click accept · Crystallize gem",
                )}
              </span>
            </button>
          </div>
        )}
        <p className={cx("acceptance-intro")}>
          {t(
            "选择一个确切成果版本或本任务成功执行的交付回复，再逐项判断。关闭不会保存，也不会默认通过。",
            "Select an exact deliverable version or successful reply, then evaluate each criterion. Closing does not save or auto-approve.",
          )}
        </p>
        {codeCandidates &&
          codeCandidates.length > 0 &&
          onApplyCandidate &&
          onDiscardCandidate && (
            <CandidateBar
              items={codeCandidates}
              locked={candidateLocked}
              onApply={onApplyCandidate}
              onDiscard={onDiscardCandidate}
              onDiff={onDiffCandidate}
              onExportBranch={onExportCandidateBranch}
            />
          )}

        <fieldset className={cx("acceptance-candidates")}>
          <legend>{t("候选成果", "Candidate deliverables")}</legend>
          {candidates.map((item) => (
            <label
              className={cx(
                "acceptance-candidate",
                item.ref === candidate && "selected",
              )}
              key={item.ref}
            >
              <input
                type="radio"
                name="acceptance-candidate"
                value={item.ref}
                checked={item.ref === candidate}
                onChange={() => chooseCandidate(item.ref)}
              />
              <span>{item.label}</span>
            </label>
          ))}
        </fieldset>

        <div className={cx("acceptance-criteria")}>
          {criteria.map((criterion) => {
            const text = criterionText(criterion.statement);
            const result = resultFor(criterion);
            const chosen = evidenceFor(criterion);
            return (
              <fieldset
                className={cx("acceptance-criterion")}
                key={criterion.criterion_id}
              >
                <legend>
                  {text}
                  {criterion.required ? t("（必需）", " (required)") : ""}
                </legend>
                <label className={cx("acceptance-judgement")}>
                  {t("判断", "Verdict")}
                  <Select
                    aria-label={t(`判断：${text}`, `Verdict: ${text}`)}
                    value={result}
                    onChange={(value) =>
                      setResults((current) => ({
                        ...current,
                        [criterion.criterion_id]: value,
                      }))
                    }
                  >
                    {judgementOptions.map((option) => (
                      <option key={option.value} value={option.value}>
                        {option.label}
                      </option>
                    ))}
                  </Select>
                </label>
                <div className={cx("acceptance-evidence")}>
                  <span className={cx("acceptance-evidence-label")}>
                    {t(
                      "证据（标记“通过”时至少选择一项）",
                      "Evidence (select at least one when marked “Passed”)",
                    )}
                  </span>
                  {candidates.map((option) => (
                    <label
                      className={cx("acceptance-evidence-option")}
                      key={`${criterion.criterion_id}-${option.ref}`}
                    >
                      <input
                        type="checkbox"
                        checked={chosen.includes(option.ref)}
                        onChange={(event) =>
                          setEvidence((current) => {
                            const previous =
                              current[criterion.criterion_id] ?? [];
                            return {
                              ...current,
                              [criterion.criterion_id]: event.target.checked
                                ? [...previous, option.ref]
                                : previous.filter((ref) => ref !== option.ref),
                            };
                          })
                        }
                      />
                      <span>{option.label}</span>
                    </label>
                  ))}
                </div>
              </fieldset>
            );
          })}
        </div>

        {missingEvidence && (
          <p className={cx("acceptance-note")} role="status">
            {t(
              "标记为“通过”的验收项至少需要选择一项证据。",
              "Criteria marked “Passed” require at least one piece of evidence.",
            )}
          </p>
        )}
        {!missingEvidence && unresolved > 0 && (
          <p className={cx("acceptance-note")}>
            {t(
              `仍有 ${unresolved} 项必需验收未通过或未核实；提交后任务不会完成，会保留待复验记录。`,
              `${unresolved} required criterion/criteria are not marked “Passed”; submitting will record the review without completing the task.`,
            )}
          </p>
        )}
        {prMode && !expired && (
          <fieldset className={cx("acceptance-pr-action")}>
            <legend>{t("验收后如何处理 PR", "After acceptance")}</legend>
            {prTargets.length > 0 ? (
              <div className={cx("acceptance-note")}>
                {prTargets.map((row) => {
                  const href = externalPRLink(row.url);
                  const name =
                    (row.title || "PR") +
                    (row.pr_number ? " #" + row.pr_number : "");
                  return (
                    <div key={row.task_id}>
                      {href ? (
                        <a
                          href={href}
                          target="_blank"
                          rel="noopener noreferrer"
                        >
                          {name} ↗
                        </a>
                      ) : (
                        <strong>{name}</strong>
                      )}
                      {row.base_branch && " → " + row.base_branch}
                      {row.needs_push
                        ? t(" · 待推送", " · Push needed")
                        : row.status === "draft"
                          ? t(" · 草稿", " · Draft")
                          : ""}
                    </div>
                  );
                })}
              </div>
            ) : (
              taskPR && (
                <p className={cx("acceptance-note")}>
                  {taskPRBadge(taskPR)?.label}
                </p>
              )
            )}
            {prTargets.length > 1 && (
              <p className={cx("acceptance-note")}>
                {t(
                  "按依赖顺序合并。遇到问题会停止，保留尚未合并的改动。",
                  "Merges follow dependency order and stop on failure. Remaining changes are kept.",
                )}
              </p>
            )}
            <label
              className={cx(
                "acceptance-candidate",
                acceptAction === "mark_complete_only" && "selected",
              )}
            >
              <input
                type="radio"
                name="acceptance-pr-action"
                value="mark_complete_only"
                checked={acceptAction === "mark_complete_only"}
                onChange={() => setAcceptAction("mark_complete_only")}
              />
              <span>
                <strong>{t("仅标记完成", "Mark complete only")}</strong>
                <small className={cx("acceptance-pr-desc")}>
                  {t(
                    "保留 PR 和分支。确认已推送后，清理没有额外修改的工作副本。",
                    "Keep the PR and branch. Clean worktrees are removed after a confirmed push.",
                  )}
                </small>
              </span>
            </label>
            <label
              className={cx(
                "acceptance-candidate",
                acceptAction === "merge_pr" && "selected",
              )}
            >
              <input
                type="radio"
                name="acceptance-pr-action"
                value="merge_pr"
                disabled={needsPush}
                checked={acceptAction === "merge_pr"}
                onChange={() => setAcceptAction("merge_pr")}
              />
              <span>
                <strong>
                  {t(
                    `验收并合并 PR（${mergeStrategyLabel(effectivePRPolicy?.merge_strategy)}）`,
                    `Accept & merge PR (${mergeStrategyLabel(effectivePRPolicy?.merge_strategy)})`,
                  )}
                </strong>
                <small className={cx("acceptance-pr-desc")}>
                  {needsPush
                    ? t(
                        "请先推送所有待验收仓库的最新改动。",
                        "Push the latest changes for all repositories first.",
                      )
                    : hasDraft
                      ? t(
                          "先在代码平台上将草稿标为可审阅。合并前会重新核对远端状态。",
                          "Mark drafts ready for review on the code host first. Remote status is checked again before merging.",
                        )
                      : t(
                          "只合并本次验收的版本。合并成功后清理干净的工作副本和本地临时分支。",
                          "Merge only this version. Clean worktrees and local task branches are removed after the merge.",
                        )}
                </small>
              </span>
            </label>
          </fieldset>
        )}
        {!missingEvidence &&
          unresolved === 0 &&
          !prMode &&
          localTargets.length === 0 &&
          autoApplyOnAccept &&
          codeCandidates &&
          codeCandidates.length > 0 && (
            <p className={cx("acceptance-note")}>
              {autoCommitOnAccept
                ? t(
                    "验收通过后将自动应用待处理变更，若为 Git 仓库将仅提交本次应用的文件（可在设置 → 协作中调整）。",
                    "Passing review will automatically apply pending changes and commit only the applied files in Git repositories (configurable in Settings → Collaboration).",
                  )
                : t(
                    "验收通过后将自动应用待处理变更到项目目录（可在设置 → 协作中调整）。",
                    "Passing review will automatically apply pending changes to the project directory (configurable in Settings → Collaboration).",
                  )}
            </p>
          )}
        {error && (
          <p className={cx("error")} role="alert">
            {error}
          </p>
        )}

        <div className={cx("acceptance-actions")}>
          <button
            type="button"
            className="cg-pill-btn"
            onClick={requestClose}
            disabled={busy}
          >
            {t("取消", "Cancel")}
          </button>
          <button
            type="submit"
            className={`${cx("primary")} cg-pill-btn primary`}
            disabled={busy || expired || !candidate || missingEvidence}
          >
            {expired
              ? t("验收依据已变化", "Review basis changed")
              : busy
                ? t("正在保存…", "Saving…")
                : t("提交验收", "Submit review")}
          </button>
        </div>
      </form>
    </Modal>
  );
}
