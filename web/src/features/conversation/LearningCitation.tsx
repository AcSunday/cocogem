import { useState } from "react";
import {
  restoreLearningEntry,
  revokeLearningEntry,
  updateLearningEntry,
  type ChatReceipt,
  type RecallAttribution,
} from "../../api/learning";
import { t, useLanguage } from "../../lib/i18n";
import { errorText } from "../../lib/presentation";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import styles from "../../styles/learning.module.css";
import { Icon } from "../../components/ui/Icon";
import { Collapse } from "../shell/MotionPrimitives";

const cx = scoped(base, controls, styles);

export function LearningReceipts({
  receipts,
  workspaceID,
  onChanged,
}: {
  receipts: ChatReceipt[];
  workspaceID: string;
  onChanged?: () => void;
}) {
  useLanguage();
  const [busyID, setBusyID] = useState("");
  const [doneIDs, setDoneIDs] = useState<Record<string, string>>({});
  const [error, setError] = useState("");

  if (receipts.length === 0) return null;

  const act = async (key: string, fn: () => Promise<unknown>, label: string) => {
    setBusyID(key);
    setError("");
    try {
      await fn();
      setDoneIDs((curr) => ({ ...curr, [key]: label }));
      onChanged?.();
    } catch (failure) {
      setError(errorText(failure));
    } finally {
      setBusyID("");
    }
  };

  return (
    <div className={cx("receiptWrap")} aria-label={t("学习回执", "Learning receipts")}>
      {receipts.map((receipt) => {
        const key = `${receipt.entry_id}:${receipt.action}`;
        const isBusy = busyID === key;
        const doneLabel = doneIDs[key];
        const isSuperseded = receipt.action === "superseded" && !!receipt.superseded_id;
        return (
          <div key={key} className={cx("receiptRow")} role="status">
            <span className={cx("receiptIcon")} aria-hidden="true">
              <Icon name="sparkles" size={12} />
            </span>
            <span className={cx("receiptText")}>
              {doneLabel
                ? doneLabel
                : isSuperseded
                  ? t(`已替换旧习惯：${receipt.title}`, `Replaced habit: ${receipt.title}`)
                  : t(`已记住习惯：${receipt.title}`, `Remembered habit: ${receipt.title}`)}
            </span>
            {!doneLabel && (
              <span className={cx("receiptActions")}>
                {isSuperseded && receipt.superseded_id ? (
                  <button
                    type="button"
                    className={cx("ghost small")}
                    disabled={isBusy}
                    onClick={() =>
                      void act(
                        key,
                        () => restoreLearningEntry(receipt.superseded_id!),
                        t("已恢复旧版习惯", "Restored previous habit"),
                      )
                    }
                  >
                    {t("恢复旧版", "Restore previous")}
                  </button>
                ) : (
                  <>
                    {receipt.scope !== "project" && workspaceID && (
                      <button
                        type="button"
                        className={cx("ghost small")}
                        disabled={isBusy}
                        onClick={() =>
                          void act(
                            key,
                            () =>
                              updateLearningEntry(receipt.entry_id, {
                                scope: "project",
                                workspace_id: workspaceID,
                              }),
                            t(`已改为仅本项目：${receipt.title}`, `Scoped to this project: ${receipt.title}`),
                          )
                        }
                      >
                        {t("改为仅本项目", "This project only")}
                      </button>
                    )}
                    <button
                      type="button"
                      className={cx("ghost small")}
                      disabled={isBusy}
                      onClick={() =>
                        void act(
                          key,
                          () => revokeLearningEntry(receipt.entry_id, "not_needed"),
                          t("已撤销", "Undone"),
                        )
                      }
                    >
                      {t("撤销", "Undo")}
                    </button>
                  </>
                )}
              </span>
            )}
          </div>
        );
      })}
      {error && (
        <small role="alert" className={cx("error")}>
          {error}
        </small>
      )}
    </div>
  );
}

function citationStateLabel(state: string): string {
  switch (state) {
    case "applied":
      return t("已采用", "Applied");
    case "presented":
      return t("已带上", "Shown");
    default:
      return t("历史未知", "Unknown");
  }
}

export function LearningCitation({
  citations,
  fallbackWorkspaceID = "",
  onOpenThread,
  onChanged,
}: {
  citations: RecallAttribution[];
  fallbackWorkspaceID?: string;
  onOpenThread?: (wsID: string, threadID: string) => void;
  onChanged?: () => void;
}) {
  useLanguage();
  const [open, setOpen] = useState(false);
  const [busyID, setBusyID] = useState("");
  const [revokedIDs, setRevokedIDs] = useState<Set<string>>(() => new Set());
  const [error, setError] = useState("");

  if (citations.length === 0) return null;

  const hasFact = citations.some((c) => c.type === "fact");
  const summary = hasFact
    ? t(`参考了 ${citations.length} 条习惯与记忆`, `Used ${citations.length} habit(s) & note(s)`)
    : t(`参考了 ${citations.length} 条习惯`, `Used ${citations.length} habit(s)`);

  const revoke = (entryID: string) => {
    setBusyID(entryID);
    setError("");
    void revokeLearningEntry(entryID, "not_needed")
      .then(() => {
        setRevokedIDs((curr) => new Set([...curr, entryID]));
        onChanged?.();
      })
      .catch((failure) => setError(errorText(failure)))
      .finally(() => setBusyID(""));
  };

  return (
    <div className={cx("citationWrap")}>
      <button
        type="button"
        className={cx("citationToggle")}
        aria-expanded={open}
        onClick={() => setOpen((curr) => !curr)}
      >
        <Icon name="sparkles" size={11} />
        <span>{summary}</span>
        <span
          className={cx("citationChevron", open && "citationChevronOpen")}
          aria-hidden="true"
        >
          <Icon name="chevronDown" size={11} />
        </span>
      </button>
      <Collapse open={open}>
        <div className={cx("citationList")}>
          {citations.map((item) => {
            const revoked = revokedIDs.has(item.entry_id);
            const ws = item.source_workspace_id || fallbackWorkspaceID;
            return (
              <div key={`${item.entry_id}:${item.state}`} className={cx("citationItem")}>
                <div className={cx("citationMain")}>
                  <span className={cx("citationTitle")}>{item.title}</span>
                  <span className={cx("tag")}>{citationStateLabel(item.state)}</span>
                </div>
                <div className={cx("receiptActions")}>
                  {item.source_thread_id && onOpenThread && (
                    <button
                      type="button"
                      className={cx("linkButton")}
                      onClick={() => onOpenThread(ws, item.source_thread_id!)}
                    >
                      {t("查看来源对话", "Source")}
                    </button>
                  )}
                  {revoked ? (
                    <span>{t("已撤销", "Undone")}</span>
                  ) : (
                    <button
                      type="button"
                      className={cx("ghost small")}
                      disabled={busyID === item.entry_id}
                      onClick={() => revoke(item.entry_id)}
                    >
                      {t("撤销", "Undo")}
                    </button>
                  )}
                </div>
              </div>
            );
          })}
          {error && (
            <small role="alert" className={cx("error")}>
              {error}
            </small>
          )}
        </div>
      </Collapse>
    </div>
  );
}
