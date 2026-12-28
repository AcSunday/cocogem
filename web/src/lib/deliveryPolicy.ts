import type { Settings } from "../api/client";
import { t } from "./i18n";

export type DeliveryPolicy = NonNullable<Settings["delivery_automation"]>;
export type RepositoryGrant = NonNullable<
  DeliveryPolicy["repositories"]
>[number];

export function repositoryLabel(remote: string) {
  if (remote.startsWith("git@"))
    return remote
      .slice(4)
      .replace(":", "/")
      .replace(/\.git$/, "");
  try {
    const url = new URL(remote);
    if (!["https:", "http:", "ssh:"].includes(url.protocol)) return "";
    if (
      url.password ||
      (url.username && !(url.protocol === "ssh:" && url.username === "git"))
    )
      return "";
    return url.host + url.pathname.replace(/\/$/, "").replace(/\.git$/, "");
  } catch {
    return "";
  }
}

export function categoryLabel(category: string) {
  switch (category) {
    case "documentation":
      return t("文档纠错", "Documentation corrections");
    case "presentation":
      return t("局部排版修复", "Local layout fixes");
    case "regression_test":
      return t("新增回归测试", "Additional regression tests");
    case "local_fix":
      return t("局部显示逻辑修复", "Local display logic fixes");
    case "internal_report":
      return t("内部研究报告", "Internal research reports");
    default:
      return "";
  }
}

export function grantSummary(g: RepositoryGrant) {
  return [
    g.auto_push && t("提 PR", "Open PR"),
    g.auto_accept && t("验收", "Accept"),
    g.auto_merge && t("合并", "Merge"),
  ]
    .filter(Boolean)
    .join(" · ");
}

// Updating one permission cannot expand the actions or renew the workflow
// fingerprint on a different category, even on the same repository.
export function replaceGrant(
  policy: DeliveryPolicy,
  grant: RepositoryGrant,
): DeliveryPolicy {
  const repositories = (policy.repositories ?? []).flatMap((g) => {
    if (g.repo_url !== grant.repo_url || g.base_branch !== grant.base_branch)
      return [g];
    const left = (g.categories ?? []).filter(
      (c) => !grant.categories?.includes(c),
    );
    return left.length ? [{ ...g, categories: left }] : [];
  });
  if (grant.auto_accept || grant.auto_push) repositories.push(grant);
  return { ...policy, repositories };
}

export function deliveryReason(reason?: string) {
  switch (reason) {
    case "ci_pending":
      return t("等待必要检查通过", "Waiting for required checks");
    case "review_required":
      return t("等待代码平台指定的审阅者", "Waiting for the required reviewer");
    case "ci_failed":
      return t(
        "必要检查未通过，已保留改动",
        "Required checks failed. Changes are preserved.",
      );
    case "policy_unavailable":
      return t(
        "无法核实分支保护或必要检查",
        "Branch protection or required checks could not be verified",
      );
    case "check_timeout":
      return t(
        "等待超时，请查看 PR 上的检查",
        "Checks timed out. See the PR for details.",
      );
    case "publish_uncertain":
      return t(
        "推送结果不明，请先核对远端分支",
        "Push unconfirmed. Check the remote branch first.",
      );
    case "push_failed":
      return t(
        "未能确认创建 PR，已保留本地分支",
        "PR creation unconfirmed. The local branch is safe.",
      );
    case "publish_required":
      return t(
        "尚未发布当前版本的 PR",
        "The current version has no published PR",
      );
    case "remote":
      return t(
        "远端版本或合并条件需要核对",
        "Check the remote version and merge requirements",
      );
    case "reserved":
      return t(
        "按任务约定保留人工验收",
        "Manual review requested for this task",
      );
    case "criteria":
      return t(
        "需逐项确认验收条件",
        "Check the task’s specific acceptance criteria",
      );
    case "scope":
      return t("超出自动交付范围", "Outside the automatic delivery scope");
    case "review_unavailable":
      return t(
        "暂时无法安排独立复核",
        "An independent review could not be scheduled",
      );
    case "evidence":
      return t(
        "独立验证的证据还不完整",
        "Independent verification is incomplete",
      );
    case "changed":
      return t(
        "交付版本有变化，需重新核对",
        "The result changed and needs a fresh check",
      );
    default:
      return "";
  }
}
