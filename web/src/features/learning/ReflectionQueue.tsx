import { useCallback, useEffect, useState } from "react";
import { listReflections, type ReflectionJob } from "../../api/learning";
import {
  decideMemory,
  listMemories,
  proposeMemory,
  type MemoryEntry,
} from "../../api/memories";
import { Select } from "../../components/ui/Select";
import { t } from "../../lib/i18n";
import { errorText, formatDateTime } from "../../lib/presentation";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import styles from "../../styles/learning.module.css";

const cx = scoped(base, controls, styles);

function jobBadgeClass(status: string) {
  switch (status) {
    case "succeeded":
      return "badgeOk";
    case "running":
    case "queued":
      return "badgeInfo";
    case "skipped":
    case "aborted":
      return "badgeWarn";
    case "failed":
      return "badgeBad";
    default:
      return "";
  }
}

function triggerLabel(trigger: string) {
  switch (trigger) {
    case "user_correction":
      return t("用户纠正", "User correction");
    case "rework_to_pass":
      return t("返工通过", "Rework to pass");
    case "repeated_failure":
      return t("重复失败", "Repeated failure");
    default:
      return trigger;
  }
}

function statusLabel(status: string) {
  switch (status) {
    case "queued":
      return t("排队中", "Queued");
    case "running":
      return t("抽取中", "Running");
    case "succeeded":
      return t("已生成草稿", "Draft created");
    case "skipped":
      return t("已跳过", "Skipped");
    case "aborted":
      return t("来源已失效", "Aborted");
    case "failed":
      return t("失败", "Failed");
    default:
      return status;
  }
}

function needsVerification(entry: MemoryEntry) {
  return (
    entry.kind === "procedure" ||
    entry.evidence_grade === "inference" ||
    entry.evidence_grade === "hypothesis"
  );
}

export function ReflectionQueue({
  workspaceID,
  onOpenSettings,
}: {
  workspaceID: string;
  onOpenSettings: () => void;
}) {
  const [proposals, setProposals] = useState<MemoryEntry[]>([]);
  const [jobs, setJobs] = useState<ReflectionJob[]>([]);
  const [loading, setLoading] = useState(true);
  const [busyID, setBusyID] = useState("");
  const [error, setError] = useState("");
  const [verifyingID, setVerifyingID] = useState("");
  const [draftKind, setDraftKind] = useState("experience");
  const [draftTopic, setDraftTopic] = useState("");
  const [draftBody, setDraftBody] = useState("");
  const [draftAppliesWhen, setDraftAppliesWhen] = useState("");

  function openVerify(entry: MemoryEntry) {
    setError("");
    setVerifyingID(entry.id);
    setDraftKind(entry.kind === "procedure" ? "experience" : entry.kind);
    setDraftTopic(entry.topic);
    setDraftBody(entry.body);
    setDraftAppliesWhen(entry.applies_when ?? "");
  }

  async function verifyAndApprove(entry: MemoryEntry) {
    if (busyID || !draftTopic.trim() || !draftBody.trim()) return;
    setBusyID(entry.id);
    setError("");
    try {
      const created = await proposeMemory(workspaceID, {
        request_id: crypto.randomUUID(),
        scope: "workspace",
        kind: draftKind,
        topic: draftTopic.trim(),
        body: draftBody.trim(),
        applies_when: draftAppliesWhen.trim() || undefined,
        hints: entry.hints?.length ? entry.hints : undefined,
        source_thread_id: entry.source_thread_id || undefined,
        source_message_id: entry.source_message_id || undefined,
      });
      if (created.status === "proposed" || created.status === "deferred") {
        await decideMemory(created, {
          action: "approve",
          request_id: crypto.randomUUID(),
          reason: t("人工核实反思草稿", "Human verified reflection draft"),
        });
      }
      await decideMemory(entry, {
        action: "reject",
        request_id: crypto.randomUUID(),
        reason: t("已核实并转为正式记忆", "Verified and promoted to active memory"),
      });
      setVerifyingID("");
      await load();
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusyID("");
    }
  }

  const load = useCallback(async () => {
    setError("");
    try {
      const [memPage, jobList] = await Promise.all([
        listMemories(workspaceID, { status: "proposed", limit: 30 }),
        listReflections(workspaceID, 30),
      ]);
      setProposals(memPage.items ?? []);
      setJobs(jobList.items ?? []);
    } catch (err) {
      setError(errorText(err));
    } finally {
      setLoading(false);
    }
  }, [workspaceID]);

  useEffect(() => {
    setVerifyingID("");
    setLoading(true);
    void load();
  }, [load]);

  async function decide(entry: MemoryEntry, action: "approve" | "reject" | "defer") {
    if (busyID) return;
    setBusyID(entry.id);
    setError("");
    try {
      await decideMemory(entry, {
        action,
        request_id: crypto.randomUUID(),
      });
      await load();
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusyID("");
    }
  }

  return (
    <div className={cx("section")}>
      {error && (
        <p className={cx("error")} role="alert">
          {error}
        </p>
      )}

      <div className={cx("sectionHead")}>
        <h2>{t("待审核经验草稿", "Pending Review")}</h2>
        <div className={cx("row")}>
          <button type="button" onClick={onOpenSettings}>
            {t("反思开关与预算", "Reflection settings")}
          </button>
          <button type="button" onClick={() => void load()}>
            {t("刷新", "Refresh")}
          </button>
        </div>
      </div>

      {loading ? (
        <p className={cx("muted")} role="status">
          {t("正在加载待审核记录…", "Loading pending reflections…")}
        </p>
      ) : proposals.length === 0 ? (
        <div className={cx("empty")}>
          {t(
            "暂无待审核的反思草稿。在项目设置中开启异步反思后，用户纠错、返工通过或跨根任务重复失败会自动入队。",
            "No pending reflection drafts yet. Enable async reflection in workspace settings to capture corrections, rework passes, and repeated failures.",
          )}
        </div>
      ) : (
        proposals.map((entry) => (
          <article key={entry.id} className={cx("card")}>
            <div className={cx("cardHead")}>
              <h3 className={cx("cardTitle")}>{entry.topic}</h3>
              <div className={cx("row")}>
                <span className={cx("badge", "badgeWarn")}>
                  {t("待审核", "Proposed")}
                </span>
                <span className={cx("badge")}>{entry.kind}</span>
                <span className={cx("badge")}>{entry.evidence_grade}</span>
              </div>
            </div>
            <p className={cx("bodyText")}>{entry.body}</p>
            {entry.applies_when && (
              <p className={cx("muted")}>
                {t("适用时机：", "Applies when: ")}
                {entry.applies_when}
              </p>
            )}
            {!!entry.hints?.length && (
              <div className={cx("hints")}>
                {entry.hints.map((hint) => (
                  <span key={hint} className={cx("badge", "badgeInfo")}>
                    {hint}
                  </span>
                ))}
              </div>
            )}
            {needsVerification(entry) && (
              <p className={cx("verifyNote")}>
                {entry.kind === "procedure"
                  ? t(
                      "流程类草稿需人工核实并改存为偏好、知识或经验后才能生效。",
                      "Procedure drafts must be reviewed and saved as a confirmed preference, knowledge, or experience entry.",
                    )
                  : t(
                      "推断草稿需人工核实后才能生效。",
                      "Inferred drafts require human verification before activation.",
                    )}
              </p>
            )}
            {verifyingID === entry.id ? (
              <form
                className={cx("verifyForm")}
                onSubmit={(event) => {
                  event.preventDefault();
                  void verifyAndApprove(entry);
                }}
              >
                <div className={cx("gridTwo")}>
                  <div className={cx("field")}>
                    <label htmlFor={`verify-kind-${entry.id}`}>
                      {t("记忆类型", "Memory kind")}
                    </label>
                    <Select
                      id={`verify-kind-${entry.id}`}
                      value={draftKind}
                      onChange={setDraftKind}
                    >
                      <option value="preference">{t("偏好", "Preference")}</option>
                      <option value="knowledge">{t("知识", "Knowledge")}</option>
                      <option value="experience">{t("经验", "Experience")}</option>
                    </Select>
                  </div>
                  <div className={cx("field")}>
                    <label htmlFor={`verify-topic-${entry.id}`}>
                      {t("主题", "Topic")}
                    </label>
                    <input
                      id={`verify-topic-${entry.id}`}
                      value={draftTopic}
                      onChange={(event) => setDraftTopic(event.target.value)}
                      required
                    />
                  </div>
                </div>
                <div className={cx("field")}>
                  <label htmlFor={`verify-body-${entry.id}`}>
                    {t("核实内容", "Verified content")}
                  </label>
                  <textarea
                    id={`verify-body-${entry.id}`}
                    rows={3}
                    value={draftBody}
                    onChange={(event) => setDraftBody(event.target.value)}
                    required
                  />
                </div>
                <div className={cx("field")}>
                  <label htmlFor={`verify-when-${entry.id}`}>
                    {t("适用时机", "Applies when")}
                  </label>
                  <input
                    id={`verify-when-${entry.id}`}
                    value={draftAppliesWhen}
                    onChange={(event) => setDraftAppliesWhen(event.target.value)}
                  />
                </div>
                <div className={cx("row")}>
                  <button
                    type="submit"
                    className={cx("primary")}
                    disabled={!!busyID || !draftTopic.trim() || !draftBody.trim()}
                  >
                    {t("确认写入并批准", "Confirm and approve")}
                  </button>
                  <button
                    type="button"
                    disabled={!!busyID}
                    onClick={() => setVerifyingID("")}
                  >
                    {t("取消", "Cancel")}
                  </button>
                </div>
              </form>
            ) : (
              <div className={cx("row")}>
                {needsVerification(entry) ? (
                  <button
                    type="button"
                    className={cx("primary")}
                    disabled={!!busyID}
                    onClick={() => openVerify(entry)}
                  >
                    {t("核实并批准", "Verify and approve")}
                  </button>
                ) : (
                  <button
                    type="button"
                    className={cx("primary")}
                    disabled={!!busyID}
                    onClick={() => void decide(entry, "approve")}
                  >
                    {t("批准生效", "Approve")}
                  </button>
                )}
                <button
                  type="button"
                  disabled={!!busyID}
                  onClick={() => void decide(entry, "defer")}
                >
                  {t("暂缓", "Defer")}
                </button>
                <button
                  type="button"
                  disabled={!!busyID}
                  onClick={() => void decide(entry, "reject")}
                >
                  {t("拒绝", "Reject")}
                </button>
              </div>
            )}
          </article>
        ))
      )}

      <div className={cx("sectionHead")}>
        <h2>{t("反思任务队列", "Reflection Jobs")}</h2>
      </div>
      {jobs.length === 0 ? (
        <div className={cx("empty")}>
          {t("暂无反思队列记录。", "No reflection jobs recorded yet.")}
        </div>
      ) : (
        <div className={cx("tableWrap")}>
          <table className={cx("table")}>
            <thead>
              <tr>
                <th>{t("触发类型", "Trigger")}</th>
                <th>{t("状态", "Status")}</th>
                <th>{t("摘要", "Summary")}</th>
                <th>{t("关联记忆", "Memory")}</th>
                <th>{t("时间", "Time")}</th>
              </tr>
            </thead>
            <tbody>
              {jobs.map((job) => (
                <tr key={job.id}>
                  <td>{triggerLabel(job.trigger_type)}</td>
                  <td>
                    <span className={cx("badge", jobBadgeClass(job.status))}>
                      {statusLabel(job.status)}
                    </span>
                    {job.last_error && (
                      <div className={cx("muted")}>{job.last_error}</div>
                    )}
                  </td>
                  <td>{job.payload.summary}</td>
                  <td>{job.memory_id ? job.memory_id.slice(0, 8) : "—"}</td>
                  <td>{formatDateTime(job.updated_at)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}
