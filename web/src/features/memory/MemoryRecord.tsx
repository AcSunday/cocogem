import { useCallback, useContext, useState } from "react";
import {
  decideMemory,
  listMemories,
  memoryHistory,
  type MemoryCorrection,
  type MemoryDecision,
  type MemoryEntry,
} from "../../api/memories";
import { t } from "../../lib/i18n";
import { formatDateTime } from "../../lib/presentation";
import base from "../../styles/base.module.css";
import styles from "../../styles/memory.module.css";
import {
  label,
  MemoryContext,
  MemoryRead,
  MemorySource,
  useMemoryCommand,
} from "./MemoryContext";
import { ForgetReceipt, RevisionActions } from "./MemoryGovernance";

function Scope({ entry }: { entry: MemoryEntry }) {
  const project = useContext(MemoryContext)!;
  const projects = (entry.workspace_ids ?? [entry.workspace_id]).map(
    (id) => project.workspaces.find((item) => item.id === id)?.name || id,
  );
  const recipients = entry.member_id
    ? [entry.member_id]
    : (entry.recipient_ids ?? []);
  const memberName = (id: string) =>
    project.members.find((item) => item.id === id)?.display_name || id;
  return (
    <>
      <p>
        {label(entry.scope)} · {projects.join("、")}
      </p>
      <p>
        {t("可见成员", "Recipients")} ·{" "}
        {recipients.map(memberName).join("、") || t("未提供", "Not available")}
      </p>
      {entry.applies_when && (
        <p>
          {t("适用条件", "Applies when")} · {entry.applies_when}
        </p>
      )}
      {entry.expires_at && (
        <p>
          {t("有效至", "Expires")} · {formatDateTime(entry.expires_at)}
        </p>
      )}
      <div className={styles.row}>
        {entry.author_id === "user"
          ? t("我", "Me")
          : memberName(entry.author_id.replace(/^member:/, ""))}
        {entry.evidence_grade && <small>{label(entry.evidence_grade)}</small>}
        <MemorySource source={entry} />
      </div>
    </>
  );
}

function Conflicts({ entry }: { entry: MemoryEntry }) {
  const load = useCallback(
    () =>
      listMemories(entry.workspace_id, { q: entry.topic, kind: entry.kind }),
    [entry.workspace_id, entry.topic, entry.kind],
  );
  return (
    <>
      <p role="alert">
        {t(
          "新旧要求冲突，暂未使用。请拒绝不合适的提案，或撤回已不适用的旧记忆。",
          "Conflicting entries are on hold. Reject the proposal or revoke the older memory.",
        )}
      </p>
      <MemoryRead load={load}>
        {(data) => {
          const others = data.items.filter(
            (item) => item.id !== entry.id && item.match_reason === "conflict",
          );
          return (
            <>
              {others.map((item) => (
                <section key={item.id} className={styles.record}>
                  <strong>
                    {item.topic} ·{" "}
                    {item.status === "active"
                      ? t("原有记忆", "Earlier memory")
                      : label(item.status)}
                  </strong>
                  <p className={styles.excerpt}>{item.body}</p>
                  <Scope entry={item} />
                </section>
              ))}
              {(!others.length || data.next_cursor) && (
                <p>
                  {t(
                    "未显示全部关联条目，请在记忆列表核对。",
                    "Check the memory list for other related entries.",
                  )}
                </p>
              )}
            </>
          );
        }}
      </MemoryRead>
    </>
  );
}

export function MemoryRecord({
  entry,
  refresh,
  changed,
  expanded = false,
  personal = false,
}: {
  entry: MemoryEntry;
  refresh: () => void;
  changed: (next: MemoryEntry) => void;
  expanded?: boolean;
  personal?: boolean;
}) {
  const { busy, error, stale, send } = useMemoryCommand();
  const [open, setOpen] = useState(expanded);
  const [history, setHistory] = useState(entry.status === "suspended");
  const [confirm, setConfirm] = useState<"defer" | "revoke" | "">("");
  const [reason, setReason] = useState("");
  const load = useCallback(() => memoryHistory(entry.id), [entry.id]);
  const pending = entry.status === "proposed" || entry.status === "deferred";
  const active = entry.status === "active";
  const conflict = entry.match_reason === "conflict";
  const suspended = entry.status === "suspended";
  const canManage = entry.scope !== "user" || personal;
  const missingEvidence =
    entry.kind === "procedure" ||
    ["inference", "hypothesis"].includes(entry.evidence_grade);
  function decide(
    action: MemoryDecision["action"],
    correction?: MemoryCorrection,
  ) {
    const note = action === "defer" ? reason.trim() : undefined;
    const input = {
      action,
      reason: note,
      correction,
      confirm_forget: action === "forget" || undefined,
    };
    void send(
      [entry.id, entry.generation, entry.revision, entry.digest, input],
      (request_id) => decideMemory(entry, { ...input, request_id }),
      (next) => {
        setConfirm("");
        setReason("");
        setHistory(false);
        changed(next);
      },
    );
  }
  if (entry.status === "forgotten") return <ForgetReceipt entry={entry} />;
  return (
    <article className={styles.record}>
      <button
        type="button"
        className={styles.summary}
        aria-expanded={open}
        onClick={() => setOpen(!open)}
      >
        <strong>{entry.topic}</strong>
        <span>
          {label(entry.kind)} · v{entry.revision}
        </span>
        <span
          className={styles.state}
          data-state={conflict ? "conflict" : entry.status}
        >
          {conflict ? t("冲突待处理", "Conflict") : label(entry.status)}
        </span>
      </button>
      {open && (
        <div className={styles.stack}>
          {suspended && (
            <p className={styles.warning}>
              {t(
                "暂未使用，请核对冲突或暂停原因。",
                "Use suspended. Check for conflicts or a suspension.",
              )}
            </p>
          )}
          {entry.hard && <strong>{t("必须遵守", "Required")}</strong>}
          {pending &&
            !!entry.current_revision &&
            entry.current_revision !== entry.revision && (
              <p className={styles.warning}>
                {t(
                  "新版本待审核，仍使用 v",
                  "New revision pending. Still using v",
                )}
                {entry.current_revision}
              </p>
            )}
          <p className={styles.excerpt}>{entry.body}</p>
          <Scope entry={entry} />
          {conflict ? (
            <Conflicts entry={entry} />
          ) : (
            entry.match_reason && <p>{entry.match_reason}</p>
          )}
          {missingEvidence && pending && (
            <p className={styles.warning}>
              {t(
                "还缺独立复验和反例检查。可补充证据，或单独写下已确认的内容。",
                "Independent verification and counterexample checks are pending. Provide evidence or write a separate confirmed entry.",
              )}
            </p>
          )}
          <div className={styles.row}>
            {canManage && !stale && !confirm && (
              <>
                {(pending || suspended) && !missingEvidence && !conflict && (
                  <button
                    type="button"
                    disabled={busy}
                    className={base.primary}
                    onClick={() => decide(suspended ? "resume" : "approve")}
                  >
                    {suspended
                      ? t("恢复使用", "Resume")
                      : t("批准使用", "Approve")}
                  </button>
                )}
                {pending && (
                  <button
                    type="button"
                    disabled={busy}
                    onClick={() => decide("reject")}
                  >
                    {t("拒绝", "Reject")}
                  </button>
                )}
                {entry.status === "proposed" && (
                  <button
                    type="button"
                    disabled={busy}
                    onClick={() => setConfirm("defer")}
                  >
                    {t("推迟", "Defer")}
                  </button>
                )}
                {active && (
                  <button
                    type="button"
                    disabled={busy}
                    onClick={() => decide("suspend")}
                  >
                    {t("暂停使用", "Suspend")}
                  </button>
                )}
                {(active || suspended) && (
                  <button
                    type="button"
                    disabled={busy}
                    onClick={() => setConfirm("revoke")}
                  >
                    {t("撤回", "Revoke")}
                  </button>
                )}
              </>
            )}
            <button
              type="button"
              className={base.ghost}
              aria-expanded={history}
              onClick={() => setHistory(!history)}
            >
              {t("历史", "History")}
            </button>
          </div>
          {confirm && !stale && (
            <div className={styles.stack}>
              {confirm === "defer" ? (
                <label>
                  {t("重新审核条件", "Review again when")}
                  <input
                    maxLength={500}
                    value={reason}
                    onChange={(event) => setReason(event.target.value)}
                  />
                </label>
              ) : (
                <p>
                  {t(
                    "撤回后，成员将无法再次获取这条记忆。",
                    "Members will no longer receive this memory.",
                  )}
                </p>
              )}
              <div className={styles.row}>
                <button
                  type="button"
                  disabled={busy}
                  onClick={() => setConfirm("")}
                >
                  {t("取消", "Cancel")}
                </button>
                <button
                  type="button"
                  disabled={busy || (confirm === "defer" && !reason.trim())}
                  onClick={() => decide(confirm)}
                >
                  {confirm === "defer"
                    ? t("确认推迟", "Confirm deferral")
                    : t("确认撤回", "Confirm revocation")}
                </button>
              </div>
            </div>
          )}
          {error && <p role="alert">{error}</p>}
          {stale && (
            <button type="button" onClick={refresh}>
              {t("重新读取", "Reload")}
            </button>
          )}
          {history && (
            <MemoryRead key={entry.generation} load={load}>
              {(data) => (
                <div className={styles.stack}>
                  {canManage && !stale && !confirm && (
                    <RevisionActions
                      entry={entry}
                      page={data}
                      busy={busy}
                      decide={decide}
                    />
                  )}
                  {(data.items ?? []).map((item) => (
                    <section key={item.revision} className={styles.record}>
                      <strong>
                        v{item.revision} ·{" "}
                        {item.match_reason === "conflict"
                          ? t("冲突待处理", "Conflict")
                          : label(item.status)}{" "}
                        · {formatDateTime(item.created_at)}
                      </strong>
                      <p className={styles.excerpt}>{item.body}</p>
                      <Scope entry={item} />
                    </section>
                  ))}
                </div>
              )}
            </MemoryRead>
          )}
        </div>
      )}
    </article>
  );
}
