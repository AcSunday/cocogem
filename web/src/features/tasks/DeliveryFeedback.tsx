import { useState } from "react";
import { checkTaskDelivery, type CompletionRecord } from "../../api/client";
import { t, useLanguage } from "../../lib/i18n";
import base from "../../styles/base.module.css";
import delivery from "../../styles/delivery.module.css";
import styles from "../../styles/outcomes.module.css";

export function DeliveryFeedback({
  record,
  refresh,
}: {
  record: CompletionRecord;
  refresh: () => Promise<void>;
}) {
  useLanguage();
  const [editing, setEditing] = useState(false);
  const [busy, setBusy] = useState(false);
  const [note, setNote] = useState("");
  const [failed, setFailed] = useState(false);
  const d = record.auto_delivery;
  if (
    d?.pending ||
    d?.commit_error ||
    d?.pr_merge_error ||
    d?.targets?.some(
      (row) =>
        row.status !== "confirmed" ||
        (row.action === "merge_pr" && !row.pr_merged),
    )
  )
    return null;
  const checked = record.follow_up;
  const ok = t("符合预期", "Met expectations");
  const missed = t("发现遗漏", "Found a miss");
  async function save(outcome: "ok" | "missed") {
    if (busy) return;
    setBusy(true);
    setFailed(false);
    try {
      await checkTaskDelivery(record.task_id, {
        completion_id: record.id,
        expected_version: checked?.version ?? 0,
        outcome,
        ...(outcome === "missed" && note.trim() ? { note: note.trim() } : {}),
      });
      setEditing(false);
      setNote("");
      await refresh();
    } catch {
      setFailed(true);
    } finally {
      setBusy(false);
    }
  }
  return (
    <details className={styles.feedback}>
      <summary>
        {t("交付后反馈", "After delivery")}
        {checked
          ? " · " + (checked.outcome === "missed" ? missed : ok)
          : t("（可选）", " (optional)")}
      </summary>
      <div className={delivery.buttons}>
        <button
          type="button"
          className={base.ghost}
          disabled={busy || checked?.outcome === "ok"}
          onClick={() => void save("ok")}
        >
          {ok}
        </button>
        <button
          type="button"
          className={base.ghost}
          disabled={busy || checked?.outcome === "missed"}
          aria-expanded={editing}
          onClick={() => setEditing(!editing)}
        >
          {missed}
        </button>
      </div>
      {editing && (
        <form
          onSubmit={(event) => {
            event.preventDefault();
            void save("missed");
          }}
        >
          <label htmlFor="delivery-feedback">
            {t(
              "遗漏了什么？（选填，供后续改进）",
              "What was missed? (optional, for future improvements)",
            )}
          </label>
          <textarea
            id="delivery-feedback"
            maxLength={280}
            rows={2}
            disabled={busy}
            value={note}
            onChange={(event) => setNote(event.target.value)}
          />
          <div className={delivery.buttons}>
            <button className={base.primary} type="submit" disabled={busy}>
              {t("记录遗漏", "Record miss")}
            </button>
            <button
              type="button"
              className={base.ghost}
              disabled={busy}
              onClick={() => setEditing(false)}
            >
              {t("取消", "Cancel")}
            </button>
          </div>
          <span>
            {t(
              "反馈不会重启任务，也不会改变验收结果。",
              "Feedback leaves the task and its acceptance unchanged.",
            )}
          </span>
        </form>
      )}
      {failed && (
        <span role="alert">
          {t(
            "未能确认反馈，请刷新后重试。",
            "Could not confirm feedback. Refresh and try again.",
          )}
        </span>
      )}
    </details>
  );
}
