import { useEffect, useState } from "react";
import {
  pushTaskPR,
  updateTaskPRDraft,
  type TaskPRState,
} from "../../api/client";
import { t, useLanguage } from "../../lib/i18n";
import { errorText } from "../../lib/presentation";
import {
  externalPRLink,
  hasUnpushedPRCommit,
  prProviderLabel,
  taskPRBadge,
} from "../../lib/pr";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import styles from "../../styles/project.module.css";
import { ToggleSwitch } from "../../components/ui/ToggleSwitch";
import { RepositoryAutomation } from "./RepositoryAutomation";
import { Collapse } from "../shell/MotionPrimitives";

const cx = scoped(base, controls, styles);

function pillClass(tone: string) {
  switch (tone) {
    case "failed":
      return "task-status-failed";
    case "review":
      return "task-status-review";
    case "done":
      return "task-status-done";
    case "running":
      return "task-status-running";
    case "waiting":
      return "task-status-waiting";
    default:
      return "task-status-canceled";
  }
}

export function TaskPRPanel({
  taskID,
  revision,
  pr,
  locked = false,
  lockReason,
  onChanged,
  onRefresh,
}: {
  taskID: string;
  revision: number;
  pr: TaskPRState;
  locked?: boolean;
  lockReason?: string;
  onChanged: (notice: string) => Promise<void> | void;
  onRefresh: () => Promise<void> | void;
}) {
  useLanguage();
  const badge = taskPRBadge(pr);
  const unpushed = hasUnpushedPRCommit(pr);
  const terminalPR = pr.status === "merged" || pr.status === "closed";
  const hasExistingPR = Boolean(pr.pr_number || pr.pr_url);
  const defaultOpenEditor = pr.status === "push_failed";

  const [title, setTitle] = useState(pr.draft?.title ?? "");
  const [body, setBody] = useState(pr.draft?.body ?? "");
  const [draft, setDraft] = useState(pr.draft?.draft ?? true);
  const [dirty, setDirty] = useState(false);
  const [editHead, setEditHead] = useState(pr.head_commit_sha);
  const [editorOpen, setEditorOpen] = useState(defaultOpenEditor);
  const [busy, setBusy] = useState<"" | "save" | "push">("");
  const [localError, setLocalError] = useState("");

  // Sync fresh server draft values only when the user is not mid-edit, so
  // background 3s polling in TaskDetail never overwrites unsaved typing.
  const serverDraftKey = `${pr.draft?.title ?? ""}\n---\n${pr.draft?.body ?? ""}\n---\n${String(pr.draft?.draft ?? true)}\n---\n${pr.draft?.updated_at ?? ""}`;
  useEffect(() => {
    if (dirty) return;
    setEditHead(pr.head_commit_sha);
    setTitle(pr.draft?.title ?? "");
    setBody(pr.draft?.body ?? "");
    setDraft(pr.draft?.draft ?? true);
  }, [
    dirty,
    serverDraftKey,
    pr.head_commit_sha,
    pr.draft?.title,
    pr.draft?.body,
    pr.draft?.draft,
  ]);

  useEffect(() => {
    if (pr.status === "push_failed") {
      setEditorOpen(true);
    }
  }, [pr.status]);

  const shortSHA = pr.head_commit_sha ? pr.head_commit_sha.slice(0, 7) : "";
  const externalLink = externalPRLink(pr.pr_url || pr.create_url);

  const pushButtonLabel =
    busy === "push"
      ? t("正在推送 PR…", "Pushing PR…")
      : pr.status === "push_failed"
        ? t("重试推送 / 创建 PR", "Retry push / create PR")
        : hasExistingPR
          ? pr.pr_number
            ? t(
                `推送更新到 PR #${pr.pr_number}`,
                `Push update to PR #${pr.pr_number}`,
              )
            : t("推送更新到 PR", "Push update to PR")
          : t("推送 PR", "Push PR");

  const handleSaveDraft = async () => {
    if (busy || locked) return;
    setBusy("save");
    setLocalError("");
    try {
      await updateTaskPRDraft(taskID, revision, {
        expected_head: editHead,
        title: title.trim(),
        body,
        draft,
      });
      setDirty(false);
      await onChanged(t("PR 草稿已保存。", "PR draft saved."));
    } catch (failure) {
      setLocalError(errorText(failure));
    } finally {
      setBusy("");
    }
  };

  const handlePushPR = async () => {
    if (busy || locked) return;
    setBusy("push");
    setLocalError("");
    try {
      const next = await pushTaskPR(taskID, {
        expected_head: editHead,
        ...(title.trim() ? { title: title.trim() } : {}),
        ...(body ? { body } : {}),
        draft,
      });
      setDirty(false);
      const numText = next.pr_number ? ` #${next.pr_number}` : "";
      if (next.status === "pushed" && next.create_url) {
        await onChanged(
          t(
            "分支已推送至远端，可点击链接前往平台创建 PR/MR。",
            "Branch pushed; open the link to create the PR/MR.",
          ),
        );
      } else if (hasExistingPR) {
        await onChanged(
          t(`已推送更新到 PR${numText}。`, `Updated PR${numText}.`),
        );
      } else {
        await onChanged(
          t(
            `已推送分支并创建 ${next.status === "draft" ? "Draft " : ""}PR${numText}。`,
            `Branch pushed and ${next.status === "draft" ? "Draft " : ""}PR${numText} created.`,
          ),
        );
      }
    } catch (failure) {
      setLocalError(errorText(failure));
      await onRefresh();
    } finally {
      setBusy("");
    }
  };

  return (
    <section
      id="task-pr"
      tabIndex={-1}
      className={cx("task-brief-section", "task-pr-panel")}
      aria-label={t("PR 交付", "PR delivery")}
    >
      <div className={cx("task-brief-section-head")}>
        <div className={cx("task-pr-head-left")}>
          <h2>{t("PR 交付", "PR Delivery")}</h2>
          {badge && (
            <span className={cx("task-status-pill", pillClass(badge.tone))}>
              {badge.label}
            </span>
          )}
          {unpushed && pr.status !== "draft_ready" && (
            <span className={cx("task-status-pill", "task-status-waiting")}>
              {t("有未推送的新提交", "Unpushed commit")}
            </span>
          )}
        </div>
        <div className={cx("task-pr-head-actions")}>
          {externalLink && (
            <a
              href={externalLink}
              target="_blank"
              rel="noopener noreferrer"
              className={cx("task-pr-link")}
            >
              {pr.pr_url
                ? pr.pr_number
                  ? t(
                      `查看 PR #${pr.pr_number} ↗`,
                      `Open PR #${pr.pr_number} ↗`,
                    )
                  : t("查看 PR ↗", "Open PR ↗")
                : t("前往创建 PR/MR ↗", "Create PR/MR ↗")}
            </a>
          )}
          {!terminalPR && (
            <button
              type="button"
              className={`${cx("small", "ghost")} cg-pill-btn`}
              aria-expanded={editorOpen}
              onClick={() => setEditorOpen((open) => !open)}
            >
              {editorOpen
                ? t("收起草稿", "Hide draft")
                : t("编辑 PR 草稿", "Edit PR draft")}
            </button>
          )}
        </div>
      </div>

      <details className={cx("task-brief-records")}>
        <summary>{t("分支和提交信息", "Branch and commit details")}</summary>
        <div className={cx("task-pr-meta")}>
          {pr.branch_name && (
            <span>
              <code>{pr.branch_name}</code>
              {pr.base_branch ? ` → ${pr.base_branch}` : ""}
            </span>
          )}
          {shortSHA && (
            <span>
              {t("提交", "Commit")} <code>{shortSHA}</code>
              {pr.commit_count && pr.commit_count > 1
                ? t(
                    `（共 ${pr.commit_count} 条）`,
                    ` (${pr.commit_count} commits)`,
                  )
                : ""}
            </span>
          )}
          {pr.provider && <span>{prProviderLabel(pr.provider)}</span>}
          {pr.draft?.fallback_used && (
            <span>
              {t("使用客观摘要兜底模板", "Objective fallback template")}
            </span>
          )}
        </div>
      </details>

      {(localError || pr.last_error) && (
        <div className={cx("task-pr-error")} role="alert">
          <strong>
            {t(
              "远端 PR 操作失败（已保留本地分支与工作区）",
              "Remote PR operation failed (local branch & worktree preserved)",
            )}
          </strong>
          <details>
            <summary>{t("查看原因", "Show details")}</summary>
            <p>{localError || pr.last_error}</p>
          </details>
        </div>
      )}

      <Collapse open={!terminalPR && editorOpen}>
        <div className={cx("task-pr-draft")}>
          <label className={cx("task-pr-field")}>
            <span>{t("PR 标题", "PR Title")}</span>
            <input
              type="text"
              maxLength={200}
              disabled={Boolean(busy) || locked}
              value={title}
              placeholder={t(
                "单行标题（≤ 200 字）",
                "Single-line title (≤ 200 chars)",
              )}
              onChange={(event) => {
                setDirty(true);
                setTitle(event.target.value);
              }}
            />
          </label>
          <label className={cx("task-pr-field")}>
            <span>{t("PR 正文草稿", "PR Description Draft")}</span>
            <textarea
              rows={8}
              disabled={Boolean(busy) || locked}
              value={body}
              onChange={(event) => {
                setDirty(true);
                setBody(event.target.value);
              }}
            />
          </label>
          <div className={cx("task-pr-footer")}>
            <ToggleSwitch
              compact
              checked={draft}
              disabled={Boolean(busy) || locked}
              label={t("Draft PR（草稿）", "Draft PR")}
              ariaLabel={t("以 Draft PR 形态推送", "Push as Draft PR")}
              onChange={(checked) => {
                setDirty(true);
                setDraft(checked);
              }}
            />
            <div className={cx("task-pr-actions")}>
              <button
                type="button"
                className={`${cx("small")} cg-pill-btn`}
                disabled={!dirty || Boolean(busy) || locked || !title.trim()}
                onClick={() => void handleSaveDraft()}
              >
                {busy === "save"
                  ? t("保存中…", "Saving…")
                  : t("保存草稿", "Save draft")}
              </button>
              <button
                type="button"
                className={`${cx("primary", "small")} cg-pill-btn primary`}
                disabled={Boolean(busy) || locked || !title.trim()}
                onClick={() => void handlePushPR()}
              >
                {pushButtonLabel}
              </button>
            </div>
          </div>
          {locked && (
            <p className={cx("section-note")}>
              {lockReason ||
                t(
                  "当前任务正在执行中，等待本轮完成后可推送或更新 PR。",
                  "Task is currently running; push/update becomes available once this run finishes.",
                )}
            </p>
          )}
        </div>
      </Collapse>

      {!terminalPR &&
        !editorOpen &&
        (unpushed ||
          !hasExistingPR ||
          pr.status === "push_failed" ||
          dirty) && (
          <div className={cx("task-pr-compact-actions")}>
            <button
              type="button"
              className={`${cx(
                unpushed || pr.status === "push_failed" || !hasExistingPR
                  ? "primary"
                  : "ghost",
                "small",
              )} cg-pill-btn ${
                unpushed || pr.status === "push_failed" || !hasExistingPR
                  ? "primary"
                  : ""
              }`}
              disabled={Boolean(busy) || locked}
              onClick={() => void handlePushPR()}
            >
              {pushButtonLabel}
            </button>
          </div>
        )}
      <RepositoryAutomation pr={pr} />
    </section>
  );
}
