import { useEffect, useState } from "react";

import portraitBlack from "../../assets/cats/portrait-black.png";
import portraitBritish from "../../assets/cats/portrait-british.png";
import portraitCalico from "../../assets/cats/portrait-calico.png";
import portraitMaine from "../../assets/cats/portrait-maine.png";
import portraitOrange from "../../assets/cats/portrait-orange.png";
import portraitRagdoll from "../../assets/cats/portrait-ragdoll.png";
import portraitSiamese from "../../assets/cats/portrait-siamese.png";
import portraitSilver from "../../assets/cats/portrait-silver.png";
import portraitTabby from "../../assets/cats/portrait-tabby.png";
import portraitTuxedo from "../../assets/cats/portrait-tuxedo.png";

import sheetBlack from "../../assets/cats/sheet-black.png";
import sheetBritish from "../../assets/cats/sheet-british.png";
import sheetCalico from "../../assets/cats/sheet-calico.png";
import sheetMaine from "../../assets/cats/sheet-maine.png";
import sheetOrange from "../../assets/cats/sheet-orange.png";
import sheetRagdoll from "../../assets/cats/sheet-ragdoll.png";
import sheetSiamese from "../../assets/cats/sheet-siamese.png";
import sheetSilver from "../../assets/cats/sheet-silver.png";
import sheetTabby from "../../assets/cats/sheet-tabby.png";
import sheetTuxedo from "../../assets/cats/sheet-tuxedo.png";

import {
  CAT_PRESETS,
  getCatPreset,
  type CatBreedId,
  type CatPreset,
} from "../../lib/cats";

const PORTRAIT_MAP = {
  ragdoll: portraitRagdoll,
  siamese: portraitSiamese,
  maine: portraitMaine,
  orange: portraitOrange,
  tabby: portraitTabby,
  tuxedo: portraitTuxedo,
  calico: portraitCalico,
  british: portraitBritish,
  silver: portraitSilver,
  black: portraitBlack,
} satisfies Record<CatBreedId, string>;

const SHEET_MAP = {
  ragdoll: sheetRagdoll,
  siamese: sheetSiamese,
  maine: sheetMaine,
  orange: sheetOrange,
  tabby: sheetTabby,
  tuxedo: sheetTuxedo,
  calico: sheetCalico,
  british: sheetBritish,
  silver: sheetSilver,
  black: sheetBlack,
} satisfies Record<CatBreedId, string>;

const SHEET_FRAME_COUNT = 15;
const SHEET_FRAME_PX = 144;
const SHEET_WIDTH_PX = SHEET_FRAME_COUNT * SHEET_FRAME_PX;

export type CatPose =
  | "walk"
  | "jump"
  | "work"
  | "board"
  | "alert"
  | "nap"
  | "play"
  | "happy";

interface PoseAnimation {
  readonly frames: readonly [number, ...number[]];
  readonly intervalMs: number;
  readonly idleIntervalMs?: number;
}

const POSE_ANIMATIONS = {
  walk: { frames: [0, 1, 2, 3], intervalMs: 140 },
  jump: { frames: [4], intervalMs: 0 },
  work: { frames: [5, 6], intervalMs: 280, idleIntervalMs: 620 },
  board: { frames: [7, 8], intervalMs: 460 },
  alert: { frames: [9], intervalMs: 0 },
  nap: { frames: [10, 11], intervalMs: 1350 },
  play: { frames: [12, 13], intervalMs: 320 },
  happy: { frames: [14], intervalMs: 0 },
} satisfies Record<CatPose, PoseAnimation>;

function resolveCatPreset(preset: CatPreset | string): CatPreset {
  return typeof preset === "string"
    ? (getCatPreset(preset) ?? CAT_PRESETS[0])
    : preset;
}

type ClockListener = (nowMs: number) => void;

const clockListeners = new Set<ClockListener>();
let clockRafId: number | null = null;

function tickClock(nowMs: number) {
  clockRafId = null;
  for (const listener of clockListeners) {
    listener(nowMs);
  }
  if (clockListeners.size > 0) {
    clockRafId = window.requestAnimationFrame(tickClock);
  }
}

function subscribeClock(listener: ClockListener): () => void {
  clockListeners.add(listener);
  if (clockRafId === null) {
    clockRafId = window.requestAnimationFrame(tickClock);
  }
  return () => {
    clockListeners.delete(listener);
    if (clockListeners.size === 0 && clockRafId !== null) {
      window.cancelAnimationFrame(clockRafId);
      clockRafId = null;
    }
  };
}

function poseIntervalMs(pose: CatPose, active: boolean): number {
  const anim: PoseAnimation = POSE_ANIMATIONS[pose];
  if (!active && anim.idleIntervalMs !== undefined) {
    return anim.idleIntervalMs;
  }
  return anim.intervalMs;
}

function usePoseFrameIndex(options: {
  pose: CatPose;
  active?: boolean;
  reducedMotion?: boolean;
  phaseOffsetMs?: number;
}): number {
  const {
    pose,
    active = true,
    reducedMotion = false,
    phaseOffsetMs = 0,
  } = options;
  const anim = POSE_ANIMATIONS[pose];
  const intervalMs = poseIntervalMs(pose, active);
  const animated = !reducedMotion && anim.frames.length > 1 && intervalMs > 0;
  const [state, setState] = useState<{ pose: CatPose; frame: number }>({
    pose,
    frame: anim.frames[0],
  });

  useEffect(() => {
    if (!animated) return;
    return subscribeClock((nowMs) => {
      const idx =
        Math.floor((nowMs + phaseOffsetMs) / intervalMs) % anim.frames.length;
      const nextFrame = anim.frames[idx] ?? anim.frames[0];
      setState((current) =>
        current.pose === pose && current.frame === nextFrame
          ? current
          : { pose, frame: nextFrame },
      );
    });
  }, [animated, anim, intervalMs, phaseOffsetMs, pose]);

  if (!animated || state.pose !== pose) {
    return anim.frames[0];
  }
  return state.frame;
}

export function CatPortrait({
  preset,
  size = 36,
  transparent = false,
  className,
}: {
  preset: CatPreset | string;
  size?: number;
  transparent?: boolean;
  className?: string;
}) {
  const cat = resolveCatPreset(preset);
  return (
    <img
      src={PORTRAIT_MAP[cat.id]}
      width={size}
      height={size}
      alt=""
      aria-hidden="true"
      draggable={false}
      className={className}
      style={{
        width: "100%",
        height: "100%",
        objectFit: "contain",
        imageRendering: "pixelated",
        background: transparent
          ? "transparent"
          : `var(--cat-avatar-bg-${cat.id}, ${cat.bg})`,
        borderRadius: "inherit",
        display: "block",
        transition: "background-color 240ms ease",
      }}
    />
  );
}

export function CatCharacter({
  preset,
  pose = "walk",
  flip = false,
  active = true,
  reducedMotion = false,
  phaseOffsetMs = 0,
  size = 92,
  className,
}: {
  preset: CatPreset;
  pose?: CatPose;
  flip?: boolean;
  active?: boolean;
  reducedMotion?: boolean;
  phaseOffsetMs?: number;
  size?: number | string;
  className?: string;
}) {
  const cat = preset;
  const frameIndex = usePoseFrameIndex({
    pose,
    active,
    reducedMotion,
    phaseOffsetMs,
  });

  return (
    <span
      className={className}
      data-pose={pose}
      data-frame={frameIndex}
      style={{
        position: "relative",
        display: "inline-block",
        width: size,
        height: size,
        overflow: "hidden",
        transform: flip ? "scaleX(-1)" : undefined,
      }}
    >
      <img
        src={SHEET_MAP[cat.id]}
        width={SHEET_WIDTH_PX}
        height={SHEET_FRAME_PX}
        alt=""
        aria-hidden="true"
        draggable={false}
        style={{
          display: "block",
          width: `${SHEET_FRAME_COUNT * 100}%`,
          height: "100%",
          maxWidth: "none",
          imageRendering: "pixelated",
          transform: `translateX(-${(frameIndex * 100) / SHEET_FRAME_COUNT}%)`,
        }}
      />
    </span>
  );
}
