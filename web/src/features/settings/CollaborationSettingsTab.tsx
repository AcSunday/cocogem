import { useState } from "react";
import type { Agent, Settings, SettingsInput } from "../../api/client";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import layout from "../../styles/layout.module.css";
import conversation from "../../styles/conversation.module.css";
import panels from "../../styles/panels.module.css";
import settings from "../../styles/settings.module.css";

const cx = scoped(base, controls, layout, conversation, panels, settings);
import { errorText } from "../../lib/presentation";
import { t, useLanguage } from "../../lib/i18n";
import { CollaborationBudget } from "../permissions/PermissionSettings";
import {
  normalizeBudgetPolicy,
  normalizePRDeliveryPolicy,
} from "./useGlobalSettings";
import { Select } from "../../components/ui/Select";
import { ToggleSwitch } from "../../components/ui/ToggleSwitch";

/** Only collaboration defaults; the permission is patched from its own page. */
const editable = (settings: Settings): SettingsInput => ({
  default_coordinator_id: settings.default_coordinator_id ?? "",
  collaboration_budget: normalizeBudgetPolicy(settings.collaboration_budget),
});

/** Global collaboration defaults; a member is only used where the workspace grants it. */
export function CollaborationSettings({
  agents,
  settings,
  save,
}: {
  agents: Agent[];
  settings: Settings;
  save: (value: SettingsInput) => Promise<Settings>;
}) {
  useLanguage();
  const [value, setValue] = useState<SettingsInput>(() => editable(settings));
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [saved, setSaved] = useState(false);
  const enabled = agents.filter((agent) => !agent.disabled);
  // Saving never resends a member the server would reject: disabled or removed
  // profiles are cleared from the value before the PATCH.
  const clearUnavailable = (current: SettingsInput): SettingsInput => {
    const ids = new Set(enabled.map((agent) => agent.id));
    return {
      default_coordinator_id: ids.has(current.default_coordinator_id ?? "")
        ? (current.default_coordinator_id ?? "")
        : "",
      // Only the coordinator is sent: the budget has its own form, and a
      // field-merge PATCH must not resend a stale snapshot of it.
    };
  };
  const memberOptions = (current: string) => [
    <option key="" value="">
      {t("使用会话可用成员", "Use available conversation member")}
    </option>,
    ...enabled.map((agent) => (
      <option key={agent.id} value={agent.id}>
        {agent.display_name} (@{agent.handle})
      </option>
    )),
    ...(current && !enabled.some((agent) => agent.id === current)
      ? [
          <option key="unavailable" value={current}>
            {t(
              "原成员已停用或不存在，保存时清除",
              "Previous member is disabled or missing (cleared on save)",
            )}
          </option>,
        ]
      : []),
  ];
  return (
    <>
      <form
        className={cx("settings-form")}
        onSubmit={(event) => {
          event.preventDefault();
          setSaving(true);
          setError("");
          setSaved(false);
          void save(clearUnavailable(value))
            .then((next) => {
              setValue(editable(next));
              setSaved(true);
            })
            .catch((error) => setError(errorText(error)))
            .finally(() => setSaving(false));
        }}
      >
        <section className={cx("settings-section")}>
          <h3>{t("默认协调", "Default coordination")}</h3>
          <p>
            {t(
              "未 @ 指定成员时由默认协调者统筹分工；若不在当前空间或已停用，自动改用会话内可用成员。",
              "Coordinates tasks when no member is @mentioned; falls back to an active member if unavailable.",
            )}
          </p>
          <label>
            {t("默认协调者", "Default coordinator")}
            <Select
              value={value.default_coordinator_id ?? ""}
              onChange={(selected) => {
                setSaved(false);
                setValue({ ...value, default_coordinator_id: selected });
              }}
            >
              {memberOptions(value.default_coordinator_id ?? "")}
            </Select>
          </label>
          {error && (
            <p role="alert" className={cx("error")}>
              {error}
            </p>
          )}
          {saved && (
            <p role="status">
              {t(
                "协作默认已保存，新会话会使用这些选择。",
                "Collaboration defaults saved; new conversations will use these settings.",
              )}
            </p>
          )}
          <div className={cx("form-actions")}>
            <button
              type="submit"
              className="cg-pill-btn primary"
              disabled={saving}
            >
              {saving
                ? t("保存中…", "Saving…")
                : t("保存协作默认", "Save collaboration defaults")}
            </button>
          </div>
        </section>
      </form>
      <AcceptanceDeliverySettings settings={settings} save={save} />
      <CollaborationBudget
        settings={settings}
        save={(policy) =>
          // Field merge: only the budget is sent, so the permission, roles and
          // retention are never rewritten by saving the collaboration defaults.
          save({ collaboration_budget: policy })
        }
      />
    </>
  );
}


export function AcceptanceDeliverySettings({
  settings,
  save,
}: {
  settings: Settings;
  save: (value: SettingsInput) => Promise<Settings>;
}) {
  useLanguage();
  const autoApply = settings.auto_apply_on_accept ?? true;
  const autoCommit = settings.auto_commit_on_accept ?? true;
  const prPolicy = normalizePRDeliveryPolicy(settings.pr_delivery_policy);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [saved, setSaved] = useState(false);

  const patchDelivery = (patch: SettingsInput) => {
    setSaving(true);
    setError("");
    setSaved(false);
    void save(patch)
      .then(() => {
        setSaved(true);
      })
      .catch((failure) => setError(errorText(failure)))
      .finally(() => setSaving(false));
  };

  const patchPRPolicy = (partial: Partial<typeof prPolicy>) => {
    patchDelivery({
      pr_delivery_policy: {
        ...prPolicy,
        ...partial,
      },
    });
  };

  return (
    <section className={cx("settings-section")}>
      <h3>{t("验收与变更交付", "Acceptance & Change Delivery")}</h3>
      <p>
        {t(
          "分别配置纯本地项目与关联远程仓库项目的默认交付策略；全局生效，项目级可按需覆盖。",
          "Configure global default delivery policies for local-only projects and remote Git (PR-mode) projects; projects can override PR defaults individually.",
        )}
      </p>

      <div className={cx("settings-subsection")}>
        <h4>{t("纯本地项目（未配置远程仓库）", "Local-only projects (no remote repo)")}</h4>
        <div className={cx("settings-toggle-list")}>
          <div className={cx("settings-toggle-row")}>
            <div className={cx("settings-toggle-copy")}>
              <strong>
                {t(
                  "验收通过时自动应用代码变更",
                  "Auto-apply code changes on acceptance",
                )}
              </strong>
              <p>
                {t(
                  "人工验收通过后，自动将任务隔离区中的待处理改动写入项目目录；如检测到文件冲突则阻止验收并提示处理。",
                  "Automatically applies pending candidate changes to the project directory when review passes; blocks acceptance on file conflicts.",
                )}
              </p>
            </div>
            <ToggleSwitch
              checked={autoApply}
              disabled={saving}
              ariaLabel={t(
                "验收通过时自动应用代码变更",
                "Auto-apply code changes on acceptance",
              )}
              onChange={(checked) =>
                patchDelivery({ auto_apply_on_accept: checked })
              }
            />
          </div>
          <div
            className={cx("settings-toggle-row")}
            data-disabled={!autoApply ? "true" : undefined}
          >
            <div className={cx("settings-toggle-copy")}>
              <strong>
                {t(
                  "Git 仓库中自动提交本次变更",
                  "Auto-commit applied changes in Git repositories",
                )}
              </strong>
              <p>
                {t(
                  "自动应用完成后，若项目目录属于 Git 仓库，仅提交本次任务应用的文件，不影响工作区其他未提交改动。",
                  "When the project is a Git repository, creates a scoped commit containing only the applied task files without touching unrelated edits.",
                )}
              </p>
            </div>
            <ToggleSwitch
              checked={autoApply && autoCommit}
              disabled={saving || !autoApply}
              ariaLabel={t(
                "Git 仓库中自动提交本次变更",
                "Auto-commit applied changes in Git repositories",
              )}
              onChange={(checked) =>
                patchDelivery({ auto_commit_on_accept: checked })
              }
            />
          </div>
        </div>
      </div>

      <div className={cx("settings-subsection")}>
        <h4>
          {t(
            "远程仓库项目默认策略（PR 模式）",
            "Remote Git project defaults (PR mode)",
          )}
        </h4>
        <div className={cx("settings-toggle-list")}>
          <div className={cx("settings-toggle-row")}>
            <div className={cx("settings-toggle-copy")}>
              <strong>
                {t(
                  "QA 通过后自动推送并创建 PR",
                  "Auto-push & create PR on QA pass",
                )}
              </strong>
              <p>
                {t(
                  "关闭时（默认），QA 通过后本地任务分支、干净 commit 与 PR 草稿就绪，由你在任务详情一键推送；开启后自动推送并创建 PR，提前触发远端 CI。",
                  "When off (default), QA pass prepares a clean local branch, single commit, and editable PR draft for one-click push; when on, automatically pushes and opens the PR to trigger CI early.",
                )}
              </p>
            </div>
            <ToggleSwitch
              checked={prPolicy.auto_push_on_qa_pass}
              disabled={saving}
              ariaLabel={t(
                "QA 通过后自动推送并创建 PR",
                "Auto-push & create PR on QA pass",
              )}
              onChange={(checked) =>
                patchPRPolicy({ auto_push_on_qa_pass: checked })
              }
            />
          </div>
          <div className={cx("settings-toggle-row")}>
            <div className={cx("settings-toggle-copy")}>
              <strong>
                {t(
                  "默认创建 Draft PR（草稿）",
                  "Create Draft PR by default",
                )}
              </strong>
              <p>
                {t(
                  "自动或一键创建 PR 时默认以 Draft 形态提交，降低团队仓库评审噪音。",
                  "Opens new PRs/MRs as Draft by default to avoid premature review notifications.",
                )}
              </p>
            </div>
            <ToggleSwitch
              checked={prPolicy.pr_draft}
              disabled={saving}
              ariaLabel={t(
                "默认创建 Draft PR（草稿）",
                "Create Draft PR by default",
              )}
              onChange={(checked) => patchPRPolicy({ pr_draft: checked })}
            />
          </div>
        </div>
        <div className={cx("settings-fields")}>
          <label>
            {t("验收通过默认收尾动作", "Default action on acceptance")}
            <Select
              aria-label={t("验收通过默认收尾动作", "Default action on acceptance")}
              disabled={saving}
              value={prPolicy.on_accept_action}
              onChange={(selected) =>
                patchPRPolicy({ on_accept_action: selected })
              }
            >
              <option value="mark_complete_only">
                {t("仅标记完成（保留 PR 由团队合并）", "Mark complete only (keep PR open)")}
              </option>
              <option value="merge_pr">
                {t("验收并合并 PR（合并后清理本地分支）", "Accept & merge PR (clean local branch)")}
              </option>
            </Select>
          </label>
          <label>
            {t("默认合并策略", "Default merge strategy")}
            <Select
              aria-label={t("默认合并策略", "Default merge strategy")}
              disabled={saving}
              value={prPolicy.merge_strategy}
              onChange={(selected) =>
                patchPRPolicy({ merge_strategy: selected })
              }
            >
              <option value="squash">{t("Squash 合并", "Squash and merge")}</option>
              <option value="merge">{t("Merge 提交", "Create merge commit")}</option>
              <option value="rebase">{t("Rebase 合并", "Rebase and merge")}</option>
            </Select>
          </label>
        </div>
      </div>

      {error && (
        <p role="alert" className={cx("error")}>
          {error}
        </p>
      )}
      {saved && (
        <p role="status">
          {t(
            "验收交付设置已保存并立即生效。",
            "Acceptance delivery settings saved and applied immediately.",
          )}
        </p>
      )}
    </section>
  );
}
