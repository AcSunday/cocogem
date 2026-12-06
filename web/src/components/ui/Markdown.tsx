import { useId, useLayoutEffect, useMemo, useRef, useState } from "react";
import type { ReactNode } from "react";
import { createPortal } from "react-dom";
import type { Parent, Root, RootContent, Text } from "mdast";
import ReactMarkdown, { type Components } from "react-markdown";
import remarkGfm from "remark-gfm";
import type { Source } from "../../api/client";
import {
  findPlainTextImageMatches,
  isImageMediaOrPath,
  matchImageSource,
  parseFileRef,
  resolveMarkdownImageSrc,
  splitTextFileRefs,
  type FileRef,
  type ImagePreview,
} from "../../lib/fileRefs";
import { t } from "../../lib/i18n";
import { Avatar } from "./Avatar";
import { scoped } from "../../styles/classes";
import controls from "../../styles/controls.module.css";

const cx = scoped(controls);

/** Only the fields a rendered mention needs, so run snapshots and profiles both fit. */
export type MentionMember = {
  id: string;
  handle: string;
  display_name: string;
  aliases?: string[] | null;
  role_description?: string;
  avatar?: string;
};

const MENTION_PREFIX = "#cocogem-mention-";
const FILE_PREFIX = "#cocogem-file-";
const CARD_GAP = 6;
const VIEW_MARGIN = 8;
const SKIP_PARENTS = new Set([
  "link",
  "linkReference",
  "inlineCode",
  "code",
  "html",
  "definition",
]);
const LIFT_SKIP_NODES = new Set([
  "link",
  "linkReference",
  "code",
  "html",
  "definition",
  "image",
]);
const CONTAINER_BLOCKS = new Set(["root", "list", "listItem", "blockquote"]);
const LIFTABLE_BLOCKS = new Set(["paragraph", "heading", "table"]);

type Entry = { agent: MentionMember; name: string };
type Piece = { text: string } | { mention: Entry; label: string };

const escapeRegExp = (value: string) =>
  value.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");

/** Longest known spelling wins, so @小明 is not split by a member named 小. */
function entriesFor(members: MentionMember[]) {
  const byName = new Map<string, Entry>();
  for (const agent of members) {
    for (const raw of [
      agent.handle,
      agent.display_name,
      ...(agent.aliases ?? []),
    ]) {
      const name = raw?.trim();
      if (!name) continue;
      const key = name.toLowerCase();
      if (!byName.has(key)) byName.set(key, { agent, name });
    }
  }
  return [...byName.values()].sort((a, b) => b.name.length - a.name.length);
}

function matcherFor(entries: Entry[]) {
  if (!entries.length) return undefined;
  const names = entries.map((entry) => escapeRegExp(entry.name)).join("|");
  return new RegExp(
    `(^|[^\\p{L}\\p{N}_.%+\\-@])@(${names})(?![A-Za-z0-9_\\-]|\\.[A-Za-z])`,
    "giu",
  );
}

/**
 * Splits only text nodes. Code, raw HTML, link destinations and link labels are
 * never visited; an unknown @ stays ordinary text. The walker emits phrasing
 * nodes into the existing parent, so nested bold, lists and tables render once.
 */
function splitText(
  value: string,
  matcher: RegExp,
  byName: Map<string, Entry>,
): Piece[] {
  const pieces: Piece[] = [];
  let last = 0;
  for (const match of value.matchAll(matcher)) {
    const boundary = match[1] ?? "";
    const name = match[2] ?? "";
    const entry = byName.get(name.toLowerCase());
    const at = (match.index ?? 0) + boundary.length;
    if (!entry || at < last) continue;
    if (at > last) pieces.push({ text: value.slice(last, at) });
    pieces.push({ mention: entry, label: `@${name}` });
    last = at + name.length + 1;
  }
  if (last < value.length) pieces.push({ text: value.slice(last) });
  return pieces;
}

function pushTextWithFileRefs(
  value: string,
  enableFileLinks: boolean,
  out: RootContent[],
) {
  if (!enableFileLinks) {
    out.push({ type: "text", value } as Text);
    return;
  }
  for (const segment of splitTextFileRefs(value)) {
    if (segment.kind === "text") {
      out.push({ type: "text", value: segment.value } as Text);
      continue;
    }
    out.push({
      type: "link",
      url: `${FILE_PREFIX}${encodeURIComponent(segment.value)}`,
      children: [{ type: "text", value: segment.value }],
    } as unknown as RootContent);
  }
}

function rewrite(
  parent: Parent,
  matcher: RegExp | null,
  byName: Map<string, Entry>,
  enableFileLinks: boolean,
) {
  const children: RootContent[] = [];
  for (const child of parent.children as RootContent[]) {
    if (child.type === "text") {
      if (!matcher) {
        pushTextWithFileRefs(child.value, enableFileLinks, children);
        continue;
      }
      for (const piece of splitText(child.value, matcher, byName)) {
        if ("text" in piece) {
          pushTextWithFileRefs(piece.text, enableFileLinks, children);
          continue;
        }
        const id = encodeURIComponent(piece.mention.agent.id);
        children.push({
          type: "link",
          url: `${MENTION_PREFIX}${id}`,
          children: [{ type: "text", value: piece.label }],
        } as unknown as RootContent);
      }
      continue;
    }
    if (!SKIP_PARENTS.has(child.type) && "children" in child)
      rewrite(child as Parent, matcher, byName, enableFileLinks);
    children.push(child);
  }
  parent.children = children as Parent["children"];
}

function collectExplicitImageSourceIds(
  node: Parent | RootContent,
  sources: Source[],
  out: Set<string>,
): void {
  if (node.type === "image") {
    const url = (node as unknown as { url?: string }).url ?? "";
    const matched = matchImageSource(url, sources);
    if (matched) out.add(matched.id);
    return;
  }
  if ("children" in node && Array.isArray(node.children)) {
    for (const child of node.children as RootContent[]) {
      collectExplicitImageSourceIds(child, sources, out);
    }
  }
}

function collectBlockImageMentions(
  node: Parent | RootContent,
  sources: Source[],
  numberedSources: Source[] | undefined,
  seen: Set<string>,
  out: Array<{ source: Source; alt: string }>,
): void {
  if (LIFT_SKIP_NODES.has(node.type)) return;
  if (node.type === "inlineCode") {
    const raw = ((node as unknown as { value?: string }).value ?? "").trim();
    if (!raw) return;
    const matched = matchImageSource(raw, sources);
    if (matched && !seen.has(matched.id)) {
      seen.add(matched.id);
      const alt = isImageMediaOrPath(raw)
        ? raw
        : matched.title || matched.path || raw;
      out.push({ source: matched, alt });
    }
    return;
  }
  if (node.type === "text") {
    const value = (node as Text).value ?? "";
    for (const m of findPlainTextImageMatches(value, sources, numberedSources)) {
      if (seen.has(m.source.id)) continue;
      seen.add(m.source.id);
      out.push({ source: m.source, alt: m.label });
    }
    return;
  }
  if ("children" in node && Array.isArray(node.children)) {
    for (const child of node.children as RootContent[]) {
      collectBlockImageMentions(child, sources, numberedSources, seen, out);
    }
  }
}

function walkContainerAndLiftImages(
  container: Parent,
  sources: Source[],
  numberedSources: Source[] | undefined,
  seen: Set<string>,
): void {
  const nextChildren: RootContent[] = [];
  for (const child of container.children as RootContent[]) {
    nextChildren.push(child);
    if (CONTAINER_BLOCKS.has(child.type) && "children" in child) {
      walkContainerAndLiftImages(child as Parent, sources, numberedSources, seen);
      continue;
    }
    if (LIFTABLE_BLOCKS.has(child.type)) {
      const lifted: Array<{ source: Source; alt: string }> = [];
      collectBlockImageMentions(child, sources, numberedSources, seen, lifted);
      if (lifted.length > 0) {
        nextChildren.push({
          type: "paragraph",
          data: {
            hName: "div",
            hProperties: { className: cx("md-image-gallery") },
          },
          children: lifted.map(
            (item) =>
              ({
                type: "image",
                url: item.source.id,
                alt: item.alt,
              }) as unknown as RootContent,
          ),
        } as unknown as RootContent);
      }
    }
  }
  container.children = nextChildren as Parent["children"];
}

/**
 * Walks the pristine MDAST tree before mention/file-link rewriting and lifts
 * matched image references (plain-text filenames, backtick paths/source IDs,
 * and numbered figure refs) into a clean image-card paragraph immediately after
 * the mentioning paragraph, list item, heading, blockquote paragraph, or table.
 *
 * Original sentence text and inline code chips stay intact so reading flow is
 * never broken, explicit `![alt](src)` images are never duplicated, and each
 * matched source ID is rendered at most once.
 */
function liftBlockImages(
  root: Root,
  sources: Source[],
  numberedSources?: Source[],
): void {
  if (!sources.length) return;
  const seen = new Set<string>();
  collectExplicitImageSourceIds(root, sources, seen);
  walkContainerAndLiftImages(root, sources, numberedSources, seen);
}

function Mention({
  agent,
  children,
}: {
  agent: MentionMember;
  children: ReactNode;
}) {
  const tooltip = useId();
  const [open, setOpen] = useState(false);
  const anchor = useRef<HTMLSpanElement>(null);
  const card = useRef<HTMLSpanElement>(null);
  const [position, setPosition] = useState({ left: 0, top: 0 });

  useLayoutEffect(() => {
    if (!open || !anchor.current || !card.current) return;
    const place = () => {
      if (!anchor.current || !card.current) return;
      const trigger = anchor.current.getBoundingClientRect();
      const { width, height } = card.current.getBoundingClientRect();
      // Fixed coordinates: prefer above the mention, flip below when the
      // viewport top is too close, then keep the card fully on screen.
      const below = trigger.bottom + CARD_GAP;
      let top = trigger.top - CARD_GAP - height;
      if (top < VIEW_MARGIN) top = below;
      setPosition({
        left: Math.max(
          VIEW_MARGIN,
          Math.min(trigger.left, window.innerWidth - VIEW_MARGIN - width),
        ),
        top: Math.max(
          VIEW_MARGIN,
          Math.min(top, window.innerHeight - VIEW_MARGIN - height),
        ),
      });
    };
    place();
    window.addEventListener("resize", place);
    window.addEventListener("scroll", place, true);
    return () => {
      window.removeEventListener("resize", place);
      window.removeEventListener("scroll", place, true);
    };
  }, [open]);

  return (
    <span
      className={cx("mention-wrap")}
      onMouseEnter={() => setOpen(true)}
      onMouseLeave={() => setOpen(false)}
    >
      <span
        ref={anchor}
        className={cx("mention")}
        tabIndex={0}
        aria-describedby={open ? tooltip : undefined}
        onFocus={() => setOpen(true)}
        onBlur={() => setOpen(false)}
        onKeyDown={(event) => {
          if (event.key === "Escape") {
            event.preventDefault();
            setOpen(false);
          }
        }}
      >
        {children}
      </span>
      {open &&
        createPortal(
          <span
            ref={card}
            className={cx("mention-card")}
            role="tooltip"
            id={tooltip}
            style={position}
          >
            <Avatar
              name={agent.display_name}
              avatar={agent.avatar}
            />
            <span className={cx("mention-detail")}>
              <strong>{agent.display_name}</strong>
              <span>@{agent.handle}</span>
              {agent.role_description && <span>{agent.role_description}</span>}
            </span>
          </span>,
          // Native dialogs paint in the top layer, so the card must stay
          // inside one when the mention is inside a modal.
          anchor.current?.closest("dialog") ?? document.body,
        )}
    </span>
  );
}

export function Markdown({
  text,
  members = [],
  threadID,
  sources,
  visualSources,
  onOpenFile,
  onOpenImage,
}: {
  text: string;
  members?: MentionMember[];
  threadID?: string;
  sources?: Source[];
  visualSources?: Source[];
  onOpenFile?: (ref: FileRef) => void;
  onOpenImage?: (preview: ImagePreview) => void;
}) {
  const entries = useMemo(() => entriesFor(members), [members]);
  const matcher = useMemo(() => matcherFor(entries), [entries]);
  const byName = useMemo(
    () => new Map(entries.map((entry) => [entry.name.toLowerCase(), entry])),
    [entries],
  );
  const byId = useMemo(
    () => new Map(members.map((member) => [member.id, member])),
    [members],
  );
  const enableFileLinks = Boolean(onOpenFile);
  const enableImageInline = Boolean(onOpenImage && sources?.length);
  const plugin = useMemo(
    () => () => (tree: Root) => {
      if (!matcher && !enableFileLinks && !enableImageInline) return;
      if (enableImageInline && sources?.length) {
        liftBlockImages(tree, sources, visualSources);
      }
      if (matcher || enableFileLinks) {
        rewrite(tree, matcher ?? null, byName, enableFileLinks);
      }
    },
    [matcher, byName, enableFileLinks, enableImageInline, sources, visualSources],
  );
  const components: Components = {
    a: ({ href, title, children }) => {
      // Generated mention links carry our private fragment; ordinary links,
      // including their destinations, are passed through unchanged.
      if (href?.startsWith(MENTION_PREFIX)) {
        let id = "";
        try {
          id = decodeURIComponent(href.slice(MENTION_PREFIX.length));
        } catch {
          // A user-written link that happens to share the prefix stays a link.
        }
        const agent = byId.get(id);
        if (agent) return <Mention agent={agent}>{children}</Mention>;
      }
      if (href?.startsWith(FILE_PREFIX) && onOpenFile) {
        let raw: string;
        try {
          raw = decodeURIComponent(href.slice(FILE_PREFIX.length));
        } catch {
          raw = href.slice(FILE_PREFIX.length);
        }
        const ref = parseFileRef(raw);
        if (ref) {
          return (
            <button
              type="button"
              className={cx("inline-file-link")}
              title={t("点击查看文件、指定行或 Diff", "Inspect file, lines or diff")}
              onClick={() => onOpenFile(ref)}
            >
              {children}
            </button>
          );
        }
      }
      if (href && onOpenFile) {
        const ref = parseFileRef(
          href,
          typeof children === "string" ? children : undefined,
        );
        if (ref) {
          return (
            <a
              href={href}
              title={title || t("点击查看文件、指定行或 Diff", "Inspect file, lines or diff")}
              className={cx("inline-file-link")}
              onClick={(event) => {
                event.preventDefault();
                onOpenFile(ref);
              }}
            >
              {children}
            </a>
          );
        }
      }
      return (
        <a
          href={href}
          title={title}
          target="_blank"
          rel="noopener noreferrer"
        >
          {children}
        </a>
      );
    },
    code: ({ className, children }) => {
      const textValue = typeof children === "string" ? children : "";
      const isBlock = Boolean(className) || textValue.includes("\n");
      if (!isBlock && textValue && onOpenFile) {
        const ref = parseFileRef(textValue);
        if (ref) {
          return (
            <button
              type="button"
              className={cx("inline-file-link", "inline-file-code")}
              title={t("点击查看文件、指定行或 Diff", "Inspect file, lines or diff")}
              onClick={() => onOpenFile(ref)}
            >
              <code>{children}</code>
            </button>
          );
        }
      }
      return <code className={className}>{children}</code>;
    },
    img: ({ src, alt, title }) => {
      const resolved = resolveMarkdownImageSrc(src, threadID, sources);
      if (!resolved) {
        return <span>{alt || ""}</span>;
      }
      const preview: ImagePreview = {
        src: resolved.src,
        title: alt || title || resolved.cleanPath || t("图片预览", "Image preview"),
        downloadUrl: resolved.src,
        sourceId: resolved.matchedSource?.id,
        path: resolved.cleanPath,
      };
      if (onOpenImage) {
        return (
          <button
            type="button"
            className={cx("md-image-thumb")}
            title={t("点击查看大图", "Click to view full image")}
            onClick={() => onOpenImage(preview)}
          >
            <img src={resolved.src} alt={alt || ""} loading="lazy" />
          </button>
        );
      }
      return (
        <img
          src={resolved.src}
          alt={alt || ""}
          title={title}
          className={cx("md-image-inline")}
          loading="lazy"
        />
      );
    },
    pre: (props) => <pre tabIndex={0}>{props.children}</pre>,
  };
  return (
    <div className={cx("markdown")}>
      <ReactMarkdown
        remarkPlugins={[remarkGfm, plugin]}
        urlTransform={(url) =>
          /^(?:javascript|vbscript):/i.test(url.trim()) ? "" : url
        }
        components={components}
      >
        {text}
      </ReactMarkdown>
    </div>
  );
}
