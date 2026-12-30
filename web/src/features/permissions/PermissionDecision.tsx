import { useDecisionClock } from "../../lib/useDecisionClock";
import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import {
  decidePermissionRequest,
  isConflict,
  revokePermissionGrant,
  terminal,
  threadPermissionGrants,
  threadPermissionRequests,
  type ConversationGrant,
  type Run,
  type Settings,
  type ToolPermissionRequest,
} from "../../api/client";
import type { PermissionPrompt } from "../../lib/toolActivity";
import { isEnglish, t, useLanguage } from "../../lib/i18n";
import { errorText } from "../../lib/presentation";
import { Icon } from "../../components/ui/Icon";
import styles from "../../styles/permission-decision.module.css";

export type PermissionDecisionKind =
  "allow_once" | "allow_conversation" | "deny";

export type PermissionGrantScope = "file" | "directory";

const activityLabelsZh: Record<string, string> = {
  read: "读取",
  write: "写入",
  execute: "执行",
  run_test: "运行测试",
  network: "联网",
  publish_artifact: "发布产物",
  publish: "发布",
  deploy: "部署",
  install: "安装软件",
  native_read: "原生读取",
  native_write: "原生写入",
  native_execute: "原生执行",
};

const activityLabelsEn: Record<string, string> = {
  read: "Read",
  write: "Write",
  execute: "Execute",
  run_test: "Run tests",
  network: "Network access",
  publish_artifact: "Publish deliverable",
  publish: "Publish",
  deploy: "Deploy",
  install: "Install software",
  native_read: "Native read",
  native_write: "Native write",
  native_execute: "Native execute",
};

const activityLabels: Record<string, string> = new Proxy(activityLabelsZh, {
  get(_target, prop: string) {
    const dict = isEnglish() ? activityLabelsEn : activityLabelsZh;
    return dict[prop];
  },
});

/** Returns a safe, non-broad parent directory name for an external file scope. */
function parentDirectoryOf(scope: string): string {
  if (!scope.startsWith("/") || scope.endsWith("/")) return "";
  const parts = scope.split("/").filter(Boolean);
  if (parts.length < 3) return "";
  const parent = "/" + parts.slice(0, -1).join("/");
  if (
    parent === "/Users" ||
    parent === "/home" ||
    parent === "/etc" ||
    parent === "/var" ||
    parent === "/tmp" ||
    parent === "/private/tmp" ||
    /^\/(Users|home)\/[^/]+$/.test(parent)
  ) {
    return "";
  }
  return parent;
}

/** The request identity the pending card can resolve. */
export type PendingPermission = {
  /** `ToolPermissionRequest.id` — the decision path segment. */
  requestID: string;
  prompt?: PermissionPrompt;
  request?: ToolPermissionRequest;
};

function decisionKindText(kind: PermissionDecisionKind): string {
  switch (kind) {
    case "allow_once":
      return t("已允许本次操作", "Allowed for this action");
    case "allow_conversation":
      return t(
        "已允许本会话中同动作、同范围的操作",
        "Allowed for this conversation (same action & scope)",
      );
    case "deny":
      return t("已拒绝该操作", "Denied this action");
  }
}

/** The text for a persisted status, or "" while it is still pending. */
function decisionTextOf(status: string): string {
  switch (status) {
    case "allowed_once":
      return decisionKindText("allow_once");
    case "allowed_conversation":
      return decisionKindText("allow_conversation");
    case "denied":
      return decisionKindText("deny");
    case "expired":
      return t(
        "该授权请求已失效，需要重新申请",
        "This approval request expired and must be requested again",
      );
    case "canceled":
      return t(
        "该操作已取消，不再等待授权",
        "This action was canceled and no longer awaits approval",
      );
    default:
      return "";
  }
}

type SharedDecision = {
  busy: PermissionDecisionKind | "";
  decided: PermissionDecisionKind | "";
  /** Server/prop revision seen when the local decision settled. */
  settledRevision: number;
};

/**
 * Request-wide decision state. Every request id has ONE record, so two rendered
 * instances of the same request share the busy state and settle together.
 */
const decisionStates = new Map<string, SharedDecision>();
const decisionListeners = new Set<() => void>();
/** In-flight decisions keyed by request id (one at most per request). */
const decisionPromises = new Map<string, Promise<void>>();

function emitDecision(requestID: string, next: SharedDecision) {
  decisionStates.set(requestID, next);
  for (const listener of decisionListeners) listener();
}

/**
 * A same-decision request while a POST is in flight joins that promise instead
 * of sending a second one; a different decision waits for it and then no-ops
 * because the request is already settled.
 */
export function decideShared(
  requestID: string,
  decision: PermissionDecisionKind,
  submit: () => Promise<void>,
): Promise<void> {
  const running = decisionPromises.get(requestID);
  if (running) return running;
  const current = decisionStates.get(requestID);
  if (current?.decided || current?.busy) return Promise.resolve();
  emitDecision(requestID, { busy: decision, decided: "", settledRevision: -1 });
  const run = Promise.resolve()
    .then(submit)
    .then(() => {
      emitDecision(requestID, {
        busy: "",
        decided: decision,
        settledRevision: revisionOf(requestID),
      });
    })
    .catch((failure) => {
      // A failed decision becomes clickable again; the real error is surfaced
      // by the instance that owns the promise.
      emitDecision(requestID, { busy: "", decided: "", settledRevision: -1 });
      throw failure;
    })
    .finally(() => {
      decisionPromises.delete(requestID);
    });
  decisionPromises.set(requestID, run);
  return run;
}

/**
 * The highest revision each request has been rendered with. A local decision is
 * only "settled" while the caller still shows the same request revision as
 * pending; once a newer server status lands, the persisted value wins over any
 * stale local flag.
 */
const observedRevisions = new Map<string, number>();
function revisionOf(requestID: string) {
  return observedRevisions.get(requestID) ?? 0;
}

/** The shared record as seen for one request revision, without mutation. */
function decisionFor(
  requestID: string,
  status: string,
  revision: number,
): SharedDecision {
  const record = decisionStates.get(requestID);
  if (!record) return { busy: "", decided: "", settledRevision: -1 };
  // A pending prop at the same revision as when the local decision settled
  // knows nothing new; anything newer (or a settled status) is authoritative.
  if (
    status === "pending" &&
    record.decided &&
    record.settledRevision >= revision
  )
    return record;
  if (status !== "pending")
    return { busy: record.busy, decided: "", settledRevision: -1 };
  return record;
}

/** Re-renders on any decision change; returns this request's shared record. */
function usePermissionDecisionState(
  requestID: string,
  status: string,
  revision: number,
): SharedDecision {
  const [, force] = useState(0);
  useEffect(() => {
    const listener = () => force((value) => value + 1);
    decisionListeners.add(listener);
    return () => {
      decisionListeners.delete(listener);
    };
  }, []);
  // Record the revision this instance is displaying for the settle marker.
  if ((observedRevisions.get(requestID) ?? -1) < revision)
    observedRevisions.set(requestID, revision);
  return decisionFor(requestID, status, revision);
}

/** Test seam: forget every shared record and in-flight promise. */
export function resetDecisionState() {
  decisionStates.clear();
  decisionPromises.clear();
  observedRevisions.clear();
}

/**
 * A pending tool authorization. The three actions are fixed; the scope always
 * comes from the original request and is never editable here. Deciding only
 * advances this blocked call: it never submits the Composer draft and never
 * restarts the root task.
 */
export function PermissionDecision({
  prompt,
  request,
  onDecide,
  compact,
  leading,
  sheet,
  headerExtra,
}: {
  prompt: PermissionPrompt;
  request?: ToolPermissionRequest;
  onDecide: (
    decision: PermissionDecisionKind,
    grantScope?: PermissionGrantScope,
    activeMS?: number,
  ) => Promise<void> | void;
  compact?: boolean;
  leading?: ReactNode;
  sheet?: boolean;
  headerExtra?: ReactNode;
}) {
  // The same request can be rendered twice at once (the member's inline activity
  // and the Composer queue). Busy/decided state is therefore shared per request
  // id, not per component instance, and the persisted status is authoritative:
  // a decided or expired request never shows clickable actions again.
  useLanguage();
  const persisted = request?.status ?? "";
  const clock = useDecisionClock();
  const shared = usePermissionDecisionState(
    prompt.requestID,
    persisted,
    request?.revision ?? 0,
  );
  const [error, setError] = useState("");
  const [slidePct, setSlidePct] = useState(0);
  const [isDragging, setIsDragging] = useState(false);
  const [holdPct, setHoldPct] = useState(0);
  const [shaking, setShaking] = useState(false);
  const [burst, setBurst] = useState(false);
  const trackRef = useRef<HTMLDivElement>(null);
  const draggingRef = useRef(false);
  const holdRafRef = useRef<number | null>(null);
  const shakeTimerRef = useRef<number | null>(null);
  const mounted = useRef(true);

  const stopHold = useCallback(() => {
    if (holdRafRef.current !== null) {
      cancelAnimationFrame(holdRafRef.current);
      holdRafRef.current = null;
    }
    setHoldPct(0);
  }, []);

  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      if (holdRafRef.current !== null) {
        cancelAnimationFrame(holdRafRef.current);
        holdRafRef.current = null;
      }
      if (shakeTimerRef.current !== null) {
        window.clearTimeout(shakeTimerRef.current);
        shakeTimerRef.current = null;
      }
    };
  }, []);

  const settled =
    decisionTextOf(persisted) ||
    (shared.decided ? decisionKindText(shared.decided) : "");
  const busy = shared.busy;
  const readonly = !!settled;
  const settledApproved =
    persisted === "allowed_once" ||
    persisted === "allowed_conversation" ||
    shared.decided === "allow_once" ||
    shared.decided === "allow_conversation";

  const decide = async (
    kind: PermissionDecisionKind,
    grantScope?: PermissionGrantScope,
  ) => {
    if (readonly || busy) return;
    stopHold();
    if (kind === "allow_once" || kind === "allow_conversation") {
      setBurst(true);
    }
    setError("");
    // `decideShared` deduplicates across instances and across repeat clicks:
    // a same-decision request shares the in-flight promise, a different one is
    // blocked while it settles.
    try {
      await decideShared(prompt.requestID, kind, async () => {
        await onDecide(kind, grantScope, clock.read(prompt.requestID));
      });
    } catch (failure) {
      if (mounted.current) setError(errorText(failure));
    }
  };

  const startHold = () => {
    if (readonly || busy) return;
    stopHold();
    const start = performance.now();
    const duration = 680;
    const step = (now: number) => {
      const p = Math.min(1, (now - start) / duration);
      setHoldPct(p * 100);
      if (p >= 1) {
        holdRafRef.current = null;
        setHoldPct(0);
        void decide("allow_once");
      } else {
        holdRafRef.current = requestAnimationFrame(step);
      }
    };
    holdRafRef.current = requestAnimationFrame(step);
  };

  const triggerDeny = () => {
    if (readonly || busy) return;
    setShaking(true);
    if (shakeTimerRef.current !== null) {
      window.clearTimeout(shakeTimerRef.current);
    }
    shakeTimerRef.current = window.setTimeout(() => {
      shakeTimerRef.current = null;
      if (mounted.current) setShaking(false);
    }, 380);
    void decide("deny");
  };

  const member = prompt.memberName || request?.member_name || "";
  const action = request?.action ?? "";
  // The live activity event and the persisted request are two views of the same
  // call; prefer whichever knows the operation details so an approval card never
  // shows "未提供范围" for a request that does state its scope.
  const scope = prompt.scope || request?.normalized_resource_scope || "";
  const rawReason = prompt.reason || request?.reason || "";
  const operation = request?.operation_summary?.trim() ?? "";
  // The host's reason usually restates the same operation and path ("操作 X
  // 需要授权：<scope>"). Show it only when it carries information the operation
  // and scope rows do not already show, so the card never says the same thing
  // twice.
  const duplicatesOperation =
    !!rawReason &&
    (rawReason === operation ||
      (!!scope && rawReason.includes(scope)) ||
      (!!operation && rawReason.includes(operation)));
  const reason = duplicatesOperation ? "" : rawReason;
  const verb = action ? (activityLabels[action] ?? action) : "";
  const isCommand =
    ["execute", "run_test", "native_execute"].includes(action) ||
    ["run_command", "run_test", "Bash"].includes(prompt.toolName);
  const amount = action
    ? ["read", "native_read", "write", "native_write", "patch"].includes(action)
      ? t("1 个文件", "1 file")
      : ["execute", "run_test"].includes(action)
        ? t("1 条命令", "1 command")
        : action === "network"
          ? t("1 个网页", "1 page")
          : t("1 项操作", "1 action")
    : "";
  const scopeLabel = scope ? (
    <span className={styles.fref} title={operation || scope}>
      {!isCommand && <Icon name="file" size={12} />}
      {scope}
    </span>
  ) : (
    <span className={styles.target}>
      {prompt.target || t("服务器未提供范围", "No scope provided by server")}
    </span>
  );

  if (readonly) {
    return (
      <div
        className={`${styles.decisionSettled} ${settledApproved ? styles.decisionSettledApproved : styles.decisionSettledDenied}`}
      >
        <div
          role="group"
          aria-label={t(
            `待决定授权：${prompt.label}`,
            `Pending approval: ${prompt.label}`,
          )}
          data-permission-decision={prompt.requestID}
          className={styles.settledInner}
        >
          <span className={styles.settledBadge} aria-hidden="true">
            <Icon name={settledApproved ? "check" : "close"} size={14} />
          </span>
          <div className={styles.settledCopy}>
            <p className={styles.decided} role="status">
              {settled}
            </p>
            <div className={styles.settledScope}>
              {operation && operation !== scope ? operation : scopeLabel}
            </div>
          </div>
        </div>
      </div>
    );
  }

  return (
    <div
      {...clock.bind(prompt.requestID)}
      className={`${compact ? styles.decisionCompact : styles.decision} ${shaking || busy === "deny" ? styles.decisionShake : ""}`}
    >
      {headerExtra}
      <div
        role="group"
        aria-label={t(
          `待决定授权：${prompt.label}`,
          `Pending approval: ${prompt.label}`,
        )}
        data-permission-decision={prompt.requestID}
        className={styles.decisionBody}
      >
        <div className={styles.headRow}>
          {leading && <span className={styles.leading}>{leading}</span>}
          <div className={styles.headText}>
            <div className={styles.decisionHead}>
              <strong>{member || prompt.label}</strong>
              {verb && (
                <>
                  <span className={styles.headJoin}>
                    {t("想要", "wants to")}
                  </span>
                  <span className={styles.verb}>{verb}</span>
                  <span className={styles.amount}>{amount}</span>
                  {prompt.label && prompt.label !== verb && (
                    <span className={styles.srOnly}>{prompt.label}</span>
                  )}
                </>
              )}
            </div>
            {!sheet && reason && <p className={styles.reason}>{reason}</p>}
          </div>
          {!headerExtra && (
            <span
              className="cg-pulse-dot live"
              style={{
                background: "var(--prism-amber)",
                color: "var(--prism-amber)",
                marginTop: 5,
              }}
              aria-hidden="true"
            />
          )}
        </div>

        {!sheet && (
          <div className={styles.commandBox}>
            <div className={styles.scopeRow}>
              {isCommand && (
                <span className={styles.cmdPrompt} aria-hidden="true">
                  $
                </span>
              )}
              {scopeLabel}
            </div>
            {operation && operation !== scope && (
              <div className={styles.operation} title={operation}>
                {operation}
              </div>
            )}
          </div>
        )}

        {sheet && (
          <dl className={styles.details}>
            {verb && (
              <div>
                <dt>{t("动作", "Action")}</dt>
                <dd>{verb}</dd>
              </div>
            )}
            <div>
              <dt>{t("范围", "Scope")}</dt>
              <dd>{scopeLabel}</dd>
            </div>
            {operation && operation !== scope && (
              <div>
                <dt>{t("操作", "Operation")}</dt>
                <dd className={styles.sheetOperation}>{operation}</dd>
              </div>
            )}
            {reason && (
              <div>
                <dt>{t("原因", "Reason")}</dt>
                <dd>{reason}</dd>
              </div>
            )}
          </dl>
        )}
        {request?.risk === "sensitive_path" && (
          <p className={styles.risk} role="alert">
            {t(
              "这是高敏凭据路径，只能「仅本次允许」。系统不会保存为会话持续授权。",
              "This is a sensitive credential path and can only be allowed once. It will not be saved as a session-wide permission.",
            )}
          </p>
        )}
        {burst && <span className={styles.sealBurst} aria-hidden="true" />}
        {!compact && !sheet && (
          <div
            ref={trackRef}
            className={styles.sealTrack}
            data-dragging={isDragging || undefined}
            onPointerMove={(e) => {
              if (!draggingRef.current || !trackRef.current) return;
              const rect = trackRef.current.getBoundingClientRect();
              const usable = Math.max(1, rect.width - 42);
              const pct = Math.max(
                0,
                Math.min(100, ((e.clientX - rect.left - 21) / usable) * 100),
              );
              setSlidePct(pct);
              if (pct >= 94) {
                draggingRef.current = false;
                setIsDragging(false);
                setSlidePct(100);
                void decide("allow_once");
              }
            }}
            onPointerUp={() => {
              if (!draggingRef.current) return;
              draggingRef.current = false;
              setIsDragging(false);
              if (slidePct < 94) setSlidePct(0);
            }}
            onPointerCancel={() => {
              draggingRef.current = false;
              setIsDragging(false);
              setSlidePct(0);
            }}
          >
            <div
              className={styles.sealTrackFill}
              style={{ width: `${Math.max(10, slidePct)}%` }}
            />
            <span
              className={styles.sealTrackLabel}
              style={{
                color: slidePct > 45 ? "var(--prism-jade)" : undefined,
              }}
            >
              {t("右滑落印放行本次操作 →", "Slide right to approve once →")}
            </span>
            <button
              type="button"
              tabIndex={-1}
              aria-hidden="true"
              className={styles.sealThumb}
              style={{
                left: `calc(3px + ${slidePct / 100} * (100% - 40px))`,
              }}
              onPointerDown={(e) => {
                e.currentTarget.setPointerCapture?.(e.pointerId);
                draggingRef.current = true;
                setIsDragging(true);
              }}
            >
              <Icon name="lock" size={14} />
            </button>
          </div>
        )}
        <div className={styles.actions}>
          <button
            type="button"
            className={styles.primary}
            disabled={!!busy}
            onPointerDown={(e) => {
              if (e.button === 0) startHold();
            }}
            onPointerUp={stopHold}
            onPointerLeave={stopHold}
            onPointerCancel={stopHold}
            onClick={() => {
              stopHold();
              void decide("allow_once");
            }}
          >
            {holdPct > 0 && (
              <span
                aria-hidden="true"
                className={styles.holdFill}
                style={{ width: `${holdPct}%` }}
              />
            )}
            {busy === "allow_once"
              ? t("正在允许…", "Allowing…")
              : t("仅本次允许", "Allow once")}
          </button>
          {request?.risk === "sensitive_path" ? (
            <button
              type="button"
              className={styles.secondary}
              disabled
              title={t(
                "高敏凭据路径禁止建立会话持续授权",
                "Sensitive credential paths cannot be allowed for the whole conversation",
              )}
            >
              {t("本会话持续允许", "Allow for this conversation")}
            </button>
          ) : (
            (() => {
              const parentDir = [
                "read",
                "write",
                "native_read",
                "native_write",
              ].includes(action)
                ? parentDirectoryOf(scope)
                : "";
              const parentShort = parentDir
                ? parentDir.split("/").filter(Boolean).at(-1) || parentDir
                : "";
              return (
                <>
                  <button
                    type="button"
                    className={styles.secondary}
                    disabled={!!busy}
                    onClick={() => void decide("allow_conversation")}
                    title={t(
                      "本会话内所有成员可按同一动作等级与范围使用此授权",
                      "All members in this conversation can perform the same action within this scope",
                    )}
                  >
                    {busy === "allow_conversation"
                      ? t("正在允许…", "Allowing…")
                      : t("本会话持续允许", "Allow for this conversation")}
                  </button>
                  {parentDir && (
                    <button
                      type="button"
                      className={styles.secondary}
                      disabled={!!busy}
                      onClick={() =>
                        void decide("allow_conversation", "directory")
                      }
                      title={t(
                        `本会话内允许对所在目录 ${parentDir}/ 进行同等级操作`,
                        `Allow same-level actions in directory ${parentDir}/ for this conversation`,
                      )}
                    >
                      {busy === "allow_conversation"
                        ? t("正在允许…", "Allowing…")
                        : t(
                            `允许目录 ${parentShort}/`,
                            `Allow directory ${parentShort}/`,
                          )}
                    </button>
                  )}
                </>
              );
            })()
          )}
          <button
            type="button"
            className={styles.danger}
            disabled={!!busy}
            onClick={triggerDeny}
          >
            {busy === "deny" ? t("正在拒绝…", "Denying…") : t("拒绝", "Deny")}
          </button>
        </div>
        <p className={styles.note}>
          {t(
            "「本会话持续允许」由同会话所有成员共享（限定在相同操作与路径范围内）；高敏凭据路径只能单次授权。",
            "“Allow for this conversation” is shared across all members in this conversation for the same action and path scope; sensitive credential paths only allow one-time approval.",
          )}
        </p>
        {error && (
          <p className={styles.error} role="alert">
            {error}
          </p>
        )}
      </div>
    </div>
  );
}

/**
 * Reads pending requests for the current thread. Explicit review pins an exact
 * request. Otherwise the oldest request stays at the head of the queue.
 */
export function usePermissionRequests(
  threadID: string,
  activeRun?: Run,
  focus?: { id: string },
) {
  const [items, setItems] = useState<ToolPermissionRequest[]>([]);
  const [error, setError] = useState("");
  const [selection, setSelection] = useState<{
    id: string;
    trigger?: HTMLButtonElement | null;
  }>();
  const generation = useRef(0);
  // The thread that produced the current `items`. A response for another thread
  // (or for no thread) never reaches the queue, even if it resolves later.
  const loadedThread = useRef(threadID);
  const request = useCallback(async () => {
    const target = threadID;
    if (!target || loadedThread.current !== target) return;
    const mine = ++generation.current;
    try {
      const next = await threadPermissionRequests(target);
      if (mine !== generation.current || loadedThread.current !== target)
        return;
      setItems(next);
      setError("");
    } catch (failure) {
      if (mine === generation.current) setError(errorText(failure));
    }
  }, [threadID]);
  // A thread change synchronously invalidates any in-flight read and clears the
  // old queue before the new one loads, so the previous conversation's pending
  // requests are never shown or decided in the new one.
  useEffect(() => {
    // Invalidate before clearing, then let this effect's own read take the next
    // generation number.
    generation.current++;
    loadedThread.current = threadID;
    setItems([]);
    setSelection(focus);
    setError("");
    const mine = ++generation.current;
    const target = threadID;
    if (!target) return;
    void threadPermissionRequests(target)
      .then((next) => {
        if (mine !== generation.current || loadedThread.current !== target)
          return;
        setItems(next);
        setError("");
      })
      .catch((failure) => {
        if (mine === generation.current) setError(errorText(failure));
      });
  }, [threadID, focus]);
  // An in-flight run can create a request at any moment; a bounded poll keeps
  // the card reachable without holding a long-lived connection.
  useEffect(() => {
    if (!threadID) return;
    const running = !activeRun || !terminal(activeRun.status);
    const timer = window.setInterval(
      () => {
        if (document.visibilityState === "visible") void request();
      },
      running ? 1500 : 5000,
    );
    const onVisibility = () => {
      if (document.visibilityState === "visible") void request();
    };
    document.addEventListener("visibilitychange", onVisibility);
    return () => {
      window.clearInterval(timer);
      document.removeEventListener("visibilitychange", onVisibility);
    };
  }, [threadID, activeRun?.status, request]);
  const seenPendingRef = useRef<string | undefined>(undefined);
  useEffect(() => {
    if (!selection || loadedThread.current !== threadID) return;
    const match = items.find((item) => item.id === selection.id);
    if (!match) return;
    if (match.status === "pending") {
      seenPendingRef.current = selection.id;
      return;
    }
    // Clear notification selection only after the linked request was seen
    // pending and settled, so stale links stay deferred while later requests
    // expand normally.
    if (seenPendingRef.current === selection.id) {
      seenPendingRef.current = undefined;
      setSelection(undefined);
    }
  }, [items, selection, threadID]);
  const pending = useMemo(
    () =>
      loadedThread.current === threadID
        ? items.filter((item) => item.status === "pending")
        : [],
    [items, threadID],
  );
  const selected = pending.find((item) => item.id === selection?.id);
  const current = selected ?? pending[0];
  const fromNotification = !!selection && selection.trigger === undefined;
  return {
    pending,
    current,
    reviewRequested: fromNotification && !!selected,
    // An expired link must not expand another operation in its place.
    deferred: fromNotification
      ? !selected
      : !!selected && selection?.trigger === null,
    reviewTrigger: selected ? selection?.trigger : undefined,
    error,
    request,
    review: (id: string, trigger: HTMLButtonElement) => {
      if (pending.some((item) => item.id === id)) setSelection({ id, trigger });
    },
    dismiss: () => {
      if (current) setSelection({ id: current.id, trigger: null });
    },
  };
}

/**
 * The decision idempotency key. `ToolPermissionRequest.request_id` is the key
 * the server stored at creation time and it is **empty** for host/native
 * requests (`internal/workflow/permission.go` and `native_permission.go` create
 * them without a RequestID). The decision body requires 8–100 characters and the
 * server overwrites the stored `request_id` with it, so the key must be minted
 * here per (permission request, chosen decision) and reused on a transport retry.
 *
 * Keys stay for the component's lifetime; a different decision is a different
 * key, so a conflicting choice can never be replayed as the earlier one.
 */
export function decisionKey(
  requestID: string,
  decision: PermissionDecisionKind,
  grantScope?: PermissionGrantScope,
) {
  return (
    "decision:" +
    requestID +
    ":" +
    decision +
    (grantScope ? ":" + grantScope : "")
  );
}

const inFlightDecisions = new Map<string, string>();

/**
 * Applies a decision through the HTTP contract. The scope always comes from the
 * original request; only the decision and our own idempotency key travel.
 *
 * Semantics (see `internal/project/permissions.go:decideInTx`):
 * - identical replay (same key, same decision) returns the stored decision;
 * - a different choice after a decision is rejected as a conflict;
 * - a stale revision or an earlier permission epoch is a 409 the caller must
 *   resolve by re-reading, never a silent success.
 */
export async function submitPermissionDecision(
  request: ToolPermissionRequest,
  decision: PermissionDecisionKind,
  grantScope?: PermissionGrantScope,
  activeMS?: number,
): Promise<ToolPermissionRequest> {
  const key = decisionKey(request.id, decision, grantScope);
  // One deterministic key per request+decision. It is retained across an
  // uncertain network failure so a retry is the same idempotent decision and a
  // duplicated POST can never authorize a second operation.
  const requestID = inFlightDecisions.get(key) ?? key;
  inFlightDecisions.set(key, requestID);
  try {
    const saved = await decidePermissionRequest(
      request.id,
      {
        decision,
        request_id: requestID,
        ...(activeMS ? { decision_active_ms: activeMS } : {}),
        ...(grantScope ? { grant_scope: grantScope } : {}),
      },
      request.revision,
    );
    inFlightDecisions.delete(key);
    return saved;
  } catch (failure) {
    if (isConflict(failure)) {
      // A stale revision, an earlier epoch or a conflicting prior choice: the
      // request must be re-evaluated instead of silently accepted.
      inFlightDecisions.delete(key);
      throw new Error(
        t(
          "该授权请求已过期、已决定或与先前的选择冲突；请刷新待处理授权后再决定。",
          "This approval request expired, was already decided, or conflicts with an earlier choice; refresh pending requests and try again.",
        ),
        { cause: failure },
      );
    }
    throw failure;
  }
}

/** Test seam: collapse the retained keys after a suite. */
export function resetDecisionKeys() {
  inFlightDecisions.clear();
}

/**
 * Settings → 授权记录: the persistent conversation grants of one thread, each with
 * an idempotent revoke. This is a compact list on the permission page, not a
 * workspace or member permission editor.
 */
export function ConversationGrants({
  threadID,
  settings,
  threadTitle,
}: {
  threadID: string;
  settings?: Settings;
  threadTitle?: string;
}) {
  useLanguage();
  const [grants, setGrants] = useState<ConversationGrant[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState("");
  // Every thread change invalidates any read still in flight: a slow response
  // for conversation A must never replace the list shown under conversation B
  // (its rows could then be revoked by accident).
  const generation = useRef(0);
  const loadedThread = useRef(threadID);
  const load = useCallback(async () => {
    const target = threadID;
    const mine = ++generation.current;
    if (!target) {
      setGrants([]);
      setLoading(false);
      setError("");
      return;
    }
    setLoading(true);
    try {
      const next = await threadPermissionGrants(target);
      if (mine !== generation.current || loadedThread.current !== target)
        return;
      setGrants(next);
      setError("");
    } catch (failure) {
      if (mine !== generation.current) return;
      setError(errorText(failure));
    } finally {
      if (mine === generation.current) setLoading(false);
    }
  }, [threadID]);
  useEffect(() => {
    // Clear synchronously before reading the new thread so the old rows are
    // never visible (or revocable) under the new title.
    generation.current++;
    loadedThread.current = threadID;
    setGrants([]);
    setBusy("");
    setError("");
    void load();
  }, [threadID, load]);
  const revoke = async (grant: ConversationGrant) => {
    if (busy) return;
    // Pin the revoke to the thread whose list is displayed. A grant row that
    // arrived from another thread's late response is rejected instead of
    // revoking a grant of the wrong conversation.
    if (grant.thread_id !== threadID) {
      setError(
        t(
          "授权记录与当前会话不一致，请刷新后重试。",
          "This approval record belongs to a different conversation; please refresh and try again.",
        ),
      );
      return;
    }
    setBusy(grant.id);
    setError("");
    const owner = threadID;
    try {
      const updated = await revokePermissionGrant(grant.id);
      // A response for a thread we already left must not patch the new list.
      if (loadedThread.current !== owner) return;
      setGrants((current) =>
        current.map((item) => (item.id === updated.id ? updated : item)),
      );
    } catch (failure) {
      if (loadedThread.current === owner) setError(errorText(failure));
    } finally {
      if (loadedThread.current === owner) setBusy("");
    }
  };
  if (!threadID) {
    return (
      <p className={styles.muted}>
        {t(
          "打开一个会话后，可在此查看并撤销该会话的持续授权。",
          "Open a conversation to view and revoke its session-wide approvals here.",
        )}
      </p>
    );
  }
  return (
    <div className={styles.grants}>
      <div className={styles.grantsHead}>
        <span>
          {threadTitle
            ? t(`会话「${threadTitle}」`, `Conversation “${threadTitle}”`)
            : t("当前会话", "Current conversation")}
        </span>
        <button
          type="button"
          className={styles.link}
          disabled={loading}
          onClick={() => void load()}
        >
          {loading ? t("正在读取…", "Loading…") : t("刷新", "Refresh")}
        </button>
      </div>
      {error && (
        <p className={styles.error} role="alert">
          {error}
        </p>
      )}
      {!loading && !grants.length && (
        <p className={styles.muted}>
          {t(
            "该会话没有持续授权。",
            "No session-wide approvals in this conversation.",
          )}
        </p>
      )}
      {!!grants.length && (
        <ul
          className={styles.grantList}
          aria-label={t("会话持续授权", "Session-wide approvals")}
        >
          {grants.map((grant) => {
            const current =
              !settings ||
              settings.permission_epoch === undefined ||
              grant.permission_epoch === settings.permission_epoch;
            return (
              <li key={grant.id} className={styles.grantRow}>
                <div className={styles.grantMain}>
                  <strong>
                    {activityLabels[grant.action] ?? grant.action}
                    {grant.tool_matcher && grant.tool_matcher !== "*"
                      ? ` · ${grant.tool_matcher}`
                      : ""}
                  </strong>
                  <small>
                    {grant.normalized_resource_scope ||
                      t("未提供范围", "No scope provided")}{" "}
                    ·{" "}
                    {grant.status === "revoked"
                      ? t("已撤销", "Revoked")
                      : current
                        ? t("有效", "Active")
                        : t("已随权限切换失效", "Expired after mode switch")}
                  </small>
                </div>
                {grant.status !== "revoked" && (
                  <button
                    type="button"
                    className={styles.danger}
                    disabled={!!busy}
                    onClick={() => void revoke(grant)}
                  >
                    {busy === grant.id
                      ? t("正在撤销…", "Revoking…")
                      : t("撤销", "Revoke")}
                  </button>
                )}
              </li>
            );
          })}
        </ul>
      )}
    </div>
  );
}
