import type {
  Artifact,
  Message,
  ProjectTaskView,
  Question,
  Run,
} from "../../api/client";
import { isEnglish, t } from "../../lib/i18n";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import styles from "../../styles/project.module.css";
import type {
  AcceptanceCandidate,
  AcceptanceCriterion,
} from "./TaskAcceptanceDialog";

const cx = scoped(base, controls, styles);

/**
 * The narrow task-delivery projection. It intentionally has no sources: the
 * detail page must not load a full ThreadView just to read deliveries.
 * Contract requested from the integrator as
 * `GET /api/v1/tasks/{id}/deliveries`.
 */
export type TaskDeliveryPage = {
  task_id: string;
  runs: Run[];
  artifacts: Artifact[];
  messages: Message[];
};

export type Snapshot = {
  view: ProjectTaskView;
  children: ProjectTaskView[];
  childQuestions: Record<string, Question[]>;
  questions: Question[];
  deliveries: TaskDeliveryPage;
};

/**
 * The acceptance form is frozen when it opens. A background poll can change
 * the goal digest, generation, revision or the legal candidate set; stale
 * judgements must never be submitted against the new basis.
 */
export type AcceptanceSession = {
  id: string;
  taskID: string;
  goal: string;
  revision: number;
  evaluationGeneration: number;
  digest: string;
  criteria: AcceptanceCriterion[];
  candidates: AcceptanceCandidate[];
};

export type BadgeTone =
  | "running"
  | "success"
  | "review"
  | "pending"
  | "failed"
  | "stopped"
  | "neutral";

const runStatusesZh: Record<string, { label: string; tone: BadgeTone }> = {
  queued: { label: "排队中", tone: "pending" },
  running: { label: "执行中", tone: "running" },
  canceling: { label: "正在停止", tone: "pending" },
  succeeded: { label: "已完成", tone: "success" },
  failed: { label: "失败", tone: "failed" },
  canceled: { label: "已停止", tone: "stopped" },
  interrupted: { label: "已中断", tone: "failed" },
  uncertain: { label: "待核实", tone: "pending" },
  yielded: { label: "已让出", tone: "pending" },
};

const runStatusesEn: Record<string, { label: string; tone: BadgeTone }> = {
  queued: { label: "Queued", tone: "pending" },
  running: { label: "Running", tone: "running" },
  canceling: { label: "Stopping", tone: "pending" },
  succeeded: { label: "Completed", tone: "success" },
  failed: { label: "Failed", tone: "failed" },
  canceled: { label: "Stopped", tone: "stopped" },
  interrupted: { label: "Interrupted", tone: "failed" },
  uncertain: { label: "Needs verification", tone: "pending" },
  yielded: { label: "Yielded", tone: "pending" },
};

export function runStatus(status = "") {
  const dict = isEnglish() ? runStatusesEn : runStatusesZh;
  return (
    dict[status] ?? {
      label: status || t("未知", "Unknown"),
      tone: "neutral",
    }
  );
}

export function phaseStatus(phase: string, tone: string, label: string) {
  const badge: BadgeTone =
    phase === "completed"
      ? "success"
      : phase === "canceled"
        ? "stopped"
        : phase === "review" || phase === "needs_revalidation"
          ? "review"
          : phase === "running"
            ? "running"
            : phase === "needs_answer"
              ? "pending"
              : phase === "needs_retry"
                ? tone === "failed"
                  ? "failed"
                  : "stopped"
                : phase === "paused"
                  ? "stopped"
                  : phase === "not_started"
                    ? "neutral"
                    : "pending";
  return { label, tone: badge };
}

export function StatusBadge({ label, tone }: { label: string; tone: BadgeTone }) {
  return (
    <span className={cx("task-badge", `task-badge-${tone}`)}>
      <span className={cx("task-badge-dot")} aria-hidden="true" />
      {label}
    </span>
  );
}

const resultLabelsZh: Record<string, string> = {
  passed: "通过",
  failed: "未通过",
  inconclusive: "无法确认",
  not_run: "未验证",
  not_applicable: "不适用",
};

const resultLabelsEn: Record<string, string> = {
  passed: "Passed",
  failed: "Failed",
  inconclusive: "Inconclusive",
  not_run: "Not verified",
  not_applicable: "Not applicable",
};

export const resultLabels: Record<string, string> = new Proxy(resultLabelsZh, {
  get(_target, prop: string) {
    const dict = isEnglish() ? resultLabelsEn : resultLabelsZh;
    return dict[prop];
  },
});

const producerLabelsZh: Record<string, string> = {
  human_confirmed: "人工确认",
  host_observed: "系统自动验证",
  member_reported: "成员报告",
};

const producerLabelsEn: Record<string, string> = {
  human_confirmed: "Human verified",
  host_observed: "System verified",
  member_reported: "Member reported",
};

export const producerLabels: Record<string, string> = new Proxy(
  producerLabelsZh,
  {
    get(_target, prop: string) {
      const dict = isEnglish() ? producerLabelsEn : producerLabelsZh;
      return dict[prop];
    },
  },
);

export const failureStatuses = new Set([
  "failed",
  "interrupted",
  "uncertain",
  "canceled",
  "yielded",
]);

let acceptanceSequence = 0;
export const nextAcceptanceID = () => `acceptance-${++acceptanceSequence}`;

export const artifactRef = (item: Artifact) =>
  `artifact:${item.id}@v${item.version}`;
export const messageRef = (item: Message) => `message:${item.id}`;

export function fileSize(bytes: number) {
  if (!bytes) return "";
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${Math.round(bytes / 1024)} KB`;
  return `${(bytes / 1024 / 1024).toFixed(1)} MB`;
}

export function deliveryCount(run?: Run) {
  return run?.delivery?.message_ids?.length ?? 0;
}
