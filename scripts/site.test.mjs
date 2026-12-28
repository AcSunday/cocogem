import { test } from 'node:test';
import assert from 'node:assert/strict';
import { existsSync, mkdtempSync, readFileSync, rmSync, statSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import vm from 'node:vm';
import { buildSite } from './build-site.mjs';
import { createSiteServer } from './serve-site.mjs';
import { TRANSLATIONS } from '../site/i18n.js';
import { renderMarkdown, resolveDocHref, resolveDocImageSrc, slugifyHeading } from '../site/lib/markdown.mjs';

const ROOT_DIR = resolve(process.cwd());

const EXPECTED_CATS = [
  'portrait-black.png',
  'portrait-british.png',
  'portrait-calico.png',
  'portrait-maine.png',
  'portrait-orange.png',
  'portrait-ragdoll.png',
  'portrait-siamese.png',
  'portrait-silver.png',
  'portrait-tabby.png',
  'portrait-tuxedo.png',
];

const EXPECTED_SCREENSHOTS = [
  'conversation-dark.png',
  'conversation-light.png',
  'conversation-mobile.png',
  'studio-dark.png',
  'tasks.png',
];

function extractAttrValues(html, attr) {
  const values = [];
  const re = new RegExp(`\\b${attr}="([^"]+)"`, 'g');
  let match;
  while ((match = re.exec(html)) !== null) {
    values.push(match[1]);
  }
  return values;
}

test('buildSite stages all pages, scripts, assets, and single-source docs', () => {
  const outDir = mkdtempSync(join(tmpdir(), 'cocogem-site-build-'));
  try {
    const result = buildSite({ rootDir: ROOT_DIR, outDir });
    assert.equal(result.screenshots, EXPECTED_SCREENSHOTS.length * 2);
    assert.equal(result.cats, 10);
    assert.equal(result.docs, 7);

    const required = [
      '.nojekyll',
      'index.html',
      'docs.html',
      'styles.css',
      'i18n.js',
      'main.js',
      'docs.js',
      'theme-init.js',
      'lib/markdown.mjs',
      'assets/favicon.svg',
      'docs/README.md',
      'docs/README.zh-CN.md',
      'docs/web-deployment.md',
      'docs/web-deployment.zh-CN.md',
      'docs/product.md',
      'docs/SECURITY.md',
      'docs/CONTRIBUTING.md',
      ...EXPECTED_CATS.map((name) => `assets/cats/${name}`),
      ...EXPECTED_SCREENSHOTS.map((name) => `assets/screenshots/zh/${name}`),
      ...EXPECTED_SCREENSHOTS.map((name) => `assets/screenshots/en/${name}`),
    ];

    for (const rel of required) {
      const full = join(outDir, rel);
      assert.equal(existsSync(full), true, `Missing staged file: ${rel}`);
      if (rel !== '.nojekyll') {
        assert.ok(statSync(full).size > 0, `Empty staged file: ${rel}`);
      }
    }
  } finally {
    rmSync(outDir, { recursive: true, force: true });
  }
});

test('HTML pages use only relative paths, resolve locally, and cover all i18n keys', () => {
  const outDir = mkdtempSync(join(tmpdir(), 'cocogem-site-html-'));
  try {
    buildSite({ rootDir: ROOT_DIR, outDir });

    for (const page of ['index.html', 'docs.html']) {
      const html = readFileSync(join(ROOT_DIR, 'site', page), 'utf8');

      assert.doesNotMatch(html, /cdn\.jsdelivr\.net|unpkg\.com|fonts\.googleapis\.com/i, `${page} must not depend on external CDNs`);

      for (const attr of ['src', 'href']) {
        for (const value of extractAttrValues(html, attr)) {
          assert.equal(value.startsWith('/'), false, `${page} has absolute root path ${attr}="${value}"`);
          if (/^(https?:|mailto:|#)/.test(value)) continue;
          const clean = value.split('#')[0].split('?')[0];
          if (!clean) continue;
          assert.equal(existsSync(join(outDir, clean)), true, `${page} references missing file ${attr}="${value}"`);
        }
      }

      for (const attr of ['data-i18n', 'data-i18n-html', 'data-i18n-aria-label', 'data-i18n-placeholder']) {
        for (const key of extractAttrValues(html, attr)) {
          assert.ok(Object.hasOwn(TRANSLATIONS.zh, key), `${page} missing zh i18n key: ${key}`);
          assert.ok(Object.hasOwn(TRANSLATIONS.en, key), `${page} missing en i18n key: ${key}`);
        }
      }
    }

    const zhKeys = Object.keys(TRANSLATIONS.zh).sort();
    const enKeys = Object.keys(TRANSLATIONS.en).sort();
    assert.deepEqual(enKeys, zhKeys, 'zh and en translation dictionaries must have identical keys');

    const indexHtml = readFileSync(join(ROOT_DIR, 'site', 'index.html'), 'utf8');
    assert.match(indexHtml, /https:\/\/github\.com\/AcSunday\/cocogem\/releases\/latest\/download\/Cocogem-macOS-arm64\.dmg/);
    assert.match(indexHtml, /href="docs\.html\?doc=web-deploy"/);
    assert.doesNotMatch(indexHtml, /id="qs-dev"|id="qs-build"|id="qs-check"|make dev|\.\/dist\/cocogem-server/);
  } finally {
    rmSync(outDir, { recursive: true, force: true });
  }
});

test('markdown renderer handles CJK anchors, tables, details, XSS escaping, and link rewriting', () => {
  assert.equal(slugifyHeading('配置与启动'), '配置与启动');
  assert.equal(slugifyHeading('Quick Start!'), 'quick-start');

  const counts = new Map();
  assert.equal(slugifyHeading('Setup', counts), 'setup');
  assert.equal(slugifyHeading('Setup', counts), 'setup-1');

  assert.deepEqual(resolveDocHref('docs/web-deployment.md', 'overview'), {
    href: 'docs.html?doc=web-deploy&lang=en',
    external: false,
  });
  assert.deepEqual(resolveDocHref('product.md#配置与启动', 'web-deploy'), {
    href: 'docs.html?doc=product#配置与启动',
    external: false,
  });
  assert.deepEqual(resolveDocHref('docs/product.md#配置与启动', 'overview'), {
    href: 'docs.html?doc=product#配置与启动',
    external: false,
  });
  assert.deepEqual(resolveDocHref('../README.zh-CN.md', 'product'), {
    href: 'docs.html?doc=overview&lang=zh',
    external: false,
  });
  assert.deepEqual(resolveDocHref('SECURITY.md', 'overview'), {
    href: 'docs.html?doc=security',
    external: false,
  });
  assert.deepEqual(resolveDocHref('archive/redesign.md', 'product'), {
    href: 'https://github.com/AcSunday/cocogem/blob/main/docs/archive/redesign.md',
    external: true,
  });
  assert.deepEqual(resolveDocHref('LICENSE', 'overview'), {
    href: 'https://github.com/AcSunday/cocogem/blob/main/LICENSE',
    external: true,
  });
  assert.deepEqual(resolveDocHref('javascript:alert(1)', 'overview'), {
    href: '#',
    external: false,
  });

  assert.equal(resolveDocImageSrc('docs/screenshots/zh/studio-dark.png'), 'assets/screenshots/zh/studio-dark.png');
  assert.equal(resolveDocImageSrc('javascript:alert(1)'), '');

  const sample = [
    '## 配置与启动',
    '',
    '| Col A | Col B |',
    '| --- | ---: |',
    '| `val` | 123 |',
    '',
    '<details>',
    '<summary>More</summary>',
    '<img src="docs/screenshots/en/conversation-mobile.png" alt="Mobile" width="320" />',
    '</details>',
    '',
    '```sh',
    'make test',
    '```',
    '',
    '<script>alert(1)</script> [bad](javascript:alert(1))',
  ].join('\n');

  const { html, toc } = renderMarkdown(sample, { currentDoc: 'overview' });
  assert.deepEqual(toc, [{ level: 2, text: '配置与启动', id: '配置与启动' }]);
  assert.match(html, /id="配置与启动"/);
  assert.match(html, /<table[^>]*>/);
  assert.match(html, /<details class="md-details">/);
  assert.match(html, /src="assets\/screenshots\/en\/conversation-mobile\.png"/);
  assert.match(html, /data-copy-code/);
  assert.doesNotMatch(html, /<script>/);
  assert.match(html, /&lt;script&gt;alert\(1\)&lt;\/script&gt;/);
  assert.doesNotMatch(html, /href="javascript:/i);
});

test('all five real repo Markdown docs render cleanly with valid local asset links', () => {
  const outDir = mkdtempSync(join(tmpdir(), 'cocogem-site-docs-'));
  try {
    buildSite({ rootDir: ROOT_DIR, outDir });
    const docs = [
      ['docs/README.md', 'overview', 2],
      ['docs/README.zh-CN.md', 'overview', 2],
      ['docs/web-deployment.md', 'web-deploy', 3],
      ['docs/web-deployment.zh-CN.md', 'web-deploy', 3],
      ['docs/product.md', 'product', 5],
      ['docs/SECURITY.md', 'security', 0],
      ['docs/CONTRIBUTING.md', 'contributing', 0],
    ];

    for (const [rel, docKey, minToc] of docs) {
      const md = readFileSync(join(outDir, rel), 'utf8');
      const { html, toc } = renderMarkdown(md, { currentDoc: docKey });
      assert.ok(html.length > 200, `${rel} rendered unexpectedly short HTML`);
      assert.ok(toc.length >= minToc, `${rel} produced too few TOC entries (${toc.length} < ${minToc})`);
      assert.doesNotMatch(html, /href="docs\/product\.md/, `${rel} kept unrewritten docs/product.md href`);
      assert.doesNotMatch(html, /href="\.\.\/README\.md/, `${rel} kept unrewritten ../README.md href`);

      for (const src of extractAttrValues(html, 'src')) {
        if (src.startsWith('https://')) continue;
        assert.equal(existsSync(join(outDir, src)), true, `${rel} rendered missing local image src="${src}"`);
      }
    }
  } finally {
    rmSync(outDir, { recursive: true, force: true });
  }
});

test('serve-site serves root and /cocogem/ subpath safely and blocks traversal', { timeout: 10000 }, async () => {
  const outDir = mkdtempSync(join(tmpdir(), 'cocogem-site-serve-'));
  buildSite({ rootDir: ROOT_DIR, outDir });
  const server = createSiteServer({ outDir });

  await new Promise((resolveListen) => server.listen(0, '127.0.0.1', resolveListen));
  const addr = server.address();
  const baseUrl = `http://127.0.0.1:${addr.port}`;

  try {
    for (const route of [
      '/',
      '/index.html',
      '/docs.html',
      '/cocogem/',
      '/cocogem/index.html',
      '/cocogem/docs.html',
      '/cocogem/assets/favicon.svg',
      '/cocogem/docs/web-deployment.md',
      '/cocogem/docs/web-deployment.zh-CN.md',
      '/cocogem/docs/product.md',
    ]) {
      const res = await fetch(`${baseUrl}${route}`);
      assert.equal(res.status, 200, `Expected 200 for ${route}, got ${res.status}`);
    }

    const traversal = await fetch(`${baseUrl}/../Makefile`, { redirect: 'manual' });
    assert.ok(traversal.status === 403 || traversal.status === 404, `Expected 403/404 for traversal, got ${traversal.status}`);
  } finally {
    await new Promise((resolveClose) => server.close(resolveClose));
    rmSync(outDir, { recursive: true, force: true });
  }
});

test('theme-init defaults to dark mode, clears legacy auto-saved key, and honors explicit v2 choice', () => {
  const scriptSource = readFileSync(join(ROOT_DIR, 'site', 'theme-init.js'), 'utf8');

  function runThemeInit(initialStorage = {}, osPrefersLight = true) {
    const store = new Map(Object.entries(initialStorage));
    const attrs = new Map();
    const context = {
      document: {
        documentElement: {
          setAttribute: (k, v) => attrs.set(k, v),
        },
      },
      localStorage: {
        getItem: (k) => (store.has(k) ? store.get(k) : null),
        setItem: (k, v) => store.set(k, String(v)),
        removeItem: (k) => store.delete(k),
      },
      window: {
        location: { search: '' },
        matchMedia: () => ({ matches: osPrefersLight }),
      },
      navigator: { language: 'zh-CN' },
      URLSearchParams,
    };
    vm.runInNewContext(scriptSource, context);
    return { theme: attrs.get('data-theme'), store };
  }

  const firstVisit = runThemeInit({}, true);
  assert.equal(firstVisit.theme, 'dark');

  const legacyVisit = runThemeInit({ 'cocogem-site-theme': 'light' }, true);
  assert.equal(legacyVisit.theme, 'dark');
  assert.equal(legacyVisit.store.has('cocogem-site-theme'), false);

  const explicitLight = runThemeInit({ 'cocogem-site-theme-v2': 'light' }, false);
  assert.equal(explicitLight.theme, 'light');
});
