import type { OpenTaskArtifact } from "../../lib/tasks";
import { useEffect, useRef, useState } from "react";
import {
  getArtifactVersion,
  type ProjectTaskView,
  type TaskResult,
} from "../../api/client";
import { Icon } from "../../components/ui/Icon";
import { t } from "../../lib/i18n";
import { taskPRBadge, externalPRLink } from "../../lib/pr";
import styles from "../../styles/task-results.module.css";

function resultLabel(result: TaskResult) {
  const previous =
    result.status === "previous" ? t("旧版 · ", "Previous · ") : "";
  if (result.kind === "local_git")
    return {
      name: result.title || t("代码改动", "Code change"),
      suffix: t("仅本地 · 未提 PR", "Local only · No PR"),
    };
  if (result.kind === "pr") {
    const number = result.pr_number;
    const name = result.title || "PR";
    if (number) {
      const state =
        result.status === "merged"
          ? t("已合并 · ", "Merged · ")
          : result.status === "draft"
            ? t("草稿 · ", "Draft · ")
            : result.status === "closed"
              ? t("已关闭 · ", "Closed · ")
              : result.status === "push_failed"
                ? t("更新失败 · ", "Update failed · ")
                : "";
      return { name: `${previous}${state}${name}`, suffix: `#${number}` };
    }
    const state: Record<string, string> = {
      draft_ready: t("待提交", "Ready to push"),
      push_failed: t("推送失败", "Push failed"),
      create_failed: t("已推送，建 PR 失败", "Pushed, PR creation failed"),
      pushed: t("分支已推送", "Branch pushed"),
    };
    return {
      name:
        previous +
        (state[result.status] || t("暂无 PR 编号", "PR number unavailable")),
      suffix: "",
    };
  }
  const kind =
    result.kind === "research_report"
      ? t("报告", "Report")
      : result.title || t("成果", "Deliverable");
  const draft = result.status === "draft" ? t("初稿", " draft") : "";
  return { name: `${previous}${kind}${draft}`, suffix: `v${result.version}` };
}

export function TaskResults({
  item,
  onOpenTask,
  onOpenArtifact,
  limit = 2,
  showIssues = true,
}: {
  item: ProjectTaskView;
  onOpenTask: (id: string, anchor?: "issues") => void;
  onOpenArtifact?: OpenTaskArtifact;
  limit?: number;
  showIssues?: boolean;
}) {
  const [expanded, setExpanded] = useState(false);
  const [opening, setOpening] = useState("");
  const [error, setError] = useState("");
  const pending = useRef(0);
  useEffect(
    () => () => {
      pending.current++;
    },
    [item.task.id, item.task.current_revision, item.task.evaluation_generation],
  );
  const progress = item.progress;
  const results = progress?.results ?? [];
  const legacy = !progress ? taskPRBadge(item.task.pr) : undefined;
  const issues = showIssues ? (progress?.open_issues ?? 0) : 0;
  if (!results.length && !issues && !legacy) return null;
  async function open(result: TaskResult, key: string) {
    if (!onOpenArtifact || !result.artifact_id || !result.version) {
      onOpenTask(result.task_id);
      return;
    }
    const ticket = ++pending.current;
    setOpening(key);
    setError("");
    try {
      const artifact = await getArtifactVersion(
        result.artifact_id,
        result.version,
      );
      if (ticket !== pending.current) return;
      if (
        artifact.id !== result.artifact_id ||
        artifact.version !== result.version
      ) {
        setError(
          t(
            "版本已变化，请重新打开。",
            "Version changed. Open the result again.",
          ),
        );
        return;
      }
      const state = result.status;
      onOpenArtifact(
        artifact,
        state === "draft" || state === "previous" || state === "delivered"
          ? state
          : undefined,
        item.task.workspace_id,
      );
    } catch {
      if (ticket !== pending.current) return;
      setError(
        t("暂时无法打开，请重试。", "Could not open the result. Try again."),
      );
    } finally {
      setOpening("");
    }
  }
  return (
    <div className={styles.results}>
      {issues > 0 && (
        <button
          type="button"
          className={styles.issue}
          onClick={() =>
            onOpenTask(progress?.issue_task_id || item.task.id, "issues")
          }
        >
          <Icon name="chat" size={13} />
          {t(
            `${issues} 个问题`,
            `${issues} ${issues === 1 ? "issue" : "issues"}`,
          )}
        </button>
      )}
      {legacy &&
        (legacy.href ? (
          <a
            href={legacy.href}
            title={legacy.title}
            target="_blank"
            rel="noopener noreferrer"
          >
            <Icon name="branch" size={13} />
            {legacy.label} ↗
          </a>
        ) : (
          <span>{legacy.label}</span>
        ))}
      {results.slice(0, expanded ? results.length : limit).map((result) => {
        const key = [
          result.task_id,
          result.kind,
          result.artifact_id,
          result.version,
        ].join("/");
        const { name, suffix } = resultLabel(result);
        const label = [name, suffix].filter(Boolean).join(" ");
        const content = (
          <>
            <Icon
              name={
                result.kind === "pr" || result.kind === "local_git"
                  ? "branch"
                  : "report"
              }
              size={13}
            />
            <span>{name}</span>
            {suffix && <b>{suffix}</b>}
          </>
        );
        return result.kind === "pr" && externalPRLink(result.url) ? (
          <a
            href={externalPRLink(result.url)}
            title={result.title}
            aria-label={label}
            key={key}
            target="_blank"
            rel="noopener noreferrer"
          >
            {content}
            <Icon name="external" size={11} />
          </a>
        ) : (
          <button
            key={key}
            type="button"
            title={result.title}
            aria-label={label}
            aria-busy={opening === key}
            disabled={!!opening}
            onClick={() => void open(result, key)}
          >
            {content}
          </button>
        );
      })}
      {results.length > limit && (
        <button
          type="button"
          aria-expanded={expanded}
          onClick={() => setExpanded(!expanded)}
        >
          {expanded
            ? t("收起", "Show less")
            : t(
                `另 ${results.length - limit} 项`,
                `${results.length - limit} more`,
              )}
        </button>
      )}
      {error && <span role="alert">{error}</span>}
    </div>
  );
}
