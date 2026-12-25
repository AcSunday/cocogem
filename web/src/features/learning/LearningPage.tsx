import {
  useCallback,
  useEffect,
  useMemo,
  useState,
  type CSSProperties,
} from "react";
import type { System } from "../../api/client";
import {
  createLearningEntry,
  getLearningOverview,
  rebuildLearningIndex,
  restoreLearningEntry,
  revokeLearningEntry,
  updateLearningEntry,
  type LearningEntry,
  type LearningOverview,
} from "../../api/learning";
import { t, useLanguage } from "../../lib/i18n";
import { errorText, skillLabel } from "../../lib/presentation";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import styles from "../../styles/learning.module.css";
import views from "../../styles/prism-views.module.css";
import { Icon } from "../../components/ui/Icon";
import { Select } from "../../components/ui/Select";
import { AnimatedNumber, SlidingTabs } from "../shell/MotionPrimitives";
import { HabitFormModal, type HabitFormValue } from "./HabitFormModal";

const cx = scoped(base, controls, styles);

function formatShortDate(raw?: string): string {
  if (!raw) return "";
  const date = new Date(raw);
  if (Number.isNaN(date.getTime())) return "";
  const mm = String(date.getMonth() + 1).padStart(2, "0");
  const dd = String(date.getDate()).padStart(2, "0");
  return `${mm}/${dd}`;
}

function scopeText(entry: LearningEntry): string {
  if (entry.scope === "project") return t("仅本项目", "This project");
  return t("所有项目", "All projects");
}

function habitSubtitle(entry: LearningEntry): string {
  if (entry.scope === "skill" && entry.skill_id) {
    return `${skillLabel(entry.skill_id)} · ${t("所有项目", "All projects")}`;
  }
  return scopeText(entry);
}

function honestStatsText(entry: LearningEntry): string {
  if (
    !entry.stats_known ||
    entry.presented_count == null ||
    entry.applied_count == null
  ) {
    return t("历史记录暂无引用统计", "No citation history recorded");
  }
  const baseText = t(
    `已带上 ${entry.presented_count} 次，采用 ${entry.applied_count} 次`,
    `Shown ${entry.presented_count}, applied ${entry.applied_count}`,
  );
  if (entry.recurrence_count && entry.recurrence_count > 0) {
    return `${baseText} · ${t(`之后又被纠正 ${entry.recurrence_count} 次`, `corrected ${entry.recurrence_count} more time(s)`)}`;
  }
  return `${baseText} · ${t("未再被纠正", "no further corrections")}`;
}

export function LearningPage({
  workspaceID,
  skills = [],
  onOpenThread,
  onOpenSettings,
}: {
  workspaceID: string;
  skills?: NonNullable<System["skills"]>;
  onOpenThread?: (wsID: string, threadID: string) => void;
  onOpenSettings: () => void;
}) {
  useLanguage();
  const [tab, setTab] = useState<"habits" | "facts">("habits");
  const [query, setQuery] = useState("");
  const [submittedQuery, setSubmittedQuery] = useState("");
  const [overview, setOverview] = useState<LearningOverview>();
  const [loading, setLoading] = useState(true);
  const [busyID, setBusyID] = useState("");
  const [rebuilding, setRebuilding] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [modalState, setModalState] = useState<
    | { kind: "create"; defaultType: "habit" | "fact" }
    | { kind: "edit"; entry: LearningEntry }
  >();

  const load = useCallback(
    async (q = submittedQuery) => {
      setError("");
      try {
        const next = await getLearningOverview(workspaceID, q);
        setOverview(next);
      } catch (failure) {
        setError(errorText(failure));
      } finally {
        setLoading(false);
      }
    },
    [workspaceID, submittedQuery],
  );

  useEffect(() => {
    setLoading(true);
    void load(submittedQuery);
  }, [load, submittedQuery]);

  const runAction = async (id: string, action: () => Promise<unknown>, message = "") => {
    setBusyID(id);
    setError("");
    setNotice("");
    try {
      await action();
      await load();
      if (message) setNotice(message);
    } catch (failure) {
      setError(errorText(failure));
    } finally {
      setBusyID("");
    }
  };

  const handleSaveModal = async (value: HabitFormValue) => {
    if (modalState?.kind === "edit") {
      await updateLearningEntry(modalState.entry.id, {
        title: value.title,
        body: value.body,
        scope: value.scope,
        workspace_id: value.scope === "project" ? workspaceID : "",
        skill_id: value.scope === "skill" ? value.skill_id : "",
        pinned: value.pinned,
      });
    } else {
      await createLearningEntry({
        type: value.type,
        scope: value.scope,
        workspace_id: value.scope === "project" ? workspaceID : "",
        skill_id: value.scope === "skill" ? value.skill_id : "",
        title: value.title,
        body: value.body,
        pinned: value.pinned,
      });
    }
    await load();
    setNotice(t("已保存。", "Saved."));
  };

  const status = overview?.status;
  const recent = overview?.recent ?? [];
  const habits = overview?.habits ?? [];
  const facts = overview?.facts ?? [];
  const superseded = overview?.superseded ?? [];
  const parseErrors = status?.parse_errors ?? [];

  const groupedHabits = useMemo(() => {
    const globalList: LearningEntry[] = [];
    const bySkill = new Map<string, LearningEntry[]>();
    const projectList: LearningEntry[] = [];
    for (const item of habits) {
      if (item.scope === "project") {
        projectList.push(item);
      } else if (item.scope === "skill" && item.skill_id) {
        const list = bySkill.get(item.skill_id) ?? [];
        list.push(item);
        bySkill.set(item.skill_id, list);
      } else {
        globalList.push(item);
      }
    }
    const groups: { key: string; label: string; items: LearningEntry[] }[] = [];
    if (globalList.length > 0) {
      groups.push({
        key: "global",
        label: t("通用（跨项目自动生效）", "General (applies across all projects)"),
        items: globalList,
      });
    }
    for (const [skillID, items] of bySkill.entries()) {
      groups.push({
        key: `skill:${skillID}`,
        label: skillLabel(skillID),
        items,
      });
    }
    if (projectList.length > 0) {
      groups.push({
        key: "project",
        label: t("仅当前项目", "Current project only"),
        items: projectList,
      });
    }
    return groups;
  }, [habits]);

  const statusPillClass =
    status?.state === "paused_quota" || status?.state === "paused_budget"
      ? cx("statusPill", "statusPillWarn")
      : status?.state === "learning"
        ? cx("statusPill", "statusPillLearning")
        : cx("statusPill");

  const supersededByTarget = useMemo(() => {
    const map = new Map<string, LearningEntry>();
    for (const old of superseded) {
      if (old.superseded_by) map.set(old.superseded_by, old);
    }
    return map;
  }, [superseded]);

  const openSource = (entry: LearningEntry) => {
    if (!onOpenThread || !entry.source_thread_id) return;
    onOpenThread(entry.source_workspace_id || workspaceID, entry.source_thread_id);
  };

  const memorySummary = useMemo(() => {
    const allEntries = [...habits, ...facts];
    const total = allEntries.length;
    const active = allEntries.filter(
      (item) => item.status !== "revoked" && item.status !== "superseded",
    ).length;
    let presented = 0;
    let applied = 0;
    for (const item of allEntries) {
      if (item.stats_known) {
        presented += item.presented_count ?? 0;
        applied += item.applied_count ?? 0;
      }
    }
    const usageRate =
      presented > 0 ? `${Math.round((applied / presented) * 100)}%` : "0%";
    return { total, active, presented, applied, usageRate };
  }, [habits, facts]);

  return (
    <main className={cx("page")} aria-label={t("越用越好", "Better Over Time")}>
      <header className={cx("header")}>
        <div className={cx("titleRow")}>
          <h1>{t("越用越好", "Better Over Time")}</h1>
          {status && (
            <span className={statusPillClass} role="status">
              {status.label || t("空闲", "Idle")}
            </span>
          )}
        </div>
        <button type="button" className={cx("ghost small")} onClick={onOpenSettings}>
          {t("学习设置", "Learning settings")}
        </button>
      </header>

      <section
        className={views.learningSummaryBar}
        aria-label={t("记忆总览统计", "Memory summary metrics")}
      >
        <div className={views.learningStat}>
          <span className={views.learningStatLabel}>
            {t("记忆总数", "Total memories")}
          </span>
          <span className={`${views.learningStatVal} tabular`}>
            <AnimatedNumber
              key={overview ? "loaded-total" : "loading-total"}
              value={memorySummary.total}
            />
          </span>
          <span className={views.learningStatSub}>
            {t(
              `习惯 ${habits.length} · 事实 ${facts.length}`,
              `${habits.length} habits · ${facts.length} facts`,
            )}
          </span>
        </div>
        <div className={views.learningStat}>
          <span className={views.learningStatLabel}>
            {t("生效条目", "Active entries")}
          </span>
          <span className={`${views.learningStatVal} tabular`}>
            <AnimatedNumber
              key={overview ? "loaded-active" : "loading-active"}
              value={memorySummary.active}
            />
          </span>
          <span className={views.learningStatSub}>
            {t(
              `历史替换 ${superseded.length} 条`,
              `${superseded.length} superseded`,
            )}
          </span>
        </div>
        <div className={views.learningStat}>
          <span className={views.learningStatLabel}>
            {t("采用次数", "Applied count")}
          </span>
          <span className={`${views.learningStatVal} tabular`}>
            <AnimatedNumber
              key={overview ? "loaded-applied" : "loading-applied"}
              value={memorySummary.applied}
            />
          </span>
          <span className={views.learningStatSub}>
            {t(
              `累计带上 ${memorySummary.presented} 次`,
              `${memorySummary.presented} shown`,
            )}
          </span>
        </div>
        <div className={views.learningStat}>
          <span className={views.learningStatLabel}>
            {t("使用率", "Usage rate")}
          </span>
          <span className={`${views.learningStatVal} tabular`}>
            {memorySummary.usageRate}
          </span>
          <span className={views.learningStatSub}>
            {t("采用 / 带上", "applied / shown")}
          </span>
        </div>
      </section>

      <div className={cx("toolbar")}>
        <SlidingTabs<"habits" | "facts">
          compact
          ariaLabel={t("视图切换", "View switch")}
          value={tab}
          onChange={setTab}
          items={[
            { id: "habits", label: t("我的习惯", "My habits") },
            { id: "facts", label: t("记住的信息", "Remembered info") },
          ]}
        />

        <button
          type="button"
          className="cg-pill-btn primary"
          onClick={() =>
            setModalState({
              kind: "create",
              defaultType: tab === "facts" ? "fact" : "habit",
            })
          }
        >
          <Icon name="plus" size={14} />
          <span>
            {tab === "facts"
              ? t("手动记住一条", "Remember something")
              : t("告诉它一个习惯", "Teach a habit")}
          </span>
        </button>
      </div>

      {error && (
        <p role="alert" className={cx("error")}>
          {error}
        </p>
      )}
      {notice && <p role="status">{notice}</p>}

      {loading && !overview ? (
        <div className={cx("empty")}>{t("正在加载…", "Loading…")}</div>
      ) : tab === "habits" ? (
        <>
          {recent.length > 0 && (
            <section className={cx("section")} aria-label={t("最近学到的", "Recently learned")}>
              <div className={cx("sectionHead")}>
                <h2>{t("最近学到的", "Recently learned")}</h2>
              </div>
              <div className={cx("listCard")}>
                {recent.map((entry, idx) => {
                  const replaced = supersededByTarget.get(entry.id);
                  const dateLabel = formatShortDate(entry.created_at);
                  const isBusy = busyID === entry.id || (replaced ? busyID === replaced.id : false);
                  return (
                    <div
                      key={entry.id}
                      className={`${cx("row")} cg-stagger`}
                      style={{ "--i": Math.min(idx, 10) } as CSSProperties}
                    >
                      <div className={cx("rowMain")}>
                        <div className={cx("rowTitleLine")}>
                          <span className={cx("rowTitle")}>
                            {replaced
                              ? t(`已替换旧习惯：${entry.title}`, `Replaced habit: ${entry.title}`)
                              : entry.title}
                          </span>
                          <span className={cx("tag")}>{habitSubtitle(entry)}</span>
                        </div>
                        <div className={cx("rowMeta")}>
                          {entry.source_thread_id && onOpenThread ? (
                            <button
                              type="button"
                              className={cx("linkButton")}
                              onClick={() => openSource(entry)}
                            >
                              {dateLabel
                                ? t(`来自 ${dateLabel} 的对话`, `From ${dateLabel} conversation`)
                                : t("查看来源对话", "View source conversation")}
                            </button>
                          ) : dateLabel ? (
                            <span>{t(`记于 ${dateLabel}`, `Saved ${dateLabel}`)}</span>
                          ) : null}
                          <span>{honestStatsText(entry)}</span>
                        </div>
                      </div>
                      <div className={cx("rowActions")}>
                        {replaced ? (
                          <button
                            type="button"
                            className={cx("ghost small")}
                            disabled={isBusy}
                            onClick={() =>
                              void runAction(
                                replaced.id,
                                () => restoreLearningEntry(replaced.id),
                                t("已恢复旧版习惯。", "Restored previous habit."),
                              )
                            }
                          >
                            {t("恢复旧版", "Restore previous")}
                          </button>
                        ) : (
                          <button
                            type="button"
                            className={cx("ghost small")}
                            disabled={isBusy}
                            onClick={() =>
                              void runAction(
                                entry.id,
                                () => revokeLearningEntry(entry.id, "not_needed"),
                                t("已撤销，以后不会再重复学这条。", "Revoked; will not re-learn this rule."),
                              )
                            }
                          >
                            {t("撤销", "Undo")}
                          </button>
                        )}
                      </div>
                    </div>
                  );
                })}
              </div>
            </section>
          )}

          <section className={cx("section")} aria-label={t("我的习惯", "My habits")}>
            <div className={cx("sectionHead")}>
              <h2>{t("我的习惯", "My habits")}</h2>
            </div>
            {groupedHabits.length === 0 ? (
              <div className={cx("empty")}>
                {t(
                  "还没有沉淀下来的个人习惯。你在对话里说「以后……」「每次……」时，系统会自动记住并在这里展示。",
                  "No habits learned yet. Say 'from now on…' or 'always…' in chat and they will appear here.",
                )}
              </div>
            ) : (
              groupedHabits.map((group) => (
                <div key={group.key} className={cx("section")}>
                  <div className={cx("groupLabel")}>{group.label}</div>
                  <div className={cx("listCard")}>
                    {group.items.map((entry, idx) => {
                      const isBusy = busyID === entry.id;
                      const currentScope = entry.scope === "project" ? "project" : "global";
                      return (
                        <div
                          key={entry.id}
                          className={`${cx("row")} cg-stagger`}
                          style={{ "--i": Math.min(idx, 10) } as CSSProperties}
                        >
                          <div className={cx("rowMain")}>
                            <div className={cx("rowTitleLine")}>
                              <span className={cx("rowTitle")}>{entry.title}</span>
                              {entry.pinned && (
                                <span className={cx("tag", "tagPinned")}>
                                  {t("已置顶", "Pinned")}
                                </span>
                              )}
                              {entry.status === "pull_only" && (
                                <span className={cx("tag")}>
                                  {t("按需检索", "On demand")}
                                </span>
                              )}
                              {entry.status === "observing" && (
                                <span className={cx("tag")}>
                                  {t("观察中", "Observing")}
                                </span>
                              )}
                              {entry.status === "needs_review" && (
                                <span className={cx("tag", "tagWarn")}>
                                  {t("可能没用", "May not help")}
                                </span>
                              )}
                            </div>
                            {entry.body && entry.body !== entry.title && (
                              <p className={cx("rowBody")}>{entry.body}</p>
                            )}
                            {entry.status === "needs_review" && (
                              <span className={cx("warningLine")}>
                                {t(
                                  `可能没用：之后又被纠正 ${entry.recurrence_count ?? 2} 次`,
                                  `May not help: corrected ${entry.recurrence_count ?? 2} more time(s) after applying`,
                                )}
                              </span>
                            )}
                          </div>
                          <div className={cx("rowActions")}>
                            {entry.scope !== "skill" && workspaceID && (
                              <Select
                                containerClassName={cx("scopeSelectWrap")}
                                className={cx("scopeSelect")}
                                aria-label={t(`${entry.title} 生效范围`, `Scope for ${entry.title}`)}
                                value={currentScope}
                                disabled={isBusy}
                                onChange={(selected) => {
                                  const nextScope = selected as "global" | "project";
                                  void runAction(entry.id, () =>
                                    updateLearningEntry(entry.id, {
                                      scope: nextScope,
                                      workspace_id: nextScope === "project" ? workspaceID : "",
                                    }),
                                  );
                                }}
                              >
                                <option value="global">{t("所有项目", "All projects")}</option>
                                <option value="project">{t("仅本项目", "This project")}</option>
                              </Select>
                            )}
                            {entry.status === "pull_only" && (
                              <button
                                type="button"
                                className={cx("ghost small")}
                                disabled={isBusy}
                                onClick={() =>
                                  void runAction(entry.id, () =>
                                    updateLearningEntry(entry.id, { reactivate: true }),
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
                                void runAction(entry.id, () =>
                                  updateLearningEntry(entry.id, { pinned: !entry.pinned }),
                                )
                              }
                            >
                              {entry.pinned ? t("取消置顶", "Unpin") : t("置顶", "Pin")}
                            </button>
                            <button
                              type="button"
                              className={cx("ghost small")}
                              disabled={isBusy}
                              onClick={() => setModalState({ kind: "edit", entry })}
                            >
                              {t("编辑", "Edit")}
                            </button>
                            <button
                              type="button"
                              className={cx("ghost small")}
                              disabled={isBusy}
                              onClick={() =>
                                void runAction(
                                  entry.id,
                                  () => revokeLearningEntry(entry.id, "not_needed"),
                                  t("已删除，后续不再重复学习。", "Deleted; will not re-learn."),
                                )
                              }
                            >
                              {t("删除", "Delete")}
                            </button>
                          </div>
                        </div>
                      );
                    })}
                  </div>
                </div>
              ))
            )}
          </section>
        </>
      ) : (
        <section className={cx("section")} aria-label={t("记住的信息", "Remembered info")}>
          <form
            className={cx("searchRow")}
            onSubmit={(e) => {
              e.preventDefault();
              setSubmittedQuery(query.trim());
            }}
          >
            <label className={cx("searchPill")}>
              <Icon name="search" size={14} />
              <input
                type="search"
                className={cx("searchInput")}
                aria-label={t("搜索记住的信息", "Search remembered info")}
                placeholder={t("按关键词搜索…", "Search by keyword…")}
                value={query}
                onChange={(e) => setQuery(e.currentTarget.value)}
              />
            </label>
            <button type="submit">{t("搜索", "Search")}</button>
            {submittedQuery && (
              <button
                type="button"
                className={cx("ghost")}
                onClick={() => {
                  setQuery("");
                  setSubmittedQuery("");
                }}
              >
                {t("清除", "Clear")}
              </button>
            )}
          </form>

          {facts.length === 0 ? (
            <div className={cx("empty")}>
              {submittedQuery
                ? t("没有找到匹配的信息。", "No matching entries found.")
                : t(
                    "暂无记住的客观信息。项目工具链、接口约定和易踩坑的事实会自动收在这里。",
                    "No remembered facts yet. Project conventions and pitfalls will be collected here.",
                  )}
            </div>
          ) : (
            <div className={cx("listCard")}>
              {facts.map((entry, idx) => {
                const isBusy = busyID === entry.id;
                const dateLabel = formatShortDate(entry.created_at);
                return (
                  <div
                    key={entry.id}
                    className={`${cx("row")} cg-stagger`}
                    style={{ "--i": Math.min(idx, 10) } as CSSProperties}
                  >
                    <div className={cx("rowMain")}>
                      <div className={cx("rowTitleLine")}>
                        <span className={cx("rowTitle")}>{entry.title}</span>
                        <span className={cx("tag")}>{scopeText(entry)}</span>
                        <span className={cx("tag")}>
                          {entry.status === "active"
                            ? t("自动出示", "Auto-shown")
                            : t("按需检索", "On demand")}
                        </span>
                      </div>
                      {entry.body && entry.body !== entry.title && (
                        <p className={cx("rowBody")}>{entry.body}</p>
                      )}
                      {entry.source_thread_id && onOpenThread && (
                        <div className={cx("rowMeta")}>
                          <button
                            type="button"
                            className={cx("linkButton")}
                            onClick={() => openSource(entry)}
                          >
                            {dateLabel
                              ? t(`来自 ${dateLabel} 的对话`, `From ${dateLabel} conversation`)
                              : t("查看来源对话", "View source conversation")}
                          </button>
                        </div>
                      )}
                    </div>
                    <div className={cx("rowActions")}>
                      <button
                        type="button"
                        className={cx("ghost small")}
                        disabled={isBusy}
                        onClick={() => setModalState({ kind: "edit", entry })}
                      >
                        {t("编辑", "Edit")}
                      </button>
                      <button
                        type="button"
                        className={cx("ghost small")}
                        disabled={isBusy}
                        onClick={() =>
                          void runAction(
                            entry.id,
                            () => revokeLearningEntry(entry.id, "not_needed"),
                            t("已删除。", "Deleted."),
                          )
                        }
                      >
                        {t("删除", "Delete")}
                      </button>
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </section>
      )}

      {parseErrors.length > 0 && (
        <details className={cx("diagnostics")}>
          <summary>
            {t(
              `有 ${parseErrors.length} 个本地文件格式异常（已隔离跳过）`,
              `${parseErrors.length} local file(s) had parse errors (skipped safely)`,
            )}
          </summary>
          <ul className={cx("diagnosticsList")}>
            {parseErrors.map((item) => (
              <li key={item.path}>
                {item.path}：{item.error}
              </li>
            ))}
          </ul>
          <button
            type="button"
            className={cx("ghost small")}
            disabled={rebuilding}
            onClick={() => {
              setRebuilding(true);
              void rebuildLearningIndex()
                .then(() => load())
                .then(() => setNotice(t("已重建索引。", "Index rebuilt.")))
                .catch((failure) => setError(errorText(failure)))
                .finally(() => setRebuilding(false));
            }}
          >
            {rebuilding ? t("重建中…", "Rebuilding…") : t("重建索引", "Rebuild index")}
          </button>
        </details>
      )}

      {modalState && (
        <HabitFormModal
          mode={modalState.kind}
          defaultType={modalState.kind === "create" ? modalState.defaultType : "habit"}
          entry={modalState.kind === "edit" ? modalState.entry : undefined}
          workspaceID={workspaceID}
          skills={skills}
          onSave={handleSaveModal}
          onClose={() => setModalState(undefined)}
        />
      )}
    </main>
  );
}
