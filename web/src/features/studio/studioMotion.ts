import type { CatPose } from "./CatSprite";
import type { Point, Spot } from "./studioLayout";
import { depthZ, planCatRoute, roomDistance } from "./studioNavigation";

const WALK_SPEED_PER_SEC = 23;
const MIN_WALK_SEG_MS = 140;
const DISMOUNT_MS = 260;
const MOUNT_MS = 280;
const DUST_INTERVAL_MS = 260;
const DISMOUNT_ARC_PCT = 28;
const MOUNT_ARC_PCT = 32;

export type CatPhase =
  | {
      readonly kind: "dismounting";
      readonly from: Point;
      readonly to: Point;
      readonly startMs: number;
      readonly durationMs: number;
      readonly nextWaypoints: readonly Point[];
      readonly mountTo?: Point;
      readonly target: Spot;
    }
  | {
      readonly kind: "walking";
      readonly segFrom: Point;
      readonly segTo: Point;
      readonly segStartMs: number;
      readonly segDurationMs: number;
      readonly remaining: readonly Point[];
      readonly mountTo?: Point;
      readonly target: Spot;
      readonly lastDustMs: number;
    }
  | {
      readonly kind: "mounting";
      readonly from: Point;
      readonly to: Point;
      readonly startMs: number;
      readonly durationMs: number;
      readonly target: Spot;
    }
  | {
      readonly kind: "acting";
      readonly spot: Spot;
    };

export interface CatMotion {
  readonly x: number;
  readonly y: number;
  readonly liftPct: number;
  readonly z: number;
  readonly pose: CatPose;
  readonly flip: boolean;
  readonly moving: boolean;
  readonly spot: Spot;
  readonly phase: CatPhase;
  readonly arrived: number;
}

export function settledMotion(spot: Spot, arrived = 0): CatMotion {
  return {
    x: spot.x,
    y: spot.y,
    liftPct: 0,
    z: depthZ(spot.y, spot.seatZ),
    pose: spot.pose,
    flip: spot.flip,
    moving: false,
    spot,
    phase: { kind: "acting", spot },
    arrived,
  };
}

function segmentDurationMs(a: Point, b: Point): number {
  const dist = roomDistance(a, b);
  return Math.max(
    MIN_WALK_SEG_MS,
    Math.round((dist / WALK_SPEED_PER_SEC) * 1000),
  );
}

function lerp(a: number, b: number, t: number): number {
  return a + (b - a) * t;
}

function easeOutQuad(t: number): number {
  return 1 - (1 - t) * (1 - t);
}

function easeInOutQuad(t: number): number {
  return t < 0.5 ? 2 * t * t : 1 - (-2 * t + 2) ** 2 / 2;
}

function directionFlip(from: Point, to: Point, fallback: boolean): boolean {
  if (Math.abs(to.x - from.x) < 0.35) return fallback;
  return to.x < from.x;
}

function enterMounting(
  from: Point,
  to: Point,
  target: Spot,
  nowMs: number,
  fallbackFlip: boolean,
  arrived: number,
): CatMotion {
  return {
    x: from.x,
    y: from.y,
    liftPct: 0,
    z: Math.max(depthZ(from.y), depthZ(target.y, target.seatZ)) + 20,
    pose: "jump",
    flip: directionFlip(from, to, fallbackFlip),
    moving: true,
    spot: target,
    phase: {
      kind: "mounting",
      from,
      to,
      startMs: nowMs,
      durationMs: MOUNT_MS,
      target,
    },
    arrived,
  };
}

function advanceRoute(
  from: Point,
  waypoints: readonly Point[],
  mountTo: Point | undefined,
  target: Spot,
  nowMs: number,
  fallbackFlip: boolean,
  arrived: number,
  incrementOnSettle: boolean,
): CatMotion {
  const [next, ...remaining] = waypoints;
  if (next) {
    return {
      x: from.x,
      y: from.y,
      liftPct: 0,
      z: depthZ(from.y),
      pose: "walk",
      flip: directionFlip(from, next, fallbackFlip),
      moving: true,
      spot: target,
      phase: {
        kind: "walking",
        segFrom: from,
        segTo: next,
        segStartMs: nowMs,
        segDurationMs: segmentDurationMs(from, next),
        remaining,
        mountTo,
        target,
        lastDustMs: nowMs,
      },
      arrived,
    };
  }
  if (mountTo) {
    return enterMounting(from, mountTo, target, nowMs, fallbackFlip, arrived);
  }
  return settledMotion(target, arrived + (incrementOnSettle ? 1 : 0));
}

function stepHop(
  from: Point,
  to: Point,
  startMs: number,
  durationMs: number,
  nowMs: number,
  easeX: (t: number) => number,
  arcPct: number,
): { readonly t: number; readonly x: number; readonly y: number; readonly liftPct: number } {
  const t = Math.min(1, Math.max(0, (nowMs - startMs) / durationMs));
  return {
    t,
    x: lerp(from.x, to.x, easeX(t)),
    y: lerp(from.y, to.y, t),
    liftPct: 4 * t * (1 - t) * arcPct,
  };
}

export function startRoute(
  prev: CatMotion,
  target: Spot,
  nowMs: number,
  expanded: boolean,
): CatMotion {
  if (prev.phase.kind === "dismounting") {
    const landing = prev.phase.to;
    const continuation = planCatRoute(
      landing,
      "floor",
      undefined,
      target,
      expanded,
    );
    return {
      ...prev,
      spot: target,
      phase: {
        ...prev.phase,
        nextWaypoints: continuation.walkWaypoints,
        mountTo: continuation.mountTo,
        target,
      },
    };
  }

  if (prev.phase.kind === "mounting") {
    const retreatTo = prev.phase.from;
    const fromPos: Point = { x: prev.x, y: prev.y };
    const continuation = planCatRoute(
      retreatTo,
      "floor",
      undefined,
      target,
      expanded,
    );
    return {
      x: fromPos.x,
      y: fromPos.y,
      liftPct: prev.liftPct,
      z: Math.max(prev.z, depthZ(retreatTo.y)) + 25,
      pose: "jump",
      flip: directionFlip(fromPos, retreatTo, prev.flip),
      moving: true,
      spot: target,
      phase: {
        kind: "dismounting",
        from: fromPos,
        to: retreatTo,
        startMs: nowMs,
        durationMs: DISMOUNT_MS,
        nextWaypoints: continuation.walkWaypoints,
        mountTo: continuation.mountTo,
        target,
      },
      arrived: prev.arrived,
    };
  }

  const fromPos: Point = { x: prev.x, y: prev.y };
  const fromSurface = prev.moving ? "floor" : prev.spot.surface;
  const fromApproach = prev.moving ? undefined : prev.spot.approach;
  const route = planCatRoute(
    fromPos,
    fromSurface,
    fromApproach,
    target,
    expanded,
  );

  if (route.dismountTo) {
    return {
      x: fromPos.x,
      y: fromPos.y,
      liftPct: 0,
      z: Math.max(prev.z, depthZ(route.dismountTo.y)) + 25,
      pose: "jump",
      flip: directionFlip(fromPos, route.dismountTo, prev.flip),
      moving: true,
      spot: target,
      phase: {
        kind: "dismounting",
        from: fromPos,
        to: route.dismountTo,
        startMs: nowMs,
        durationMs: DISMOUNT_MS,
        nextWaypoints: route.walkWaypoints,
        mountTo: route.mountTo,
        target,
      },
      arrived: prev.arrived,
    };
  }

  return advanceRoute(
    fromPos,
    route.walkWaypoints,
    route.mountTo,
    target,
    nowMs,
    prev.flip,
    prev.arrived,
    false,
  );
}

export function stepMotion(
  motion: CatMotion,
  nowMs: number,
  spawnDust: (point: Point) => void,
): CatMotion {
  const { phase } = motion;
  switch (phase.kind) {
    case "acting":
      return motion;

    case "dismounting": {
      const hop = stepHop(
        phase.from,
        phase.to,
        phase.startMs,
        phase.durationMs,
        nowMs,
        easeOutQuad,
        DISMOUNT_ARC_PCT,
      );
      if (hop.t >= 1) {
        spawnDust(phase.to);
        return advanceRoute(
          phase.to,
          phase.nextWaypoints,
          phase.mountTo,
          phase.target,
          nowMs,
          motion.flip,
          motion.arrived,
          true,
        );
      }
      return {
        ...motion,
        x: hop.x,
        y: hop.y,
        liftPct: hop.liftPct,
        z: Math.max(depthZ(hop.y), depthZ(phase.from.y)) + 25,
        pose: "jump",
        moving: true,
      };
    }

    case "walking": {
      const t = Math.min(
        1,
        Math.max(0, (nowMs - phase.segStartMs) / phase.segDurationMs),
      );
      const x = lerp(phase.segFrom.x, phase.segTo.x, t);
      const y = lerp(phase.segFrom.y, phase.segTo.y, t);
      let lastDustMs = phase.lastDustMs;
      if (nowMs - lastDustMs >= DUST_INTERVAL_MS && t > 0.1 && t < 0.92) {
        lastDustMs = nowMs;
        spawnDust({
          x: x + (motion.flip ? 1.5 : -1.5),
          y: y - 0.2,
        });
      }
      if (t >= 1) {
        if (phase.remaining.length === 0 && !phase.mountTo) {
          spawnDust(phase.segTo);
        }
        return advanceRoute(
          phase.segTo,
          phase.remaining,
          phase.mountTo,
          phase.target,
          nowMs,
          motion.flip,
          motion.arrived,
          true,
        );
      }
      return {
        ...motion,
        x,
        y,
        liftPct: 0,
        z: depthZ(y),
        pose: "walk",
        moving: true,
        phase:
          lastDustMs === phase.lastDustMs
            ? phase
            : { ...phase, lastDustMs },
      };
    }

    case "mounting": {
      const hop = stepHop(
        phase.from,
        phase.to,
        phase.startMs,
        phase.durationMs,
        nowMs,
        easeInOutQuad,
        MOUNT_ARC_PCT,
      );
      if (hop.t >= 1) {
        spawnDust(phase.to);
        return settledMotion(phase.target, motion.arrived + 1);
      }
      return {
        ...motion,
        x: hop.x,
        y: hop.y,
        liftPct: hop.liftPct,
        z:
          Math.max(depthZ(hop.y), depthZ(phase.target.y, phase.target.seatZ)) +
          20,
        pose: "jump",
        moving: true,
      };
    }

    default: {
      const _exhaustive: never = phase;
      return _exhaustive;
    }
  }
}
