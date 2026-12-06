import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { StudioAgentActivity } from "../../api/client";
import { resolveStudioCat, type CatPreset } from "../../lib/cats";
import { assignStudioSpots } from "./studioAssignment";
import {
  ROOM,
  getStudioLayout,
  type Point,
  type Spot,
} from "./studioLayout";
import {
  settledMotion,
  startRoute,
  stepMotion,
  type CatMotion,
} from "./studioMotion";
import { roomDistance, sameSpot } from "./studioNavigation";
import { isWorkingState, stateKind } from "./studioState";

const MIN_ROAM_SPACING = 9;
const ROAM_INTERVAL_MS = 6800;
const DUST_TTL_MS = 520;

export interface DustPuff {
  readonly id: number;
  readonly x: number;
  readonly y: number;
}

export interface PlacedCat {
  readonly agent: StudioAgentActivity;
  readonly cat: CatPreset;
  readonly motion: CatMotion;
}

function nowPerfMs(): number {
  return typeof performance !== "undefined" ? performance.now() : Date.now();
}

export function useStudioCats(
  agents: StudioAgentActivity[],
  reducedMotion: boolean,
) {
  const [motions, setMotions] = useState<Record<string, CatMotion>>({});
  const [idleTargets, setIdleTargets] = useState<Record<string, Spot>>({});
  const [dustPuffs, setDustPuffs] = useState<DustPuff[]>([]);

  const motionsRef = useRef<Record<string, CatMotion>>(motions);
  const agentsRef = useRef(agents);
  agentsRef.current = agents;
  const dustSeq = useRef(1);
  const dustTimers = useRef<Set<number>>(new Set());

  const commitMotions = useCallback((next: Record<string, CatMotion>) => {
    motionsRef.current = next;
    setMotions(next);
  }, []);

  useEffect(() => {
    const timers = dustTimers.current;
    return () => {
      for (const timer of timers) window.clearTimeout(timer);
      timers.clear();
    };
  }, []);

  const spawnDust = useCallback(
    (point: Point) => {
      if (reducedMotion) return;
      const id = dustSeq.current++;
      setDustPuffs((current) => [
        ...current.slice(-14),
        { id, x: point.x, y: point.y },
      ]);
      const timer = window.setTimeout(() => {
        dustTimers.current.delete(timer);
        setDustPuffs((current) => current.filter((item) => item.id !== id));
      }, DUST_TTL_MS);
      dustTimers.current.add(timer);
    },
    [reducedMotion],
  );

  // Prune stale idleTargets when members leave or start working.
  useEffect(() => {
    const activeIds = new Set(agents.map((agent) => agent.agent_id));
    const workingIds = new Set(
      agents
        .filter((agent) => isWorkingState(agent.state))
        .map((agent) => agent.agent_id),
    );
    setIdleTargets((current) => {
      let pruned = false;
      const next: Record<string, Spot> = {};
      for (const [id, spot] of Object.entries(current)) {
        if (!activeIds.has(id) || workingIds.has(id)) {
          pruned = true;
          continue;
        }
        next[id] = spot;
      }
      return pruned ? next : current;
    });
  }, [agents]);

  const { spots: desired, expanded } = useMemo(
    () => assignStudioSpots(agents, idleTargets),
    [agents, idleTargets],
  );
  const expandedRef = useRef(expanded);
  expandedRef.current = expanded;

  useEffect(() => {
    const nowMs = nowPerfMs();
    const current = motionsRef.current;
    const activeIds = new Set(agents.map((agent) => agent.agent_id));
    let changed = false;
    const next: Record<string, CatMotion> = {};

    for (const [id, motion] of Object.entries(current)) {
      if (activeIds.has(id)) {
        next[id] = motion;
      } else {
        changed = true;
      }
    }

    for (const agent of agents) {
      const target = desired[agent.agent_id];
      if (!target) continue;
      const prev = next[agent.agent_id];
      if (!prev || reducedMotion) {
        if (
          !prev ||
          prev.moving ||
          !sameSpot(prev, target) ||
          prev.pose !== target.pose ||
          prev.flip !== target.flip ||
          prev.spot.id !== target.id
        ) {
          next[agent.agent_id] = settledMotion(target, prev?.arrived ?? 0);
          changed = true;
        }
        continue;
      }
      const alreadyTargeting =
        sameSpot(prev.spot, target) &&
        prev.spot.id === target.id &&
        prev.spot.pose === target.pose &&
        prev.spot.flip === target.flip;
      if (!alreadyTargeting) {
        next[agent.agent_id] = startRoute(prev, target, nowMs, expanded);
        changed = true;
      }
    }

    if (changed) {
      commitMotions(next);
    }
  }, [agents, desired, expanded, reducedMotion, commitMotions]);

  const anyMoving = useMemo(
    () => Object.values(motions).some((motion) => motion.moving),
    [motions],
  );

  useEffect(() => {
    if (reducedMotion || !anyMoving) return;
    let rafId = 0;
    const frame = () => {
      const nowMs = nowPerfMs();
      const current = motionsRef.current;
      const next: Record<string, CatMotion> = {};
      const dusts: Point[] = [];
      let changed = false;
      let stillMoving = false;
      for (const [agentID, motion] of Object.entries(current)) {
        if (!motion.moving) {
          next[agentID] = motion;
          continue;
        }
        const stepped = stepMotion(motion, nowMs, (point) => dusts.push(point));
        next[agentID] = stepped;
        if (stepped !== motion) changed = true;
        if (stepped.moving) stillMoving = true;
      }
      if (changed) {
        commitMotions(next);
      }
      for (const point of dusts) {
        spawnDust(point);
      }
      if (stillMoving) {
        rafId = window.requestAnimationFrame(frame);
      }
    };
    rafId = window.requestAnimationFrame(frame);
    return () => window.cancelAnimationFrame(rafId);
  }, [anyMoving, reducedMotion, spawnDust, commitMotions]);

  useEffect(() => {
    if (reducedMotion || agents.length === 0) return;
    const timer = window.setInterval(() => {
      const idle = agentsRef.current.filter(
        (agent) => stateKind(agent.state) === "idle",
      );
      if (idle.length === 0) return;
      const chosen = idle[Math.floor(Math.random() * idle.length)];
      const motion = motionsRef.current[chosen.agent_id];
      if (!motion || motion.moving) return;
      const others = agentsRef.current
        .filter((agent) => agent.agent_id !== chosen.agent_id)
        .map((agent) => motionsRef.current[agent.agent_id])
        .filter((item): item is CatMotion => Boolean(item));
      const options = getStudioLayout(expandedRef.current).idleSpots.filter(
        (spot) =>
          !sameSpot(spot, motion.spot) &&
          others.every(
            (other) => roomDistance(spot, other.spot) > MIN_ROAM_SPACING,
          ),
      );
      if (options.length === 0) return;
      const next = options[Math.floor(Math.random() * options.length)];
      setIdleTargets((current) => ({ ...current, [chosen.agent_id]: next }));
    }, ROAM_INTERVAL_MS);
    return () => window.clearInterval(timer);
  }, [agents.length, reducedMotion]);

  const placed = useMemo<PlacedCat[]>(
    () =>
      agents.map((agent) => ({
        agent,
        cat: resolveStudioCat(agent.avatar, agent.handle || agent.display_name),
        motion:
          motions[agent.agent_id] ??
          settledMotion(
            desired[agent.agent_id] ??
              (expanded ? ROOM.lowerLeftPlay : ROOM.floorPlay),
          ),
      })),
    [agents, motions, desired, expanded],
  );

  const sendTo = useCallback((agentID: string, spot: Spot) => {
    setIdleTargets((current) => ({ ...current, [agentID]: spot }));
  }, []);

  const reset = useCallback(() => {
    setIdleTargets({});
    commitMotions({});
    setDustPuffs([]);
  }, [commitMotions]);

  return { placed, dustPuffs, expanded, sendTo, reset };
}
