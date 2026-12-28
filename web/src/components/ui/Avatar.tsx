import { getCatPreset } from "../../lib/cats";
import { initial } from "../../lib/presentation";
import { scoped } from "../../styles/classes";
import controls from "../../styles/controls.module.css";
import conversation from "../../styles/conversation.module.css";
import { CatPortrait } from "../../features/studio/CatSprite";

const cx = scoped(controls, conversation);

const imageAvatar = /^data:image\/(?:png|jpeg);base64,[a-z0-9+/=]+$/i;

/** Uploaded avatars are restricted to decoded PNG/JPEG data URIs. */
export const memberImage = (avatar?: string) =>
  avatar && imageAvatar.test(avatar) ? avatar : "";

/** Hash the full name, not the initial, into the eight CSS palette pairs. */
function nameTone(name: string) {
  let hash = 2166136261;
  for (const character of (name ?? "").trim().normalize("NFC")) {
    hash = Math.imul(hash ^ character.codePointAt(0)!, 16777619);
  }
  return (hash >>> 0) % 8;
}

const cliBadges = new Map([
  ["claude", { letter: "C", cls: "cli-claude", title: "Claude Code" }],
  ["codex", { letter: "X", cls: "cli-codex", title: "Codex" }],
  ["agy", { letter: "A", cls: "cli-agy", title: "Antigravity" }],
  ["pi", { letter: "π", cls: "cli-pi", title: "Pi" }],
  ["opencode", { letter: "O", cls: "cli-opencode", title: "OpenCode" }],
]);

export function executorBadge(executor?: string) {
  return cliBadges.get(executor?.trim().toLowerCase() ?? "");
}

/**
 * A member's built-in pixel cat portrait, uploaded image, or name-colored
 * initial; decorative, with the name shown beside it. Optionally displays a
 * compact CLI micro-badge on the bottom-right corner.
 */
export function Avatar({
  name,
  avatar,
  executor,
  showBadge = true,
  small,
  size,
  transparent = false,
}: {
  name: string;
  avatar?: string;
  executor?: string;
  showBadge?: boolean;
  small?: boolean;
  size?: number;
  transparent?: boolean;
}) {
  const cat = getCatPreset(avatar);
  const image = cat ? "" : memberImage(avatar);
  const badge = executorBadge(executor);
  const portraitSize = size ?? (small ? 22 : 30);

  return (
    <span
      className={cx(
        `avatar ${small ? "avatar-sm" : ""} ${cat ? "avatar-cat" : image ? "avatar-image" : `avatar-tone-${nameTone(name)}`} ${transparent ? "avatar-transparent" : ""}`,
      )}
      style={size ? { width: size, height: size } : undefined}
      aria-hidden="true"
      title={badge ? `${name} · ${badge.title}` : undefined}
    >
      {cat ? (
        <CatPortrait
          preset={cat}
          size={portraitSize}
          transparent={transparent}
        />
      ) : image ? (
        <img src={image} alt="" />
      ) : (
        initial(name ?? "")
      )}
      {showBadge && badge && (
        <span
          className={cx(`avatar-cli-badge ${badge.cls}`)}
          data-cli={badge.letter}
          title={badge.title}
        />
      )}
    </span>
  );
}
