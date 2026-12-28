import {
  Fragment,
  useEffect,
  useState,
  type ReactNode,
  type SyntheticEvent,
} from "react";
import type {
  Artifact,
  Attempt,
  Event,
  Message,
  Run,
  Source,
  Step,
} from "../../api/client";
import { statusText, terminal } from "../../api/client";
import { deliveredRun } from "../../lib/delivery";
import { t, useLanguage } from "../../lib/i18n";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import layout from "../../styles/layout.module.css";
import conversation from "../../styles/conversation.module.css";
import {
  formatLivenessSummary,
  hasLivenessAnchor,
  roleLabel,
  runDuration,
  runErrorText,
  runMethod,
  runUsageSummary,
  statusTone,
} from "../../lib/presentation";
import { Avatar } from "../../components/ui/Avatar";
import { Icon } from "../../components/ui/Icon";
import { CollaborationTasks } from "./CollaborationTasks";

const cx = scoped(base, controls, layout, conversation);

const PROCESS_KEY = "cocogem.run-process";
const PROCESS_LIMIT = 200;

const processKey = (run: Run) =>
  [run.workspace_id, run.thread_id, run.id].join("/");

/** The reader's explicit choice wins over the automatic collapsed default. */
function readProcessDecision(run: Run): boolean | undefined {
  try {
    const stored = JSON.parse(localStorage.getItem(PROCESS_KEY) ?? "{}");
    const decision = stored?.[processKey(run)];
    return typeof decision === "boolean" ? decision : undefined;
  } catch {
    return undefined;
  }
}

function saveProcessDecision(run: Run, open: boolean) {
  try {
    const stored = JSON.parse(localStorage.getItem(PROCESS_KEY) ?? "{}");
    const decisions =
      stored && typeof stored === "object" && !Array.isArray(stored)
        ? (stored as Record<string, boolean>)
        : {};
    decisions[processKey(run)] = open;
    const keys = Object.keys(decisions);
    for (const key of keys.slice(0, Math.max(0, keys.length - PROCESS_LIMIT)))
      delete decisions[key];
    localStorage.setItem(PROCESS_KEY, JSON.stringify(decisions));
  } catch {
    // A disabled storage only costs the preference, never the conversation.
  }
}

/**
 * One bar per collaboration: what ran, how it went, and what can be done with it.
 * Tool activity is rendered by each member reply, not as one global latest line.
 */
export function RunDivider({
  run,
  runsByID,
  index,
  steps,
  attempts = [],
  messages = [],
  sources = [],
  artifacts = [],
  connection,
  liveness,
  latest,
  busy,
  pendingStepIDs,
  processCount = steps?.length ?? 0,
  traceAction,
  children,
  onSnapshot,
  onResume,
  onStop,
  onSource,
  onArtifact,
}: {
  run: Run;
  runsByID?: ReadonlyMap<string, Run>;
  index: number;
  steps?: Step[];
  attempts?: Attempt[];
  messages?: Message[];
  sources?: Source[];
  artifacts?: Artifact[];
  connection?: string;
  liveness?: Event[];
  latest: boolean;
  busy: boolean;
  pendingStepIDs?: Set<string>;
  processCount?: number;
  traceAction?: ReactNode;
  children?: ReactNode;
  onSnapshot: () => void;
  onResume: () => void;
  onStop?: () => void | Promise<void>;
  onSource?: (id: string) => void;
  onArtifact?: (artifact: Artifact) => void;
}) {
  useLanguage();
  const { label: workflow, reason } = runMethod(run);
  const [decision, setDecision] = useState<boolean | undefined>(() =>
    readProcessDecision(run),
  );
  const [stopping, setStopping] = useState(false);
  const runDone = terminal(run.status);
  const hasTickingWarning =
    !runDone &&
    (liveness ?? []).some((warning) => hasLivenessAnchor(warning.data));
  const [nowMs, setNowMs] = useState(() => Date.now());
  useEffect(() => {
    if (!hasTickingWarning) return;
    setNowMs(Date.now());
    const timer = setInterval(() => setNowMs(Date.now()), 1000);
    return () => clearInterval(timer);
  }, [hasTickingWarning]);
  useEffect(() => {
    if (runDone) setStopping(false);
  }, [runDone, run.id]);
  const foldable = deliveredRun(run);
  const open = decision ?? !foldable;
  const compact = foldable && !open;
  const toggleProcess = (event: SyntheticEvent<HTMLDetailsElement>) => {
    const next = event.currentTarget.open;
    // Programmatic open changes (running to a delivered success) are not a
    // reader decision and must not enter the preference map.
    if (next === open) return;
    setDecision(next);
    saveProcessDecision(run, next);
  };
  const duration = runDuration(run);
  const allSteps = steps ?? [];
  const blocked = allSteps.findIndex((step) => pendingStepIDs?.has(step.id));
  const running = allSteps.findIndex((step) => step.status === "running");
  const start =
    blocked >= 0
      ? blocked
      : running >= 0
        ? running
        : Math.max(0, allSteps.length - 5);
  const summarySteps =
    allSteps.length <= 5 ? allSteps : allSteps.slice(start, start + 5);
  return (
    <section
      className={cx("run-card")}
      aria-label={t(`第 ${index} 次协作`, `Run #${index}`)}
    >
      {!compact && (
        <div className={cx("run-card-head")}>
          <span className={cx("run-index")}>
            {t(`第 ${index} 次协作`, `Run #${index}`)}
          </span>
          <span className={cx("run-method")} title={reason || undefined}>
            {workflow}
          </span>
          {run.input?.retry_of_run_id && (
            <span className={cx("muted")}>{t("重试", "Retry")}</span>
          )}
          <span
            className={cx(
              `tag tag-sq tone-${statusTone(run.status)} status ${run.status}`,
            )}
            {...(latest ? { "data-testid": "run-status" } : {})}
          >
            {!terminal(run.status) && (
              <span className={cx("tag-dot live-dot")} aria-hidden="true" />
            )}
            {statusText[run.status]}
          </span>
          {duration && (
            <span className={cx("run-duration num")}>
              {t(`用时 ${duration}`, `Duration ${duration}`)}
            </span>
          )}
          {!!run.recovery_count && (
            <span
              className={cx("muted run-recovery")}
              title={run.recovery_note}
            >
              {duration && <span className={cx("run-sep")}>·</span>}
              {t(
                `已恢复 ${run.recovery_count} 次`,
                `Recovered ${run.recovery_count} time(s)`,
              )}
              {run.recovery_note?.includes("cli_changed")
                ? t(" · CLI 已重新检查", " · CLI re-verified")
                : ""}
            </span>
          )}
          {connection && !terminal(run.status) && (
            <span className={cx("run-connection")} role="status">
              {duration && <span className={cx("run-sep")}>·</span>}
              {connection}
            </span>
          )}
          {!!liveness?.length &&
            !runDone &&
            liveness.map((warning) => {
              const data =
                warning.data && typeof warning.data === "object"
                  ? (warning.data as Record<string, unknown>)
                  : {};
              return (
                <span
                  className={cx("run-liveness")}
                  role="status"
                  key={`${warning.step_id ?? ""}:${String(data.observed_at ?? warning.seq)}`}
                >
                  {formatLivenessSummary(warning.data, nowMs)}
                </span>
              );
            })}
          {steps?.some((step) => step.status === "running") && (
            <span className={cx("sr-only")}>
              {steps
                .filter((step) => step.status === "running")
                .map((step) => step.agent_name)
                .join(t("、", ", "))}
              {t("正在处理", " working")}
            </span>
          )}
          {runUsageSummary(run, attempts) && (
            <span className={cx("sr-only")}>
              {runUsageSummary(run, attempts)}
            </span>
          )}
          <span className={cx("run-actions")}>
            {traceAction}
            <button
              type="button"
              className={cx("icon-button small run-snapshot")}
              aria-label={t("配置快照", "Configuration snapshot")}
              title={t("配置快照", "Configuration snapshot")}
              onClick={onSnapshot}
            >
              <Icon name="settings" size={14} />
            </button>
            {(processCount > 0 || foldable) && (
              <button
                type="button"
                className={cx("ghost small run-process-toggle")}
                aria-expanded={open}
                aria-controls={`run-process-${run.id}`}
                onClick={() => {
                  setDecision(!open);
                  saveProcessDecision(run, !open);
                }}
              >
                {t(
                  `协作过程 · ${processCount} 条`,
                  `Process · ${processCount}`,
                )}
                <Icon name="down" size={12} />
              </button>
            )}
            {!runDone && onStop && (
              <button
                type="button"
                className={cx(
                  liveness?.length ? "danger small" : "ghost small",
                )}
                disabled={stopping || run.status === "canceling"}
                onClick={() => {
                  if (stopping || run.status === "canceling") return;
                  setStopping(true);
                  void Promise.resolve(onStop()).finally(() =>
                    setStopping(false),
                  );
                }}
              >
                {stopping || run.status === "canceling"
                  ? t("正在停止…", "Stopping…")
                  : t("停止执行", "Stop run")}
              </button>
            )}
            {run.status === "interrupted" && (
              <button
                type="button"
                className={cx("ghost small")}
                onClick={onResume}
                disabled={busy}
              >
                <Icon name="refresh" size={14} /> {t("继续执行", "Resume run")}
              </button>
            )}
          </span>
        </div>
      )}
      {(processCount > 0 || foldable) && (
        <details
          className={cx("run-process")}
          id={`run-process-${run.id}`}
          data-testid="run-process"
          open={open}
          onToggle={toggleProcess}
        >
          <summary
            className={cx(
              compact
                ? "run-pill"
                : `relay-strip ${!terminal(run.status) ? "live" : ""}`,
            )}
            title={t("展开或收起协作过程", "Expand or collapse the process")}
          >
            {compact ? (
              <>
                <Icon name="checkCircle" size={14} />
                <span>
                  {t("协作", "Collaboration ")}
                  <span data-testid={latest ? "run-status" : undefined}>
                    {statusText[run.status]}
                  </span>
                </span>
                <Icon name="chevronDown" size={12} />
              </>
            ) : (
              <>
                {steps && steps.length > 0 ? (
                  <span className={cx("relay-nodes")}>
                    {summarySteps.map((step, stepIndex, shown) => {
                      const stepRun = runsByID?.get(step.run_id) ?? run;
                      const agent = stepRun.agents?.find(
                        (item) => item.id === step.agent_id,
                      );
                      const stepName =
                        step.agent_name ||
                        agent?.display_name ||
                        t("成员", "Member");
                      const awaiting = Boolean(pendingStepIDs?.has(step.id));
                      const stepState =
                        step.status === "failed"
                          ? "failed"
                          : step.status === "running"
                            ? "live"
                            : ["completed", "succeeded"].includes(step.status)
                              ? "done"
                              : "wait";
                      const previous = shown[stepIndex - 1];
                      const linked =
                        previous &&
                        (step.from_step_id === previous.id ||
                          step.depends_on?.includes(previous.id));
                      const previousDone =
                        previous &&
                        ["completed", "succeeded"].includes(previous.status);
                      const link =
                        previousDone && step.status === "running" && !awaiting
                          ? "flow"
                          : previousDone
                            ? "done"
                            : "";
                      const sub = [
                        step.role ? roleLabel(step.role) : "",
                        awaiting
                          ? t("等待授权", "Awaiting approval")
                          : step.status === "running"
                            ? t("执行中", "Running")
                            : (statusText[step.status] ?? ""),
                      ]
                        .filter(Boolean)
                        .join(" · ");
                      return (
                        <Fragment key={step.id}>
                          {linked && (
                            <span className={cx(`relay-link ${link}`)}>
                              <span className={cx("sr-only")}>
                                {t("接力至", "Handed off to")}
                              </span>
                            </span>
                          )}
                          <span
                            className={cx(
                              `relay-node ${stepState}${awaiting ? " awaiting" : ""}`,
                            )}
                          >
                            <Avatar
                              name={stepName}
                              avatar={agent?.avatar}
                              executor={agent?.executor}
                              small
                            />
                            <span className={cx("relay-text")}>
                              <span className={cx("relay-name")}>
                                {stepName}
                              </span>
                              {sub && (
                                <span className={cx("relay-sub")}>{sub}</span>
                              )}
                            </span>
                            {["completed", "succeeded"].includes(
                              step.status,
                            ) && <Icon name="checkCircle" size={14} />}
                          </span>
                        </Fragment>
                      );
                    })}
                  </span>
                ) : (
                  <span className={cx("relay-nodes")} />
                )}
                {steps && steps.length > summarySteps.length && (
                  <span className={cx("relay-more")}>
                    {t(
                      `另有 ${steps.length - summarySteps.length} 步`,
                      `+${steps.length - summarySteps.length} more`,
                    )}
                  </span>
                )}
              </>
            )}
            <span className={cx("sr-only")}>
              {!compact && t("协作过程", "Collaboration process")}
              {t(
                ` · ${processCount} 条过程`,
                ` · ${processCount} step${processCount === 1 ? "" : "s"}`,
              )}
            </span>
          </summary>
          {open && steps && steps.length > 0 && (
            <CollaborationTasks
              run={run}
              steps={steps}
              attempts={attempts}
              messages={messages}
              sources={sources}
              artifacts={artifacts}
              onSource={onSource}
              onArtifact={onArtifact}
            />
          )}
          {open && children}
        </details>
      )}
      {run.error && (
        <p
          className={cx(run.status === "canceled" ? "muted" : "error")}
          role="status"
        >
          {runErrorText(run.error, run.status)}
        </p>
      )}
    </section>
  );
}
