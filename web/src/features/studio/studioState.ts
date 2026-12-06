import { t } from "../../lib/i18n";
import type { CatPose } from "./CatSprite";
import type { PixelSpriteName } from "./PixelSprite";

export type StateKind = "active" | "warn" | "error" | "done" | "idle";

export type StateTone =
  | "coral"
  | "teal"
  | "blue"
  | "amber"
  | "red"
  | "green"
  | "idle";

export type WorkStationKey =
  | "gate"
  | "whiteboard"
  | "coding"
  | "research"
  | "review";

type StudioAgentState =
  | "planning"
  | "researching"
  | "coding"
  | "reviewing"
  | "waiting_permission"
  | "failed"
  | "completed"
  | "idle";

export interface ActivityIndicator {
  readonly sprites: readonly PixelSpriteName[];
  readonly label: string;
}

interface StudioStateMeta {
  readonly kind: StateKind;
  readonly tone: StateTone;
  readonly fallbackStation: WorkStationKey;
  readonly label: () => string;
  readonly activity?: () => ActivityIndicator;
}

const IDLE_STATE_META: StudioStateMeta = {
  kind: "idle",
  tone: "idle",
  fallbackStation: "coding",
  label: () => t("待机", "Idle"),
};

const STUDIO_STATE_META: Readonly<Record<StudioAgentState, StudioStateMeta>> = {
  planning: {
    kind: "active",
    tone: "coral",
    fallbackStation: "whiteboard",
    label: () => t("规划中", "Planning"),
    activity: () => ({ sprites: ["think"], label: t("拆解目标", "Planning") }),
  },
  researching: {
    kind: "active",
    tone: "teal",
    fallbackStation: "research",
    label: () => t("研究中", "Researching"),
    activity: () => ({
      sprites: ["loupe"],
      label: t("查资料", "Researching"),
    }),
  },
  coding: {
    kind: "active",
    tone: "teal",
    fallbackStation: "coding",
    label: () => t("开发中", "Coding"),
    activity: () => ({ sprites: ["code"], label: t("写代码", "Coding") }),
  },
  reviewing: {
    kind: "active",
    tone: "blue",
    fallbackStation: "review",
    label: () => t("复核中", "Reviewing"),
    activity: () => ({ sprites: ["loupe"], label: t("审 Diff", "Reviewing") }),
  },
  waiting_permission: {
    kind: "warn",
    tone: "amber",
    fallbackStation: "gate",
    label: () => t("待审批", "Approval"),
    activity: () => ({
      sprites: ["key", "alert"],
      label: t("待审批", "Approval"),
    }),
  },
  failed: {
    kind: "error",
    tone: "red",
    fallbackStation: "coding",
    label: () => t("需处理", "Needs attention"),
    activity: () => ({ sprites: ["alert"], label: t("遇到问题", "Blocked") }),
  },
  completed: {
    kind: "done",
    tone: "green",
    fallbackStation: "coding",
    label: () => t("已交付", "Delivered"),
    activity: () => ({ sprites: ["check"], label: t("已交付", "Delivered") }),
  },
  idle: IDLE_STATE_META,
};

function stateMeta(state: string): StudioStateMeta {
  return (
    STUDIO_STATE_META[state as StudioAgentState] ?? IDLE_STATE_META
  );
}

export function stateKind(state: string): StateKind {
  return stateMeta(state).kind;
}

export function stateTone(state: string): StateTone {
  return stateMeta(state).tone;
}

export function stateLabel(state: string): string {
  return stateMeta(state).label();
}

export function isWorkingState(state: string): boolean {
  const kind = stateKind(state);
  return kind !== "idle" && kind !== "done";
}

export function workStationKeyFor(
  state: string,
  station: string,
): WorkStationKey {
  switch (station) {
    case "gate":
    case "whiteboard":
    case "coding":
    case "research":
    case "review":
      return station;
    default:
      return stateMeta(state).fallbackStation;
  }
}

export function activityIndicator(
  state: string,
  moving: boolean,
): ActivityIndicator | undefined {
  if (moving) return undefined;
  return stateMeta(state).activity?.();
}

export function poseDescription(pose?: CatPose): string {
  switch (pose) {
    case "work":
      return t("坐在工位上", "At the desk");
    case "board":
      return t("在白板前画架构图", "Sketching at the whiteboard");
    case "alert":
      return t("守在门禁柜台前等待审批", "Waiting attentively at the gate counter");
    case "nap":
      return t("蜷成一团打盹中", "Curled up taking a nap");
    case "play":
      return t("在地板上拨毛线球", "Playing with a yarn ball");
    case "happy":
      return t("开心地呼噜呼噜中", "Purring happily");
    case "jump":
      return t("轻巧地跃上跃下", "Hopping gracefully");
    case "walk":
    case undefined:
      return t("正在研发室溜达", "Strolling around the studio");
    default: {
      const _exhaustive: never = pose;
      return _exhaustive;
    }
  }
}
