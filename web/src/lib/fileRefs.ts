import {
  sourceOriginalImageURL,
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

export type ImagePreview = {
  src: string;
  title: string;
  downloadUrl?: string;
  sourceId?: string;
  path?: string;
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

const LINE_HASH_RE = /#L(\d+)(?:-L?(\d+))?$/i;
const escapeRegExp = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
const LINE_COLON_RE = /:(\d+)(?:-(\d+))?(?::\d+)?$/;
const SAFE_DATA_IMAGE_RE = /^data:image\/(?:png|jpeg|gif|webp);base64,/i;

export function isImageMediaOrPath(
  pathOrMedia?: string | null,
  kind?: string | null,
): boolean {
  if (kind === "image") return true;
  if (!pathOrMedia) return false;
  const trimmed = pathOrMedia.trim().toLowerCase();
  if (trimmed.startsWith("image/")) return true;
  const clean = trimmed.split(/[?#]/)[0] ?? "";
  const dot = clean.lastIndexOf(".");
  if (dot < 0) return false;
  return IMAGE_EXTS.has(clean.slice(dot + 1));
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

/**
 * Parses a candidate file reference such as:
 * - `internal/httpapi/thread_files.go:10-25`
 * - `web/src/components/Markdown.tsx#L12-L40`
 * - `file:///Users/sunday/Workspace/cocogem/Makefile#L5`
 * - `README.md`
 * Returns null for web URLs, timestamps, version numbers, or ordinary prose.
 */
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

// Matches:
// 1. http(s):// URLs (consumed and skipped so embedded paths are not mis-parsed)
// 2. file:// URLs
// 3. Paths containing at least one `/` with optional :line / #L suffix
// 4. Standalone image filenames (e.g. `standalone.png`) without requiring a line suffix
// 5. Other bare filenames only when accompanied by a :line or #L annotation (avoids `Node.js`)
const TEXT_FILE_TOKEN_RE =
  /(?:https?:\/\/[^\s<>()[\]"']+|file:\/\/[^\s<>()[\]"']+|(?:\.{0,2}\/)?(?:[A-Za-z0-9_@.-]+\/)+[A-Za-z0-9_.-]+(?::\d+(?:-\d+)?(?::\d+)?|#L\d+(?:-L?\d+)?)?|[A-Za-z0-9_][A-Za-z0-9_.-]*\.(?:png|jpe?g|gif|webp|svg|bmp|ico)(?![A-Za-z0-9_.-])|[A-Za-z0-9_-]+\.[A-Za-z0-9]{1,8}(?::\d+(?:-\d+)?(?::\d+)?|#L\d+(?:-L?\d+)?))/gi;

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

function normalizeImagePath(value: string): string {
  return value.replace(/^(?:\.\/)+/, "");
}

export function filterImageSources(sources: Source[]): Source[] {
  return sources.filter((s) =>
    isImageMediaOrPath(s.media_type || s.path || s.title, s.kind),
  );
}

/**
 * Matches a raw string (from markdown image src, plain text, or inline code)
 * against the sources array with deterministic precedence and ambiguity guards:
 *   1. Exact source ID
 *   2. Exact normalized path
 *   3. Relative path suffix against an absolute source path (e.g. `captures/x.png` -> `/repo/captures/x.png`)
 *   4. Unique basename or exact title (when no slash is present)
 *   5. Unique exact title containing `/`
 *
 * Also strips optional Markdown image title (`src "title"`, `src 'title'`, `src (title)`)
 * and angle brackets (`<src>`).
 */
export function matchImageSource(
  raw: string,
  sources: Source[],
): Source | undefined {
  if (!raw || !sources.length) return undefined;
  const trimmed = raw.trim();
  if (!trimmed) return undefined;
  const noTitle = trimmed
    .replace(/\s+(?:"[^"]*"|'[^']*'|\([^)]*\))$/, "")
    .trim();
  const unwrapped = noTitle.replace(/^<(.+)>$/, "$1").trim();
  if (!unwrapped) return undefined;
  const clean = normalizeImagePath(stripFileScheme(unwrapped));
  if (!clean) return undefined;
  const decoded = safeDecodeURIComponent(clean);

  const imageSources = filterImageSources(sources);
  if (!imageSources.length) return undefined;

  // Tier 1: exact source ID
  for (let i = imageSources.length - 1; i >= 0; i--) {
    const s = imageSources[i];
    if (s.id === trimmed || s.id === unwrapped || s.id === clean) {
      return s;
    }
  }

  // Tier 2: exact normalized path
  for (let i = imageSources.length - 1; i >= 0; i--) {
    const s = imageSources[i];
    const normPath = normalizeImagePath(s.path ?? "");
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
    const suffixMatches = imageSources.filter((s) => {
      const normPath = normalizeImagePath(s.path ?? "");
      return (
        normPath !== "" &&
        (normPath.endsWith("/" + clean) || normPath.endsWith("/" + decoded))
      );
    });
    if (suffixMatches.length === 1) return suffixMatches[0];
    if (suffixMatches.length > 1) {
      const distinctPaths = new Set(
        suffixMatches.map((s) => normalizeImagePath(s.path ?? "")),
      );
      if (distinctPaths.size === 1) return suffixMatches[suffixMatches.length - 1];
    }
  }

  // Tier 4: unique basename or exact title when ref has no slash
  if (!clean.includes("/")) {
    const baseMatches = imageSources.filter((s) => {
      const normPath = normalizeImagePath(s.path ?? "");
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
    const titleMatches = imageSources.filter((s) => {
      const srcTitle = (s.title ?? "").trim();
      return (
        srcTitle !== "" && (srcTitle === trimmed || srcTitle === unwrapped)
      );
    });
    if (titleMatches.length === 1) return titleMatches[0];
  }

  return undefined;
}

export type InlineImageMatch = {
  source: Source;
  label: string;
  start: number;
  end: number;
};

const CN_EXPLICIT_FIG_RE = /(?:截图|图片|附图)\s*([1-9]\d*)(?![0-9.])/g;
const CN_SHORT_FIG_RE =
  /(^|[\s*~_，,。；;、：:（([【见如看第上下左右中为是与和及])图\s*([1-9]\d*)(?![0-9.])/g;
const EN_FIG_RE =
  /(^|[^A-Za-z0-9_])(?:figure|fig\.|screenshot|image)\s*([1-9]\d*)(?![0-9.])/gi;

/**
 * Finds matched image references inside a plain-text segment (outside code
 * blocks, inline code, links, and explicit markdown image syntax), sorted in
 * order of appearance. Shared by both `Markdown` and `collectMentionedImageIds`
 * so inline rendering and strip deduplication never diverge.
 */
export function findPlainTextImageMatches(
  value: string,
  sources: Source[],
  numberedSources?: Source[],
): InlineImageMatch[] {
  if (!value || !sources.length) return [];
  const imageSources = filterImageSources(sources);
  if (!imageSources.length) return [];

  const orderedNumbered = filterImageSources(numberedSources ?? sources);
  const matches: InlineImageMatch[] = [];
  const occupied: Array<[number, number]> = [];
  const overlaps = (start: number, end: number) =>
    occupied.some(([s, e]) => start < e && end > s);
  const record = (source: Source, label: string, start: number, end: number) => {
    if (overlaps(start, end)) return;
    occupied.push([start, end]);
    matches.push({ source, label, start, end });
  };

  // 1. File / image path tokens (captures/result.png, standalone.png, file:///...)
  let offset = 0;
  for (const segment of splitTextFileRefs(value)) {
    const start = offset;
    const end = offset + segment.value.length;
    offset = end;
    if (segment.kind !== "file") continue;
    if (!isImageMediaOrPath(segment.value)) continue;
    const matched = matchImageSource(segment.value, imageSources);
    if (matched) {
      record(matched, segment.value, start, end);
    }
  }

  // 2. Explicit source IDs in plain text (e.g. `src-preview-1` or UUIDs)
  for (const s of imageSources) {
    if (!s.id || s.id.length < 3) continue;
    const idRe = new RegExp(
      `(^|[^A-Za-z0-9_-])(${escapeRegExp(s.id)})(?![A-Za-z0-9_-])`,
      "g",
    );
    for (const m of value.matchAll(idRe)) {
      const prefix = m[1] ?? "";
      const token = m[2] ?? "";
      const start = (m.index ?? 0) + prefix.length;
      const end = start + token.length;
      record(s, s.title || s.path || token, start, end);
    }
  }

  // 3. Numbered image references (图1, 截图 2, Figure 1, Screenshot 2)
  if (orderedNumbered.length > 0) {
    const recordNumbered = (numText: string, start: number, end: number) => {
      const idx = Number(numText) - 1;
      if (idx < 0 || idx >= orderedNumbered.length) return;
      const s = orderedNumbered[idx];
      record(s, s.title || s.path || value.slice(start, end), start, end);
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

  matches.sort((a, b) => a.start - b.start);
  return matches;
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

export type CollectMentionedImageOptions = {
  /**
   * Whether plain-text / inline-code / source-id / numbered mentions are
   * auto-inlined by `Markdown`. Must match `Markdown`'s `enableImageInline`
   * (i.e. `Boolean(onOpenImage)`) so hidden strip items are always rendered.
   * Defaults to `true`.
   */
  includeAutoInline?: boolean;
  /**
   * Ordered step visual sources used to resolve 1-based numbered references
   * like `图1` / `截图 2`. Defaults to image sources in `sources`.
   */
  numberedSources?: Source[];
};

/**
 * Scans a markdown text body and returns the set of image source IDs that
 * `Markdown` will render inline, so the visual-evidence strip can skip them
 * without ever dropping an image or rendering duplicates.
 *
 * Respects Markdown structure:
 *   - Fenced code blocks, indented code blocks, and link definitions are ignored
 *   - Markdown links `[label](dest)` do not auto-inline plain text or code
 *     (only explicit `![alt](src)` inside a link label is counted)
 *   - Standard `![alt](src)` images always count when matching `sources`
 *   - When `includeAutoInline` is true, inline code spans matching a source
 *     and plain-text paths / source IDs / numbered references count identically
 *     to `Markdown`'s remark plugin.
 */
export function collectMentionedImageIds(
  text: string,
  sources: Source[],
  options?: CollectMentionedImageOptions,
): Set<string> {
  const mentioned = new Set<string>();
  if (!text || !sources.length) return mentioned;

  const imageSources = filterImageSources(sources);
  if (!imageSources.length) return mentioned;

  const includeAutoInline = options?.includeAutoInline ?? true;
  const numberedSources = options?.numberedSources ?? imageSources;

  const scanExplicitImagesOnly = (fragment: string) => {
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
            const matched = matchImageSource(parsed.dest, imageSources);
            if (matched) mentioned.add(matched.id);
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
    if (includeAutoInline) {
      for (const m of findPlainTextImageMatches(
        plainBuf,
        imageSources,
        numberedSources,
      )) {
        mentioned.add(m.source.id);
      }
    }
    plainBuf = "";
  };

  let i = 0;
  let atLineStart = true;
  let prevLineBlank = true;
  let currentLineBlank = true;

  while (i < text.length) {
    if (atLineStart) {
      // 1. Fenced code block: ``` or ~~~ (up to 3 leading spaces)
      const rest = text.slice(i);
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
        if (includeAutoInline && codeValue.trim()) {
          const matched = matchImageSource(codeValue.trim(), imageSources);
          if (matched) mentioned.add(matched.id);
        }
        i = close + ticks;
        continue;
      }
      plainBuf += delim;
      i += ticks;
      continue;
    }

    // Explicit Markdown image: ![alt](dest)
    if (ch === "!" && text[i + 1] === "[") {
      const closeBracket = findClosingBracket(text, i + 1);
      if (closeBracket >= 0 && text[closeBracket + 1] === "(") {
        const parsed = parseParenDestination(text, closeBracket + 1);
        if (parsed) {
          flushPlain();
          const matched = matchImageSource(parsed.dest, imageSources);
          if (matched) mentioned.add(matched.id);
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
            const label = text.slice(i + 1, closeBracket);
            scanExplicitImagesOnly(label);
            i = parsed.end;
            continue;
          }
        } else if (nextChar === "[") {
          const closeRef = findClosingBracket(text, closeBracket + 1);
          if (closeRef >= 0) {
            flushPlain();
            const label = text.slice(i + 1, closeBracket);
            scanExplicitImagesOnly(label);
            i = closeRef + 1;
            continue;
          }
        }
      }
    }

    // Autolink <https://...> or <mailto:...>
    if (ch === "<") {
      const autoMatch = /^<(?:https?:\/\/|mailto:)[^>\s]+>/i.exec(text.slice(i));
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
  return mentioned;
}

/**
 * Resolves a Markdown image `src` into a fetchable authenticated URL inside the
 * thread UI, returning `undefined` when unsafe or empty.
 *
 * Uses `matchImageSource` so that relative-text vs absolute-path and basename
 * lookups are handled consistently with `collectMentionedImageIds`.
 */
export function resolveMarkdownImageSrc(
  rawSrc?: string,
  threadID?: string,
  sources?: Source[],
): { src: string; matchedSource?: Source; cleanPath?: string } | undefined {
  if (!rawSrc) return undefined;
  const trimmed = rawSrc.trim();
  if (!trimmed) return undefined;
  if (/^(?:javascript|vbscript):/i.test(trimmed)) return undefined;
  if (
    /^https?:\/\//i.test(trimmed) ||
    trimmed.startsWith("/api/") ||
    trimmed.startsWith("blob:") ||
    SAFE_DATA_IMAGE_RE.test(trimmed)
  ) {
    return { src: trimmed };
  }
  if (sources?.length) {
    const matched = matchImageSource(trimmed, sources);
    if (matched) {
      return {
        src: sourceOriginalImageURL(matched.id),
        matchedSource: matched,
        cleanPath: matched.path || stripFileScheme(trimmed).replace(/^\.\//, ""),
      };
    }
  }
  if (threadID) {
    const cleanPath = stripFileScheme(trimmed);
    return {
      src: threadFileRawURL(threadID, cleanPath),
      cleanPath,
    };
  }
  return undefined;
}
