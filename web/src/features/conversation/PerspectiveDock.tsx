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
}: {
  perspective?: Perspective;
  members: Agent[];
  hiddenCount?: number;
  onChange: (next: Perspective) => void;
  onScrollTop: () => void;
  onScrollBottom: () => void;
  /** Closes the dock popover whenever a modal or slide-over drawer opens. */
  suppressOpen?: boolean;
}) {
  const [hoverOpen, setHoverOpen] = useState(false);
  const [pinned, setPinned] = useState(false);
  const open = !suppressOpen && (hoverOpen || pinned);
  const panelRef = useRef<HTMLDivElement>(null);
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

  // The trigger follows the title. Keep the popover inside the viewport
  // even when a long conversation name leaves it against the right edge.
  useLayoutEffect(() => {
    const panel = panelRef.current;
    const trigger = rootRef.current;
    if (!open || !panel || !trigger) return;
    const place = () => {
      const { left, bottom } = trigger.getBoundingClientRect();
      panel.style.left =
        Math.min(0, window.innerWidth - left - panel.offsetWidth - 12) + "px";
      panel.style.maxHeight =
        Math.max(100, Math.min(320, window.innerHeight - bottom - 18)) + "px";
    };
    place();
    window.addEventListener("resize", place);
    return () => window.removeEventListener("resize", place);
  }, [open, perspective]);

  const currentKey = perspectiveKey(perspective);
  const filtered = perspective.kind !== "god";
  const activeLabel = perspectiveLabel(perspective, members);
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
    if (!supportsFineHover() || suppressOpen) return;
    clearCloseTimer();
    setHoverOpen(true);
  };

  const handleMouseLeave = () => {
    if (!supportsFineHover()) return;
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
      className={cx("perspective-dock")}
      data-open={open ? "true" : "false"}
      data-filtered={filtered ? "true" : "false"}
      onMouseEnter={handleMouseEnter}
      onMouseLeave={handleMouseLeave}
    >
      {open && (
        <div ref={panelRef} className={cx("perspective-dock-popover-wrap")}>
          <div
            id={panelID}
            className={cx("perspective-dock-panel")}
            role="dialog"
            aria-label={t("视角与定位菜单", "Perspective and scroll menu")}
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
          "perspective-dock-pill",
          filtered && "perspective-dock-pill-filtered",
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
          aria-haspopup="dialog"
          aria-expanded={open}
          onKeyDown={(event) => {
            if (event.key !== "ArrowDown" || suppressOpen) return;
            event.preventDefault();
            setPinned(true);
            requestAnimationFrame(() => {
              panelRef.current
                ?.querySelector<HTMLButtonElement>('[tabindex="0"]')
                ?.focus();
            });
          }}
          aria-controls={open ? panelID : undefined}
          onClick={() => {
            if (suppressOpen) return;
            clearCloseTimer();
            if (pinned) {
              setPinned(false);
              setHoverOpen(false);
            } else {
              setPinned(true);
            }
          }}
        >
          <span className={cx("perspective-dock-trigger-text")}>
            {filtered
              ? t(
                  activeLabel + " · 隐藏 " + hiddenCount + " 条",
                  activeLabel + " · " + hiddenCount + " hidden",
                )
              : t("上帝视角", "All")}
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
