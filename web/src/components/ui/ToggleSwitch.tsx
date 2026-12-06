import { scoped } from "../../styles/classes";
import base from "../../styles/base.module.css";
import controls from "../../styles/controls.module.css";

const cx = scoped(base, controls);

/**
 * Tactile animated on/off switch using a real accessible checkbox input with
 * `role="switch"` so keyboard focus, label clicks, and screen-reader state stay
 * native while rendering a crisp sliding pill consistent with Cocogem's theme.
 */
export function ToggleSwitch({
  checked,
  onChange,
  label,
  ariaLabel,
  disabled = false,
  compact = false,
  labelPosition = "left",
}: {
  checked: boolean;
  onChange: (checked: boolean) => void;
  label?: string;
  ariaLabel?: string;
  disabled?: boolean;
  compact?: boolean;
  labelPosition?: "left" | "right";
}) {
  return (
    <label
      className={cx(
        "toggle-switch",
        compact ? "compact" : "",
        disabled ? "disabled" : "",
      )}
      data-checked={checked ? "true" : undefined}
    >
      <input
        type="checkbox"
        role="switch"
        checked={checked}
        disabled={disabled}
        aria-label={ariaLabel}
        onChange={(event) => onChange(event.target.checked)}
      />
      {label && labelPosition === "left" && (
        <span className={cx("toggle-label")}>{label}</span>
      )}
      <span className={cx("toggle-track")} aria-hidden="true">
        <span className={cx("toggle-thumb")} />
      </span>
      {label && labelPosition === "right" && (
        <span className={cx("toggle-label")}>{label}</span>
      )}
    </label>
  );
}
