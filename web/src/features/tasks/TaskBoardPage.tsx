import {
  useCallback,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
} from "react";
import { createPortal } from "react-dom";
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
  taskColumns,
  taskFocusFilters,
  taskFocusGroups,
  taskFocusMeta,
  taskTitle,
  type TaskFocus,
} from "../../lib/tasks";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import styles from "../../styles/project.module.css";
import { Icon } from "../../components/ui/Icon";
import { Modal } from "../../components/ui/Modal";
import { ConfirmDialog } from "../../components/ui/ConfirmDialog";
import { Collapse } from "../shell/MotionPrimitives";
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

const cx = scoped(base, controls, styles);

/** Global task surface: a focus stream with an optional board lens. */
export function TaskBoardPage({
  defaultWorkspaceID,
  onOpenTask,
  onOpenThread,
  viewSwitchTarget,
}: {
  defaultWorkspaceID?: string;
  onOpenTask: (workspaceID: string, taskID: string) => void;
  onOpenThread?: (workspaceID: string, threadID: string) => void;
  viewSwitchTarget?: HTMLElement | null;
}) {
  const [language] = useLanguage();
  const phone = useMedia(PHONE_QUERY);
  const [board, setBoard] = useState<TaskBoard>();
  const [error, setError] = useState("");
  const [filters, setFilters] = useState(savedTaskFilters);
  const [searchOpen, setSearchOpen] = useState(() => !!filters.query);
  const searchID = useId();
  const searchInput = useRef<HTMLInputElement>(null);
  const searchToggle = useRef<HTMLButtonElement>(null);
  const [creating, setCreating] = useState(false);
  const [busy, setBusy] = useState("");
  const [selecting, setSelecting] = useState(false);
  const [selected, setSelected] = useState<Set<string>>(() => new Set());
  // Archived work is collapsed by default; the footer drawer opens it in place.
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const [notice, setNotice] = useState("");

  const toggleSearch = () => {
    setSearchOpen(!searchOpen);
    if (!searchOpen) {
      requestAnimationFrame(() => searchInput.current?.focus());
    }
  };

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
      setError("");
    } catch (failure) {
      if (!mounted.current || ticket !== requestSeq.current) return;
      setError(errorText(failure));
    }
  }, []);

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
    const timer = window.setInterval(() => {
      if (document.visibilityState === "visible") void load();
    }, 5000);
    return () => window.clearInterval(timer);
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

  const {
    tasks,
    boardRows,
    visible,
    archived,
    visibleIDs,
    summary,
    childCounts,
  } = useMemo(() => {
    const questions: Question[] = board?.needs_attention ?? [];
    const tasks = board?.tasks ?? [];
    const query = filters.query.trim().toLowerCase();
    const childCounts = new Map<string, { total: number; done: number }>();
    const summary = { attention: 0, running: 0, review: 0 };
    const taskRows = tasks.map((item) => {
      const meta = taskFocusMeta(item, questions);
      const parent = item.task.parent_id;
      if (parent) {
        const count = childCounts.get(parent) ?? { total: 0, done: 0 };
        count.total += 1;
        if (meta.phase === "completed") count.done += 1;
        childCounts.set(parent, count);
      }
      const { focus } = meta;
      if (
        focus === "attention" ||
        (!parent && (focus === "running" || focus === "review"))
      ) {
        summary[focus] += 1;
      }
      return { item, meta };
    });
    const focused = taskRows.filter(({ item, meta }) => {
      if (item.task.parent_id && !query && meta.focus !== "attention") {
        return false;
      }
      const search = `${taskTitle(item)} ${item.revision.goal}`.toLowerCase();
      return (
        (!filters.workspace || item.task.workspace_id === filters.workspace) &&
        (!filters.owner || item.task.owner_member_id === filters.owner) &&
        search.includes(query)
      );
    });
    const visible = focused.filter(({ meta }) =>
      filters.status
        ? meta.focus === filters.status
        : !["completed", "canceled"].includes(meta.focus),
    );
    const archived = focused.filter(
      ({ meta }) => meta.focus === "completed" || meta.focus === "canceled",
    );
    const shownArchived = !filters.status && drawerOpen ? archived : [];
    const boardRows = focused.filter(
      ({ meta }) => !filters.status || meta.focus === filters.status,
    );
    const shownRows =
      filters.view === "board" ? boardRows : [...visible, ...shownArchived];
    const visibleIDs = shownRows.map(({ item }) => item.task.id);
    return {
      tasks,
      boardRows,
      visible,
      archived,
      visibleIDs,
      summary,
      childCounts,
    };
  }, [board, filters, drawerOpen, language]);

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

  // Keep multi-select consistent when polling, drawer collapse, or filters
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

  useEffect(() => {
    if (board && drawerOpen && archived.length === 0) {
      setDrawerOpen(false);
    }
  }, [board, drawerOpen, archived.length]);

  const update = (patch: Partial<TaskFilters>) => {
    if (selecting) {
      setSelecting(false);
      setSelected(new Set());
      setConfirming(false);
    }
    setNotice("");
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

  const openExecution = (item: ProjectTaskView) => {
    if (onOpenThread && item.task.thread_id) {
      onOpenThread(item.task.workspace_id, item.task.thread_id);
      return;
    }
    onOpenTask(item.task.workspace_id, item.task.id);
  };

  const primaryFor = (item: ProjectTaskView, phase: string) => {
    if (
      phase === "running" ||
      (phase === "needs_answer" && (item.pending_permissions ?? 0) > 0)
    ) {
      openExecution(item);
      return;
    }
    if (phase === "waiting_budget") {
      onOpenTask(item.task.workspace_id, item.task.id);
      return;
    }
    if (phase === "not_started") {
      void start(item);
      return;
    }
    if (phase === "paused") {
      void resume(item.task.id);
      return;
    }
    onOpenTask(item.task.workspace_id, item.task.id);
  };

  const listActionLabel = (item: ProjectTaskView, phase: string) => {
    switch (phase) {
      case "needs_answer":
        return (item.pending_permissions ?? 0) > 0
          ? t("去审批", "Approve")
          : t("回答", "Answer");
      case "needs_retry":
        return t("恢复执行", "Restore");
      case "needs_revalidation":
        return t("复验", "Re-verify");
      case "running":
        return t("查看执行过程", "View run");
      case "not_started":
        return t("开始执行", "Start run");
      case "paused":
        return t("继续执行", "Resume");
      case "waiting_budget":
        return t("调整预算", "Adjust budget");
      case "review":
        return t("去验收", "Review");
      case "completed":
        return t("查看成果", "View deliverables");
      default:
        return t("打开", "Open");
    }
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
  const groupIDs: TaskFocus[] = filters.status
    ? [filters.status]
    : ["attention", "running", "review", "waiting"];
  const groups = groupIDs
    .map((id) => {
      const group = taskFocusGroups.find((item) => item.id === id)!;
      return {
        ...group,
        items: visible
          .filter(({ meta }) => meta.focus === id)
          .sort((a, b) =>
            b.item.task.updated_at.localeCompare(a.item.task.updated_at),
          ),
      };
    })
    .filter((group) => group.items.length > 0);

  const archivedCount = archived.length;
  const archivedAccepted = archived.filter(
    ({ meta }) => meta.focus === "completed",
  ).length;
  const toggleDrawer = () => setDrawerOpen((current) => !current);
  const filtering = !!(
    filters.query ||
    filters.workspace ||
    filters.owner ||
    filters.status
  );
  // An unfiltered list can still be empty while archived tasks exist; that is
  // not "no tasks yet" and must not point at an action the header may hide.
  const archivedOnly = !filtering && tasks.length > 0 && visible.length === 0;

  const columns = taskColumns.filter(
    (column) =>
      column.id !== "canceled" ||
      boardRows.some(({ meta }) => meta.column === "canceled") ||
      filters.status === "canceled",
  );

  const row = ({ item, meta }: (typeof visible)[number], index = 0) => (
    <TaskFocusRow
      key={item.task.id}
      index={index}
      item={item}
      board={board}
      meta={meta}
      subCount={childCounts.get(item.task.id)?.total ?? 0}
      subDone={childCounts.get(item.task.id)?.done ?? 0}
      busy={!!busy}
      activeSelecting={activeSelecting}
      longPress={phone && !selecting}
      selected={activeSelected.has(item.task.id)}
      onToggleSelected={toggleSelected}
      onOpenTask={onOpenTask}
      onPrimaryAction={primaryFor}
      actionLabel={listActionLabel}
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
      actionLabel={listActionLabel}
    />
  );

  const viewSwitch = !selecting && (
    <div
      className={cx("task-view-switch")}
      data-view={filters.view}
      role="group"
      aria-label={t("任务视图", "Task view")}
    >
      <span aria-hidden="true" className={cx("task-view-thumb")} />
      <button
        type="button"
        className={cx("task-view-option", "task-head-control")}
        aria-pressed={filters.view === "list"}
        onClick={() => update({ view: "list" })}
      >
        <Icon name="list" size={14} />
        {t("清单", "List")}
      </button>
      <button
        type="button"
        className={cx("task-view-option", "task-head-control")}
        aria-pressed={filters.view === "board"}
        onClick={() => update({ view: "board" })}
      >
        <Icon name="board" size={14} />
        {t("看板", "Board")}
      </button>
    </div>
  );
  const inTopbar = phone && !!viewSwitchTarget;
  const selectionBar = activeSelecting && (
    <div
      className={cx("task-select-bar", inTopbar && "task-select-topbar")}
      role="group"
      aria-label={t("任务选择", "Task selection")}
    >
      {inTopbar && (
        <button
          type="button"
          className={cx("ghost", "task-page-icon")}
          aria-label={t("退出选择", "Done selecting")}
          title={t("退出选择", "Done selecting")}
          onClick={leaveSelection}
        >
          <Icon name="close" size={18} />
        </button>
      )}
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
            : inTopbar
              ? t("全选", "Select all")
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
          className={cx("danger", "small", inTopbar && "task-page-icon")}
          aria-label={t("永久删除所选", "Delete permanently")}
          title={t("永久删除所选", "Delete permanently")}
          disabled={!activeSelected.size}
          onClick={() => {
            setNotice("");
            setConfirming(true);
          }}
        >
          {inTopbar ? (
            <Icon name="trash" size={17} />
          ) : (
            t("永久删除所选", "Delete permanently")
          )}
        </button>
      </div>
    </div>
  );
  const portalControls = !selecting && (
    <div className={cx("task-page-controls")}>
      {viewSwitch}
      <div className={cx("task-page-mobile-actions")}>
        <button
          type="button"
          className={cx(
            "task-page-icon",
            filters.query && "task-page-search-active",
          )}
          aria-label={t("搜索任务", "Search tasks")}
          aria-expanded={searchOpen}
          aria-controls={searchID}
          ref={searchToggle}
          onClick={toggleSearch}
        >
          <Icon name={searchOpen ? "close" : "search"} size={18} />
        </button>
        <button
          type="button"
          className={cx("primary", "task-page-icon")}
          aria-label={t("新建任务", "New task")}
          onClick={() => setCreating(true)}
        >
          <Icon name="plus" size={20} />
        </button>
      </div>
    </div>
  );

  return (
    <div
      {...taskGestures}
      className={cx(
        "task-workspace",
        "task-focus-page",
        viewSwitchTarget && "task-focus-has-page-controls",
        filters.view === "board" && "task-board-surface",
      )}
    >
      {viewSwitchTarget &&
        createPortal(
          inTopbar && selecting ? selectionBar : portalControls,
          viewSwitchTarget,
        )}
      <header className={cx("task-focus-head")}>
        <div>
          <h1>{t("任务清单", "Tasks")}</h1>
          {tasks.length ? (
            <p className={cx("task-focus-summary")}>
              <span
                className={cx(
                  "task-summary-attention",
                  summary.attention > 0 && "on",
                )}
              >
                <b>{summary.attention}</b> {t("件需要你", "needing you")}
              </span>
              <span>
                <b>{summary.running}</b> {t("个进行中", "in progress")}
              </span>
              <span>
                <b>{summary.review}</b> {t("个待验收", "ready for review")}
              </span>
            </p>
          ) : (
            <p className={cx("task-focus-summary")}>
              {t(
                "还没有任务，先从一个目标开始。",
                "No tasks yet. Start with an objective.",
              )}
            </p>
          )}
        </div>
        {!inTopbar && (
          <div className={cx("task-focus-head-actions")}>
            {activeSelecting ? (
              <button
                type="button"
                className={cx("ghost", "small", "task-head-control")}
                onClick={leaveSelection}
              >
                {t("退出选择", "Done selecting")}
              </button>
            ) : (
              <>
                {!phone && visibleIDs.length > 0 && filters.view === "list" && (
                  <button
                    type="button"
                    className={cx(
                      "ghost",
                      "small",
                      "task-head-control",
                      "task-select-toggle",
                    )}
                    onClick={() => enterSelection()}
                  >
                    {t("选择", "Select")}
                  </button>
                )}
                {!viewSwitchTarget && viewSwitch}
                <button
                  type="button"
                  className={cx(
                    "primary",
                    "task-head-control",
                    "task-head-create",
                  )}
                  onClick={() => setCreating(true)}
                >
                  <Icon name="plus" size={14} />
                  {t("新建任务", "New task")}
                </button>
              </>
            )}
          </div>
        )}
      </header>

      <div className={cx("task-focus-filters")} role="search">
        <label
          id={searchID}
          className={cx("task-focus-search", searchOpen && "search-open")}
        >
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

      {!inTopbar && selectionBar}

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
        groups.length ? (
          <div className={cx("task-focus-groups")}>
            {groups.map((group) => (
              <section
                key={group.id}
                className={cx("task-focus-group")}
                aria-label={group.ariaLabel}
              >
                <div className={cx("task-focus-group-head")}>
                  <h2>
                    <span
                      className={cx(
                        "task-focus-dot",
                        `task-focus-dot-${group.id}`,
                      )}
                      aria-hidden="true"
                    />
                    {group.label}
                    <span className={cx("task-focus-count")}>
                      {group.items.length}
                    </span>
                  </h2>
                  {group.hint && (
                    <span className={cx("task-focus-group-hint")}>
                      {group.hint}
                    </span>
                  )}
                </div>
                <div className={cx("task-focus-rows")}>
                  {group.items.map((entry, idx) => row(entry, idx))}
                </div>
              </section>
            ))}
          </div>
        ) : (
          <div className={cx("task-focus-empty")}>
            <strong>
              {filters.status === "completed"
                ? t("还没有已验收的任务。", "No accepted tasks yet.")
                : filtering
                  ? t("没有匹配的任务。", "No matching tasks.")
                  : archivedOnly
                    ? t(
                        "当前没有待推进的任务，已归档的任务可在下方查看。",
                        "Nothing in progress right now. Archived tasks are listed below.",
                      )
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
            const items = boardRows.filter(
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
                  {items.map((entry, idx) => card(entry, idx))}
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

      {filters.view === "list" && !filters.status && archivedCount > 0 && (
        <div className={cx("task-focus-foot")}>
          <button
            type="button"
            className={cx("small", "ghost")}
            aria-expanded={drawerOpen}
            onClick={toggleDrawer}
          >
            <Icon name="chevron" size={14} />
            {t(`已归档 ${archivedCount} 项`, `Archived (${archivedCount})`)}
            <span className={cx("task-archive-counts")}>
              {t(
                `（已验收 ${archivedAccepted} · 已取消 ${archivedCount - archivedAccepted}）`,
                ` (${archivedAccepted} accepted · ${archivedCount - archivedAccepted} canceled)`,
              )}
            </span>
          </button>
          <Collapse open={drawerOpen}>
            <div
              className={cx("task-focus-drawer")}
              aria-label={t("已归档任务", "Archived tasks")}
            >
              {archived.map((entry, idx) => row(entry, idx))}
            </div>
          </Collapse>
        </div>
      )}

      {creating && (
        <Modal
          title={t("新建任务", "New Task")}
          close={() => setCreating(false)}
        >
          <TaskCreateForm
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
        </Modal>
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
