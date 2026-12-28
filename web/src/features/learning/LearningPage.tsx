import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { System } from "../../api/client";
import {
  createLearningEntry,
  getLearningOverview,
  rebuildLearningIndex,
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
import { Icon } from "../../components/ui/Icon";
import { LearningCard } from "./LearningCard";
import { AnimatedNumber, SlidingTabs } from "../shell/MotionPrimitives";
import {
  LearningEntryForm,
  type LearningEntryValue,
} from "./LearningEntryForm";

const cx = scoped(base, controls, styles);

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

const ENTRY_BATCH = 40;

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
  const [tab, setTab] = useState<"all" | "habit" | "fact">("all");
  const [limit, setLimit] = useState(ENTRY_BATCH);
  const [query, setQuery] = useState("");
  const [submittedQuery, setSubmittedQuery] = useState("");
  const [overview, setOverview] = useState<LearningOverview>();
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [rebuilding, setRebuilding] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [modalState, setModalState] = useState<
    | { kind: "create"; defaultType: "habit" | "fact" }
    | { kind: "edit"; entry: LearningEntry }
  >();

  const generation = useRef(0);
  const load = useCallback(
    async (q = submittedQuery) => {
      const ticket = ++generation.current;
      setError("");
      try {
        const next = await getLearningOverview(workspaceID, q);
        if (ticket === generation.current) setOverview(next);
      } catch (failure) {
        if (ticket === generation.current) setError(errorText(failure));
      } finally {
        if (ticket === generation.current) setLoading(false);
      }
    },
    [workspaceID, submittedQuery],
  );

  useEffect(() => {
    setLoading(true);
    void load(submittedQuery);
  }, [load, submittedQuery]);

  const runAction = async (action: () => Promise<unknown>, message = "") => {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      await action();
      await load();
      if (message) setNotice(message);
    } catch (failure) {
      setError(errorText(failure));
    } finally {
      setBusy(false);
    }
  };

  const handleSaveModal = async (value: LearningEntryValue) => {
    const { type, ...fields } = value;
    const input = {
      ...fields,
      workspace_id: value.scope === "project" ? workspaceID : "",
    };
    if (modalState?.kind === "edit") {
      await updateLearningEntry(modalState.entry.id, input);
    } else {
      await createLearningEntry({ ...input, type });
      if (tab !== "all") setTab(type);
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

  const entries = new Map<string, LearningEntry>();
  for (const entry of [...recent, ...habits, ...facts]) {
    entries.set(entry.id, { ...entries.get(entry.id), ...entry });
  }
  const visible = [...entries.values()].filter(
    (entry) =>
      (tab === "all" || entry.type === tab) &&
      (!query.trim() ||
        (entry.title + " " + entry.body + " " + habitSubtitle(entry))
          .toLowerCase()
          .includes(query.trim().toLowerCase())),
  );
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
    onOpenThread(
      entry.source_workspace_id || workspaceID,
      entry.source_thread_id,
    );
  };

  const memorySummary = useMemo(() => {
    const allEntries = [...habits, ...facts];
    const total = allEntries.length;
    const active = allEntries.filter(
      (item) => item.status === "active" || item.status === "needs_review",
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
      presented > 0 ? ((applied / presented) * 100).toFixed(1) + "%" : "—";
    return { total, active, presented, applied, usageRate };
  }, [habits, facts]);

  return (
    <section
      className={cx("page")}
      aria-label={t("越用越好", "Better Over Time")}
    >
      <section
        data-testid="learning-summary-bar"
        className={styles.learningSummaryBar + " cg-stagger"}
        aria-label={t("记忆总览统计", "Memory summary metrics")}
      >
        <div className={styles.learningStat}>
          <span className={styles.learningStatLabel}>
            {t("记忆总数", "Total memories")}
          </span>
          <span className={`${styles.learningStatVal} tabular`}>
            <AnimatedNumber
              key={overview ? "loaded-total" : "loading-total"}
              value={memorySummary.total}
              suffix={t(" 条", "")}
            />
          </span>
          <span className={styles.learningStatSub}>
            {t(
              `习惯 ${habits.length} · 事实 ${facts.length}`,
              `${habits.length} habits · ${facts.length} facts`,
            )}
          </span>
        </div>
        <div className={styles.learningStat}>
          <span className={styles.learningStatLabel}>
            {t("生效条目", "Active entries")}
          </span>
          <span className={`${styles.learningStatVal} tabular`}>
            <AnimatedNumber
              key={overview ? "loaded-active" : "loading-active"}
              value={memorySummary.active}
              suffix={t(" 条", "")}
            />
          </span>
          <span className={styles.learningStatSub}>
            {t("生效占比 ", "Active ")}
            {Math.round(
              (memorySummary.active * 100) / Math.max(1, memorySummary.total),
            )}
            %
          </span>
        </div>
        <div className={styles.learningStat}>
          <span className={styles.learningStatLabel}>
            {t("累计采用次数", "Applied count")}
          </span>
          <span className={`${styles.learningStatVal} tabular`}>
            <AnimatedNumber
              key={overview ? "loaded-applied" : "loading-applied"}
              value={memorySummary.applied}
              suffix={t(" 次", "")}
            />
          </span>
          <span className={styles.learningStatSub}>
            {t(
              `累计带上 ${memorySummary.presented} 次`,
              `${memorySummary.presented} shown`,
            )}
          </span>
        </div>
        <div className={styles.learningStat}>
          <span className={styles.learningStatLabel}>
            {t("记忆使用率", "Usage rate")}
          </span>
          <span className={`${styles.learningStatVal} tabular`}>
            {memorySummary.usageRate}
          </span>
          <span className={styles.learningStatSub}>
            {t("采用 / 带上", "applied / shown")}
          </span>
        </div>
      </section>

      <div className={cx("toolbar")}>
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
              aria-label={t("搜索习惯或事实", "Search habits or facts")}
              placeholder={t("搜索习惯或事实…", "Search habits or facts…")}
              value={query}
              onChange={(e) => {
                setLimit(ENTRY_BATCH);
                setQuery(e.currentTarget.value);
                if (submittedQuery) setSubmittedQuery("");
              }}
            />
          </label>
          {query && (
            <button type="submit" aria-label={t("搜索", "Search")}>
              <Icon name="search" size={14} />
            </button>
          )}
        </form>
        <div className={cx("tabActions")}>
          <SlidingTabs<"all" | "habit" | "fact">
            compact
            ariaLabel={t("记忆类型筛选", "Memory type")}
            value={tab}
            onChange={(value) => {
              setLimit(ENTRY_BATCH);
              setTab(value);
            }}
            items={[
              { id: "all", label: t("全部", "All") },
              { id: "habit", label: t("习惯 Habits", "Habits") },
              { id: "fact", label: t("事实 Facts", "Facts") },
            ]}
          />
          <button
            type="button"
            className="cg-pill-btn primary"
            onClick={() =>
              setModalState(
                modalState?.kind === "create"
                  ? undefined
                  : {
                      kind: "create",
                      defaultType: tab === "fact" ? "fact" : "habit",
                    },
              )
            }
          >
            <Icon name="plus" size={14} />
            {tab === "fact"
              ? t("新增一条事实", "Add a fact")
              : t("新增一条习惯", "Add a habit")}
          </button>
        </div>
      </div>
      {error && (
        <p role="alert" className={cx("error")}>
          {error}
        </p>
      )}
      {notice && <p role="status">{notice}</p>}

      {modalState && (
        <LearningEntryForm
          key={modalState.kind === "edit" ? modalState.entry.id : "create"}
          mode={modalState.kind}
          defaultType={
            modalState.kind === "create" ? modalState.defaultType : "habit"
          }
          entry={modalState.kind === "edit" ? modalState.entry : undefined}
          workspaceID={workspaceID}
          skills={skills}
          onSave={handleSaveModal}
          onClose={() =>
            setModalState((current) =>
              current === modalState ? undefined : current,
            )
          }
        />
      )}

      {loading && !overview ? (
        <div className={cx("empty")}>{t("正在加载…", "Loading…")}</div>
      ) : !visible.length ? (
        <div className={cx("empty")}>
          {query
            ? t("没有找到匹配的信息。", "No matches.")
            : t(
                "还没有记忆。告诉团队你的习惯或项目约定，就能在这里查看。",
                "Tell the team about your preferences or project conventions to see them here.",
              )}
        </div>
      ) : (
        <div className={cx("listCard")}>
          {visible.slice(0, limit).map((entry, index) => (
            <LearningCard
              key={entry.id}
              entry={entry}
              index={index}
              subtitle={habitSubtitle(entry)}
              workspaceID={workspaceID}
              isRecent={recent.some((item) => item.id === entry.id)}
              isBusy={busy}
              replaced={supersededByTarget.get(entry.id)}
              onOpenSource={onOpenThread ? () => openSource(entry) : undefined}
              onEdit={() => setModalState({ kind: "edit", entry })}
              runAction={runAction}
            />
          ))}
          {visible.length > limit && (
            <button
              type="button"
              className="cg-pill-btn"
              onClick={() => setLimit((current) => current + ENTRY_BATCH)}
            >
              {t("显示更多记忆", "Show more memories")}
            </button>
          )}
        </div>
      )}
      <footer className={cx("header")}>
        <div className={cx("titleRow")}>
          {status && (
            <span className={statusPillClass} role="status">
              {status.state === "manual_only"
                ? t("自动学习已关闭", "Automatic learning is off")
                : status.label || t("空闲", "Idle")}
            </span>
          )}
        </div>
        <button
          type="button"
          className={cx("ghost small")}
          onClick={onOpenSettings}
        >
          {t("学习设置", "Learning settings")}
        </button>
      </footer>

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
            {rebuilding
              ? t("重建中…", "Rebuilding…")
              : t("重建索引", "Rebuild index")}
          </button>
        </details>
      )}
    </section>
  );
}
