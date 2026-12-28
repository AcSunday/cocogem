import { Select } from "../../components/ui/Select";
import {
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type FormEvent,
  type ReactNode,
} from "react";
import { createPortal } from "react-dom";
import type { Agent, Artifact, Routing, Step } from "../../api/client";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import layout from "../../styles/layout.module.css";
import conversation from "../../styles/conversation.module.css";
import panels from "../../styles/panels.module.css";
import { memberLabel, runErrorText, errorText } from "../../lib/presentation";
import { t, useLanguage } from "../../lib/i18n";
import { isIMECommitKeyEvent } from "../../lib/ime";
import {
  applyMention,
  mentionAt,
  mentionMatches,
  useMentionMenu,
} from "../../lib/mention";
import { revealOption, useAnchoredOverlay } from "../../lib/overlay";
import {
  CLI_LABELS,
  orderedCrew,
  catAccent,
  roleSummary,
} from "../../lib/roster";
import { Avatar } from "../../components/ui/Avatar";
import { Icon } from "../../components/ui/Icon";

const cx = scoped(base, controls, layout, conversation, panels);

/** A selected original stays local until the user actually sends it. */
export type ComposerAttachment = {
  id: string;
  title: string;
  file_name?: string;
  kind?: string;
  parse_error?: string;
};

function fitText(textarea: HTMLTextAreaElement) {
  textarea.style.height = "auto";
  textarea.style.height = String(textarea.scrollHeight) + "px";
}

export function Composer({
  homeName,
  agents,
  allAgents,
  draft,
  setDraft,
  artifactRef,
  clearArtifactRef,
  attachments = [],
  uploading = false,
  onAttach,
  onRemoveAttachment,
  coordinator,
  executionMode,
  onExecutionModeChange,
  planOnly = false,
  onPlanOnlyChange,
  privateMode = false,
  onPrivateModeChange,
  privateVisibleTo = [],
  onPrivateVisibleToChange,
  routing,
  error,
  onDismissError,
  failureNoticeID,
  failedSteps = [],
  onRetryMember,
  active,
  canceling,
  busy,
  disabled,
  pending,
  onSend,
  onStop,
}: {
  homeName?: string;
  agents: Agent[];
  allAgents: Agent[];
  draft: string;
  setDraft: (value: string) => void;
  artifactRef?: Artifact;
  clearArtifactRef: () => void;
  attachments?: ComposerAttachment[];
  uploading?: boolean;
  onAttach?: (file: File) => void;
  onRemoveAttachment?: (id: string) => void;
  coordinator?: { name: string; fallback: boolean };
  executionMode?: string;
  onExecutionModeChange?: (mode: string) => Promise<void> | void;
  /** This turn is analysis-only; it never writes or changes the global mode. */
  planOnly?: boolean;
  onPlanOnlyChange?: (value: boolean) => void;
  /** Sends this turn in a private audience whitelist visible only to selected members and the user. */
  privateMode?: boolean;
  onPrivateModeChange?: (value: boolean) => void;
  privateVisibleTo?: string[];
  onPrivateVisibleToChange?: (ids: string[]) => void;
  routing?: Routing;
  error?: string;
  onDismissError?: () => void;
  failureNoticeID?: string;
  failedSteps?: Step[];
  onRetryMember?: (stepID: string) => void;
  active: boolean;
  canceling: boolean;
  busy: boolean;
  disabled: boolean;
  pending?: ReactNode;
  onSend: () => void;
  onStop: () => void;
}) {
  useLanguage();
  const input = useRef<HTMLTextAreaElement>(null);
  const [editing, setEditing] = useState(false);
  const composing = useRef(false);
  const lastCompositionEndAt = useRef(0);
  const canSend = !busy && !disabled && !!draft.trim();
  const [caret, setCaret] = useState(0);
  const [dismissed, setDismissed] = useState(-1);
  const [dismissedRouting, setDismissedRouting] = useState<Routing>();
  const [dismissedFailure, setDismissedFailure] = useState("");
  const mention = mentionAt(draft, caret);
  const matches =
    mention && mention.start !== dismissed
      ? mentionMatches(orderedCrew(agents), mention.query)
      : [];
  const options = matches;
  const menu = useMentionMenu(mention?.query, options.length);
  const { index } = menu;
  const composerRef = useRef<HTMLFormElement>(null);
  const mentionList = useRef<HTMLUListElement>(null);
  useAnchoredOverlay(options.length > 0, composerRef, mentionList, {
    maxWidth: 320,
    gap: 10,
    minWidth: 280,
    preferAbove: true,
    limitHeight: 280,
  });
  useLayoutEffect(() => {
    const list = mentionList.current;
    const option = list?.children[index];
    if (list && option instanceof HTMLElement) revealOption(list, option);
  }, [index, options.length]);
  // A completion restores focus/caret on the next frame. Editing or moving the
  // caret before that frame runs owns the selection now, so a stale callback
  // must never pull the caret back (Shift+Enter would land at the old offset).
  const caretFrame = useRef(0);
  const caretRevision = useRef(0);
  const pendingCaret = useRef<
    { text: string; caret: number; revision: number } | undefined
  >(undefined);
  const restoringCaret = useRef(false);
  const cancelPendingCaret = () => {
    if (caretFrame.current) cancelAnimationFrame(caretFrame.current);
    caretFrame.current = 0;
    pendingCaret.current = undefined;
  };
  const restoreCaret = (text: string, caret: number) => {
    const textarea = input.current;
    // Without a live textarea there is nothing to restore; also skip if the
    // user has already moved focus into another control.
    if (
      !textarea ||
      (document.activeElement &&
        document.activeElement !== textarea &&
        document.activeElement !== document.body)
    )
      return;
    const revision = caretRevision.current;
    cancelPendingCaret();
    pendingCaret.current = { text, caret, revision };
    caretFrame.current = requestAnimationFrame(() => {
      caretFrame.current = 0;
      pendingCaret.current = undefined;
      const element = input.current;
      if (!element) return;
      // A later edit, external draft change or selection change wins.
      if (revision !== caretRevision.current) return;
      if (element.value !== text) return;
      const active = document.activeElement;
      if (active && active !== element && active !== document.body) return;
      if (active !== element) element.focus();
      if (element.selectionStart !== caret || element.selectionEnd !== caret) {
        restoringCaret.current = true;
        element.setSelectionRange(caret, caret);
        restoringCaret.current = false;
      }
    });
  };
  const pick = (agent: Agent) => {
    if (!mention) return;
    const next = applyMention(draft, mention.start, caret, agent.handle);
    setDraft(next.text);
    setCaret(next.caret);
    restoreCaret(next.text, next.caret);
  };
  const pickOption = (position: number) => pick(matches[position]);
  useEffect(
    () => () => {
      if (caretFrame.current) cancelAnimationFrame(caretFrame.current);
      caretFrame.current = 0;
    },
    [],
  );
  const routeLabel = routing
    ? (routing.targets ?? [])
        .map((id) => allAgents.find((agent) => agent.id === id)?.display_name)
        .filter(Boolean)
        .join(t("、", ", "))
    : "";
  const [modeError, setModeError] = useState("");
  const clarification =
    routing !== dismissedRouting ? routing?.clarification : "";
  const failedNotice =
    !!failureNoticeID &&
    failureNoticeID !== dismissedFailure &&
    failedSteps.length > 0;
  const notice =
    error ||
    modeError ||
    clarification ||
    (failedNotice
      ? t(
          "成员回复未完成，已完成的回复会保留。重试只补跑该成员并保留上下文。",
          "A member reply did not finish; completed replies are preserved. Retrying re-runs only that member with saved context.",
        )
      : "");
  const dismissNotice = () => {
    if (error) onDismissError?.();
    else if (modeError) setModeError("");
    else if (clarification) setDismissedRouting(routing);
    else setDismissedFailure(failureNoticeID || "");
    input.current?.focus();
  };
  const [modeSaving, setModeSaving] = useState(false);
  const changeMode = async (next: string) => {
    if (!onExecutionModeChange || next === executionMode || modeSaving) return;
    setModeSaving(true);
    setModeError("");
    try {
      await onExecutionModeChange(next);
    } catch (failure) {
      setModeError(errorText(failure));
    } finally {
      setModeSaving(false);
    }
  };
  const hintButton = useRef<HTMLButtonElement>(null);
  const hintTooltip = useRef<HTMLDivElement>(null);
  const hintPointerFocus = useRef(false);
  const hintID = useId();
  const [hintHovered, setHintHovered] = useState(false);
  const [hintFocused, setHintFocused] = useState(false);
  const [hintIntent, setHintIntent] = useState<"none" | "open" | "closed">(
    "none",
  );
  const hintOpen =
    hintIntent === "open" ||
    (hintIntent !== "closed" && (hintHovered || hintFocused));
  const [hintPlacement, setHintPlacement] = useState<"top" | "bottom">("top");
  const [hintBox, setHintBox] = useState({ top: 0, left: 0, width: 280 });
  useLayoutEffect(() => {
    if (!hintOpen) return;
    let frame = 0;
    const place = () => {
      const button = hintButton.current;
      if (!button) return;
      const rect = button.getBoundingClientRect();
      const viewport = window.visualViewport;
      const width = Math.min(
        280,
        Math.max(0, (viewport?.width ?? window.innerWidth) - 16),
      );
      const viewportHeight = viewport?.height ?? window.innerHeight;
      const viewportWidth = viewport?.width ?? window.innerWidth;
      const offsetTop = viewport?.offsetTop ?? 0;
      const offsetLeft = viewport?.offsetLeft ?? 0;
      const height = hintTooltip.current?.offsetHeight || 72;
      const margin = 8;
      const gap = 8;
      const above = rect.top - offsetTop - gap - margin;
      const below = offsetTop + viewportHeight - rect.bottom - gap - margin;
      const placement = above >= height || above >= below ? "top" : "bottom";
      const top =
        placement === "top"
          ? Math.max(offsetTop + margin, rect.top - gap - height)
          : Math.max(
              offsetTop + margin,
              Math.min(
                offsetTop + viewportHeight - margin - height,
                rect.bottom + gap,
              ),
            );
      const left = Math.max(
        offsetLeft + margin,
        Math.min(
          rect.right - width,
          offsetLeft + viewportWidth - width - margin,
        ),
      );
      setHintPlacement(placement);
      setHintBox({ top, left, width });
    };
    place();
    const schedule = () => {
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(place);
    };
    window.addEventListener("resize", schedule);
    window.addEventListener("scroll", schedule, true);
    const viewport = window.visualViewport;
    viewport?.addEventListener("resize", schedule);
    viewport?.addEventListener("scroll", schedule);
    return () => {
      cancelAnimationFrame(frame);
      window.removeEventListener("resize", schedule);
      window.removeEventListener("scroll", schedule, true);
      viewport?.removeEventListener("resize", schedule);
      viewport?.removeEventListener("scroll", schedule);
    };
  }, [hintOpen]);
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (canSend) {
      setDismissed(mention?.start ?? -1);
      onSend();
    }
  };
  const placeholder = disabled
    ? t(
        "先创建一个工作空间，再开始提问",
        "Create a project first to start asking questions",
      )
    : active
      ? t(
          "补充说明会在当前步骤完成后应用…",
          "Your note will apply after the current step finishes…",
        )
      : homeName
        ? t(
            "向「" + homeName + "」发起一个新目标，输入 @ 可直接点名某只猫猫…",
            "Start a new goal in " + homeName + ", or type @ to mention a cat…",
          )
        : t(
            "追问进展、补充约束，或输入 @ 点名猫猫接力…",
            "Ask for progress, add constraints, or type @ to hand off…",
          );
  useLayoutEffect(() => {
    if (input.current) fitText(input.current);
  }, [draft, placeholder]);

  useLayoutEffect(() => {
    const textarea = input.current;
    if (!textarea || typeof ResizeObserver === "undefined") return;
    let width = 0;
    const observer = new ResizeObserver(([entry]) => {
      // A height adjustment must not schedule another adjustment.
      if (entry.contentRect.width === width) return;
      width = entry.contentRect.width;
      fitText(textarea);
    });
    observer.observe(textarea);
    return () => observer.disconnect();
  }, []);

  return (
    <form
      ref={composerRef}
      className={cx("composer")}
      data-composer=""
      data-plan-only={planOnly || undefined}
      data-idle={
        (!editing && !draft && !active && !busy && !privateMode && !planOnly) ||
        undefined
      }
      onBlur={(event) => {
        // Keep controls mounted while focus moves from the textarea to a chip.
        if (!event.currentTarget.contains(event.relatedTarget))
          setEditing(false);
      }}
      onSubmit={submit}
    >
      {notice && (
        <div
          className={cx("composer-notice")}
          role={error || modeError ? "alert" : "status"}
          data-tone={!error && !modeError && failedNotice ? "warn" : undefined}
        >
          <Icon
            name={
              error || modeError ? "alert" : failedNotice ? "alert" : "info"
            }
            size={15}
          />
          <span className={cx("composer-notice-body")}>
            {notice}
            {failedNotice &&
              !error &&
              !modeError &&
              !clarification &&
              failedSteps.map((step) => (
                <span key={step.id} className={cx("composer-member-failure")}>
                  <span>
                    {step.agent_name || t("成员", "Member")}
                    {t("：", ": ")}
                    {runErrorText(
                      step.error || t("回复未完成", "Reply did not finish"),
                    )}
                  </span>
                  <button
                    type="button"
                    className={cx("composer-retry")}
                    disabled={busy || active}
                    onClick={() => onRetryMember?.(step.id)}
                    title={t(
                      "只补跑该成员，已完成成员的结果会保留",
                      "Retries only this member; completed members' results are preserved",
                    )}
                  >
                    <Icon name="refresh" size={13} />
                    {t(
                      `重试 ${step.agent_name || "成员"}`,
                      `Retry ${step.agent_name || "member"}`,
                    )}
                  </button>
                </span>
              ))}
          </span>
          <button
            type="button"
            className={cx("composer-notice-close")}
            aria-label={
              error
                ? t("关闭错误提示", "Dismiss error")
                : t("关闭提示", "Dismiss notice")
            }
            title={t("关闭提示", "Dismiss notice")}
            onClick={dismissNotice}
          >
            <Icon name="close" size={12} />
          </button>
        </div>
      )}
      {pending}
      {artifactRef && (
        <div className={cx("reference-pill")}>
          <span>
            {t("引用：", "Ref: ")}
            {artifactRef.title} v{artifactRef.version}
          </span>
          <button
            type="button"
            className={cx("icon-button small")}
            aria-label={t("移除产物引用", "Remove deliverable reference")}
            onClick={clearArtifactRef}
          >
            <Icon name="close" size={14} />
          </button>
        </div>
      )}
      {uploading && (
        <p className={cx("notice")} role="status">
          {t("正在解析并保存资料…", "Parsing and saving attachments…")}
        </p>
      )}
      {attachments.map((attachment) => (
        <div className={cx("reference-pill")} key={attachment.id}>
          <span title={attachment.parse_error || undefined}>
            {t("资料：", "Attachment: ")}
            {attachment.file_name || attachment.title}
            {attachment.kind ? ` · ${attachment.kind}` : ""}
          </span>
          {onRemoveAttachment && (
            <button
              type="button"
              className={cx("icon-button small")}
              aria-label={t(
                `移除资料 ${attachment.file_name || attachment.title}`,
                `Remove attachment ${attachment.file_name || attachment.title}`,
              )}
              onClick={() => onRemoveAttachment(attachment.id)}
            >
              <Icon name="close" size={14} />
            </button>
          )}
        </div>
      ))}
      {options.length > 0 &&
        createPortal(
          <ul
            ref={mentionList}
            className={cx("mention-options")}
            role="listbox"
            id="composer-options"
            aria-label={t("选择成员", "Select member")}
          >
            {matches.map((agent, i) => {
              const cliKey = agent.executor?.trim().toLowerCase() ?? "";
              const cliName = CLI_LABELS[cliKey] ?? agent.executor ?? "";
              return (
                <li
                  key={agent.id}
                  id={`composer-option-${agent.id}`}
                  role="option"
                  aria-selected={i === index}
                  onMouseDown={(event) => event.preventDefault()}
                  onClick={() => pickOption(i)}
                >
                  <span className={cx("mention-avatar")}>
                    <Avatar
                      name={agent.display_name || memberLabel(agent)}
                      avatar={agent.avatar}
                      executor={agent.executor}
                      showBadge={false}
                      size={28}
                    />
                  </span>
                  <span className={cx("mention-meta")}>
                    <span className={cx("mention-identity")}>
                      <strong>
                        {agent.display_name || memberLabel(agent)}
                      </strong>
                      <span className={cx("mention-handle")}>
                        @{agent.handle}
                      </span>
                    </span>
                    {agent.role_description ? (
                      <span
                        className={cx("mention-role")}
                        title={agent.role_description}
                      >
                        {roleSummary(agent)}
                      </span>
                    ) : null}
                  </span>
                  {cliName ? (
                    <span
                      className={cx("mention-cli")}
                      style={{ color: catAccent(agent, i) }}
                    >
                      {cliName}
                    </span>
                  ) : null}
                </li>
              );
            })}
          </ul>,
          document.body,
        )}
      {privateMode &&
        !active &&
        onPrivateVisibleToChange &&
        agents.length > 0 && (
          <div
            className={cx("composer-private-bar")}
            role="group"
            aria-label={t("私密可见成员", "Private audience members")}
            data-testid="composer-private-bar"
          >
            <span className={cx("composer-private-label")}>
              <Icon name="lock" size={12} />
              {t("私密仅可见：", "Private visible to:")}
            </span>
            <div className={cx("composer-private-members")}>
              {agents.map((agent) => {
                const selected = privateVisibleTo.includes(agent.id);
                return (
                  <button
                    key={agent.id}
                    type="button"
                    className={cx("private-member-chip")}
                    aria-pressed={selected}
                    disabled={disabled || busy || active}
                    onClick={() => {
                      const next = selected
                        ? privateVisibleTo.filter((id) => id !== agent.id)
                        : [...privateVisibleTo, agent.id];
                      onPrivateVisibleToChange(next);
                    }}
                  >
                    {agent.display_name}
                  </button>
                );
              })}
            </div>
          </div>
        )}
      <div className={cx("composer-input-wrap")}>
        <button
          ref={hintButton}
          type="button"
          className={cx("composer-hint")}
          aria-label={t("输入提示：@ 指定成员", "Input tip: @mention a member")}
          aria-describedby={hintOpen ? hintID : undefined}
          data-open={hintOpen ? "true" : undefined}
          onPointerEnter={(event) => {
            if (event.pointerType === "mouse") setHintHovered(true);
          }}
          onPointerLeave={(event) => {
            if (event.pointerType === "mouse") {
              setHintHovered(false);
              setHintIntent("none");
            }
          }}
          onPointerDown={() => {
            hintPointerFocus.current = true;
          }}
          onFocus={() => {
            // A pointer press opens through hover/click; only keyboard focus
            // sets the transient focus source, so a tap is not toggled twice.
            if (hintPointerFocus.current) {
              hintPointerFocus.current = false;
              return;
            }
            setHintFocused(true);
          }}
          onBlur={() => {
            setHintFocused(false);
            setHintIntent("none");
          }}
          onClick={(event) => {
            if (event.detail === 0) {
              setHintIntent("open");
              return;
            }
            setHintIntent((current) =>
              current === "open" ? "closed" : "open",
            );
          }}
          onKeyDown={(event) => {
            if (event.key === "Escape" && hintOpen) {
              event.preventDefault();
              setHintIntent("closed");
            }
          }}
        >
          <Icon name="info" size={14} />
        </button>
        <textarea
          ref={input}
          id="composer-input"
          className={cx("composer-input")}
          aria-label={t("输入问题", "Message input")}
          onFocus={() => setEditing(true)}
          placeholder={placeholder}
          value={draft}
          disabled={disabled}
          rows={1}
          aria-controls={options.length ? "composer-options" : undefined}
          aria-autocomplete="list"
          aria-activedescendant={
            index >= 0 ? `composer-option-${matches[index].id}` : undefined
          }
          onChange={(event) => {
            // Any real edit supersedes an older completion's caret restore.
            caretRevision.current += 1;
            cancelPendingCaret();
            setDraft(event.target.value);
            setCaret(event.target.selectionStart);
            menu.reset();
            setDismissed(-1);
          }}
          onSelect={(event) => {
            const selection = event.currentTarget.selectionStart;
            if (restoringCaret.current) return;
            const pending = pendingCaret.current;
            if (
              pending &&
              event.currentTarget.value === pending.text &&
              selection === pending.caret
            ) {
              // Caused by applying the completion itself; keep its restore.
              setCaret(selection);
              return;
            }
            // A later selection change owns the caret.
            caretRevision.current += 1;
            cancelPendingCaret();
            setCaret(selection);
          }}
          onCompositionStart={() => {
            composing.current = true;
          }}
          onCompositionEnd={() => {
            composing.current = false;
            lastCompositionEndAt.current = performance.now();
          }}
          onKeyDown={(event) => {
            if (
              isIMECommitKeyEvent(
                event,
                composing.current,
                lastCompositionEndAt.current,
              )
            )
              return;
            if (menu.handleKey(event, pickOption)) return;
            if (options.length && event.key === "Escape") {
              event.preventDefault();
              setDismissed(mention?.start ?? -1);
              return;
            }
            if (event.key === "Enter" && !event.shiftKey) {
              event.preventDefault();
              if (canSend && !event.repeat)
                event.currentTarget.form?.requestSubmit();
            }
          }}
        />
      </div>
      <div className={cx("composer-bottom")}>
        <div className={cx("composer-meta-chips")}>
          {executionMode && onExecutionModeChange && (
            <span className={cx("mode-chip")} data-mode={executionMode}>
              <Icon name="shield" size={12} />
              <Select
                aria-label={t("权限模式", "Permission mode")}
                className={cx("mode-select")}
                value={executionMode}
                disabled={disabled || modeSaving}
                onChange={(selected) => void changeMode(selected)}
              >
                <option value="workspace_autonomous">
                  {t("沙箱自主", "Sandboxed")}
                </option>
                <option value="full_access">
                  {t("完全访问", "Full access")}
                </option>
              </Select>
            </span>
          )}
          {onPlanOnlyChange && (
            <button
              type="button"
              className={cx("plan-only-chip")}
              aria-pressed={planOnly}
              disabled={disabled || busy || active}
              title={
                active
                  ? t(
                      "本轮协作结束后可切换仅规划",
                      "Plan-only mode can be toggled after the current run finishes",
                    )
                  : t(
                      "本轮只读取证据并给出方案；不改代码、不运行有副作用的命令，也不改变全局权限",
                      "Read evidence and propose a plan for this turn only — no file edits, no side-effect commands, and no change to global permissions",
                    )
              }
              onClick={() => onPlanOnlyChange(!planOnly)}
            >
              <Icon name="lock" size={11} />
              {t("仅规划", "Plan only")}
            </button>
          )}
          {onPrivateModeChange && (
            <button
              type="button"
              className={cx("plan-only-chip private-chip")}
              aria-pressed={privateMode}
              disabled={disabled || busy || active}
              title={
                privateMode
                  ? t(
                      "当前为私密发送：仅选中的成员、被 @ 成员与你可见",
                      "Private mode active: visible only to selected members, @mentioned recipients and you",
                    )
                  : t(
                      "切换为私密消息，仅对指定白名单成员可见",
                      "Switch to a private message visible only to selected members",
                    )
              }
              onClick={() => onPrivateModeChange(!privateMode)}
            >
              <Icon name={privateMode ? "lock" : "unlock"} size={12} />
              {privateMode ? t("私密", "Private") : t("公开", "Public")}
            </button>
          )}
          {coordinator && (
            <span
              className={cx("route-chip")}
              role="status"
              title={
                coordinator.fallback
                  ? t(
                      "全局默认协调者不在当前工作空间或已停用，已回退到本会话成员",
                      "Global default coordinator is unavailable in this project; falling back to a conversation member",
                    )
                  : t("本次会话的协调者", "Coordinator for this conversation")
              }
            >
              {coordinator.fallback
                ? t(
                    `默认协调者不可用，使用${coordinator.name}`,
                    `Default coordinator unavailable; using ${coordinator.name}`,
                  )
                : t(
                    `协调者：${coordinator.name}`,
                    `Coordinator: ${coordinator.name}`,
                  )}
            </span>
          )}
          {routeLabel && !routing?.clarification && (
            <span
              className={cx("route-chip")}
              role="status"
              title={routing?.explanation}
            >
              {`→ ${routeLabel}`}
            </span>
          )}
        </div>
        <div className={cx("composer-actions")}>
          {onAttach && (
            <label
              className={cx("icon-button")}
              title={
                uploading
                  ? t("正在解析资料…", "Parsing attachment…")
                  : t("添加资料", "Attach file")
              }
              aria-busy={uploading || undefined}
            >
              <Icon name="clip" size={16} />
              <span className={cx("sr-only")}>
                {t("添加资料", "Attach file")}
              </span>
              <input
                type="file"
                className={cx("sr-only")}
                disabled={uploading}
                onChange={(event) => {
                  const file = event.currentTarget.files?.[0];
                  event.currentTarget.value = "";
                  if (file) onAttach(file);
                }}
              />
            </label>
          )}
          <span className={cx("keyboard-hint")}>
            {t(
              "Enter 发送 · Shift+Enter 换行",
              "Enter to send · Shift+Enter for a new line",
            )}
          </span>
          {active && !draft.trim() ? (
            <button
              type="button"
              className={cx("stop composer-send")}
              aria-label={
                canceling
                  ? t("正在停止", "Stopping")
                  : t("停止协作", "Stop run")
              }
              aria-busy={canceling || undefined}
              title={
                canceling
                  ? t("正在停止…", "Stopping…")
                  : t("停止协作", "Stop run")
              }
              onClick={onStop}
              disabled={canceling}
            >
              <Icon name="stop_filled" size={14} />
            </button>
          ) : (
            <button
              className={cx("primary composer-send")}
              type="submit"
              aria-label={
                busy
                  ? t("正在提交", "Submitting")
                  : active
                    ? t("保存补充", "Save supplement")
                    : t("发送", "Send")
              }
              title={
                busy
                  ? t("正在提交…", "Submitting…")
                  : active
                    ? t("保存补充 · Enter", "Save supplement · Enter")
                    : t("发送 · Enter", "Send · Enter")
              }
              disabled={!canSend}
            >
              <Icon name="send" size={15} />
            </button>
          )}
        </div>
      </div>
      {hintOpen &&
        createPortal(
          <div
            ref={hintTooltip}
            id={hintID}
            role="tooltip"
            data-placement={hintPlacement}
            className={cx("composer-hint-tooltip")}
            style={{
              top: hintBox.top,
              left: hintBox.left,
              width: hintBox.width,
            }}
          >
            {t(
              "@ 指定成员；不指定时由协调者按任务判断。",
              "@mention a member to assign directly; otherwise the coordinator decides based on the task.",
            )}
          </div>,
          document.body,
        )}
    </form>
  );
}
