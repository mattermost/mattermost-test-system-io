import type { OverviewResponse } from '../fixtures/contracts.ts';
import {
  REPOS,
  ROUTES,
  SEEDED_IDS,
  expect,
  test,
  type FixtureProfile,
} from '../fixtures/kpi_harness.ts';

const HAS_REAL_SPA = Boolean(process.env.TSIO_BASE_URL) || process.env.TSIO_E2E_MODE === 'live';

const SENTINEL_MARKER = 'tsio-sentinel-marker-do-not-leak-9f3a';

function profileHeaders(
  e2eMode: 'mock' | 'live',
  profile: FixtureProfile = 'seeded-90d',
): Record<string, string> | undefined {
  return e2eMode === 'mock' ? { 'x-tsio-fixture-profile': profile } : undefined;
}

test.describe('Tier 1 — Resilience, Caching, Guardrails & Routing Handoff (F29–F30)', () => {
  // F29
  test('[F29] KPI API responses include ETag and public Cache-Control headers', async ({
    request,
    e2eMode,
  }) => {
    const endpoints = [
      '/api/v1/kpi/overview',
      '/api/v1/kpi/flaky',
      '/api/v1/kpi/failures',
      '/api/v1/kpi/triage',
      '/api/v1/kpi/false-red',
    ] as const;
    for (const ep of endpoints) {
      const res = await request.get(ep, { headers: profileHeaders(e2eMode) });
      expect(res.status()).toBe(200);
      expect(res.headers().etag).toBeTruthy();
      expect(res.headers()['cache-control']).toContain('max-age=');
    }
  });

  test('[F29] matching If-None-Match header returns 304 Not Modified on KPI endpoints', async ({
    request,
    e2eMode,
  }) => {
    const first = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(first.status()).toBe(200);
    const etag = first.headers().etag ?? '';
    expect(etag.length).toBeGreaterThan(0);

    const second = await request.get('/api/v1/kpi/overview', {
      headers: {
        ...profileHeaders(e2eMode),
        'if-none-match': etag,
      },
    });
    expect(second.status()).toBe(304);
  });

  test('[F29] KPI API responses never leak internal error_context sentinel secret', async ({
    request,
    e2eMode,
  }) => {
    const endpoints = [
      '/api/v1/kpi/overview',
      '/api/v1/kpi/flaky',
      '/api/v1/kpi/failures',
      '/api/v1/kpi/triage',
      `/api/v1/kpi/triage/${SEEDED_IDS.REPORT_GROUPS.CONFLICT_PR_40217_A}`,
      '/api/v1/kpi/search?q=interactive_dialog',
    ] as const;

    for (const ep of endpoints) {
      const res = await request.get(ep, { headers: profileHeaders(e2eMode) });
      expect(res.status()).toBe(200);
      const raw = await res.text();
      expect(raw).not.toContain(SENTINEL_MARKER);
    }
  });

  test('[F29] panel-timeout profile isolates timed-out panels while sibling panels succeed', async ({
    page,
    request,
    e2eMode,
    useProfile,
    gotoKpi,
  }) => {
    test.skip(e2eMode !== 'mock', 'Profile switching requires mock mode');
    const apiRes = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode, 'panel-timeout'),
    });
    expect(apiRes.status()).toBe(200);
    const apiJson = (await apiRes.json()) as OverviewResponse;
    expect(apiJson.weekly_trends.error?.timed_out).toBe(true);
    expect(apiJson.top_failures.error?.timed_out).toBe(true);
    expect(apiJson.cards.error).toBeNull();
    expect(apiJson.scorecard.error).toBeNull();

    await useProfile('panel-timeout');
    await gotoKpi(`${ROUTES.KPI_OVERVIEW}?__profile=panel-timeout`);
    if (!HAS_REAL_SPA) {
      await expect(page.locator('[data-panel="weekly_trends"]')).toContainText(/timeout/i);
      await expect(page.locator('#cards a.panel')).toHaveCount(5);
    } else {
      await expect(page.locator('main [role="alert"]').first()).toContainText(/timeout|exceeded/i);
      expect(await page.locator('main a[href^="/kpi/"]').count()).toBeGreaterThanOrEqual(5);
    }
  });

  test('[F29] KPI pages load with zero console errors, zero uncaught pageerrors, and zero 5xx responses', async ({
    page,
    gotoKpi,
  }) => {
    const consoleErrors: string[] = [];
    const pageErrors: string[] = [];
    const serverErrors: string[] = [];

    page.on('console', (msg) => {
      if (msg.type() === 'error') {
        consoleErrors.push(msg.text());
      }
    });
    page.on('pageerror', (err) => {
      pageErrors.push(err.message);
    });
    page.on('response', (res) => {
      if (res.status() >= 500) {
        serverErrors.push(`${res.status()} ${res.url()}`);
      }
    });

    for (const route of [
      ROUTES.KPI_OVERVIEW,
      ROUTES.KPI_FALSE_RED,
      ROUTES.KPI_FLAKY,
      ROUTES.KPI_TRIAGE,
      ROUTES.KPI_FAILURES,
    ]) {
      await gotoKpi(route);
      await expect(page.locator('h1')).toBeVisible();
      if (HAS_REAL_SPA) {
        await expect(page.locator('[aria-busy="true"]')).toHaveCount(0);
        await expect(page.locator('[data-testid="data-freshness"]')).toBeVisible();
      }
    }

    expect(consoleErrors).toEqual([]);
    expect(pageErrors).toEqual([]);
    expect(serverErrors).toEqual([]);
  });

  // F30
  test('[F30] GET /kpi and top-level KPI subroutes return 200 HTML without legacy PR E2E tab', async ({
    request,
  }) => {
    for (const route of [
      ROUTES.KPI_OVERVIEW,
      ROUTES.KPI_FALSE_RED,
      ROUTES.KPI_FLAKY,
      ROUTES.KPI_TRIAGE,
      ROUTES.KPI_FAILURES,
    ]) {
      const res = await request.get(route);
      expect(res.status()).toBe(200);
      expect(res.headers()['content-type']).toContain('text/html');
      const html = await res.text();
      expect(html).not.toContain('>PR E2E<');
    }
  });

  test('[F30] metric detail and entity detail deep SPA paths return 200 HTML', async ({
    request,
  }) => {
    const deepPaths = [
      ROUTES.KPI_MAIN_PASS,
      ROUTES.KPI_FIRST_TRY,
      ROUTES.KPI_RUN_TIME,
      `${ROUTES.KPI_TESTS}/${SEEDED_IDS.TESTS.FLAKY_ONGOING}`,
      `${ROUTES.KPI_FAILURES}/${SEEDED_IDS.SIGNATURES.INTERACTIVE_DIALOG_1}`,
      `${ROUTES.KPI_TRIAGE}/${SEEDED_IDS.REPORT_GROUPS.CONFLICT_PR_40217_A}`,
    ] as const;

    for (const path of deepPaths) {
      const res = await request.get(path);
      expect(res.status()).toBe(200);
      expect(res.headers()['content-type']).toContain('text/html');
    }
  });

  test('[F30] GET /reports and /reports/{repo} remain served with 200 HTML', async ({
    request,
  }) => {
    for (const path of [ROUTES.REPORTS, `${ROUTES.REPORTS}/${encodeURIComponent(REPOS.MOBILE)}`]) {
      const res = await request.get(path);
      expect(res.status()).toBe(200);
      expect(res.headers()['content-type']).toContain('text/html');
    }
  });

  test('[F30] GET /health and /ready return 200 JSON while unknown API routes return 404 JSON', async ({
    request,
  }) => {
    for (const probe of ['/health', '/ready']) {
      const res = await request.get(probe);
      expect(res.status()).toBe(200);
      expect(res.headers()['content-type']).toContain('application/json');
    }

    const notFound = await request.get('/api/v1/kpi/nonexistent-endpoint-xyz');
    expect(notFound.status()).toBe(404);
    expect(notFound.headers()['content-type']).toContain('application/json');
  });

  test.describe('Real SPA UI checks (F30)', () => {
    test.skip(!HAS_REAL_SPA, 'Requires real React SPA (TSIO_BASE_URL or TSIO_E2E_MODE=live)');

    test('[F30] legacy Go KPI SSR templates are retired from /kpi HTML output', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      await expect(page.locator('#root')).toBeAttached();
      const html = await page.content();
      expect(html).not.toContain('kpi.js');
    });
  });
});
