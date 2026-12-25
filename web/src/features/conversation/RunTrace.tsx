import { useState } from "react";
import { statusText, type Run } from "../../api/client";
import { getRunTrajectory, type Trajectory } from "../../api/threads";
import { Icon } from "../../components/ui/Icon";
import { Modal } from "../../components/ui/Modal";
import { Select } from "../../components/ui/Select";
import { t, useLanguage } from "../../lib/i18n";
import {
  attemptStatusLabel,
  attemptUsageLabel,
  errorText,
  roleLabel,
  sessionModeLabel,
} from "../../lib/presentation";
import base from "../../styles/base.module.css";
import styles from "../../styles/run-trace.module.css";

type TraceRun = Pick<Run, "id" | "thread_id" | "workspace_id" | "status">;
type Step = NonNullable<Trajectory["steps"]>[number];
type Attempt = NonNullable<Step["attempts"]>[number];
type Outcome = NonNullable<Trajectory["outcomes"]>[number];
type Request =
  | { kind: "loading"; run: TraceRun }
  | { kind: "error"; run: TraceRun; message: string }
  | { kind: "ready"; run: TraceRun; trace: Trajectory };

export function RunTrace({ runs }: { runs: TraceRun[] }) {
  useLanguage();
  const [request, setRequest] = useState<Request | null>(null);
  const latest = runs.at(-1);
  if (!latest) return null;
  const title = t("运行轨迹", "Run trace");
  async function load(run: TraceRun) {
    const pending: Request = { kind: "loading", run };
    setRequest(pending);
    try {
      const trace = await getRunTrajectory(run);
      setRequest((current) =>
        current === pending ? { kind: "ready", run, trace } : current,
      );
    } catch (error) {
      setRequest((current) =>
        current === pending
          ? { kind: "error", run, message: errorText(error) }
          : current,
      );
    }
  }
  return (
    <>
      <button
        type="button"
        className={`${base.ghost} ${base.small} ${styles.trigger}`}
        aria-haspopup="dialog"
        onClick={() => void load(latest)}
      >
        <Icon name="branch" size={14} />
        {title}
      </button>
      {request && (
        <Modal title={title} close={() => setRequest(null)}>
          <div className={styles.trace}>
            <div className={styles.actions}>
              {runs.length > 1 && (
                <Select
                  aria-label={t("选择运行", "Select run")}
                  value={request.run.id}
                  onChange={(id) => {
                    const run = runs.find((item) => item.id === id);
                    if (run) void load(run);
                  }}
                >
                  {runs.map((run, index) => (
                    <option key={run.id} value={run.id}>
                      {index
                        ? t(`成员重试 ${index}`, `Member retry ${index}`)
                        : t("首次运行", "Original run")}{" "}
                      · {statusText[run.status]}
                    </option>
                  ))}
                </Select>
              )}
              <button
                type="button"
                className={`${base.ghost} ${base.small}`}
                disabled={request.kind === "loading"}
                onClick={() => void load(request.run)}
              >
                <Icon name="refresh" size={14} />
                {t("刷新轨迹", "Refresh trace")}
              </button>
            </div>
            {request.kind === "loading" && (
              <span role="status">{t("正在加载轨迹…", "Loading trace…")}</span>
            )}
            {request.kind === "error" && (
              <span role="alert">{request.message}</span>
            )}
            {request.kind === "ready" && <TraceBody trace={request.trace} />}
          </div>
        </Modal>
      )}
    </>
  );
}

const labels: Record<string, [string, string]> = {
  test: ["行为测试", "Behavior tests"],
  review: ["独立复核", "Independent review"],
  qa: ["独立 QA", "Independent QA"],
  acceptance: ["人工验收", "Human acceptance"],
  application: ["应用或合并", "Apply or merge"],
  correction: ["用户纠正", "User correction"],
  changes_requested: ["要求返工", "Changes requested"],
  approved: ["同意", "Approved"],
  passed: ["通过", "Passed"],
  failed: ["失败", "Failed"],
  pending: ["待处理", "Pending"],
  unknown: ["未知", "Unknown"],
  not_applicable: ["不适用", "Not applicable"],
  exact: ["精确关联", "Exact match"],
  task_only: ["仅关联任务", "Task only"],
  unlinked: ["未关联", "Unlinked"],
  partial: ["部分记录", "Partial"],
  unavailable: ["无记录", "Unavailable"],
  required: ["必须执行", "Required"],
  requested: ["已请求", "Requested"],
  submitted: ["已提交", "Submitted"],
  none: ["无", "None"],
  no_task: ["本轮没有关联任务", "No task for this run"],
  no_matching_decision: [
    "本次交付尚无对应的验收记录",
    "No matching decision recorded",
  ],
  revision_mismatch: [
    "任务修订或评估代次不符",
    "Revision or evaluation mismatch",
  ],
  multiple_deliveries: [
    "验收记录涉及多次交付",
    "Decision spans multiple deliveries",
  ],
  incomplete_attempt: [
    "判定者的执行未成功完成",
    "The judge did not finish successfully",
  ],
  no_evidence: ["暂无相关证据", "No evidence recorded"],
  author_or_subject_unverified: [
    "无法核实作者或复核对象",
    "Author or subject unconfirmed",
  ],
  different_member: [
    "作者与判定者是不同成员",
    "Author and judge are different members",
  ],
  test_count_unconfirmed: [
    "命令成功，未确认实际执行的测试数量",
    "Command succeeded, test count unconfirmed",
  ],
  succeeded: ["成功", "Succeeded"],
  known: ["已知", "Known"],
  merged: ["已合并", "Merged"],
  merge_failed: ["合并失败", "Merge failed"],
  applied: ["已应用", "Applied"],
};

function label(key: string) {
  return Object.hasOwn(labels, key) ? t(...labels[key]) : key;
}

function outcomeTone(state: string): "jade" | "rose" | "amber" | "muted" {
  if (
    state === "approved" ||
    state === "passed" ||
    state === "succeeded" ||
    state === "applied" ||
    state === "merged"
  ) {
    return "jade";
  }
  if (
    state === "failed" ||
    state === "merge_failed" ||
    state === "changes_requested"
  ) {
    return "rose";
  }
  if (state === "pending" || state === "requested") {
    return "amber";
  }
  return "muted";
}

function TraceBody({ trace }: { trace: Trajectory }) {
  const { usage } = trace;
  const statusTone = outcomeTone(trace.status);
  return (
    <>
      <div className={styles.summaryStrip}>
        <div className={styles.summaryCell}>
          <span className={styles.summaryLabel}>{t("运行状态", "Status")}</span>
          <span className={`${styles.pill} ${styles[`pill-${statusTone}`]}`}>
            {statusText[trace.status] ?? trace.status}
          </span>
        </div>
        <div className={styles.summaryCell}>
          <span className={styles.summaryLabel}>{t("用量统计", "Usage")}</span>
          <strong className={`${styles.summaryValue} tabular`}>
            {t("用量已知", "Usage reported")} {usage.usage_known}/
            {usage.attempts}
          </strong>
        </div>
        <div className={styles.summaryCell}>
          <span className={styles.summaryLabel}>
            {t("费用已知", "Cost reported")} {usage.cost_known}/{usage.attempts}
          </span>
          <strong className={`${styles.summaryValue} tabular`}>
            {(usage.cost_reported ?? usage.cost_known) > 0
              ? t(
                  `已报费用 $${usage.reported_cost_usd}`,
                  `Reported cost $${usage.reported_cost_usd}`,
                )
              : t("费用未知", "Cost unknown")}
          </strong>
        </div>
        <div className={styles.summaryCell}>
          <span className={styles.summaryLabel}>{t("耗时明细", "Timing")}</span>
          <strong className={`${styles.summaryValue} tabular`}>
            {usage.wall_ms != null
              ? `${t("总耗时", "Elapsed")} ${usage.wall_ms} ms`
              : "—"}
          </strong>
          {usage.attempt_ms != null && (
            <span className={`${styles.summarySub} tabular`}>
              {t("尝试累计", "Attempt time")} {usage.attempt_ms} ms
            </span>
          )}
        </div>
      </div>

      {(usage.dispatches ?? 0) > usage.attempts && (
        <div className={styles.dispatchNotice}>
          {t("派发费用已知", "Dispatch costs reported")}{" "}
          {usage.dispatch_cost_known ?? 0}/{usage.dispatches}
        </div>
      )}

      <section className={styles.card}>
        <h3>
          {trace.task_id ? t("任务目标", "Task goal") : t("普通问答", "Chat")}
        </h3>
        {trace.task_id && (
          <p>{trace.goal || t("目标不可用", "Goal unavailable")}</p>
        )}
        {trace.task_id && (
          <p className={styles.metaLine}>
            {t("修订", "Revision")} {trace.task_revision ?? label("unknown")} ·{" "}
            {t("评估代次", "Evaluation")}{" "}
            {trace.evaluation_generation ?? label("unknown")}
          </p>
        )}
        <details className={styles.disclosure}>
          <summary>
            {t("运行与技能版本", "Run and skill versions")} ·{" "}
            {statusText[trace.status]}
          </summary>
          <div className={styles.kvList}>
            <div>
              {t("运行", "Run")} <code>{trace.run_id}</code>
            </div>
            {trace.task_id && (
              <div>
                {t("任务", "Task")} <code>{trace.task_id}</code>
              </div>
            )}
            {trace.instruction_id && (
              <div>
                {t("指令消息", "Instruction")} <code>{trace.instruction_id}</code>
              </div>
            )}
            {trace.continued_from_run_id && (
              <div>
                {t("来源运行", "Previous run")}{" "}
                <code>{trace.continued_from_run_id}</code>
              </div>
            )}
            {trace.retry_of_step_id && (
              <div>
                {t("重试步骤", "Retry of step")}{" "}
                <code>{trace.retry_of_step_id}</code>
              </div>
            )}
            <div>
              {t("技能快照", "Skill snapshot")}{" "}
              <code>{trace.skill_snapshot || label("unavailable")}</code>
            </div>
            {Object.entries(trace.skill_versions ?? {}).map(
              ([skill, version]) => (
                <div key={skill}>
                  {skill} <code>{version}</code>
                </div>
              ),
            )}
          </div>
        </details>
      </section>

      <section className={styles.card}>
        <h3>{t("分项结果", "Outcomes")}</h3>
        {!!trace.outcomes?.length && (
          <span className={`${styles.result} ${styles.resultHeader}`}>
            <strong>{t("项目", "Item")}</strong>
            <strong>{t("状态", "State")}</strong>
            <strong>{t("证据关联", "Evidence link")}</strong>
          </span>
        )}
        {trace.outcomes?.length ? (
          <div className={styles.outcomeList}>
            {trace.outcomes.map((outcome, index) => (
              <OutcomeRow key={index} outcome={outcome} />
            ))}
          </div>
        ) : (
          <p className={styles.emptyText}>
            {t("暂无结果记录", "No outcomes recorded")}
          </p>
        )}
      </section>

      <section className={styles.card}>
        <h3>{t("成员与执行尝试", "Members and attempts")}</h3>
        {trace.steps?.length ? (
          <div className={styles.stepList}>
            {trace.steps.map((step) => (
              <div key={step.step_id} className={styles.step}>
                <div className={styles.stepHead}>
                  <strong>{step.member_name || step.member_id}</strong>
                  <span className={styles.rolePill}>{roleLabel(step.role)}</span>
                  <span
                    className={`${styles.pill} ${styles[`pill-${outcomeTone(step.status)}`]}`}
                  >
                    {statusText[step.status]}
                  </span>
                </div>
                <details className={styles.disclosure}>
                  <summary>{t("步骤与依赖", "Step and dependencies")}</summary>
                  <div className={styles.kvList}>
                    <div>
                      {t("成员", "Member")} <code>{step.member_id}</code>
                    </div>
                    <div>
                      {t("步骤", "Step")} <code>{step.step_id}</code>
                    </div>
                    {step.from_step_id && (
                      <div>
                        {t("上游步骤", "From step")}{" "}
                        <code>{step.from_step_id}</code>
                      </div>
                    )}
                    {step.from_attempt_id && (
                      <div>
                        {t("上游尝试", "From attempt")}{" "}
                        <code>{step.from_attempt_id}</code>
                      </div>
                    )}
                    {step.retry_of_step_id && (
                      <div>
                        {t("重试步骤", "Retry of step")}{" "}
                        <code>{step.retry_of_step_id}</code>
                      </div>
                    )}
                    {!!step.depends_on?.length && (
                      <div>
                        {t("依赖", "Depends on")}{" "}
                        <code>{step.depends_on.join(", ")}</code>
                      </div>
                    )}
                  </div>
                </details>
                {step.attempts?.length ? (
                  step.attempts.map((attempt) => (
                    <AttemptRow key={attempt.attempt_id} attempt={attempt} />
                  ))
                ) : (
                  <p className={styles.emptyText}>
                    {t("暂无尝试记录", "No attempts recorded")}
                  </p>
                )}
              </div>
            ))}
          </div>
        ) : (
          <p className={styles.emptyText}>
            {t("暂无步骤记录", "No steps recorded")}
          </p>
        )}
      </section>
    </>
  );
}

function OutcomeRow({ outcome }: { outcome: Outcome }) {
  const { evidence } = outcome;
  const tone = outcomeTone(outcome.state);
  const row = (
    <span className={styles.result}>
      <span className={styles.outcomeName}>{label(outcome.kind)}</span>
      <span>
        <span className={`${styles.pill} ${styles[`pill-${tone}`]}`}>
          {label(outcome.state)}
        </span>
      </span>
      <span className={styles.outcomeLink}>{label(outcome.link)}</span>
    </span>
  );
  const fields = [
    [t("作者", "Author"), outcome.author_id],
    [t("判定者", "Judge"), outcome.judge_id],
    [t("步骤", "Step"), outcome.step_id],
    [t("尝试", "Attempt"), outcome.attempt_id],
    [t("对象摘要", "Subject digest"), outcome.subject_digest],
    [t("关联对象", "Subjects"), outcome.subject_refs?.join(", ")],
    [t("证据", "Evidence"), evidence && `${evidence.kind} ${evidence.id}`],
    [t("工具调用", "Tool call"), evidence?.call_id],
    [t("证据版本", "Evidence version"), evidence?.revision],
    [t("证据摘要", "Evidence digest"), evidence?.digest],
    [t("记录时间", "Recorded at"), evidence?.created_at],
  ].filter(([, value]) => value != null && value !== "");
  if (
    !fields.length &&
    !outcome.reason &&
    !outcome.requirement &&
    !outcome.independence
  )
    return <div className={styles.outcomeStatic}>{row}</div>;
  return (
    <details className={styles.outcomeDetails}>
      <summary>{row}</summary>
      <div className={styles.kvList}>
        {outcome.reason && <div>{label(outcome.reason)}</div>}
        {outcome.reported_verdict && (
          <div>
            {t("成员提交的判定", "Member verdict")}{" "}
            {label(outcome.reported_verdict)}
          </div>
        )}
        {outcome.requirement && (
          <div>
            {t("要求", "Requirement")} {label(outcome.requirement)}
          </div>
        )}
        {outcome.independence && (
          <div>
            {t("独立性", "Independence")} {label(outcome.independence)}
          </div>
        )}
        {fields.map(([name, value]) => (
          <div key={name}>
            {name} <code>{value}</code>
          </div>
        ))}
      </div>
    </details>
  );
}

function AttemptRow({ attempt }: { attempt: Attempt }) {
  const { input } = attempt;
  return (
    <details className={styles.attemptDetails}>
      <summary>
        {t(`尝试 ${attempt.number}`, `Attempt ${attempt.number}`)} ·{" "}
        {attemptStatusLabel(attempt.status)}
        {attempt.resolved_model && ` · ${attempt.resolved_model}`}
      </summary>
      <div className={styles.kvList}>
      <div>
        {t("尝试", "Attempt")} <code>{attempt.attempt_id}</code>
      </div>
      <div>
        {[attempt.executor, attempt.cli_version, attempt.adapter]
          .filter(Boolean)
          .join(" · ")}
      </div>
      <div>
        {t("请求模型", "Requested model")} {attempt.model || label("unknown")} ·{" "}
        {t("实际模型", "Resolved model")}{" "}
        {attempt.resolved_model || label("unknown")}
      </div>
      <div>
        {attemptUsageLabel(attempt)} ·{" "}
        {attempt.cost_completeness === "partial"
          ? t(
              `已报费用 $${attempt.reported_cost_usd ?? 0}，部分缺失`,
              `Reported $${attempt.reported_cost_usd ?? 0}, incomplete`,
            )
          : attempt.cost_known
            ? `$${attempt.reported_cost_usd ?? 0}`
            : t("费用未知", "Cost unknown")}
      </div>
      {!input ? (
        <div>{t("缺少输入记录", "Input unavailable")}</div>
      ) : (
        <>
          <div>
            {t("输入记录", "Input record")}{" "}
            {input.completeness === "exact"
              ? t("完整", "Complete")
              : label(input.completeness)}
          </div>
          <div>
            {input.task_id
              ? t(
                  `任务修订 ${input.task_revision ?? "?"}`,
                  `Task revision ${input.task_revision ?? "?"}`,
                )
              : t("未绑定任务", "No task bound")}
          </div>
          <div>
            {t("构建", "Build")} <code>{input.build_ref}</code>
          </div>
          <div>
            {t("模板", "Template")} <code>{input.template_ref}</code>
          </div>
          <div>
            {t("策略", "Policy")} <code>{input.policy_digest}</code>
          </div>
          {input.plan_digest && (
            <div>
              {t("上下文计划", "Context plan")} <code>{input.plan_digest}</code>
            </div>
          )}
          {input.dispatches?.length ? (
            input.dispatches.map((dispatch, index) => (
              <div key={index} className={styles.dispatch}>
                <strong>
                  {t(`请求 ${index + 1}`, `Request ${index + 1}`)}
                </strong>{" "}
                · {label(dispatch.state)} ·{" "}
                {sessionModeLabel(dispatch.session_mode)}
                {dispatch.result && (
                  <div>
                    {label(dispatch.result)} ·{" "}
                    {dispatch.cost_completeness === "known" ||
                    dispatch.cost_completeness === "partial"
                      ? t(
                          `已报费用 $${dispatch.reported_cost_usd ?? 0}`,
                          `Reported $${dispatch.reported_cost_usd ?? 0}`,
                        )
                      : t("费用未知", "Cost unknown")}
                    {dispatch.usage_completeness &&
                      dispatch.usage_completeness !== "unknown" && (
                        <div>
                          {dispatch.usage_completeness === "partial" &&
                            t("已知部分 · ", "Partial · ")}
                          {t("输入 / 输出", "Input / output")}{" "}
                          {dispatch.input_tokens ??
                            (dispatch.usage_completeness === "known"
                              ? 0
                              : "?")}{" "}
                          /{" "}
                          {dispatch.output_tokens ??
                            (dispatch.usage_completeness === "known"
                              ? 0
                              : "?")}{" "}
                          · {t("缓存读 / 写", "Cache read / write")}{" "}
                          {dispatch.cache_read_tokens ?? "?"} /{" "}
                          {dispatch.cache_creation_tokens ?? "?"}
                        </div>
                      )}
                  </div>
                )}
                <div>
                  {t("派发时预算", "Budget at dispatch")} ·{" "}
                  {t("返工", "Rework")}{" "}
                  {dispatch.budget.rework_rounds || t("不限", "Unlimited")} ·{" "}
                  {t("交接", "Handoffs")}{" "}
                  {dispatch.budget.max_handoffs || t("不限", "Unlimited")}
                </div>
                <div>
                  {t("请求摘要", "Request digest")}{" "}
                  <code>{dispatch.request_digest}</code>
                </div>
                <div>
                  {t("可用工具", "Available tools")}{" "}
                  <code>
                    {[
                      ...(dispatch.tools ?? []),
                      ...(dispatch.native_tools ?? []),
                    ].join(", ") || t("无", "None")}
                  </code>
                </div>
              </div>
            ))
          ) : (
            <div>{t("无派发记录", "No dispatch recorded")}</div>
          )}
        </>
      )}
      </div>
    </details>
  );
}
