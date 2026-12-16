import {
  sourceOriginalMediaURL,
  threadFileRawURL,
  type Source,
} from "../api/client";

export type FileRef = {
  path: string;
  startLine?: number;
  endLine?: number;
  tab?: "file" | "diff";
  label?: string;
};

export type MediaKind = "image" | "video";

export type MediaPreview = {
  kind: MediaKind;
  src: string;
  title: string;
  downloadUrl?: string;
  mimeType?: string;
  sourceId?: string;
  path?: string;
};

export type MediaURLOverride = {
  src: string;
  downloadUrl: string;
};

const KNOWN_FILENAMES = new Set([
  "makefile",
  "dockerfile",
  "rakefile",
  "gemfile",
  "procfile",
  "license",
  "go.mod",
  "go.sum",
  "package.json",
  "tsconfig.json",
  "cargo.toml",
  "cargo.lock",
  "pyproject.toml",
  ".gitignore",
  ".env.example",
  ".env.sample",
  ".env.template",
]);

const CODE_AND_DOC_EXTS = new Set([
  "go",
  "ts",
  "tsx",
  "js",
  "jsx",
  "mjs",
  "cjs",
  "py",
  "rs",
  "java",
  "kt",
  "swift",
  "c",
  "cc",
  "cpp",
  "h",
  "hpp",
  "cs",
  "rb",
  "php",
  "sh",
  "bash",
  "zsh",
  "sql",
  "css",
  "scss",
  "less",
  "html",
  "htm",
  "svg",
  "xml",
  "json",
  "jsonl",
  "yaml",
  "yml",
  "toml",
  "ini",
  "conf",
  "cfg",
  "md",
  "mdx",
  "txt",
  "log",
  "diff",
  "patch",
  "csv",
  "tsv",
  "env",
  "png",
  "jpg",
  "jpeg",
  "gif",
  "webp",
  "bmp",
  "ico",
  "mp4",
  "webm",
  "mov",
  "m4v",
  "ogv",
  "pdf",
]);

const IMAGE_EXTS = new Set([
  "png",
  "jpg",
  "jpeg",
  "gif",
  "webp",
  "svg",
  "bmp",
  "ico",
]);

const VIDEO_EXTS = new Set(["mp4", "webm", "mov", "m4v", "ogv"]);

const NON_MEDIA_SOURCE_KINDS = new Set([
  "diff",
  "test",
  "search_snippet",
  "search_results",
  "native_search",
]);

const LINE_HASH_RE = /#L(\d+)(?:-L?(\d+))?$/i;
const escapeRegExp = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
const LINE_COLON_RE = /:(\d+)(?:-(\d+))?(?::\d+)?$/;
const SAFE_DATA_IMAGE_RE = /^data:image\/(?:png|jpeg|gif|webp);base64,/i;

export function mediaKindOf(
  pathOrMedia?: string | null,
  sourceKind?: string | null,
): MediaKind | null {
  if (sourceKind === "image") return "image";
  if (sourceKind === "video") return "video";
  if (!pathOrMedia) return null;
  const trimmed = pathOrMedia.trim().toLowerCase();
  if (!trimmed) return null;
  if (trimmed.startsWith("image/") || SAFE_DATA_IMAGE_RE.test(trimmed)) {
    return "image";
  }
  if (trimmed.startsWith("video/")) {
    return "video";
  }
  const clean = trimmed.split(/[?#]/)[0] ?? "";
  const dot = clean.lastIndexOf(".");
  if (dot < 0) return null;
  const ext = clean.slice(dot + 1);
  if (IMAGE_EXTS.has(ext)) return "image";
  if (VIDEO_EXTS.has(ext)) return "video";
  return null;
}

export function sourceMediaKind(
  source: Pick<Source, "kind" | "media_type" | "path" | "title">,
): MediaKind | null {
  if (source.kind === "image" || source.kind === "video") return source.kind;
  if (NON_MEDIA_SOURCE_KINDS.has(source.kind)) return null;
  const fromMime = mediaKindOf(source.media_type);
  if (fromMime) return fromMime;
  if (
    source.media_type &&
    source.media_type.trim().toLowerCase().startsWith("text/")
  ) {
    return null;
  }
  return mediaKindOf(source.path) ?? mediaKindOf(source.title);
}

export function artifactFileMediaKind(file: {
  media_type?: string | null;
  name?: string | null;
}): MediaKind | null {
  const fromMime = mediaKindOf(file.media_type);
  if (fromMime) return fromMime;
  if (
    file.media_type &&
    file.media_type.trim().toLowerCase().startsWith("text/")
  ) {
    return null;
  }
  return mediaKindOf(file.name);
}

export function isImageMediaOrPath(
  pathOrMedia?: string | null,
  kind?: string | null,
): boolean {
  return mediaKindOf(pathOrMedia, kind) === "image";
}

export function isVideoMediaOrPath(
  pathOrMedia?: string | null,
  kind?: string | null,
): boolean {
  return mediaKindOf(pathOrMedia, kind) === "video";
}

export function isPreviewableMediaOrPath(
  pathOrMedia?: string | null,
  kind?: string | null,
): boolean {
  return mediaKindOf(pathOrMedia, kind) !== null;
}

export function stripFileScheme(raw: string): string {
  const trimmed = raw.trim();
  if (!trimmed.toLowerCase().startsWith("file://")) return trimmed;
  try {
    const parsed = new URL(trimmed);
    if (parsed.protocol === "file:" && parsed.pathname) {
      return decodeURIComponent(parsed.pathname) + parsed.hash;
    }
  } catch {
    // Fall back to direct prefix stripping for synthetic/relative file URLs.
  }
  return trimmed.slice("file://".length);
}

export function parseFileRef(raw: string, label?: string): FileRef | null {
  let text = raw.trim();
  if (!text || text.length > 512) return null;
  if (/^[\s("'[]|[\s)"'\]]$/.test(text)) {
    text = text.replace(/^["'([]+/, "").replace(/["')\],.;:!?]+$/, "");
  }
  if (!text) return null;
  const hadFileScheme = text.toLowerCase().startsWith("file://");
  if (hadFileScheme) {
    text = stripFileScheme(text);
  }
  if (
    /^(?:https?|mailto|tel|javascript|data|blob):/i.test(text) ||
    text.startsWith("#") ||
    text.startsWith("@") ||
    /\s/.test(text)
  ) {
    return null;
  }

  let startLine: number | undefined;
  let endLine: number | undefined;
  let basePath = text;

  const hashMatch = LINE_HASH_RE.exec(basePath);
  if (hashMatch) {
    startLine = Number(hashMatch[1]);
    if (hashMatch[2]) endLine = Number(hashMatch[2]);
    basePath = basePath.slice(0, hashMatch.index);
  } else {
    const colonMatch = LINE_COLON_RE.exec(basePath);
    if (colonMatch) {
      startLine = Number(colonMatch[1]);
      if (colonMatch[2]) endLine = Number(colonMatch[2]);
      basePath = basePath.slice(0, colonMatch.index);
    }
  }

  if (!basePath || basePath.endsWith("/")) return null;
  if (startLine && endLine && endLine < startLine) {
    endLine = startLine;
  }

  // Reject version strings like v1.2.3 or pure numeric dotted values like 127.0.0.1
  if (/^v?\d+(?:\.\d+)+$/i.test(basePath)) return null;
  // Reject host:port patterns without path separator unless the filename itself has a code extension
  const fileName = basePath.split("/").pop() ?? "";
  const lowerName = fileName.toLowerCase();
  const dotIndex = lowerName.lastIndexOf(".");
  const ext = dotIndex > 0 ? lowerName.slice(dotIndex + 1) : "";

  if (
    !hadFileScheme &&
    !basePath.includes("/") &&
    !KNOWN_FILENAMES.has(lowerName) &&
    !CODE_AND_DOC_EXTS.has(ext)
  ) {
    return null;
  }
  if (
    !hadFileScheme &&
    basePath.includes("/") &&
    !basePath.startsWith("./") &&
    !basePath.startsWith("../") &&
    !basePath.startsWith("/")
  ) {
    // Require either an extension, known filename, line suffix, or a multi-char directory prefix
    // to avoid matching things like `HTTP/1.1` or `2026/11/28`.
    if (/^\d+(?:\/\d+)+$/.test(basePath)) return null;
    if (/^HTTP\/\d/i.test(basePath)) return null;
    if (!ext && !KNOWN_FILENAMES.has(lowerName) && !startLine) return null;
  }
  if (!/^[A-Za-z0-9_./~@-]+$/.test(basePath)) return null;

  return {
    path: basePath,
    ...(startLine ? { startLine } : {}),
    ...(endLine ? { endLine } : {}),
    ...(label ? { label } : {}),
  };
}

export type TextSegment =
  | { kind: "text"; value: string }
  | { kind: "file"; value: string; ref: FileRef };

const HTTP_URL_PATTERN = String.raw`https?:\/\/[^\s<>()[\]"']+`;
const FILE_URL_PATTERN = String.raw`file:\/\/[^\s<>()[\]"']+`;
const LINE_SUFFIX_PATTERN = String.raw`(?::\d+(?:-\d+)?(?::\d+)?|#L\d+(?:-L?\d+)?)`;
const SLASH_PATH_PATTERN = String.raw`(?:\.{0,2}\/)?(?:[A-Za-z0-9_@.-]+\/)+[A-Za-z0-9_.-]+${LINE_SUFFIX_PATTERN}?`;
const STANDALONE_MEDIA_FILENAME_PATTERN = String.raw`[A-Za-z0-9_][A-Za-z0-9_.-]*\.(?:png|jpe?g|gif|webp|svg|bmp|ico|mp4|webm|mov|m4v|ogv)(?![A-Za-z0-9_.-])`;
const LINE_ANNOTATED_FILENAME_PATTERN = String.raw`[A-Za-z0-9_-]+\.[A-Za-z0-9]{1,8}${LINE_SUFFIX_PATTERN}`;

const TEXT_FILE_TOKEN_RE = new RegExp(
  `(?:${[
    HTTP_URL_PATTERN,
    FILE_URL_PATTERN,
    SLASH_PATH_PATTERN,
    STANDALONE_MEDIA_FILENAME_PATTERN,
    LINE_ANNOTATED_FILENAME_PATTERN,
  ].join("|")})`,
  "gi",
);

/** Splits plain prose into text and clickable file-reference segments without altering layout. */
export function splitTextFileRefs(text: string): TextSegment[] {
  if (!text) return [];
  const out: TextSegment[] = [];
  let lastIndex = 0;
  TEXT_FILE_TOKEN_RE.lastIndex = 0;
  for (const match of text.matchAll(TEXT_FILE_TOKEN_RE)) {
    const raw = match[0];
    if (/^https?:\/\//i.test(raw)) continue;
    const start = match.index ?? 0;
    const prev = start > 0 ? text[start - 1] : "";
    // Do not break URLs (`https://...`), email addresses (`a@b.com`), or property access (`foo.bar.baz()`).
    if (prev === "@" || prev === ":" || prev === "=") continue;
    const after = text[start + raw.length] ?? "";
    if (after === "(" && !raw.includes("/") && !raw.includes(":")) continue;

    // Trim trailing sentence punctuation while keeping line suffixes intact.
    const trimmed = raw.replace(/[.,;!?]+$/, "");
    const ref = parseFileRef(trimmed);
    if (!ref) continue;

    if (start > lastIndex) {
      out.push({ kind: "text", value: text.slice(lastIndex, start) });
    }
    out.push({ kind: "file", value: trimmed, ref });
    lastIndex = start + trimmed.length;
  }
  if (lastIndex < text.length) {
    out.push({ kind: "text", value: text.slice(lastIndex) });
  }
  return out.length ? out : [{ kind: "text", value: text }];
}

function safeDecodeURIComponent(value: string): string {
  try {
    return decodeURIComponent(value);
  } catch {
    return value;
  }
}

function normalizeMediaPath(value: string): string {
  return value.replace(/^(?:\.\/)+/, "");
}

function unwrapMarkdownDestination(raw: string): string {
  const trimmed = raw.trim();
  if (!trimmed) return "";
  const noTitle = trimmed
    .replace(/\s+(?:"[^"]*"|'[^']*'|\([^)]*\))$/, "")
    .trim();
  return noTitle.replace(/^<(.+)>$/, "$1").trim();
}

export function filterMediaSources(sources: Source[]): Source[] {
  return sources.filter((s) => sourceMediaKind(s) !== null);
}

export function filterImageSources(sources: Source[]): Source[] {
  return sources.filter((s) => sourceMediaKind(s) === "image");
}

function filterVideoSources(sources: Source[]): Source[] {
  return sources.filter((s) => sourceMediaKind(s) === "video");
}

function matchUniqueBareFilenameSource(
  candidates: Source[],
  clean: string,
  decoded: string,
): Source | undefined {
  const cleanBase = clean.split("/").pop() ?? "";
  const decodedBase = decoded.split("/").pop() ?? "";
  if (!cleanBase) return undefined;
  const bareMatches = candidates.filter((s) => {
    const normPath = normalizeMediaPath(s.path ?? "");
    const srcTitle = (s.title ?? "").trim();
    if (normPath.includes("/") || srcTitle.includes("/")) return false;
    return (
      (normPath !== "" &&
        (normPath === cleanBase || normPath === decodedBase)) ||
      (srcTitle !== "" && (srcTitle === cleanBase || srcTitle === decodedBase))
    );
  });
  return bareMatches.length === 1 ? bareMatches[0] : undefined;
}

function matchFilteredSource(
  raw: string,
  candidates: Source[],
): Source | undefined {
  if (!raw || !candidates.length) return undefined;
  const trimmed = raw.trim();
  if (!trimmed) return undefined;
  const unwrapped = unwrapMarkdownDestination(trimmed);
  if (!unwrapped) return undefined;
  const clean = normalizeMediaPath(stripFileScheme(unwrapped));
  if (!clean) return undefined;
  const decoded = safeDecodeURIComponent(clean);

  // Tier 1: exact source ID
  for (let i = candidates.length - 1; i >= 0; i--) {
    const s = candidates[i];
    if (s.id === trimmed || s.id === unwrapped || s.id === clean) {
      return s;
    }
  }

  // Tier 2: exact normalized path
  for (let i = candidates.length - 1; i >= 0; i--) {
    const s = candidates[i];
    const normPath = normalizeMediaPath(s.path ?? "");
    if (
      normPath &&
      (s.path === trimmed ||
        s.path === unwrapped ||
        normPath === clean ||
        normPath === decoded)
    ) {
      return s;
    }
  }

  // Tier 3: relative path suffix match against absolute source path
  if (clean.includes("/")) {
    const suffixMatches = candidates.filter((s) => {
      const normPath = normalizeMediaPath(s.path ?? "");
      return (
        normPath !== "" &&
        (normPath.endsWith("/" + clean) || normPath.endsWith("/" + decoded))
      );
    });
    if (suffixMatches.length === 1) return suffixMatches[0];
    if (suffixMatches.length > 1) {
      const distinctPaths = new Set(
        suffixMatches.map((s) => normalizeMediaPath(s.path ?? "")),
      );
      if (distinctPaths.size === 1) {
        return suffixMatches[suffixMatches.length - 1];
      }
    }
  }

  // Tier 4: unique basename or exact title when ref has no slash
  if (!clean.includes("/")) {
    const baseMatches = candidates.filter((s) => {
      const normPath = normalizeMediaPath(s.path ?? "");
      const srcBase = normPath ? (normPath.split("/").pop() ?? "") : "";
      const srcTitle = (s.title ?? "").trim();
      return (
        (srcBase !== "" && (srcBase === clean || srcBase === decoded)) ||
        (srcTitle !== "" &&
          (srcTitle === clean || srcTitle === decoded || srcTitle === trimmed))
      );
    });
    if (baseMatches.length === 1) return baseMatches[0];
  } else {
    // Tier 5: unique exact title containing `/`
    const titleMatches = candidates.filter((s) => {
      const srcTitle = (s.title ?? "").trim();
      return (
        srcTitle !== "" && (srcTitle === trimmed || srcTitle === unwrapped)
      );
    });
    if (titleMatches.length === 1) return titleMatches[0];

    const bareMatch = matchUniqueBareFilenameSource(candidates, clean, decoded);
    if (bareMatch) return bareMatch;
  }

  return undefined;
}

export function matchMediaSource(
  raw: string,
  sources: Source[],
): Source | undefined {
  return matchFilteredSource(raw, filterMediaSources(sources));
}

export function matchImageSource(
  raw: string,
  sources: Source[],
): Source | undefined {
  return matchFilteredSource(raw, filterImageSources(sources));
}

export type InlineMediaMatch = {
  source: Source;
  kind: MediaKind;
  label: string;
  start: number;
  end: number;
};

export type InlineImageMatch = InlineMediaMatch;

const CN_EXPLICIT_FIG_RE = /(?:截图|图片|附图)\s*([1-9]\d*)(?![0-9.])/g;
const CN_SHORT_FIG_RE =
  /(^|[\s*~_，,。；;、：:（([【见如看第上下左右中为是与和及])图\s*([1-9]\d*)(?![0-9.])/g;
const EN_FIG_RE =
  /(^|[^A-Za-z0-9_])(?:figure|fig\.|screenshot|image)\s*([1-9]\d*)(?![0-9.])/gi;

const CN_VIDEO_RE = /(?:视频|录屏|录像)\s*([1-9]\d*)(?![0-9.])/g;
const EN_VIDEO_RE =
  /(^|[^A-Za-z0-9_])(?:video|recording|screencast)\s*([1-9]\d*)(?![0-9.])/gi;

export function findPlainTextMediaMatches(
  value: string,
  sources: Source[],
  numberedSources?: Source[],
): InlineMediaMatch[] {
  if (!value || !sources.length) return [];
  const mediaSources = filterMediaSources(sources);
  if (!mediaSources.length) return [];

  const numberedPool = numberedSources ?? sources;
  const orderedImages = filterImageSources(numberedPool);
  const orderedVideos = filterVideoSources(numberedPool);
  const matches: InlineMediaMatch[] = [];
  const occupied: Array<[number, number]> = [];
  const overlaps = (start: number, end: number) =>
    occupied.some(([s, e]) => start < e && end > s);
  const record = (
    source: Source,
    kind: MediaKind,
    label: string,
    start: number,
    end: number,
  ) => {
    if (overlaps(start, end)) return;
    occupied.push([start, end]);
    matches.push({ source, kind, label, start, end });
  };

  let offset = 0;
  for (const segment of splitTextFileRefs(value)) {
    const start = offset;
    const end = offset + segment.value.length;
    offset = end;
    if (segment.kind !== "file") continue;
    if (!isPreviewableMediaOrPath(segment.value)) continue;
    const matched = matchFilteredSource(segment.value, mediaSources);
    if (matched) {
      const kind =
        sourceMediaKind(matched) ?? mediaKindOf(segment.value) ?? "image";
      record(matched, kind, segment.value, start, end);
    }
  }

  // 2. Explicit source IDs in plain text (e.g. `src-preview-1` or UUIDs)
  for (const s of mediaSources) {
    if (!s.id || s.id.length < 3) continue;
    const kind = sourceMediaKind(s) ?? "image";
    const idRe = new RegExp(
      `(^|[^A-Za-z0-9_-])(${escapeRegExp(s.id)})(?![A-Za-z0-9_-])`,
      "g",
    );
    for (const m of value.matchAll(idRe)) {
      const prefix = m[1] ?? "";
      const token = m[2] ?? "";
      const start = (m.index ?? 0) + prefix.length;
      const end = start + token.length;
      record(s, kind, s.title || s.path || token, start, end);
    }
  }

  // 3. Numbered image references (图1, 截图 2, Figure 1, Screenshot 2)
  if (orderedImages.length > 0) {
    const recordNumbered = (numText: string, start: number, end: number) => {
      const idx = Number(numText) - 1;
      if (idx < 0 || idx >= orderedImages.length) return;
      const s = orderedImages[idx];
      record(
        s,
        "image",
        s.title || s.path || value.slice(start, end),
        start,
        end,
      );
    };

    for (const m of value.matchAll(CN_EXPLICIT_FIG_RE)) {
      const start = m.index ?? 0;
      recordNumbered(m[1] ?? "", start, start + m[0].length);
    }
    for (const m of value.matchAll(CN_SHORT_FIG_RE)) {
      const prefix = m[1] ?? "";
      const start = (m.index ?? 0) + prefix.length;
      recordNumbered(m[2] ?? "", start, (m.index ?? 0) + m[0].length);
    }
    for (const m of value.matchAll(EN_FIG_RE)) {
      const prefix = m[1] ?? "";
      const start = (m.index ?? 0) + prefix.length;
      recordNumbered(m[2] ?? "", start, (m.index ?? 0) + m[0].length);
    }
  }

  if (orderedVideos.length > 0) {
    const recordVideo = (numText: string, start: number, end: number) => {
      const idx = Number(numText) - 1;
      if (idx < 0 || idx >= orderedVideos.length) return;
      const s = orderedVideos[idx];
      record(
        s,
        "video",
        s.title || s.path || value.slice(start, end),
        start,
        end,
      );
    };

    for (const m of value.matchAll(CN_VIDEO_RE)) {
      const start = m.index ?? 0;
      recordVideo(m[1] ?? "", start, start + m[0].length);
    }
    for (const m of value.matchAll(EN_VIDEO_RE)) {
      const prefix = m[1] ?? "";
      const start = (m.index ?? 0) + prefix.length;
      recordVideo(m[2] ?? "", start, (m.index ?? 0) + m[0].length);
    }
  }

  matches.sort((a, b) => a.start - b.start);
  return matches;
}

export function findPlainTextImageMatches(
  value: string,
  sources: Source[],
  numberedSources?: Source[],
): InlineImageMatch[] {
  return findPlainTextMediaMatches(
    value,
    filterImageSources(sources),
    numberedSources ? filterImageSources(numberedSources) : undefined,
  );
}

/** Parses a balanced `[...]` bracket span starting at `openIdx`, returning the index of `]` or -1. */
function findClosingBracket(text: string, openIdx: number): number {
  let depth = 0;
  let i = openIdx;
  while (i < text.length) {
    const ch = text[i];
    if (ch === "\\" && i + 1 < text.length) {
      i += 2;
      continue;
    }
    if (ch === "`") {
      let ticks = 1;
      while (text[i + ticks] === "`") ticks++;
      const close = text.indexOf("`".repeat(ticks), i + ticks);
      if (close >= 0) {
        i = close + ticks;
        continue;
      }
      i += ticks;
      continue;
    }
    if (ch === "[") depth++;
    else if (ch === "]") {
      depth--;
      if (depth === 0) return i;
    }
    i++;
  }
  return -1;
}

/** Parses a Markdown link/image destination `(...)` starting at `openIdx`, returning inner text and end index. */
function parseParenDestination(
  text: string,
  openIdx: number,
): { dest: string; end: number } | null {
  if (text[openIdx] !== "(") return null;
  let i = openIdx + 1;
  let depth = 1;
  let inQuote: string | null = null;
  let inAngle = false;
  while (i < text.length && depth > 0) {
    const ch = text[i];
    if (ch === "\\" && i + 1 < text.length) {
      i += 2;
      continue;
    }
    if (inQuote) {
      if (ch === inQuote) inQuote = null;
      i++;
      continue;
    }
    if (inAngle) {
      if (ch === ">") inAngle = false;
      else if (ch === "\n") return null;
      i++;
      continue;
    }
    if (ch === "<" && text.slice(openIdx + 1, i).trim() === "") {
      inAngle = true;
    } else if (ch === '"' || ch === "'") {
      inQuote = ch;
    } else if (ch === "(") {
      depth++;
    } else if (ch === ")") {
      depth--;
      if (depth === 0) {
        return { dest: text.slice(openIdx + 1, i).trim(), end: i + 1 };
      }
    }
    i++;
  }
  return null;
}

type MarkdownMediaToken =
  | { kind: "explicit-media"; alt: string; dest: string }
  | { kind: "inline-code"; value: string }
  | { kind: "plain-text"; value: string };

function scanMarkdownMediaTokens(text: string): MarkdownMediaToken[] {
  const tokens: MarkdownMediaToken[] = [];
  if (!text) return tokens;

  const scanExplicitMediaOnly = (fragment: string) => {
    let idx = 0;
    while (idx < fragment.length) {
      if (fragment[idx] === "\\" && idx + 1 < fragment.length) {
        idx += 2;
        continue;
      }
      if (fragment[idx] === "`") {
        let ticks = 1;
        while (fragment[idx + ticks] === "`") ticks++;
        const close = fragment.indexOf("`".repeat(ticks), idx + ticks);
        idx = close >= 0 ? close + ticks : idx + ticks;
        continue;
      }
      if (fragment[idx] === "!" && fragment[idx + 1] === "[") {
        const closeBracket = findClosingBracket(fragment, idx + 1);
        if (closeBracket >= 0 && fragment[closeBracket + 1] === "(") {
          const parsed = parseParenDestination(fragment, closeBracket + 1);
          if (parsed) {
            tokens.push({
              kind: "explicit-media",
              alt: fragment.slice(idx + 2, closeBracket),
              dest: parsed.dest,
            });
            idx = parsed.end;
            continue;
          }
        }
      }
      idx++;
    }
  };

  let plainBuf = "";
  const flushPlain = () => {
    if (!plainBuf) return;
    tokens.push({ kind: "plain-text", value: plainBuf });
    plainBuf = "";
  };

  let i = 0;
  let atLineStart = true;
  let prevLineBlank = true;
  let currentLineBlank = true;

  while (i < text.length) {
    if (atLineStart) {
      const rest = text.slice(i);
      // 1. Fenced code block: ``` or ~~~ (up to 3 leading spaces)
      const fenceMatch = /^ {0,3}(`{3,}|~{3,})/.exec(rest);
      if (fenceMatch) {
        flushPlain();
        const fenceChar = fenceMatch[1][0];
        const fenceLen = fenceMatch[1].length;
        const firstNewline = text.indexOf("\n", i);
        if (firstNewline < 0) break;
        i = firstNewline + 1;
        const closeRe = new RegExp(
          `^ {0,3}${escapeRegExp(fenceChar)}{${fenceLen},}[ \\t]*$`,
        );
        while (i < text.length) {
          const nl = text.indexOf("\n", i);
          const lineEnd = nl < 0 ? text.length : nl;
          const line = text.slice(i, lineEnd).replace(/\r$/, "");
          i = nl < 0 ? text.length : nl + 1;
          if (closeRe.test(line)) break;
        }
        atLineStart = true;
        prevLineBlank = false;
        currentLineBlank = true;
        continue;
      }

      // 2. Indented code block (4 spaces or tab after a blank line / start)
      if (prevLineBlank && /^(?: {4}|\t)\S/.test(rest)) {
        flushPlain();
        const nl = text.indexOf("\n", i);
        i = nl < 0 ? text.length : nl + 1;
        atLineStart = true;
        prevLineBlank = true;
        currentLineBlank = true;
        continue;
      }

      // 3. Link reference definition: [label]: destination
      if (/^ {0,3}\[[^\]]+\]:[ \t]*\S/.test(rest)) {
        flushPlain();
        const nl = text.indexOf("\n", i);
        i = nl < 0 ? text.length : nl + 1;
        atLineStart = true;
        prevLineBlank = false;
        currentLineBlank = true;
        continue;
      }

      atLineStart = false;
    }

    const ch = text[i];

    if (ch === "\n") {
      flushPlain();
      prevLineBlank = currentLineBlank;
      currentLineBlank = true;
      atLineStart = true;
      i++;
      continue;
    }
    if (ch !== " " && ch !== "\t" && ch !== "\r") {
      currentLineBlank = false;
    }

    // Escaped character
    if (ch === "\\" && i + 1 < text.length) {
      plainBuf += text[i + 1];
      i += 2;
      continue;
    }

    // Inline code span: `...` or ``...``
    if (ch === "`") {
      let ticks = 1;
      while (text[i + ticks] === "`") ticks++;
      const delim = "`".repeat(ticks);
      let searchFrom = i + ticks;
      let close = -1;
      while (searchFrom < text.length) {
        const found = text.indexOf(delim, searchFrom);
        if (found < 0) break;
        const beforeOk = found === 0 || text[found - 1] !== "`";
        const afterOk = text[found + ticks] !== "`";
        if (beforeOk && afterOk) {
          close = found;
          break;
        }
        searchFrom = found + 1;
      }
      if (close >= 0) {
        flushPlain();
        const rawCode = text.slice(i + ticks, close);
        // CommonMark strips one leading & trailing space if both present and not all spaces
        const codeValue =
          rawCode.length >= 2 &&
          rawCode.startsWith(" ") &&
          rawCode.endsWith(" ") &&
          rawCode.trim().length > 0
            ? rawCode.slice(1, -1)
            : rawCode;
        tokens.push({ kind: "inline-code", value: codeValue });
        i = close + ticks;
        continue;
      }
      plainBuf += delim;
      i += ticks;
      continue;
    }

    if (ch === "!" && text[i + 1] === "[") {
      const closeBracket = findClosingBracket(text, i + 1);
      if (closeBracket >= 0 && text[closeBracket + 1] === "(") {
        const parsed = parseParenDestination(text, closeBracket + 1);
        if (parsed) {
          flushPlain();
          tokens.push({
            kind: "explicit-media",
            alt: text.slice(i + 2, closeBracket),
            dest: parsed.dest,
          });
          i = parsed.end;
          continue;
        }
      }
    }

    // Markdown link: [label](dest) or [label][ref]
    if (ch === "[") {
      const closeBracket = findClosingBracket(text, i);
      if (closeBracket >= 0) {
        const nextChar = text[closeBracket + 1];
        if (nextChar === "(") {
          const parsed = parseParenDestination(text, closeBracket + 1);
          if (parsed) {
            flushPlain();
            scanExplicitMediaOnly(text.slice(i + 1, closeBracket));
            i = parsed.end;
            continue;
          }
        } else if (nextChar === "[") {
          const closeRef = findClosingBracket(text, closeBracket + 1);
          if (closeRef >= 0) {
            flushPlain();
            scanExplicitMediaOnly(text.slice(i + 1, closeBracket));
            i = closeRef + 1;
            continue;
          }
        }
      }
    }

    // Autolink <https://...> or <mailto:...>
    if (ch === "<") {
      const autoMatch = /^<(?:https?:\/\/|mailto:)[^>\s]+>/i.exec(
        text.slice(i),
      );
      if (autoMatch) {
        flushPlain();
        i += autoMatch[0].length;
        continue;
      }
    }

    plainBuf += ch;
    i++;
  }

  flushPlain();
  return tokens;
}

export function autoInlineMediaEnabled(
  onOpenMedia: ((preview: MediaPreview) => void) | undefined,
): boolean {
  return Boolean(onOpenMedia);
}

export type CollectMentionedMediaOptions = {
  includeAutoInline?: boolean;
  numberedSources?: Source[];
};

export type CollectMentionedImageOptions = CollectMentionedMediaOptions;

export function collectMentionedMediaIds(
  text: string,
  sources: Source[],
  options?: CollectMentionedMediaOptions,
): Set<string> {
  const mentioned = new Set<string>();
  if (!text || !sources.length) return mentioned;

  const mediaSources = filterMediaSources(sources);
  if (!mediaSources.length) return mentioned;

  const includeAutoInline = options?.includeAutoInline ?? true;
  const numberedSources = options?.numberedSources ?? mediaSources;

  for (const token of scanMarkdownMediaTokens(text)) {
    switch (token.kind) {
      case "explicit-media": {
        const matched = matchFilteredSource(token.dest, mediaSources);
        if (matched) mentioned.add(matched.id);
        break;
      }
      case "inline-code": {
        if (!includeAutoInline) break;
        const trimmed = token.value.trim();
        if (!trimmed) break;
        const matched = matchFilteredSource(trimmed, mediaSources);
        if (matched) mentioned.add(matched.id);
        break;
      }
      case "plain-text": {
        if (!includeAutoInline) break;
        for (const m of findPlainTextMediaMatches(
          token.value,
          mediaSources,
          numberedSources,
        )) {
          mentioned.add(m.source.id);
        }
        break;
      }
      default: {
        const _exhaustive: never = token;
        return _exhaustive;
      }
    }
  }

  return mentioned;
}

export function collectMentionedImageIds(
  text: string,
  sources: Source[],
  options?: CollectMentionedImageOptions,
): Set<string> {
  return collectMentionedMediaIds(
    text,
    filterImageSources(sources),
    options
      ? {
          ...options,
          numberedSources: options.numberedSources
            ? filterImageSources(options.numberedSources)
            : undefined,
        }
      : undefined,
  );
}

export type ResolvedMarkdownMedia = {
  kind: MediaKind;
  src: string;
  downloadUrl: string;
  matchedSource?: Source;
  cleanPath?: string;
  mimeType?: string;
};

export function resolveMarkdownMediaSrc(
  rawSrc?: string,
  threadID?: string,
  sources?: Source[],
  mediaUrls?: ReadonlyMap<string, MediaURLOverride>,
): ResolvedMarkdownMedia | undefined {
  if (!rawSrc) return undefined;
  const trimmed = unwrapMarkdownDestination(rawSrc);
  if (!trimmed) return undefined;
  if (/^(?:javascript|vbscript):/i.test(trimmed)) return undefined;
  if (
    /^https?:\/\//i.test(trimmed) ||
    trimmed.startsWith("/api/") ||
    trimmed.startsWith("blob:") ||
    SAFE_DATA_IMAGE_RE.test(trimmed)
  ) {
    return {
      kind: mediaKindOf(trimmed) ?? "image",
      src: trimmed,
      downloadUrl: trimmed,
    };
  }
  if (sources?.length) {
    const matched = matchMediaSource(trimmed, sources);
    if (matched) {
      const override = mediaUrls?.get(matched.id);
      const fallbackUrl = sourceOriginalMediaURL(matched.id);
      const kind = sourceMediaKind(matched) ?? mediaKindOf(trimmed) ?? "image";
      return {
        kind,
        src: override?.src ?? fallbackUrl,
        downloadUrl: override?.downloadUrl ?? fallbackUrl,
        matchedSource: matched,
        cleanPath:
          matched.path || stripFileScheme(trimmed).replace(/^\.\//, ""),
        mimeType: matched.media_type || undefined,
      };
    }
  }
  if (threadID) {
    const cleanPath = stripFileScheme(trimmed);
    const url = threadFileRawURL(threadID, cleanPath);
    return {
      kind: mediaKindOf(cleanPath) ?? "image",
      src: url,
      downloadUrl: url,
      cleanPath,
    };
  }
  return undefined;
}
