import type {
  StudioArtifact,
  StudioSnapshot,
} from "../../api/client";
import { t } from "../../lib/i18n";
import { toolLabel } from "../../lib/presentation";
import { scoped } from "../../styles/classes";
import studioScene from "../../styles/studio-scene.module.css";
import { PixelSprite } from "./PixelSprite";
import {
  ASPECT,
  GEM_SLOTS,
  STARS,
  WHITEBOARD_RECT,
  type FurnitureProp,
  type LampGlow,
  type Point,
  type SeatId,
} from "./studioLayout";

const cx = scoped(studioScene);

export type MonitorStatus = "off" | "standby" | "active";
export type StudioPermission = StudioSnapshot["pending_permissions"][number];

const WHITEBOARD_NOTES = [
  { left: 10, top: 16, width: 22, height: 22, tone: "coral", delay: "0s" },
  { left: 40, top: 14, width: 24, height: 22, tone: "teal", delay: "0.2s" },
  { left: 72, top: 18, width: 20, height: 22, tone: "amber", delay: "0.4s" },
  { left: 26, top: 54, width: 26, height: 24, tone: "blue", delay: "0.55s" },
  { left: 62, top: 56, width: 24, height: 22, tone: "teal", delay: "0.75s" },
] as const;

function benchMonitorStatus(
  prop: FurnitureProp,
  seatStatus: ReadonlyMap<SeatId, MonitorStatus>,
): MonitorStatus {
  if (prop.kind !== "bench-top" || !prop.deskGlows) return "off";
  let result: MonitorStatus = "off";
  for (const glow of prop.deskGlows) {
    const status = seatStatus.get(glow.seatId);
    if (status === "active") return "active";
    if (status === "standby") result = "standby";
  }
  return result;
}

export function StudioBackdrop({
  lamps,
  boardActive,
  boardPlanning,
  artifacts,
  selectedArtifactID,
  onSelectArtifact,
}: {
  lamps: readonly LampGlow[];
  boardActive: boolean;
  boardPlanning: boolean;
  artifacts: StudioArtifact[];
  selectedArtifactID: string;
  onSelectArtifact: (artifact: StudioArtifact) => void;
}) {
  return (
    <>
      <div className={cx("studio-ambient-back")} aria-hidden="true">
        {STARS.map((star, index) => (
          <span
            key={`star-${index}`}
            className={cx("studio-star")}
            style={{
              left: `${star.x}%`,
              top: `${star.y}%`,
              animationDelay: star.delay,
            }}
          />
        ))}
        <span className={cx("studio-shooting-star")} />
        {lamps.map((lamp, index) => (
          <span
            key={`lamp-${index}`}
            className={cx("studio-lamp-glow")}
            style={{
              left: `${lamp.x}%`,
              top: `${lamp.y}%`,
              animationDelay: lamp.delay,
            }}
          />
        ))}
        <span
          className={cx(
            "studio-board-glow",
            (boardPlanning || boardActive) && "busy",
          )}
        />
      </div>

      {boardActive && (
        <div
          className={cx("studio-whiteboard-layer", boardPlanning && "planning")}
          style={{
            left: `${WHITEBOARD_RECT.left}%`,
            top: `${WHITEBOARD_RECT.top}%`,
            width: `${WHITEBOARD_RECT.width}%`,
            height: `${WHITEBOARD_RECT.height}%`,
          }}
          aria-hidden="true"
        >
          <svg
            viewBox="0 0 100 100"
            preserveAspectRatio="none"
            className={cx("studio-whiteboard-lines")}
          >
            <path d="M 32 27 H 40 M 64 27 H 72 M 52 36 V 54 M 52 65 H 62" />
          </svg>
          {WHITEBOARD_NOTES.map((note, index) => (
            <span
              key={`note-${index}`}
              className={cx("studio-board-note")}
              data-tone={note.tone}
              style={{
                left: `${note.left}%`,
                top: `${note.top}%`,
                width: `${note.width}%`,
                height: `${note.height}%`,
                animationDelay: note.delay,
              }}
            />
          ))}
        </div>
      )}

      {artifacts.slice(0, GEM_SLOTS.length).map((artifact, index) => {
        const slot = GEM_SLOTS[index];
        return (
          <button
            key={`${artifact.id}-${artifact.version}`}
            type="button"
            className={cx("studio-gem")}
            style={{
              left: `${slot.x}%`,
              top: `${slot.y}%`,
              animationDelay: `${index * 0.6}s`,
            }}
            aria-pressed={selectedArtifactID === artifact.id}
            aria-label={`${artifact.title} v${artifact.version}`}
            title={`${artifact.title} · v${artifact.version}`}
            onClick={(event) => {
              event.stopPropagation();
              onSelectArtifact(artifact);
            }}
          >
            <PixelSprite name={slot.sprite} />
          </button>
        );
      })}
      {artifacts.length > GEM_SLOTS.length && (
        <span className={cx("studio-gem-more")} aria-hidden="true">
          +{artifacts.length - GEM_SLOTS.length}
        </span>
      )}
    </>
  );
}

export function StudioFurnitureLayer({
  props,
  seatStatus,
  reducedMotion,
}: {
  props: readonly FurnitureProp[];
  seatStatus: ReadonlyMap<SeatId, MonitorStatus>;
  reducedMotion: boolean;
}) {
  return (
    <>
      {props.map((prop) => {
        const isBench = prop.kind === "bench-top";
        return (
          <div
            key={prop.id}
            className={cx("studio-prop")}
            data-prop={prop.id}
            data-monitor={
              isBench ? benchMonitorStatus(prop, seatStatus) : undefined
            }
            style={{
              left: `${prop.x}%`,
              top: `${prop.y}%`,
              width: `${prop.widthPct}%`,
              zIndex: prop.z,
              transform: "translate(-50%, -100%)",
            }}
            aria-hidden="true"
          >
            <img
              src={prop.asset}
              alt=""
              draggable={false}
              className={cx("studio-prop-img")}
            />
            {prop.deskGlows?.map((glow) => {
              const status = seatStatus.get(glow.seatId) ?? "off";
              if (status === "off") return null;
              return (
                <span
                  key={`${prop.id}-glow-${glow.seatId}`}
                  data-seat={glow.seatId}
                  data-monitor={status}
                  className={cx("studio-screen-spill", status)}
                  style={{
                    left: `${glow.left}%`,
                    top: `${glow.top}%`,
                    width: `${glow.width}%`,
                    height: `${glow.height}%`,
                  }}
                />
              );
            })}
            {prop.monitorLogos?.map((logo) => {
              const status = seatStatus.get(logo.seatId) ?? "off";
              if (status === "off") return null;
              return (
                <span
                  key={`${prop.id}-logo-${logo.seatId}`}
                  data-seat={logo.seatId}
                  data-monitor={status}
                  className={cx("studio-monitor-logo", status)}
                  style={{
                    left: `${logo.left}%`,
                    top: `${logo.top}%`,
                  }}
                />
              );
            })}
            {!reducedMotion &&
              prop.keyboardAnchors?.map((anchor) => {
                if (seatStatus.get(anchor.seatId) !== "active") return null;
                return (
                  <span
                    key={`${prop.id}-kb-${anchor.seatId}`}
                    data-seat={anchor.seatId}
                    className={cx("studio-key-sparks")}
                    style={{
                      left: `${anchor.left}%`,
                      top: `${anchor.top}%`,
                    }}
                  >
                    <span className={cx("studio-key-spark")} />
                    <span className={cx("studio-key-spark")} />
                  </span>
                );
              })}
          </div>
        );
      })}
    </>
  );
}

export function StudioRelayLayer({
  relays,
  seated,
  markerID,
  reducedMotion,
}: {
  relays: StudioSnapshot["relays"];
  seated: ReadonlyMap<string, Point>;
  markerID: string;
  reducedMotion: boolean;
}) {
  if (relays.length === 0) return null;
  return (
    <svg
      viewBox="0 0 160 100"
      className={cx("studio-relays")}
      aria-hidden="true"
    >
      <defs>
        <marker
          id={markerID}
          markerWidth="3.2"
          markerHeight="3.2"
          markerUnits="userSpaceOnUse"
          viewBox="0 0 4 4"
          refX="3.2"
          refY="2"
          orient="auto"
        >
          <path d="M0,0.4 L3.8,2 L0,3.6 Z" fill="#5eead4" />
        </marker>
      </defs>
      {relays.map((relay) => {
        const from = seated.get(relay.from_agent_id);
        const to = seated.get(relay.to_agent_id);
        if (!from || !to) return null;
        const x1 = from.x * ASPECT + 2.5;
        const x2 = to.x * ASPECT - 3;
        const y1 = from.y;
        const y2 = to.y;
        const mx = (x1 + x2) / 2;
        const my = Math.min(y1, y2) - 9;
        const d = `M ${x1} ${y1} Q ${mx} ${my} ${x2} ${y2}`;
        const live =
          relay.status !== "completed" && relay.status !== "succeeded";
        return (
          <g key={`${relay.run_id}-${relay.step_id}-${relay.from_agent_id}`}>
            <path d={d} className={cx("studio-relay-glow", live && "live")} />
            <path
              d={d}
              className={cx("studio-relay-path", live && "live")}
              markerEnd={`url(#${markerID})`}
            />
            {live && !reducedMotion && (
              <g className={cx("studio-relay-doc")}>
                <animateMotion dur="2.6s" repeatCount="indefinite" path={d} />
                <rect x="-1.6" y="-2" width="3.2" height="4" rx="0.4" />
                <path d="M -0.9 -0.9 H 0.9 M -0.9 0.1 H 0.9 M -0.9 1.1 H 0.4" />
              </g>
            )}
          </g>
        );
      })}
    </svg>
  );
}

export function StudioGateBubble({
  permission,
  permissionCount,
  anchor,
  gateAgentName,
  onReviewPermission,
}: {
  permission: StudioPermission;
  permissionCount: number;
  anchor: Point;
  gateAgentName?: string;
  onReviewPermission: (permission: StudioPermission) => void;
}) {
  const actorName = permission.agent_name || gateAgentName;
  return (
    <div
      className={cx("studio-gate-bubble")}
      style={{ left: `${anchor.x}%`, top: `${anchor.y}%` }}
      role="region"
      aria-label={t("研发室待审批请求", "Studio pending approval")}
      onClick={(event) => event.stopPropagation()}
    >
      <span className={cx("studio-gate-dot")} aria-hidden="true" />
      <span className={cx("studio-gate-text")}>
        <strong>
          {t("门禁审批", "Permission")}
          {actorName && ` · ${actorName}`}
        </strong>
        <span>
          {permission.request.operation_summary ||
            permission.request.reason ||
            toolLabel(permission.request.tool_name)}
        </span>
      </span>
      {permissionCount > 1 && (
        <span className={cx("studio-gate-count")}>+{permissionCount - 1}</span>
      )}
      <button
        type="button"
        className={cx("studio-gate-approve")}
        onClick={() => onReviewPermission(permission)}
      >
        {t("审批", "Review")}
      </button>
    </div>
  );
}
