import { useDecisionClock } from "../../lib/useDecisionClock";
import { useState } from "react";
import { answerTaskQuestion, type Question } from "../../api/client";
import type { FileRef, MediaPreview } from "../../lib/fileRefs";
import { t, useLanguage } from "../../lib/i18n";
import { errorText } from "../../lib/presentation";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import conversation from "../../styles/conversation.module.css";
import { Markdown } from "../../components/ui/Markdown";

const cx = scoped(base, controls, conversation);

function blockingScopeLabel(scope: string): string {
  switch (scope) {
    case "task":
      return t("影响整个任务继续", "Required for task continuation");
    case "branch":
      return t("影响当前分支步骤", "Affects current branch");
    default:
      return scope || "";
  }
}

/**
 * Compact Composer-docked confirmation queue for open task questions. Matches
 * PermissionQueue in width, density, and single-active-card paging so prompts
 * inside the conversation never stretch full-bleed or dominate the viewport.
 */
export function QuestionPromptCard({
  questions,
  threadID,
  onOpenFile,
  onOpenMedia,
  onAnswered,
}: {
  questions: Question[];
  threadID?: string;
  onOpenFile?: (ref: FileRef) => void;
  onOpenMedia?: (preview: MediaPreview) => void;
  onAnswered?: (question: Question) => Promise<void> | void;
}) {
  useLanguage();
  const clock = useDecisionClock();
  const [answers, setAnswers] = useState<Record<string, string>>({});
  const [submittingID, setSubmittingID] = useState("");
  const [error, setError] = useState("");
  const [dismissed, setDismissed] = useState(false);

  const openList = questions.filter((item) => item.status === "open");
  if (!openList.length) return null;

  if (dismissed) {
    return (
      <div
        className={cx("question-bar")}
        data-testid="conversation-questions-collapsed"
      >
        <span>
          {t(
            `${openList.length} 个问题等待确认，已折叠但未回答。`,
            `${openList.length} question(s) awaiting confirmation (collapsed, unanswered).`,
          )}
        </span>
        <button
          type="button"
          className={cx("question-bar-reopen")}
          onClick={() => setDismissed(false)}
        >
          {t("重新打开", "Reopen")}
        </button>
      </div>
    );
  }

  const active = openList[0]!;
  const answer = answers[active.id] ?? active.recommended ?? "";
  const busy = submittingID === active.id;
  const scopeText = blockingScopeLabel(active.blocking_scope);

  const submit = async (question: Question, rawAnswer: string) => {
    const trimmed = rawAnswer.trim();
    if (!trimmed || submittingID) return;
    setSubmittingID(question.id);
    setError("");
    try {
      const answered = await answerTaskQuestion(
        question.task_id,
        question.id,
        {
          answer: trimmed,
          decision_active_ms: clock.read(question.id),
          answer_ref: `user-answer:${crypto.randomUUID()}`,
        },
        question.task_revision,
        true,
      );
      setAnswers((current) => {
        const next = { ...current };
        delete next[question.id];
        return next;
      });
      setDismissed(false);
      await onAnswered?.(answered);
    } catch (failure) {
      setError(errorText(failure));
    } finally {
      setSubmittingID("");
    }
  };

  return (
    <section
      className={cx("conversation-questions")}
      data-testid="conversation-questions"
      aria-label={t("待确认事项", "Pending confirmations")}
    >
      <div className={cx("question-queue-head")}>
        <span className={cx("question-queue-title")}>
          <span
            className="cg-pulse-dot live"
            style={{
              background: "var(--prism-sapphire)",
              color: "var(--prism-sapphire)",
            }}
            aria-hidden="true"
          />
          <span>
            {t("需要你确认", "Decision needed")}
            {openList.length > 1
              ? t(`（1/${openList.length}）`, ` (1/${openList.length})`)
              : ""}
            {scopeText ? ` · ${scopeText}` : ""}
          </span>
        </span>
        <button
          type="button"
          className={cx("question-quiet")}
          aria-label={t("稍后处理", "Decide later")}
          title={t(
            "折叠不会拒绝或跳过；任务保持等待确认",
            "Collapsing does not answer or cancel; the question remains pending",
          )}
          onClick={() => setDismissed(true)}
        >
          {t("稍后处理", "Decide later")}
        </button>
      </div>
      {error && (
        <p className={cx("question-error")} role="alert">
          {error}
        </p>
      )}
      <article
        {...clock.bind(active.id)}
        className={cx("conversation-question-card")}
        key={active.id}
        data-testid={`question-card-${active.id}`}
      >
        <div className={cx("conversation-question-body")}>
          <Markdown
            text={active.body}
            threadID={threadID}
            onOpenFile={onOpenFile}
            onOpenMedia={onOpenMedia}
          />
        </div>
        {!!active.options?.length && (
          <div
            className={cx("question-options")}
            role="group"
            aria-label={t("可选回答", "Suggested answers")}
          >
            {active.options.map((option) => (
              <button
                key={option}
                type="button"
                disabled={busy}
                className={`${cx(
                  "question-option",
                  answer === option && "question-option-selected",
                )} cg-pill-btn ${answer === option ? "sapphire" : ""}`}
                aria-pressed={answer === option}
                onClick={() =>
                  setAnswers((current) => ({
                    ...current,
                    [active.id]: option,
                  }))
                }
              >
                {option}
                {option === active.recommended
                  ? t("（建议）", " (recommended)")
                  : ""}
              </button>
            ))}
          </div>
        )}
        <div className={cx("question-reply-row")}>
          <input
            type="text"
            className={cx("question-input")}
            aria-label={t("确认回复", "Confirmation reply")}
            value={answer}
            disabled={busy}
            onChange={(event) =>
              setAnswers((current) => ({
                ...current,
                [active.id]: event.target.value,
              }))
            }
            onKeyDown={(event) => {
              if (event.key === "Enter") {
                event.preventDefault();
                void submit(active, answer);
              }
            }}
            placeholder={
              active.options?.length
                ? t("选填自定义说明或直接确认…", "Optional custom note or confirm…")
                : t("输入你的确认决定…", "Write your decision…")
            }
          />
          <button
            type="button"
            className={`${cx("question-submit")} cg-pill-btn primary`}
            disabled={busy || !answer.trim()}
            onClick={() => void submit(active, answer)}
          >
            {busy
              ? t("提交中…", "Submitting…")
              : t("确认并继续", "Confirm & continue")}
          </button>
        </div>
      </article>
      {openList.length > 1 && (
        <p className={cx("question-muted")}>
          {t(
            `还有 ${openList.length - 1} 个待确认问题，将按顺序逐个处理。`,
            `${openList.length - 1} more question(s) will be shown in order.`,
          )}
        </p>
      )}
    </section>
  );
}
