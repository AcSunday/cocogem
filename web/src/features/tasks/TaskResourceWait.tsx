import { useState } from "react";
import type { ProjectTaskView } from "../../api/client";
import { t } from "../../lib/i18n";
import { formatDateTime } from "../../lib/presentation";
import { scoped } from "../../styles/classes";
import controls from "../../styles/controls.module.css";
import styles from "../../styles/project.module.css";

const cx = scoped(controls, styles);
type Task = ProjectTaskView["task"];
type Member = (id: string) => string;

export function TaskResourceWait({
  wait,
  member,
  busy,
  retry,
}: {
  wait: NonNullable<Task["resource_wait"]>;
  member: Member;
  busy: boolean;
  retry: (replacement?: string) => void;
}) {
  const [selected, setSelected] = useState("");
  const options = wait.replacement_agent_ids ?? [];
  const replacement = options.includes(selected) ? selected : "";
  return (
    <section
      aria-label={t("等待恢复", "Awaiting recovery")}
      className={cx("task-brief-ask", "task-checks")}
    >
      <strong>
        {member(wait.agent_id)}
        {wait.provider && ` · ${wait.provider}`}
      </strong>
      <p className={cx("task-brief-ask-note")}>
        {wait.remaining != null
          ? t(`剩余额度 ${wait.remaining}`, `Quota remaining ${wait.remaining}`)
          : wait.reason === "quota_exhausted"
            ? t("额度已用完", "Quota exhausted")
            : t("剩余额度未知", "Remaining quota unknown")}
        {" · "}
        {wait.reset_at
          ? t(
              `预计恢复 ${formatDateTime(wait.reset_at)}`,
              `Expected reset ${formatDateTime(wait.reset_at)}`,
            )
          : t("恢复时间暂时未知", "Recovery time unknown")}
      </p>
      <p className={cx("task-brief-ask-note")}>{wait.resume_condition}</p>
      <p className={cx("task-brief-ask-hint")}>
        {wait.source} · {formatDateTime(wait.observed_at)} ·{" "}
        {t("额外付费上限", "Extra spending limit")} ${wait.extra_paid_limit_usd}
      </p>
      {wait.retry_allowed && (
        <button
          type="button"
          className={cx("small")}
          disabled={busy}
          onClick={() => retry()}
        >
          {t("恢复后重试原步骤", "Retry original step after recovery")}
        </button>
      )}
      {options.length > 0 && (
        <div className={cx("task-brief-ask-actions")}>
          <select
            aria-label={t("改派给", "Reassign to")}
            value={replacement}
            disabled={busy}
            onChange={(event) => setSelected(event.target.value)}
          >
            <option value="">
              {t("选择接手成员", "Select a replacement")}
            </option>
            {options.map((id) => (
              <option key={id} value={id}>
                {member(id)}
              </option>
            ))}
          </select>
          <button
            type="button"
            className={cx("primary", "small")}
            disabled={busy || !replacement}
            onClick={() => retry(replacement)}
          >
            {t("确认改派此步骤", "Confirm reassignment")}
          </button>
        </div>
      )}
    </section>
  );
}
