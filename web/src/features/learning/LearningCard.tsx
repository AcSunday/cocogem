import type { CSSProperties } from "react";
import {
  restoreLearningEntry,
  revokeLearningEntry,
  updateLearningEntry,
  type LearningEntry,
} from "../../api/learning";
import { Icon } from "../../components/ui/Icon";
import { Select } from "../../components/ui/Select";
import { t } from "../../lib/i18n";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import styles from "../../styles/learning.module.css";

const cx = scoped(base, controls, styles);

function formatShortDate(raw?: string): string {
  if (!raw) return "";
  const date = new Date(raw);
  if (Number.isNaN(date.getTime())) return "";
  const mm = String(date.getMonth() + 1).padStart(2, "0");
  const dd = String(date.getDate()).padStart(2, "0");
  return `${mm}/${dd}`;
}

function EntryStats({ entry }: { entry: LearningEntry }) {
  if (
    !entry.stats_known ||
    entry.presented_count == null ||
    entry.applied_count == null
  ) {
    return (
      <span>{t("历史记录暂无引用统计", "No citation history recorded")}</span>
    );
  }

  const corrections = entry.recurrence_count ?? 0;
  return (
    <div className={styles.entryStats}>
      <span>
        {t("已带上 ", "Shown ")}
        {entry.presented_count}
      </span>
      <span>
        {t("已采用 ", "Applied ")}
        {entry.applied_count}
      </span>
      <span className={corrections ? styles.warningLine : styles.noCorrections}>
        {corrections
          ? t("纠正 " + corrections + " 次", "Corrections " + corrections)
          : t("未再被纠正", "No corrections")}
      </span>
    </div>
  );
}

type LearningCardProps = {
  entry: LearningEntry;
  index: number;
  subtitle: string;
  isRecent: boolean;
  isBusy: boolean;
  replaced?: LearningEntry;
  workspaceID: string;
  onOpenSource?: () => void;
  onEdit: () => void;
  runAction: (
    action: () => Promise<unknown>,
    message?: string,
  ) => Promise<void>;
};

export function LearningCard({
  entry,
  index,
  subtitle,
  isRecent,
  isBusy,
  replaced,
  workspaceID,
  onOpenSource,
  onEdit,
  runAction,
}: LearningCardProps) {
  const isHabit = entry.type === "habit";
  const currentScope = entry.scope === "project" ? "project" : "global";
  const dateLabel = formatShortDate(entry.created_at);
  const disabled = entry.status === "dormant";
  return (
    <article
      data-disabled={disabled}
      className={cx("row") + " cg-stagger"}
      style={{ "--i": Math.min(index, 10) } as CSSProperties}
    >
      <div className={cx("rowMain")}>
        <div className={cx("rowTitleLine")}>
          <span className={cx("tag", isHabit ? "tagActive" : "tagFact")}>
            {isHabit ? t("习惯", "Habit") : t("事实", "Fact")} · {subtitle}
          </span>
          {entry.pinned && (
            <span className={cx("tag")}>{t("已置顶", "Pinned")}</span>
          )}
          {entry.status === "active" || disabled ? (
            <button
              type="button"
              className={cx("statusToggle")}
              aria-pressed={!disabled}
              aria-label={t(
                "启用记忆 " + entry.title,
                "Enable memory " + entry.title,
              )}
              disabled={isBusy}
              onClick={() =>
                void runAction(() =>
                  disabled
                    ? restoreLearningEntry(entry.id)
                    : revokeLearningEntry(entry.id, "disabled"),
                )
              }
            >
              {disabled ? t("已撤销", "Revoked") : t("已启用", "Active")}
            </button>
          ) : (
            <span className={cx("tag")}>
              {entry.status === "observing"
                ? t("观察中", "Observing")
                : entry.status === "needs_review"
                  ? t("待复查", "Needs review")
                  : t("按需检索", "On demand")}
            </span>
          )}
        </div>
        <span className={cx("rowTitle")}>
          {replaced ? t("已替换旧习惯：", "Replaced habit: ") : ""}
          {entry.title}
        </span>
        {entry.body && entry.body !== entry.title && (
          <p className={cx("rowBody")}>{entry.body}</p>
        )}
        {entry.status === "needs_review" && (
          <span className={cx("warningLine")}>
            {t(
              "可能没用：之后又被纠正 " + (entry.recurrence_count ?? 2) + " 次",
              "Needs review after repeated corrections",
            )}
          </span>
        )}
      </div>
      <div className={cx("rowMeta") + " tabular"}>
        <EntryStats entry={entry} />
        {entry.source_thread_id && onOpenSource && (
          <button
            type="button"
            className={cx("linkButton")}
            onClick={onOpenSource}
          >
            {dateLabel
              ? t(
                  "来自 " + dateLabel + " 的对话",
                  "From " + dateLabel + " conversation",
                )
              : t("查看来源对话", "View source conversation")}
          </button>
        )}
        {replaced && (
          <button
            className="cg-pill-btn"
            disabled={isBusy}
            onClick={() =>
              void runAction(
                () => restoreLearningEntry(replaced.id),
                t("已恢复旧版习惯。", "Restored previous habit."),
              )
            }
          >
            {t("恢复旧版", "Restore previous")}
          </button>
        )}
        <details className={cx("entryMenu")}>
          <summary aria-label={t("管理", "Manage ") + entry.title}>
            <Icon name="more" size={16} />
          </summary>
          <div className={cx("rowActions")}>
            {isHabit && (
              <>
                {entry.scope !== "skill" && workspaceID && (
                  <Select
                    containerClassName={cx("scopeSelectWrap")}
                    className={cx("scopeSelect")}
                    aria-label={t(
                      `${entry.title} 生效范围`,
                      `Scope for ${entry.title}`,
                    )}
                    value={currentScope}
                    disabled={isBusy}
                    onChange={(selected) => {
                      const nextScope = selected as "global" | "project";
                      void runAction(() =>
                        updateLearningEntry(entry.id, {
                          scope: nextScope,
                          workspace_id:
                            nextScope === "project" ? workspaceID : "",
                        }),
                      );
                    }}
                  >
                    <option value="global">
                      {t("所有项目", "All projects")}
                    </option>
                    <option value="project">
                      {t("仅本项目", "This project")}
                    </option>
                  </Select>
                )}
                {entry.status === "pull_only" && (
                  <button
                    type="button"
                    className={cx("ghost small")}
                    disabled={isBusy}
                    onClick={() =>
                      void runAction(() =>
                        updateLearningEntry(entry.id, {
                          reactivate: true,
                        }),
                      )
                    }
                  >
                    {t("重新启用", "Re-enable")}
                  </button>
                )}
                <button
                  type="button"
                  className={cx("ghost small")}
                  disabled={isBusy}
                  onClick={() =>
                    void runAction(() =>
                      updateLearningEntry(entry.id, {
                        pinned: !entry.pinned,
                      }),
                    )
                  }
                >
                  {entry.pinned ? t("取消置顶", "Unpin") : t("置顶", "Pin")}
                </button>
              </>
            )}
            <button
              type="button"
              className={cx("ghost small")}
              disabled={isBusy}
              onClick={onEdit}
            >
              {t("编辑", "Edit")}
            </button>
            <button
              type="button"
              className={cx("ghost small")}
              disabled={isBusy}
              onClick={() =>
                void runAction(
                  () => revokeLearningEntry(entry.id, "not_needed"),
                  t(
                    "已撤销，以后不会再重复学这条。",
                    "Revoked. This entry will not be learned again.",
                  ),
                )
              }
            >
              {isRecent ? t("撤销", "Undo") : t("删除", "Delete")}
            </button>
          </div>
        </details>
      </div>
    </article>
  );
}
