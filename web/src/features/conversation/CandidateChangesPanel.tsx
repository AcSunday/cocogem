import { useEffect, useMemo, useRef, useState } from "react";
import type { CandidateView } from "../../api/client";
import {
  mergeCandidateFiles,
  parsePatchLines,
  parseUnifiedDiff,
  splitFilePath,
  summarizeFileStats,
  type CandidateFileEntry,
  type FileChangeStatus,
} from "../../lib/candidateDiff";
import type { FileRef } from "../../lib/fileRefs";
import { isEnglish, t, useLanguage } from "../../lib/i18n";
import { errorText } from "../../lib/presentation";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import panels from "../../styles/panels.module.css";
import { Icon } from "../../components/ui/Icon";

const cx = scoped(base, controls, panels);

const stateLabelsZh: Record<string, string> = {
  verified: "已验证",
  unverified_mutation: "未验证变更",
  unchanged: "无改动",
};

const stateLabelsEn: Record<string, string> = {
  verified: "Verified",
  unverified_mutation: "Unverified changes",
  unchanged: "Unchanged",
};

const stateTones: Record<string, string> = {
  verified: "verified",
  unverified_mutation: "warn",
  unchanged: "muted",
};

const statusBadgeLetter: Record<FileChangeStatus, string> = {
  added: "A",
  modified: "M",
  deleted: "D",
  renamed: "R",
};

function statusLabel(status: FileChangeStatus): string {
  switch (status) {
    case "added":
      return t("新增", "Added");
    case "deleted":
      return t("删除", "Deleted");
    case "renamed":
      return t("重命名", "Renamed");
    default:
      return t("修改", "Modified");
  }
}

function rootName(root: string): string {
  const parts = root.split(/[\\/]/).filter(Boolean);
  return parts.at(-1) || root;
}

function candidateSnapshotKey(item: CandidateView): string {
  return [
    item.execution.id,
    item.verification.tree_digest || "",
    item.verification.state,
    (item.verification.changed_paths ?? []).join("|"),
  ].join("::");
}

type DiffCacheEntry = {
  key: string;
  loading: boolean;
  text: string;
  error: string;
};

export type CandidateChangesPanelProps = {
  items: CandidateView[];
  locked?: boolean;
  onApply: (item: CandidateView) => Promise<void>;
  onDiscard: (item: CandidateView) => Promise<void>;
  onDiff?: (item: CandidateView) => Promise<string>;
  onExportBranch?: (item: CandidateView) => Promise<string>;
  onOpenFile?: (ref: FileRef) => void;
};

function InlineFileDiff({
  file,
  loading,
  error,
  onRetry,
  onOpenFile,
}: {
  file: CandidateFileEntry;
  loading: boolean;
  error: string;
  onRetry?: () => void;
  onOpenFile?: (ref: FileRef) => void;
}) {
  const lines = useMemo(() => parsePatchLines(file.patch), [file.patch]);

  return (
    <div
      className={cx("changes-file-diff")}
      data-testid={`changes-file-diff-${file.path}`}
    >
      <div className={cx("changes-file-diff-bar")}>
        <span className={cx("changes-file-diff-path")} title={file.path}>
          {file.oldPath ? `${file.oldPath} → ${file.path}` : file.path}
        </span>
        {onOpenFile && (
          <div className={cx("changes-file-diff-links")}>
            {file.status !== "deleted" && (
              <button
                type="button"
                className={cx("ghost", "compact")}
                onClick={() => onOpenFile({ path: file.path, tab: "file" })}
              >
                {t("完整文件", "Full file")}
              </button>
            )}
            <button
              type="button"
              className={cx("ghost", "compact")}
              onClick={() => onOpenFile({ path: file.path, tab: "diff" })}
            >
              {t("弹窗 Diff", "Open diff")}
            </button>
          </div>
        )}
      </div>

      {loading && !file.patch ? (
        <p className={cx("changes-diff-note")} role="status">
          {t("正在加载变更内容…", "Loading diff…")}
        </p>
      ) : error && !file.patch ? (
        <div className={cx("changes-diff-error")}>
          <span>{error}</span>
          {onRetry && (
            <button
              type="button"
              className={cx("ghost", "compact")}
              onClick={onRetry}
            >
              {t("重试", "Retry")}
            </button>
          )}
        </div>
      ) : file.binary ? (
        <p className={cx("changes-diff-note")}>
          {t(
            "二进制文件变更，无法预览文本差异。",
            "Binary file changed; text diff unavailable.",
          )}
        </p>
      ) : lines.length > 0 ? (
        <div className={cx("changes-diff-code")} tabIndex={0}>
          {lines.map((entry, index) => {
            const lineNum =
              entry.kind === "del"
                ? entry.oldLine
                : entry.kind === "add" || entry.kind === "ctx"
                  ? entry.newLine
                  : undefined;
            return (
              <div
                key={index}
                className={cx(
                  "changes-diff-row",
                  `changes-diff-${entry.kind}`,
                )}
              >
                <span className={cx("changes-diff-gutter")}>
                  {entry.kind === "hunk" ? "···" : (lineNum ?? "")}
                </span>
                <code className={cx("changes-diff-text")}>
                  {entry.text || " "}
                </code>
              </div>
            );
          })}
        </div>
      ) : (
        <p className={cx("changes-diff-note")}>
          {t("（暂无该文件的文本差异预览）", "(No text diff preview available)")}
        </p>
      )}
    </div>
  );
}

/**
 * Antigravity-style sidebar panel for reviewing and settling unapplied
 * candidate changes. Lists every changed file with status, +/- line stats,
 * inline per-file diff inspection, full-file modal opening, and two-step
 * apply/discard confirmation without cluttering the conversation composer.
 */
export function CandidateChangesPanel({
  items,
  locked = false,
  onApply,
  onDiscard,
  onDiff,
  onExportBranch,
  onOpenFile,
}: CandidateChangesPanelProps) {
  useLanguage();
  const [confirm, setConfirm] = useState<{
    id: string;
    kind: "apply" | "discard";
  } | null>(null);
  const [working, setWorking] = useState("");
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [diffCache, setDiffCache] = useState<Record<string, DiffCacheEntry>>(
    {},
  );
  const [expandedFiles, setExpandedFiles] = useState<Record<string, boolean>>(
    {},
  );
  const [fullDiffOpen, setFullDiffOpen] = useState<Record<string, boolean>>({});
  const [branches, setBranches] = useState<Record<string, string>>({});
  const requestedKeys = useRef(new Map<string, string>());
  const onDiffRef = useRef(onDiff);
  onDiffRef.current = onDiff;

  const loadCandidateDiff = (item: CandidateView, force = false) => {
    const fetcher = onDiffRef.current;
    if (!fetcher || item.verification.state === "unchanged") return;
    const id = item.execution.id;
    const key = candidateSnapshotKey(item);
    if (!force && requestedKeys.current.get(id) === key) return;
    requestedKeys.current.set(id, key);
    setDiffCache((prev) => ({
      ...prev,
      [id]: {
        key,
        loading: true,
        text: prev[id]?.key === key ? prev[id].text : "",
        error: "",
      },
    }));
    void fetcher(item)
      .then((text) => {
        if (requestedKeys.current.get(id) !== key) return;
        setDiffCache((prev) => ({
          ...prev,
          [id]: { key, loading: false, text: text ?? "", error: "" },
        }));
      })
      .catch((failure: unknown) => {
        if (requestedKeys.current.get(id) !== key) return;
        setDiffCache((prev) => ({
          ...prev,
          [id]: {
            key,
            loading: false,
            text: prev[id]?.key === key ? prev[id].text : "",
            error: errorText(failure),
          },
        }));
      });
  };

  useEffect(() => {
    if (!onDiffRef.current) return;
    const activeIDs = new Set(items.map((item) => item.execution.id));
    for (const id of Array.from(requestedKeys.current.keys())) {
      if (!activeIDs.has(id)) {
        requestedKeys.current.delete(id);
      }
    }
    for (const item of items) {
      if (item.verification.state === "unchanged") continue;
      loadCandidateDiff(item, false);
    }
  }, [items]);

  if (!items.length) {
    return (
      <p className={cx("panel-empty")}>
        {t("当前没有待处理的候选变更。", "No pending candidate changes.")}
      </p>
    );
  }

  const stateLabels = isEnglish() ? stateLabelsEn : stateLabelsZh;

  const setItemError = (id: string, message: string) =>
    setErrors((current) => {
      if (!message) {
        const next = { ...current };
        delete next[id];
        return next;
      }
      return { ...current, [id]: message };
    });

  const decide = async (item: CandidateView, kind: "apply" | "discard") => {
    setWorking(item.execution.id);
    setItemError(item.execution.id, "");
    try {
      if (kind === "apply") await onApply(item);
      else await onDiscard(item);
      setConfirm(null);
    } catch (failure) {
      setItemError(item.execution.id, errorText(failure));
    } finally {
      setWorking("");
    }
  };

  const exportBranch = async (item: CandidateView) => {
    if (!onExportBranch) return;
    const id = item.execution.id;
    setWorking(id);
    setItemError(id, "");
    try {
      const branch = await onExportBranch(item);
      setBranches((prev) => ({ ...prev, [id]: branch }));
    } catch (failure) {
      setItemError(id, errorText(failure));
    } finally {
      setWorking("");
    }
  };

  const toggleFileDiff = (item: CandidateView, filePath: string) => {
    const fileKey = `${item.execution.id}:${filePath}`;
    const opening = !expandedFiles[fileKey];
    setExpandedFiles((prev) => ({ ...prev, [fileKey]: opening }));
    if (opening && onDiff && !diffCache[item.execution.id]?.text) {
      loadCandidateDiff(item, true);
    }
  };

  const toggleFullDiff = (item: CandidateView) => {
    const id = item.execution.id;
    const opening = !fullDiffOpen[id];
    setFullDiffOpen((prev) => ({ ...prev, [id]: opening }));
    if (opening && onDiff && !diffCache[id]?.text) {
      loadCandidateDiff(item, true);
    }
  };

  return (
    <section
      className={cx("changes-panel")}
      aria-label={t("候选变更", "Candidate changes")}
      data-testid="candidate-changes-panel"
    >
      {locked && (
        <p className={cx("changes-lock-banner")} role="status">
          {t(
            "本轮协作结束后可应用或丢弃；项目目录尚未改动",
            "Apply or discard after the current run finishes; your project directory is untouched",
          )}
        </p>
      )}
      {items.map((item) => {
        const { execution, verification } = item;
        const id = execution.id;
        const pending = confirm?.id === id ? confirm.kind : "";
        const busy = working === id;
        const itemError = errors[id] ?? "";
        const exportedBranch = branches[id] ?? "";
        const nothingToApply = verification.state === "unchanged";
        const canExportBranch =
          !!onExportBranch &&
          execution.kind === "git_worktree" &&
          !nothingToApply;
        const cached = diffCache[id];
        const parsedFiles = parseUnifiedDiff(cached?.text ?? "");
        const files = mergeCandidateFiles(verification.changed_paths, parsedFiles);
        const totals = summarizeFileStats(files);
        const showingFullDiff = !!fullDiffOpen[id];

        return (
          <section
            key={id}
            className={cx("changes-group")}
            aria-label={t("变更集", "Change set")}
          >
            <header className={cx("changes-group-head")}>
              <div className={cx("changes-group-title-row")}>
                <span
                  className={cx("changes-project")}
                  title={execution.canonical_root}
                >
                  <Icon name="folder" size={14} />
                  <strong>
                    {rootName(execution.canonical_root) || t("项目", "Project")}
                  </strong>
                </span>
                <span
                  className={cx("changes-state")}
                  data-tone={stateTones[verification.state] ?? "muted"}
                >
                  {stateLabels[verification.state] ?? verification.state}
                </span>
                {totals.hasStats && (
                  <span
                    className={cx("changes-stats")}
                    aria-label={t(
                      `新增 ${totals.additions} 行，删除 ${totals.deletions} 行`,
                      `${totals.additions} additions, ${totals.deletions} deletions`,
                    )}
                  >
                    <span className={cx("stat-add")}>+{totals.additions}</span>
                    <span className={cx("stat-del")}>-{totals.deletions}</span>
                  </span>
                )}
              </div>
              <div className={cx("changes-group-meta-row")}>
                <span className={cx("changes-count-text")}>
                  {files.length > 0
                    ? t(
                        `${files.length} 个变更文件 · 未应用前不改项目目录`,
                        `${files.length} changed file${files.length === 1 ? "" : "s"} · Project untouched until applied`,
                      )
                    : t("没有文件差异", "No file changes")}
                </span>
                {onDiff && !nothingToApply && (
                  <button
                    type="button"
                    className={cx("ghost", "compact", "changes-all-diff-btn")}
                    disabled={busy}
                    onClick={() => toggleFullDiff(item)}
                  >
                    {showingFullDiff
                      ? t("收起全部 Diff", "Hide full diff")
                      : t("全部 Diff", "Full diff")}
                  </button>
                )}
              </div>
            </header>

            {verification.reason && (
              <p className={cx("changes-reason")}>{verification.reason}</p>
            )}

            {(verification.hygiene_hints ?? []).length > 0 && (
              <p className={cx("changes-hygiene")} role="status">
                {verification.hygiene_hints?.join(t("；", "; "))}
              </p>
            )}

            {itemError && (
              <p className={cx("error", "changes-error")} role="alert">
                {itemError}
              </p>
            )}

            {exportedBranch && (
              <p className={cx("changes-branch-notice")} role="status">
                {t("已导出为本地 Git 分支：", "Exported to local Git branch: ")}
                <code>{exportedBranch}</code>
                {t("（可使用 ", " (merge with ")}
                <code>git merge {exportedBranch}</code>
                {t(" 合并）", ")")}
              </p>
            )}

            {files.length > 0 && (
              <div
                className={cx("changes-file-list")}
                role="list"
                aria-label={t("变更文件列表", "Changed files")}
              >
                {files.map((file) => {
                  const fileKey = `${id}:${file.path}`;
                  const isOpen = !!expandedFiles[fileKey];
                  const { fileName, dirPath } = splitFilePath(file.path);
                  return (
                    <div
                      key={file.path}
                      role="listitem"
                      className={cx(
                        "changes-file-entry",
                        isOpen && "expanded",
                      )}
                      data-path={file.path}
                    >
                      <div className={cx("changes-file-row")}>
                        <button
                          type="button"
                          className={cx("changes-file-toggle")}
                          aria-expanded={isOpen}
                          title={
                            file.oldPath
                              ? `${file.oldPath} → ${file.path}`
                              : file.path
                          }
                          onClick={() => toggleFileDiff(item, file.path)}
                        >
                          <span
                            className={cx(
                              "changes-file-chevron",
                              isOpen && "open",
                            )}
                          >
                            <Icon name="chevron" size={13} />
                          </span>
                          <span
                            className={cx("changes-status-badge")}
                            data-status={file.status}
                            title={statusLabel(file.status)}
                            aria-label={statusLabel(file.status)}
                          >
                            {statusBadgeLetter[file.status]}
                          </span>
                          <span className={cx("changes-file-identity")}>
                            <span className={cx("changes-file-name")}>
                              {fileName}
                            </span>
                            {dirPath && (
                              <span className={cx("changes-file-dir")}>
                                {dirPath}
                              </span>
                            )}
                          </span>
                          {file.binary ? (
                            <span className={cx("changes-binary-tag")}>
                              BIN
                            </span>
                          ) : (
                            (file.additions !== null ||
                              file.deletions !== null) && (
                              <span className={cx("changes-file-stats")}>
                                {file.additions !== null &&
                                  file.additions > 0 && (
                                    <span className={cx("stat-add")}>
                                      +{file.additions}
                                    </span>
                                  )}
                                {file.deletions !== null &&
                                  file.deletions > 0 && (
                                    <span className={cx("stat-del")}>
                                      -{file.deletions}
                                    </span>
                                  )}
                              </span>
                            )
                          )}
                        </button>
                        {onOpenFile && (
                          <div className={cx("changes-file-quick-actions")}>
                            {file.status !== "deleted" && (
                              <button
                                type="button"
                                className={cx("changes-icon-btn")}
                                aria-label={t(
                                  `查看完整文件 ${file.path}`,
                                  `View full file ${file.path}`,
                                )}
                                title={t("查看完整文件", "View full file")}
                                onClick={() =>
                                  onOpenFile({ path: file.path, tab: "file" })
                                }
                              >
                                <Icon name="file" size={13} />
                              </button>
                            )}
                            <button
                              type="button"
                              className={cx("changes-icon-btn")}
                              aria-label={t(
                                `弹窗查看 Diff ${file.path}`,
                                `Open diff ${file.path}`,
                              )}
                              title={t("弹窗查看 Diff", "Open diff in modal")}
                              onClick={() =>
                                onOpenFile({ path: file.path, tab: "diff" })
                              }
                            >
                              <Icon name="open" size={13} />
                            </button>
                          </div>
                        )}
                      </div>
                      {isOpen && (
                        <InlineFileDiff
                          file={file}
                          loading={!!cached?.loading}
                          error={cached?.error ?? ""}
                          onRetry={
                            onDiff
                              ? () => loadCandidateDiff(item, true)
                              : undefined
                          }
                          onOpenFile={onOpenFile}
                        />
                      )}
                    </div>
                  );
                })}
              </div>
            )}

            {showingFullDiff && (
              <div className={cx("changes-full-diff")}>
                {cached?.loading ? (
                  <p className={cx("changes-diff-note")} role="status">
                    {t("正在加载变更内容…", "Loading diff…")}
                  </p>
                ) : cached?.error ? (
                  <div className={cx("changes-diff-error")}>
                    <span>{cached.error}</span>
                    <button
                      type="button"
                      className={cx("ghost", "compact")}
                      onClick={() => loadCandidateDiff(item, true)}
                    >
                      {t("重试", "Retry")}
                    </button>
                  </div>
                ) : cached?.text ? (
                  <pre className={cx("changes-full-diff-pre")} tabIndex={0}>
                    {cached.text.split("\n").map((line, index) => {
                      const tone =
                        line.startsWith("diff --git") ||
                        line.startsWith("index ") ||
                        line.startsWith("--- ") ||
                        line.startsWith("+++ ")
                          ? "changes-diff-meta"
                          : line.startsWith("@@")
                            ? "changes-diff-hunk"
                            : line.startsWith("+")
                              ? "changes-diff-add"
                              : line.startsWith("-")
                                ? "changes-diff-del"
                                : "";
                      return (
                        <span
                          key={index}
                          className={cx("changes-full-diff-line", tone)}
                        >
                          {line || " "}
                        </span>
                      );
                    })}
                  </pre>
                ) : (
                  <p className={cx("changes-diff-note")}>
                    {t("（当前无文本差异）", "(No text diff available)")}
                  </p>
                )}
              </div>
            )}

            <footer className={cx("changes-footer")}>
              {pending ? (
                <div className={cx("changes-confirm")}>
                  <p className={cx("changes-confirm-text")}>
                    {pending === "apply"
                      ? t(
                          "将把这些文件写入项目目录；若原目录已被外部修改会拒绝覆盖。",
                          "Writes these files to the project directory; refuses to overwrite if the target files were modified externally.",
                        )
                      : t(
                          "将清理该候选目录；项目目录保持不变。",
                          "Removes this candidate directory; your project directory remains unchanged.",
                        )}
                  </p>
                  <div className={cx("changes-confirm-buttons")}>
                    <button
                      type="button"
                      className={
                        pending === "discard"
                          ? `${cx("danger", "small")} cg-pill-btn danger`
                          : `${cx("changes-apply-btn", "small")} cg-pill-btn primary`
                      }
                      disabled={busy}
                      onClick={() => void decide(item, pending)}
                    >
                      {busy
                        ? t("正在处理…", "Working…")
                        : pending === "apply"
                          ? t("确认应用", "Confirm apply")
                          : t("确认丢弃", "Confirm discard")}
                    </button>
                    <button
                      type="button"
                      className={cx("ghost", "small")}
                      disabled={busy}
                      onClick={() => setConfirm(null)}
                    >
                      {t("取消", "Cancel")}
                    </button>
                  </div>
                </div>
              ) : (
                <div className={cx("changes-actions")}>
                  <button
                    type="button"
                    className={`${cx("changes-apply-btn", "small")} cg-pill-btn primary`}
                    disabled={locked || busy || nothingToApply}
                    title={
                      locked
                        ? t(
                            "本轮协作结束后才能应用到项目目录",
                            "Wait for the current run to finish before applying to the project directory",
                          )
                        : nothingToApply
                          ? t(
                              "该候选没有文件差异，无需应用",
                              "No file differences to apply",
                            )
                          : undefined
                    }
                    onClick={() => {
                      setItemError(id, "");
                      setConfirm({ id, kind: "apply" });
                    }}
                  >
                    <Icon name="check" size={14} />
                    {t("应用到项目目录", "Apply to project")}
                  </button>
                  <div className={cx("changes-secondary-actions")}>
                    {canExportBranch && (
                      <button
                        type="button"
                        className="cg-pill-btn"
                        disabled={locked || busy}
                        title={t(
                          "导出为本地 Git 分支，便于手动合并或解决冲突",
                          "Export as a local Git branch for manual merge or conflict resolution",
                        )}
                        onClick={() => void exportBranch(item)}
                      >
                        <Icon name="branch" size={13} />
                        {t("导出本地分支", "Export local branch")}
                      </button>
                    )}
                    <button
                      type="button"
                      className={`${cx("small", "changes-discard-btn")} cg-pill-btn danger`}
                      disabled={locked || busy}
                      title={
                        locked
                          ? t(
                              "本轮协作结束后才能丢弃候选变更",
                              "Wait for the current run to finish before discarding candidate changes",
                            )
                          : undefined
                      }
                      onClick={() => {
                        setItemError(id, "");
                        setConfirm({ id, kind: "discard" });
                      }}
                    >
                      {t("丢弃变更", "Discard changes")}
                    </button>
                  </div>
                </div>
              )}
            </footer>
          </section>
        );
      })}
    </section>
  );
}
