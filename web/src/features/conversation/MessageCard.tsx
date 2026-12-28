import { useMarkdownPreview } from "./useMarkdownPreview";
import { UserMessageActions, type EditMessage } from "./UserMessageActions";
import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import {
  messageContent,
  sourceOriginalMediaURL,
  statusText,
  type Artifact,
  type Message,
  type MessageContentPage,
  type Source,
  type Step,
} from "../../api/client";
import type { MediaEvidenceItem } from "../../lib/artifactMedia";
import {
  autoInlineMediaEnabled,
  collectMentionedMediaIds,
  sourceMediaKind,
  type FileRef,
  type MediaPreview,
} from "../../lib/fileRefs";
import { t, useLanguage } from "../../lib/i18n";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import layout from "../../styles/layout.module.css";
import conversation from "../../styles/conversation.module.css";
import {
  bytesLabel,
  errorText,
  formatMessageTime,
  messageModel,
  roleLabel,
} from "../../lib/presentation";
import { audienceBadge } from "../../lib/visibility";
import { Avatar } from "../../components/ui/Avatar";
import { LearningCitation, LearningReceipts } from "./LearningCitation";
import type { ChatReceipt, RecallAttribution } from "../../api/learning";
import { Icon } from "../../components/ui/Icon";
import { MediaEvidenceStrip } from "../../components/ui/InlineMedia";
import { Markdown, type MentionMember } from "../../components/ui/Markdown";

const cx = scoped(base, controls, layout, conversation);

/** Cursors are small, but a long read must not grow the page state forever. */
const MAX_CONTENT_CURSORS = 64;

/**
 * Maps a message status to its visual treatment. Terminal-good states stay
 * silent: the delivered message is the evidence. Live states pulse, failures
 * stand out.
 */
function messageStatusKind(status: string): "live" | "error" | "warn" | "done" {
  if (status === "processing" || status === "queued" || status === "running")
    return "live";
  if (status === "failed") return "error";
  if (status === "succeeded" || status === "completed" || status === "")
    return "done";
  return "warn";
}

export type CursorStack = { base: number; items: string[] };
const firstPage: CursorStack = { base: 0, items: [""] };

/** The exact page whose request failed, so Retry never reloads a good page. */
type PageFailure = { index: number; cursor: string; message: string };

/** Retains only the recent cursor window; `base` keeps absolute page numbers. */
export function rememberCursor(
  current: CursorStack,
  absolute: number,
  cursor: string,
): CursorStack {
  const relative = absolute - current.base;
  if (relative < 0) return { base: absolute, items: [cursor] };
  const items = current.items.slice(
    0,
    Math.min(relative, current.items.length),
  );
  items[relative] = cursor;
  let base = current.base;
  const drop = items.length - MAX_CONTENT_CURSORS;
  if (drop > 0) {
    items.splice(0, drop);
    base += drop;
  }
  return { base, items };
}

export function MessageCard({
  message,
  onEditMessage,
  readOnly = false,
  role,
  avatar,
  executor,
  members = [],
  threadID,
  sources,
  visualSources = [],
  artifacts,
  messages,
  steps,
  onOpenFile,
  onOpenMedia,
  onOpenSource,
  onOpenArtifact,
  final = false,
  runActive = false,
  activity,
  elapsed,
  workspaceID = "",
  learningReceipts,
  learningCitations,
  onOpenThread,
  onLearningChanged,
  retryLabel,
  retryDisabled = false,
  onRetry,
}: {
  message: Message;
  onEditMessage?: EditMessage;
  readOnly?: boolean;
  role?: string;
  avatar?: string;
  executor?: string;
  members?: MentionMember[];
  threadID?: string;
  sources?: Source[];
  visualSources?: Source[];
  artifacts?: Artifact[];
  messages?: Pick<Message, "id" | "agent_name" | "role">[];
  steps?: Pick<Step, "id" | "agent_name" | "role">[];
  onOpenFile?: (ref: FileRef) => void;
  onOpenMedia?: (preview: MediaPreview) => void;
  onOpenSource?: (id: string) => void;
  onOpenArtifact?: (artifact: Artifact) => void;
  /** Delivered results fill the member column so the run footer can align. */
  final?: boolean;
  /** Whether the parent collaboration run is actively executing. */
  runActive?: boolean;
  /** This member step's tool activity, shown above its reply. */
  activity?: ReactNode;
  elapsed?: ReactNode;
  workspaceID?: string;
  learningReceipts?: ChatReceipt[];
  learningCitations?: RecallAttribution[];
  onOpenThread?: (wsID: string, threadID: string) => void;
  onLearningChanged?: () => void;
  /** A precise member retry stays beside the reply it replaces. */
  retryLabel?: string;
  retryDisabled?: boolean;
  onRetry?: () => void;
}) {
  useLanguage();
  const user = message.role === "user";
  const model = user ? "" : messageModel(message);
  const [open, setOpen] = useState(false);
  const [page, setPage] = useState<MessageContentPage>();
  // Page indexes are absolute; base is the first cursor still retained.
  const [pageIndex, setPageIndex] = useState(0);
  const [stack, setStack] = useState(firstPage);
  const [loading, setLoading] = useState(false);
  const [failure, setFailure] = useState<PageFailure>();
  // A different message or run must never receive a response started for the old one.
  const generation = useRef(0);
  const record = `${message.run_id}:${message.id}`;

  useEffect(() => {
    generation.current++;
    setOpen(false);
    setPage(undefined);
    setPageIndex(0);
    setStack(firstPage);
    setLoading(false);
    setFailure(undefined);
  }, [record]);

  const load = useCallback(
    async (nextIndex: number, cursor: string) => {
      const request = ++generation.current;
      setLoading(true);
      setFailure(undefined);
      try {
        const result = await messageContent(message.run_id, message.id, cursor);
        if (request !== generation.current) return;
        setPage(result);
        setPageIndex(nextIndex);
        setStack((current) => rememberCursor(current, nextIndex, cursor));
      } catch (error) {
        if (request === generation.current)
          setFailure({ index: nextIndex, cursor, message: errorText(error) });
      } finally {
        if (request === generation.current) setLoading(false);
      }
    },
    [message.run_id, message.id],
  );

  const cursorAt = (absolute: number) => {
    const relative = absolute - stack.base;
    return relative >= 0 && relative < stack.items.length
      ? stack.items[relative]
      : "";
  };
  const expand = () => {
    setOpen(true);
    void load(pageIndex, cursorAt(pageIndex));
  };
  const collapse = () => {
    generation.current++;
    setOpen(false);
    setLoading(false);
  };
  const total = page?.content_bytes ?? message.content_bytes ?? 0;
  const generating = message.status === "processing";
  // Snapshot cursors never see later appended text; offer an explicit jump to
  // the newest snapshot instead of silently moving the reader.
  const hasNewContent =
    !!page && (message.content_bytes ?? 0) > (page.content_bytes ?? 0);
  const shown = useMarkdownPreview(
    open && page ? page.content : message.content,
    generating && !open,
  );
  const effectiveSources = useMemo(() => {
    if (!visualSources.length) return sources;
    if (!sources?.length) return visualSources;
    const seen = new Set(sources.map((s) => s.id));
    const merged = [...sources];
    for (const item of visualSources) {
      if (!seen.has(item.id)) {
        seen.add(item.id);
        merged.push(item);
      }
    }
    return merged.length === sources.length ? sources : merged;
  }, [sources, visualSources]);
  const mentionedMediaIds = useMemo(() => {
    if (!shown || visualSources.length === 0) return new Set<string>();
    return collectMentionedMediaIds(shown, effectiveSources ?? visualSources, {
      includeAutoInline: autoInlineMediaEnabled(onOpenMedia),
      numberedSources: visualSources,
    });
  }, [shown, effectiveSources, visualSources, onOpenMedia]);
  const unmentionedMediaItems = useMemo<MediaEvidenceItem[]>(() => {
    return visualSources
      .filter((s) => !mentionedMediaIds.has(s.id))
      .map((srcItem) => {
        const kind = sourceMediaKind(srcItem) ?? "image";
        const mediaURL = sourceOriginalMediaURL(srcItem.id);
        const mediaTitle =
          srcItem.title ||
          srcItem.path ||
          (kind === "video"
            ? t("验收视频", "Video evidence")
            : t("验收截图", "Visual evidence"));
        return {
          id: srcItem.id,
          kind,
          src: mediaURL,
          title: mediaTitle,
          downloadUrl: mediaURL,
          mimeType: srcItem.media_type || undefined,
          sourceId: srcItem.id,
          path: srcItem.path || undefined,
        };
      });
  }, [visualSources, mentionedMediaIds]);
  const retryTarget = retryLabel || message.agent_name || t("成员", "member");
  const badge = audienceBadge(message, members);
  const statusKind = messageStatusKind(message.status);
  const spineActive = runActive || statusKind === "live";
  return (
    <article
      id={"message-" + message.id}
      tabIndex={-1}
      data-source-message={
        location.hash === "#message-" + encodeURIComponent(message.id)
          ? "true"
          : undefined
      }
      className={cx(
        `message ${user ? "user-message" : "member-message"} ${final ? "final-message" : ""} ${badge ? `audience-card-${badge.kind}` : ""}`,
      )}
      aria-label={user ? t("你的消息", "Your message") : undefined}
    >
      {!user && (
        <div
          className={cx("message-spine-col")}
          data-spine-live={spineActive ? "true" : undefined}
        >
          <Avatar
            name={message.agent_name}
            avatar={avatar}
            executor={executor}
          />
          <span className={cx("message-spine-line")} aria-hidden="true">
            {spineActive && <span className={cx("message-spine-beam")} />}
          </span>
        </div>
      )}
      <div className={cx("message-content")}>
        <div className={cx("message-meta")}>
          <strong>{user ? t("你", "You") : message.agent_name}</strong>
          {model && <small className={cx("message-model")}>{model}</small>}
          {role && <span className={cx("role-chip")}>{roleLabel(role)}</span>}
          {badge && (
            <span
              className={cx(`audience-badge audience-${badge.kind}`)}
              title={badge.title}
              data-testid="audience-badge"
            >
              <Icon name={badge.icon} size={11} />
              <span>{badge.label}</span>
            </span>
          )}
          <time dateTime={message.created_at}>
            {formatMessageTime(message.created_at)}
          </time>
          {elapsed}
          {user && (
            <UserMessageActions
              key={record}
              message={message}
              readOnly={readOnly}
              onEdit={onEditMessage}
            />
          )}
          {messageStatusKind(message.status) !== "done" && (
            <small
              className={cx(`status-${messageStatusKind(message.status)}`)}
            >
              {statusText[message.status]}
            </small>
          )}
        </div>
        <div className={cx("message-body")}>
          {!user && activity}
          {(user || shown || !generating || !activity) && (
            <div className={cx(!user && activity ? "message-result" : "")}>
              <Markdown
                text={
                  shown ||
                  (user
                    ? ""
                    : generating
                      ? t("正在准备回复…", "Preparing reply…")
                      : t(
                          "本次回复没有正文。",
                          "This reply has no text content.",
                        ))
                }
                members={members}
                threadID={threadID}
                sources={user ? undefined : effectiveSources}
                visualSources={user ? undefined : visualSources}
                artifacts={user ? undefined : artifacts}
                messages={user ? undefined : messages}
                steps={user ? undefined : steps}
                resolveInternalRefs={!user}
                onOpenFile={user ? undefined : onOpenFile}
                onOpenMedia={user ? undefined : onOpenMedia}
                onOpenSource={user ? undefined : onOpenSource}
                onOpenArtifact={user ? undefined : onOpenArtifact}
              />
            </div>
          )}
          {!user && unmentionedMediaItems.length > 0 && (
            <MediaEvidenceStrip
              items={unmentionedMediaItems}
              variant="compact"
              showCaption
              onOpenMedia={onOpenMedia}
              testId="visual-evidence-strip"
              ariaLabel={t("视觉验收证据", "Visual evidence")}
              className={cx("visual-evidence-strip")}
            />
          )}
        </div>
        {onRetry && (
          <div className={cx("message-retry")}>
            <button
              type="button"
              className={cx("ghost small")}
              aria-label={t(`重试 ${retryTarget}`, `Retry ${retryTarget}`)}
              title={t(
                "只补跑该成员并保留已有上下文",
                "Retries only this member while preserving existing context",
              )}
              disabled={retryDisabled}
              onClick={onRetry}
            >
              <Icon name="refresh" size={14} />
              {t(`重试 ${retryTarget}`, `Retry ${retryTarget}`)}
            </button>
          </div>
        )}
        {learningReceipts && learningReceipts.length > 0 && (
          <LearningReceipts
            receipts={learningReceipts}
            workspaceID={workspaceID}
            onChanged={onLearningChanged}
          />
        )}
        {!user && learningCitations && learningCitations.length > 0 && (
          <LearningCitation
            citations={learningCitations}
            fallbackWorkspaceID={workspaceID}
            onOpenThread={onOpenThread}
            onChanged={onLearningChanged}
          />
        )}
        {message.content_truncated && (
          <div className={cx("message-content-paging")}>
            <small className={cx("muted")}>
              {generating
                ? t(
                    `正在生成 · 已生成 ${bytesLabel(message.content_bytes ?? total)}`,
                    `Generating · ${bytesLabel(message.content_bytes ?? total)} generated`,
                  )
                : open
                  ? hasNewContent
                    ? t(
                        `已生成 ${bytesLabel(message.content_bytes ?? total)} · 当前页为较早快照`,
                        `Generated ${bytesLabel(message.content_bytes ?? total)} · Viewing an earlier snapshot`,
                      )
                    : t(
                        `全文 ${bytesLabel(total)}`,
                        `Full text ${bytesLabel(total)}`,
                      )
                  : t(
                      `全文 ${bytesLabel(total)} · 当前为部分预览`,
                      `Full text ${bytesLabel(total)} · Showing preview`,
                    )}
              {open && page?.has_more
                ? t(" · 还有更多内容", " · More content available")
                : ""}
            </small>
            {open && loading && (
              <small className={cx("muted")} role="status">
                {t("正在加载全文…", "Loading full text…")}
              </small>
            )}
            {open && failure && (
              <span className={cx("error")} role="alert">
                {failure.message}
                <button
                  type="button"
                  className={cx("ghost small")}
                  aria-label={t("重新加载全文", "Reload full text")}
                  onClick={() => void load(failure.index, failure.cursor)}
                >
                  {t("重试", "Retry")}
                </button>
              </span>
            )}
            {open && page && (
              <span className={cx("paging-actions")}>
                <button
                  type="button"
                  className={cx("ghost small")}
                  aria-label={t("查看上一页全文", "Previous page of full text")}
                  disabled={
                    pageIndex === 0 || loading || pageIndex - 1 < stack.base
                  }
                  onClick={() =>
                    void load(pageIndex - 1, cursorAt(pageIndex - 1))
                  }
                >
                  {t("上一页", "Previous")}
                </button>
                {pageIndex > 0 && pageIndex - 1 < stack.base && (
                  <button
                    type="button"
                    className={cx("ghost small")}
                    aria-label={t("回到第一页全文", "First page of full text")}
                    disabled={loading}
                    onClick={() => void load(0, "")}
                  >
                    {t("第一页", "First page")}
                  </button>
                )}
                <small className={cx("muted")}>
                  {t(`第 ${pageIndex + 1} 页`, `Page ${pageIndex + 1}`)}
                </small>
                <button
                  type="button"
                  className={cx("ghost small")}
                  aria-label={t("查看下一页全文", "Next page of full text")}
                  disabled={!page.has_more || loading}
                  onClick={() =>
                    void load(pageIndex + 1, page.next_cursor ?? "")
                  }
                >
                  {t("下一页", "Next")}
                </button>
                {hasNewContent && (
                  <button
                    type="button"
                    className={cx("ghost small")}
                    aria-label={t("查看最新全文", "View latest full text")}
                    disabled={loading}
                    onClick={() => void load(0, "")}
                  >
                    {t("查看最新全文", "View latest full text")}
                  </button>
                )}
              </span>
            )}
            <button
              type="button"
              className={cx("ghost small")}
              aria-expanded={open}
              aria-label={
                open
                  ? t("收起全文", "Collapse full text")
                  : t("展开全文", "Expand full text")
              }
              onClick={open ? collapse : expand}
            >
              {open
                ? t("收起全文", "Collapse full text")
                : t("展开全文", "Expand full text")}
            </button>
          </div>
        )}
      </div>
    </article>
  );
}
