import { useCallback, useContext, useState, type FormEvent } from "react";
import type { Message } from "../../api/client";
import {
  listMemories,
  proposeMemory,
  type MemoryEntry,
  type MemoryProposal,
} from "../../api/memories";
import { Modal } from "../../components/ui/Modal";
import { Select } from "../../components/ui/Select";
import { t } from "../../lib/i18n";
import base from "../../styles/base.module.css";
import styles from "../../styles/memory.module.css";
import {
  kinds,
  label,
  MemoryContext,
  MemoryRead,
  useMemoryCommand,
} from "./MemoryContext";
import { MemoryRecord } from "./MemoryRecord";

function toggle(list: string[], id: string) {
  return list.includes(id) ? list.filter((item) => item !== id) : [...list, id];
}

export function MemoryDialog({
  source,
  close,
  personal = false,
}: {
  source?: Message;
  close: () => void;
  personal?: boolean;
}) {
  const { workspace, workspaces, members } = useContext(MemoryContext)!;
  const { busy, error, stale, send } = useMemoryCommand();
  const [saved, setSaved] = useState<MemoryEntry>();
  const [another, setAnother] = useState(false);
  const [refresh, setRefresh] = useState(0);
  const reload = () => {
    setSaved(undefined);
    setAnother(false);
    setRefresh((n) => n + 1);
  };
  const [topic, setTopic] = useState("");
  const [kind, setKind] = useState(
    source?.role === "assistant" ? "knowledge" : "preference",
  );
  const [scope, setScope] = useState(personal ? "user" : "workspace");
  const [body, setBody] = useState(source?.content || "");
  const [expires, setExpires] = useState("");
  const [when, setWhen] = useState("");
  const [hints, setHints] = useState("");
  const [hard, setHard] = useState(false);
  const [member, setMember] = useState("");
  const [recipients, setRecipients] = useState(
    personal ? [] : members.map((item) => item.id),
  );
  const [projects, setProjects] = useState<string[]>([]);
  const [confirmed, setConfirmed] = useState(false);
  const selected = members
    .filter((item) => recipients.includes(item.id))
    .map((item) => item.id);
  const selectedProjects = workspaces
    .filter((item) => projects.includes(item.id))
    .map((item) => item.id);
  const cross = scope === "user";
  const load = useCallback(
    () => listMemories(workspace.id, { source_message_id: source?.id }),
    [workspace.id, source?.id],
  );
  const keywords = hints
    .split(/[,，\n]/)
    .map((word) => word.trim())
    .filter(Boolean);
  const invalidHints =
    keywords.length > 16 ||
    keywords.some((value) => Array.from(value).length > 80);
  const missingRecipient =
    scope === "member"
      ? !members.some((item) => item.id === member)
      : !selected.length;
  const tooLong = Array.from(body).length > 4000;
  const disabled =
    busy ||
    stale ||
    !topic.trim() ||
    !body.trim() ||
    tooLong ||
    invalidHints ||
    missingRecipient ||
    (cross && (!selectedProjects.length || !confirmed));
  function submit(event: FormEvent) {
    event.preventDefault();
    if (disabled) return;
    const input: Omit<MemoryProposal, "request_id"> = {
      topic: topic.trim(),
      kind,
      scope,
      body: body.trim(),
      applies_when: when.trim() || undefined,
      expires_at: expires ? new Date(expires).toISOString() : undefined,
      hints: keywords.length ? keywords : undefined,
      hard: (kind === "preference" && hard) || undefined,
      source_thread_id: source?.thread_id,
      source_message_id: source?.id,
      workspace_ids: cross ? selectedProjects : undefined,
      member_id: scope === "member" ? member : undefined,
      recipient_ids: scope === "member" ? undefined : selected,
    };
    const id = cross ? "" : workspace.id;
    void send(
      [id, input],
      (request_id) => proposeMemory(id, { ...input, request_id }),
      setSaved,
    );
  }
  const form = (
    <form
      className={styles.stack}
      onSubmit={submit}
      onChange={() => setConfirmed(false)}
    >
      <p>
        {workspace.name} ·{" "}
        {source
          ? source.role === "user"
            ? t("我的消息", "My message")
            : source.agent_name
          : t("手动填写", "Manual entry")}
      </p>
      {source?.content_truncated && (
        <p className={styles.warning}>
          {t(
            "当前仅显示部分原文，请核对摘录。",
            "Only part of the original message is shown. Check the excerpt.",
          )}
        </p>
      )}
      <label>
        {t("主题", "Topic")}
        <input
          required
          maxLength={120}
          value={topic}
          onChange={(event) => setTopic(event.target.value)}
        />
      </label>
      <label>
        {t("摘录", "Excerpt")}
        <textarea
          rows={4}
          required
          value={body}
          onChange={(event) => setBody(event.target.value)}
        />
      </label>
      {tooLong && (
        <p role="alert">
          {t("请缩短至 4000 字以内。", "Shorten to 4,000 characters.")}
        </p>
      )}
      <div className={styles.fields}>
        <label>
          {t("类型", "Type")}
          <Select
            aria-label={t("类型", "Type")}
            value={kind}
            onChange={(value) => {
              setKind(value);
              setConfirmed(false);
              setHard(false);
            }}
          >
            {kinds.map((value) => (
              <option key={value} value={value}>
                {label(value)}
              </option>
            ))}
          </Select>
        </label>
        <label>
          {t("适用范围", "Scope")}
          <Select
            aria-label={t("适用范围", "Scope")}
            value={scope}
            onChange={(value) => {
              setScope(value);
              setConfirmed(false);
              setRecipients(
                value === "user" ? [] : members.map((item) => item.id),
              );
            }}
          >
            <option value="workspace">{label("workspace")}</option>
            <option value="member">{label("member")}</option>
            {!source && <option value="user">{label("user")}</option>}
          </Select>
        </label>
      </div>
      {cross && (
        <fieldset>
          <legend>{t("允许的项目", "Allowed projects")}</legend>
          <div className={styles.row}>
            {workspaces.map((item) => (
              <label key={item.id} className={styles.check}>
                <input
                  type="checkbox"
                  checked={projects.includes(item.id)}
                  onChange={() => setProjects(toggle(projects, item.id))}
                />
                {item.name}
              </label>
            ))}
          </div>
          <p>
            {t(
              "接收成员须在每个所选项目中启用。",
              "Each recipient must be enabled in every selected project.",
            )}
          </p>
        </fieldset>
      )}
      <fieldset>
        <legend>{t("可见成员", "Recipients")}</legend>
        <div className={styles.row}>
          {members.map((item) => (
            <label key={item.id} className={styles.check}>
              {scope === "member" ? (
                <input
                  type="radio"
                  name="recipient"
                  value={item.id}
                  checked={member === item.id}
                  onChange={() => setMember(item.id)}
                />
              ) : (
                <input
                  type="checkbox"
                  checked={recipients.includes(item.id)}
                  onChange={() => setRecipients(toggle(recipients, item.id))}
                />
              )}
              {item.display_name}
            </label>
          ))}
          {!members.length &&
            t("本项目没有启用的成员。", "No enabled members in this project.")}
        </div>
      </fieldset>
      {kind === "preference" && (
        <label className={styles.check}>
          <input
            type="checkbox"
            checked={hard}
            onChange={() => setHard(!hard)}
          />
          {t("必须遵守，要求冲突时暂停执行", "Required. Pause on conflicts.")}
        </label>
      )}
      <label>
        {t("适用条件", "Applies when")}
        <input
          maxLength={500}
          value={when}
          onChange={(event) => setWhen(event.target.value)}
        />
      </label>
      <label>
        {t("有效至（可选）", "Expires at (optional)")}
        <input
          type="datetime-local"
          value={expires}
          onChange={(event) => setExpires(event.target.value)}
        />
      </label>
      <details>
        <summary>{t("检索线索", "Search hints")}</summary>
        <label>
          {t("关键词，用逗号分隔", "Comma-separated keywords")}
          <input
            value={hints}
            onChange={(event) => setHints(event.target.value)}
          />
        </label>
        {invalidHints && (
          <p role="alert">
            {t(
              "最多 16 项，每项不超过 80 字。",
              "Up to 16 hints of 80 characters each.",
            )}
          </p>
        )}
      </details>
      {cross && (
        <label className={styles.check}>
          <input
            type="checkbox"
            checked={confirmed}
            onChange={(event) => {
              event.stopPropagation();
              setConfirmed(!confirmed);
            }}
          />
          {t(
            "确认向所选项目和成员共享以上内容",
            "Confirm sharing this content with selected projects and members",
          )}
        </label>
      )}
      {error && <p role="alert">{error}</p>}
      <div className={styles.row}>
        <button type="button" onClick={close}>
          {t("取消", "Cancel")}
        </button>
        <button type="submit" className={base.primary} disabled={disabled}>
          {t("保存提案", "Save proposal")}
        </button>
      </div>
    </form>
  );
  return (
    <Modal title={t("记住", "Remember")} close={close}>
      {saved ? (
        <div className={styles.stack}>
          <MemoryRecord
            entry={saved}
            changed={setSaved}
            expanded
            personal={cross}
            refresh={source ? reload : close}
          />
          <button type="button" onClick={close}>
            {t("完成", "Done")}
          </button>
        </div>
      ) : source && !another ? (
        <MemoryRead key={refresh} load={load}>
          {(data) =>
            !data.items?.length ? (
              form
            ) : (
              <div className={styles.stack}>
                {data.items.map((item) => (
                  <MemoryRecord
                    key={item.id + ":" + item.revision}
                    entry={item}
                    changed={setSaved}
                    refresh={reload}
                    expanded={data.items.length === 1}
                  />
                ))}
                <button type="button" onClick={() => setAnother(true)}>
                  {t("再记一条", "Add another")}
                </button>
              </div>
            )
          }
        </MemoryRead>
      ) : (
        form
      )}
    </Modal>
  );
}
