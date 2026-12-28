import type { TaskPRState } from "../api/client";
import { t } from "./i18n";

export type PRBadgeTone =
  "running" | "done" | "review" | "waiting" | "failed" | "canceled";

export type TaskPRBadge = {
  label: string;
  tone: PRBadgeTone;
  href?: string;
  title: string;
};

export function hasUnpushedPRCommit(pr?: TaskPRState | null): boolean {
  if (!pr?.head_commit_sha) return false;
  return pr.head_commit_sha !== (pr.pushed_commit_sha ?? "");
}

export function prProviderLabel(provider?: string): string {
  switch (provider) {
    case "github":
      return "GitHub";
    case "gitlab":
      return "GitLab";
    case "git_only":
      return t("通用 Git", "Generic Git");
    case "custom":
      return t("自定义 Hook", "Custom hook");
    default:
      return t("自动识别", "Auto-detect");
  }
}

export function mergeStrategyLabel(strategy?: string): string {
  switch (strategy) {
    case "merge":
      return t("Merge 提交", "Merge commit");
    case "rebase":
      return t("Rebase 合并", "Rebase");
    default:
      return t("Squash 合并", "Squash");
  }
}

export function onAcceptActionLabel(action?: string): string {
  return action === "merge_pr"
    ? t("验收并合并 PR", "Accept & merge PR")
    : t("仅标记完成", "Mark complete only");
}

export function externalPRLink(raw?: string | null) {
  if (!raw) return undefined;
  try {
    const url = new URL(raw);
    if (
      (url.protocol === "https:" || url.protocol === "http:") &&
      !url.username &&
      !url.password
    )
      return raw;
  } catch {
    // Older tasks may have only a branch or a malformed URL.
  }
  return undefined;
}

export function taskPRBadge(pr?: TaskPRState | null): TaskPRBadge | null {
  if (!pr?.status) return null;
  const num = pr.pr_number ? ` #${pr.pr_number}` : "";
  switch (pr.status) {
    case "draft_ready":
      return {
        label: t("未推送 PR", "PR draft ready"),
        tone: "waiting",
        title: t(
          `本地分支 ${pr.branch_name || ""} 已就绪，待推送创建 PR`,
          `Local branch ${pr.branch_name || ""} is ready to push`,
        ),
      };
    case "push_failed":
      return {
        label: t("PR 推送失败", "PR push failed"),
        tone: "failed",
        href: externalPRLink(pr.pr_url || pr.create_url),
        title:
          pr.last_error ||
          t(
            "推送或创建 PR 失败，可在详情页重试",
            "Push or PR creation failed; retry in task detail",
          ),
      };
    case "pushed":
      return {
        label: t("已推送分支", "Branch pushed"),
        tone: "running",
        href: externalPRLink(pr.create_url || pr.pr_url),
        title: pr.create_url
          ? t(
              "分支已推送，点击前往远端创建 PR/MR",
              "Branch pushed; click to create PR/MR",
            )
          : t("分支已推送至远端", "Branch pushed to remote"),
      };
    case "draft":
      return {
        label: `Draft PR${num}`,
        tone: "review",
        href: externalPRLink(pr.pr_url),
        title: pr.pr_url || `Draft PR${num}`,
      };
    case "open":
      return {
        label: `PR${num || " Open"}`,
        tone: "running",
        href: externalPRLink(pr.pr_url),
        title: pr.pr_url || `PR${num}`,
      };
    case "merged":
      return {
        label: t(`已合并 PR${num}`, `Merged PR${num}`),
        tone: "done",
        href: externalPRLink(pr.pr_url),
        title: pr.pr_url || t("PR 已合并", "PR merged"),
      };
    case "closed":
      return {
        label: t(`已关闭 PR${num}`, `Closed PR${num}`),
        tone: "canceled",
        href: externalPRLink(pr.pr_url),
        title: pr.pr_url || t("PR 已关闭", "PR closed"),
      };
    default:
      return null;
  }
}
