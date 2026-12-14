import { useState } from "react";
import type { Agent, Thread, Workspace } from "../../api/client";
import { Avatar } from "../../components/ui/Avatar";
import { BrandLogo } from "../../components/ui/BrandLogo";
import { Icon } from "../../components/ui/Icon";
import { t, useLanguage } from "../../lib/i18n";
import { formatDateTime } from "../../lib/presentation";
import { ThreadStatus } from "./Sidebar";
import styles from "../../styles/phone-home.module.css";

export function PhoneHome({
  workspace,
  threads,
  crew,
  members,
  counts,
  onThread,
  onOpenNav,
}: {
  workspace: Workspace;
  threads: Thread[];
  crew: Agent[];
  members: number;
  counts?: { open: number; completed: number };
  onThread: (id: string) => void;
  onOpenNav: () => void;
}) {
  useLanguage();
  const [filter, setFilter] = useState("");
  const query = filter.trim().toLowerCase();
  const pending: Thread[] = [];
  const recent: Thread[] = [];
  for (const thread of threads) {
    if (!thread.title.toLowerCase().includes(query)) continue;
    if (thread.pending_permissions || thread.open_questions)
      pending.push(thread);
    else recent.push(thread);
  }
  const search = t("搜索会话标题", "Search conversations");
  return (
    <section className={styles.home} data-phone-home="">
      <h1>
        <button type="button" onClick={onOpenNav}>
          <BrandLogo size={32} />
          <span>{workspace.name}</span>
          <Icon name="down" size={20} />
        </button>
      </h1>
      <p>
        {t(`${members} 位成员已就位`, `${members} members ready`)}
        {counts &&
          t(
            ` · ${counts.open} 个未完成 · ${counts.completed} 个已验收`,
            ` · ${counts.open} open · ${counts.completed} accepted`,
          )}
      </p>
      <label className={styles.search}>
        <Icon name="search" size={18} />
        <input
          type="search"
          aria-label={search}
          placeholder={search}
          value={filter}
          onChange={(event) => setFilter(event.currentTarget.value)}
        />
      </label>
      {pending.length > 0 && (
        <>
          <h2>
            {t("需要你", "Needs you")} <small>{pending.length}</small>
          </h2>
          <div className={styles.pending}>
            {pending.map((thread) => (
              <button
                key={thread.id}
                type="button"
                className={
                  thread.pending_permissions ? styles.approval : styles.question
                }
                onClick={() => onThread(thread.id)}
              >
                <ThreadStatus thread={thread} />
                <strong>{thread.title}</strong>
                <time dateTime={thread.updated_at}>
                  {formatDateTime(thread.updated_at)}
                </time>
              </button>
            ))}
          </div>
        </>
      )}
      <h2>
        {t("会话", "Conversations")} <small>{recent.length}</small>
      </h2>
      {recent.map((thread) => {
        const agent = crew.find((a) => a.id === thread.coordinator_id);
        return (
          <button
            className={styles.row}
            type="button"
            key={thread.id}
            onClick={() => onThread(thread.id)}
          >
            <Avatar
              name={agent?.display_name || thread.title}
              avatar={agent?.avatar}
              executor={agent?.executor}
            />
            <span className={styles.details}>
              <strong>{thread.title}</strong>
              <ThreadStatus thread={thread} />
            </span>
            <time dateTime={thread.updated_at}>
              {formatDateTime(thread.updated_at)}
            </time>
          </button>
        );
      })}
      {!recent.length && !pending.length && (
        <p>
          {query
            ? t("没有匹配的会话", "No matching conversations")
            : t("暂无会话", "No conversations yet")}
        </p>
      )}
    </section>
  );
}
