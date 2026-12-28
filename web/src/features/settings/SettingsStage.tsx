import { useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { Icon } from "../../components/ui/Icon";
import { t } from "../../lib/i18n";
import ui from "../../styles/settings.module.css";

type Scene = { key: string; content: ReactNode };

// Only the outgoing scene survives for the duration of the slide. Keeping
// its React key preserves live form state during the animation.
export function SettingsStage({
  entry,
  title,
  onBack,
  children,
}: {
  entry: string;
  title?: string;
  onBack: () => void;
  children: ReactNode;
}) {
  const stage = useRef<HTMLElement>(null);
  const origin = useRef({ top: 0, entry: "" });
  const beforeChange = useRef(0);
  const active = useRef<HTMLDivElement>(null);
  const [previous, setPrevious] = useState<Scene>();
  const [current, setCurrent] = useState(entry);
  const last = useRef<Scene | undefined>(undefined);
  const content = (
    <>
      {title && (
        <div className={ui.detailTitle}>
          <button
            type="button"
            className="cg-pill-btn"
            onClick={onBack}
            data-back=""
          >
            <Icon name="arrowLeft" size={16} />
            {t("返回设置", "Back to settings")}
          </button>
          <h2>{title}</h2>
        </div>
      )}
      {children}
    </>
  );

  useLayoutEffect(() => {
    last.current = { key: entry, content };
  });
  if (entry !== current) {
    setPrevious(last.current);
    setCurrent(entry);
  }

  useLayoutEffect(() => {
    const next = active.current;
    const old = next?.previousElementSibling;
    const container = stage.current;
    if (!next || !container || !(old instanceof HTMLElement)) return;
    const scroller = container.closest<HTMLElement>('[data-view="insights"]');
    const back = !entry;
    const from = beforeChange.current;
    if (!back) origin.current = { top: from, entry };
    if (scroller) scroller.scrollTop = back ? origin.current.top : 0;
    const focus = back
      ? Array.from(next.querySelectorAll<HTMLElement>("[data-entry]")).find(
          (el) => el.dataset.entry === origin.current.entry,
        )
      : next.querySelector<HTMLElement>("[data-back]");
    (focus ?? container).focus({ preventScroll: true });

    if (
      !next.animate ||
      window.matchMedia?.("(prefers-reduced-motion: reduce)")?.matches
    ) {
      setPrevious(undefined);
      return;
    }

    const offset = (scroller?.scrollTop ?? 0) - from;
    const height = scroller?.clientHeight || window.innerHeight;
    const distance = Math.min(height, (back ? next : old).offsetHeight) + 22;
    const timing = { duration: 440, easing: "cubic-bezier(.24,.76,.19,1)" };
    const departing = old.animate(
      [
        { translate: "0 " + offset + "px" },
        {
          translate: "0 " + (back ? distance : -distance) + "px",
          opacity: 0.42,
        },
      ],
      { ...timing, fill: "forwards" },
    );
    const arriving = next.animate(
      [
        {
          translate: "0 " + (back ? -distance : distance) + "px",
          opacity: 0.42,
        },
        { translate: "0 0", opacity: 1 },
      ],
      timing,
    );
    arriving.onfinish = () => setPrevious(undefined);
    return () => {
      arriving.onfinish = null;
      arriving.cancel();
      departing.cancel();
    };
  }, [entry, previous]);

  return (
    <section
      ref={stage}
      tabIndex={-1}
      aria-label={t("设置", "Settings")}
      className={ui.settingsPage}
      data-sliding={previous ? "" : undefined}
      onClickCapture={(event) => {
        // A shorter destination can clamp scrollTop during the React commit.
        beforeChange.current =
          event.currentTarget.closest<HTMLElement>('[data-view="insights"]')
            ?.scrollTop ?? 0;
      }}
    >
      {previous && (
        <div key={previous.key} inert aria-hidden="true">
          {previous.content}
        </div>
      )}
      <div key={entry} ref={active}>
        {content}
      </div>
    </section>
  );
}
