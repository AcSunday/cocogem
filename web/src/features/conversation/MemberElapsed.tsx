import { useEffect, useState } from "react";
import { Icon } from "../../components/ui/Icon";
import { t, useLanguage } from "../../lib/i18n";
import { formatElapsed, type MemberTiming } from "../../lib/memberTiming";
import styles from "../../styles/member-tool-activity.module.css";

// Keep the clock local. Ticks never invalidate the Markdown or the timeline.
export function MemberElapsed({
  timing: { start, end },
}: {
  timing: MemberTiming;
}) {
  useLanguage();
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    if (end !== undefined) return;
    let timer: ReturnType<typeof setTimeout>;
    function tick() {
      const value = Date.now();
      setNow(value);
      timer = setTimeout(tick, 1000 - (Math.max(0, value - start) % 1000));
    }
    tick();
    return () => clearTimeout(timer);
  }, [start, end]);
  const duration =
    end !== undefined && end - start < 1000
      ? "<1s"
      : formatElapsed((end ?? now) - start);
  const label = t("总用时 " + duration, "Total time " + duration);
  return (
    <span
      className={styles.elapsed}
      title={label}
      aria-label={label}
      data-testid="member-elapsed"
    >
      <Icon name="clock" size={12} />
      {duration}
    </span>
  );
}
