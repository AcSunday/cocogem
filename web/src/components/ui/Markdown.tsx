import { memo, useId, useLayoutEffect, useMemo, useRef, useState } from "react";
import type { ReactNode } from "react";
import { createPortal } from "react-dom";
import type { Link, Parent, Root, RootContent, Text } from "mdast";
import ReactMarkdown, { type Components } from "react-markdown";
import remarkGfm from "remark-gfm";
import {
  sourceOriginalImageURL,
  type Artifact,
  type Message,
  type Source,
  type Step,
} from "../../api/client";
import {
  filterImageSources,
  findPlainTextImageMatches,
  isImageMediaOrPath,
  matchImageSource,
  parseFileRef,
  resolveMarkdownImageSrc,
  splitTextFileRefs,
  type FileRef,
  type ImagePreview,
} from "../../lib/fileRefs";
import {
  createInternalRefIndex,
  extractTrailingRefPrefix,
  type InternalRefIndex,
  type InternalRefMember,
  type ResolvedInternalRef,
} from "../../lib/internalRefs";
import { t, useLanguage } from "../../lib/i18n";
import { Avatar } from "./Avatar";
import { scoped } from "../../styles/classes";
import controls from "../../styles/controls.module.css";

const cx = scoped(controls);

/** Only the fields a rendered mention needs, so run snapshots and profiles both fit. */
export type MentionMember = InternalRefMember;

const MENTION_PREFIX = "#cocogem-mention-";
const FILE_PREFIX = "#cocogem-file-";
const REF_PREFIX = "#cocogem-ref-";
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
  // Match the same token boundaries as admission. Only a canonical handle
  // can run directly into a Chinese instruction.
  const names = entries
    .map(({ agent, name }) => {
      const end =
        name === agent.handle
          ? String.raw`(?=\p{Script=Han}|[^\p{L}]|$)`
          : String.raw`(?!\p{L})`;
      return escapeRegExp(name) + end;
    })
    .join("|");
  return new RegExp(
    String.raw`(^|[\s\p{Script=Han}，。！？：；、（(,;:!?])@(${names})(?![\p{N}\p{M}_/@\\-]|\.[\p{L}\p{N}])`,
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

function makeRefLink(ref: ResolvedInternalRef): Link {
  return {
    type: "link",
    url: `${REF_PREFIX}${encodeURIComponent(ref.raw)}`,
    children: [{ type: "text", value: ref.label }],
  };
}

function pushTextWithFileRefs(
  value: string,
  enableFileLinks: boolean,
  out: RootContent[],
) {
  if (!enableFileLinks) {
    out.push({ type: "text", value });
    return;
  }
  for (const segment of splitTextFileRefs(value)) {
    if (segment.kind === "text") {
      out.push({ type: "text", value: segment.value });
      continue;
    }
    const fileLink: Link = {
      type: "link",
      url: `${FILE_PREFIX}${encodeURIComponent(segment.value)}`,
      children: [{ type: "text", value: segment.value }],
    };
    out.push(fileLink);
  }
}

function pushTextWithRefsAndFileLinks(
  value: string,
  enableFileLinks: boolean,
  refIndex: InternalRefIndex,
  out: RootContent[],
) {
  if (!refIndex.hasEntries) {
    pushTextWithFileRefs(value, enableFileLinks, out);
    return;
  }
  for (const segment of refIndex.splitText(value)) {
    if (segment.kind === "text") {
      pushTextWithFileRefs(segment.value, enableFileLinks, out);
      continue;
    }
    out.push(makeRefLink(segment.ref));
  }
}

function rewrite(
  parent: Parent,
  matcher: RegExp | null,
  byName: Map<string, Entry>,
  enableFileLinks: boolean,
  refIndex: InternalRefIndex,
) {
  const children: RootContent[] = [];
  for (const child of parent.children as RootContent[]) {
    if (child.type === "text") {
      if (!matcher) {
        pushTextWithRefsAndFileLinks(
          child.value,
          enableFileLinks,
          refIndex,
          children,
        );
        continue;
      }
      for (const piece of splitText(child.value, matcher, byName)) {
        if ("text" in piece) {
          pushTextWithRefsAndFileLinks(
            piece.text,
            enableFileLinks,
            refIndex,
            children,
          );
          continue;
        }
        const id = encodeURIComponent(piece.mention.agent.id);
        const mentionLink: Link = {
          type: "link",
          url: `${MENTION_PREFIX}${id}`,
          children: [{ type: "text", value: piece.label }],
        };
        children.push(mentionLink);
      }
      continue;
    }
    if (child.type === "inlineCode" && refIndex.hasEntries) {
      const prev = children[children.length - 1];
      if (prev && prev.type === "text") {
        const trailing = extractTrailingRefPrefix(prev.value);
        if (trailing) {
          const combined = refIndex.resolveToken(
            `${trailing.prefix}${child.value}`,
          );
          if (combined) {
            if (trailing.head) {
              const nextText: Text = { type: "text", value: trailing.head };
              children[children.length - 1] = nextText;
            } else {
              children.pop();
            }
            children.push(makeRefLink(combined));
            continue;
          }
        }
      }
      const resolved = refIndex.resolveToken(child.value);
      if (resolved) {
        children.push(makeRefLink(resolved));
        continue;
      }
    }
    if (!SKIP_PARENTS.has(child.type) && "children" in child)
      rewrite(child as Parent, matcher, byName, enableFileLinks, refIndex);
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
  // Exclude unrelated file metadata once, before walking every text node.
  const images = filterImageSources(sources);
  if (!images.length) return;
  const seen = new Set<string>();
  collectExplicitImageSourceIds(root, images, seen);
  walkContainerAndLiftImages(root, images, numberedSources, seen);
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

type MarkdownProps = {
  text: string;
  members?: MentionMember[];
  threadID?: string;
  sources?: Source[];
  visualSources?: Source[];
  artifacts?: Artifact[];
  messages?: Pick<Message, "id" | "agent_name" | "role">[];
  steps?: Pick<Step, "id" | "agent_name" | "role">[];
  resolveInternalRefs?: boolean;
  highlightMentions?: boolean;
  onOpenFile?: (ref: FileRef) => void;
  onOpenImage?: (preview: ImagePreview) => void;
  onOpenSource?: (id: string) => void;
  onOpenArtifact?: (artifact: Artifact) => void;
};

// Internal references read labels, never the changing body of another reply.
function sameLabels(
  a: MarkdownProps["messages"],
  b: MarkdownProps["messages"],
) {
  return (
    a === b ||
    (!!a &&
      !!b &&
      a.length === b.length &&
      a.every(
        (item, i) =>
          item === b[i] ||
          (item.id === b[i].id &&
            item.role === b[i].role &&
            item.agent_name === b[i].agent_name),
      ))
  );
}

function sameItems<T>(a?: T[], b?: T[]) {
  return (
    a === b ||
    (!!a && !!b && a.length === b.length && a.every((item, i) => item === b[i]))
  );
}

function sameMarkdown(a: MarkdownProps, b: MarkdownProps) {
  return (
    a.text === b.text &&
    sameItems(a.members, b.members) &&
    a.threadID === b.threadID &&
    a.sources === b.sources &&
    a.artifacts === b.artifacts &&
    a.resolveInternalRefs === b.resolveInternalRefs &&
    a.highlightMentions === b.highlightMentions &&
    a.onOpenFile === b.onOpenFile &&
    a.onOpenImage === b.onOpenImage &&
    a.onOpenSource === b.onOpenSource &&
    a.onOpenArtifact === b.onOpenArtifact &&
    sameLabels(a.steps, b.steps) &&
    sameLabels(a.messages, b.messages) &&
    sameItems(a.visualSources, b.visualSources)
  );
}

export const Markdown = memo(function Markdown({
  text,
  members = [],
  threadID,
  sources,
  visualSources,
  artifacts,
  messages,
  steps,
  resolveInternalRefs = true,
  highlightMentions = true,
  onOpenFile,
  onOpenImage,
  onOpenSource,
  onOpenArtifact,
}: MarkdownProps) {
  const [language] = useLanguage();
  const entries = useMemo(
    () => (highlightMentions ? entriesFor(members) : []),
    [highlightMentions, members],
  );
  const matcher = useMemo(() => matcherFor(entries), [entries]);
  const byName = useMemo(
    () => new Map(entries.map((entry) => [entry.name.toLowerCase(), entry])),
    [entries],
  );
  const byId = useMemo(
    () => new Map(members.map((member) => [member.id, member])),
    [members],
  );
  const refIndex = useMemo(
    () =>
      resolveInternalRefs
        ? createInternalRefIndex({
            sources,
            artifacts,
            members,
            messages,
            steps,
          })
        : createInternalRefIndex({}),
    [
      resolveInternalRefs,
      sources,
      artifacts,
      members,
      messages,
      steps,
      language,
    ],
  );
  const enableFileLinks = Boolean(onOpenFile);
  const enableImageInline = Boolean(onOpenImage && sources?.length);
  const enableInternalRefs = refIndex.hasEntries;
  const plugin = useMemo(
    () => () => (tree: Root) => {
      if (
        !matcher &&
        !enableFileLinks &&
        !enableImageInline &&
        !enableInternalRefs
      )
        return;
      if (enableImageInline && sources?.length) {
        liftBlockImages(tree, sources, visualSources);
      }
      if (matcher || enableFileLinks || enableInternalRefs) {
        rewrite(tree, matcher ?? null, byName, enableFileLinks, refIndex);
      }
    },
    [
      matcher,
      byName,
      enableFileLinks,
      enableImageInline,
      enableInternalRefs,
      refIndex,
      sources,
      visualSources,
    ],
  );
  const renderInternalRef = (resolved: ResolvedInternalRef) => {
    switch (resolved.kind) {
      case "member":
        return <Mention agent={resolved.member}>{resolved.label}</Mention>;
      case "source": {
        const isImage = isImageMediaOrPath(
          resolved.source.media_type ||
            resolved.source.path ||
            resolved.source.title,
          resolved.source.kind,
        );
        if (isImage && onOpenImage) {
          const imgUrl = sourceOriginalImageURL(resolved.source.id);
          const preview: ImagePreview = {
            src: imgUrl,
            title:
              resolved.source.title || resolved.source.path || resolved.label,
            downloadUrl: imgUrl,
            sourceId: resolved.source.id,
            path: resolved.source.path || undefined,
          };
          return (
            <button
              type="button"
              className={cx("inline-ref-chip")}
              title={resolved.title}
              onClick={() => onOpenImage(preview)}
            >
              {resolved.label}
            </button>
          );
        }
        if (onOpenSource) {
          return (
            <button
              type="button"
              className={cx("inline-ref-chip")}
              title={resolved.title}
              onClick={() => onOpenSource(resolved.source.id)}
            >
              {resolved.label}
            </button>
          );
        }
        if (onOpenFile && resolved.source.path) {
          const tab: FileRef["tab"] =
            resolved.source.kind === "diff" ? "diff" : undefined;
          const fileRef: FileRef = {
            path: resolved.source.path,
            ...(resolved.source.start_line > 0
              ? { startLine: resolved.source.start_line }
              : {}),
            ...(resolved.source.end_line > 0
              ? { endLine: resolved.source.end_line }
              : {}),
            ...(tab ? { tab } : {}),
            label: resolved.label,
          };
          return (
            <button
              type="button"
              className={cx("inline-ref-chip")}
              title={resolved.title}
              onClick={() => onOpenFile(fileRef)}
            >
              {resolved.label}
            </button>
          );
        }
        return (
          <span className={cx("inline-ref-chip")} title={resolved.title}>
            {resolved.label}
          </span>
        );
      }
      case "artifact":
        if (onOpenArtifact) {
          return (
            <button
              type="button"
              className={cx("inline-ref-chip")}
              title={resolved.title}
              onClick={() => onOpenArtifact(resolved.artifact)}
            >
              {resolved.label}
            </button>
          );
        }
        return (
          <span className={cx("inline-ref-chip")} title={resolved.title}>
            {resolved.label}
          </span>
        );
      case "message":
      case "step":
        return (
          <span className={cx("inline-ref-chip")} title={resolved.title}>
            {resolved.label}
          </span>
        );
      default: {
        const _exhaustive: never = resolved;
        return _exhaustive;
      }
    }
  };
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
      if (href?.startsWith(REF_PREFIX) && refIndex.hasEntries) {
        let raw: string;
        try {
          raw = decodeURIComponent(href.slice(REF_PREFIX.length));
        } catch {
          raw = href.slice(REF_PREFIX.length);
        }
        const resolved = refIndex.resolveToken(raw);
        if (resolved) return renderInternalRef(resolved);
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
}, sameMarkdown);
