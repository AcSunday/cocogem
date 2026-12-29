import { useState } from "react";
import type { Settings, SettingsInput } from "../../api/client";
import { errorText } from "../../lib/presentation";
import {
  categoryLabel,
  grantSummary,
  repositoryLabel,
  type DeliveryPolicy,
} from "../../lib/deliveryPolicy";
import delivery from "../../styles/delivery.module.css";
import { t, useLanguage } from "../../lib/i18n";
import { Modal } from "../../components/ui/Modal";
import { Select } from "../../components/ui/Select";
import { ToggleSwitch } from "../../components/ui/ToggleSwitch";
import ui from "../../styles/settings.module.css";
import { BudgetSliders } from "./BudgetSliders";
import { CollaborationBudget } from "./CollaborationBudget";
import {
  normalizePRDeliveryPolicy,
  type BudgetPolicyFormValue,
  type PatchSettingsOptions,
} from "./useGlobalSettings";

export function CollaborationSettings({
  settings,
  save,
}: {
  settings: Settings;
  save: (
    value: SettingsInput,
    options?: PatchSettingsOptions,
  ) => Promise<Settings>;
}) {
  useLanguage();
  const [editing, setEditing] = useState<Settings>();
  const saveBudget = (policy: BudgetPolicyFormValue) =>
    save({ collaboration_budget: policy }, { base: editing ?? settings });
  return (
    <div className={ui.collaboration}>
      <BudgetSliders
        policy={settings.collaboration_budget}
        onSave={saveBudget}
        onEdit={() => setEditing(settings)}
      />
      {editing && (
        <Modal
          title={t("精确调整预算", "Edit budget limits")}
          close={() => setEditing(undefined)}
        >
          <CollaborationBudget
            settings={editing}
            save={async (policy) => {
              await saveBudget(policy);
              setEditing(undefined);
            }}
          />
        </Modal>
      )}
      <AcceptanceDeliverySettings settings={settings} save={save} />
    </div>
  );
}

function DeliveryOption({
  label,
  description,
  checked,
  disabled,
  onChange,
}: {
  label: string;
  description: string;
  checked: boolean;
  disabled: boolean;
  onChange: (checked: boolean) => void;
}) {
  return (
    <div className={ui.deliveryOption} title={description}>
      <span>{label}</span>
      <ToggleSwitch
        ariaLabel={label}
        checked={checked}
        disabled={disabled}
        onChange={onChange}
      />
    </div>
  );
}

function AcceptanceDeliverySettings({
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
  const automation: DeliveryPolicy = settings.delivery_automation ?? {
    accept_reports: false,
  };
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
    <section className={"cg-glass " + ui.delivery}>
      <h2>{t("验收与交付", "Acceptance & delivery")}</h2>
      <DeliveryOption
        label={t(
          "验收通过后自动应用代码变更",
          "Apply code changes on acceptance",
        )}
        description={t(
          "仅限纯本地项目。若文件有冲突，验收会暂停。",
          "Local projects only. File conflicts pause acceptance.",
        )}
        checked={autoApply}
        disabled={saving}
        onChange={(checked) => patchDelivery({ auto_apply_on_accept: checked })}
      />
      <DeliveryOption
        label={t(
          "在 Git 仓库中自动提交本次变更",
          "Commit changes in Git repositories",
        )}
        description={t(
          "只提交本次任务自动应用的文件，保留其他改动。",
          "Only files applied by this task are committed.",
        )}
        checked={autoApply && autoCommit}
        disabled={saving || !autoApply}
        onChange={(checked) =>
          patchDelivery({ auto_commit_on_accept: checked })
        }
      />
      <DeliveryOption
        label={t(
          "自动验收已复核的内部研究报告",
          "Automatically accept verified internal research reports",
        )}
        description={t(
          "复核人需独立核对原文。不涉及投稿或对外发布。",
          "An independent reviewer must verify the originals. This excludes submissions and publication.",
        )}
        checked={automation.accept_reports}
        disabled={saving}
        onChange={(accept_reports) =>
          patchDelivery({
            delivery_automation: { ...automation, accept_reports },
          })
        }
      />
      <p className={delivery.hint}>
        {t(
          "只验收有原始材料和独立复核的报告。投稿和对外发布仍需你决定。",
          "Requires original sources and independent review. You decide on submissions and publication.",
        )}
      </p>
      <details className={ui.prOptions}>
        <summary>{t("管理自动交付", "Manage automatic delivery")}</summary>
        <DeliveryOption
          label={t("暂停所有自动交付", "Pause all automatic delivery")}
          description={t(
            "同时暂停自动提 PR、验收和合并。",
            "Pause new automatic PRs, acceptance and merges.",
          )}
          disabled={saving}
          checked={automation.paused ?? false}
          onChange={(paused) =>
            patchDelivery({ delivery_automation: { ...automation, paused } })
          }
        />
        <p className={delivery.hint}>
          {t(
            "在任务详情中为指定仓库和分支授权。旧授权不会扩大范围，需重新确认。",
            "Authorize a repository and branch from task details. Earlier grants stay limited and require confirmation for the new scope.",
          )}
        </p>
        {!!automation.repositories?.length && (
          <div className={delivery.permissionList}>
            {automation.repositories.map((rule, index) => (
              <div
                key={[rule.repo_url, rule.base_branch, rule.categories].join(
                  "/",
                )}
                className={delivery.permission}
              >
                <div>
                  <strong>
                    {repositoryLabel(rule.repo_url)} · {rule.base_branch}
                  </strong>
                  <p className={delivery.hint}>
                    {rule.categories?.map(categoryLabel).join("、")} ·{" "}
                    {rule.categories?.includes("verified_change")
                      ? grantSummary(rule)
                      : t(
                          "旧授权，需重新确认",
                          "Legacy permission, confirm again",
                        )}
                  </p>
                </div>
                <div className={delivery.buttons}>
                  <ToggleSwitch
                    compact
                    disabled={
                      saving ||
                      !!automation.paused ||
                      !rule.categories?.includes("verified_change")
                    }
                    checked={
                      !!rule.categories?.includes("verified_change") &&
                      !rule.paused
                    }
                    ariaLabel={
                      t("启用授权", "Enable rule") +
                      " " +
                      repositoryLabel(rule.repo_url) +
                      " " +
                      rule.base_branch +
                      " " +
                      rule.categories?.map(categoryLabel).join(", ")
                    }
                    onChange={(enabled) =>
                      patchDelivery({
                        delivery_automation: {
                          ...automation,
                          repositories: automation.repositories?.map((r, i) =>
                            i === index ? { ...r, paused: !enabled } : r,
                          ),
                        },
                      })
                    }
                  />
                  <button
                    type="button"
                    className="cg-pill-btn"
                    disabled={saving}
                    onClick={() =>
                      patchDelivery({
                        delivery_automation: {
                          ...automation,
                          repositories: automation.repositories?.filter(
                            (_, i) => i !== index,
                          ),
                        },
                      })
                    }
                  >
                    {t("撤销", "Revoke")}
                  </button>
                </div>
              </div>
            ))}
          </div>
        )}
        {prPolicy.auto_push_on_qa_pass && (
          <p className={delivery.hint}>
            {t(
              "旧工作空间的自动推送已停用。请从任务详情为目标仓库单独授权。",
              "Workspace-wide auto-push is retired. Authorize the target repository in task details.",
            )}
          </p>
        )}
      </details>
      <details className={ui.prOptions}>
        <summary>{t("PR 选项", "PR options")}</summary>
        <DeliveryOption
          label={t("默认创建 Draft PR（草稿）", "Create Draft PR by default")}
          description={t(
            "新建 PR 时默认标为草稿。",
            "Mark new pull requests as drafts.",
          )}
          checked={prPolicy.pr_draft}
          disabled={saving}
          onChange={(checked) => patchPRPolicy({ pr_draft: checked })}
        />
        <div className={ui["settings-fields"]}>
          <label>
            {t("验收通过默认收尾动作", "Default action on acceptance")}
            <Select
              aria-label={t(
                "验收通过默认收尾动作",
                "Default action on acceptance",
              )}
              disabled={saving}
              value={prPolicy.on_accept_action}
              onChange={(selected) =>
                patchPRPolicy({ on_accept_action: selected })
              }
            >
              <option value="mark_complete_only">
                {t(
                  "仅标记完成（保留 PR 由团队合并）",
                  "Mark complete only (keep PR open)",
                )}
              </option>
              <option value="merge_pr">
                {t(
                  "验收并合并 PR（合并后清理本地分支）",
                  "Accept & merge PR (clean local branch)",
                )}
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
              <option value="squash">
                {t("Squash 合并", "Squash and merge")}
              </option>
              <option value="merge">
                {t("Merge 提交", "Create merge commit")}
              </option>
              <option value="rebase">
                {t("Rebase 合并", "Rebase and merge")}
              </option>
            </Select>
          </label>
        </div>
      </details>

      {error && <p role="alert">{error}</p>}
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
