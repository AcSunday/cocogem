import { useCallback, useState, type FormEvent } from "react";
import {
  memoryHistory,
  type MemoryCorrection,
  type MemoryEntry,
  type MemoryPage,
} from "../../api/memories";
import { Icon } from "../../components/ui/Icon";
import { t } from "../../lib/i18n";
import base from "../../styles/base.module.css";
import styles from "../../styles/memory.module.css";
import { MemoryRead } from "./MemoryContext";

export function ForgetReceipt({ entry }: { entry: MemoryEntry }) {
  const [refresh, setRefresh] = useState(0);
  const load = useCallback(async () => {
    const history = await memoryHistory(entry.id);
    const receipt = history.items.find(
      (item) => item.id === entry.id && item.status === "forgotten",
    );
    return {
      pending: receipt ? !!receipt.cleanup_pending : undefined,
    };
  }, [entry.id]);
  return (
    <div className={styles.stack}>
      <strong role="status">
        {t("本机已阻断全部版本。", "All versions are blocked locally.")}
      </strong>
      <MemoryRead key={refresh} load={load}>
        {({ pending }) => (
          <div className={styles.row}>
            <p>
              {pending === undefined
                ? t(
                    "本机清理进度待核实。",
                    "Local cleanup has not been verified.",
                  )
                : pending
                  ? t("正在清理相关副本。", "Cleaning up related copies.")
                  : t("本机记忆副本已清理。", "Local memory copies cleared.")}
            </p>
            <button
              className={base.ghost}
              type="button"
              onClick={() => setRefresh((n) => n + 1)}
            >
              <Icon name="refresh" size={14} />
              {t("更新状态", "Update status")}
            </button>
          </div>
        )}
      </MemoryRead>
    </div>
  );
}

function localDate(stamp?: string) {
  if (!stamp) return "";
  const date = new Date(stamp);
  if (!Number.isFinite(date.getTime())) return "";
  return new Date(date.getTime() - date.getTimezoneOffset() * 60_000)
    .toISOString()
    .slice(0, 16);
}

function EditCorrection({
  entry,
  busy,
  cancel,
  save,
}: {
  entry: MemoryEntry;
  busy: boolean;
  cancel: () => void;
  save: (input: MemoryCorrection) => void;
}) {
  const [topic, setTopic] = useState(entry.topic);
  const [body, setBody] = useState(entry.body);
  const [when, setWhen] = useState(entry.applies_when ?? "");
  const [hints, setHints] = useState((entry.hints ?? []).join("，"));
  const [expires, setExpires] = useState(localDate(entry.expires_at));
  const keywords = hints
    .split(/[,，\n]/)
    .map((part) => part.trim())
    .filter(Boolean);
  const invalidHints =
    keywords.length > 16 ||
    keywords.some((hint) => Array.from(hint).length > 80);
  const changed =
    topic.trim() !== entry.topic ||
    body.trim() !== entry.body ||
    when.trim() !== (entry.applies_when ?? "") ||
    JSON.stringify(keywords) !== JSON.stringify(entry.hints ?? []) ||
    expires !== localDate(entry.expires_at);
  const disabled =
    busy || !changed || !topic.trim() || !body.trim() || invalidHints;
  function submit(e: FormEvent) {
    e.preventDefault();
    if (disabled) return;
    save({
      topic: topic.trim(),
      body: body.trim(),
      applies_when: when.trim() || undefined,
      expires_at:
        expires === localDate(entry.expires_at)
          ? entry.expires_at
          : expires
            ? new Date(expires).toISOString()
            : undefined,
      hints: keywords.length ? keywords : undefined,
    });
  }
  return (
    <form className={styles.stack} onSubmit={submit}>
      <p>
        {t(
          "更正保留原来源和接收范围，批准后才切换版本。",
          "The source and recipients stay the same. The new version takes effect only after approval.",
        )}
      </p>
      <label>
        {t("主题", "Topic")}
        <input
          required
          maxLength={120}
          value={topic}
          onChange={(e) => setTopic(e.target.value)}
        />
      </label>
      <label>
        {t("更正后的摘录", "Corrected excerpt")}
        <textarea
          required
          rows={4}
          maxLength={4000}
          value={body}
          onChange={(e) => setBody(e.target.value)}
        />
      </label>
      <label>
        {t("适用条件", "Applies when")}
        <input
          maxLength={500}
          value={when}
          onChange={(e) => setWhen(e.target.value)}
        />
      </label>
      <label>
        {t("检索线索", "Search hints")}
        <input value={hints} onChange={(e) => setHints(e.target.value)} />
      </label>
      {invalidHints && (
        <p role="alert">
          {t(
            "最多 16 项，每项不超过 80 字。",
            "Up to 16 hints of 80 characters each.",
          )}
        </p>
      )}
      <label>
        {t("有效至", "Expires")}
        <input
          type="datetime-local"
          value={expires}
          onChange={(e) => setExpires(e.target.value)}
        />
      </label>
      <div className={styles.row}>
        <button type="button" disabled={busy} onClick={cancel}>
          {t("取消", "Cancel")}
        </button>
        <button type="submit" disabled={disabled} className={base.primary}>
          {t("提交更正", "Submit correction")}
        </button>
      </div>
    </form>
  );
}

export function RevisionActions({
  entry,
  page,
  busy,
  decide,
}: {
  entry: MemoryEntry;
  page: MemoryPage;
  busy: boolean;
  decide: (action: "forget" | "correct", correction?: MemoryCorrection) => void;
}) {
  const [mode, setMode] = useState<"correct" | "forget" | "">("");
  const [confirmed, setConfirmed] = useState(false);
  function cancel() {
    setConfirmed(false);
    setMode("");
  }
  if (
    !page.items.some(
      (v) =>
        v.revision === entry.revision &&
        v.digest === entry.digest &&
        v.generation === entry.generation,
    )
  ) {
    return (
      <p role="alert">
        {t(
          "版本已变化，请重新读取后再决定。",
          "This version changed. Reload before deciding.",
        )}
      </p>
    );
  }
  return (
    <div className={styles.stack}>
      <p>
        {t("已关联", "Linked to")} {page.affected_threads}{" "}
        {t("个会话", "conversations")} · {page.affected_runs}{" "}
        {t("次运行", "runs")}
      </p>
      {mode === "" && (
        <div className={styles.row}>
          {["active", "suspended"].includes(entry.status) && (
            <button
              type="button"
              disabled={busy}
              onClick={() => setMode("correct")}
            >
              <Icon name="edit" size={14} />
              {t("纠正", "Correct")}
            </button>
          )}
          <button
            type="button"
            disabled={busy}
            className={base.ghost}
            onClick={() => setMode("forget")}
          >
            <Icon name="trash" size={14} />
            {t("遗忘", "Forget")}
          </button>
        </div>
      )}
      {mode === "correct" && (
        <EditCorrection
          entry={entry}
          busy={busy}
          cancel={cancel}
          save={(correction) => decide("correct", correction)}
        />
      )}
      {mode === "forget" && (
        <>
          <p className={styles.warning}>
            {t(
              "将永久清除全部版本和相关记忆副本。原始聊天仍保留，已发送给外部模型的内容无法追回。",
              "This permanently clears all versions and related memory copies. Original chats remain. Content already sent to external models cannot be recalled.",
            )}
          </p>
          <label className={styles.check}>
            <input
              type="checkbox"
              disabled={busy}
              checked={confirmed}
              onChange={(e) => setConfirmed(e.target.checked)}
            />
            {t("永久遗忘全部版本", "Permanently forget all versions")}
          </label>
          <div className={styles.row}>
            <button type="button" disabled={busy} onClick={cancel}>
              {t("取消", "Cancel")}
            </button>
            <button
              type="button"
              className={base.danger}
              disabled={!confirmed || busy}
              onClick={() => decide("forget")}
            >
              {t("确认遗忘", "Confirm erasure")}
            </button>
          </div>
        </>
      )}
    </div>
  );
}
