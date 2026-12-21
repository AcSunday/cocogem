import { useCallback, useEffect, useState } from "react";
import { listReflections, type ReflectionJob } from "../../api/learning";
import {
  decideMemory,
  listMemories,
  type MemoryEntry,
} from "../../api/memories";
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
            <div className={cx("row")}>
              <button
                type="button"
                className={cx("primary")}
                disabled={!!busyID}
                onClick={() => void decide(entry, "approve")}
              >
                {t("批准生效", "Approve")}
              </button>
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
