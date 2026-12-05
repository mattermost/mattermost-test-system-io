import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import zlib from 'node:zlib';
import { ROUTES, expect, test, HAS_REAL_SPA } from '../fixtures/kpi_harness.ts';

const CURRENT_DIR = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(CURRENT_DIR, '../../../..');
const WEB_PACKAGE_JSON_PATH = path.join(REPO_ROOT, 'apps/web/package.json');
const PRIMARY_DIST_DIR = path.join(REPO_ROOT, 'apps/server/internal/webui/dist');
const FALLBACK_DIST_DIR = path.join(REPO_ROOT, 'apps/web/dist');

const INITIAL_JS_GZIP_BUDGET_BYTES = 250 * 1024;

interface PackageManifest {
  dependencies?: Record<string, string>;
  devDependencies?: Record<string, string>;
}

interface DependencyAuditResult {
  valid: boolean;
  missing: string[];
  forbidden: string[];
  unapproved: string[];
}

const REQUIRED_SECTION_50_DEPS: readonly string[] = [
  'react',
  'react-dom',
  '@tanstack/react-router',
  '@tanstack/react-query',
  '@tanstack/react-table',
  '@base-ui/react',
  'recharts',
  'zod',
  'sonner',
  'cmdk',
  'lucide-react',
  'clsx',
  'tailwind-merge',
];

const APPROVED_OPTIONAL_RUNTIME_DEPS = new Set<string>([
  ...REQUIRED_SECTION_50_DEPS,
  '@number-flow/react',
  'number-flow',
  '@tailwindcss/postcss',
  'class-variance-authority',
  'tw-animate-css',
  '@tanstack/react-router-devtools',
]);

const FORBIDDEN_PACKAGE_PATTERNS: readonly RegExp[] = [
  /^@radix-ui\//,
  /^vaul$/,
  /^react-router-dom$/,
  /^react-router$/,
  /^@mui\//,
  /^@chakra-ui\//,
  /^@headlessui\//,
  /^antd$/,
  /^chart\.js$/,
  /^echarts$/,
  /^apexcharts$/,
  /^victory$/,
  /^axios$/,
  /^lodash$/,
];

function validateSection50Dependencies(manifest: PackageManifest): DependencyAuditResult {
  const deps = manifest.dependencies ?? {};
  const devDeps = manifest.devDependencies ?? {};
  const allPackages = [...Object.keys(deps), ...Object.keys(devDeps)];

  const missing: string[] = [];
  for (const reqPkg of REQUIRED_SECTION_50_DEPS) {
    if (!(reqPkg in deps)) {
      missing.push(reqPkg);
    }
  }
  if (!('@number-flow/react' in deps) && !('number-flow' in deps)) {
    missing.push('@number-flow/react (or number-flow)');
  }

  const forbidden: string[] = [];
  for (const pkgName of allPackages) {
    if (FORBIDDEN_PACKAGE_PATTERNS.some((pattern) => pattern.test(pkgName))) {
      forbidden.push(pkgName);
    }
  }

  const unapproved: string[] = [];
  for (const pkgName of Object.keys(deps)) {
    if (!APPROVED_OPTIONAL_RUNTIME_DEPS.has(pkgName) && !forbidden.includes(pkgName)) {
      unapproved.push(pkgName);
    }
  }

  return {
    valid: missing.length === 0 && forbidden.length === 0 && unapproved.length === 0,
    missing,
    forbidden,
    unapproved,
  };
}

function getHtmlAttr(attrs: string, attrName: string): string | null {
  const re = new RegExp(
    `(?:^|\\s)${attrName}\\s*=\\s*(?:"([^"]*)"|'([^']*)'|([^\\s"'=<>\`][^\\s"'<>\`]*))`,
    'i',
  );
  const m = re.exec(attrs);
  return m ? (m[1] ?? m[2] ?? m[3] ?? null) : null;
}

function isJsAssetUrl(assetUrl: string): boolean {
  return /\.(?:m?js)(?:\?[^#\s]*)?(?:#.*)?$/i.test(assetUrl);
}

function parseInitialJsAssetPaths(indexHtml: string): string[] {
  const withoutComments = indexHtml.replace(/<!--[\s\S]*?-->/g, '');
  const assetPaths = new Set<string>();

  for (const match of withoutComments.matchAll(/<script\b([^>]*)>/gi)) {
    const attrs = match[1] ?? '';
    const src = getHtmlAttr(attrs, 'src');
    if (src && isJsAssetUrl(src)) {
      assetPaths.add(src);
    }
  }

  for (const match of withoutComments.matchAll(/<link\b([^>]*)>/gi)) {
    const attrs = match[1] ?? '';
    const rel = getHtmlAttr(attrs, 'rel');
    const href = getHtmlAttr(attrs, 'href');
    if (
      rel &&
      rel.toLowerCase().split(/\s+/).includes('modulepreload') &&
      href &&
      isJsAssetUrl(href)
    ) {
      assetPaths.add(href);
    }
  }

  return [...assetPaths];
}

function resolveDistDir(): string | null {
  if (fs.existsSync(path.join(PRIMARY_DIST_DIR, 'index.html'))) {
    return PRIMARY_DIST_DIR;
  }
  if (fs.existsSync(path.join(FALLBACK_DIST_DIR, 'index.html'))) {
    return FALLBACK_DIST_DIR;
  }
  return null;
}

test.describe('Tier 4 — Performance, Bundle & Dependency Guardrails (Mock + Shared)', () => {
  test('Overview API warm-cache p95 latency is < 300ms for 90d dataset', async ({
    request,
    e2eMode,
  }) => {
    const endpoint = '/api/v1/kpi/overview?window=90d';

    // Warm up cache (3 requests)
    for (let i = 0; i < 3; i += 1) {
      const warmRes = await request.get(endpoint);
      expect(warmRes.status()).toBe(200);
      expect(warmRes.headers().etag).toBeTruthy();
    }

    // Measure 20 sequential warm-cache requests
    const durationsMs: number[] = [];
    for (let i = 0; i < 20; i += 1) {
      const start = performance.now();
      const res = await request.get(endpoint);
      const elapsed = performance.now() - start;
      expect(res.status()).toBe(200);
      durationsMs.push(elapsed);
    }

    const sorted = [...durationsMs].sort((a, b) => a - b);
    const p95Idx = Math.ceil(0.95 * sorted.length) - 1;
    const p95Ms = sorted[p95Idx] ?? Number.POSITIVE_INFINITY;

    expect(
      p95Ms,
      `[${e2eMode}] Overview warm-cache p95=${p95Ms.toFixed(2)}ms exceeded 300ms budget (samples=${sorted.map((n) => n.toFixed(1)).join(',')})`,
    ).toBeLessThan(300);
  });

  test('Section 5.0 dependency allowlist validator passes compliant manifest and rejects banned packages', () => {
    const compliant: PackageManifest = {
      dependencies: {
        react: '19.2.8',
        'react-dom': '19.2.8',
        '@tanstack/react-router': '1.0.0',
        '@tanstack/react-query': '5.101.4',
        '@tanstack/react-table': '8.0.0',
        '@base-ui/react': '1.0.0',
        recharts: '2.15.0',
        zod: '3.24.0',
        sonner: '2.0.0',
        cmdk: '1.1.0',
        '@number-flow/react': '0.5.0',
        'lucide-react': '1.27.0',
        clsx: '2.1.1',
        'tailwind-merge': '3.6.0',
      },
      devDependencies: {
        vite: '8.1.5',
        typescript: '5.8.3',
      },
    };
    expect(validateSection50Dependencies(compliant)).toEqual({
      valid: true,
      missing: [],
      forbidden: [],
      unapproved: [],
    });

    const banned: PackageManifest = {
      dependencies: {
        ...compliant.dependencies,
        '@radix-ui/react-dialog': '1.1.23',
        vaul: '1.0.0',
        'react-router-dom': '7.18.2',
      },
    };
    const bannedAudit = validateSection50Dependencies(banned);
    expect(bannedAudit.valid).toBe(false);
    expect(bannedAudit.forbidden).toEqual(['@radix-ui/react-dialog', 'vaul', 'react-router-dom']);
  });

  test('bundle parser and gzip budget helper accurately measure entry script sizes', () => {
    const sampleHtml = `
      <!doctype html>
      <html>
        <head>
          <!-- <script type="module" src="/assets/commented-out.js"></script> -->
          <!-- <link rel="modulepreload" href="/assets/commented-preload.js"> -->
          <script type="module" crossorigin src="/assets/index-abc.js"></script>
          <script type=module src=/assets/unquoted.mjs?v=2></script>
          <link rel="modulepreload" crossorigin href="/assets/vendor-xyz.js">
          <link href='/assets/vendor-reordered.js?h=1' rel='modulepreload' crossorigin>
          <link rel="stylesheet" crossorigin href="/assets/index.css">
        </head>
      </html>
    `;
    const parsed = parseInitialJsAssetPaths(sampleHtml);
    expect(parsed).toEqual([
      '/assets/index-abc.js',
      '/assets/unquoted.mjs?v=2',
      '/assets/vendor-xyz.js',
      '/assets/vendor-reordered.js?h=1',
    ]);
    const gzLen = zlib.gzipSync(Buffer.from('export const ok = true;\n')).length;
    expect(gzLen).toBeGreaterThan(0);
    expect(gzLen).toBeLessThan(INITIAL_JS_GZIP_BUDGET_BYTES);
  });
});

test.describe('Tier 4 — Real SPA Performance, Bundle & Dependency Enforcement', () => {
  test.beforeEach(() => {
    test.skip(!HAS_REAL_SPA, 'Requires real React SPA (TSIO_BASE_URL or TSIO_E2E_MODE=live)');
  });

  test('Overview LCP is < 2500ms', async ({ page, gotoKpi }) => {
    await page.addInitScript(() => {
      const win = window as unknown as { __tsioLcpMs?: number };
      win.__tsioLcpMs = 0;
      const observer = new PerformanceObserver((list) => {
        const entries = list.getEntries();
        const last = entries[entries.length - 1];
        if (last) {
          win.__tsioLcpMs = last.startTime;
        }
      });
      observer.observe({ type: 'largest-contentful-paint', buffered: true });
    });

    await gotoKpi(ROUTES.KPI_OVERVIEW);
    await expect(page.locator('main h1')).toBeVisible();
    await expect(page.getByText(/Data as of/)).toBeVisible();
    await page.waitForLoadState('networkidle');
    await page.mouse.click(0, 0);

    const lcpMs = await page.evaluate(() => {
      const win = window as unknown as { __tsioLcpMs?: number };
      return win.__tsioLcpMs ?? 0;
    });

    expect(lcpMs, 'LCP PerformanceObserver must record a positive entry').toBeGreaterThan(0);
    expect(lcpMs, `Overview LCP=${lcpMs.toFixed(1)}ms exceeded 2500ms budget`).toBeLessThan(2500);
  });

  test('built initial JS bundle is < 250KB gzipped and Recharts is lazy-loaded', async ({
    page,
    gotoKpi,
  }) => {
    const distDir = resolveDistDir();
    const indexHtml = distDir ? fs.readFileSync(path.join(distDir, 'index.html'), 'utf8') : '';
    const initialAssets = parseInitialJsAssetPaths(indexHtml);
    const servedAssets = parseInitialJsAssetPaths(await (await page.request.get('/')).text());
    if (!distDir || servedAssets.join('\n') !== initialAssets.join('\n')) {
      test.skip(true, 'Local dist/ is missing or is not the bundle served at baseURL');
      return;
    }
    expect(initialAssets.length).toBeGreaterThan(0);

    let totalInitialGzipBytes = 0;
    const entryContents: string[] = [];
    for (const assetRel of initialAssets) {
      const cleanRel = (assetRel.split(/[?#]/)[0] ?? '').replace(/^\//, '');
      const fullPath = path.join(distDir, cleanRel);
      expect(fs.existsSync(fullPath), `Missing initial JS asset ${fullPath}`).toBe(true);
      const raw = fs.readFileSync(fullPath);
      totalInitialGzipBytes += zlib.gzipSync(raw).length;
      entryContents.push(raw.toString('utf8'));
    }

    expect(
      totalInitialGzipBytes,
      `Initial JS gzip size=${totalInitialGzipBytes} bytes exceeds ${INITIAL_JS_GZIP_BUDGET_BYTES} bytes (250KB)`,
    ).toBeLessThan(INITIAL_JS_GZIP_BUDGET_BYTES);

    expect(
      entryContents.some(
        (c) => c.includes('recharts-wrapper') || c.includes('ResponsiveContainer'),
      ),
      'Recharts must NOT be eagerly bundled into initial entry JS chunks',
    ).toBe(false);

    // Check dist/assets contains a separate non-entry chunk for Recharts
    const assetsDir = path.join(distDir, 'assets');
    const allJsFiles = fs.readdirSync(assetsDir).filter((f) => f.endsWith('.js'));
    const initialSet = new Set(initialAssets.map((a) => path.basename(a.split(/[?#]/)[0] ?? a)));
    const lazyChunks = allJsFiles.filter((f) => !initialSet.has(f));
    expect(
      lazyChunks.length,
      'Expected separate lazy-loaded JS chunks in dist/assets',
    ).toBeGreaterThan(0);

    const lazyRechartsFiles = lazyChunks.filter((f) => {
      const content = fs.readFileSync(path.join(assetsDir, f), 'utf8');
      return f.toLowerCase().includes('recharts') || content.includes('recharts-wrapper');
    });
    expect(
      lazyRechartsFiles.length,
      'Recharts must reside in a lazy-loaded non-entry chunk',
    ).toBeGreaterThan(0);

    // Runtime check: /reports does not load chart chunk; /kpi loads it on demand
    const requestedJsOnReports: string[] = [];
    const requestedJsOnKpi: string[] = [];
    let currentPhase: 'reports' | 'kpi' = 'reports';

    page.on('request', (req) => {
      if (req.resourceType() === 'script' || /\.m?js(?:\?|$)/i.test(req.url())) {
        if (currentPhase === 'reports') {
          requestedJsOnReports.push(req.url());
        } else {
          requestedJsOnKpi.push(req.url());
        }
      }
    });

    const matchesLazyRecharts = (url: string): boolean =>
      url.toLowerCase().includes('recharts') ||
      lazyRechartsFiles.some((fileName) => url.includes(fileName));

    await page.goto(ROUTES.REPORTS, { waitUntil: 'networkidle' });
    expect(
      requestedJsOnReports.some(matchesLazyRecharts),
      `Recharts chunk must NOT load on /reports (loaded: ${requestedJsOnReports.join(', ')})`,
    ).toBe(false);

    currentPhase = 'kpi';
    await gotoKpi(ROUTES.KPI_OVERVIEW);
    await expect(page.getByText(/Data as of/)).toBeVisible();
    await page.waitForLoadState('networkidle');
    expect(
      requestedJsOnKpi.some((url) => lazyRechartsFiles.some((fileName) => url.includes(fileName))),
      `Expected lazy Recharts chunk (${lazyRechartsFiles.join(', ')}) to load on /kpi (requested: ${requestedJsOnKpi.join(', ')})`,
    ).toBe(true);
  });

  test('apps/web/package.json complies strictly with Section 5.0 dependency allowlist', () => {
    const raw = fs.readFileSync(WEB_PACKAGE_JSON_PATH, 'utf8');
    const pkg = JSON.parse(raw) as PackageManifest;
    const result = validateSection50Dependencies(pkg);
    expect(
      result,
      `Section 5.0 dependency audit failed: missing=[${result.missing.join(', ')}], forbidden=[${result.forbidden.join(', ')}], unapproved=[${result.unapproved.join(', ')}]`,
    ).toEqual({
      valid: true,
      missing: [],
      forbidden: [],
      unapproved: [],
    });
  });
});
