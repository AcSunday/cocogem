import {
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";
import shell from "../../styles/prism-shell.module.css";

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
      const cRect = container.getBoundingClientRect();
      const bRect = active.getBoundingClientRect();
      setThumb({
        left: bRect.left - cRect.left,
        width: bRect.width,
        ready: true,
      });
    };
    measure();
    const ro =
      typeof ResizeObserver !== "undefined"
        ? new ResizeObserver(measure)
        : null;
    if (containerRef.current && ro) ro.observe(containerRef.current);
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
            className={shell.tabBtn}
            onClick={() => onChange(item.id)}
          >
            {item.icon}
            <span>{item.label}</span>
            {item.badge !== undefined && item.badge > 0 && (
              <span className={`${shell.tabBadge} tabular`}>{item.badge}</span>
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
  prefix = "",
  suffix = "",
  className = "",
}: {
  value: number;
  decimals?: number;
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
    const duration = 340;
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
  }, [value]);

  const formatted =
    decimals > 0
      ? display.toFixed(decimals)
      : Math.round(display).toLocaleString();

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
    >
      <div>{children}</div>
    </div>
  );
}
