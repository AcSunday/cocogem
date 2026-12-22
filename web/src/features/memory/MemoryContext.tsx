import {
  createContext,
  useContext,
  useEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";
import type { Agent, Workspace } from "../../api/client";
import { APIError } from "../../api/http";
import type { MemoryEntry } from "../../api/memories";
import { t } from "../../lib/i18n";
import { errorText } from "../../lib/presentation";
import styles from "../../styles/memory.module.css";

type Project = Pick<Workspace, "id" | "name">;
export type MemoryProject = {
  workspace: Project;
  workspaces: Project[];
  members: Pick<Agent, "id" | "display_name">[];
  memoryEnabled: boolean;
  setMemoryEnabled: (enabled: boolean) => Promise<void>;
  reflectionEnabled?: boolean;
  reflectionDailyBudget?: number;
  setLearningSettings?: (next: {
    memory_enabled: boolean;
    reflection_enabled: boolean;
    reflection_daily_budget: number;
  }) => Promise<void>;
  onOpenLearning?: () => void;
};
export const MemoryContext = createContext<MemoryProject | undefined>(
  undefined,
);
export const memoryChanged = "cocogem:memory-changed";

export const kinds = ["preference", "knowledge", "experience", "procedure"];
export const statuses = [
  "proposed",
  "active",
  "deferred",
  "suspended",
  "rejected",
  "revoked",
  "expired",
  "superseded",
];
export function label(key: string) {
  const labels: Record<string, string> = {
    preference: t("偏好", "Preference"),
    knowledge: t("知识", "Knowledge"),
    experience: t("经验", "Experience"),
    procedure: t("操作方法", "Procedure"),
    workspace: t("本项目", "This project"),
    member: t("指定成员", "One member"),
    user: t("跨项目", "Across projects"),
    proposed: t("待审核", "Pending review"),
    active: t("已生效", "Active"),
    deferred: t("已推迟", "Deferred"),
    suspended: t("已暂停", "Suspended"),
    rejected: t("已拒绝", "Rejected"),
    revoked: t("已撤回", "Revoked"),
    expired: t("已过期", "Expired"),
    superseded: t("已替换", "Replaced"),
    selected: t("已选中", "Selected"),
    presented: t("已提供", "Presented"),
    read: t("已读取", "Read"),
    applied: t("声明采用", "Reported use"),
    dismissed: t("明确忽略", "Dismissed"),
    unobserved: t("无回应", "No response"),
    outcome_linked: t("已关联结果", "Outcome linked"),
    observation: t("个案记录", "Observation"),
    inference: t("待核实的推断", "Unverified inference"),
    hypothesis: t("假设", "Hypothesis"),
    verified: t("已核验", "Verified"),
    auto: t("自动召回", "Automatic recall"),
    search: t("主动检索", "Search"),
    constraint: t("用户要求", "User requirement"),
    partial: t("部分摘录", "Partial excerpt"),
    irrelevant: t("不相关", "Irrelevant"),
    known: t("已有信息", "Already known"),
    conflict: t("内容冲突", "Conflict"),
    harmful: t("可能有害", "Potentially harmful"),
    answer: t("用于回复", "Answer"),
    action: t("用于行动", "Action"),
    handoff: t("用于交接", "Handoff"),
    delivery: t("用于交付", "Delivery"),
    succeeded: t("回复完成", "Reply completed"),
    failed: t("回复失败", "Reply failed"),
    unknown: t("未知", "Unknown"),
  };
  return Object.hasOwn(labels, key) ? labels[key] : key;
}

export function MemorySource({
  source,
}: {
  source: { source_thread_id?: string; source_message_id?: string };
}) {
  const project = useContext(MemoryContext);
  const { source_thread_id: thread, source_message_id: message } = source;
  if (!project || !thread || !message) return null;
  return (
    <a
      target="_blank"
      rel="noopener noreferrer"
      href={
        "/w/" +
        encodeURIComponent(project.workspace.id) +
        "/t/" +
        encodeURIComponent(thread) +
        "#message-" +
        encodeURIComponent(message)
      }
    >
      {t("查看原消息", "View original message")}
    </a>
  );
}

// A filter change unmounts the old reader, including its draft cursor and error.
export function MemoryRead<T>({
  load,
  children,
}: {
  load: () => Promise<T>;
  children: (data: T) => ReactNode;
}) {
  const [data, setData] = useState<T>();
  const [error, setError] = useState("");
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    let live = true;
    load()
      .then((result) => {
        if (live) setData(result);
      })
      .catch((err) => {
        if (live) setError(errorText(err));
      });
    return () => {
      live = false;
    };
  }, [load, attempt]);
  if (error)
    return (
      <div className={styles.row} role="alert">
        {error}
        <button
          type="button"
          onClick={() => {
            setError("");
            setAttempt((n) => n + 1);
          }}
        >
          {t("重试", "Retry")}
        </button>
      </div>
    );
  if (data === undefined)
    return <span role="status">{t("正在读取…", "Loading…")}</span>;
  return children(data);
}

export function useMemoryCommand() {
  const pending = useRef(false);
  const request = useRef<{ key: string; id: string } | undefined>(undefined);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [stale, setStale] = useState(false);
  async function send(
    key: unknown,
    command: (requestID: string) => Promise<MemoryEntry>,
    done: (result: MemoryEntry) => void,
  ) {
    if (pending.current || stale) return;
    pending.current = true;
    setBusy(true);
    setError("");
    try {
      // Keep drafts in memory. Only an identical retry can reuse this request.
      const signature = JSON.stringify(key);
      if (request.current?.key !== signature)
        request.current = { key: signature, id: crypto.randomUUID() };
      const result = await command(request.current.id);
      request.current = undefined;
      window.dispatchEvent(new Event(memoryChanged));
      done(result);
    } catch (err) {
      const changed =
        err instanceof APIError && [409, 412].includes(err.status);
      setStale(changed);
      setError(
        changed
          ? t(
              "记录已变化或发生冲突，请重新读取后再决定。",
              "The record changed or conflicts. Reload before deciding.",
            )
          : errorText(err),
      );
    } finally {
      pending.current = false;
      setBusy(false);
    }
  }
  return { busy, error, stale, send };
}
