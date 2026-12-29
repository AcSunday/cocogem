import { useState } from "react";
import type { Settings, TaskPRState } from "../../api/client";
import { ToggleSwitch } from "../../components/ui/ToggleSwitch";
import {
  categoryLabel,
  grantSummary,
  replaceGrant,
  repositoryLabel,
  type RepositoryGrant,
} from "../../lib/deliveryPolicy";
import { t, useLanguage } from "../../lib/i18n";
import { errorText } from "../../lib/presentation";
import {
  useGlobalSettings,
  type SettingsState,
} from "../settings/useGlobalSettings";
import ui from "../../styles/delivery.module.css";

type Scope = {
  repo: string;
  branch: string;
  category: string;
  digest: string;
  canMerge: boolean;
};

export function RepositoryAutomation({ pr }: { pr: TaskPRState }) {
  useLanguage();
  const [open, setOpen] = useState(false);
  const { repo_url: repo, base_branch: branch, assessment, provider } = pr;
  const category = assessment?.category;
  const digest = assessment?.workflow_digest;
  if (
    !repo ||
    !repositoryLabel(repo) ||
    !branch ||
    !digest ||
    category !== "verified_change" ||
    !categoryLabel(category) ||
    assessment?.reason ||
    !["github", "gitlab"].includes(provider ?? "")
  )
    return null;
  return (
    <div className={ui.grant}>
      <button
        type="button"
        className={ui.disclose}
        aria-expanded={open}
        onClick={() => setOpen(!open)}
      >
        {t("此类任务的自动交付", "Automatic delivery for similar work")}
      </button>
      {open && (
        <GrantLoader
          key={[repo, branch, category, digest].join("/")}
          repo={repo}
          branch={branch}
          category={category}
          digest={digest}
          canMerge={provider === "github"}
        />
      )}
    </div>
  );
}

function GrantLoader(scope: Scope) {
  const { settings, patch, error, loading } = useGlobalSettings();
  if (!settings)
    return (
      <p role="status">
        {loading ? t("正在读取授权…", "Loading permissions…") : error}
      </p>
    );
  return <GrantOptions scope={scope} settings={settings} patch={patch} />;
}

function GrantOptions({
  scope,
  settings,
  patch,
}: {
  scope: Scope;
  settings: Settings;
  patch: SettingsState["patch"];
}) {
  const { repo, branch, category, digest, canMerge } = scope;
  const [edit, setEdit] = useState<{
    base: Settings;
    grant: RepositoryGrant;
  }>();
  const [confirmed, setConfirmed] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [saved, setSaved] = useState(false);
  const base = edit?.base ?? settings;
  const policy = base.delivery_automation ?? { accept_reports: false };
  const previous = policy.repositories?.find(
    (r) =>
      r.repo_url === repo &&
      r.base_branch === branch &&
      r.categories?.includes(category),
  );
  const active =
    previous && !previous.paused && previous.workflow_digest === digest
      ? previous
      : undefined;
  const grant = edit?.grant ?? {
    repo_url: repo,
    base_branch: branch,
    workflow_digest: digest,
    categories: [category],
    auto_push: active?.auto_push ?? false,
    auto_accept: active?.auto_accept ?? false,
    auto_merge: canMerge && (active?.auto_merge ?? false),
    effects_confirmed: false,
  };
  const change = (values: Partial<RepositoryGrant>) => {
    setEdit({ base, grant: { ...grant, ...values } });
    setConfirmed(false);
    setSaved(false);
    setError("");
  };
  const enabled = grant.auto_push || grant.auto_accept;
  const submit = async () => {
    if (saving || !edit || (enabled && !confirmed)) return;
    setSaving(true);
    setSaved(false);
    setError("");
    try {
      await patch(
        {
          delivery_automation: replaceGrant(policy, {
            ...grant,
            effects_confirmed: confirmed,
          }),
        },
        { base },
      );
      setEdit(undefined);
      setSaved(true);
      setConfirmed(false);
    } catch (err) {
      setError(errorText(err));
    } finally {
      setSaving(false);
    }
  };

  return (
    <div className={ui.options}>
      <div>
        <strong>{categoryLabel(category)}</strong>
        <p>
          {repositoryLabel(repo)} · {branch}
        </p>
      </div>
      <p>
        {t(
          "仅用于后续任务。不限改动类型，须能安全撤回，并由非作者复核风险和测试。跨仓库还需联测。",
          "For future work of any kind on this branch. Requires safe rollback and independent review of risk and tests. Cross-repository changes also require integration checks.",
        )}
      </p>
      {previous && previous.workflow_digest !== digest && (
        <p>
          {t(
            "仓库的交付流程已改变，旧授权不再生效。",
            "The delivery workflow changed. Previous permission no longer applies.",
          )}
        </p>
      )}
      {policy.paused && (
        <p>
          {t(
            "自动交付已全局暂停。可在协作设置中恢复。",
            "Automatic delivery is paused in collaboration settings.",
          )}
        </p>
      )}
      <div className={ui.switches}>
        <ToggleSwitch
          compact
          disabled={saving}
          label={t("自动推送并提 PR", "Push and open a PR")}
          checked={grant.auto_push}
          onChange={(value) =>
            change({ auto_push: value, auto_merge: value && grant.auto_merge })
          }
        />
        <ToggleSwitch
          compact
          disabled={saving}
          label={t(
            "独立验证后自动验收",
            "Accept after independent verification",
          )}
          checked={grant.auto_accept}
          onChange={(value) =>
            change({
              auto_accept: value,
              auto_merge: value && grant.auto_merge,
            })
          }
        />
        {canMerge && (
          <ToggleSwitch
            compact
            label={t("必要检查通过后自动合并", "Merge after required checks")}
            checked={grant.auto_merge}
            disabled={saving || !grant.auto_accept || !grant.auto_push}
            onChange={(value) => change({ auto_merge: value })}
          />
        )}
      </div>
      {canMerge && (
        <p>
          {t(
            "自动合并需开启前两项。系统会创建正式 PR，遵守分支保护和指定审阅要求。",
            "Enable both options above to open a non-draft PR and merge under branch protection and required review rules.",
          )}
        </p>
      )}
      {edit && enabled && (
        <label className={ui.confirm}>
          <input
            type="checkbox"
            checked={confirmed}
            disabled={saving}
            onChange={(ev) => setConfirmed(ev.currentTarget.checked)}
          />
          <span>
            {grant.auto_push
              ? t(
                  "我已核对推送和合并会触发的流程，确认没有未授权的发布或其他外部操作。",
                  "I checked the workflows triggered by pushes and merges. They cause no unauthorized releases or external actions.",
                )
              : t(
                  "我允许此类任务在独立验证后自动验收。",
                  "I authorize automatic acceptance after independent verification.",
                )}
          </span>
        </label>
      )}
      {edit && (
        <div className={ui.buttons}>
          <button
            type="button"
            className="cg-pill-btn primary"
            disabled={saving || (enabled && !confirmed)}
            onClick={() => void submit()}
          >
            {enabled
              ? t("保存授权", "Save permissions")
              : t("撤销授权", "Revoke permission")}
          </button>
          <button
            type="button"
            className="cg-pill-btn"
            disabled={saving}
            onClick={() => {
              setEdit(undefined);
              setError("");
              setConfirmed(false);
            }}
          >
            {t("取消", "Cancel")}
          </button>
        </div>
      )}
      {saved && (
        <p role="status">
          {active
            ? t("已授权", "Authorized") + " · " + grantSummary(active)
            : t("已撤销授权", "Permission revoked")}
        </p>
      )}
      {error && <p role="alert">{error}</p>}
    </div>
  );
}
