import {
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { createPortal } from "react-dom";
import { t, useLanguage } from "../../lib/i18n";
import { useAnchoredOverlay } from "../../lib/overlay";
import { scoped } from "../../styles/classes";
import controls from "../../styles/controls.module.css";

const cx = scoped(controls);

/** Ensures hovering across adjacent "?" badges never stacks two popovers. */
let dismissActiveTip: (() => void) | undefined;

/**
 * Compact circular "?" icon button that reveals detailed help copy in a
 * top-layer popover on hover, keyboard focus, or click — keeping Settings
 * scannable without hiding important caveats.
 */
export function InfoTip({
  content,
  label,
}: {
  content: ReactNode;
  label?: string;
}) {
  useLanguage();
  const [open, setOpen] = useState(false);
  const [pinned, setPinned] = useState(false);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const popupRef = useRef<HTMLDivElement>(null);
  const closeTimer = useRef<number | undefined>(undefined);
  const tipID = useId();

  const clearTimer = () => {
    if (closeTimer.current !== undefined) {
      window.clearTimeout(closeTimer.current);
      closeTimer.current = undefined;
    }
  };

  const closeImmediately = () => {
    clearTimer();
    setPinned(false);
    setOpen(false);
  };

  const closeRef = useRef(closeImmediately);
  closeRef.current = closeImmediately;
  const selfDismiss = useRef(() => closeRef.current());

  const openTip = () => {
    clearTimer();
    if (dismissActiveTip && dismissActiveTip !== selfDismiss.current) {
      dismissActiveTip();
    }
    dismissActiveTip = selfDismiss.current;
    setOpen(true);
  };

  const scheduleClose = () => {
    if (pinned) return;
    clearTimer();
    closeTimer.current = window.setTimeout(() => {
      if (dismissActiveTip === selfDismiss.current) {
        dismissActiveTip = undefined;
      }
      setOpen(false);
      closeTimer.current = undefined;
    }, 120);
  };

  useEffect(
    () => () => {
      clearTimer();
      if (dismissActiveTip === selfDismiss.current) {
        dismissActiveTip = undefined;
      }
    },
    [],
  );

  useLayoutEffect(() => {
    const element = popupRef.current;
    if (!open || !element || typeof element.showPopover !== "function") return;
    try {
      element.showPopover();
    } catch {
      // Ignore if already open or unsupported in the current environment.
    }
    return () => {
      try {
        if (
          typeof element.hidePopover === "function" &&
          element.matches(":popover-open")
        ) {
          element.hidePopover();
        }
      } catch {
        // Ignore cleanup errors during unmount.
      }
    };
  }, [open]);

  useAnchoredOverlay(open, triggerRef, popupRef, {
    minWidth: 252,
    limitHeight: 260,
    preferAbove: true,
  });

  useEffect(() => {
    if (!open) return;
    const onPointerDown = (event: PointerEvent) => {
      const target = event.target as Node;
      if (
        !triggerRef.current?.contains(target) &&
        !popupRef.current?.contains(target)
      ) {
        setPinned(false);
        setOpen(false);
      }
    };
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        event.stopPropagation();
        setPinned(false);
        setOpen(false);
      }
    };
    document.addEventListener("pointerdown", onPointerDown, true);
    document.addEventListener("keydown", onKeyDown, true);
    return () => {
      document.removeEventListener("pointerdown", onPointerDown, true);
      document.removeEventListener("keydown", onKeyDown, true);
    };
  }, [open]);

  const ariaLabel = label ?? t("查看详细说明", "More details");

  return (
    <>
      <button
        ref={triggerRef}
        type="button"
        className={cx("info-tip-trigger")}
        data-open={open ? "true" : undefined}
        aria-label={ariaLabel}
        aria-expanded={open}
        aria-describedby={open ? tipID : undefined}
        onMouseEnter={openTip}
        onMouseLeave={scheduleClose}
        onFocus={openTip}
        onBlur={() => {
          if (!pinned) scheduleClose();
        }}
        onClick={(event) => {
          event.preventDefault();
          event.stopPropagation();
          clearTimer();
          if (open && pinned) {
            if (dismissActiveTip === selfDismiss.current) {
              dismissActiveTip = undefined;
            }
            setPinned(false);
            setOpen(false);
          } else {
            if (dismissActiveTip && dismissActiveTip !== selfDismiss.current) {
              dismissActiveTip();
            }
            dismissActiveTip = selfDismiss.current;
            setPinned(true);
            setOpen(true);
          }
        }}
      >
        <span aria-hidden="true">?</span>
      </button>
      {open &&
        createPortal(
          <div
            ref={popupRef}
            id={tipID}
            role="tooltip"
            popover="manual"
            className={cx("info-tip-popover")}
            style={{ display: "block" }}
            onMouseEnter={openTip}
            onMouseLeave={scheduleClose}
            onClick={(event) => event.stopPropagation()}
          >
            {content}
          </div>,
          triggerRef.current?.closest("dialog") ?? document.body,
        )}
    </>
  );
}
