import {
  ASPECT,
  CORRIDOR_EDGES,
  CORRIDOR_NODES,
  CORRIDOR_NODE_IDS,
  ROOM,
  getStudioLayout,
  type CorridorNodeId,
  type Point,
  type Rect,
  type Spot,
  type SurfaceKind,
} from "./studioLayout";

const BOARD_HIT_RECT: Rect = { minX: 11, maxX: 36, minY: 6, maxY: 41 };
const CAT_BED_HIT_RECT: Rect = { minX: 7.5, maxX: 18.5, minY: 72, maxY: 86 };
const COUNTER_HIT_RECT: Rect = { minX: 51.5, maxX: 67.0, minY: 81, maxY: 96 };
const RUG_NAP_RECT: Rect = { minX: 18.5, maxX: 27.5, minY: 74, maxY: 90 };

export function depthZ(y: number, overrideZ?: number): number {
  return overrideZ ?? Math.round(y * 10);
}

export function roomDistance(a: Point, b: Point): number {
  return Math.hypot((a.x - b.x) * ASPECT, a.y - b.y);
}

export function sameSpot(a: Point, b: Point): boolean {
  return roomDistance(a, b) < 0.8;
}

export function isElevatedSurface(surface: SurfaceKind): boolean {
  return surface === "seat" || surface === "elevated" || surface === "bed";
}

export function pointInRect(point: Point, rect: Rect): boolean {
  return (
    point.x >= rect.minX &&
    point.x <= rect.maxX &&
    point.y >= rect.minY &&
    point.y <= rect.maxY
  );
}

function segmentIntersectsRect(a: Point, b: Point, rect: Rect): boolean {
  const dx = b.x - a.x;
  const dy = b.y - a.y;
  let t0 = 0;
  let t1 = 1;

  const checks: readonly [number, number][] = [
    [-dx, a.x - rect.minX],
    [dx, rect.maxX - a.x],
    [-dy, a.y - rect.minY],
    [dy, rect.maxY - a.y],
  ];

  for (const [p, q] of checks) {
    if (p === 0) {
      if (q < 0) return false;
    } else {
      const t = q / p;
      if (p < 0) {
        if (t > t1) return false;
        if (t > t0) t0 = t;
      } else {
        if (t < t0) return false;
        if (t < t1) t1 = t;
      }
    }
  }
  return t0 <= t1;
}

export function isWalkablePoint(point: Point, expanded = false): boolean {
  if (point.x < 6 || point.x > 94 || point.y < 35 || point.y > 96.5) {
    return false;
  }
  return getStudioLayout(expanded).obstacles.every(
    (rect) => !pointInRect(point, rect),
  );
}

export function segmentClearOfObstacles(
  a: Point,
  b: Point,
  expanded = false,
): boolean {
  return getStudioLayout(expanded).obstacles.every(
    (rect) => !segmentIntersectsRect(a, b, rect),
  );
}

const ADJACENCY: ReadonlyMap<
  CorridorNodeId,
  readonly { readonly id: CorridorNodeId; readonly weight: number }[]
> = (() => {
  const map = new Map<
    CorridorNodeId,
    { readonly id: CorridorNodeId; readonly weight: number }[]
  >();
  for (const id of CORRIDOR_NODE_IDS) {
    map.set(id, []);
  }
  for (const [from, to] of CORRIDOR_EDGES) {
    const weight = roomDistance(CORRIDOR_NODES[from], CORRIDOR_NODES[to]);
    map.get(from)?.push({ id: to, weight });
    map.get(to)?.push({ id: from, weight });
  }
  return map;
})();

function nearestCorridorNode(point: Point, expanded = false): CorridorNodeId {
  let bestClear: CorridorNodeId | undefined;
  let bestClearDist = Infinity;
  let bestAny: CorridorNodeId = "centerMid";
  let bestAnyDist = Infinity;

  for (const id of CORRIDOR_NODE_IDS) {
    const node = CORRIDOR_NODES[id];
    const dist = roomDistance(point, node);
    if (dist < bestAnyDist) {
      bestAnyDist = dist;
      bestAny = id;
    }
    if (
      dist < bestClearDist &&
      segmentClearOfObstacles(point, node, expanded)
    ) {
      bestClearDist = dist;
      bestClear = id;
    }
  }
  return bestClear ?? bestAny;
}

function shortestNodeChain(
  start: CorridorNodeId,
  goal: CorridorNodeId,
): readonly CorridorNodeId[] {
  if (start === goal) return [start];
  const dist = new Map<CorridorNodeId, number>([[start, 0]]);
  const prev = new Map<CorridorNodeId, CorridorNodeId>();
  const unvisited = new Set<CorridorNodeId>(CORRIDOR_NODE_IDS);

  while (unvisited.size > 0) {
    let current: CorridorNodeId | undefined;
    let best = Infinity;
    for (const id of unvisited) {
      const candidate = dist.get(id) ?? Infinity;
      if (candidate < best) {
        best = candidate;
        current = id;
      }
    }
    if (!current || !Number.isFinite(best)) break;
    if (current === goal) break;
    unvisited.delete(current);

    for (const edge of ADJACENCY.get(current) ?? []) {
      if (!unvisited.has(edge.id)) continue;
      const alt = best + edge.weight;
      if (alt < (dist.get(edge.id) ?? Infinity)) {
        dist.set(edge.id, alt);
        prev.set(edge.id, current);
      }
    }
  }

  const chain: CorridorNodeId[] = [];
  let cursor: CorridorNodeId | undefined = goal;
  while (cursor) {
    chain.push(cursor);
    if (cursor === start) break;
    cursor = prev.get(cursor);
  }
  chain.reverse();
  return chain[0] === start ? chain : [start, goal];
}

export function findCorridorPath(
  from: Point,
  to: Point,
  fromApproach?: CorridorNodeId,
  toApproach?: CorridorNodeId,
  expanded = false,
): readonly Point[] {
  const fromFloor = isWalkablePoint(from, expanded);
  const toFloor = isWalkablePoint(to, expanded);

  if (fromFloor && toFloor && segmentClearOfObstacles(from, to, expanded)) {
    return roomDistance(from, to) < 0.5 ? [] : [to];
  }

  const startNode = fromApproach ?? nearestCorridorNode(from, expanded);
  const endNode = toApproach ?? nearestCorridorNode(to, expanded);
  const chain = shortestNodeChain(startNode, endNode);

  const points: Point[] = [];
  const pushUnique = (point: Point) => {
    const last = points[points.length - 1];
    if (!last || roomDistance(last, point) > 0.5) {
      points.push(point);
    }
  };

  for (const id of chain) {
    const node = CORRIDOR_NODES[id];
    if (points.length === 0 && fromFloor && roomDistance(from, node) < 0.5) {
      continue;
    }
    pushUnique(node);
  }

  if (toFloor) {
    pushUnique(to);
  }

  return points;
}

export interface CatRoute {
  readonly dismountTo?: Point;
  readonly walkWaypoints: readonly Point[];
  readonly mountTo?: Point;
}

export function planCatRoute(
  fromPos: Point,
  fromSurface: SurfaceKind,
  fromApproach: CorridorNodeId | undefined,
  to: Spot,
  expanded = false,
): CatRoute {
  const needsDismount = isElevatedSurface(fromSurface);
  const dismountNode = needsDismount
    ? (fromApproach ?? nearestCorridorNode(fromPos, expanded))
    : undefined;
  const dismountPoint = dismountNode ? CORRIDOR_NODES[dismountNode] : undefined;
  const walkOrigin = dismountPoint ?? fromPos;

  const needsMount = isElevatedSurface(to.surface);
  const walkDest = needsMount
    ? CORRIDOR_NODES[to.approach]
    : { x: to.x, y: to.y };

  const walkWaypoints = findCorridorPath(
    walkOrigin,
    walkDest,
    dismountNode,
    to.approach,
    expanded,
  );

  return {
    dismountTo: dismountPoint,
    walkWaypoints,
    mountTo: needsMount ? { x: to.x, y: to.y } : undefined,
  };
}

export function spotAt(
  x: number,
  y: number,
  expanded = false,
): Spot | undefined {
  const point: Point = { x, y };
  if (pointInRect(point, BOARD_HIT_RECT)) return ROOM.board;

  for (const pod of getStudioLayout(expanded).pods) {
    if (pointInRect(point, pod.hitRect)) {
      return x < pod.bx ? pod.leftSeat : pod.rightSeat;
    }
  }

  if (pointInRect(point, CAT_BED_HIT_RECT)) return ROOM.catBed;
  if (pointInRect(point, COUNTER_HIT_RECT)) return ROOM.counter;

  if (!isWalkablePoint(point, expanded)) return undefined;
  const approach = nearestCorridorNode(point, expanded);
  if (!segmentClearOfObstacles(CORRIDOR_NODES[approach], point, expanded)) {
    return undefined;
  }

  if (pointInRect(point, RUG_NAP_RECT)) {
    return {
      id: "floor",
      x,
      y,
      pose: "nap",
      flip: x < 23,
      approach,
      surface: "floor",
    };
  }

  const flip = x > 50;
  return {
    id: "floor",
    x,
    y,
    pose: "play",
    flip,
    approach,
    surface: "floor",
    yarnOffset: { dx: flip ? -6.2 : 6.2, dy: 0.4 },
  };
}
