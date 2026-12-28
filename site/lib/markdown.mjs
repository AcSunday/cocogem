const REPO_BLOB_BASE = 'https://github.com/AcSunday/cocogem/blob/main/';

const DOC_BASE_DIR = {
  overview: '',
  'web-deploy': 'docs/',
  product: 'docs/',
  security: '',
  contributing: '',
};

const INTERNAL_DOC_MAP = {
  'README.md': 'docs.html?doc=overview&lang=en',
  'README.zh-CN.md': 'docs.html?doc=overview&lang=zh',
  'docs/web-deployment.md': 'docs.html?doc=web-deploy&lang=en',
  'docs/web-deployment.zh-CN.md': 'docs.html?doc=web-deploy&lang=zh',
  'docs/product.md': 'docs.html?doc=product',
  'SECURITY.md': 'docs.html?doc=security',
  'CONTRIBUTING.md': 'docs.html?doc=contributing',
};

export function escapeHtml(value) {
  return String(value ?? '')
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;')
    .replaceAll("'", '&#39;');
}

function stripInlineMarkdown(raw) {
  return String(raw ?? '')
    .replace(/!\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/\[([^\]]+)\]\([^)]*\)/g, '$1')
    .replace(/`([^`]+)`/g, '$1')
    .replace(/<[^>]+>/g, '')
    .replace(/(\*\*|__|\*|_|~~)/g, '')
    .trim();
}

export function slugifyHeading(raw, counts = null) {
  const plain = stripInlineMarkdown(raw).toLowerCase();
  let slug = plain
    .replace(/[^\p{L}\p{N}\s\-_]/gu, '')
    .trim()
    .replace(/\s+/g, '-')
    .replace(/-+/g, '-')
    .replace(/^-+|-+$/g, '');
  if (!slug) {
    slug = 'section';
  }
  if (counts instanceof Map) {
    const seen = counts.get(slug) || 0;
    counts.set(slug, seen + 1);
    if (seen > 0) {
      return `${slug}-${seen}`;
    }
  }
  return slug;
}

function normalizePosixPath(baseDir, relPath) {
  const combined = `${baseDir}${relPath}`;
  const parts = [];
  for (const part of combined.split('/')) {
    if (!part || part === '.') continue;
    if (part === '..') {
      parts.pop();
    } else {
      parts.push(part);
    }
  }
  return parts.join('/');
}

function hasUnsafeScheme(value) {
  const compact = String(value ?? '').replace(/[\u0000-\u001f\s]+/g, '').toLowerCase();
  return (
    compact.startsWith('javascript:') ||
    compact.startsWith('vbscript:') ||
    compact.startsWith('data:')
  );
}

function encodeAnchor(rawHash) {
  if (!rawHash) return '';
  let decoded = rawHash;
  try {
    decoded = decodeURIComponent(rawHash);
  } catch {
    decoded = rawHash;
  }
  return `#${slugifyHeading(decoded)}`;
}

export function resolveDocHref(href, currentDoc = 'overview') {
  const trimmed = String(href ?? '').trim();
  if (!trimmed || hasUnsafeScheme(trimmed)) {
    return { href: '#', external: false };
  }

  if (/^https?:\/\//i.test(trimmed) || /^mailto:/i.test(trimmed)) {
    return { href: trimmed, external: true };
  }

  if (trimmed.startsWith('#')) {
    return { href: encodeAnchor(trimmed.slice(1)), external: false };
  }

  const hashIdx = trimmed.indexOf('#');
  const rawPath = hashIdx >= 0 ? trimmed.slice(0, hashIdx) : trimmed;
  const rawHash = hashIdx >= 0 ? trimmed.slice(hashIdx + 1) : '';
  const anchor = rawHash ? encodeAnchor(rawHash) : '';

  const baseDir = DOC_BASE_DIR[currentDoc] ?? '';
  const normalized = normalizePosixPath(baseDir, rawPath);

  if (Object.hasOwn(INTERNAL_DOC_MAP, normalized)) {
    return {
      href: `${INTERNAL_DOC_MAP[normalized]}${anchor}`,
      external: false,
    };
  }

  const safeRepoPath = normalized
    .split('/')
    .map((segment) => encodeURIComponent(segment))
    .join('/');
  return {
    href: `${REPO_BLOB_BASE}${safeRepoPath}${anchor}`,
    external: true,
  };
}

export function resolveDocImageSrc(src) {
  const trimmed = String(src ?? '').trim();
  if (!trimmed || hasUnsafeScheme(trimmed)) {
    return '';
  }

  if (/^https:\/\//i.test(trimmed)) {
    return trimmed;
  }

  const normalized = normalizePosixPath('', trimmed.replace(/^\.\.\//, ''));
  if (normalized.startsWith('docs/screenshots/')) {
    return `assets/screenshots/${normalized.slice('docs/screenshots/'.length)}`;
  }
  if (normalized.startsWith('assets/')) {
    return normalized;
  }
  if (trimmed.startsWith('http://')) {
    return '';
  }
  return '';
}

function parseImgAttributes(rawTag) {
  const attrs = {};
  const attrRe = /([a-zA-Z_:][\w:.-]*)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+))/g;
  let match;
  while ((match = attrRe.exec(rawTag)) !== null) {
    const key = match[1].toLowerCase();
    attrs[key] = match[2] ?? match[3] ?? match[4] ?? '';
  }
  return attrs;
}

function renderImgTag(rawTag) {
  const attrs = parseImgAttributes(rawTag);
  const src = resolveDocImageSrc(attrs.src || '');
  if (!src) {
    return escapeHtml(rawTag);
  }
  const alt = escapeHtml(attrs.alt || '');
  const widthNum = attrs.width && /^\d{1,4}$/.test(attrs.width) ? Number(attrs.width) : null;
  const styleAttr = widthNum ? ` style="max-width: min(100%, ${widthNum}px)"` : '';
  const className = src.includes('conversation-mobile') ? 'md-img md-img-mobile' : 'md-img';
  return `<img src="${escapeHtml(src)}" alt="${alt}" class="${className}" loading="lazy"${styleAttr}>`;
}

function renderInline(text, currentDoc) {
  const placeholders = [];
  const stash = (html) => {
    const token = `\u0000MD${placeholders.length}\u0000`;
    placeholders.push(html);
    return token;
  };

  let out = String(text ?? '');

  // Inline code spans first so inner characters are untouched.
  out = out.replace(/`([^`\n]+)`/g, (_, code) => stash(`<code>${escapeHtml(code)}</code>`));

  // Safe inline <img ...> tags (e.g., mobile screenshot in README).
  out = out.replace(/<img\b[^>]*>/gi, (tag) => stash(renderImgTag(tag)));

  // Badge links: [![alt](imgSrc)](href)
  out = out.replace(
    /\[!\[([^\]]*)\]\(([^)\s]+)\)\]\(([^)\s]+)\)/g,
    (_, alt, imgSrc, linkHref) => {
      const resolvedSrc = resolveDocImageSrc(imgSrc);
      const resolvedHref = resolveDocHref(linkHref, currentDoc);
      const rel = resolvedHref.external ? ' target="_blank" rel="noopener"' : '';
      if (!resolvedSrc) {
        return stash(`<a href="${escapeHtml(resolvedHref.href)}"${rel}>${escapeHtml(alt)}</a>`);
      }
      const isBadge = /shields\.io|actions\/workflows\/.*badge\.svg/i.test(resolvedSrc);
      const cls = isBadge ? 'md-badge' : 'md-img';
      return stash(
        `<a class="md-badge-link" href="${escapeHtml(resolvedHref.href)}"${rel}><img class="${cls}" src="${escapeHtml(resolvedSrc)}" alt="${escapeHtml(alt)}" loading="lazy"></a>`,
      );
    },
  );

  // Markdown images: ![alt](src)
  out = out.replace(/!\[([^\]]*)\]\(([^)\s]+)\)/g, (_, alt, imgSrc) => {
    const resolvedSrc = resolveDocImageSrc(imgSrc);
    if (!resolvedSrc) {
      return stash(escapeHtml(alt));
    }
    const isBadge = /shields\.io|actions\/workflows\/.*badge\.svg/i.test(resolvedSrc);
    const cls = isBadge ? 'md-badge' : 'md-img';
    return stash(`<img class="${cls}" src="${escapeHtml(resolvedSrc)}" alt="${escapeHtml(alt)}" loading="lazy">`);
  });

  // Markdown links: [label](href)
  out = out.replace(/\[([^\]]+)\]\(([^)\s]+)\)/g, (_, label, href) => {
    const resolved = resolveDocHref(href, currentDoc);
    const rel = resolved.external ? ' target="_blank" rel="noopener"' : '';
    const inner = renderInlineFormattingOnly(label);
    return stash(`<a href="${escapeHtml(resolved.href)}"${rel}>${inner}</a>`);
  });

  out = renderInlineFormattingOnly(out);

  return out.replace(/\u0000MD(\d+)\u0000/g, (_, idx) => placeholders[Number(idx)] ?? '');
}

function renderInlineFormattingOnly(text) {
  let out = escapeHtml(text);
  // Restore <br> tags only? Keep escaped for safety except placeholders already stashed.
  out = out.replace(/\*\*([^*\n]+)\*\*/g, '<strong>$1</strong>');
  out = out.replace(/__([^_\n]+)__/g, '<strong>$1</strong>');
  out = out.replace(/~~([^~\n]+)~~/g, '<del>$1</del>');
  out = out.replace(/(^|[^\*])\*([^*\n]+)\*(?!\*)/g, '$1<em>$2</em>');
  return out;
}

function splitTableRow(line) {
  const trimmed = line.trim().replace(/^\|/, '').replace(/\|$/, '');
  return trimmed.split('|').map((cell) => cell.trim());
}

function isTableSeparator(line) {
  const trimmed = line.trim();
  if (!trimmed.includes('|') && !trimmed.includes('-')) return false;
  const cells = splitTableRow(trimmed);
  return cells.length > 0 && cells.every((cell) => /^:?-{3,}:?$/.test(cell));
}

function parseTableAlignments(line) {
  return splitTableRow(line).map((cell) => {
    const left = cell.startsWith(':');
    const right = cell.endsWith(':');
    if (left && right) return 'center';
    if (right) return 'right';
    return 'left';
  });
}

function isBlockStart(line, nextLine) {
  const trimmed = line.trim();
  if (!trimmed) return true;
  if (/^```/.test(trimmed)) return true;
  if (/^#{1,6}\s+/.test(trimmed)) return true;
  if (/^>\s?/.test(trimmed)) return true;
  if (/^(\*{3,}|-{3,}|_{3,})$/.test(trimmed)) return true;
  if (/^[-*+]\s+/.test(trimmed)) return true;
  if (/^\d+\.\s+/.test(trimmed)) return true;
  if (/^<\/?(details|summary|div)\b/i.test(trimmed)) return true;
  if (trimmed.includes('|') && nextLine !== undefined && isTableSeparator(nextLine)) return true;
  return false;
}

export function renderMarkdown(markdown, { currentDoc = 'overview' } = {}) {
  const lines = String(markdown ?? '').replaceAll('\r\n', '\n').split('\n');
  const html = [];
  const toc = [];
  const slugCounts = new Map();

  let i = 0;
  while (i < lines.length) {
    const line = lines[i];
    const trimmed = line.trim();

    if (!trimmed) {
      i += 1;
      continue;
    }

    // Safe centered header wrapper in README
    if (/^<div\s+align=["']center["']\s*>$/i.test(trimmed)) {
      html.push('<div class="md-center">');
      i += 1;
      continue;
    }
    if (/^<\/div>$/i.test(trimmed)) {
      html.push('</div>');
      i += 1;
      continue;
    }

    // Safe collapsible <details> / <summary>
    if (/^<details(?:\s+open)?\s*>$/i.test(trimmed)) {
      const openAttr = /\bopen\b/i.test(trimmed) ? ' open' : '';
      html.push(`<details class="md-details"${openAttr}>`);
      i += 1;
      continue;
    }
    if (/^<\/details>$/i.test(trimmed)) {
      html.push('</details>');
      i += 1;
      continue;
    }
    const summaryMatch = trimmed.match(/^<summary>(.*)<\/summary>$/i);
    if (summaryMatch) {
      html.push(`<summary>${renderInline(summaryMatch[1], currentDoc)}</summary>`);
      i += 1;
      continue;
    }

    // Fenced code blocks
    const fenceMatch = trimmed.match(/^```([\w+-]*)\s*$/);
    if (fenceMatch) {
      const lang = fenceMatch[1] || 'text';
      const codeLines = [];
      i += 1;
      while (i < lines.length && !/^```\s*$/.test(lines[i].trim())) {
        codeLines.push(lines[i]);
        i += 1;
      }
      if (i < lines.length) i += 1;
      html.push(
        `<div class="md-code-block"><div class="md-code-head"><span class="md-code-lang">${escapeHtml(lang)}</span><button type="button" class="copy-btn" data-copy-code>Copy</button></div><pre><code class="language-${escapeHtml(lang)}">${escapeHtml(codeLines.join('\n'))}</code></pre></div>`,
      );
      continue;
    }

    // Headings
    const headingMatch = line.match(/^(#{1,6})\s+(.+?)\s*#*\s*$/);
    if (headingMatch) {
      const level = headingMatch[1].length;
      const rawText = headingMatch[2];
      const id = slugifyHeading(rawText, slugCounts);
      const plainText = stripInlineMarkdown(rawText);
      if (level === 2 || level === 3) {
        toc.push({ level, text: plainText, id });
      }
      const anchor = level >= 2 ? `<a class="md-anchor" href="#${escapeHtml(id)}" aria-label="${escapeHtml(plainText)}">#</a>` : '';
      html.push(`<h${level} id="${escapeHtml(id)}">${renderInline(rawText, currentDoc)}${anchor}</h${level}>`);
      i += 1;
      continue;
    }

    // Horizontal rule
    if (/^(\*{3,}|-{3,}|_{3,})$/.test(trimmed)) {
      html.push('<hr>');
      i += 1;
      continue;
    }

    // GFM tables
    if (trimmed.includes('|') && i + 1 < lines.length && isTableSeparator(lines[i + 1])) {
      const headers = splitTableRow(line);
      const aligns = parseTableAlignments(lines[i + 1]);
      i += 2;
      const rows = [];
      while (i < lines.length && lines[i].trim() && lines[i].includes('|')) {
        rows.push(splitTableRow(lines[i]));
        i += 1;
      }
      const thead = headers
        .map((cell, idx) => `<th style="text-align:${aligns[idx] || 'left'}">${renderInline(cell, currentDoc)}</th>`)
        .join('');
      const tbody = rows
        .map((row) => {
          const tds = headers
            .map((_, idx) => `<td style="text-align:${aligns[idx] || 'left'}">${renderInline(row[idx] ?? '', currentDoc)}</td>`)
            .join('');
          return `<tr>${tds}</tr>`;
        })
        .join('');
      html.push(`<div class="md-table-wrap"><table><thead><tr>${thead}</tr></thead><tbody>${tbody}</tbody></table></div>`);
      continue;
    }

    // Blockquotes
    if (/^>\s?/.test(trimmed)) {
      const quoteLines = [];
      while (i < lines.length && /^>\s?/.test(lines[i].trim())) {
        quoteLines.push(lines[i].trim().replace(/^>\s?/, ''));
        i += 1;
      }
      const nested = renderMarkdown(quoteLines.join('\n'), { currentDoc });
      html.push(`<blockquote>${nested.html}</blockquote>`);
      continue;
    }

    // Unordered lists
    if (/^[-*+]\s+/.test(trimmed)) {
      const items = [];
      while (i < lines.length && /^[-*+]\s+/.test(lines[i].trim())) {
        items.push(lines[i].trim().replace(/^[-*+]\s+/, ''));
        i += 1;
      }
      html.push(`<ul>${items.map((item) => `<li>${renderInline(item, currentDoc)}</li>`).join('')}</ul>`);
      continue;
    }

    // Ordered lists
    if (/^\d+\.\s+/.test(trimmed)) {
      const items = [];
      while (i < lines.length && /^\d+\.\s+/.test(lines[i].trim())) {
        items.push(lines[i].trim().replace(/^\d+\.\s+/, ''));
        i += 1;
      }
      html.push(`<ol>${items.map((item) => `<li>${renderInline(item, currentDoc)}</li>`).join('')}</ol>`);
      continue;
    }

    // Paragraphs (join consecutive non-block lines; standalone inline <img> stays clean)
    const paraLines = [];
    while (i < lines.length && !isBlockStart(lines[i], lines[i + 1])) {
      paraLines.push(lines[i].trim());
      i += 1;
    }
    const paraText = paraLines.join(' ');
    if (paraText) {
      if (/^<img\b[^>]*>$/i.test(paraText)) {
        html.push(`<p class="md-img-wrap">${renderImgTag(paraText)}</p>`);
      } else {
        html.push(`<p>${renderInline(paraText, currentDoc)}</p>`);
      }
    }
  }

  return { html: html.join('\n'), toc };
}
