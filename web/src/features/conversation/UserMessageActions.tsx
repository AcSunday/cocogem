import { useEffect, useRef, useState } from "react";
import { messageContent, type Message } from "../../api/client";
import { Icon } from "../../components/ui/Icon";
import { t, useLanguage } from "../../lib/i18n";
import styles from "../../styles/conversation.module.css";

export type EditMessage = (
  message: Message,
  text: string,
  readOnly: boolean,
) => void;

// Read the original, including any paged tail, only on explicit action.
async function originalText(message: Message) {
  if (!message.content_truncated) return message.content;
  const chunks: string[] = [];
  const seen = new Set<string>();
  let cursor = "";
  for (;;) {
    const page = await messageContent(message.run_id, message.id, cursor);
    chunks.push(page.content);
    if (!page.has_more) return chunks.join("");
    if (!page.next_cursor || seen.has(page.next_cursor))
      throw new Error("Invalid message cursor");
    cursor = page.next_cursor;
    seen.add(cursor);
  }
}

export function UserMessageActions({
  message,
  readOnly,
  onEdit,
}: {
  message: Message;
  readOnly: boolean;
  onEdit?: EditMessage;
}) {
  useLanguage();
  const [status, setStatus] = useState<"copy" | "edit" | "copied" | "failed">();
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);
  useEffect(() => {
    if (status !== "copied" && status !== "failed") return;
    const timer = setTimeout(() => setStatus(undefined), 2200);
    return () => clearTimeout(timer);
  }, [status]);
  async function act(kind: "edit" | "copy") {
    setStatus(kind);
    try {
      const text = await originalText(message);
      if (!mounted.current) return;
      if (kind === "edit") {
        onEdit?.(message, text, readOnly);
        setStatus(undefined);
      } else {
        await navigator.clipboard.writeText(text);
        setStatus("copied");
      }
    } catch {
      setStatus("failed");
    }
  }
  const busy = status === "edit" || status === "copy";
  const copyLabel =
    status === "copied" ? t("已复制", "Copied") : t("复制消息", "Copy message");
  const editLabel = t("重新编辑", "Edit again");
  return (
    <span className={styles["message-actions"]}>
      {status === "failed" && (
        <span role="status">
          {t("操作失败，请重试", "Couldn’t complete. Try again.")}
        </span>
      )}
      <button
        type="button"
        disabled={busy}
        aria-label={copyLabel}
        title={copyLabel}
        onClick={() => void act("copy")}
      >
        <Icon name={status === "copied" ? "check" : "copy"} size={14} />
      </button>
      {onEdit && (
        <button
          type="button"
          disabled={busy}
          aria-label={editLabel}
          title={t("将原文放入输入框", "Edit this text in the composer")}
          onClick={() => void act("edit")}
        >
          <Icon name="edit" size={14} />
        </button>
      )}
    </span>
  );
}
