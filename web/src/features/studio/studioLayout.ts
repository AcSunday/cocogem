import propBenchDoubleFront from "../../assets/studio/prop-bench-double-front.png";
import propBenchDouble from "../../assets/studio/prop-bench-double.png";
import propCatBedFront from "../../assets/studio/prop-cat-bed-front.png";
import propCatBed from "../../assets/studio/prop-cat-bed.png";
import propChair from "../../assets/studio/prop-chair.png";
import propCounter from "../../assets/studio/prop-counter.png";
import propPlant from "../../assets/studio/prop-plant.png";
import roomBase from "../../assets/studio/room-base.webp";
import type { CatPose } from "./CatSprite";
import type { PixelSpriteName } from "./PixelSprite";
import type { WorkStationKey } from "./studioState";

export const ROOM_BASE_ASSET = roomBase;

const ROOM_ART_WIDTH_PX = 1920;
const ROOM_ART_HEIGHT_PX = 1200;
export const ASPECT = ROOM_ART_WIDTH_PX / ROOM_ART_HEIGHT_PX;
export const CAT_WIDTH = 8.4;
export const CAT_HEIGHT = CAT_WIDTH * ASPECT;

const BENCH_ART_WIDTH_PX = 600;
const BENCH_ART_HEIGHT_PX = 283;
const BENCH_BACK_EDGE_FROM_BOTTOM_PX = 195;
const BENCH_WIDTH = 28.8;
const BENCH_HEIGHT =
  BENCH_WIDTH * ASPECT * (BENCH_ART_HEIGHT_PX / BENCH_ART_WIDTH_PX);
const CHAIR_WIDTH = 7.4;

const CAT_ANCHOR_Y_RATIO = 0.93;
const CAT_SEATED_CHEST_PX = 122;
const CAT_FRAME_PX = 144;
const POD_KEYBOARD_LEFT_RATIO = 0.349;
const POD_KEYBOARD_RIGHT_RATIO = 0.651;

export const EXPANDED_MEMBER_THRESHOLD = 7;

export interface Point {
  readonly x: number;
  readonly y: number;
}

export interface Rect {
  readonly minX: number;
  readonly maxX: number;
  readonly minY: number;
  readonly maxY: number;
}

export type SeatId =
  | "desk"
  | "deskRight"
  | "review"
  | "reviewRight"
  | "windowLeft"
  | "window"
  | "labLeft"
  | "labRight";

export type PodId = "podUL" | "podUR" | "podLR" | "podCL";

type BenchPropId = `${PodId}Bench`;

export type SurfaceKind = "floor" | "seat" | "elevated" | "bed";

export interface DeskScreenGlow {
  readonly seatId: SeatId;
  readonly left: number;
  readonly top: number;
  readonly width: number;
  readonly height: number;
}

export interface MonitorBackLogo {
  readonly seatId: SeatId;
  readonly left: number;
  readonly top: number;
}

export interface KeyboardAnchor {
  readonly seatId: SeatId;
  readonly left: number;
  readonly top: number;
}

type PropKind =
  | "plant"
  | "cat-bed-back"
  | "cat-bed-front"
  | "chair"
  | "bench-top"
  | "bench-front"
  | "counter";

export interface FurnitureProp {
  readonly id: string;
  readonly kind: PropKind;
  readonly asset: string;
  readonly x: number;
  readonly y: number;
  readonly widthPct: number;
  readonly z: number;
  readonly deskGlows?: readonly DeskScreenGlow[];
  readonly monitorLogos?: readonly MonitorBackLogo[];
  readonly keyboardAnchors?: readonly KeyboardAnchor[];
  readonly obstacleRect?: Rect;
}

export interface LampGlow {
  readonly x: number;
  readonly y: number;
  readonly delay: string;
}

export const CORRIDOR_NODES = {
  leftTop: { x: 9.0, y: 41.0 },
  boardAisle: { x: 24.0, y: 41.0 },
  topCenter: { x: 49.5, y: 41.0 },
  rightTop: { x: 92.2, y: 41.0 },
  leftMid: { x: 9.0, y: 66.5 },
  ulLeftApproach: { x: 21.6, y: 66.5 },
  leftLowerMid: { x: 23.2, y: 66.5 },
  ulRightApproach: { x: 30.4, y: 66.5 },
  centerMid: { x: 49.5, y: 66.5 },
  urLeftApproach: { x: 59.2, y: 66.5 },
  urRightApproach: { x: 75.8, y: 66.5 },
  rightMid: { x: 92.2, y: 66.5 },
  rugApproach: { x: 23.2, y: 87.8 },
  clLeftApproach: { x: 38.2, y: 87.8 },
  lowerLeftAisle: { x: 42.5, y: 87.8 },
  clRightApproach: { x: 46.8, y: 87.8 },
  gateBehind: { x: 59.2, y: 87.8 },
  lrLeftApproach: { x: 71.6, y: 87.8 },
  rightLower: { x: 76.0, y: 87.8 },
  lrRightApproach: { x: 80.4, y: 87.8 },
  frontLeft: { x: 42.5, y: 96.2 },
  frontWalk: { x: 59.2, y: 96.2 },
  frontRight: { x: 76.0, y: 96.2 },
} as const satisfies Record<string, Point>;

export type CorridorNodeId = keyof typeof CORRIDOR_NODES;

export const CORRIDOR_NODE_IDS = Object.keys(
  CORRIDOR_NODES,
) as readonly CorridorNodeId[];

export const CORRIDOR_EDGES: readonly (readonly [
  CorridorNodeId,
  CorridorNodeId,
])[] = [
  ["leftTop", "boardAisle"],
  ["boardAisle", "topCenter"],
  ["topCenter", "rightTop"],
  ["leftTop", "leftMid"],
  ["topCenter", "centerMid"],
  ["rightTop", "rightMid"],
  ["leftMid", "ulLeftApproach"],
  ["ulLeftApproach", "leftLowerMid"],
  ["leftLowerMid", "ulRightApproach"],
  ["ulRightApproach", "centerMid"],
  ["centerMid", "urLeftApproach"],
  ["urLeftApproach", "urRightApproach"],
  ["urRightApproach", "rightMid"],
  ["leftLowerMid", "rugApproach"],
  ["urLeftApproach", "gateBehind"],
  ["rugApproach", "clLeftApproach"],
  ["clLeftApproach", "lowerLeftAisle"],
  ["lowerLeftAisle", "clRightApproach"],
  ["clRightApproach", "gateBehind"],
  ["gateBehind", "lrLeftApproach"],
  ["lrLeftApproach", "rightLower"],
  ["rightLower", "lrRightApproach"],
  ["lowerLeftAisle", "frontLeft"],
  ["rightLower", "frontRight"],
  ["frontLeft", "frontWalk"],
  ["frontWalk", "frontRight"],
];

export interface Spot {
  readonly id: string;
  readonly x: number;
  readonly y: number;
  readonly pose: CatPose;
  readonly flip: boolean;
  readonly approach: CorridorNodeId;
  readonly surface: SurfaceKind;
  readonly seat?: SeatId;
  readonly deskPropId?: BenchPropId;
  readonly seatZ?: number;
  readonly yarnOffset?: { readonly dx: number; readonly dy: number };
}

interface PodSpec {
  readonly id: PodId;
  readonly bx: number;
  readonly by: number;
  readonly hitMinY: number;
  readonly lampDelay: string;
  readonly leftApproach: CorridorNodeId;
  readonly rightApproach: CorridorNodeId;
  readonly leftSeatId: SeatId;
  readonly rightSeatId: SeatId;
}

export interface BuiltPod {
  readonly id: PodId;
  readonly bx: number;
  readonly by: number;
  readonly hitRect: Rect;
  readonly lamp: LampGlow;
  readonly leftSeat: Spot;
  readonly rightSeat: Spot;
  readonly props: readonly FurnitureProp[];
}

export function round2(value: number): number {
  return Math.round(value * 100) / 100;
}

function buildPod(spec: PodSpec): BuiltPod {
  const { id, bx, by, leftApproach, rightApproach, leftSeatId, rightSeatId } =
    spec;
  const leftSeatX = round2(bx + (POD_KEYBOARD_LEFT_RATIO - 0.5) * BENCH_WIDTH);
  const rightSeatX = round2(
    bx + (POD_KEYBOARD_RIGHT_RATIO - 0.5) * BENCH_WIDTH,
  );
  const catY = round2(
    by -
      (BENCH_BACK_EDGE_FROM_BOTTOM_PX / BENCH_ART_HEIGHT_PX) * BENCH_HEIGHT +
      (CAT_ANCHOR_Y_RATIO - CAT_SEATED_CHEST_PX / CAT_FRAME_PX) * CAT_HEIGHT,
  );
  const chairY = round2(by - 3.0);
  const baseZ = Math.round(by * 10);
  const benchPropId: BenchPropId = `${id}Bench`;

  const leftChairProp: FurnitureProp = {
    id: `${id}ChairLeft`,
    kind: "chair",
    asset: propChair,
    x: leftSeatX,
    y: chairY,
    widthPct: CHAIR_WIDTH,
    z: baseZ - 22,
  };

  const rightChairProp: FurnitureProp = {
    id: `${id}ChairRight`,
    kind: "chair",
    asset: propChair,
    x: rightSeatX,
    y: chairY,
    widthPct: CHAIR_WIDTH,
    z: baseZ - 22,
  };

  const benchTopProp: FurnitureProp = {
    id: benchPropId,
    kind: "bench-top",
    asset: propBenchDouble,
    x: bx,
    y: by,
    widthPct: BENCH_WIDTH,
    z: baseZ - 12,
    deskGlows: [
      { seatId: leftSeatId, left: 26, top: 37, width: 28, height: 18 },
      { seatId: rightSeatId, left: 74, top: 37, width: 28, height: 18 },
    ],
    keyboardAnchors: [
      { seatId: leftSeatId, left: POD_KEYBOARD_LEFT_RATIO * 100, top: 34 },
      { seatId: rightSeatId, left: POD_KEYBOARD_RIGHT_RATIO * 100, top: 34 },
    ],
    obstacleRect: {
      minX: round2(bx - BENCH_WIDTH / 2),
      maxX: round2(bx + BENCH_WIDTH / 2),
      minY: round2(by - 15.0),
      maxY: round2(by + 0.5),
    },
  };

  const benchFrontProp: FurnitureProp = {
    id: `${id}Front`,
    kind: "bench-front",
    asset: propBenchDoubleFront,
    x: bx,
    y: by,
    widthPct: BENCH_WIDTH,
    z: baseZ + 12,
    monitorLogos: [
      { seatId: leftSeatId, left: 10.33, top: 26.33 },
      { seatId: rightSeatId, left: 89.5, top: 26.33 },
    ],
  };

  const leftSeat: Spot = {
    id: leftSeatId,
    x: leftSeatX,
    y: catY,
    pose: "work",
    flip: false,
    seat: leftSeatId,
    deskPropId: benchPropId,
    seatZ: baseZ,
    approach: leftApproach,
    surface: "seat",
  };

  const rightSeat: Spot = {
    id: rightSeatId,
    x: rightSeatX,
    y: catY,
    pose: "work",
    flip: true,
    seat: rightSeatId,
    deskPropId: benchPropId,
    seatZ: baseZ,
    approach: rightApproach,
    surface: "seat",
  };

  return {
    id,
    bx,
    by,
    hitRect: {
      minX: round2(bx - BENCH_WIDTH / 2 - 0.5),
      maxX: round2(bx + BENCH_WIDTH / 2 + 0.5),
      minY: spec.hitMinY,
      maxY: round2(by + 0.8),
    },
    lamp: { x: bx, y: round2(by - 18.8), delay: spec.lampDelay },
    leftSeat,
    rightSeat,
    props: [leftChairProp, rightChairProp, benchTopProp, benchFrontProp],
  };
}

export const PODS = {
  podUL: buildPod({
    id: "podUL",
    bx: 26.0,
    by: 62.6,
    hitMinY: 43.0,
    lampDelay: "0s",
    leftApproach: "ulLeftApproach",
    rightApproach: "ulRightApproach",
    leftSeatId: "desk",
    rightSeatId: "deskRight",
  }),
  podUR: buildPod({
    id: "podUR",
    bx: 71.5,
    by: 59.6,
    hitMinY: 40.0,
    lampDelay: "1.4s",
    leftApproach: "urLeftApproach",
    rightApproach: "urRightApproach",
    leftSeatId: "review",
    rightSeatId: "reviewRight",
  }),
  podLR: buildPod({
    id: "podLR",
    bx: 76.0,
    by: 85.2,
    hitMinY: 65.8,
    lampDelay: "2.6s",
    leftApproach: "lrLeftApproach",
    rightApproach: "lrRightApproach",
    leftSeatId: "windowLeft",
    rightSeatId: "window",
  }),
  podCL: buildPod({
    id: "podCL",
    bx: 42.5,
    by: 85.2,
    hitMinY: 65.8,
    lampDelay: "0.8s",
    leftApproach: "clLeftApproach",
    rightApproach: "clRightApproach",
    leftSeatId: "labLeft",
    rightSeatId: "labRight",
  }),
} as const satisfies Record<PodId, BuiltPod>;

const STATIC_PROPS: readonly FurnitureProp[] = [
  {
    id: "plantLeft",
    kind: "plant",
    asset: propPlant,
    x: 4.2,
    y: 44.5,
    widthPct: 5.2,
    z: 445,
    obstacleRect: { minX: 1.6, maxX: 6.8, minY: 40.8, maxY: 45.2 },
  },
  {
    id: "plantRight",
    kind: "plant",
    asset: propPlant,
    x: 95.8,
    y: 44.5,
    widthPct: 5.2,
    z: 445,
    obstacleRect: { minX: 93.2, maxX: 98.4, minY: 40.8, maxY: 45.2 },
  },
  {
    id: "catBedBack",
    kind: "cat-bed-back",
    asset: propCatBed,
    x: 13.0,
    y: 84.5,
    widthPct: 10.4,
    z: 805,
    obstacleRect: { minX: 7.8, maxX: 18.2, minY: 74.5, maxY: 85.0 },
  },
  {
    id: "catBedFront",
    kind: "cat-bed-front",
    asset: propCatBedFront,
    x: 13.0,
    y: 84.5,
    widthPct: 10.4,
    z: 825,
  },
  {
    id: "propCounter",
    kind: "counter",
    asset: propCounter,
    x: 59.2,
    y: 95.6,
    widthPct: 14.8,
    z: 956,
    obstacleRect: { minX: 51.8, maxX: 66.6, minY: 90.0, maxY: 95.7 },
  },
];

export const ROOM = {
  board: {
    id: "board",
    x: 18.0,
    y: 35.1,
    pose: "board",
    flip: false,
    approach: "boardAisle",
    surface: "floor",
  },
  board2: {
    id: "board2",
    x: 28.0,
    y: 35.1,
    pose: "board",
    flip: false,
    approach: "boardAisle",
    surface: "floor",
  },
  desk: PODS.podUL.leftSeat,
  deskRight: PODS.podUL.rightSeat,
  review: PODS.podUR.leftSeat,
  reviewRight: PODS.podUR.rightSeat,
  windowLeft: PODS.podLR.leftSeat,
  window: PODS.podLR.rightSeat,
  labLeft: PODS.podCL.leftSeat,
  labRight: PODS.podCL.rightSeat,
  gate: {
    id: "gate",
    x: 54.8,
    y: 89.4,
    pose: "alert",
    flip: false,
    approach: "gateBehind",
    surface: "floor",
  },
  gate2: {
    id: "gate2",
    x: 63.6,
    y: 89.4,
    pose: "alert",
    flip: true,
    approach: "gateBehind",
    surface: "floor",
  },
  counter: {
    id: "counter",
    x: 59.2,
    y: 86.0,
    pose: "nap",
    flip: false,
    seatZ: 966,
    approach: "gateBehind",
    surface: "elevated",
  },
  catBed: {
    id: "catBed",
    x: 13.0,
    y: 82.8,
    pose: "nap",
    flip: false,
    seatZ: 815,
    approach: "rugApproach",
    surface: "bed",
  },
  floorNap: {
    id: "floorNap",
    x: 22.0,
    y: 88.2,
    pose: "nap",
    flip: true,
    approach: "rugApproach",
    surface: "floor",
  },
  floorPlay: {
    id: "floorPlay",
    x: 34.0,
    y: 76.0,
    pose: "play",
    flip: false,
    approach: "lowerLeftAisle",
    surface: "floor",
    yarnOffset: { dx: 5.4, dy: 0.2 },
  },
  lowerLeftPlay: {
    id: "lowerLeftPlay",
    x: 33.0,
    y: 90.5,
    pose: "play",
    flip: false,
    approach: "lowerLeftAisle",
    surface: "floor",
    yarnOffset: { dx: 5.6, dy: 0.2 },
  },
  rightPlay: {
    id: "rightPlay",
    x: 73.5,
    y: 90.5,
    pose: "play",
    flip: false,
    approach: "rightLower",
    surface: "floor",
    yarnOffset: { dx: 6.2, dy: 0.4 },
  },
  leftPlay: {
    id: "leftPlay",
    x: 10.5,
    y: 66.5,
    pose: "play",
    flip: false,
    approach: "leftMid",
    surface: "floor",
    yarnOffset: { dx: 5.8, dy: 0.4 },
  },
} as const satisfies Record<string, Spot>;

export type QuickSpotKey = "work" | "board" | "play" | "nap";

export interface StudioLayout {
  readonly pods: readonly BuiltPod[];
  readonly props: readonly FurnitureProp[];
  readonly obstacles: readonly Rect[];
  readonly lamps: readonly LampGlow[];
  readonly activeStations: Readonly<Record<WorkStationKey, readonly Spot[]>>;
  readonly idleSpots: readonly Spot[];
  readonly quickSpots: Readonly<Record<QuickSpotKey, Spot>>;
}

function buildStudioLayout(expanded: boolean): StudioLayout {
  const pods: readonly BuiltPod[] = expanded
    ? [PODS.podUL, PODS.podUR, PODS.podLR, PODS.podCL]
    : [PODS.podUL, PODS.podUR, PODS.podLR];
  const props: readonly FurnitureProp[] = [
    ...STATIC_PROPS,
    ...pods.flatMap((pod) => pod.props),
  ];
  const obstacles: readonly Rect[] = props.flatMap((prop) =>
    prop.obstacleRect ? [prop.obstacleRect] : [],
  );
  const lamps: readonly LampGlow[] = pods.map((pod) => pod.lamp);
  const labSeats = expanded ? [ROOM.labLeft, ROOM.labRight] : [];
  const labSeatsRev = expanded ? [ROOM.labRight, ROOM.labLeft] : [];

  return {
    pods,
    props,
    obstacles,
    lamps,
    activeStations: {
      gate: [
        ROOM.gate,
        ROOM.gate2,
        ROOM.board,
        ROOM.board2,
        ROOM.review,
        ROOM.reviewRight,
        ROOM.desk,
        ROOM.deskRight,
        ROOM.window,
        ROOM.windowLeft,
        ...labSeats,
      ],
      whiteboard: [
        ROOM.board,
        ROOM.board2,
        ROOM.desk,
        ROOM.review,
        ROOM.deskRight,
        ROOM.reviewRight,
        ROOM.window,
        ROOM.windowLeft,
        ...labSeats,
        ROOM.gate,
        ROOM.gate2,
      ],
      coding: [
        ROOM.desk,
        ROOM.window,
        ROOM.deskRight,
        ROOM.windowLeft,
        ...labSeats,
        ROOM.reviewRight,
        ROOM.review,
        ROOM.gate,
        ROOM.gate2,
        ROOM.board,
        ROOM.board2,
      ],
      research: [
        ROOM.deskRight,
        ROOM.desk,
        ...labSeats,
        ROOM.windowLeft,
        ROOM.window,
        ROOM.reviewRight,
        ROOM.review,
        ROOM.gate,
        ROOM.gate2,
        ROOM.board,
        ROOM.board2,
      ],
      review: [
        ROOM.review,
        ROOM.reviewRight,
        ROOM.window,
        ROOM.windowLeft,
        ...labSeatsRev,
        ROOM.desk,
        ROOM.deskRight,
        ROOM.gate,
        ROOM.gate2,
        ROOM.board,
        ROOM.board2,
      ],
    },
    idleSpots: expanded
      ? [
          ROOM.review,
          ROOM.desk,
          ROOM.reviewRight,
          ROOM.deskRight,
          ROOM.window,
          ROOM.windowLeft,
          ROOM.labLeft,
          ROOM.labRight,
          ROOM.board,
          ROOM.board2,
          ROOM.catBed,
          ROOM.counter,
          ROOM.lowerLeftPlay,
          ROOM.floorNap,
          ROOM.leftPlay,
          ROOM.rightPlay,
        ]
      : [
          ROOM.review,
          ROOM.desk,
          ROOM.board,
          ROOM.board2,
          ROOM.catBed,
          ROOM.counter,
          ROOM.floorPlay,
          ROOM.floorNap,
          ROOM.leftPlay,
          ROOM.rightPlay,
          ROOM.window,
          ROOM.reviewRight,
          ROOM.deskRight,
          ROOM.windowLeft,
        ],
    quickSpots: {
      work: ROOM.desk,
      board: ROOM.board,
      play: expanded ? ROOM.lowerLeftPlay : ROOM.floorPlay,
      nap: ROOM.catBed,
    },
  };
}

const COMPACT_LAYOUT = buildStudioLayout(false);
const EXPANDED_LAYOUT = buildStudioLayout(true);

export function getStudioLayout(expanded: boolean): StudioLayout {
  return expanded ? EXPANDED_LAYOUT : COMPACT_LAYOUT;
}

export const WHITEBOARD_RECT = {
  left: 13.0,
  top: 7.5,
  width: 21.6,
  height: 22.0,
} as const;

export const GEM_SLOTS: readonly {
  readonly x: number;
  readonly y: number;
  readonly sprite: PixelSpriteName;
}[] = [
  { x: 64.5, y: 20.0, sprite: "gemDiamond" },
  { x: 68.5, y: 20.0, sprite: "gemEmerald" },
  { x: 72.5, y: 20.0, sprite: "gemRuby" },
  { x: 76.5, y: 20.0, sprite: "gemTopaz" },
];

export const STARS = [
  { x: 39.8, y: 6.2, delay: "0.2s" },
  { x: 44.2, y: 11.4, delay: "1.6s" },
  { x: 49.6, y: 7.0, delay: "2.4s" },
  { x: 54.4, y: 14.8, delay: "0.9s" },
  { x: 57.2, y: 5.8, delay: "2.1s" },
  { x: 84.8, y: 6.8, delay: "1.2s" },
  { x: 90.2, y: 12.6, delay: "2.9s" },
  { x: 94.4, y: 8.2, delay: "0.5s" },
  { x: 87.2, y: 17.6, delay: "1.9s" },
] as const;

export const MOTES = [
  { x: 34, y: 44, delay: "0s" },
  { x: 49, y: 56, delay: "2.2s" },
  { x: 62, y: 34, delay: "4.1s" },
  { x: 78, y: 46, delay: "1.3s" },
  { x: 20, y: 36, delay: "3.3s" },
] as const;
