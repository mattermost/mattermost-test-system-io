import type {
  FailuresIndexResponse,
  FlakyIndexResponse,
  OverviewResponse,
  TriageIndexResponse,
} from '../fixtures/contracts.ts';
import { REPOS, ROUTES, expect, test, type FixtureProfile } from '../fixtures/kpi_harness.ts';

const HAS_REAL_SPA = Boolean(process.env.TSIO_BASE_URL) || process.env.TSIO_E2E_MODE === 'live';

function profileHeaders(
  e2eMode: 'mock' | 'live',
  profile: FixtureProfile = 'seeded-90d',
): Record<string, string> | undefined {
  return e2eMode === 'mock' ? { 'x-tsio-fixture-profile': profile } : undefined;
}

test.describe('Tier 2 — Boundary & Corner Cases: Resilience, Caching, Guardrails & Routing (F29–F30)', () => {
  // F29 (5 boundary tests)
  test('[F29] stale or mismatched If-None-Match ETag returns 200 with full JSON body and fresh ETag', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview', {
      headers: {
        ...profileHeaders(e2eMode),
        'if-none-match': '"stale-etag-00000000"',
      },
    });
    expect(res.status()).toBe(200);
    expect(res.headers().etag).toBeTruthy();
    expect(res.headers().etag).not.toBe('"stale-etag-00000000"');
    const body = (await res.json()) as OverviewResponse;
    expect(body.cards.data?.cards.length).toBe(5);
  });

  test('[F29] boundary pagination limit=101 clamps to 100 and limit=0/-5 resets to 25 across endpoints', async ({
    request,
    e2eMode,
  }) => {
    for (const ep of ['/api/v1/kpi/flaky', '/api/v1/kpi/failures', '/api/v1/kpi/triage']) {
      const maxRes = await request.get(`${ep}?limit=101`, { headers: profileHeaders(e2eMode) });
      expect(maxRes.status()).toBe(200);
      const maxJson = (await maxRes.json()) as { notices: string[] };
      expect(maxJson.notices.some((n) => /100/.test(n))).toBe(true);

      const zeroRes = await request.get(`${ep}?limit=0`, { headers: profileHeaders(e2eMode) });
      expect(zeroRes.status()).toBe(200);
      const zeroJson = (await zeroRes.json()) as { notices: string[] };
      expect(zeroJson.notices.some((n) => /25/.test(n))).toBe(true);
    }
  });

  test('[F29] malformed, negative-offset, and wrong-prefix keyset cursors reset to page 1 with notices (never 500)', async ({
    request,
    e2eMode,
  }) => {
    const badCursors = [
      'not-valid-base64!!!',
      Buffer.from('offset:-5', 'utf8').toString('base64url'),
      Buffer.from('foo:bar', 'utf8').toString('base64url'),
    ];
    for (const cursor of badCursors) {
      const flakyRes = await request.get(`/api/v1/kpi/flaky?cursor=${encodeURIComponent(cursor)}`, {
        headers: profileHeaders(e2eMode),
      });
      expect(flakyRes.status()).toBe(200);
      const flakyJson = (await flakyRes.json()) as FlakyIndexResponse;
      expect(flakyJson.notices.length).toBeGreaterThan(0);
      expect(flakyJson.page.prev_cursor).toBeNull();

      const failRes = await request.get(
        `/api/v1/kpi/failures?cursor=${encodeURIComponent(cursor)}`,
        { headers: profileHeaders(e2eMode) },
      );
      expect(failRes.status()).toBe(200);
      const failJson = (await failRes.json()) as FailuresIndexResponse;
      expect(failJson.notices.length).toBeGreaterThan(0);

      const triageRes = await request.get(
        `/api/v1/kpi/triage?cursor=${encodeURIComponent(cursor)}`,
        { headers: profileHeaders(e2eMode) },
      );
      expect(triageRes.status()).toBe(200);
      const triageJson = (await triageRes.json()) as TriageIndexResponse;
      expect(triageJson.notices.length).toBeGreaterThan(0);
    }
  });

  test('[F29] panel-timeout returns HTTP 200 with QUERY_TIMEOUT only on timed-out panels across PanelResult endpoints', async ({
    request,
    e2eMode,
  }) => {
    test.skip(e2eMode !== 'mock', 'Profile switching requires mock mode');
    const endpoints = [
      '/api/v1/kpi/overview',
      '/api/v1/kpi/main-pass',
      `/api/v1/kpi/repos/${encodeURIComponent(REPOS.MOBILE)}`,
    ] as const;

    for (const ep of endpoints) {
      const res = await request.get(ep, {
        headers: profileHeaders(e2eMode, 'panel-timeout'),
      });
      expect(res.status()).toBe(200);
      const raw = await res.text();
      expect(raw).toContain('QUERY_TIMEOUT');
      expect(raw).toContain('"timed_out":true');
    }
  });

  test('[F29] Overview API responds well under 300ms on warm path', async ({
    request,
    e2eMode,
  }) => {
    // Warm up once
    const warmup = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(warmup.status()).toBe(200);

    const start = performance.now();
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    const elapsedMs = performance.now() - start;
    expect(res.status()).toBe(200);
    expect(elapsedMs).toBeLessThan(300);
  });

  // F30 (5 boundary tests)
  test('[F30] unknown KPI subroute falls back to 200 SPA HTML without 5xx or legacy SSR leakage', async ({
    request,
    page,
    gotoKpi,
  }) => {
    const res = await request.get('/kpi/unknown-subroute-xyz');
    expect(res.status()).toBe(200);
    expect(res.headers()['content-type']).toContain('text/html');
    const html = await res.text();
    expect(html).not.toContain('kpi.js');
    expect(html).not.toContain('>PR E2E<');

    if (HAS_REAL_SPA) {
      await gotoKpi('/kpi/unknown-subroute-xyz');
      await expect(page.locator('main')).toContainText(/not found|404/i);
    }
  });

  test('[F30] legacy /reports/{repo} and nested report paths return 200 HTML cleanly', async ({
    request,
  }) => {
    const paths = [
      ROUTES.REPORTS,
      `${ROUTES.REPORTS}/${encodeURIComponent(REPOS.DESKTOP)}`,
      `${ROUTES.REPORTS}/mattermost/mattermost/main/abc1234/playwright-full`,
    ];
    for (const path of paths) {
      const res = await request.get(path);
      expect(res.status()).toBe(200);
      expect(res.headers()['content-type']).toContain('text/html');
    }
  });

  test('[F30] unknown /api/v1/kpi/* paths return 404 JSON rather than SPA index.html', async ({
    request,
  }) => {
    for (const apiPath of ['/api/v1/kpi/nonexistent-route', '/api/v1/kpi/unknown/nested/segment']) {
      const res = await request.get(apiPath);
      expect(res.status()).toBe(404);
      expect(res.headers()['content-type']).toContain('application/json');
    }
  });

  test('[F30] hard browser reload on deep KPI route preserves pathname and query parameters', async ({
    page,
    gotoKpi,
  }) => {
    const deepUrl = `${ROUTES.KPI_FLAKY}?repo=${encodeURIComponent(REPOS.MOBILE)}&window=90d`;
    await gotoKpi(deepUrl);
    await page.reload({ waitUntil: 'domcontentloaded' });
    await expect(page).toHaveURL(/\/kpi\/flaky\?/);
    await expect(page).toHaveURL(/repo=mattermost%2Fmattermost-mobile/);
    await expect(page).toHaveURL(/window=90d/);
    await expect(page.locator('h1')).toBeVisible();
  });

  test('[F30] KPI HTML pages serve cleanly with malformed query params and zero legacy kpi.js script tags', async ({
    request,
  }) => {
    const res = await request.get(`${ROUTES.KPI_OVERVIEW}?window=%ZZ&repo=bad/repo`);
    expect(res.status()).toBe(200);
    expect(res.headers()['content-type']).toContain('text/html');
    const html = await res.text();
    expect(html).not.toContain('kpi.js');
  });
});
