import {
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type CSSProperties,
  type ReactNode,
} from "react";
import { GemIcon } from "../../components/ui/Icon";
import { t } from "../../lib/i18n";
import shell from "../../styles/prism-shell.module.css";

export type GemBurstEvent = {
  id: number;
  label: string;
  color: "diamond" | "emerald" | "ruby" | "topaz";
};

export interface SlidingTabOption<T extends string> {
  id: T;
  label: string;
  icon?: ReactNode;
  badge?: number;
}

export function SlidingTabs<T extends string>({
  items,
  value,
  onChange,
  compact = false,
  ariaLabel,
  className = "",
}: {
  items: readonly SlidingTabOption<T>[];
  value: T;
  onChange: (id: T) => void;
  compact?: boolean;
  ariaLabel: string;
  className?: string;
}) {
  const containerRef = useRef<HTMLDivElement>(null);
  const btnRefs = useRef<Record<string, HTMLButtonElement | null>>({});
  const [thumb, setThumb] = useState<{
    left: number;
    width: number;
    ready: boolean;
  }>({ left: 0, width: 0, ready: false });

  useLayoutEffect(() => {
    const measure = () => {
      const container = containerRef.current;
      const active = btnRefs.current[value];
      if (!container || !active) return;
      // Read layout coordinates even while a deck is scaling into view.
      setThumb({
        left: active.offsetLeft,
        width: active.offsetWidth,
        ready: true,
      });
    };
    measure();
    const ro =
      typeof ResizeObserver !== "undefined"
        ? new ResizeObserver(measure)
        : null;
    if (containerRef.current && ro) {
      ro.observe(containerRef.current);
      for (const button of Object.values(btnRefs.current)) {
        if (button) ro.observe(button);
      }
    }
    window.addEventListener("resize", measure);
    return () => {
      ro?.disconnect();
      window.removeEventListener("resize", measure);
    };
  }, [value, items.length]);

  return (
    <div
      ref={containerRef}
      role="tablist"
      aria-label={ariaLabel}
      onKeyDown={(event) => {
        const index = items.findIndex((item) => item.id === value);
        const last = items.length - 1;
        let next: number;
        switch (event.key) {
          case "ArrowRight":
            next = index === last ? 0 : index + 1;
            break;
          case "ArrowLeft":
            next = index <= 0 ? last : index - 1;
            break;
          case "Home":
            next = 0;
            break;
          case "End":
            next = last;
            break;
          default:
            return;
        }
        event.preventDefault();
        const item = items[next];
        if (item) {
          btnRefs.current[item.id]?.focus();
          onChange(item.id);
        }
      }}
      className={`${shell.slidingTabs} ${compact ? shell.slidingTabsCompact : ""} ${className}`}
    >
      <span
        aria-hidden="true"
        className={shell.slidingThumb}
        style={{
          width: thumb.width,
          transform: `translate3d(${thumb.left}px, 0, 0)`,
          opacity: thumb.ready ? 1 : 0,
        }}
      />
      {items.map((item) => {
        const selected = item.id === value;
        return (
          <button
            key={item.id}
            ref={(el) => {
              btnRefs.current[item.id] = el;
            }}
            type="button"
            role="tab"
            aria-selected={selected}
            tabIndex={selected ? 0 : -1}
            className={shell.tabBtn}
            onClick={() => onChange(item.id)}
          >
            {item.icon}
            <span>{item.label}</span>
            {item.badge !== undefined && item.badge > 0 && (
              <span
                aria-hidden="true"
                data-testid={`tab-badge-${item.id}`}
                className={`${shell.tabBadge} tabular`}
              >
                {item.badge}
              </span>
            )}
          </button>
        );
      })}
    </div>
  );
}

export function AnimatedNumber({
  value,
  decimals = 0,
  duration = 380,
  prefix = "",
  suffix = "",
  className = "",
}: {
  value: number;
  decimals?: number;
  duration?: number;
  prefix?: string;
  suffix?: string;
  className?: string;
}) {
  const [display, setDisplay] = useState(value);
  const fromRef = useRef(value);

  useEffect(() => {
    const startVal = fromRef.current;
    const delta = value - startVal;
    if (Math.abs(delta) < 0.001) {
      setDisplay(value);
      return;
    }
    const reduced =
      typeof window !== "undefined" &&
      window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;
    if (reduced) {
      fromRef.current = value;
      setDisplay(value);
      return;
    }
    const startTime = performance.now();
    let raf = 0;
    const tick = (now: number) => {
      const p = Math.min(1, (now - startTime) / duration);
      const eased = p === 1 ? 1 : 1 - Math.pow(2, -10 * p);
      const next = startVal + delta * eased;
      fromRef.current = next;
      setDisplay(next);
      if (p < 1) {
        raf = requestAnimationFrame(tick);
      } else {
        fromRef.current = value;
      }
    };
    raf = requestAnimationFrame(tick);
    return () => cancelAnimationFrame(raf);
  }, [value, duration]);

  const formatted =
    decimals > 0
      ? display.toFixed(decimals)
      : Math.round(display).toLocaleString("zh-CN");

  return (
    <span className={`tabular ${className}`}>
      {prefix}
      {formatted}
      {suffix}
    </span>
  );
}

export function Collapse({
  open,
  children,
  className = "",
}: {
  open: boolean;
  children: ReactNode;
  className?: string;
}) {
  return (
    <div
      className={`${shell.collapse} ${open ? shell.collapseOpen : ""} ${className}`}
      aria-hidden={!open || undefined}
      inert={!open || undefined}
    >
      <div>{children}</div>
    </div>
  );
}

export function GemBurstOverlay({ event }: { event: GemBurstEvent | null }) {
  const [visible, setVisible] = useState<GemBurstEvent | null>(null);

  useEffect(() => {
    if (!event) return;
    setVisible(event);
    const id = window.setTimeout(() => setVisible(null), 1550);
    return () => window.clearTimeout(id);
  }, [event]);

  if (!visible) return null;

  const shardColor = {
    diamond: "#79b8ff",
    emerald: "#38c9b0",
    ruby: "#f06d7d",
    topaz: "#f0b64e",
  }[visible.color];

  const shards = Array.from({ length: 14 }, (_, idx) => {
    const angle = (idx / 14) * Math.PI * 2;
    const dist = 76 + (idx % 3) * 28;
    return {
      id: idx,
      tx: `${Math.round(Math.cos(angle) * dist)}px`,
      ty: `${Math.round(Math.sin(angle) * dist)}px`,
      rot: `${(idx % 2 === 0 ? 1 : -1) * (90 + idx * 14)}deg`,
      size: 6 + (idx % 3) * 3,
    };
  });

  return (
    <div
      aria-live="polite"
      style={{
        position: "fixed",
        inset: 0,
        zIndex: 130,
        display: "flex",
        alignItems: "center",
        justifyContent: "center",
        pointerEvents: "none",
      }}
    >
      <div
        style={{
          position: "relative",
          display: "flex",
          flexDirection: "column",
          alignItems: "center",
          gap: 12,
        }}
      >
        <div
          style={{
            position: "absolute",
            width: 120,
            height: 120,
            borderRadius: "50%",
            border: `2px solid ${shardColor}`,
            animation: "prismShockwave 1s var(--spring-silk) forwards",
          }}
        />
        {shards.map((s) => (
          <span
            key={s.id}
            style={
              {
                position: "absolute",
                width: s.size,
                height: s.size,
                background: shardColor,
                transformOrigin: "center",
                clipPath: "polygon(50% 0%, 100% 50%, 50% 100%, 0% 50%)",
                "--tx": s.tx,
                "--ty": s.ty,
                "--rot": s.rot,
                animation: "prismGemShard 1.05s var(--spring-silk) forwards",
              } as CSSProperties
            }
          />
        ))}
        <div
          style={{
            padding: 18,
            borderRadius: 24,
            background: "var(--bg-elevated)",
            border: `1px solid ${shardColor}`,
            boxShadow: `0 0 42px ${shardColor}55`,
            animation: "prismGemCorePop 520ms var(--spring-bounce) forwards",
          }}
        >
          <GemIcon size={42} color={visible.color} />
        </div>
        <div
          style={{
            padding: "6px 14px",
            borderRadius: 999,
            background: "var(--bg-elevated-solid)",
            border: "1px solid var(--hairline-strong)",
            fontSize: 12.5,
            fontWeight: 600,
            boxShadow: "var(--prism-shadow-md)",
            animation: "prismItemRise 380ms var(--spring-silk) both",
          }}
        >
          {t("已凝结交付宝石", "Deliverable gem crystallized")} ·{" "}
          {visible.label}
        </div>
      </div>
    </div>
  );
}
