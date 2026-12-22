import { useCallback, useContext, useEffect, useState } from "react";
import {
  listMemories,
  type MemoryEntry,
  type MemoryQuery,
} from "../../api/memories";
import { Select } from "../../components/ui/Select";
import { Icon } from "../../components/ui/Icon";
import { t } from "../../lib/i18n";
import { errorText } from "../../lib/presentation";
import base from "../../styles/base.module.css";
import styles from "../../styles/memory.module.css";
import {
  MemoryContext,
  MemoryRead,
  kinds,
  label,
  statuses,
} from "./MemoryContext";
import { MemoryDialog } from "./MemoryDialog";
import { MemoryRecord } from "./MemoryRecord";
import { ForgetReceipt } from "./MemoryGovernance";

export function Learning() {
  const project = useContext(MemoryContext);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const budget = project?.reflectionDailyBudget ?? 6;
  const [budgetDraft, setBudgetDraft] = useState(String(budget));
  useEffect(() => {
    setBudgetDraft(String(budget));
  }, [budget]);
  if (!project) {
    return (
      <p>
        {t(
          "请先选择一个工作区以管理长期记忆。",
          "Select a workspace to manage long-term memory.",
        )}
      </p>
    );
  }
  const reflectionEnabled = !!project.reflectionEnabled;
  async function toggle(next: boolean) {
    if (!project || busy) return;
    setBusy(true);
    setError("");
    try {
      if (project.setLearningSettings) {
        await project.setLearningSettings({
          memory_enabled: next,
          reflection_enabled: reflectionEnabled,
          reflection_daily_budget: budget,
        });
      } else {
        await project.setMemoryEnabled(next);
      }
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  }
  async function updateReflection(enabled: boolean, dailyBudget: number) {
    if (!project || !project.setLearningSettings || busy) return;
    const clamped = Math.max(0, Math.min(100, Number.isFinite(dailyBudget) ? Math.floor(dailyBudget) : 6));
    setBusy(true);
    setError("");
    try {
      await project.setLearningSettings({
        memory_enabled: project.memoryEnabled,
        reflection_enabled: enabled,
        reflection_daily_budget: clamped,
      });
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className={styles.stack}>
      <section
        className={styles.toggleCard}
        aria-label={t("记忆开关", "Memory toggle")}
      >
        <div className={styles.toggleRow}>
          <label className={styles.switchLabel}>
            <input
              type="checkbox"
              role="switch"
              aria-checked={project.memoryEnabled}
              checked={project.memoryEnabled}
              disabled={busy}
              onChange={(event) => void toggle(event.target.checked)}
            />
            <strong>{t("启用本项目长期记忆", "Enable workspace memory")}</strong>
          </label>
          <span role="status">
            {busy
              ? t("保存中…", "Saving…")
              : project.memoryEnabled
                ? t("已开启", "Enabled")
                : t("已关闭", "Disabled")}
          </span>
        </div>
        <p>
          {t(
            "关闭后不会自动召回或向成员开放记忆工具，已有记录仍可在此管理。",
            "When disabled, automatic recall and memory tools stay off. Existing entries remain manageable here.",
          )}
        </p>
        {project.setLearningSettings && (
          <div className={styles.toggleRow}>
            <label className={styles.switchLabel}>
              <input
                type="checkbox"
                role="switch"
                aria-checked={reflectionEnabled}
                checked={reflectionEnabled}
                disabled={busy}
                onChange={(event) =>
                  void updateReflection(event.target.checked, budget)
                }
              />
              <strong>{t("启用异步反思抽取", "Enable async reflection")}</strong>
            </label>
            <label className={styles.row}>
              <span>{t("每日上限", "Daily cap")}</span>
              <input
                type="number"
                min={0}
                max={100}
                aria-label={t("每日反思上限", "Daily reflection cap")}
                value={budgetDraft}
                disabled={busy}
                style={{ width: 72 }}
                onChange={(event) => setBudgetDraft(event.target.value)}
                onBlur={() => {
                  if (budgetDraft.trim() === "" || Number(budgetDraft) === budget) {
                    setBudgetDraft(String(budget));
                    return;
                  }
                  void updateReflection(reflectionEnabled, Number(budgetDraft));
                }}
                onKeyDown={(event) => {
                  if (event.key === "Enter") {
                    event.currentTarget.blur();
                  }
                }}
              />
            </label>
          </div>
        )}
        {project.onOpenLearning && (
          <div className={styles.row}>
            <button type="button" onClick={project.onOpenLearning}>
              {t("打开学习与回归", "Open Learning & Regressions")}
            </button>
          </div>
        )}
        {error && <p role="alert">{error}</p>}
      </section>
      <MemoryList key={project.workspace.id} />
    </div>
  );
}

export function MemoryList() {
  const { workspace, members } = useContext(MemoryContext)!;
  const [personal, setPersonal] = useState(false);
  const [creating, setCreating] = useState(false);
  const [text, setText] = useState("");
  const [query, setQuery] = useState<MemoryQuery>({});
  const [cursors, setCursors] = useState<string[]>([]);
  const [refresh, setRefresh] = useState(0);
  const [receipt, setReceipt] = useState<MemoryEntry>();
  const cursor = cursors.at(-1);
  const workspaceID = personal ? "" : workspace.id;
  const load = useCallback(
    () => listMemories(workspaceID, { ...query, cursor }),
    [workspaceID, query, cursor],
  );
  function reload() {
    setCursors([]);
    setRefresh((n) => n + 1);
  }
  function filter(input: MemoryQuery) {
    setQuery({ ...query, ...input });
    reload();
  }
  function changed(entry: MemoryEntry) {
    setReceipt(entry.status === "forgotten" ? entry : undefined);
    reload();
  }
  return (
    <section className={styles.stack} aria-label={t("记忆", "Memories")}>
      <div className={styles.row}>
        <Select
          aria-label={t("记忆范围", "Memory scope")}
          value={personal ? "user" : "workspace"}
          onChange={(value) => {
            setReceipt(undefined);
            setPersonal(value === "user");
            setQuery({});
            setText("");
            reload();
          }}
        >
          <option value="workspace">{workspace.name}</option>
          <option value="user">
            {t("我的跨项目记忆", "My shared memories")}
          </option>
        </Select>
        <button
          type="button"
          className={base.primary}
          onClick={() => setCreating(true)}
        >
          <Icon name="plus" size={14} />
          {t("新建记忆", "New memory")}
        </button>
        <button type="button" className={base.ghost} onClick={reload}>
          <Icon name="refresh" size={14} />
          {t("刷新", "Refresh")}
        </button>
      </div>
      {receipt && <ForgetReceipt key={receipt.id} entry={receipt} />}
      <form
        className={styles.search}
        onSubmit={(event) => {
          event.preventDefault();
          filter({ q: text.trim() || undefined });
        }}
      >
        <input
          type="search"
          aria-label={t("搜索记忆", "Search memories")}
          placeholder={t("搜索记忆", "Search memories")}
          value={text}
          onChange={(event) => setText(event.target.value)}
        />
        <button
          type="submit"
          aria-label={t("搜索", "Search")}
          title={t("搜索", "Search")}
        >
          <Icon name="search" size={15} />
        </button>
      </form>
      <div className={styles.fields}>
        <Select
          aria-label={t("筛选状态", "Filter by status")}
          value={query.status ?? ""}
          onChange={(value) => filter({ status: value || undefined })}
        >
          <option value="">{t("全部状态", "All statuses")}</option>
          {statuses.map((key) => (
            <option key={key} value={key}>
              {label(key)}
            </option>
          ))}
        </Select>
        <Select
          aria-label={t("筛选类型", "Filter by type")}
          value={query.kind ?? ""}
          onChange={(value) => filter({ kind: value || undefined })}
        >
          <option value="">{t("全部类型", "All types")}</option>
          {kinds.map((key) => (
            <option key={key} value={key}>
              {label(key)}
            </option>
          ))}
        </Select>
        <Select
          aria-label={t("筛选成员", "Filter by member")}
          value={query.member_id ?? ""}
          onChange={(value) => filter({ member_id: value || undefined })}
        >
          <option value="">{t("全部成员", "All members")}</option>
          {members.map((item) => (
            <option key={item.id} value={item.id}>
              {item.display_name}
            </option>
          ))}
        </Select>
      </div>
      <MemoryRead
        key={JSON.stringify([workspaceID, query, cursor, refresh])}
        load={load}
      >
        {(data) => (
          <>
            {!data.items?.length && !data.partial && (
              <p>{t("没有符合条件的记忆。", "No matching memories.")}</p>
            )}
            {data.items?.map((entry) => (
              <MemoryRecord
                key={entry.id + ":" + entry.revision}
                entry={entry}
                personal={personal}
                refresh={reload}
                changed={changed}
              />
            ))}
            {data.partial && (
              <p>
                {t(
                  "仅搜索了部分记录。",
                  "Results cover part of the collection.",
                )}
              </p>
            )}
            {data.next_cursor && (
              <button
                type="button"
                onClick={() => setCursors([...cursors, data.next_cursor!])}
              >
                {t("下一页", "Next page")}
              </button>
            )}
          </>
        )}
      </MemoryRead>
      {cursor && (
        <button type="button" onClick={() => setCursors(cursors.slice(0, -1))}>
          {t("上一页", "Previous page")}
        </button>
      )}
      {creating && (
        <MemoryDialog
          personal={personal}
          close={() => {
            setCreating(false);
            reload();
          }}
        />
      )}
    </section>
  );
}
