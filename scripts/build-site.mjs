import { cpSync, existsSync, mkdirSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { pathToFileURL } from 'node:url';

const SINGLE_SOURCE_DOCS = [
  ['README.md', 'README.md'],
  ['README.zh-CN.md', 'README.zh-CN.md'],
  [join('docs', 'web-deployment.md'), 'web-deployment.md'],
  [join('docs', 'web-deployment.zh-CN.md'), 'web-deployment.zh-CN.md'],
  [join('docs', 'product.md'), 'product.md'],
  ['SECURITY.md', 'SECURITY.md'],
  ['CONTRIBUTING.md', 'CONTRIBUTING.md'],
];

function copyTree(src, dest) {
  cpSync(src, dest, {
    recursive: true,
    filter: (entry) => !entry.endsWith('.DS_Store'),
  });
}

function copyPngFiles(srcDir, destDir, prefix = '') {
  mkdirSync(destDir, { recursive: true });
  let count = 0;
  for (const name of readdirSync(srcDir).sort()) {
    if (!name.endsWith('.png')) continue;
    if (prefix && !name.startsWith(prefix)) continue;
    cpSync(join(srcDir, name), join(destDir, name));
    count += 1;
  }
  return count;
}

export function buildSite({ rootDir = process.cwd(), outDir = join(rootDir, 'dist', 'site') } = {}) {
  const absRoot = resolve(rootDir);
  const absOut = resolve(outDir);
  const siteSrc = join(absRoot, 'site');

  if (!existsSync(siteSrc)) {
    throw new Error(`Missing site source directory: ${siteSrc}`);
  }

  rmSync(absOut, { recursive: true, force: true });
  mkdirSync(absOut, { recursive: true });

  copyTree(siteSrc, absOut);

  const assetsOut = join(absOut, 'assets');
  mkdirSync(assetsOut, { recursive: true });

  const faviconSrc = join(absRoot, 'web', 'public', 'favicon.svg');
  if (!existsSync(faviconSrc)) {
    throw new Error(`Missing favicon: ${faviconSrc}`);
  }
  cpSync(faviconSrc, join(assetsOut, 'favicon.svg'));

  const screenshotsZh = copyPngFiles(
    join(absRoot, 'docs', 'screenshots', 'zh'),
    join(assetsOut, 'screenshots', 'zh'),
  );
  const screenshotsEn = copyPngFiles(
    join(absRoot, 'docs', 'screenshots', 'en'),
    join(assetsOut, 'screenshots', 'en'),
  );
  const catsCount = copyPngFiles(
    join(absRoot, 'web', 'src', 'assets', 'cats'),
    join(assetsOut, 'cats'),
    'portrait-',
  );

  const docsOut = join(absOut, 'docs');
  mkdirSync(docsOut, { recursive: true });
  let docsCount = 0;
  for (const [srcRel, destName] of SINGLE_SOURCE_DOCS) {
    const srcAbs = join(absRoot, srcRel);
    if (!existsSync(srcAbs)) {
      throw new Error(`Missing doc source: ${srcAbs}`);
    }
    cpSync(srcAbs, join(docsOut, destName));
    docsCount += 1;
  }

  writeFileSync(join(absOut, '.nojekyll'), '');

  return {
    outDir: absOut,
    screenshots: screenshotsZh + screenshotsEn,
    cats: catsCount,
    docs: docsCount,
  };
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const result = buildSite();
  console.log(
    `Built site -> ${result.outDir} (${result.screenshots} screenshots, ${result.cats} cat portraits, ${result.docs} docs)`,
  );
}
