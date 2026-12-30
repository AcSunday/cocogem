import { useState } from "react";
import {
  retryTaskDelivery,
  type CompletionRecord,
  type ProjectTaskView,
} from "../../api/client";
import { t, useLanguage } from "../../lib/i18n";
import { externalPRLink } from "../../lib/pr";
import { errorText } from "../../lib/presentation";
import ui from "../../styles/delivery.module.css";

export function TaskDeliveryReceipt({
  item,
  record,
  refresh,
}: {
  item: ProjectTaskView;
  record: CompletionRecord;
  refresh: () => Promise<void>;
}) {
  useLanguage();
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState("");
  const delivery = record.auto_delivery;
  const targets = delivery?.targets ?? [];
  if (
    !delivery ||
    (!targets.length &&
      !delivery.pr_merge_error &&
      !delivery.commit_error &&
      !delivery.pending)
  )
    return null;
  const outstanding = targets.filter((row) => row.status !== "confirmed");
  const hasTopLevelError = Boolean(
    delivery.pr_merge_error || delivery.commit_error,
  );
  const merged = targets.filter((row) => row.pr_merged).length;
  const prCount = targets.filter((row) => row.action === "merge_pr").length;
  const retryable =
    !!item.delivery_version &&
    !!delivery.sequence &&
    !delivery.pending &&
    outstanding.length > 0 &&
    outstanding.every(
      (row) =>
        row.action === "merge_pr" &&
        row.pr_number &&
        externalPRLink(row.pr_url) &&
        row.head_sha &&
        row.base_sha,
    );
  const afterAcceptance =
    delivery.pending || busy
      ? t("已验收，正在交付", "Accepted, finishing delivery")
      : outstanding.length || hasTopLevelError
        ? t("已验收，交付未完成", "Accepted, delivery incomplete")
        : t("交付已完成", "Delivered");

  async function resume() {
    if (!retryable || busy || !delivery?.sequence || !item.delivery_version)
      return;
    setBusy(true);
    setFailed("");
    try {
      await retryTaskDelivery(item.task.id, {
        completion_id: record.id,
        delivery_version: item.delivery_version,
        sequence: delivery.sequence,
      });
    } catch (err) {
      setFailed(errorText(err));
    } finally {
      setBusy(false);
      await refresh();
    }
  }

  return (
    <section
      id="delivery-receipt"
      className={ui.receipt}
      tabIndex={-1}
      aria-label={t("交付结果", "Delivery result")}
    >
      <strong>
        {afterAcceptance}
        {prCount > 1
          ? " · " +
            merged +
            "/" +
            prCount +
            " " +
            t("个 PR 已合并", "PRs merged")
          : ""}
      </strong>
      {targets.map((row) => {
        const href = externalPRLink(row.pr_url);
        const result = item.progress?.results?.find(
          (r) => r.task_id === row.task_id && r.kind === "pr",
        );
        const name =
          (result?.title ?? "PR") + (row.pr_number ? " #" + row.pr_number : "");
        const status =
          row.status === "held"
            ? t("等待前一项完成", "Waiting for a dependency")
            : row.status === "pending"
              ? t("处理中", "In progress")
              : row.status === "failed"
                ? row.action === "apply"
                  ? t("需核对本地文件", "Check local files")
                  : t("合并未确认", "Merge unconfirmed")
                : row.pr_merged
                  ? t("已合并", "Merged")
                  : row.action === "apply"
                    ? t("已应用", "Applied")
                    : t("已验收，未合并", "Accepted without merging");
        return (
          <div key={row.execution_id || row.task_id} className={ui.target}>
            {row.action === "apply" ? (
              t("本地变更", "Local changes")
            ) : href ? (
              <a href={href} target="_blank" rel="noopener noreferrer">
                {name} ↗
              </a>
            ) : (
              <span>{name}</span>
            )}
            <span className={row.status === "failed" ? ui.problem : undefined}>
              {status}
              {row.action !== "apply" &&
                row.status === "confirmed" &&
                (row.worktree_clean
                  ? t(" · 已清理工作副本", " · Worktree removed")
                  : t(" · 已保留工作副本", " · Worktree kept"))}
            </span>
          </div>
        );
      })}
      {!targets.length && (delivery.pr_merge_error || delivery.commit_error) && (
        <p role="alert" className={ui.problem}>
          {delivery.commit_error
            ? t(
                "本地文件应用或提交未能确认，请核对本地更改和提交记录。",
                "Local file apply or commit could not be confirmed. Review local changes and commit history.",
              )
            : t(
                "远端合并未能确认，请核对 PR 状态与分支保护规则。",
                "Remote merge could not be confirmed. Check the PR status and branch protection rules.",
              )}
        </p>
      )}
      {retryable && (
        <>
          <p>
            {t(
              "先核对远端结果，只合并尚未完成且版本未变的 PR。",
              "Checks the remote state first and merges only remaining, unchanged PRs.",
            )}
          </p>
          <div>
            <button
              type="button"
              className="cg-pill-btn primary"
              disabled={busy}
              onClick={() => void resume()}
            >
              {t("核对并继续合并", "Check and resume merge")}
            </button>
          </div>
        </>
      )}
      {!delivery.pending &&
        outstanding.some((row) => row.action === "apply") && (
          <p>
            {t(
              "本地文件可能已写入，请核对后再继续。系统不会重复应用。",
              "Local files may already have changed. Check them before continuing. The system will not reapply changes.",
            )}
          </p>
        )}
      {failed && (
        <p role="alert">
          {failed ||
            t(
              "未能确认结果，请查看最新交付状态。",
              "The result could not be confirmed. Review the latest delivery state.",
            )}
        </p>
      )}
    </section>
  );
}
