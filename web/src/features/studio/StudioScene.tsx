import {
  Fragment,
  useEffect,
  useId,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
  type MouseEvent,
} from "react";
import type { StudioArtifact, StudioSnapshot } from "../../api/client";
import { t } from "../../lib/i18n";
import { scoped } from "../../styles/classes";
import studioScene from "../../styles/studio-scene.module.css";
import { CatCharacter, type CatPose } from "./CatSprite";
import { PixelSprite } from "./PixelSprite";
import {
  StudioBackdrop,
  StudioFurnitureLayer,
  StudioGateBubble,
  StudioRelayLayer,
  type MonitorStatus,
  type StudioPermission,
} from "./StudioSceneLayers";
import {
  CAT_HEIGHT,
  CAT_WIDTH,
  MOTES,
  ROOM,
  ROOM_BASE_ASSET,
  getStudioLayout,
  type Point,
  type SeatId,
  type Spot,
} from "./studioLayout";
import { depthZ, spotAt } from "./studioNavigation";
import {
  activityIndicator,
  stateKind,
  stateLabel,
  stateTone,
} from "./studioState";
import type { DustPuff, PlacedCat } from "./useStudioCats";
import type { PetReaction } from "./useStudioReactions";

const cx = scoped(studioScene);

const CELEBRATION_MS = 2400;
const RIPPLE_TTL_MS = 860;

type Ripple = { readonly id: number; readonly x: number; readonly y: number };

const HEART_OFFSETS_NORMAL = [
  { dx: -16, delay: "0s", scale: 0.92 },
  { dx: 2, delay: "0.14s", scale: 1.08 },
  { dx: 18, delay: "0.28s", scale: 0.88 },
] as const;

const HEART_OFFSETS_COMBO = [
  { dx: -26, delay: "0s", scale: 0.95 },
  { dx: -12, delay: "0.09s", scale: 1.12 },
  { dx: 0, delay: "0.18s", scale: 1.24 },
  { dx: 13, delay: "0.27s", scale: 1.1 },
  { dx: 26, delay: "0.36s", scale: 0.92 },
] as const;

function headOffset(pose: CatPose): number {
  switch (pose) {
    case "nap":
      return CAT_HEIGHT * 0.56;
    case "work":
      return CAT_HEIGHT * 0.68;
    case "board":
      return CAT_HEIGHT * 0.94;
    case "alert":
      return CAT_HEIGHT * 0.96;
    default:
      return CAT_HEIGHT * 0.88;
  }
}

function hashPhaseOffset(seed: string): number {
  let hash = 0;
  for (let i = 0; i < seed.length; i++) {
    hash = (hash * 31 + seed.charCodeAt(i)) % 997;
  }
  return hash * 3;
}

export function StudioScene({
  cats,
  dustPuffs,
  expanded,
  relays,
  artifacts,
  permission,
  permissionCount,
  selectedAgentID,
  selectedArtifactID,
  reducedMotion,
  reactions,
  onSelectAgent,
  onSelectArtifact,
  onReviewPermission,
  onSpotSelect,
}: {
  cats: readonly PlacedCat[];
  dustPuffs: readonly DustPuff[];
  expanded: boolean;
  relays: StudioSnapshot["relays"];
  artifacts: StudioArtifact[];
  permission?: StudioPermission;
  permissionCount: number;
  selectedAgentID: string;
  selectedArtifactID: string;
  reducedMotion: boolean;
  reactions: Record<string, PetReaction>;
  onSelectAgent: (agentID: string) => void;
  onSelectArtifact: (artifact: StudioArtifact) => void;
  onReviewPermission: (permission: StudioPermission) => void;
  onSpotSelect: (spot: Spot) => boolean;
}) {
  const [ripples, setRipples] = useState<Ripple[]>([]);
  const [celebrating, setCelebrating] = useState<Record<string, boolean>>({});
  const seenCompleted = useRef<Set<string>>(new Set());
  const celebrationTimers = useRef<Record<string, number>>({});
  const rippleTimers = useRef<Set<number>>(new Set());
  const rippleSeq = useRef(1);
  const markerID = useId();

  useEffect(() => {
    const celeb = celebrationTimers.current;
    const rip = rippleTimers.current;
    return () => {
      for (const timer of Object.values(celeb)) window.clearTimeout(timer);
      for (const timer of rip) window.clearTimeout(timer);
      rip.clear();
    };
  }, []);

  useEffect(() => {
    if (!reducedMotion) return;
    for (const timer of Object.values(celebrationTimers.current)) {
      window.clearTimeout(timer);
    }
    celebrationTimers.current = {};
    setCelebrating({});
  }, [reducedMotion]);

  useEffect(() => {
    for (const { agent } of cats) {
      if (agent.state !== "completed") continue;
      const token = `${agent.agent_id}:${agent.run_id ?? ""}:${agent.step_id ?? ""}`;
      if (seenCompleted.current.has(token)) continue;
      seenCompleted.current.add(token);
      if (reducedMotion) continue;

      window.clearTimeout(celebrationTimers.current[agent.agent_id]);
      setCelebrating((cur) => ({ ...cur, [agent.agent_id]: true }));
      celebrationTimers.current[agent.agent_id] = window.setTimeout(() => {
        delete celebrationTimers.current[agent.agent_id];
        setCelebrating((cur) => {
          if (!cur[agent.agent_id]) return cur;
          const copy = { ...cur };
          delete copy[agent.agent_id];
          return copy;
        });
      }, CELEBRATION_MS);
    }
  }, [cats, reducedMotion]);

  const seated = useMemo(() => {
    const map = new Map<string, Point>();
    for (const item of cats) {
      if (item.motion.moving) continue;
      map.set(item.agent.agent_id, {
        x: item.motion.x,
        y: item.motion.y - headOffset(item.motion.pose) * 0.62,
      });
    }
    return map;
  }, [cats]);

  const seatStatus = useMemo(() => {
    const status = new Map<SeatId, MonitorStatus>();
    for (const { agent, motion } of cats) {
      if (motion.moving || !motion.spot.seat || motion.pose !== "work") {
        continue;
      }
      const next: MonitorStatus =
        stateKind(agent.state) === "active" ? "active" : "standby";
      if (status.get(motion.spot.seat) !== "active") {
        status.set(motion.spot.seat, next);
      }
    }
    return status;
  }, [cats]);

  const catViews = useMemo(
    () =>
      cats.map((item) => {
        const { agent, motion } = item;
        const selected = agent.agent_id === selectedAgentID;
        const resting = !motion.moving;
        const reaction = reactions[agent.agent_id];
        const isPetting = reaction?.kind === "pet";
        const isCelebrating = resting && Boolean(celebrating[agent.agent_id]);
        const seatedAtDesk = resting && Boolean(motion.spot.seat);
        const displayPose: CatPose =
          isPetting || isCelebrating ? "happy" : motion.pose;
        const spritePose: CatPose = seatedAtDesk ? "work" : displayPose;
        const active =
          stateKind(agent.state) === "active" ||
          motion.pose === "walk" ||
          motion.pose === "play" ||
          (seatedAtDesk && (isPetting || isCelebrating));
        const activity = activityIndicator(agent.state, motion.moving);
        const napping =
          resting && motion.pose === "nap" && !isPetting && !isCelebrating;
        const yarn =
          resting && motion.pose === "play" && motion.spot.yarnOffset
            ? {
                x: motion.x + motion.spot.yarnOffset.dx,
                y: motion.y + motion.spot.yarnOffset.dy,
              }
            : undefined;
        return {
          item,
          selected,
          resting,
          reaction,
          isPetting,
          isCelebrating,
          displayPose,
          spritePose,
          active,
          activity,
          napping,
          head: headOffset(spritePose),
          yarn,
        };
      }),
    [cats, selectedAgentID, reactions, celebrating],
  );

  const layout = getStudioLayout(expanded);

  const gateCat = permission
    ? cats.find(
        (item) =>
          item.agent.agent_id === permission.request.member_id ||
          (item.agent.state === "waiting_permission" &&
            item.agent.thread_id === permission.request.thread_id),
      )
    : undefined;

  const gateAnchor =
    gateCat && !gateCat.motion.moving
      ? {
          x: gateCat.motion.x,
          y: gateCat.motion.y - headOffset(gateCat.motion.pose) - 2.4,
        }
      : permission
        ? { x: ROOM.gate.x, y: ROOM.gate.y - CAT_HEIGHT * 0.96 }
        : undefined;

  const boardActive = cats.some(
    (item) => !item.motion.moving && item.motion.pose === "board",
  );
  const boardPlanning = cats.some(
    (item) =>
      !item.motion.moving &&
      item.motion.pose === "board" &&
      item.agent.state === "planning",
  );

  const handleClick = (event: MouseEvent<HTMLDivElement>) => {
    const rect = event.currentTarget.getBoundingClientRect();
    if (rect.width <= 0 || rect.height <= 0) return;
    const x = ((event.clientX - rect.left) / rect.width) * 100;
    const y = ((event.clientY - rect.top) / rect.height) * 100;
    const spot = spotAt(x, y, expanded);
    if (!spot || !onSpotSelect(spot) || reducedMotion) return;
    const id = rippleSeq.current++;
    setRipples((current) => [
      ...current.slice(-3),
      { id, x: spot.x, y: spot.y },
    ]);
    const timer = window.setTimeout(() => {
      rippleTimers.current.delete(timer);
      setRipples((current) => current.filter((item) => item.id !== id));
    }, RIPPLE_TTL_MS);
    rippleTimers.current.add(timer);
  };

  const worldStyle: CSSProperties & { "--cat-w": number } = {
    "--cat-w": CAT_WIDTH,
  };

  return (
    <div
      className={cx("studio-world")}
      style={worldStyle}
      role="group"
      aria-label={t(
        "Cocogem 像素猫猫研发室实时场景",
        "Cocogem Pixel Cat R&D Studio live scene",
      )}
      onClick={handleClick}
    >
      <img
        src={ROOM_BASE_ASSET}
        alt=""
        draggable={false}
        className={cx("studio-room-bg")}
      />

      <div
        aria-hidden="true"
        className={cx("studio-daylight")}
        data-testid="studio-daylight"
      />
      <StudioBackdrop
        lamps={layout.lamps}
        boardActive={boardActive}
        boardPlanning={boardPlanning}
        artifacts={artifacts}
        selectedArtifactID={selectedArtifactID}
        onSelectArtifact={onSelectArtifact}
      />

      {ripples.map((ripple) => (
        <span
          key={ripple.id}
          className={cx("studio-floor-ripple")}
          style={{ left: `${ripple.x}%`, top: `${ripple.y}%` }}
          aria-hidden="true"
        />
      ))}

      {dustPuffs.map((puff) => (
        <span
          key={puff.id}
          className={cx("studio-walk-dust")}
          style={{ left: `${puff.x}%`, top: `${puff.y}%` }}
          aria-hidden="true"
        />
      ))}

      <StudioFurnitureLayer
        props={layout.props}
        seatStatus={seatStatus}
        reducedMotion={reducedMotion}
      />

      {catViews.map(
        ({
          item: { agent, cat, motion },
          selected,
          resting,
          reaction,
          isPetting,
          isCelebrating,
          displayPose,
          spritePose,
          active,
          yarn,
        }) => (
          <Fragment key={agent.agent_id}>
            <button
              type="button"
              className={cx("studio-cat")}
              data-pose={displayPose}
              data-seat={resting ? motion.spot.seat : undefined}
              data-walking={motion.moving || undefined}
              data-petting={isPetting || undefined}
              data-selected={selected || undefined}
              style={{
                left: `${motion.x}%`,
                top: `${motion.y}%`,
                zIndex: motion.z,
              }}
              aria-pressed={selected}
              aria-label={agent.display_name}
              title={`${agent.display_name} · ${t(cat.zhName, cat.enName)} · ${stateLabel(agent.state)}`}
              onClick={(event) => {
                event.stopPropagation();
                onSelectAgent(agent.agent_id);
              }}
            >
              <span
                className={cx("studio-cat-shadow")}
                style={
                  motion.liftPct > 0
                    ? {
                        transform: `translateX(-50%) scale(${Math.max(0.55, 1 - motion.liftPct / 90)})`,
                        opacity: Math.max(0.12, 0.28 - motion.liftPct / 150),
                      }
                    : undefined
                }
                aria-hidden="true"
              />
              {isPetting && (
                <span
                  key={`ring-${reaction.id}`}
                  className={cx("studio-pet-ring", reaction.combo && "combo")}
                  aria-hidden="true"
                />
              )}
              <span
                key={`${reaction?.id ?? 0}-${isCelebrating ? "win" : "std"}`}
                className={cx(
                  "studio-cat-body",
                  reaction
                    ? reaction.combo
                      ? "combo-reacting"
                      : "reacting"
                    : "",
                  isCelebrating && !reaction ? "celebrating" : "",
                )}
                style={
                  motion.liftPct > 0
                    ? { transform: `translateY(-${motion.liftPct}%)` }
                    : undefined
                }
              >
                <CatCharacter
                  preset={cat}
                  pose={spritePose}
                  flip={motion.flip}
                  active={active}
                  reducedMotion={reducedMotion}
                  phaseOffsetMs={hashPhaseOffset(agent.agent_id)}
                  size="100%"
                />
              </span>
            </button>

            {yarn && (
              <span
                className={cx("studio-yarn-ball", motion.flip && "flipped")}
                style={{
                  left: `${yarn.x}%`,
                  top: `${yarn.y}%`,
                  zIndex: depthZ(yarn.y) + 2,
                }}
                aria-hidden="true"
              >
                <PixelSprite name="yarn" />
              </span>
            )}
          </Fragment>
        ),
      )}

      <StudioRelayLayer
        relays={relays}
        seated={seated}
        markerID={markerID}
        reducedMotion={reducedMotion}
      />

      {catViews.map(
        ({
          item: { agent, motion },
          selected,
          reaction,
          isPetting,
          displayPose,
          activity,
          napping,
          head,
        }) => {
          if (!activity && !reaction && !napping && !selected) return null;
          const hearts = isPetting
            ? reaction.combo
              ? HEART_OFFSETS_COMBO
              : HEART_OFFSETS_NORMAL
            : undefined;
          return (
            <span
              key={`props-${agent.agent_id}`}
              className={cx("studio-cat-props")}
              data-pose={displayPose}
              style={{
                left: `${motion.x}%`,
                top: `${motion.y - head}%`,
              }}
              aria-hidden="true"
            >
              {hearts && (
                <span
                  key={`hearts-${reaction.id}`}
                  className={cx(
                    "studio-heart-burst",
                    reaction.combo && "combo",
                  )}
                  data-testid={`pet-hearts-${agent.agent_id}`}
                >
                  {hearts.map((heart, index) => (
                    <span
                      key={`heart-${index}`}
                      className={cx("studio-heart-particle")}
                      style={{
                        marginLeft: `${heart.dx}px`,
                        animationDelay: heart.delay,
                        transform: `scale(${heart.scale})`,
                      }}
                    >
                      <PixelSprite name="heart" />
                    </span>
                  ))}
                </span>
              )}
              {activity && (
                <span
                  className={cx("studio-activity")}
                  data-state={agent.state}
                  title={activity.label}
                >
                  {activity.sprites.map((sprite, index) => (
                    <span
                      key={sprite}
                      className={cx("studio-activity-icon")}
                      style={{ animationDelay: `${index * 0.45}s` }}
                    >
                      <PixelSprite name={sprite} />
                    </span>
                  ))}
                </span>
              )}
              {napping && !activity && (
                <span className={cx("studio-zzz")}>z Z z</span>
              )}
              {selected && (
                <span
                  className={cx("studio-name-tag")}
                  data-tone={stateTone(agent.state)}
                >
                  {agent.display_name}
                </span>
              )}
              {reaction && (
                <span
                  key={reaction.id}
                  className={cx("studio-emote", reaction.combo && "combo")}
                >
                  {reaction.text}
                </span>
              )}
            </span>
          );
        },
      )}

      {permission && gateAnchor && (
        <StudioGateBubble
          permission={permission}
          permissionCount={permissionCount}
          anchor={gateAnchor}
          gateAgentName={gateCat?.agent.display_name}
          onReviewPermission={onReviewPermission}
        />
      )}

      <div className={cx("studio-ambient-front")} aria-hidden="true">
        {MOTES.map((mote, index) => (
          <span
            key={`mote-${index}`}
            className={cx("studio-mote")}
            style={{
              left: `${mote.x}%`,
              top: `${mote.y}%`,
              animationDelay: mote.delay,
            }}
          />
        ))}
      </div>
    </div>
  );
}
