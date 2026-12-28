import { applyTranslations, getCurrentLang, getCurrentTheme, setTheme, t } from './i18n.js';
import { renderMarkdown } from './lib/markdown.mjs';

const GITHUB_BASE = 'https://github.com/AcSunday/cocogem/blob/main/';

const DOCS_CONFIG = {
  overview: {
    file: (lang) => (lang === 'zh' ? 'docs/README.zh-CN.md' : 'docs/README.md'),
    repoPath: (lang) => (lang === 'zh' ? 'README.zh-CN.md' : 'README.md'),
  },
  'web-deploy': {
    file: (lang) => (lang === 'zh' ? 'docs/web-deployment.zh-CN.md' : 'docs/web-deployment.md'),
    repoPath: (lang) => (lang === 'zh' ? 'docs/web-deployment.zh-CN.md' : 'docs/web-deployment.md'),
  },
  product: {
    file: () => 'docs/product.md',
    repoPath: () => 'docs/product.md',
  },
  security: {
    file: () => 'docs/SECURITY.md',
    repoPath: () => 'SECURITY.md',
  },
  contributing: {
    file: () => 'docs/CONTRIBUTING.md',
    repoPath: () => 'CONTRIBUTING.md',
  },
};

let currentDoc = 'overview';
let currentToc = [];
let tocObserver = null;

function readInitialDoc() {
  const params = new URLSearchParams(window.location.search);
  const requested = params.get('doc') || 'overview';
  return Object.hasOwn(DOCS_CONFIG, requested) ? requested : 'overview';
}

function updateSourceLinks(docKey, lang) {
  const href = `${GITHUB_BASE}${DOCS_CONFIG[docKey].repoPath(lang)}`;
  const desktop = document.getElementById('docs-source-link');
  const mobile = document.getElementById('docs-source-mobile');
  if (desktop) desktop.setAttribute('href', href);
  if (mobile) mobile.setAttribute('href', href);
}

function updateDocNav(docKey) {
  for (const btn of document.querySelectorAll('[data-doc]')) {
    btn.classList.toggle('active', btn.getAttribute('data-doc') === docKey);
  }
}

function renderToc(filter = '') {
  const list = document.getElementById('docs-toc-list');
  const tocAside = list?.closest('.docs-toc');
  if (!list) return;
  const query = filter.trim().toLowerCase();
  const visible = query
    ? currentToc.filter((item) => item.text.toLowerCase().includes(query))
    : currentToc;

  if (tocAside) {
    tocAside.style.visibility = currentToc.length === 0 ? 'hidden' : 'visible';
  }

  list.innerHTML = '';
  for (const item of visible) {
    const a = document.createElement('a');
    a.href = `#${item.id}`;
    a.textContent = item.text;
    a.className = `level-${item.level}`;
    a.setAttribute('data-toc-id', item.id);
    list.appendChild(a);
  }
}

function attachScrollSpy() {
  if (tocObserver) {
    tocObserver.disconnect();
    tocObserver = null;
  }
  const headings = Array.from(document.querySelectorAll('#docs-content h2[id], #docs-content h3[id]'));
  if (!headings.length || typeof IntersectionObserver !== 'function') return;

  tocObserver = new IntersectionObserver(
    (entries) => {
      const visible = entries
        .filter((entry) => entry.isIntersecting)
        .sort((a, b) => a.boundingClientRect.top - b.boundingClientRect.top);
      if (!visible.length) return;
      const activeId = visible[0].target.id;
      for (const link of document.querySelectorAll('#docs-toc-list a')) {
        link.classList.toggle('active', link.getAttribute('data-toc-id') === activeId);
      }
    },
    { rootMargin: '-80px 0px -70% 0px', threshold: 0 },
  );

  for (const heading of headings) {
    tocObserver.observe(heading);
  }
}

function wireCodeCopyButtons() {
  for (const btn of document.querySelectorAll('#docs-content [data-copy-code]')) {
    btn.textContent = t('qs.copy');
    btn.addEventListener('click', async () => {
      const code = btn.closest('.md-code-block')?.querySelector('code');
      if (!code) return;
      try {
        await navigator.clipboard.writeText(code.textContent || '');
        btn.textContent = t('qs.copied');
        window.setTimeout(() => {
          btn.textContent = t('qs.copy');
        }, 1600);
      } catch {
        const range = document.createRange();
        range.selectNodeContents(code);
        const sel = window.getSelection();
        sel?.removeAllRanges();
        sel?.addRange(range);
      }
    });
  }
}

function scrollToCurrentHash() {
  const rawHash = window.location.hash;
  if (!rawHash || rawHash === '#') return;
  let id = rawHash.slice(1);
  try {
    id = decodeURIComponent(id);
  } catch {
    // Keep raw id.
  }
  const jump = () => {
    const target = document.getElementById(id);
    if (!target) return;
    target.scrollIntoView({ behavior: 'auto', block: 'start' });
  };
  jump();
  window.requestAnimationFrame(jump);
}

function wireInternalDocLinks() {
  const container = document.getElementById('docs-content');
  if (!container) return;
  container.addEventListener('click', (event) => {
    const link = event.target instanceof Element ? event.target.closest('a[href]') : null;
    if (!link) return;
    const href = link.getAttribute('href') || '';
    if (!href.startsWith('docs.html?')) return;
    event.preventDefault();
    const parsed = new URL(href, window.location.href);
    const nextDoc = parsed.searchParams.get('doc') || 'overview';
    const nextLang = parsed.searchParams.get('lang');
    const hash = parsed.hash || '';
    if (nextLang === 'zh' || nextLang === 'en') {
      applyTranslations(nextLang);
    }
    const safeDoc = Object.hasOwn(DOCS_CONFIG, nextDoc) ? nextDoc : 'overview';
    const targetUrl = `docs.html?doc=${safeDoc}${nextLang === 'zh' || nextLang === 'en' ? `&lang=${nextLang}` : ''}${hash}`;
    window.history.pushState({}, '', targetUrl);
    loadDoc(safeDoc, { preserveHash: Boolean(hash) });
  });
}

async function loadDoc(docKey, { preserveHash = false } = {}) {
  currentDoc = Object.hasOwn(DOCS_CONFIG, docKey) ? docKey : 'overview';
  const lang = getCurrentLang();
  const article = document.getElementById('docs-content');
  const notice = document.getElementById('docs-notice');
  const filterInput = document.getElementById('docs-filter');

  updateDocNav(currentDoc);
  updateSourceLinks(currentDoc, lang);
  if (notice) {
    notice.classList.toggle('visible', currentDoc === 'product' && lang === 'en');
  }
  if (article) {
    article.innerHTML = `<p>${t('docs.loading')}</p>`;
  }

  try {
    const res = await fetch(DOCS_CONFIG[currentDoc].file(lang));
    if (!res.ok) {
      throw new Error(`HTTP ${res.status}`);
    }
    const md = await res.text();
    const { html, toc } = renderMarkdown(md, { currentDoc });
    currentToc = toc;
    if (article) {
      article.innerHTML = html;
      wireCodeCopyButtons();
    }
    renderToc(filterInput?.value || '');
    attachScrollSpy();
    if (preserveHash) {
      scrollToCurrentHash();
    } else {
      window.scrollTo({ top: 0, behavior: 'auto' });
    }
  } catch {
    currentToc = [];
    renderToc('');
    if (article) {
      article.innerHTML = `<div class="docs-error">${t('docs.error')}</div>`;
    }
  }
}

function initMenus() {
  const menuBtn = document.getElementById('mobile-menu-btn');
  const drawer = document.getElementById('mobile-drawer');
  if (menuBtn && drawer) {
    menuBtn.addEventListener('click', () => {
      const open = drawer.classList.toggle('open');
      menuBtn.setAttribute('aria-expanded', String(open));
    });
    for (const link of drawer.querySelectorAll('a')) {
      link.addEventListener('click', () => {
        drawer.classList.remove('open');
        menuBtn.setAttribute('aria-expanded', 'false');
      });
    }
  }

  const sideBtn = document.getElementById('docs-sidebar-toggle');
  const sidebar = document.getElementById('docs-sidebar');
  if (sideBtn && sidebar) {
    sideBtn.addEventListener('click', () => {
      const open = sidebar.classList.toggle('open');
      sideBtn.setAttribute('aria-expanded', String(open));
    });
  }
}

function bootstrap() {
  currentDoc = readInitialDoc();
  setTheme(getCurrentTheme(), { persist: false });
  applyTranslations(getCurrentLang());

  document.getElementById('theme-toggle')?.addEventListener('click', () => {
    setTheme(getCurrentTheme() === 'dark' ? 'light' : 'dark');
  });

  document.getElementById('lang-toggle')?.addEventListener('click', () => {
    const next = getCurrentLang() === 'zh' ? 'en' : 'zh';
    applyTranslations(next);
    const params = new URLSearchParams(window.location.search);
    params.set('doc', currentDoc);
    params.set('lang', next);
    window.history.replaceState({}, '', `docs.html?${params.toString()}${window.location.hash}`);
    loadDoc(currentDoc, { preserveHash: Boolean(window.location.hash) });
  });

  for (const btn of document.querySelectorAll('[data-doc]')) {
    btn.addEventListener('click', () => {
      const docKey = btn.getAttribute('data-doc') || 'overview';
      window.history.pushState({}, '', `docs.html?doc=${docKey}`);
      document.getElementById('docs-sidebar')?.classList.remove('open');
      document.getElementById('docs-sidebar-toggle')?.setAttribute('aria-expanded', 'false');
      loadDoc(docKey, { preserveHash: false });
    });
  }

  document.getElementById('docs-filter')?.addEventListener('input', (event) => {
    const value = event.target instanceof HTMLInputElement ? event.target.value : '';
    renderToc(value);
  });

  window.addEventListener('popstate', () => {
    const nextDoc = readInitialDoc();
    loadDoc(nextDoc, { preserveHash: Boolean(window.location.hash) });
  });

  wireInternalDocLinks();
  initMenus();
  loadDoc(currentDoc, { preserveHash: Boolean(window.location.hash) });
}

bootstrap();
