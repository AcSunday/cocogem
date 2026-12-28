import type { CatBreedId } from "../../lib/cats";
import { applyCoat } from "./catCoat";
import { drawWalk, playSilhouettes, WALK_STEPS } from "./catGait";

export const CAT_FRAME_PX = 144;

const animations = {
  walk: { cells: [1], interval: 46 },
  jump: { cells: [4], interval: 0 },
  work: { cells: [5, 6], interval: 280 },
  board: { cells: [7, 8], interval: 460 },
  alert: { cells: [9], interval: 0 },
  nap: { cells: [10, 11], interval: 1350 },
  play: { cells: [12, 13], interval: 320 },
  happy: { cells: [14], interval: 0 },
} as const;
export type CatPose = keyof typeof animations;

export function frameAt(
  pose: CatPose,
  elapsedMs: number,
  active: boolean,
  reducedMotion: boolean,
) {
  const { cells, interval } = animations[pose];
  const duration = reducedMotion
    ? 0
    : pose === "work" && !active
      ? 620
      : interval;
  const tick = duration ? Math.floor(elapsedMs / duration) : 0;
  const step = pose === "walk" ? tick % WALK_STEPS : undefined;
  return {
    cell: cells[tick % cells.length],
    step,
    delay: duration ? duration - (elapsedMs % duration) : 0,
  };
}

export function mirrorPose(breed: CatBreedId, pose: CatPose, flip: boolean) {
  // A desk faces the camera from either seat. A curled cat is at rest.
  return flip && !(breed === "calico" && (pose === "work" || pose === "nap"));
}

function surface() {
  const canvas = document.createElement("canvas");
  canvas.width = canvas.height = CAT_FRAME_PX;
  const ctx = canvas.getContext("2d")!;
  ctx.imageSmoothingEnabled = false;
  return ctx;
}

// Cache only the cells and gait phases a breed actually visits. Canvas draws
// use an integral source rectangle so adjacent cells cannot bleed at fractional zoom.
export class CatFrames {
  private readonly frames = new Map<string, HTMLCanvasElement>();
  constructor(
    readonly sheet: HTMLImageElement,
    readonly breed: CatBreedId,
  ) {}

  get(cell: number, mirrored: boolean, step?: number): HTMLCanvasElement {
    const reverse = this.breed === "calico" && mirrored;
    const key = [cell, reverse, step].join("/");
    const cached = this.frames.get(key);
    if (cached) return cached;
    const ctx = surface();
    if (step !== undefined) {
      drawWalk(ctx, this.get(cell, mirrored), step);
    } else {
      const size = CAT_FRAME_PX;
      if (cell === 12 || cell === 13)
        ctx.clip(new Path2D(playSilhouettes[cell]));
      ctx.drawImage(this.sheet, cell * size, 0, size, size, 0, 0, size, size);
      applyCoat(ctx, this.breed, cell, reverse);
    }
    this.frames.set(key, ctx.canvas);
    return ctx.canvas;
  }
}
