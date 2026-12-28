import { useCallback, useEffect, useRef, useState } from "react";
import {
  APIError,
  getSettings,
  isConflict,
  patchSettings,
  type PRDeliveryPolicy,
  type Settings,
  type SettingsInput,
} from "../../api/client";
import { t } from "../../lib/i18n";

/**
 * The global permission choice is one server-owned value. Composer and
 * Settings → 权限 both read `Settings.execution_mode` from this hook and both
 * write it through a field-merge `PATCH /api/v1/settings` with `If-Match`.
 *
 * Cross-window sync never trusts a broadcast as the truth: it only says "the
 * revision moved, read again". The server stays authoritative, so a late
 * broadcast can never resurrect an older permission value.
 */
export const SETTINGS_CHANNEL = "cocogem-settings";
// Leave room for the request and render inside the two-second cross-window bound.
const VISIBLE_REFRESH_MS = 1000;

export type PatchSettingsOptions = {
  retry?: boolean;
  /**
   * Snapshot from which a form draft started. When provided, background
   * refreshes that already advanced `latest.current` are checked for
   * same-field conflicts before submitting a PATCH.
   */
  base?: Settings;
  /**
   * Canonical built-in skill ID list so `null` ("all enabled") and an explicit
   * full list compare as equivalent in conflict checks.
   */
  allSkillIDs?: readonly string[];
};

export type SettingsState = {
  settings?: Settings;
  /** True until the first read lands (or fails). */
  loading: boolean;
  /** Last real error from a background re-read or a save. */
  error: string;
  /** Replace the whole record, e.g. after a settings PATCH returned one. */
  apply: (value: Settings) => void;
  /** Read the server value again. Rejects only on a hard failure. */
  refresh: () => Promise<Settings | undefined>;
  /**
   * Field-merge save against the freshest revision this hook knows. Only the
   * given fields are sent, so saving collaboration never overwrites the
   * permission and saving the permission never clears collaboration defaults.
   * A concurrent editor wins: on 409 the hook re-reads and retries once with the
   * newest revision because the patch carries no other page's fields.
   */
  patch: (
    input: SettingsInput,
    options?: PatchSettingsOptions,
  ) => Promise<Settings>;
};

/** A real conflict the caller must resolve by re-reading, not by retrying. */
export class SettingsConflictError extends Error {
  readonly latest?: Settings;
  constructor(message: string, latest?: Settings) {
    super(message);
    this.name = "SettingsConflictError";
    this.latest = latest;
  }
}

export function normalizeSkillIDsKey(
  ids?: string[] | null,
  allSkillIDs?: readonly string[],
): string {
  if (ids == null) return "__all__";
  const unique = [...new Set(ids)].sort();
  if (allSkillIDs && allSkillIDs.length > 0) {
    const canonicalAll = [...new Set(allSkillIDs)].sort();
    if (
      unique.length === canonicalAll.length &&
      unique.every((id, index) => id === canonicalAll[index])
    ) {
      return "__all__";
    }
  }
  return JSON.stringify(unique);
}

/** True when the fields this patch writes already differ from the base. */
function sameFieldChanged(
  input: SettingsInput,
  fresh: Settings,
  base: Settings | undefined,
  allSkillIDs?: readonly string[],
): boolean {
  if (input.execution_mode && base) {
    const decided = fresh.execution_mode ?? "workspace_autonomous";
    if (decided !== (base.execution_mode ?? "workspace_autonomous"))
      return true;
  }
  if (
    input.collaboration_budget &&
    base?.collaboration_budget &&
    fresh.collaboration_budget &&
    JSON.stringify(fresh.collaboration_budget) !==
      JSON.stringify(base.collaboration_budget)
  )
    return true;
  if (
    input.runtime_policy &&
    base?.runtime_policy &&
    fresh.runtime_policy &&
    JSON.stringify(fresh.runtime_policy) !== JSON.stringify(base.runtime_policy)
  )
    return true;
  if (
    input.retention_days !== undefined &&
    base &&
    fresh.retention_days !== base.retention_days
  )
    return true;
  if (
    input.default_coordinator_id !== undefined &&
    base &&
    (fresh.default_coordinator_id ?? "") !== (base.default_coordinator_id ?? "")
  )
    return true;
  if (
    input.auto_apply_on_accept !== undefined &&
    base &&
    (fresh.auto_apply_on_accept ?? true) !== (base.auto_apply_on_accept ?? true)
  )
    return true;
  if (
    input.auto_commit_on_accept !== undefined &&
    base &&
    (fresh.auto_commit_on_accept ?? true) !==
      (base.auto_commit_on_accept ?? true)
  )
    return true;
  if (
    input.delivery_automation !== undefined &&
    base &&
    JSON.stringify(fresh.delivery_automation) !==
      JSON.stringify(base.delivery_automation)
  )
    return true;
  if (
    input.pr_delivery_policy &&
    base &&
    JSON.stringify(normalizePRDeliveryPolicy(fresh.pr_delivery_policy)) !==
      JSON.stringify(normalizePRDeliveryPolicy(base.pr_delivery_policy))
  )
    return true;
  if (
    input.skill_ids !== undefined &&
    base &&
    normalizeSkillIDsKey(fresh.skill_ids, allSkillIDs) !==
      normalizeSkillIDsKey(base.skill_ids, allSkillIDs)
  )
    return true;
  return false;
}

function broadcast(revision: number) {
  try {
    window.localStorage.setItem(
      SETTINGS_CHANNEL,
      JSON.stringify({ revision, at: Date.now() }),
    );
  } catch {
    // Quota/privacy failures fall back to focus/visibility re-reads.
  }
  try {
    const channel =
      typeof BroadcastChannel === "function"
        ? new BroadcastChannel(SETTINGS_CHANNEL)
        : undefined;
    if (!channel) return;
    channel.postMessage({ revision });
    channel.close();
  } catch {
    // A browser without BroadcastChannel still gets the storage event.
  }
}

export function useGlobalSettings(
  initial?: Settings,
  options: { enabled?: boolean } = {},
): SettingsState {
  const enabled = options.enabled !== false;
  const [settings, setSettings] = useState<Settings | undefined>(initial);
  const [loading, setLoading] = useState(!initial);
  const [error, setError] = useState("");
  const latest = useRef<Settings | undefined>(initial);
  const generation = useRef(0);
  const saving = useRef(0);
  // Every write goes through the monotonic guard, including a save result: a
  // PATCH that was held while another window saved a higher revision must not
  // roll the visible state back to its older response.
  const set = useCallback((value: Settings): Settings => {
    // An older revision never replaces a newer one; otherwise (equal or newer)
    // the incoming record becomes the visible state.
    if (latest.current && value.revision < latest.current.revision)
      return latest.current;
    latest.current = value;
    setSettings(value);
    return value;
  }, []);

  const refreshRef = useRef<() => Promise<Settings | undefined>>(
    async () => undefined,
  );
  const refresh = useCallback(async () => {
    const mine = ++generation.current;
    try {
      const value = await getSettings();
      if (mine !== generation.current) return latest.current;
      // Monotonic revision, regardless of whether a save is in flight: any
      // read older than the current state is discarded.
      if (latest.current && value.revision <= latest.current.revision) {
        setLoading(false);
        return latest.current;
      }
      setError("");
      set(value);
      return value;
    } catch (failure) {
      if (mine === generation.current) {
        setError(failure instanceof Error ? failure.message : String(failure));
      }
      throw failure;
    } finally {
      if (mine === generation.current) setLoading(false);
    }
  }, [set]);
  refreshRef.current = refresh;

  const patch = useCallback(
    async (input: SettingsInput, options: PatchSettingsOptions = {}) => {
      // Writing invalidates every read that started before it, so a stale GET
      // can never land after the save and roll the state backward.
      generation.current++;
      const attempt = async (
        record: Settings | undefined,
      ): Promise<Settings> => {
        saving.current++;
        try {
          const saved = await patchSettings(input, record?.revision ?? 0);
          // The response only replaces state if it is not older than what is
          // already shown; the caller still receives the server's own result.
          generation.current++;
          set(saved);
          broadcast(saved.revision);
          return saved;
        } finally {
          saving.current = Math.max(0, saving.current - 1);
        }
      };
      const current = latest.current;
      const draftBase = options.base ?? current;
      // If a background refresh already moved `latest.current` past the draft's
      // starting snapshot, check whether the same field changed before issuing
      // a PATCH against the newer revision (which would silently overwrite the
      // other window's save).
      if (
        options.base &&
        current &&
        current.revision > options.base.revision &&
        sameFieldChanged(input, current, options.base, options.allSkillIDs)
      ) {
        throw new SettingsConflictError(
          "other window changed the same setting; reload to keep its newer choice",
          current,
        );
      }
      try {
        return await attempt(current ?? draftBase);
      } catch (failure) {
        const revisionConflict =
          isConflict(failure) ||
          (failure instanceof APIError && failure.status === 412);
        if (!revisionConflict || options.retry === false) throw failure;
        // CAS rejected this patch. Re-read to see what actually changed.
        const fresh = await refreshRef.current();
        const next = fresh ?? latest.current;
        if (!next) throw failure;
        // Same-field conflict: another window changed the field this patch
        // would write. Retrying would silently overwrite a newer user choice,
        // so surface it and let the caller decide (the UI re-reads and stops).
        if (sameFieldChanged(input, next, draftBase, options.allSkillIDs)) {
          throw new SettingsConflictError(
            "other window changed the same setting; reload to keep its newer choice",
            next,
          );
        }
        // Only non-conflicting fields (roles, retention, budget) are merged.
        return attempt(next);
      }
    },
    [set],
  );

  const apply = useCallback(
    (value: Settings) => {
      // Monotonic: a lower revision (a late read or a delayed caller) never
      // replaces a newer saved state.
      if (latest.current && value.revision <= latest.current.revision) return;
      generation.current++;
      set(value);
    },
    [set],
  );

  useEffect(() => {
    if (!enabled) return;
    let canceled = false;
    void refresh().catch(() => {
      if (!canceled) setLoading(false);
    });
    return () => {
      canceled = true;
    };
  }, [enabled, refresh]);

  useEffect(() => {
    if (!enabled) return;
    const maybe = (revision: number | undefined) => {
      const current = latest.current?.revision;
      if (revision && current !== undefined && revision <= current) return;
      void refresh().catch(() => {});
    };
    const onStorage = (event: StorageEvent) => {
      if (event.key !== SETTINGS_CHANNEL || !event.newValue) return;
      try {
        const value = JSON.parse(event.newValue) as { revision?: number };
        maybe(typeof value.revision === "number" ? value.revision : undefined);
      } catch {
        void refresh().catch(() => {});
      }
    };
    const onMessage = (event: MessageEvent) => {
      const revision =
        event.data && typeof event.data === "object"
          ? (event.data as { revision?: number }).revision
          : undefined;
      maybe(typeof revision === "number" ? revision : undefined);
    };
    // Both transports are used on purpose: the storage event fires in other
    // windows without support for BroadcastChannel, and the channel is the
    // faster path where it exists. Duplicate reads coalesce in the generation
    // guard above.
    let channel: BroadcastChannel | undefined;
    try {
      channel =
        typeof BroadcastChannel === "function"
          ? new BroadcastChannel(SETTINGS_CHANNEL)
          : undefined;
      channel?.addEventListener("message", onMessage as EventListener);
    } catch {
      channel = undefined;
    }
    // The guaranteed path: any focus or visible state re-reads the server, so
    // two visible windows converge within the bounded interval even when
    // neither broadcast transport fires.
    const onFocus = () => maybe(undefined);
    const onVisibility = () => {
      if (document.visibilityState === "visible") maybe(undefined);
    };
    let polling = false;
    const timer = window.setInterval(() => {
      if (document.visibilityState !== "visible" || polling) return;
      polling = true;
      void refresh()
        .catch(() => {})
        .finally(() => {
          polling = false;
        });
    }, VISIBLE_REFRESH_MS);
    window.addEventListener("storage", onStorage);
    window.addEventListener("focus", onFocus);
    document.addEventListener("visibilitychange", onVisibility);
    return () => {
      window.clearInterval(timer);
      window.removeEventListener("storage", onStorage);
      window.removeEventListener("focus", onFocus);
      document.removeEventListener("visibilitychange", onVisibility);
      channel?.removeEventListener("message", onMessage as EventListener);
      channel?.close();
    };
  }, [enabled, refresh]);

  return { settings, loading, error, apply, refresh, patch };
}

export const executionModes = [
  {
    value: "workspace_autonomous",
    get label() {
      return t("沙箱自主", "Sandboxed");
    },
    get summary() {
      return t(
        "项目内自动执行，越界或外发操作时再确认",
        "Auto-run inside project; prompt only outside",
      );
    },
    get description() {
      return t(
        "在当前项目隔离目录、临时目录（/tmp）与本地环境内自动读写文件、运行测试和命令，无需反复确认。钥匙串与私钥等高敏凭据默认受保护；访问项目外目录、推送代码（git push）或发布到外部时再向你申请。",
        "Automatically read/write files, run tests, and execute commands inside the isolated project worktree, /tmp, and local toolchain without repeated prompts. Sensitive credentials (keychains, private keys) are blocked by default; prompts appear only when accessing outside directories, running git push, or publishing externally.",
      );
    },
  },
  {
    value: "full_access",
    get label() {
      return t("完全访问", "Full access");
    },
    get summary() {
      return t(
        "使用本机 CLI 完整能力，无沙箱隔离",
        "Full local CLI capabilities without sandbox",
      );
    },
    get description() {
      return t(
        "直接使用本机 CLI 的完整能力，可按任务需要读写本机任意文件、执行命令并访问网络（无沙箱隔离）。「仅规划」与多人并行盲答的只读限制依然生效。",
        "Uses the local CLI's full capabilities to read/write local files, run commands, and access the network without sandbox isolation. Read-only limits for Plan-only mode and parallel blind passes still apply.",
      );
    },
  },
] as const;

export type ExecutionMode = (typeof executionModes)[number]["value"];

/** Defense in depth for a legacy or partial record. */
export function executionModeOf(settings?: Settings): ExecutionMode {
  // A legacy controlled/project_autonomous record is the same autonomous tier
  // today; it is never silently promoted to full access.
  return settings?.execution_mode === "full_access"
    ? "full_access"
    : "workspace_autonomous";
}

export const BUDGET_POLICY_VERSION = 2;
export const RUNTIME_POLICY_VERSION = 1;

export const defaultPRDeliveryPolicy: PRDeliveryPolicy = {
  auto_push_on_qa_pass: false,
  pr_draft: true,
  on_accept_action: "mark_complete_only",
  merge_strategy: "squash",
};

export function normalizePRDeliveryPolicy(
  policy?: Partial<PRDeliveryPolicy> | null,
): PRDeliveryPolicy {
  const onAccept =
    policy?.on_accept_action === "merge_pr" ? "merge_pr" : "mark_complete_only";
  const strategy =
    policy?.merge_strategy === "merge" || policy?.merge_strategy === "rebase"
      ? policy.merge_strategy
      : "squash";
  return {
    auto_push_on_qa_pass:
      typeof policy?.auto_push_on_qa_pass === "boolean"
        ? policy.auto_push_on_qa_pass
        : defaultPRDeliveryPolicy.auto_push_on_qa_pass,
    pr_draft:
      typeof policy?.pr_draft === "boolean"
        ? policy.pr_draft
        : defaultPRDeliveryPolicy.pr_draft,
    on_accept_action: onAccept,
    merge_strategy: strategy,
  };
}

export const defaultBudgetPolicy = {
  rework_rounds: 2,
  max_handoffs: 80,
  auto_continuations: 150,
  parallel_branches: 8,
  writer_branches: 4,
  fix_rounds: 8,
  no_progress_failures: 4,
} as const;

export type BudgetFieldKey = keyof typeof defaultBudgetPolicy;

export const budgetSliderDefaultMax: Record<BudgetFieldKey, number> = {
  rework_rounds: 20,
  max_handoffs: 200,
  auto_continuations: 300,
  parallel_branches: 24,
  writer_branches: 12,
  fix_rounds: 30,
  no_progress_failures: 16,
};

export type BudgetFieldConfig = {
  group: "single_run" | "long_task";
  allowUnlimited: boolean;
  min: number;
  max: number;
};

export const budgetFieldConfigs: Record<BudgetFieldKey, BudgetFieldConfig> = {
  rework_rounds: {
    group: "single_run",
    allowUnlimited: true,
    min: 1,
    max: 100,
  },
  max_handoffs: {
    group: "single_run",
    allowUnlimited: true,
    min: 1,
    max: 500,
  },
  auto_continuations: {
    group: "long_task",
    allowUnlimited: true,
    min: 1,
    max: 10000,
  },
  parallel_branches: {
    group: "long_task",
    allowUnlimited: false,
    min: 1,
    max: 64,
  },
  writer_branches: {
    group: "long_task",
    allowUnlimited: false,
    min: 1,
    max: 64,
  },
  fix_rounds: {
    group: "long_task",
    allowUnlimited: true,
    min: 1,
    max: 1000,
  },
  no_progress_failures: {
    group: "long_task",
    allowUnlimited: true,
    min: 1,
    max: 1000,
  },
};

export type BudgetPolicyFormValue = {
  policy_version?: number;
  rework_rounds: number;
  max_handoffs: number;
  auto_continuations: number;
  parallel_branches: number;
  writer_branches: number;
  fix_rounds: number;
  no_progress_failures: number;
};

export function normalizeBudgetPolicy(
  policy?: Partial<BudgetPolicyFormValue>,
): BudgetPolicyFormValue {
  const version = policy?.policy_version ?? 0;
  const pick = (key: BudgetFieldKey): number => {
    const raw = policy?.[key];
    if (typeof raw !== "number" || Number.isNaN(raw)) {
      return defaultBudgetPolicy[key];
    }
    if (raw === 0) {
      if (
        version >= BUDGET_POLICY_VERSION &&
        budgetFieldConfigs[key].allowUnlimited
      ) {
        return 0;
      }
      return defaultBudgetPolicy[key];
    }
    return raw;
  };
  return {
    policy_version: BUDGET_POLICY_VERSION,
    rework_rounds: pick("rework_rounds"),
    max_handoffs: pick("max_handoffs"),
    auto_continuations: pick("auto_continuations"),
    parallel_branches: pick("parallel_branches"),
    writer_branches: pick("writer_branches"),
    fix_rounds: pick("fix_rounds"),
    no_progress_failures: pick("no_progress_failures"),
  };
}

export function isBudgetPolicyValid(value: BudgetPolicyFormValue): boolean {
  if (value.writer_branches > value.parallel_branches) return false;
  for (const key of Object.keys(budgetFieldConfigs) as BudgetFieldKey[]) {
    const cfg = budgetFieldConfigs[key];
    const v = value[key];
    if (!Number.isInteger(v)) return false;
    if (v === 0) {
      if (!cfg.allowUnlimited) return false;
      continue;
    }
    if (v < cfg.min || v > cfg.max) return false;
  }
  return true;
}

export const defaultRuntimePolicy = {
  policy_version: RUNTIME_POLICY_VERSION,
  max_parallel_runs: 8,
  transient_retry_limit: 5,
  first_response_timeout_seconds: 600,
  stall_timeout_seconds: 900,
  stall_action: "warn" as "warn" | "stop",
  run_timeout_seconds: 0,
  step_timeout_seconds: 0,
  history_messages: 256,
  history_tokens: 120000,
};

export type RuntimePolicyFormValue = {
  policy_version?: number;
  max_parallel_runs: number;
  transient_retry_limit: number;
  first_response_timeout_seconds: number;
  stall_timeout_seconds: number;
  stall_action: "warn" | "stop";
  run_timeout_seconds: number;
  step_timeout_seconds: number;
  history_messages: number;
  history_tokens: number;
};

export function normalizeRuntimePolicy(
  policy?: Partial<
    Omit<RuntimePolicyFormValue, "stall_action"> & { stall_action?: string }
  >,
): RuntimePolicyFormValue {
  const num = (value: number | undefined, fallback: number) =>
    typeof value === "number" && !Number.isNaN(value) ? value : fallback;
  return {
    policy_version: RUNTIME_POLICY_VERSION,
    max_parallel_runs: num(
      policy?.max_parallel_runs,
      defaultRuntimePolicy.max_parallel_runs,
    ),
    transient_retry_limit: num(
      policy?.transient_retry_limit,
      defaultRuntimePolicy.transient_retry_limit,
    ),
    first_response_timeout_seconds: num(
      policy?.first_response_timeout_seconds,
      defaultRuntimePolicy.first_response_timeout_seconds,
    ),
    stall_timeout_seconds: num(
      policy?.stall_timeout_seconds,
      defaultRuntimePolicy.stall_timeout_seconds,
    ),
    stall_action: policy?.stall_action === "stop" ? "stop" : "warn",
    run_timeout_seconds: num(
      policy?.run_timeout_seconds,
      defaultRuntimePolicy.run_timeout_seconds,
    ),
    step_timeout_seconds: num(
      policy?.step_timeout_seconds,
      defaultRuntimePolicy.step_timeout_seconds,
    ),
    history_messages: num(
      policy?.history_messages,
      defaultRuntimePolicy.history_messages,
    ),
    history_tokens: num(
      policy?.history_tokens,
      defaultRuntimePolicy.history_tokens,
    ),
  };
}

export function isRuntimePolicyValid(value: RuntimePolicyFormValue): boolean {
  const inRange = (v: number, min: number, max: number, allowZero = false) =>
    Number.isInteger(v) && ((allowZero && v === 0) || (v >= min && v <= max));
  return (
    inRange(value.max_parallel_runs, 1, 32) &&
    inRange(value.transient_retry_limit, 0, 20) &&
    inRange(value.first_response_timeout_seconds, 10, 86400, true) &&
    inRange(value.stall_timeout_seconds, 30, 86400, true) &&
    (value.stall_action === "warn" || value.stall_action === "stop") &&
    inRange(value.run_timeout_seconds, 60, 604800, true) &&
    inRange(value.step_timeout_seconds, 30, 604800, true) &&
    inRange(value.history_messages, 1, 2000) &&
    inRange(value.history_tokens, 1024, 2000000)
  );
}

function defineBudgetField<K extends BudgetFieldKey>(
  key: K,
  label: () => string,
  unit: () => string,
  description: () => string,
): readonly [K, string, string, string] {
  const tuple = [key, "", "", ""] as [K, string, string, string];
  Object.defineProperties(tuple, {
    1: { get: label, enumerable: true },
    2: { get: unit, enumerable: true },
    3: { get: description, enumerable: true },
  });
  return tuple;
}

export const budgetFields = [
  defineBudgetField(
    "rework_rounds",
    () => t("评审打回返工轮数", "Review rework rounds"),
    () => t("轮", "rounds"),
    () =>
      t(
        "单轮协作中同一复核者对同一作者最多打回修改的轮数；设为不限制则由成员自主收敛。",
        "Maximum rounds a reviewer can request changes from the same author in one run; set unlimited to let members converge freely.",
      ),
  ),
  defineBudgetField(
    "max_handoffs",
    () => t("单轮协作交接总数", "Handoffs per run"),
    () => t("次", "handoffs"),
    () =>
      t(
        "单轮协作内成员间委派与接力的总次数上限（不再硬性限制嵌套深度与总步骤数）。",
        "Total delegate and relay handoffs allowed in a single run (nested depth and step count are no longer capped).",
      ),
  ),
  defineBudgetField(
    "auto_continuations",
    () => t("自动续办次数", "Auto-continuations"),
    () => t("次", "runs"),
    () =>
      t(
        "启动后自动继续推进的次数上限（与子任务共用）。",
        "Maximum automatic follow-up runs after you start a task (shared with subtasks).",
      ),
  ),
  defineBudgetField(
    "parallel_branches",
    () => t("同时推进的分支", "Parallel branches"),
    () => t("个", "branches"),
    () =>
      t(
        "最多同时并行推进的分支数（排队和等待不占用名额）。",
        "Maximum branches running in parallel (queued or waiting tasks do not use a slot).",
      ),
  ),
  defineBudgetField(
    "writer_branches",
    () => t("同时修改代码的分支", "Concurrent code-writing branches"),
    () => t("个", "branches"),
    () =>
      t(
        "可同时修改代码的分支数（包含在并行分支总数内）。",
        "Branches allowed to modify files at the same time (counted within parallel branches).",
      ),
  ),
  defineBudgetField(
    "fix_rounds",
    () => t("同一问题自动修复轮数", "Auto-fix rounds per issue"),
    () => t("轮", "rounds"),
    () =>
      t(
        "同一问题最多自动尝试修复并复验的轮数。",
        "Maximum automatic fix-and-recheck rounds for the same issue.",
      ),
  ),
  defineBudgetField(
    "no_progress_failures",
    () => t("连续无进展失败次数", "Consecutive no-progress failures"),
    () => t("次", "times"),
    () =>
      t(
        "单个分支连续失败且无新进展时自动暂停的阈值。",
        "Pauses a branch when it fails this many times in a row without new progress.",
      ),
  ),
] as const;
