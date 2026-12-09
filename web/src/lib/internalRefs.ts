import type { Artifact, Message, Source, Step } from "../api/client";
import { t } from "./i18n";
import { roleLabel } from "./presentation";

export type InternalRefMember = {
  id: string;
  handle: string;
  display_name: string;
  aliases?: string[] | null;
  role_description?: string;
  avatar?: string;
};

export type InternalRefMessage = Pick<Message, "id" | "agent_name" | "role">;
export type InternalRefStep = Pick<Step, "id" | "agent_name" | "role">;

export type InternalRefContext = {
  sources?: Source[];
  artifacts?: Artifact[];
  members?: InternalRefMember[];
  messages?: InternalRefMessage[];
  steps?: InternalRefStep[];
};

export type ResolvedInternalRef =
  | {
      kind: "source";
      source: Source;
      raw: string;
      label: string;
      title: string;
    }
  | {
      kind: "artifact";
      artifact: Artifact;
      raw: string;
      label: string;
      title: string;
    }
  | {
      kind: "member";
      member: InternalRefMember;
      raw: string;
      label: string;
      title: string;
    }
  | {
      kind: "message";
      message: InternalRefMessage;
      raw: string;
      label: string;
      title: string;
    }
  | {
      kind: "step";
      step: InternalRefStep;
      raw: string;
      label: string;
      title: string;
    };

export type InternalRefSegment =
  | { kind: "text"; value: string }
  | { kind: "ref"; ref: ResolvedInternalRef };

export type InternalRefIndex = {
  readonly hasEntries: boolean;
  resolveToken(raw: string): ResolvedInternalRef | undefined;
  splitText(value: string): InternalRefSegment[];
};

const MAX_LABEL_CHARS = 36;
const MIN_SHA256_PREFIX_LENGTH = 8;

const UUID_PATTERN =
  "[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}";
const UUID_EXACT_RE = new RegExp(`^${UUID_PATTERN}$`, "i");
const SHA256_EXACT_RE = /^[0-9a-f]{64}$/i;

const ID_PREFIX_PATTERN =
  "artifact_id|message_id|source_id|agent_id|artifact|message|task_id|step_id|source";
const HASH_PREFIX_PATTERN =
  "workspace_sha256|content_sha256|body_sha256|sha256|digest";

const UUID_TOKEN_RE = new RegExp(
  `^(?:(${ID_PREFIX_PATTERN})[ \\t]*[:=：][ \\t]*)?(${UUID_PATTERN})(?:@v?(\\d+))?$`,
  "i",
);

const HASH_TOKEN_RE = new RegExp(
  `^(?:(${HASH_PREFIX_PATTERN})[ \\t]*[:=：][ \\t]*([0-9a-f]{${MIN_SHA256_PREFIX_LENGTH},64})|([0-9a-f]{64}))$`,
  "i",
);

const TRAILING_PREFIX_RE = new RegExp(
  `(?<![A-Za-z0-9_])((?:${HASH_PREFIX_PATTERN}|${ID_PREFIX_PATTERN})[ \\t]*[:=：][ \\t]*)$`,
  "i",
);

const SCAN_RE = new RegExp(
  [
    `https?:\\/\\/[^\\s<>()[\\]"']+`,
    `file:\\/\\/[^\\s<>()[\\]"']+`,
    `(?<![A-Za-z0-9_])(${ID_PREFIX_PATTERN})[ \\t]*[:=：][ \\t]*(${UUID_PATTERN})(?:@v?(\\d+))?(?![A-Za-z0-9_/@-])`,
    `(?<![A-Za-z0-9_])(${HASH_PREFIX_PATTERN})[ \\t]*[:=：][ \\t]*([0-9a-f]{${MIN_SHA256_PREFIX_LENGTH},64})(?![A-Za-z0-9_/@-])`,
    `(?<![A-Za-z0-9_/@-])(${UUID_PATTERN})(?:@v?(\\d+))?(?![A-Za-z0-9_/@-])`,
    `(?<![A-Za-z0-9_/@-])([0-9a-f]{64})(?![A-Za-z0-9_/@-])`,
  ].join("|"),
  "gi",
);

type RefKindHint = ResolvedInternalRef["kind"];

type ArtifactEntry = {
  latest: Artifact;
  byVersion: Map<number, Artifact>;
};

function normalizeUuid(value: string | undefined | null): string | undefined {
  if (!value) return undefined;
  const trimmed = value.trim();
  if (!UUID_EXACT_RE.test(trimmed)) return undefined;
  return trimmed.toLowerCase();
}

function normalizeSha256(value: string | undefined | null): string | undefined {
  if (!value) return undefined;
  const trimmed = value.trim().replace(/^sha256:/i, "");
  if (!SHA256_EXACT_RE.test(trimmed)) return undefined;
  return trimmed.toLowerCase();
}

function truncateLabel(value: string, max = MAX_LABEL_CHARS): string {
  const clean = value.replace(/\s+/g, " ").trim();
  const chars = [...clean];
  if (chars.length <= max) return clean;
  return `${chars.slice(0, Math.max(1, max - 1)).join("")}…`;
}

function truncateWithSuffix(
  base: string,
  suffix: string,
  max = MAX_LABEL_CHARS,
): string {
  const cleanBase = base.replace(/\s+/g, " ").trim();
  const suffixChars = [...suffix];
  if (suffixChars.length >= max) {
    return truncateLabel(`${cleanBase}${suffix}`, max);
  }
  const budget = max - suffixChars.length;
  return `${truncateLabel(cleanBase, budget)}${suffix}`;
}

function pathBasename(rawPath: string | undefined): string {
  if (!rawPath) return "";
  const cleaned = rawPath.trim().replace(/[\\/]+$/, "");
  if (!cleaned) return "";
  const parts = cleaned.split(/[\\/]/);
  return parts[parts.length - 1] ?? "";
}

function urlHostname(rawUrl: string | undefined): string {
  if (!rawUrl) return "";
  const trimmed = rawUrl.trim();
  if (!trimmed) return "";
  try {
    return new URL(trimmed).hostname;
  } catch {
    return "";
  }
}

function formatSourceLabel(source: Source): string {
  const baseName = pathBasename(source.path);
  const titleText = source.title.trim();
  const host = urlHostname(source.url);

  if (source.kind === "diff") {
    if (baseName) {
      return truncateWithSuffix(baseName, t(" · 变更", " · diff"));
    }
    return truncateLabel(titleText || t("文件变更", "File diff"));
  }
  if (source.kind === "test") {
    if (titleText) {
      return truncateLabel(titleText);
    }
    if (baseName) {
      return truncateWithSuffix(baseName, t(" · 测试", " · test"));
    }
    return truncateLabel(t("测试记录", "Test log"));
  }
  if (source.kind === "image") {
    return truncateLabel(baseName || titleText || t("图片", "Image"));
  }
  return truncateLabel(baseName || titleText || host || t("来源", "Source"));
}

function formatSourceTitle(
  source: Source,
  label: string,
  matchedSha256?: string,
): string {
  const headingParts: string[] = [];
  const titleText = source.title.trim();
  const location = source.path.trim() || source.url.trim();
  if (titleText) headingParts.push(titleText);
  if (location && location !== titleText) headingParts.push(location);
  if (!headingParts.length) headingParts.push(label);

  const meta: string[] = [];
  if (source.id) meta.push(`ID: ${source.id}`);
  const sha = matchedSha256 || normalizeSha256(source.sha256);
  if (sha) meta.push(`SHA-256: ${sha}`);

  const heading = headingParts.join(" · ");
  return meta.length ? `${heading} (${meta.join(" · ")})` : heading;
}

function buildSourceRef(
  source: Source,
  raw: string,
  matchedSha256?: string,
): ResolvedInternalRef {
  const label = formatSourceLabel(source);
  return {
    kind: "source",
    source,
    raw,
    label,
    title: formatSourceTitle(source, label, matchedSha256),
  };
}

function buildArtifactRef(
  artifact: Artifact,
  raw: string,
): ResolvedInternalRef {
  const fullTitle = artifact.title.trim() || t("产物", "Deliverable");
  const suffix = ` · v${artifact.version}`;
  return {
    kind: "artifact",
    artifact,
    raw,
    label: truncateWithSuffix(fullTitle, suffix),
    title: `${fullTitle}${suffix} (${artifact.id}@${artifact.version})`,
  };
}

function buildMemberRef(
  member: InternalRefMember,
  raw: string,
): ResolvedInternalRef {
  const displayName =
    member.display_name.trim() || member.handle.trim() || t("成员", "Member");
  const handle = member.handle.trim();
  const label = truncateLabel(`@${displayName}`);
  const title = handle
    ? `${displayName} (@${handle}) (${member.id})`
    : `${displayName} (${member.id})`;
  return {
    kind: "member",
    member,
    raw,
    label,
    title,
  };
}

function buildMessageRef(
  message: InternalRefMessage,
  raw: string,
): ResolvedInternalRef {
  if (message.role === "user") {
    const label = t("用户消息", "User message");
    return {
      kind: "message",
      message,
      raw,
      label,
      title: `${label} (${message.id})`,
    };
  }
  const name = message.agent_name.trim();
  if (!name) {
    const label = t("成员回复", "Member reply");
    return {
      kind: "message",
      message,
      raw,
      label,
      title: `${label} (${message.id})`,
    };
  }
  const suffix = t("的回复", "'s reply");
  return {
    kind: "message",
    message,
    raw,
    label: truncateWithSuffix(name, suffix),
    title: `${name}${suffix} (${message.id})`,
  };
}

function buildStepRef(step: InternalRefStep, raw: string): ResolvedInternalRef {
  const name = step.agent_name.trim() || t("成员", "Member");
  const roleText = step.role ? roleLabel(step.role).trim() : "";
  const fullLabel = roleText ? `${name} · ${roleText}` : name;
  const label = roleText
    ? truncateWithSuffix(name, ` · ${roleText}`)
    : truncateLabel(name);
  return {
    kind: "step",
    step,
    raw,
    label,
    title: `${fullLabel} (${step.id})`,
  };
}

function hintFromPrefix(prefix?: string): RefKindHint | undefined {
  if (!prefix) return undefined;
  switch (prefix.toLowerCase()) {
    case "source":
    case "source_id":
      return "source";
    case "artifact":
    case "artifact_id":
      return "artifact";
    case "agent_id":
      return "member";
    case "message":
    case "message_id":
      return "message";
    case "task_id":
    case "step_id":
      return "step";
    default:
      return undefined;
  }
}

export function extractTrailingRefPrefix(
  text: string,
): { head: string; prefix: string } | undefined {
  const match = TRAILING_PREFIX_RE.exec(text);
  if (!match) return undefined;
  const prefix = match[1];
  if (!prefix) return undefined;
  return {
    head: text.slice(0, text.length - prefix.length),
    prefix,
  };
}

export function createInternalRefIndex(
  ctx: InternalRefContext,
): InternalRefIndex {
  const sourcesById = new Map<string, Source>();
  const sourcesBySha256 = new Map<string, Source>();
  const artifactsById = new Map<string, ArtifactEntry>();
  const membersById = new Map<string, InternalRefMember>();
  const messagesById = new Map<string, InternalRefMessage>();
  const stepsById = new Map<string, InternalRefStep>();

  for (const source of ctx.sources ?? []) {
    const id = normalizeUuid(source.id);
    if (id) sourcesById.set(id, source);

    const primarySha = normalizeSha256(source.sha256);
    if (primarySha) sourcesBySha256.set(primarySha, source);

    for (const extraDigest of [source.content_digest, source.original_digest]) {
      const sha = normalizeSha256(extraDigest);
      if (sha && !sourcesBySha256.has(sha)) {
        sourcesBySha256.set(sha, source);
      }
    }
  }

  for (const artifact of ctx.artifacts ?? []) {
    const id = normalizeUuid(artifact.id);
    if (!id) continue;
    const existing = artifactsById.get(id);
    if (!existing) {
      artifactsById.set(id, {
        latest: artifact,
        byVersion: new Map([[artifact.version, artifact]]),
      });
      continue;
    }
    existing.byVersion.set(artifact.version, artifact);
    if (artifact.version >= existing.latest.version) {
      existing.latest = artifact;
    }
  }

  for (const member of ctx.members ?? []) {
    const id = normalizeUuid(member.id);
    if (id) membersById.set(id, member);
  }

  for (const message of ctx.messages ?? []) {
    const id = normalizeUuid(message.id);
    if (id) messagesById.set(id, message);
  }

  for (const step of ctx.steps ?? []) {
    const id = normalizeUuid(step.id);
    if (id) stepsById.set(id, step);
  }

  const hasEntries =
    sourcesById.size > 0 ||
    sourcesBySha256.size > 0 ||
    artifactsById.size > 0 ||
    membersById.size > 0 ||
    messagesById.size > 0 ||
    stepsById.size > 0;

  const lookupByKind = (
    kind: RefKindHint,
    uuid: string,
    raw: string,
  ): ResolvedInternalRef | undefined => {
    switch (kind) {
      case "source": {
        const source = sourcesById.get(uuid);
        return source ? buildSourceRef(source, raw) : undefined;
      }
      case "artifact": {
        const entry = artifactsById.get(uuid);
        return entry ? buildArtifactRef(entry.latest, raw) : undefined;
      }
      case "member": {
        const member = membersById.get(uuid);
        return member ? buildMemberRef(member, raw) : undefined;
      }
      case "message": {
        const message = messagesById.get(uuid);
        return message ? buildMessageRef(message, raw) : undefined;
      }
      case "step": {
        const step = stepsById.get(uuid);
        return step ? buildStepRef(step, raw) : undefined;
      }
      default: {
        const _exhaustive: never = kind;
        return _exhaustive;
      }
    }
  };

  const resolveUuid = (
    uuidRaw: string,
    versionText: string | undefined,
    prefix: string | undefined,
    raw: string,
  ): ResolvedInternalRef | undefined => {
    const uuid = uuidRaw.toLowerCase();
    if (versionText !== undefined) {
      const entry = artifactsById.get(uuid);
      if (!entry) return undefined;
      const artifact = entry.byVersion.get(Number(versionText));
      return artifact ? buildArtifactRef(artifact, raw) : undefined;
    }

    const hint = hintFromPrefix(prefix);
    if (hint) {
      const hinted = lookupByKind(hint, uuid, raw);
      if (hinted) return hinted;
    }

    const order: readonly RefKindHint[] = [
      "source",
      "artifact",
      "member",
      "message",
      "step",
    ];
    for (const kind of order) {
      if (kind === hint) continue;
      const found = lookupByKind(kind, uuid, raw);
      if (found) return found;
    }
    return undefined;
  };

  const resolveSha256 = (
    hexRaw: string,
    allowPrefix: boolean,
    raw: string,
  ): ResolvedInternalRef | undefined => {
    const hex = hexRaw.toLowerCase();
    if (hex.length === 64) {
      const exact = sourcesBySha256.get(hex);
      return exact ? buildSourceRef(exact, raw, hex) : undefined;
    }
    if (!allowPrefix || hex.length < MIN_SHA256_PREFIX_LENGTH) {
      return undefined;
    }
    let matchedSource: Source | undefined;
    let matchedHash: string | undefined;
    for (const [hash, source] of sourcesBySha256) {
      if (!hash.startsWith(hex)) continue;
      if (matchedSource && matchedSource.id !== source.id) {
        return undefined;
      }
      matchedSource = source;
      matchedHash = hash;
    }
    return matchedSource
      ? buildSourceRef(matchedSource, raw, matchedHash)
      : undefined;
  };

  const resolveToken = (raw: string): ResolvedInternalRef | undefined => {
    if (!hasEntries) return undefined;
    const trimmed = raw.trim();
    if (!trimmed) return undefined;

    const uuidMatch = UUID_TOKEN_RE.exec(trimmed);
    if (uuidMatch) {
      return resolveUuid(uuidMatch[2], uuidMatch[3], uuidMatch[1], trimmed);
    }

    const hashMatch = HASH_TOKEN_RE.exec(trimmed);
    if (hashMatch) {
      if (hashMatch[2]) {
        return resolveSha256(hashMatch[2], true, trimmed);
      }
      if (hashMatch[3]) {
        return resolveSha256(hashMatch[3], false, trimmed);
      }
    }

    return undefined;
  };

  const splitText = (value: string): InternalRefSegment[] => {
    if (!value) return [];
    if (!hasEntries) return [{ kind: "text", value }];

    const segments: InternalRefSegment[] = [];
    let lastIndex = 0;

    for (const match of value.matchAll(SCAN_RE)) {
      const raw = match[0];
      const start = match.index;
      if (start === undefined || start < lastIndex) continue;

      let resolved: ResolvedInternalRef | undefined;
      if (match[2]) {
        resolved = resolveUuid(match[2], match[3], match[1], raw);
      } else if (match[5]) {
        resolved = resolveSha256(match[5], true, raw);
      } else if (match[6]) {
        resolved = resolveUuid(match[6], match[7], undefined, raw);
      } else if (match[8]) {
        resolved = resolveSha256(match[8], false, raw);
      }

      if (!resolved) continue;

      if (start > lastIndex) {
        segments.push({ kind: "text", value: value.slice(lastIndex, start) });
      }
      segments.push({ kind: "ref", ref: resolved });
      lastIndex = start + raw.length;
    }

    if (lastIndex === 0) return [{ kind: "text", value }];
    if (lastIndex < value.length) {
      segments.push({ kind: "text", value: value.slice(lastIndex) });
    }
    return segments;
  };

  return {
    hasEntries,
    resolveToken,
    splitText,
  };
}
