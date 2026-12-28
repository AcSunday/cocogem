// The source art is a 144px square with the contact line at y=134.
// The planted half of the stride runs backwards relative to the torso.
const stride = [
  { reach: 15, lift: 1 },
  { reach: 8, lift: 0 },
  { reach: 0, lift: 0 },
  { reach: -9, lift: 0 },
  { reach: -15, lift: 3 },
  { reach: -8, lift: 8 },
  { reach: 3, lift: 10 },
  { reach: 12, lift: 6 },
] as const;

export const WALK_STEPS = stride.length;

export function gaitAt(step: number) {
  const paw = (offset: number) => stride[(step + offset) % WALK_STEPS];
  return {
    farHind: paw(1),
    farFore: paw(4),
    nearHind: paw(5),
    nearFore: paw(0),
    bob: [0, -1, -2, -1][step % 4],
  };
}

// Frame 1 has both near paws planted. Reuse their actual fur and toe outlines
// for the far pair. Neither the original feet nor the long reaching arm from
// the other walking cells is part of the torso.
const torso = "M0 0H144V102L104 111L89 114L70 116L57 113L42 109L0 102Z";
const hind =
  "M34 94L53 91L61 98L60 109L55 116L55 119L61 127L62 139H31L32 118L42 110Z";
const fore =
  "M74 94L90 92L95 105L95 116L101 125L104 132L102 139H86L82 124L77 115Z";

export function drawWalk(
  ctx: CanvasRenderingContext2D,
  source: HTMLCanvasElement,
  step: number,
) {
  const gait = gaitAt(step);
  const leg = (front: boolean, far: boolean, paw: (typeof stride)[number]) => {
    const pivot = front ? 85 : 48;
    const anchor = front ? 97 : 102;
    const length = 132 - anchor;
    const angle = Math.atan2(paw.reach, length - paw.lift);
    ctx.save();
    ctx.translate(pivot + (far ? 12 : 0), anchor + gait.bob - (far ? 4 : 0));
    ctx.rotate(-angle);
    ctx.scale(1, (length - gait.bob - paw.lift) / (Math.cos(angle) * length));
    ctx.translate(-pivot, -anchor);
    ctx.clip(new Path2D(front ? fore : hind));
    ctx.drawImage(source, 0, 0);
    ctx.restore();
  };

  leg(false, true, gait.farHind);
  leg(true, true, gait.farFore);
  ctx.globalCompositeOperation = "source-atop";
  ctx.fillStyle = "rgba(32,19,30,.32)";
  ctx.fillRect(0, 0, source.width, source.height);
  ctx.globalCompositeOperation = "source-over";

  ctx.save();
  ctx.translate(0, gait.bob);
  ctx.clip(new Path2D(torso));
  ctx.drawImage(source, 0, 0);
  ctx.restore();
  leg(false, false, gait.nearHind);
  leg(true, false, gait.nearFore);
}

// Both swat cells also contain the lower end of the raised limb on the floor.
// Follow the underside of the reaching arm and the outline of the supporting paw.
export const playSilhouettes = {
  12: "M0 0H144V105L119 107L106 112L97 116L92 118L102 128L104 144H0Z",
  13: "M0 0H144V104L115 106L102 112L88 118L97 128L101 144H0Z",
} as const;
