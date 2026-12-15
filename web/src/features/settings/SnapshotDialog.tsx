import type { Run } from "../../api/client";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import layout from "../../styles/layout.module.css";
import conversation from "../../styles/conversation.module.css";
import panels from "../../styles/panels.module.css";
import settings from "../../styles/settings.module.css";

const cx = scoped(base, controls, layout, conversation, panels, settings);
import {
  executionPolicyRows,
  formatDateTime,
  getLegacyPolicyNote,
  getPolicyNote,
  runMethod,
  skillLabel,
} from "../../lib/presentation";
import { t, useLanguage } from "../../lib/i18n";
import { Modal } from "../../components/ui/Modal";

export function SnapshotDialog({
  run,
  close,
}: {
  run: Run;
  close: () => void;
}) {
  useLanguage();
  // Only the persisted method/selection reaches the snapshot; a missing record
  // stays the free label instead of being inferred from messages.
  const method = runMethod(run);
  const policyRows = executionPolicyRows(run.execution_policy);
  const startedAt = formatDateTime(run.started_at);
  const deadlineAt = formatDateTime(run.deadline_at);
  return (
    <Modal
      title={t("本次协作配置快照", "Collaboration Configuration Snapshot")}
      close={close}
    >
      <p>
        {t(
          `协作会话 · 创建于 ${formatDateTime(run.created_at)}`,
          `Collaborative conversation · Created ${formatDateTime(run.created_at)}`,
        )}
      </p>
      <p>
        {t(`本轮方法：${method.label}`, `Approach: ${method.label}`)}
      </p>
      {method.reason && (
        <p className={cx("muted")}>
          {t(`选择原因：${method.reason}`, `Reason: ${method.reason}`)}
        </p>
      )}
      {run.coordinator_id && (
        <p>
          {t("本轮协调者：", "Coordinator: ")}
          {run.agents?.find((agent) => agent.id === run.coordinator_id)
            ?.display_name || t("成员", "Member")}
        </p>
      )}
      <section className={cx("snapshot-member")}>
        <h3>
          {t("执行策略（本次协作冻结）", "Execution policy (locked for this run)")}
        </h3>
        {policyRows.length ? (
          <dl>
            {policyRows.map((row) => (
              <div key={row.label}>
                <dt>{row.label}</dt>
                <dd>{row.value}</dd>
              </div>
            ))}
          </dl>
        ) : (
          <p className={cx("muted")}>{getLegacyPolicyNote()}</p>
        )}
        {startedAt && (
          <p>{t(`开始时间：${startedAt}`, `Started at: ${startedAt}`)}</p>
        )}
        {run.execution_policy &&
          (run.execution_policy.run_timeout_ns > 0 ? (
            <p>
              {deadlineAt
                ? t(`截止时间：${deadlineAt}`, `Deadline: ${deadlineAt}`)
                : startedAt
                  ? t("截止时间：未记录", "Deadline: Not recorded")
                  : t(
                      "尚未派发，期限从首次执行开始计算",
                      "Not dispatched yet; time limit starts on first execution",
                    )}
            </p>
          ) : (
            <p>{t("截止时间：不设绝对期限", "Deadline: No hard time limit")}</p>
          ))}
        {!run.execution_policy && deadlineAt && (
          <p>{t(`截止时间：${deadlineAt}`, `Deadline: ${deadlineAt}`)}</p>
        )}
        {policyRows.length > 0 && (
          <p className={cx("muted")}>{getPolicyNote()}</p>
        )}
      </section>
      {run.agents?.map((agent) => (
        <section className={cx("snapshot-member")} key={agent.id}>
          <h3>
            {agent.display_name} (@{agent.handle})
          </h3>
          <p className={cx("muted")}>
            {t(`配置版本 ${agent.revision}`, `Config rev ${agent.revision}`)} ·{" "}
            {agent.executor ? `${agent.executor} · ` : ""}
            {agent.model === "default"
              ? t("CLI 默认模型", "CLI default model")
              : agent.model}
          </p>
          {agent.role_description && <p>{agent.role_description}</p>}
        </section>
      ))}
      {(run.skill_versions != null || run.skill_ids != null) && (
        <section className={cx("snapshot-member")}>
          <h3>{t("共享协作技能", "Shared collaboration skills")}</h3>
          {Object.entries(run.skill_versions ?? {}).map(([id, version]) => (
            <p key={id}>
              {skillLabel(id)} ·{" "}
              <code title={version}>{version.slice(0, 12)}</code>
            </p>
          ))}
          {!Object.keys(run.skill_versions ?? {}).length && (
            <p className={cx("muted")}>
              {t(
                "本次协作未启用共享技能。",
                "No shared skills were enabled for this run.",
              )}
            </p>
          )}
        </section>
      )}
      <p className={cx("muted")}>
        {t(
          "历史快照不随成员改名、模型或权限编辑而改变。",
          "Historical snapshots remain unchanged even if member names, models, or permissions are edited later.",
        )}
      </p>
    </Modal>
  );
}
