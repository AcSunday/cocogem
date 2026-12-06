import { resolveStudioCat, type CatBreedId } from "../../lib/cats";
import type { CatPose } from "./CatSprite";
import {
  EXPANDED_MEMBER_THRESHOLD,
  ROOM,
  getStudioLayout,
  round2,
  type Spot,
} from "./studioLayout";
import { isWalkablePoint, roomDistance } from "./studioNavigation";
import {
  isWorkingState,
  workStationKeyFor,
  type WorkStationKey,
} from "./studioState";

export const MIN_SPOT_SPACING = 7;

export const IDLE_HOME: Readonly<Record<CatBreedId, Spot>> = {
  ragdoll: ROOM.review,
  orange: ROOM.board,
  maine: ROOM.desk,
  tuxedo: ROOM.window,
  calico: ROOM.catBed,
  siamese: ROOM.reviewRight,
  tabby: ROOM.deskRight,
  british: ROOM.windowLeft,
  silver: ROOM.labLeft,
  black: ROOM.labRight,
};

const COMPACT_IDLE_HOME_OVERRIDES: Readonly<Partial<Record<CatBreedId, Spot>>> =
  {
    silver: ROOM.floorPlay,
    black: ROOM.floorNap,
  };

const OVERFLOW_WORK_SPOTS: readonly Spot[] = [
  {
    id: "huddle1",
    x: 46.5,
    y: 41.0,
    pose: "alert",
    flip: true,
    approach: "topCenter",
    surface: "floor",
  },
  {
    id: "huddle2",
    x: 55.8,
    y: 41.0,
    pose: "alert",
    flip: false,
    approach: "topCenter",
    surface: "floor",
  },
  {
    id: "huddle3",
    x: 49.5,
    y: 66.5,
    pose: "alert",
    flip: false,
    approach: "centerMid",
    surface: "floor",
  },
  {
    id: "huddle4",
    x: 88.0,
    y: 66.5,
    pose: "alert",
    flip: true,
    approach: "rightMid",
    surface: "floor",
  },
  {
    id: "huddle5",
    x: 33.0,
    y: 90.5,
    pose: "alert",
    flip: false,
    approach: "lowerLeftAisle",
    surface: "floor",
  },
  {
    id: "huddle6",
    x: 74.5,
    y: 90.5,
    pose: "alert",
    flip: true,
    approach: "rightLower",
    surface: "floor",
  },
];

const WORK_STATION_PRIORITY: Readonly<Record<WorkStationKey, number>> = {
  gate: 0,
  whiteboard: 1,
  review: 2,
  research: 3,
  coding: 4,
};

const SYNTHETIC_LANES = [
  { y: 41.0, approach: "topCenter" as const },
  { y: 66.5, approach: "centerMid" as const },
  { y: 87.8, approach: "lowerLeftAisle" as const },
  { y: 96.2, approach: "frontWalk" as const },
] as const;

export interface StudioAgentTargetInput {
  readonly agent_id: string;
  readonly display_name: string;
  readonly handle: string;
  readonly avatar?: string;
  readonly state: string;
  readonly station: string;
}

export interface StudioSpotAssignment {
  readonly spots: Record<string, Spot>;
  readonly expanded: boolean;
}

function idleHomeFor(breed: CatBreedId, expanded: boolean): Spot {
  if (!expanded) {
    const compactHome = COMPACT_IDLE_HOME_OVERRIDES[breed];
    if (compactHome) return compactHome;
  }
  return IDLE_HOME[breed];
}

function sanitizeIdleTarget(
  target: Spot | undefined,
  expanded: boolean,
): Spot | undefined {
  if (!target) return undefined;
  if (!expanded && target.deskPropId === "podCLBench") {
    return undefined;
  }
  if (expanded && target.surface === "floor" && !isWalkablePoint(target, true)) {
    return ROOM.lowerLeftPlay;
  }
  return target;
}

function poseMatchedIdleCandidates(
  pose: CatPose,
  idlePool: readonly Spot[],
): readonly Spot[] {
  return idlePool.filter((spot) => spot.pose === pose);
}

function syntheticWorkSpot(
  startSlot: number,
  expanded: boolean,
  isFree: (spot: Spot) => boolean,
): { readonly spot: Spot; readonly nextSlot: number } {
  const maxAttempts = 64;
  for (let offset = 0; offset < maxAttempts; offset++) {
    const idx = startSlot + offset;
    const lane = SYNTHETIC_LANES[idx % SYNTHETIC_LANES.length];
    const step = Math.floor(idx / SYNTHETIC_LANES.length);
    const x = round2(12 + ((step * 11 + (idx % 3) * 4) % 76));
    const candidate: Spot = {
      id: `huddle-extra-${idx + 1}`,
      x,
      y: lane.y,
      pose: "alert",
      flip: x > 50,
      approach: lane.approach,
      surface: "floor",
    };
    if (isWalkablePoint(candidate, expanded) && isFree(candidate)) {
      return { spot: candidate, nextSlot: idx + 1 };
    }
  }
  const fallbackLane = SYNTHETIC_LANES[startSlot % SYNTHETIC_LANES.length];
  return {
    spot: {
      id: `huddle-extra-${startSlot + 1}`,
      x: round2(18 + ((startSlot * 9) % 64)),
      y: fallbackLane.y,
      pose: "alert",
      flip: false,
      approach: fallbackLane.approach,
      surface: "floor",
    },
    nextSlot: startSlot + 1,
  };
}

export function assignStudioSpots(
  agents: readonly StudioAgentTargetInput[],
  idleTargets: Readonly<Record<string, Spot>> = {},
): StudioSpotAssignment {
  const expanded = agents.length >= EXPANDED_MEMBER_THRESHOLD;
  const layout = getStudioLayout(expanded);

  const spots: Record<string, Spot> = {};
  const taken: Spot[] = [];
  const free = (spot: Spot) =>
    taken.every((other) => roomDistance(spot, other) > MIN_SPOT_SPACING);

  let syntheticSlot = 0;

  const working = agents
    .filter((agent) => isWorkingState(agent.state))
    .sort(
      (a, b) =>
        WORK_STATION_PRIORITY[workStationKeyFor(a.state, a.station)] -
        WORK_STATION_PRIORITY[workStationKeyFor(b.state, b.station)],
    );

  for (const agent of working) {
    const key = workStationKeyFor(agent.state, agent.station);
    const candidates = [...layout.activeStations[key], ...OVERFLOW_WORK_SPOTS];
    const matched = candidates.find(free);
    if (matched) {
      taken.push(matched);
      spots[agent.agent_id] = matched;
    } else {
      const created = syntheticWorkSpot(syntheticSlot, expanded, free);
      syntheticSlot = created.nextSlot;
      taken.push(created.spot);
      spots[agent.agent_id] = created.spot;
    }
  }

  const idleWithIndex = agents
    .map((agent, index) => ({
      agent,
      index,
      explicitTarget: sanitizeIdleTarget(idleTargets[agent.agent_id], expanded),
    }))
    .filter((entry) => !spots[entry.agent.agent_id]);

  // Explicit user-directed targets claim their spot before passive home seats.
  const orderedIdle = [
    ...idleWithIndex.filter((entry) => entry.explicitTarget !== undefined),
    ...idleWithIndex.filter((entry) => entry.explicitTarget === undefined),
  ];

  for (const { agent, index, explicitTarget } of orderedIdle) {
    const breed = resolveStudioCat(
      agent.avatar,
      agent.handle || agent.display_name,
    ).id;
    const home =
      explicitTarget ??
      idleHomeFor(breed, expanded) ??
      layout.idleSpots[index % layout.idleSpots.length];
    const poseMatches = poseMatchedIdleCandidates(home.pose, layout.idleSpots);
    const spot =
      [home, ...poseMatches, ...layout.idleSpots, ...OVERFLOW_WORK_SPOTS].find(
        free,
      ) ?? home;
    taken.push(spot);
    spots[agent.agent_id] = spot;
  }

  return { spots, expanded };
}
