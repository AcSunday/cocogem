import {
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type KeyboardEvent as ReactKeyboardEvent,
} from "react";
import type { Agent } from "../../api/client";
import { Icon } from "../../components/ui/Icon";
import { t } from "../../lib/i18n";
import {
  GOD_PERSPECTIVE,
  perspectiveKey,
  perspectiveLabel,
  type Perspective,
} from "../../lib/visibility";
import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";
import perspectiveDock from "../../styles/perspective-dock.module.css";

const cx = scoped(base, controls, perspectiveDock);

/**
 * Only fine-pointer devices with true hover open the dock on mouseenter;
 * coarse touch screens rely strictly on explicit tap so taps never stick.
 */
function supportsFineHover(): boolean {
  if (
    typeof window === "undefined" ||
    typeof window.matchMedia !== "function"
  ) {
    return true;
  }
  return window.matchMedia("(hover: hover) and (pointer: fine)").matches;
}

function isCompactViewport(): boolean {
  if (
    typeof window === "undefined" ||
    typeof window.matchMedia !== "function"
  ) {
    return false;
  }
  return window.matchMedia("(max-width: 700px)").matches;
}

export function PerspectiveDock({
  perspective = GOD_PERSPECTIVE,
  members,
  hiddenCount = 0,
  onChange,
  onScrollTop,
  onScrollBottom,
  suppressOpen = false,
  variant = "dock",
}: {
  perspective?: Perspective;
  members: Agent[];
  hiddenCount?: number;
  onChange: (next: Perspective) => void;
  onScrollTop: () => void;
  onScrollBottom: () => void;
  /** Closes the dock popover whenever a modal or slide-over drawer opens. */
  suppressOpen?: boolean;
  variant?: "dock" | "topbar";
}) {
  const topbar = variant === "topbar";
  const [hoverOpen, setHoverOpen] = useState(false);
  const [pinned, setPinned] = useState(false);
  const open = !suppressOpen && (hoverOpen || pinned);
  const [maxPanelHeight, setMaxPanelHeight] = useState<number>(320);
  const rootRef = useRef<HTMLDivElement>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const optionRefs = useRef<Array<HTMLButtonElement | null>>([]);
  const closeTimer = useRef<number | null>(null);
  const panelID = useId();

  const clearCloseTimer = useCallback(() => {
    if (closeTimer.current !== null) {
      window.clearTimeout(closeTimer.current);
      closeTimer.current = null;
    }
  }, []);

  const closeImmediately = useCallback(() => {
    clearCloseTimer();
    setHoverOpen(false);
    setPinned(false);
  }, [clearCloseTimer]);

  // Collapse immediately when modals or slide-over drawers open so the dock
  // never competes visually with higher-priority surfaces.
  useEffect(() => {
    if (suppressOpen) {
      closeImmediately();
    }
  }, [suppressOpen, closeImmediately]);

  useEffect(() => clearCloseTimer, [clearCloseTimer]);

  // Dismiss on outside pointerdown or Escape key.
  useEffect(() => {
    if (!open) return;
    const onPointerDown = (event: PointerEvent) => {
      if (
        rootRef.current &&
        event.target instanceof Node &&
        !rootRef.current.contains(event.target)
      ) {
        closeImmediately();
      }
    };
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        event.stopPropagation();
        closeImmediately();
        triggerRef.current?.focus();
      }
    };
    document.addEventListener("pointerdown", onPointerDown);
    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("pointerdown", onPointerDown);
      document.removeEventListener("keydown", onKeyDown);
    };
  }, [open, closeImmediately]);

  // Clamp upward popover height against the live `.timeline-wrap` container via
  // both ResizeObserver and window resize so PermissionQueue / QuestionPromptCard
  // / Composer growth while open never clips the menu under the topbar.
  useLayoutEffect(() => {
    if (!open || topbar || !rootRef.current) return;
    const host = rootRef.current.parentElement;
    if (!host) return;
    const measure = () => {
      const available = host.clientHeight - 68;
      if (available > 0) {
        setMaxPanelHeight(Math.max(120, Math.min(340, available)));
      }
    };
    measure();
    window.addEventListener("resize", measure);
    let observer: ResizeObserver | undefined;
    if (typeof ResizeObserver === "function") {
      observer = new ResizeObserver(measure);
      observer.observe(host);
    }
    return () => {
      window.removeEventListener("resize", measure);
      observer?.disconnect();
    };
  }, [open]);

  const currentKey = perspectiveKey(perspective);
  const filtered = perspective.kind !== "god";
  const activeLabel = perspectiveLabel(perspective, members);
  const shortLabel =
    perspective.kind === "god"
      ? t("全部", "All")
      : perspective.kind === "public"
        ? t("仅看公开", "Public")
        : members.find((m) => m.id === perspective.memberId)?.display_name ||
          activeLabel;

  const options: Array<{ value: Perspective; key: string; label: string }> = [
    {
      value: GOD_PERSPECTIVE,
      key: "god",
      label: perspectiveLabel(GOD_PERSPECTIVE, members),
    },
    {
      value: { kind: "public" },
      key: "public",
      label: perspectiveLabel({ kind: "public" }, members),
    },
    ...members.map((member) => {
      const value: Perspective = { kind: "member", memberId: member.id };
      return {
        value,
        key: perspectiveKey(value),
        label: perspectiveLabel(value, members),
      };
    }),
  ];

  const handleMouseEnter = () => {
    if (topbar || !supportsFineHover() || suppressOpen) return;
    clearCloseTimer();
    setHoverOpen(true);
  };

  const handleMouseLeave = () => {
    if (topbar || !supportsFineHover()) return;
    clearCloseTimer();
    closeTimer.current = window.setTimeout(() => {
      setHoverOpen(false);
    }, 160);
  };

  const handleSelect = (next: Perspective) => {
    onChange(next);
    if (!supportsFineHover() || isCompactViewport()) {
      closeImmediately();
    }
  };

  const handleRadioKeyDown = (
    event: ReactKeyboardEvent<HTMLButtonElement>,
    index: number,
  ) => {
    let targetIndex = -1;
    if (event.key === "ArrowDown" || event.key === "ArrowRight") {
      targetIndex = (index + 1) % options.length;
    } else if (event.key === "ArrowUp" || event.key === "ArrowLeft") {
      targetIndex = (index - 1 + options.length) % options.length;
    } else if (event.key === "Home") {
      targetIndex = 0;
    } else if (event.key === "End") {
      targetIndex = options.length - 1;
    }
    if (targetIndex < 0) return;
    event.preventDefault();
    onChange(options[targetIndex].value);
    optionRefs.current[targetIndex]?.focus();
  };

  return (
    <div
      ref={rootRef}
      className={cx(`perspective-dock perspective-${variant}`)}
      data-open={open ? "true" : "false"}
      data-filtered={filtered ? "true" : "false"}
      onMouseEnter={handleMouseEnter}
      onMouseLeave={handleMouseLeave}
    >
      {open && (
        <div className={cx("perspective-dock-popover-wrap")}>
          <div
            id={panelID}
            className={cx("perspective-dock-panel")}
            role="dialog"
            aria-label={t("视角与定位菜单", "Perspective and scroll menu")}
            style={{ maxHeight: `${maxPanelHeight}px` }}
          >
            <div className={cx("perspective-dock-header")}>
              <span>{t("查看视角", "View perspective")}</span>
              {filtered && (
                <span
                  className={cx("perspective-dock-hidden-count")}
                  data-testid="perspective-hidden-count"
                >
                  {t(`已隐藏 ${hiddenCount} 条`, `${hiddenCount} hidden`)}
                </span>
              )}
            </div>
            <div
              className={cx("perspective-dock-list")}
              role="radiogroup"
              aria-label={t("查看视角", "View perspective")}
            >
              {options.map((item, index) => {
                const selected = item.key === currentKey;
                const tabbable =
                  selected ||
                  (index === 0 && !options.some((o) => o.key === currentKey));
                return (
                  <button
                    key={item.key}
                    ref={(node) => {
                      optionRefs.current[index] = node;
                    }}
                    type="button"
                    role="radio"
                    aria-checked={selected}
                    tabIndex={tabbable ? 0 : -1}
                    data-value={item.key}
                    className={cx(
                      `perspective-dock-option ${selected ? "perspective-dock-option-active" : ""}`,
                    )}
                    onClick={() => handleSelect(item.value)}
                    onKeyDown={(event) => handleRadioKeyDown(event, index)}
                  >
                    <span className={cx("perspective-dock-option-label")}>
                      {item.label}
                    </span>
                    {selected && <Icon name="check" size={13} />}
                  </button>
                );
              })}
            </div>
            <div className={cx("perspective-dock-footer")}>
              <button
                type="button"
                className={cx("perspective-dock-nav")}
                onClick={() => {
                  onScrollTop();
                  closeImmediately();
                }}
              >
                <Icon name="up" size={13} />
                <span>{t("回到顶部", "Top")}</span>
              </button>
              <button
                type="button"
                className={cx("perspective-dock-nav")}
                onClick={() => {
                  onScrollBottom();
                  closeImmediately();
                }}
              >
                <Icon name="down" size={13} />
                <span>{t("回到底部", "Bottom")}</span>
              </button>
            </div>
          </div>
        </div>
      )}
      <div
        className={cx(
          `perspective-dock-pill ${filtered ? "perspective-dock-pill-filtered" : ""} ${topbar ? "perspective-topbar-pill" : ""}`,
        )}
        data-testid="perspective-dock"
      >
        <button
          ref={triggerRef}
          type="button"
          className={cx("perspective-dock-trigger")}
          aria-label={t(
            "切换查看视角或跳转位置",
            "Switch perspective or scroll",
          )}
          aria-expanded={open}
          aria-controls={open ? panelID : undefined}
          onClick={() => {
            clearCloseTimer();
            if (pinned) {
              setPinned(false);
              setHoverOpen(false);
            } else {
              setPinned(true);
            }
          }}
        >
          <Icon name="eye" size={14} />
          <span className={cx("perspective-dock-trigger-text")}>
            {topbar
              ? t(`视角：${shortLabel}`, `View: ${shortLabel}`)
              : filtered
                ? t(
                    `${activeLabel} · 隐藏 ${hiddenCount} 条`,
                    `${activeLabel} · ${hiddenCount} hidden`,
                  )
                : t("视角", "View")}
          </span>
        </button>
        {filtered && (
          <button
            type="button"
            className={cx("perspective-dock-reset")}
            aria-label={t("返回上帝视角", "Return to God view")}
            title={t("返回上帝视角", "Return to God view")}
            onClick={(event) => {
              event.stopPropagation();
              onChange(GOD_PERSPECTIVE);
              closeImmediately();
            }}
          >
            <Icon name="close" size={12} />
          </button>
        )}
      </div>
    </div>
  );
}
