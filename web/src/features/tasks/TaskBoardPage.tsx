import type { OpenTaskArtifact } from "../../lib/tasks";
import {
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import {
  deleteTasks,
  getTaskBoard,
  runTaskAction,
  startTask,
  type ProjectTaskView,
  type Question,
  type TaskBoard,
} from "../../api/client";
import { errorText } from "../../lib/presentation";
import { PHONE_QUERY, useMedia } from "../../lib/media";
import { t, useLanguage } from "../../lib/i18n";
import {
  compareTasks,
  taskColumns,
  taskFocusGroups,
  taskFocusFilters,
  taskFocusMeta,
  taskTitle,
  type TaskFocus,
  type TaskFocusMeta,
} from "../../lib/tasks";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import taskBoard from "../../styles/task-board.module.css";
import styles from "../../styles/project.module.css";
import { Icon } from "../../components/ui/Icon";
import { ConfirmDialog } from "../../components/ui/ConfirmDialog";
import { SlidingTabs } from "../shell/MotionPrimitives";
import { TaskCreateForm } from "./TaskCreateForm";
import { useTaskLongPress } from "./useTaskLongPress";
import {
  FilterMenu,
  TASK_FILTERS_STORAGE_KEY,
  TaskBoardCard,
  TaskFocusRow,
  savedTaskFilters,
  type TaskFilters,
} from "./TaskBoardItems";

const cx = scoped(base, controls, styles, taskBoard);

export function TaskBoardPage({
  defaultWorkspaceID,
  onOpenTask,
  onOpenThread,
  onOpenArtifact,
  onBoardChange,
}: {
  onBoardChange?: (board: TaskBoard) => void;
  defaultWorkspaceID?: string;
  onOpenTask: (workspaceID: string, taskID: string, anchor?: "issues") => void;
  onOpenThread?: (workspaceID: string, threadID: string) => void;
  onOpenArtifact?: OpenTaskArtifact;
}) {
  const [language] = useLanguage();
  const phone = useMedia(PHONE_QUERY);
  const [board, setBoard] = useState<TaskBoard>();
  const [error, setError] = useState("");
  const [filters, setFilters] = useState(savedTaskFilters);
  const [historyOpen, setHistoryOpen] = useState(false);
  const [limits, setLimits] = useState<Record<string, number>>({});
  const [searchOpen, setSearchOpen] = useState(
    () =>
      !!(
        filters.query ||
        filters.owner ||
        filters.status ||
        (!phone &&
          filters.workspace &&
          filters.workspace !== defaultWorkspaceID)
      ),
  );
  const searchID = useId();
  const searchInput = useRef<HTMLInputElement>(null);
  const searchToggle = useRef<HTMLButtonElement>(null);
  const [creating, setCreating] = useState(false);
  const [busy, setBusy] = useState("");
  const [selecting, setSelecting] = useState(false);
  const [selected, setSelected] = useState<Set<string>>(() => new Set());
  const [confirming, setConfirming] = useState(false);
  const [notice, setNotice] = useState("");

  const focusSearch = useRef(false);
  useLayoutEffect(() => {
    if (searchOpen && focusSearch.current) searchInput.current?.focus();
    focusSearch.current = false;
  }, [searchOpen]);

  // Each refresh takes a ticket. Only the newest ticket may write, so a slow
  // poll that answers after a manual reload cannot roll the board back and drop
  // a selection that is still valid. The mount flag stops writes after unmount.
  const requestSeq = useRef(0);
  const mounted = useRef(true);

  const load = useCallback(async () => {
    if (!mounted.current) return;
    const ticket = ++requestSeq.current;
    try {
      const next = await getTaskBoard();
      if (!mounted.current || ticket !== requestSeq.current) return;
      setBoard(next);
      onBoardChange?.(next);
      setError("");
    } catch (failure) {
      if (!mounted.current || ticket !== requestSeq.current) return;
      setError(errorText(failure));
    }
  }, [onBoardChange]);

  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      // Late responses still hold their ticket but must never reach state.
      requestSeq.current += 1;
    };
  }, []);

  useEffect(() => {
    void load();
    const refresh = () => {
      if (document.visibilityState === "visible") void load();
    };
    const timer = window.setInterval(refresh, 5000);
    document.addEventListener("visibilitychange", refresh);
    return () => {
      window.clearInterval(timer);
      document.removeEventListener("visibilitychange", refresh);
    };
  }, [load]);

  useEffect(() => {
    try {
      sessionStorage.setItem(TASK_FILTERS_STORAGE_KEY, JSON.stringify(filters));
    } catch {
      /* Filters still work without browser storage. */
    }
  }, [filters]);

  useEffect(() => {
    if (!board) return;
    setFilters((current) => {
      const workspace =
        current.workspace && !board.workspaces?.[current.workspace]
          ? ""
          : current.workspace;
      // An owner ID is valid if present in either table.
      const ownerKnown =
        board.members?.[current.owner] ||
        board.member_profiles?.[current.owner];
      const owner = current.owner && !ownerKnown ? "" : current.owner;
      return workspace === current.workspace && owner === current.owner
        ? current
        : { ...current, workspace, owner };
    });
  }, [board]);

  const { tasks, visible, childCounts, historyCount } = useMemo(() => {
    const questions: Question[] = board?.needs_attention ?? [];
    const tasks = board?.tasks ?? [];
    const query = filters.query.trim().toLowerCase();
    const childCounts = new Map<string, { total: number; done: number }>();
    const taskRows = tasks.map((item) => {
      const meta = taskFocusMeta(item, questions);
      const parent = item.task.parent_id;
      if (parent) {
        const count = childCounts.get(parent) ?? { total: 0, done: 0 };
        count.total += 1;
        if (meta.phase === "completed") count.done += 1;
        childCounts.set(parent, count);
      }
      return { item, meta };
    });
    const focused = taskRows.filter(({ item }) => {
      if (item.task.parent_id && !query) {
        return false;
      }
      return (
        (!filters.workspace || item.task.workspace_id === filters.workspace) &&
        (!filters.owner ||
          item.task.owner_member_id === filters.owner ||
          item.progress?.actor_id === filters.owner) &&
        (!query ||
          taskTitle(item).toLowerCase().includes(query) ||
          item.revision.goal.toLowerCase().includes(query))
      );
    });
    const matching = focused
      .filter(({ meta }) => !filters.status || meta.focus === filters.status)
      .sort(compareTasks);
    let completed = 0,
      historyCount = 0;
    const visible = matching.filter(({ meta }) => {
      if (query || filters.status || filters.view === "board") return true;
      if (
        meta.focus === "canceled" ||
        (meta.focus === "completed" && ++completed > 2)
      ) {
        historyCount++;
        return historyOpen;
      }
      return true;
    });
    return {
      tasks,
      visible,
      childCounts,
      historyCount,
    };
  }, [board, filters, language, historyOpen]);

  const batch = filters.view === "list" ? 40 : 20;
  // Search and counts cover all results. Selection can only include cards
  // actually shown, even after a background refresh.
  const { shown, visibleIDs } = useMemo(() => {
    const counts = new Map<string, number>();
    let seenCompleted = 0;
    const shown = visible.filter(({ meta }) => {
      const isHistory =
        filters.view === "list" &&
        !filters.query.trim() &&
        !filters.status &&
        (meta.focus === "canceled" ||
          (meta.focus === "completed" && ++seenCompleted > 2));
      const key =
        filters.view === "list" ? (isHistory ? "history" : "list") : meta.column;
      const count = (counts.get(key) ?? 0) + 1;
      counts.set(key, count);
      return count <= (limits[key] ?? batch);
    });
    return { shown, visibleIDs: shown.map(({ item }) => item.task.id) };
  }, [batch, limits, visible, filters.view, filters.status, filters.query]);
  const moreTasks = (key: string, count: number) => {
    const limit = limits[key] ?? batch;
    if (limit >= count) return null;
    const more = Math.min(batch, count - limit);
    return (
      <button
        className="cg-pill-btn"
        type="button"
        onClick={() =>
          setLimits((current) => ({ ...current, [key]: limit + batch }))
        }
      >
        {t("再显示 " + more + " 项任务", "Show " + more + " more tasks")}
      </button>
    );
  };
  const visibleIDSet = useMemo(() => new Set(visibleIDs), [visibleIDs]);
  const activeSelecting = selecting && visibleIDs.length > 0;
  const activeSelected = useMemo(
    () => new Set([...selected].filter((id) => visibleIDSet.has(id))),
    [selected, visibleIDSet],
  );
  const activeConfirming =
    confirming &&
    activeSelecting &&
    activeSelected.size > 0 &&
    activeSelected.size === selected.size;

  // Keep multi-select consistent when polling or filters
  // remove selected tasks so an empty board never hides the header create CTA.
  useEffect(() => {
    if (!board || !selecting) return;
    if (visibleIDSet.size === 0) {
      setSelecting(false);
      setConfirming(false);
      if (selected.size) setSelected(new Set());
      return;
    }
    if (activeSelected.size !== selected.size) {
      setSelected(activeSelected);
      setConfirming(false);
    }
  }, [board, selecting, selected, visibleIDSet, activeSelected]);

  const update = (patch: Partial<TaskFilters>) => {
    if (selecting) {
      setSelecting(false);
      setSelected(new Set());
      setConfirming(false);
    }
    setNotice("");
    setLimits({});
    setHistoryOpen(false);
    setFilters((current) => ({ ...current, ...patch }));
  };
  const enterSelection = (id?: string) => {
    setSelecting(true);
    setSelected(new Set(id ? [id] : []));
    setConfirming(false);
    setNotice("");
  };
  const taskGestures = useTaskLongPress(phone && !selecting, enterSelection);
  const leaveSelection = () => {
    setSelecting(false);
    setSelected(new Set());
    setConfirming(false);
  };
  const toggleSelected = (id: string) => {
    setSelected((current) => {
      const next = new Set(current);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };
  const deleteSelected = async () => {
    const ids = [...activeSelected];
    if (!ids.length) return;
    const result = await deleteTasks(ids);
    const count = result.count ?? ids.length;
    setConfirming(false);
    setSelecting(false);
    setSelected(new Set());
    setNotice(
      count > ids.length
        ? t(
            `已永久删除 ${count} 个任务（含子任务）。`,
            `Permanently deleted ${count} task(s) (including subtasks).`,
          )
        : t(
            `已永久删除 ${count} 个任务。`,
            `Permanently deleted ${count} task(s).`,
          ),
    );
    await load();
  };

  const resume = async (taskID: string) => {
    if (busy) return;
    setBusy(taskID);
    setError("");
    try {
      await runTaskAction(taskID, "resume", crypto.randomUUID());
      setNotice(t("任务已恢复。", "Task resumed."));
      await load();
    } catch (failure) {
      setError(errorText(failure));
    } finally {
      setBusy("");
    }
  };

  const start = async (item: ProjectTaskView) => {
    if (busy) return;
    setBusy(item.task.id);
    setError("");
    try {
      const run = await startTask(item.task.id);
      setNotice(t("任务已开始执行。", "Task execution started."));
      if (onOpenThread) onOpenThread(item.task.workspace_id, run.thread_id);
      else onOpenTask(item.task.workspace_id, item.task.id);
      await load();
    } catch (failure) {
      setError(errorText(failure));
    } finally {
      setBusy("");
    }
  };

  const primaryFor = (item: ProjectTaskView, meta: TaskFocusMeta) => {
    const target = item.progress?.action;
    const taskID = target?.task_id || item.task.id;
    const threadID = target?.thread_id || item.task.thread_id;
    switch (meta.action.kind) {
      case "authorize":
      case "open_execution":
        if (onOpenThread && threadID) {
          onOpenThread(item.task.workspace_id, threadID);
          return;
        }
        break;
      case "start":
        void start(item);
        return;
      case "resume":
        void resume(taskID);
        return;
    }
    onOpenTask(item.task.workspace_id, taskID);
  };

  if (!board)
    return (
      <div
        className={cx("task-workspace", "task-focus-loading")}
        role={error ? "alert" : "status"}
      >
        <p>{error || t("正在读取任务…", "Loading tasks…")}</p>
        {error && (
          <button onClick={() => void load()}>
            {t("重新加载任务", "Reload tasks")}
          </button>
        )}
      </div>
    );

  const allSelected =
    visibleIDs.length > 0 && visibleIDs.every((id) => activeSelected.has(id));
  const filtering = !!(
    filters.query ||
    filters.workspace ||
    filters.owner ||
    filters.status
  );
  const columns = taskColumns.filter(
    (column) =>
      column.id !== "canceled" ||
      visible.some(({ meta }) => meta.column === "canceled") ||
      filters.status === "canceled",
  );

  const row = ({ item, meta }: (typeof visible)[number], index = 0) => (
    <TaskFocusRow
      key={item.task.id}
      index={index}
      item={item}
      board={board}
      meta={meta}
      subCount={
        item.progress?.children?.total ??
        childCounts.get(item.task.id)?.total ??
        0
      }
      subDone={
        item.progress?.children?.accepted ??
        childCounts.get(item.task.id)?.done ??
        0
      }
      busy={!!busy}
      activeSelecting={activeSelecting}
      longPress={phone && !selecting}
      selected={activeSelected.has(item.task.id)}
      onToggleSelected={toggleSelected}
      onOpenTask={onOpenTask}
      onPrimaryAction={primaryFor}
      onOpenArtifact={onOpenArtifact}
    />
  );

  const card = ({ item, meta }: (typeof visible)[number], index = 0) => (
    <TaskBoardCard
      key={item.task.id}
      index={index}
      item={item}
      board={board}
      meta={meta}
      busy={!!busy}
      activeSelecting={activeSelecting}
      longPress={phone && !selecting}
      selected={activeSelected.has(item.task.id)}
      onToggleSelected={toggleSelected}
      onOpenTask={onOpenTask}
      onPrimaryAction={primaryFor}
      onOpenArtifact={onOpenArtifact}
    />
  );

  const selectionBar = activeSelecting && (
    <div
      className={cx("task-select-bar")}
      role="group"
      aria-label={t("任务选择", "Task selection")}
    >
      <span className={cx("task-select-count")} aria-live="polite">
        {t(`已选 ${activeSelected.size} 项`, `${activeSelected.size} selected`)}
      </span>
      <div className={cx("task-select-actions")}>
        <button
          type="button"
          className={cx("small", "ghost")}
          disabled={!visibleIDs.length}
          onClick={() =>
            setSelected(allSelected ? new Set() : new Set(visibleIDs))
          }
        >
          {allSelected
            ? t("取消全选", "Deselect all")
            : t("全选当前", "Select all visible")}
        </button>
        <button
          type="button"
          className={cx("small", "ghost")}
          disabled={!activeSelected.size}
          onClick={() => setSelected(new Set())}
        >
          {t("清除", "Clear")}
        </button>
        <button
          type="button"
          className={cx("danger", "small")}
          aria-label={t("永久删除所选", "Delete permanently")}
          title={t("永久删除所选", "Delete permanently")}
          disabled={!activeSelected.size}
          onClick={() => {
            setNotice("");
            setConfirming(true);
          }}
        >
          {t("永久删除所选", "Delete permanently")}
        </button>
      </div>
    </div>
  );
  return (
    <div {...taskGestures} className={cx("task-focus-page")}>
      <header className={cx("task-focus-head")}>
        <div>
          <div className={cx("task-heading")}>
            <h1>{t("任务清单", "Task list")}</h1>
            <button
              type="button"
              aria-label={t("搜索任务", "Search tasks")}
              aria-expanded={searchOpen}
              aria-controls={searchID}
              ref={searchToggle}
              onClick={() => {
                focusSearch.current = !searchOpen;
                setSearchOpen((open) => !open);
              }}
            >
              <Icon name={searchOpen ? "close" : "search"} size={15} />
            </button>
            {!phone && visibleIDs.length > 0 && !activeSelecting && (
              <button type="button" onClick={() => enterSelection()}>
                {t("选择", "Select")}
              </button>
            )}
          </div>
        </div>
        {activeSelecting ? (
          <button
            type="button"
            className="cg-pill-btn"
            onClick={leaveSelection}
          >
            {t("退出选择", "Done selecting")}
          </button>
        ) : (
          <div className={cx("task-focus-head-actions")}>
            <SlidingTabs<"all" | "workspace">
              className={cx("task-scope-tabs")}
              compact
              ariaLabel={t("任务范围筛选", "Task scope")}
              value={filters.workspace ? "workspace" : "all"}
              onChange={(scope) =>
                update({
                  workspace:
                    scope === "workspace"
                      ? defaultWorkspaceID ||
                        Object.keys(board.workspaces ?? {})[0] ||
                        ""
                      : "",
                })
              }
              items={[
                {
                  id: "all",
                  label:
                    (phone ? t("全部", "All") : t("全部项目", "All projects")) +
                    " (" +
                    tasks.filter(({ task }) => !task.parent_id).length +
                    ")",
                },
                {
                  id: "workspace",
                  label:
                    filters.workspace &&
                    filters.workspace !== defaultWorkspaceID
                      ? board.workspaces?.[filters.workspace] ||
                        t("当前项目", "Current project")
                      : phone
                        ? t("当前", "Current")
                        : t("当前项目", "Current project"),
                },
              ]}
            />
            <SlidingTabs<"list" | "board">
              className={cx("task-view-tabs")}
              compact
              ariaLabel={t("任务视图切换", "Task view")}
              value={filters.view}
              onChange={(view) => update({ view })}
              items={[
                {
                  id: "list",
                  label: t("列表", "List"),
                  icon: <Icon name="list" size={13} />,
                },
                {
                  id: "board",
                  label: t("轨道", "Orbit"),
                  icon: <Icon name="board" size={13} />,
                },
              ]}
            />
            <button
              type="button"
              className="cg-pill-btn primary"
              onClick={() => setCreating(true)}
            >
              <Icon name="plus" size={14} />
              {t("新建任务", "New task")}
            </button>
          </div>
        )}
      </header>
      {creating && (
        <TaskCreateForm
          inline
          workspaces={board.workspaces ?? {}}
          workspaceID={filters.workspace || defaultWorkspaceID || ""}
          onCancel={() => setCreating(false)}
          onCreated={(task, run) => {
            setCreating(false);
            if (run && onOpenThread)
              onOpenThread(task.task.workspace_id, run.thread_id);
            else onOpenTask(task.task.workspace_id, task.task.id);
          }}
        />
      )}
      {searchOpen && (
        <div id={searchID} className={cx("task-focus-filters")} role="search">
          <label className={cx("task-focus-search")}>
            <Icon name="search" size={15} />
            <input
              type="search"
              ref={searchInput}
              aria-label={t("搜索任务", "Search tasks")}
              placeholder={t("搜索任务…", "Search tasks…")}
              value={filters.query}
              onChange={(event) => update({ query: event.target.value })}
              onKeyDown={(event) => {
                if (
                  event.key === "Escape" &&
                  !event.nativeEvent.isComposing &&
                  searchToggle.current?.getClientRects().length
                ) {
                  event.preventDefault();
                  setSearchOpen(false);
                  searchToggle.current.focus();
                }
              }}
            />
          </label>
          <FilterMenu
            label={t("筛选状态", "Filter by status")}
            value={filters.status}
            options={taskFocusFilters}
            onChange={(value) => update({ status: value as TaskFocus | "" })}
          />
          <FilterMenu
            label={t("筛选项目", "Filter by project")}
            value={filters.workspace}
            options={[
              { value: "", label: t("全部项目", "All projects") },
              ...Object.entries(board.workspaces ?? {}).map(([id, name]) => ({
                value: id,
                label: name,
              })),
            ]}
            onChange={(value) => update({ workspace: value })}
          />
          <FilterMenu
            label={t("筛选负责人", "Filter by owner")}
            value={filters.owner}
            options={[
              { value: "", label: t("全部负责人", "All owners") },
              // Merge both tables; member_profiles wins for display_name.
              ...Array.from(
                new Map([
                  ...Object.entries(board.members ?? {}).map(
                    ([id, name]) => [id, name] as [string, string],
                  ),
                  ...Object.entries(board.member_profiles ?? {}).map(
                    ([id, profile]) =>
                      [id, profile.display_name] as [string, string],
                  ),
                ]).entries(),
              ).map(([id, name]) => ({ value: id, label: name })),
            ]}
            onChange={(value) => update({ owner: value })}
          />
        </div>
      )}

      {selectionBar}

      {notice && (
        <p role="status" className={cx("task-focus-notice")}>
          {notice}
        </p>
      )}

      {error && (
        <p role="alert" className={cx("error")}>
          {error}
        </p>
      )}

      {filters.view === "list" ? (
        visible.length || historyCount ? (
          <div className={cx("task-groups")}>
            {taskFocusGroups.map((group) => {
              const items = shown.filter(({ meta }) => meta.focus === group.id);
              if (!items.length) return null;
              return (
                <section
                  key={group.id}
                  data-focus={group.id}
                  aria-label={group.ariaLabel}
                  className={cx("task-group")}
                >
                  <h2>
                    {group.label}
                    <span>
                      {
                        visible.filter(({ meta }) => meta.focus === group.id)
                          .length
                      }
                    </span>
                  </h2>
                  <div className={cx("task-focus-rows")}>{items.map(row)}</div>
                </section>
              );
            })}
            {moreTasks("list", visible.length)}
            {historyCount > 0 && !activeSelecting && (
              <button
                type="button"
                className={cx("task-history-toggle")}
                aria-expanded={historyOpen}
                onClick={() => setHistoryOpen(!historyOpen)}
              >
                <Icon name="chevronDown" size={13} />
                {historyOpen
                  ? t("收起历史", "Hide history")
                  : t(
                      `查看历史 · ${historyCount} 项`,
                      `Show history · ${historyCount}`,
                    )}
              </button>
            )}
          </div>
        ) : (
          <div className={cx("task-focus-empty")}>
            <strong>
              {filters.status === "completed"
                ? t("还没有已验收的任务。", "No accepted tasks yet.")
                : filtering
                  ? t("没有匹配的任务。", "No matching tasks.")
                  : t(
                      "还没有任务，用右上角的「新建任务」创建第一个任务。",
                      "No tasks yet. Use New task in the top right to create your first task.",
                    )}
            </strong>
            {filtering && (
              <button
                type="button"
                className={cx("small")}
                onClick={() =>
                  update({ query: "", workspace: "", owner: "", status: "" })
                }
              >
                {t("清除筛选", "Clear filters")}
              </button>
            )}
          </div>
        )
      ) : (
        <div className={cx("task-columns")}>
          {columns.map((column) => {
            const items = visible.filter(
              ({ meta }) => meta.column === column.id,
            );
            return (
              <section
                key={column.id}
                data-status={column.id}
                className={cx(`task-column task-column-${column.id}`)}
                aria-label={t(`${column.label}任务`, `${column.label} tasks`)}
              >
                <h2>
                  <span>{column.label}</span>
                  <span className={`${cx("task-column-count")} tabular`}>
                    {items.length}
                  </span>
                </h2>
                <div className={cx("task-column-cards")}>
                  {shown
                    .filter(({ meta }) => meta.column === column.id)
                    .map(card)}
                  {moreTasks(column.id, items.length)}
                  {!items.length && (
                    <p className={cx("task-column-empty")}>
                      {t("暂无任务", "No tasks")}
                    </p>
                  )}
                </div>
              </section>
            );
          })}
        </div>
      )}

      {activeConfirming && (
        <ConfirmDialog
          title={t("确认永久删除任务", "Confirm Permanent Task Deletion")}
          action={t("永久删除", "Delete permanently")}
          close={() => setConfirming(false)}
          confirm={deleteSelected}
        >
          <p>
            {t(
              `将永久删除选中的 ${activeSelected.size} 个任务及其子任务、关联会话、执行记录和成果。此操作无法恢复。`,
              `Permanently delete ${activeSelected.size} selected task(s), along with their subtasks, linked conversations, run records, and deliverables? This action cannot be undone.`,
            )}
          </p>
        </ConfirmDialog>
      )}
    </div>
  );
}
