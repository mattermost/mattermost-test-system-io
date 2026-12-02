import { readFileSync } from 'node:fs';
import { createServer, type IncomingMessage, type ServerResponse } from 'node:http';
import { dirname, join } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import type { FixtureProfile } from './constants.ts';
import { dispatchMockRequest } from './router.ts';

const HERE = dirname(fileURLToPath(import.meta.url));
const HARNESS_HTML = readFileSync(join(HERE, 'mock_spa_harness.html'), 'utf8');

function normalizeHeaders(
  rawHeaders: IncomingMessage['headers'],
): Record<string, string | undefined> {
  const out: Record<string, string | undefined> = {};
  for (const [k, v] of Object.entries(rawHeaders)) {
    out[k.toLowerCase()] = Array.isArray(v) ? v[0] : v;
  }
  return out;
}

export function handleNodeRequest(
  req: IncomingMessage,
  res: ServerResponse,
  defaultProfile: FixtureProfile = 'seeded-90d',
): void {
  const rawUrl = req.url ?? '/';
  const parsed = new URL(rawUrl, 'http://127.0.0.1');
  const headers = normalizeHeaders(req.headers);

  const dispatched = dispatchMockRequest({
    method: req.method ?? 'GET',
    urlPath: parsed.pathname,
    searchParams: parsed.searchParams,
    headers,
    defaultProfile,
  });

  if (dispatched) {
    res.writeHead(dispatched.status, dispatched.headers);
    res.end(dispatched.body);
    return;
  }

  // SPA / reports fallback for browser navigation in standalone mock mode
  if (
    parsed.pathname === '/' ||
    parsed.pathname === '/reports' ||
    parsed.pathname.startsWith('/reports/') ||
    parsed.pathname === '/kpi' ||
    parsed.pathname.startsWith('/kpi/')
  ) {
    res.writeHead(200, {
      'content-type': 'text/html; charset=utf-8',
      'cache-control': 'no-store',
    });
    res.end(HARNESS_HTML);
    return;
  }

  res.writeHead(404, { 'content-type': 'application/json; charset=utf-8' });
  res.end(JSON.stringify({ error: 'NOT_FOUND', message: 'Route not found' }));
}

export async function startMockServer(port = 4173, defaultProfile: FixtureProfile = 'seeded-90d') {
  const server = createServer((req, res) => handleNodeRequest(req, res, defaultProfile));
  await new Promise<void>((resolve) => {
    server.listen(port, '127.0.0.1', () => resolve());
  });
  return server;
}

const isEntrypoint =
  process.argv[1] !== undefined && import.meta.url === pathToFileURL(process.argv[1]).href;

if (isEntrypoint) {
  const port = Number.parseInt(process.env.TSIO_MOCK_PORT || '4173', 10);
  const profile = (process.env.TSIO_MOCK_PROFILE as FixtureProfile | undefined) || 'seeded-90d';
  const server = await startMockServer(port, profile);
  console.log(`tsio mock server listening on http://127.0.0.1:${port} (profile=${profile})`);
  const shutdown = () => {
    server.close(() => process.exit(0));
  };
  process.on('SIGINT', shutdown);
  process.on('SIGTERM', shutdown);
}
