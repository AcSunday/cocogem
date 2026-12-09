import { t } from "./i18n";

export type AudienceRecord = {
  audience?: string;
  visible_to?: string[] | null;
  blind_batch_id?: string;
  unsealed_at?: string;
};

export type Perspective =
  | { kind: "god" }
  | { kind: "public" }
  | { kind: "member"; memberId: string };

export type AudienceBadgeInfo = {
  kind: "private" | "blind_sealed" | "blind_unsealed";
  icon: "lock" | "eyeOff" | "eye";
  label: string;
  title: string;
};

export type MemberIdentity = {
  id: string;
  display_name: string;
  handle?: string;
};

export const GOD_PERSPECTIVE: Perspective = { kind: "god" };

/** Normalizes empty/omitted legacy audience values to "public". */
export function normalizedAudience(record: AudienceRecord): string {
  return record.audience?.trim() || "public";
}

/** Reports whether a blind record has been unsealed for thread-wide visibility. */
export function isBlindUnsealed(record: AudienceRecord): boolean {
  return (
    normalizedAudience(record) === "blind" &&
    Boolean(record.unsealed_at && record.unsealed_at.trim() !== "")
  );
}

/** Projects a list of audience-bearing records through the active UI perspective. */
export function filterByPerspective<T extends AudienceRecord>(
  items: T[],
  perspective: Perspective,
): T[] {
  if (perspective.kind === "god") return items;
  return items.filter((item) => visibleInPerspective(item, perspective));
}

/**
 * Mirrors server-side `AudienceMeta.VisibleToMember` for UI perspective
 * projection. Human God-view sees every timeline record.
 */
export function visibleInPerspective(
  record: AudienceRecord,
  perspective: Perspective,
): boolean {
  if (perspective.kind === "god") return true;
  const audience = normalizedAudience(record);
  if (perspective.kind === "public") {
    return audience === "public" || isBlindUnsealed(record);
  }
  if (audience === "public") return true;
  if (audience === "blind") {
    if (isBlindUnsealed(record)) return true;
    return (record.visible_to ?? []).includes(perspective.memberId);
  }
  if (audience === "private") {
    return (record.visible_to ?? []).includes(perspective.memberId);
  }
  return false;
}

/** Resolves member IDs in visible_to into human-readable display names. */
export function resolveVisibleNames(
  visibleTo: string[] | null | undefined,
  members: MemberIdentity[],
): string[] {
  const byID = new Map(members.map((m) => [m.id, m.display_name || m.handle || m.id]));
  const seen = new Set<string>();
  const names: string[] = [];
  for (const id of visibleTo ?? []) {
    if (!id || seen.has(id)) continue;
    seen.add(id);
    names.push(byID.get(id) ?? id);
  }
  return names;
}

/**
 * Computes the corner badge metadata for private and blind messages. Public
 * messages return undefined so normal timelines stay uncluttered.
 */
export function audienceBadge(
  record: AudienceRecord,
  members: MemberIdentity[],
): AudienceBadgeInfo | undefined {
  const audience = normalizedAudience(record);
  if (audience === "public") return undefined;
  const names = resolveVisibleNames(record.visible_to, members);
  if (audience === "private") {
    const zhList = names.length ? names.join("、") : "指定成员";
    const enList = names.length ? names.join(", ") : "selected members";
    return {
      kind: "private",
      icon: "lock",
      label: t(`私密 · 仅 ${zhList} 可见`, `Private · Only ${enList}`),
      title: t(
        `私密频道消息，仅对 ${zhList} 与你可见`,
        `Private message visible only to ${enList} and you`,
      ),
    };
  }
  if (audience === "blind") {
    if (isBlindUnsealed(record)) {
      return {
        kind: "blind_unsealed",
        icon: "eye",
        label: t("盲研已解封", "Blind · Unsealed"),
        title: t(
          "该消息在并发盲研阶段相互隔离，批次完成后已解封，后续轮次全员可见",
          "Isolated during parallel blind research and unsealed after the batch completed",
        ),
      };
    }
    const zhList = names.length ? names.join("、") : "当前成员";
    const enList = names.length ? names.join(", ") : "assigned member";
    return {
      kind: "blind_sealed",
      icon: "eyeOff",
      label: t("盲研暂封中", "Blind · Sealed"),
      title: t(
        `并发盲研暂封中，当前仅 ${zhList} 与你可见，批次全部完成后自动解封`,
        `Sealed during parallel blind research; currently visible only to ${enList} and you until the batch finishes`,
      ),
    };
  }
  return undefined;
}

export function perspectiveKey(perspective: Perspective): string {
  if (perspective.kind === "member") return `member:${perspective.memberId}`;
  return perspective.kind;
}

export function parsePerspectiveKey(key: string): Perspective {
  if (key === "public") return { kind: "public" };
  if (key.startsWith("member:") && key.length > "member:".length) {
    return { kind: "member", memberId: key.slice("member:".length) };
  }
  return GOD_PERSPECTIVE;
}

export function perspectiveLabel(
  perspective: Perspective,
  members: MemberIdentity[],
): string {
  if (perspective.kind === "god") {
    return t("全部（上帝视角）", "All (God view)");
  }
  if (perspective.kind === "public") {
    return t("仅看公开", "Public only");
  }
  const found = members.find((m) => m.id === perspective.memberId);
  const name = found?.display_name || found?.handle || perspective.memberId;
  return t(`${name} 视角`, `${name}'s view`);
}
