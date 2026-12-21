import { useCallback, useContext, useEffect, useState } from "react";
import type { Message } from "../../api/client";
import { runMemories, type MemoryUse } from "../../api/memories";
import { Icon } from "../../components/ui/Icon";
import { t } from "../../lib/i18n";
import { normalizedAudience } from "../../lib/visibility";
import base from "../../styles/base.module.css";
import styles from "../../styles/memory.module.css";
import {
  label,
  memoryChanged,
  MemoryContext,
  MemoryRead,
  MemorySource,
} from "./MemoryContext";
import { MemoryDialog } from "./MemoryDialog";

export function MemoryActions({
  message,
  delivery = false,
}: {
  message: Message;
  delivery?: boolean;
}) {
  const project = useContext(MemoryContext);
  if (
    !project ||
    !project.memoryEnabled ||
    !message.id ||
    !message.thread_id ||
    normalizedAudience(message) !== "public" ||
    message.blind_batch_id ||
    message.visible_to?.length ||
    message.status !== "completed" ||
    (message.role !== "user" &&
      (message.role !== "assistant" || !message.attempt_id)) ||
    !message.content.trim()
  )
    return null;
  return (
    <Actions
      key={[
        project.workspace.id,
        message.id,
        message.run_id,
        message.attempt_id,
      ].join("/")}
      message={message}
      delivery={delivery}
    />
  );
}

function Actions({
  message,
  delivery,
}: {
  message: Message;
  delivery: boolean;
}) {
  const [remember, setRemember] = useState(false);
  const [expanded, setExpanded] = useState(false);
  useEffect(() => {
    if (!expanded) return;
    const clear = () => setExpanded(false);
    window.addEventListener(memoryChanged, clear);
    return () => window.removeEventListener(memoryChanged, clear);
  }, [expanded]);
  const load = useCallback(() => runMemories(message.run_id), [message.run_id]);
  const canInspect =
    !delivery &&
    message.role !== "user" &&
    !!message.run_id &&
    !!message.step_id &&
    !!message.agent_id;
  return (
    <div className={styles.actions} data-user={message.role === "user"}>
      <div className={styles.row}>
        <button
          type="button"
          className={base.ghost}
          onClick={() => setRemember(true)}
        >
          <Icon name="plus" size={13} />
          {delivery
            ? t("记住交付", "Remember delivery")
            : t("记住", "Remember")}
        </button>
        {canInspect && (
          <button
            type="button"
            className={base.ghost}
            aria-expanded={expanded}
            onClick={() => setExpanded(!expanded)}
          >
            <Icon name={expanded ? "up" : "down"} size={13} />
            {t("本次记忆", "Memory use")}
          </button>
        )}
      </div>
      {remember && (
        <MemoryDialog source={message} close={() => setRemember(false)} />
      )}
      {expanded && canInspect && (
        <MemoryRead load={load}>
          {(data) => (
            <UseDetails
              items={(data.items ?? []).filter(
                (item) =>
                  item.run_id === message.run_id &&
                  item.member_id === message.agent_id &&
                  item.step_id === message.step_id &&
                  !!message.attempt_id &&
                  item.attempt_id === message.attempt_id,
              )}
            />
          )}
        </MemoryRead>
      )}
    </div>
  );
}

function UseDetails({ items }: { items: MemoryUse[] }) {
  if (!items.length)
    return (
      <p>{t("这次回复没有记忆记录。", "No memory records for this reply.")}</p>
    );
  const groups = new Map<string, MemoryUse[]>();
  for (const item of items) {
    const key = item.memory_id + "/" + item.revision;
    const group = groups.get(key) ?? [];
    group.push(item);
    groups.set(key, group);
  }
  return (
    <div className={styles.stack}>
      {Array.from(groups, ([key, events]) => {
        const first = events[0];
        const excerpt = events.find((item) => item.excerpt)?.excerpt;
        const reason = events.find((item) => item.match_reason)?.match_reason;
        return (
          <section key={key} className={styles.record}>
            <div className={styles.row}>
              <strong>
                {first.topic || t("记忆", "Memory")} · v{first.revision}
              </strong>
              {first.scope && label(first.scope)}
              <MemorySource source={first} />
            </div>
            {reason && (
              <p>
                {t("匹配原因", "Match")} · {reason}
              </p>
            )}
            {excerpt && <p className={styles.excerpt}>{excerpt}</p>}
            {events.map((item, i) => (
              <div className={styles.row} key={i}>
                <span>{label(item.event)}</span>
                {item.channel &&
                  item.channel !== "member" &&
                  item.channel !== "read" && (
                    <small>{label(item.channel)}</small>
                  )}
                {item.reason && label(item.reason)}
                {item.event === "applied" &&
                  !item.output_ref &&
                  t("仅自述，未关联行动", "Self-report only, no action linked")}
              </div>
            ))}
            <details>
              <summary>{t("记录详情", "Event details")}</summary>
              {events.map((item, i) => (
                <p key={i}>
                  {label(item.event)} · {item.created_at}{" "}
                  <code>{item.output_ref || item.call_key}</code>
                </p>
              ))}
            </details>
          </section>
        );
      })}
    </div>
  );
}
