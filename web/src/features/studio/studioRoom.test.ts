import { describe, expect, it } from "vitest";
import { CAT_PRESETS } from "../../lib/cats";
import {
  IDLE_HOME,
  assignStudioSpots,
  type StudioAgentTargetInput,
} from "./studioAssignment";
import {
  CORRIDOR_EDGES,
  CORRIDOR_NODES,
  CORRIDOR_NODE_IDS,
  PODS,
  ROOM,
  getStudioLayout,
  type Point,
  type PodId,
  type Spot,
} from "./studioLayout";
import { settledMotion, startRoute, stepMotion } from "./studioMotion";
import {
  depthZ,
  findCorridorPath,
  isElevatedSurface,
  isWalkablePoint,
  planCatRoute,
  pointInRect,
  roomDistance,
  segmentClearOfObstacles,
  spotAt,
} from "./studioNavigation";

function propById(id: string, expanded = true) {
  const found = getStudioLayout(expanded).props.find((prop) => prop.id === id);
  if (!found) throw new Error(`Missing furniture prop: ${id}`);
  return found;
}

function makeAgent(
  index: number,
  state: string,
  station: string,
): StudioAgentTargetInput {
  const preset = CAT_PRESETS[index % CAT_PRESETS.length];
  return {
    agent_id: `ag-${index + 1}`,
    display_name:
      index < CAT_PRESETS.length ? preset.zhName : `Custom Cat ${index + 1}`,
    handle:
      index < CAT_PRESETS.length ? preset.id : `custom-cat-${index + 1}`,
    avatar: index < CAT_PRESETS.length ? preset.value : undefined,
    state,
    station,
  };
}

function defaultFiveIdleAgents(): StudioAgentTargetInput[] {
  const breeds = ["ragdoll", "maine", "orange", "tuxedo", "calico"] as const;
  return breeds.map((breed) => {
    const preset = CAT_PRESETS.find((item) => item.id === breed)!;
    return {
      agent_id: `ag-${breed}`,
      display_name: preset.zhName,
      handle: preset.id,
      avatar: preset.value,
      state: "idle",
      station: "idle",
    };
  });
}

describe("studio navigation, layout, assignment, and motion", () => {
  it("keeps every corridor node and edge strictly outside furniture obstacles in both 3-pod and 4-pod modes", () => {
    for (const expanded of [false, true]) {
      const { obstacles } = getStudioLayout(expanded);
      for (const id of CORRIDOR_NODE_IDS) {
        const node = CORRIDOR_NODES[id];
        expect(
          isWalkablePoint(node, expanded),
          `node ${id} should be walkable (expanded=${expanded})`,
        ).toBe(true);
        for (const rect of obstacles) {
          expect(
            pointInRect(node, rect),
            `node ${id} overlaps obstacle ${JSON.stringify(rect)} (expanded=${expanded})`,
          ).toBe(false);
        }
      }

      for (const [from, to] of CORRIDOR_EDGES) {
        expect(
          segmentClearOfObstacles(
            CORRIDOR_NODES[from],
            CORRIDOR_NODES[to],
            expanded,
          ),
          `edge ${from} -> ${to} intersects an obstacle (expanded=${expanded})`,
        ).toBe(true);
      }
    }
  });

  it("routes every active station to every other active station without crossing obstacles in both modes", () => {
    for (const expanded of [false, true]) {
      const allStations: readonly Spot[] = Object.values(ROOM);
      const stations = allStations.filter((spot) => {
        if (!expanded && spot.deskPropId === "podCLBench") return false;
        if (expanded && spot.id === "floorPlay") return false;
        return true;
      });

      for (const from of stations) {
        for (const to of stations) {
          if (from.id === to.id) continue;

          const path = findCorridorPath(
            from,
            to,
            from.approach,
            to.approach,
            expanded,
          );
          expect(
            path.length,
            `path ${from.id} -> ${to.id} should not be empty (expanded=${expanded})`,
          ).toBeGreaterThan(0);

          const walkStart: Point = isWalkablePoint(from, expanded)
            ? from
            : CORRIDOR_NODES[from.approach];
          const expectedEnd: Point = isWalkablePoint(to, expanded)
            ? to
            : CORRIDOR_NODES[to.approach];

          expect(
            roomDistance(path[path.length - 1], expectedEnd),
            `path ${from.id} -> ${to.id} should arrive at destination/approach`,
          ).toBeLessThan(0.8);

          let cursor = walkStart;
          for (const waypoint of path) {
            expect(
              segmentClearOfObstacles(cursor, waypoint, expanded),
              `segment (${cursor.x},${cursor.y}) -> (${waypoint.x},${waypoint.y}) on ${from.id} -> ${to.id} hit obstacle (expanded=${expanded})`,
            ).toBe(true);
            cursor = waypoint;
          }

          const route = planCatRoute(
            from,
            from.surface,
            from.approach,
            to,
            expanded,
          );
          expect(Boolean(route.dismountTo)).toBe(
            isElevatedSurface(from.surface),
          );
          expect(Boolean(route.mountTo)).toBe(isElevatedSurface(to.surface));
          let routeCursor: Point = route.dismountTo ?? from;
          for (const waypoint of route.walkWaypoints) {
            expect(
              segmentClearOfObstacles(routeCursor, waypoint, expanded),
              `route walk segment on ${from.id} -> ${to.id} hit obstacle (expanded=${expanded})`,
            ).toBe(true);
            routeCursor = waypoint;
          }
        }
      }
    }
  });

  it("enforces exact 4-layer occlusion for every pod plus gate counter and cat bed", () => {
    const podIds: readonly PodId[] = ["podUL", "podUR", "podLR", "podCL"];
    for (const id of podIds) {
      const pod = PODS[id];
      const leftChair = propById(`${id}ChairLeft`, true);
      const rightChair = propById(`${id}ChairRight`, true);
      const benchTop = propById(`${id}Bench`, true);
      const benchFront = propById(`${id}Front`, true);
      const leftCatZ = depthZ(pod.leftSeat.y, pod.leftSeat.seatZ);
      const rightCatZ = depthZ(pod.rightSeat.y, pod.rightSeat.seatZ);

      expect(leftChair.z).toBeLessThan(benchTop.z);
      expect(rightChair.z).toBeLessThan(benchTop.z);
      expect(benchTop.z).toBeLessThan(leftCatZ);
      expect(benchTop.z).toBeLessThan(rightCatZ);
      expect(leftCatZ).toBeLessThan(benchFront.z);
      expect(rightCatZ).toBeLessThan(benchFront.z);
    }

    const propCounter = propById("propCounter", true);
    const gateZ = depthZ(ROOM.gate.y);
    const gate2Z = depthZ(ROOM.gate2.y);
    const counterNapZ = depthZ(ROOM.counter.y, ROOM.counter.seatZ);
    expect(gateZ).toBeLessThan(propCounter.z);
    expect(gate2Z).toBeLessThan(propCounter.z);
    expect(propCounter.z).toBeLessThan(counterNapZ);

    const catBedBack = propById("catBedBack", true);
    const catBedFront = propById("catBedFront", true);
    const catBedNapZ = depthZ(ROOM.catBed.y, ROOM.catBed.seatZ);
    expect(catBedBack.z).toBeLessThan(catBedNapZ);
    expect(catBedNapZ).toBeLessThan(catBedFront.z);

    expect(IDLE_HOME.ragdoll).toBe(ROOM.review);
    expect(ROOM.review.seat).toBe("review");
    expect(ROOM.review.pose).toBe("work");
    expect(Math.abs(ROOM.board2.x - ROOM.board.x)).toBeGreaterThanOrEqual(8.4);
    expect(Math.abs(ROOM.gate2.x - ROOM.gate.x)).toBeGreaterThanOrEqual(8.4);
    expect(PODS.podLR.hitRect.maxX).toBeLessThanOrEqual(92.5);
  });

  it("scales adaptively from 3 pods (<=6 members) to 4 pods (7+ members)", () => {
    const sixIdle = Array.from({ length: 6 }, (_, i) =>
      makeAgent(i, "idle", "idle"),
    );
    const compact = assignStudioSpots(sixIdle);
    expect(compact.expanded).toBe(false);
    expect(
      getStudioLayout(compact.expanded).props.some(
        (prop) => prop.id === "podCLBench",
      ),
    ).toBe(false);
    expect(getStudioLayout(compact.expanded).lamps).toHaveLength(3);

    const sevenIdle = Array.from({ length: 7 }, (_, i) =>
      makeAgent(i, "idle", "idle"),
    );
    const expanded = assignStudioSpots(sevenIdle);
    expect(expanded.expanded).toBe(true);
    expect(
      getStudioLayout(expanded.expanded).props.some(
        (prop) => prop.id === "podCLBench",
      ),
    ).toBe(true);
    expect(getStudioLayout(expanded.expanded).lamps).toHaveLength(4);
  });

  it("prioritizes explicit idle targets and preserves requested pose on fallback", () => {
    const five = defaultFiveIdleAgents();

    // Tuxedo asks to work at ROOM.desk (occupied passively by Maine):
    // Tuxedo must get a work seat, and Maine keeps another work seat.
    const tuxedoWork = assignStudioSpots(five, { "ag-tuxedo": ROOM.desk });
    expect(tuxedoWork.spots["ag-tuxedo"].pose).toBe("work");
    expect(tuxedoWork.spots["ag-tuxedo"].id).toBe("desk");
    expect(tuxedoWork.spots["ag-maine"].pose).toBe("work");

    // Calico asks to draw on the whiteboard (ROOM.board is Orange's passive home):
    // Calico gets ROOM.board and Orange falls back to ROOM.board2, both "board".
    const calicoBoard = assignStudioSpots(five, { "ag-calico": ROOM.board });
    expect(calicoBoard.spots["ag-calico"].pose).toBe("board");
    expect(calicoBoard.spots["ag-calico"].id).toBe("board");
    expect(calicoBoard.spots["ag-orange"].pose).toBe("board");
  });

  it("sanitizes stale idle targets cleanly across 3-pod and 4-pod transitions", () => {
    const sevenIdle = Array.from({ length: 7 }, (_, i) =>
      makeAgent(i, "idle", "idle"),
    );
    // Custom floor click made in compact 3-pod mode right where podCL sits in 4-pod mode.
    const compactClick = spotAt(36, 76, false)!;
    expect(compactClick.surface).toBe("floor");
    expect(isWalkablePoint(compactClick, true)).toBe(false);

    const expanded = assignStudioSpots(sevenIdle, { "ag-1": compactClick });
    expect(expanded.expanded).toBe(true);
    expect(isWalkablePoint(expanded.spots["ag-1"], true)).toBe(true);

    // Shrinking back from 7 -> 5 members must return compact mode even with a podCL idle target.
    const fiveIdle = defaultFiveIdleAgents();
    const shrunk = assignStudioSpots(fiveIdle, { "ag-ragdoll": ROOM.labLeft });
    expect(shrunk.expanded).toBe(false);
    expect(shrunk.spots["ag-ragdoll"].deskPropId).not.toBe("podCLBench");
  });

  it("assigns 10 simultaneously active mixed-role cats to unique work stations with zero nap or play", () => {
    const agents: StudioAgentTargetInput[] = [
      makeAgent(0, "reviewing", "review"),
      makeAgent(1, "reviewing", "review"),
      makeAgent(2, "coding", "coding"),
      makeAgent(3, "coding", "coding"),
      makeAgent(4, "coding", "coding"),
      makeAgent(5, "researching", "research"),
      makeAgent(6, "researching", "research"),
      makeAgent(7, "researching", "research"),
      makeAgent(8, "planning", "whiteboard"),
      makeAgent(9, "waiting_permission", "gate"),
    ];

    const { spots, expanded } = assignStudioSpots(agents);
    expect(expanded).toBe(true);

    const assigned = agents.map((agent) => spots[agent.agent_id]);
    expect(assigned).toHaveLength(10);
    for (const spot of assigned) {
      expect(spot).toBeDefined();
      expect(spot.pose).not.toBe("nap");
      expect(spot.pose).not.toBe("play");
    }

    expect(spots["ag-10"].id).toBe("gate");
    expect(spots["ag-10"].pose).toBe("alert");
    expect(spots["ag-9"].pose).toBe("board");

    const seatedDesks = assigned.filter((spot) => spot.pose === "work");
    expect(seatedDesks).toHaveLength(8);
    expect(new Set(seatedDesks.map((spot) => spot.seat)).size).toBe(8);

    for (let i = 0; i < assigned.length; i++) {
      for (let j = i + 1; j < assigned.length; j++) {
        expect(roomDistance(assigned[i], assigned[j])).toBeGreaterThan(7);
      }
    }
  });

  it("assigns 10, 14, and 22 active cats (including synthetic lanes) without obstacle overlap", () => {
    for (const count of [10, 14, 22]) {
      const active = Array.from({ length: count }, (_, i) =>
        makeAgent(
          i,
          i === count - 1 ? "failed" : "coding",
          i === count - 1 ? "idle" : "coding",
        ),
      );
      const result = assignStudioSpots(active);
      expect(result.expanded).toBe(true);
      const assigned = active.map((agent) => result.spots[agent.agent_id]);
      expect(new Set(assigned.map((spot) => spot.id)).size).toBe(count);
      for (const spot of assigned) {
        expect(spot.pose).not.toBe("nap");
        expect(spot.pose).not.toBe("play");
        if (spot.id.startsWith("overflow-")) {
          expect(
            isWalkablePoint(spot, true),
            `synthetic spot ${spot.id} must be walkable`,
          ).toBe(true);
        }
      }
      if (count <= 14) {
        for (let i = 0; i < assigned.length; i++) {
          for (let j = i + 1; j < assigned.length; j++) {
            expect(roomDistance(assigned[i], assigned[j])).toBeGreaterThan(7);
          }
        }
      }
    }
  });

  it("retargets mid-dismount and mid-mount hops safely without walking through obstacles", () => {
    const noopDust = () => {};

    // Start seated at ROOM.review, begin dismounting toward ROOM.floorPlay,
    // then retarget mid-air to ROOM.desk.
    let motion = settledMotion(ROOM.review);
    motion = startRoute(motion, ROOM.floorPlay, 0, false);
    expect(motion.phase.kind).toBe("dismounting");

    motion = stepMotion(motion, 120, noopDust);
    expect(motion.phase.kind).toBe("dismounting");
    expect(motion.liftPct).toBeGreaterThan(0);

    const retargetedDismount = startRoute(motion, ROOM.desk, 120, false);
    expect(retargetedDismount.phase.kind).toBe("dismounting");
    expect(retargetedDismount.spot.id).toBe("desk");

    let cursor = retargetedDismount;
    for (let now = 140; now <= 8000 && cursor.moving; now += 40) {
      cursor = stepMotion(cursor, now, noopDust);
    }
    expect(cursor.moving).toBe(false);
    expect(cursor.spot.id).toBe("desk");

    // Now test retargeting mid-mount onto ROOM.review back to ROOM.board.
    let mountTest = settledMotion(ROOM.floorPlay);
    mountTest = startRoute(mountTest, ROOM.review, 0, false);
    let now = 0;
    while (mountTest.phase.kind !== "mounting" && now < 8000) {
      now += 40;
      mountTest = stepMotion(mountTest, now, noopDust);
    }
    expect(mountTest.phase.kind).toBe("mounting");

    now += 100;
    mountTest = stepMotion(mountTest, now, noopDust);
    expect(mountTest.liftPct).toBeGreaterThan(0);

    mountTest = startRoute(mountTest, ROOM.board, now, false);
    expect(mountTest.phase.kind).toBe("dismounting");
    expect(mountTest.spot.id).toBe("board");
    expect(mountTest.liftPct).toBeGreaterThan(0);

    while (mountTest.moving && now < 16000) {
      now += 40;
      mountTest = stepMotion(mountTest, now, noopDust);
    }
    expect(mountTest.moving).toBe(false);
    expect(mountTest.spot.id).toBe("board");
  });

  it("maps clicks on pod left/right seats, stations, and open floor cleanly while rejecting walls and edge obstacles", () => {
    expect(spotAt(22, 20, false)).toBe(ROOM.board);
    expect(spotAt(20, 52, false)).toBe(ROOM.desk);
    expect(spotAt(35, 52, false)).toBe(ROOM.deskRight);
    expect(spotAt(65, 50, false)).toBe(ROOM.review);
    expect(spotAt(78, 50, false)).toBe(ROOM.reviewRight);
    expect(spotAt(70, 74, false)).toBe(ROOM.windowLeft);
    expect(spotAt(82, 74, false)).toBe(ROOM.window);
    expect(spotAt(13, 80, false)).toBe(ROOM.catBed);
    expect(spotAt(59, 90, false)).toBe(ROOM.counter);

    const openCenterCompact = spotAt(36, 76, false);
    expect(openCenterCompact).toBeDefined();
    expect(openCenterCompact?.pose).toBe("play");
    expect(openCenterCompact?.surface).toBe("floor");
    expect(
      segmentClearOfObstacles(
        CORRIDOR_NODES[openCenterCompact!.approach],
        openCenterCompact!,
        false,
      ),
    ).toBe(true);

    expect(spotAt(36, 76, true)).toBe(ROOM.labLeft);
    expect(spotAt(48, 76, true)).toBe(ROOM.labRight);

    const openFloorExpanded = spotAt(33, 90, true);
    expect(openFloorExpanded).toBeDefined();
    expect(openFloorExpanded?.pose).toBe("play");
    expect(
      segmentClearOfObstacles(
        CORRIDOR_NODES[openFloorExpanded!.approach],
        openFloorExpanded!,
        true,
      ),
    ).toBe(true);

    const rugSpot = spotAt(22.5, 84, true);
    expect(rugSpot).toBeDefined();
    expect(rugSpot?.pose).toBe("nap");

    expect(spotAt(50, 15, false)).toBeUndefined();
    expect(spotAt(2, 55, false)).toBeUndefined();
    expect(spotAt(98, 55, false)).toBeUndefined();
    expect(spotAt(4.2, 44, false)).toBeUndefined();
  });
});
