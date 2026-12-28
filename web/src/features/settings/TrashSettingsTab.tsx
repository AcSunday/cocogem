import { useCallback, useEffect, useRef, useState } from "react";
import type { Settings, SettingsInput, Thread } from "../../api/client";
import {
  listTrash,
  permanentDeleteThread,
  restoreTrashedThread,
} from "../../api/client";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import layout from "../../styles/layout.module.css";
import conversation from "../../styles/conversation.module.css";
import panels from "../../styles/panels.module.css";
import settings from "../../styles/settings.module.css";

const cx = scoped(base, controls, layout, conversation, panels, settings);
import { errorText, formatDateTime } from "../../lib/presentation";
import { t, useLanguage } from "../../lib/i18n";

type TrashItem = { thread: Thread; workspace_name: string };

export function TrashSettings({
  settings,
  saveSettings,
  onTrashChanged,
}: {
  settings?: Settings;
  saveSettings?: (value: SettingsInput) => Promise<Settings>;
  onTrashChanged?: () => Promise<void> | void;
}) {
  useLanguage();
  const [items, setItems] = useState<TrashItem[]>();
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState("");
  const [confirm, setConfirm] = useState<string[]>();
  const [selected, setSelected] = useState<Set<string>>(() => new Set());
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [days, setDays] = useState(String(settings?.retention_days ?? 7));
  const [savingDays, setSavingDays] = useState(false);
  const [savedDays, setSavedDays] = useState(false);
  const selectAll = useRef<HTMLInputElement>(null);
  const running = useRef(false);
  const selectedItems = (items ?? []).filter((item) =>
    selected.has(item.thread.id),
  );
  const selectedCount = selectedItems.length;
  const allSelected = !!items?.length && selectedCount === items.length;
  const load = useCallback(async () => {
    setLoading(true);
    setLoadError("");
    try {
      const result = await listTrash();
      const next = result.items ?? [];
      setItems(next);
      setSelected(
        (current) =>
          new Set(
            [...current].filter((id) =>
              next.some((item) => item.thread.id === id),
            ),
          ),
      );
      setConfirm(undefined);
    } catch (error) {
      setLoadError(errorText(error));
    } finally {
      setLoading(false);
    }
  }, []);
  useEffect(() => {
    void load();
  }, [load]);
  useEffect(() => {
    setDays(String(settings?.retention_days ?? 7));
  }, [settings?.revision, settings?.retention_days]);
  useEffect(() => {
    if (selectAll.current)
      selectAll.current.indeterminate = selectedCount > 0 && !allSelected;
  }, [selectedCount, allSelected]);

  const toggleAll = (checked: boolean) => {
    setConfirm(undefined);
    setNotice("");
    setSelected(
      checked
        ? new Set((items ?? []).map((item) => item.thread.id))
        : new Set(),
    );
  };
  const toggleItem = (id: string, checked: boolean) => {
    setConfirm(undefined);
    setNotice("");
    setSelected((current) => {
      const next = new Set(current);
      if (checked) next.add(id);
      else next.delete(id);
      return next;
    });
  };
  // Each item keeps its own If-Match check, so a batch never bypasses the
  // optimistic concurrency rule of a single restore or purge.
  const process = async (
    kind: "restore" | "permanent",
    targets: TrashItem[],
  ) => {
    if (!targets.length || running.current)
      return { completed: [] as TrashItem[], failures: 0 };
    running.current = true;
    setBusy(kind);
    setError("");
    setNotice("");
    const completed: TrashItem[] = [];
    const failures: string[] = [];
    try {
      for (const item of targets) {
        try {
          if (kind === "restore") {
            await restoreTrashedThread(item.thread.id, item.thread.revision);
          } else {
            await permanentDeleteThread(item.thread.id, item.thread.revision);
          }
          completed.push(item);
        } catch (failure) {
          failures.push(`${item.thread.title}：${errorText(failure)}`);
        }
      }
      if (completed.length) {
        const done = new Set(completed.map((item) => item.thread.id));
        setItems((current) =>
          (current ?? []).filter((item) => !done.has(item.thread.id)),
        );
        setSelected(
          (current) => new Set([...current].filter((id) => !done.has(id))),
        );
      }
      setConfirm(undefined);
      if (failures.length) setError(failures.join(t("；", "; ")));
      return { completed, failures: failures.length };
    } finally {
      running.current = false;
      setBusy("");
    }
  };
  const restoreSelected = async () => {
    const result = await process("restore", selectedItems);
    if (!result.completed.length) return;
    try {
      await onTrashChanged?.();
      setNotice(
        t(
          `已恢复 ${result.completed.length} 个会话。`,
          `Restored ${result.completed.length} conversation(s).`,
        ),
      );
    } catch (failure) {
      setError(errorText(failure));
    }
  };
  const purgeSelected = async () => {
    const ids = confirm ?? [];
    const targets = (items ?? []).filter((item) =>
      ids.includes(item.thread.id),
    );
    const result = await process("permanent", targets);
    if (!result.completed.length) return;
    try {
      await onTrashChanged?.();
      setNotice(
        t(
          `已永久删除 ${result.completed.length} 个会话。`,
          `Permanently deleted ${result.completed.length} conversation(s).`,
        ),
      );
    } catch (failure) {
      setError(errorText(failure));
    }
  };

  return (
    <>
      {settings && saveSettings && (
        <section className={cx("settings-section")}>
          <h3>{t("保留周期", "Retention period")}</h3>
          <p className={cx("muted")}>
            {t(
              "保存后会同步重算回收站内已有会话的清理时间。",
              "Saving recalculates auto-purge times for items in the trash.",
            )}
          </p>
          <form
            className={cx("settings-form settings-inline-form")}
            onSubmit={(event) => {
              event.preventDefault();
              const next = Number(days);
              if (!Number.isInteger(next) || next < 1 || next > 3650) {
                setError(
                  t(
                    "保留天数必须是 1 到 3650 之间的整数。",
                    "Retention days must be an integer between 1 and 3650.",
                  ),
                );
                return;
              }
              setSavingDays(true);
              setSavedDays(false);
              setError("");
              void saveSettings({
                retention_days: next,
              })
                .then(async (saved) => {
                  setDays(String(saved.retention_days ?? next));
                  await load();
                  setSavedDays(true);
                })
                .catch((failure) => setError(errorText(failure)))
                .finally(() => setSavingDays(false));
            }}
          >
            <label>
              {t("回收站保留天数", "Trash retention days")}
              <input
                type="number"
                min={1}
                max={3650}
                value={days}
                onChange={(event) => {
                  setSavedDays(false);
                  setDays(event.target.value);
                }}
              />
            </label>
            <button
              type="submit"
              className="cg-pill-btn primary"
              disabled={savingDays}
            >
              {savingDays
                ? t("保存中…", "Saving…")
                : t("保存保留周期", "Save retention period")}
            </button>
            {savedDays && (
              <p role="status">
                {t(
                  "保留周期已保存，回收站中的清理时间已同步更新。",
                  "Retention period saved; trash cleanup times have been updated.",
                )}
              </p>
            )}
          </form>
        </section>
      )}
      <section className={cx("settings-section")}>
        <h3>{t("已删除的会话", "Deleted conversations")}</h3>
        <p>
          {t(
            `已删除的会话保留 ${settings?.retention_days ?? 7} 天，可批量恢复；永久删除无法撤销。`,
            `Deleted conversations stay here for ${settings?.retention_days ?? 7} days; restore in bulk or delete permanently.`,
          )}
        </p>
        {loading && (
          <p role="status" className={cx("muted")}>
            {t("正在读取回收站…", "Loading trash…")}
          </p>
        )}
        {loadError && (
          <p role="alert" className={cx("error")}>
            {loadError}
            <button
              type="button"
              className={cx("ghost small")}
              onClick={() => void load()}
            >
              {t("重试", "Retry")}
            </button>
          </p>
        )}
        {items && !loading && !loadError && !items.length && (
          <p className={cx("muted")}>{t("回收站为空。", "Trash is empty.")}</p>
        )}
        {!!items?.length && (
          <>
            <div className={cx("trash-toolbar")}>
              <label className={cx("check-label")}>
                <input
                  ref={selectAll}
                  type="checkbox"
                  checked={allSelected}
                  disabled={!!busy || loading}
                  onChange={(event) => toggleAll(event.target.checked)}
                />
                {t("全选", "Select all")}
              </label>
              <span className={cx("trash-count")}>
                {t(`已选 ${selectedCount} 项`, `${selectedCount} selected`)}
              </span>
              <div className={cx("trash-actions trash-bulk-actions")}>
                <button
                  type="button"
                  className="cg-pill-btn"
                  disabled={!selectedCount || !!busy || loading}
                  onClick={() => void restoreSelected()}
                >
                  {busy === "restore"
                    ? t("正在恢复…", "Restoring…")
                    : t("恢复所选", "Restore selected")}
                </button>
                <button
                  type="button"
                  className="cg-pill-btn danger"
                  disabled={!selectedCount || !!busy || loading}
                  onClick={() => {
                    setError("");
                    setNotice("");
                    setConfirm(selectedItems.map((item) => item.thread.id));
                  }}
                >
                  {t("永久删除所选", "Delete permanently")}
                </button>
              </div>
            </div>
            {confirm && (
              <div
                className={cx("confirm-inline")}
                role="alertdialog"
                aria-label={t(
                  `确认永久删除 ${confirm.length} 个会话`,
                  `Confirm permanent deletion of ${confirm.length} conversation(s)`,
                )}
              >
                <p>
                  {t(
                    `永久删除已选的 ${confirm.length} 个会话？消息、协作记录、来源和产物会立即移除，无法恢复。`,
                    `Permanently delete ${confirm.length} selected conversation(s)? Messages, run logs, sources, and deliverables will be removed immediately and cannot be recovered.`,
                  )}
                </p>
                <div className={cx("form-actions")}>
                  <button
                    type="button"
                    className="cg-pill-btn"
                    disabled={!!busy}
                    onClick={() => setConfirm(undefined)}
                  >
                    {t("取消", "Cancel")}
                  </button>
                  <button
                    type="button"
                    className="cg-pill-btn danger"
                    disabled={!!busy}
                    onClick={() => void purgeSelected()}
                  >
                    {busy === "permanent"
                      ? t("正在处理…", "Deleting…")
                      : t("确认永久删除", "Confirm permanent delete")}
                  </button>
                </div>
              </div>
            )}
            <ul
              className={cx("trash-list")}
              aria-label={t("回收站会话", "Conversations in trash")}
            >
              {items.map((item) => (
                <li
                  key={item.thread.id}
                  className={cx(
                    `trash-item ${selected.has(item.thread.id) ? "selected" : ""}`,
                  )}
                >
                  <div className={cx("trash-row")}>
                    <input
                      type="checkbox"
                      className={cx("trash-check")}
                      aria-label={t(
                        `选择会话：${item.thread.title}`,
                        `Select conversation: ${item.thread.title}`,
                      )}
                      checked={selected.has(item.thread.id)}
                      disabled={!!busy || loading}
                      onChange={(event) =>
                        toggleItem(item.thread.id, event.target.checked)
                      }
                    />
                    <div className={cx("trash-main")}>
                      <strong>{item.thread.title}</strong>
                      <span className={cx("trash-meta")}>
                        <span>{item.workspace_name}</span>
                        <span>
                          {t(
                            `删除于 ${formatDateTime(item.thread.deleted_at) || "未知时间"}`,
                            `Deleted ${formatDateTime(item.thread.deleted_at) || "unknown time"}`,
                          )}
                        </span>
                        <span>
                          {t(
                            `计划于 ${formatDateTime(item.thread.purge_at) || "未知时间"} 自动清理`,
                            `Scheduled for auto-purge on ${formatDateTime(item.thread.purge_at) || "unknown time"}`,
                          )}
                        </span>
                      </span>
                    </div>
                  </div>
                </li>
              ))}
            </ul>
          </>
        )}
        {notice && (
          <p role="status" className={cx("muted")}>
            {notice}
          </p>
        )}
        {error && (
          <p role="alert" className={cx("error")}>
            {error}
          </p>
        )}
      </section>
    </>
  );
}
