import { useLayoutEffect, useRef } from "react";
import {
  CatFrames,
  CAT_FRAME_PX,
  frameAt,
  mirrorPose,
  type CatPose,
} from "./catFrames";
export type { CatPose } from "./catFrames";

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

const atlases = new Map<CatBreedId, CatFrames>();
function atlasFor(id: CatBreedId) {
  const cached = atlases.get(id);
  if (cached) return cached;
  const sheet = new Image();
  sheet.src = SHEET_MAP[id];
  const atlas = new CatFrames(sheet, id);
  atlases.set(id, atlas);
  return atlas;
}

function resolveCatPreset(preset: CatPreset | string): CatPreset {
  return typeof preset === "string"
    ? (getCatPreset(preset) ?? CAT_PRESETS[0])
    : preset;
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
  const canvas = useRef<HTMLCanvasElement>(null);
  const id = preset.id;
  const mirrored = mirrorPose(id, pose, flip);

  useLayoutEffect(() => {
    const node = canvas.current;
    if (!node) return;
    const atlas = atlasFor(id);
    let timer: number | undefined;

    // Only update the canvas at frame boundaries. Recheck the clock after
    // every tick so resuming a background tab never replays stale frames.
    function paint() {
      if (!node) return;
      const ctx = node.getContext("2d");
      if (!ctx) return;
      const { cell, step, delay } = frameAt(
        pose,
        performance.now() + phaseOffsetMs,
        active,
        reducedMotion,
      );
      const frame = atlas.get(cell, mirrored, step);
      ctx.clearRect(0, 0, CAT_FRAME_PX, CAT_FRAME_PX);
      ctx.drawImage(frame, 0, 0);
      node.dataset.frame = String(step ?? cell);
      if (delay) timer = window.setTimeout(paint, Math.ceil(delay));
    }
    if (atlas.sheet.complete && atlas.sheet.naturalWidth) paint();
    else atlas.sheet.addEventListener("load", paint, { once: true });
    return () => {
      atlas.sheet.removeEventListener("load", paint);
      window.clearTimeout(timer);
    };
  }, [id, pose, active, reducedMotion, phaseOffsetMs, mirrored]);

  return (
    <canvas
      ref={canvas}
      className={className}
      data-pose={pose}
      data-breed={id}
      aria-hidden="true"
      width={CAT_FRAME_PX}
      height={CAT_FRAME_PX}
      style={{
        display: "block",
        width: size,
        height: size,
        imageRendering: "pixelated",
        transform: mirrored ? "scaleX(-1)" : undefined,
      }}
    />
  );
}
