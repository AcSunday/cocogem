import { createServer } from 'node:http';
import { existsSync, readFileSync, statSync } from 'node:fs';
import { extname, join, resolve, sep } from 'node:path';
import { pathToFileURL } from 'node:url';

const MIME_TYPES = {
  '.css': 'text/css; charset=utf-8',
  '.html': 'text/html; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
  '.json': 'application/json; charset=utf-8',
  '.md': 'text/markdown; charset=utf-8',
  '.mjs': 'text/javascript; charset=utf-8',
  '.png': 'image/png',
  '.svg': 'image/svg+xml',
  '.txt': 'text/plain; charset=utf-8',
  '.webp': 'image/webp',
};

const SUBPATH_PREFIX = '/cocogem';

function parsePort(argv) {
  const envPort = process.env.SITE_PORT;
  let port = envPort ? Number(envPort) : 4173;
  for (let i = 0; i < argv.length; i += 1) {
    if (argv[i] === '--port' && argv[i + 1]) {
      port = Number(argv[i + 1]);
      i += 1;
    } else if (argv[i].startsWith('--port=')) {
      port = Number(argv[i].slice('--port='.length));
    }
  }
  if (!Number.isInteger(port) || port < 0 || port > 65535) {
    throw new Error(`Invalid port: ${port}`);
  }
  return port;
}

export function resolveSafeFilePath(outDir, rawPathname) {
  const root = resolve(outDir);
  let pathname;
  try {
    pathname = decodeURIComponent(rawPathname);
  } catch {
    return { status: 400 };
  }

  if (pathname.includes('\0')) {
    return { status: 400 };
  }

  if (pathname === SUBPATH_PREFIX || pathname.startsWith(`${SUBPATH_PREFIX}/`)) {
    pathname = pathname.slice(SUBPATH_PREFIX.length) || '/';
  }

  const trimmed = pathname.replace(/^\/+/, '');
  if (trimmed.split('/').includes('..')) {
    return { status: 403 };
  }

  const candidate = resolve(root, trimmed || 'index.html');
  if (candidate !== root && !candidate.startsWith(`${root}${sep}`)) {
    return { status: 403 };
  }

  if (!existsSync(candidate)) {
    return { status: 404 };
  }

  const stats = statSync(candidate);
  if (stats.isDirectory()) {
    const indexPath = join(candidate, 'index.html');
    if (existsSync(indexPath) && statSync(indexPath).isFile()) {
      return { status: 200, filePath: indexPath };
    }
    return { status: 404 };
  }

  if (!stats.isFile()) {
    return { status: 404 };
  }

  return { status: 200, filePath: candidate };
}

export function createSiteServer({ outDir = join(process.cwd(), 'dist', 'site') } = {}) {
  const root = resolve(outDir);
  return createServer((req, res) => {
    const method = req.method || 'GET';
    if (method !== 'GET' && method !== 'HEAD') {
      res.writeHead(405, { 'Content-Type': 'text/plain; charset=utf-8' });
      res.end('Method Not Allowed');
      return;
    }

    const rawUrl = req.url || '/';
    const queryIdx = rawUrl.indexOf('?');
    const rawPathname = queryIdx >= 0 ? rawUrl.slice(0, queryIdx) : rawUrl;

    if (rawPathname === SUBPATH_PREFIX) {
      res.writeHead(302, { Location: `${SUBPATH_PREFIX}/` });
      res.end();
      return;
    }

    const resolved = resolveSafeFilePath(root, rawPathname);
    if (resolved.status !== 200 || !resolved.filePath) {
      res.writeHead(resolved.status, { 'Content-Type': 'text/plain; charset=utf-8' });
      res.end(resolved.status === 403 ? 'Forbidden' : resolved.status === 400 ? 'Bad Request' : 'Not Found');
      return;
    }

    const ext = extname(resolved.filePath).toLowerCase();
    const contentType = MIME_TYPES[ext] || 'application/octet-stream';
    const body = readFileSync(resolved.filePath);
    res.writeHead(200, {
      'Content-Type': contentType,
      'Content-Length': body.byteLength,
      'Cache-Control': 'no-cache',
    });
    if (method === 'HEAD') {
      res.end();
      return;
    }
    res.end(body);
  });
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const port = parsePort(process.argv.slice(2));
  const outDir = join(process.cwd(), 'dist', 'site');
  if (!existsSync(outDir)) {
    throw new Error(`Site output not found at ${outDir}. Run "node scripts/build-site.mjs" first.`);
  }
  const server = createSiteServer({ outDir });
  server.listen(port, '127.0.0.1', () => {
    const addr = server.address();
    const actualPort = typeof addr === 'object' && addr ? addr.port : port;
    console.log(`Serving ${outDir}`);
    console.log(`  Root:    http://127.0.0.1:${actualPort}/`);
    console.log(`  Subpath: http://127.0.0.1:${actualPort}/cocogem/`);
  });

  const shutdown = () => {
    server.close(() => process.exit(0));
  };
  process.on('SIGINT', shutdown);
  process.on('SIGTERM', shutdown);
}
