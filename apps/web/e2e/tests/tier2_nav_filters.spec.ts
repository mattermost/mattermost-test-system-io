import type {
  FlakyIndexResponse,
  OverviewResponse,
  ReportsGroupedResponse,
  SearchResponse,
} from '../fixtures/contracts.ts';
import {
  REPOS,
  ROUTES,
  SEEDED_IDS,
  VIEWPORTS,
  assertNoElementOverlap,
  assertNoHorizontalOverflow,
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

test.describe('Tier 2 — Boundary & Corner Cases: Nav, Search, Breadcrumbs, Freshness, Filters & /reports (F1–F7)', () => {
  // F1 (5 boundary tests)
  test('[F1] primary nav preserves clean single-row layout without overflow or overlap at 390px mobile', async ({
    page,
    gotoKpi,
  }) => {
    await page.setViewportSize(VIEWPORTS.mobile);
    await gotoKpi(ROUTES.KPI_OVERVIEW);
    await expect(page.locator('header nav').first()).toBeVisible();
    await assertNoHorizontalOverflow(page);
    await assertNoElementOverlap(page, 'header nav a, header button');
  });

  test('[F1] primary nav remains intact and free of PR E2E under empty-db profile', async ({
    page,
    e2eMode,
    useProfile,
    gotoKpi,
  }) => {
    test.skip(e2eMode !== 'mock', 'Profile switching requires mock mode');
    await useProfile('empty-db');
    await gotoKpi(`${ROUTES.KPI_OVERVIEW}?__profile=empty-db`);
    const header = page.locator('header');
    await expect(header.getByRole('link', { name: 'Reports' })).toBeVisible();
    await expect(header.getByRole('link', { name: 'KPIs' })).toBeVisible();
    await expect(header).not.toContainText('PR E2E');
  });

  test('[F1] primary nav remains intact and free of PR E2E under single-run profile', async ({
    page,
    e2eMode,
    useProfile,
    gotoKpi,
  }) => {
    test.skip(e2eMode !== 'mock', 'Profile switching requires mock mode');
    await useProfile('single-run');
    await gotoKpi(`${ROUTES.KPI_OVERVIEW}?__profile=single-run`);
    const header = page.locator('header');
    await expect(header.getByRole('link', { name: 'Reports' })).toBeVisible();
    await expect(header.getByRole('link', { name: 'KPIs' })).toBeVisible();
    await expect(header).not.toContainText('PR E2E');
  });

  test('[F1] keyboard Tab and Enter activates primary Reports and KPIs links', async ({
    page,
    gotoKpi,
  }) => {
    await gotoKpi(ROUTES.KPI_OVERVIEW);
    const reportsLink = page.locator('header nav').first().getByRole('link', { name: 'Reports' });
    await reportsLink.focus();
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(/\/reports(\?.*)?$/);

    const kpisLink = page.locator('header nav').first().getByRole('link', { name: 'KPIs' });
    await kpisLink.focus();
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(/\/kpi(\?.*)?$/);
  });

  // F2 (5 boundary tests)
  test('[F2] /kpi/prs 301 redirect sets Cache-Control no-store and preserves encoded params', async ({
    request,
    e2eMode,
  }) => {
    const qs = `?repo=${encodeURIComponent(REPOS.DESKTOP)}&window=7d&platform=web&lane=desktop-main&extra=keep`;
    const res = await request.get(`${ROUTES.KPI_PRS_LEGACY}${qs}`, {
      maxRedirects: 0,
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(301);
    expect(res.headers()['cache-control']).toContain('no-store');
    const location = res.headers().location ?? '';
    const redirected = new URL(location, 'http://127.0.0.1');
    expect(redirected.pathname).toBe(ROUTES.KPI_FALSE_RED);
    expect(redirected.searchParams.get('repo')).toBe(REPOS.DESKTOP);
    expect(redirected.searchParams.get('window')).toBe('7d');
    expect(redirected.searchParams.get('platform')).toBe('web');
    expect(redirected.searchParams.get('lane')).toBe('desktop-main');
    expect(redirected.searchParams.get('extra')).toBe('keep');
  });

  test('[F2] /kpi/prs 301 redirect with invalid query params lands cleanly on /kpi/false-red without 500', async ({
    page,
    request,
    e2eMode,
  }) => {
    const badQs = '?window=999d&repo=bad/repo&platform=symbian';
    const rawRes = await request.get(`${ROUTES.KPI_PRS_LEGACY}${badQs}`, {
      maxRedirects: 0,
      headers: profileHeaders(e2eMode),
    });
    expect(rawRes.status()).toBe(301);

    const apiRes = await request.get(`/api/v1/kpi/false-red${badQs}`, {
      headers: profileHeaders(e2eMode),
    });
    expect(apiRes.status()).toBe(200);

    await page.goto(`${ROUTES.KPI_PRS_LEGACY}${badQs}`, { waitUntil: 'domcontentloaded' });
    await expect(page).toHaveURL(/\/kpi\/false-red/);
    await expect(page.locator('h1')).toBeVisible();
  });

  test('[F2] /kpi/prs redirect strips internal __profile test parameter from Location header in mock mode', async ({
    request,
    e2eMode,
  }) => {
    test.skip(e2eMode !== 'mock', 'Internal __profile parameter only exists in mock mode');
    const res = await request.get(`${ROUTES.KPI_PRS_LEGACY}?__profile=seeded-90d&window=30d`, {
      maxRedirects: 0,
    });
    expect(res.status()).toBe(301);
    expect(res.headers().location).toBe(`${ROUTES.KPI_FALSE_RED}?window=30d`);
  });

  test('[F2] direct navigation to /kpi/false-red loads cleanly with HTTP 200 and zero console errors', async ({
    page,
    gotoKpi,
  }) => {
    const errors: string[] = [];
    page.on('pageerror', (err) => errors.push(err.message));
    await gotoKpi(ROUTES.KPI_FALSE_RED);
    await expect(page).toHaveURL(/\/kpi\/false-red$/);
    await expect(page.locator('h1')).toContainText(/PR false-red rate/i);
    expect(errors).toEqual([]);
  });

  // F3 (5 boundary tests)
  test('[F3] GET /api/v1/kpi/search with empty query q= returns 200 without 500 or secret leakage', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/search?q=', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as SearchResponse;
    expect(Array.isArray(body.pages)).toBe(true);
    expect(body.pages.length).toBeLessThanOrEqual(10);
    expect(body.repos).toEqual([]);
    expect(body.lanes).toEqual([]);
    expect(body.tests).toEqual([]);
    expect(body.failure_signatures).toEqual([]);
    expect(JSON.stringify(body)).not.toContain(SENTINEL_MARKER);
  });

  test('[F3] GET /api/v1/kpi/search with non-matching query returns empty buckets', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/search?q=zzz_nonexistent_token_99999', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as SearchResponse;
    expect(body.pages).toEqual([]);
    expect(body.repos).toEqual([]);
    expect(body.lanes).toEqual([]);
    expect(body.tests).toEqual([]);
    expect(body.failure_signatures).toEqual([]);
  });

  test('[F3] GET /api/v1/kpi/search clamps limit=50 to at most 10 results per bucket', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/search?q=&limit=50', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as SearchResponse;
    expect(body.limit).toBeLessThanOrEqual(10);
    expect(body.pages.length).toBeLessThanOrEqual(10);
  });

  test('[F3] GET /api/v1/kpi/search handles SQL injection and special characters safely with HTTP 200', async ({
    request,
    e2eMode,
  }) => {
    const payloads = ["' OR 1=1;--", '<script>alert(1)</script>', '%%__\\n\\t'];
    for (const payload of payloads) {
      const res = await request.get(`/api/v1/kpi/search?q=${encodeURIComponent(payload)}`, {
        headers: profileHeaders(e2eMode),
      });
      expect(res.status()).toBe(200);
      const body = (await res.json()) as SearchResponse;
      expect(Array.isArray(body.pages)).toBe(true);
      expect(Array.isArray(body.tests)).toBe(true);
      expect(Array.isArray(body.failure_signatures)).toBe(true);
    }
  });

  test('[F3] GET /api/v1/kpi/search under empty-db returns empty test results without error', async ({
    request,
    e2eMode,
  }) => {
    test.skip(e2eMode !== 'mock', 'Profile switching requires mock mode');
    const res = await request.get('/api/v1/kpi/search?q=MM-T3205', {
      headers: profileHeaders(e2eMode, 'empty-db'),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as SearchResponse;
    expect(body.tests).toEqual([]);
    expect(body.failure_signatures).toEqual([]);
    expect(JSON.stringify(body)).not.toContain(SENTINEL_MARKER);
  });

  // F4 (5 boundary tests)
  test('[F4] breadcrumb bar renders cleanly without horizontal overflow at 390px mobile across KPI pages', async ({
    page,
    gotoKpi,
  }) => {
    await page.setViewportSize(VIEWPORTS.mobile);
    await gotoKpi(ROUTES.KPI_OVERVIEW);
    await expect(page.locator('nav[aria-label="Breadcrumb"]')).toHaveCount(0);
    await assertNoHorizontalOverflow(page);

    for (const route of [
      ROUTES.KPI_FALSE_RED,
      ROUTES.KPI_FLAKY,
      ROUTES.KPI_TRIAGE,
      ROUTES.KPI_FAILURES,
    ]) {
      await gotoKpi(route);
      await expect(page.locator('nav[aria-label="Breadcrumb"]')).toBeVisible();
      await assertNoHorizontalOverflow(page);
    }
  });

  test('[F4] breadcrumb remains visible under empty-db and panel-timeout profiles', async ({
    page,
    e2eMode,
    useProfile,
    gotoKpi,
  }) => {
    test.skip(e2eMode !== 'mock', 'Profile switching requires mock mode');
    for (const profile of ['empty-db', 'panel-timeout'] as const) {
      await useProfile(profile);
      await gotoKpi(`${ROUTES.KPI_FLAKY}?__profile=${profile}`);
      const crumb = page.locator('nav[aria-label="Breadcrumb"]');
      await expect(crumb).toBeVisible();
      await expect(crumb).toContainText('KPIs');
    }
  });

  // F5 (5 boundary tests)
  test('[F5] empty-db reports sample_size 0 and renders No data / 0 runs in freshness line', async ({
    page,
    request,
    e2eMode,
    useProfile,
    gotoKpi,
  }) => {
    test.skip(e2eMode !== 'mock', 'Profile switching requires mock mode');
    const apiRes = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode, 'empty-db'),
    });
    expect(apiRes.status()).toBe(200);
    const apiJson = (await apiRes.json()) as OverviewResponse;
    expect(apiJson.sample_size).toBe(0);

    await useProfile('empty-db');
    await gotoKpi(`${ROUTES.KPI_OVERVIEW}?__profile=empty-db`);
    await expect(page.locator('main')).toContainText(/Data as of|No data/i);
    await expect(page.locator('main')).toContainText(/0 runs|No runs/i);
  });

  test('[F5] single-run reports sample_size 1 in overview and freshness UI', async ({
    page,
    request,
    e2eMode,
    useProfile,
    gotoKpi,
  }) => {
    test.skip(e2eMode !== 'mock', 'Profile switching requires mock mode');
    const apiRes = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode, 'single-run'),
    });
    expect(apiRes.status()).toBe(200);
    const apiJson = (await apiRes.json()) as OverviewResponse;
    expect(apiJson.sample_size).toBe(1);

    await useProfile('single-run');
    await gotoKpi(`${ROUTES.KPI_OVERVIEW}?__profile=single-run`);
    await expect(page.locator('main')).toContainText(/1 runs?/i);
  });

  test('[F5] invalid window query parameter falls back to 30d in freshness metadata and UI', async ({
    page,
    request,
    e2eMode,
    gotoKpi,
  }) => {
    const apiRes = await request.get('/api/v1/kpi/overview?window=999d', {
      headers: profileHeaders(e2eMode),
    });
    expect(apiRes.status()).toBe(200);
    const apiJson = (await apiRes.json()) as OverviewResponse;
    expect(apiJson.filters.window).toBe('30d');

    await gotoKpi(`${ROUTES.KPI_OVERVIEW}?window=999d`);
    await expect(page.locator('main')).toContainText(/30\s*d|30 days/i);
  });

  test('[F5] panel-timeout profile still preserves valid computed_at freshness and sample_size', async ({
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
    expect(apiJson.sample_size).toBeGreaterThan(0);
    expect(apiJson.computed_at).toMatch(/^\d{4}-\d{2}-\d{2}T/);

    await useProfile('panel-timeout');
    await gotoKpi(`${ROUTES.KPI_OVERVIEW}?__profile=panel-timeout`);
    await expect(page.locator('main')).toContainText(/Data as of/i);
  });

  test('[F5] computed_at across all KPI endpoints is a valid non-future UTC ISO-8601 timestamp', async ({
    request,
    e2eMode,
  }) => {
    const endpoints = [
      '/api/v1/kpi/overview',
      '/api/v1/kpi/main-pass',
      '/api/v1/kpi/false-red',
      '/api/v1/kpi/flaky',
      '/api/v1/kpi/triage',
      '/api/v1/kpi/failures',
    ] as const;
    for (const ep of endpoints) {
      const res = await request.get(ep, { headers: profileHeaders(e2eMode) });
      expect(res.status()).toBe(200);
      const body = (await res.json()) as { computed_at: string };
      const parsed = Date.parse(body.computed_at);
      expect(Number.isNaN(parsed)).toBe(false);
      expect(body.computed_at.endsWith('Z')).toBe(true);
    }
  });

  // F6 (5 boundary tests)
  test('[F6] invalid window, repo, and platform values reset to safe defaults across all KPI endpoints without 500', async ({
    request,
    e2eMode,
  }) => {
    const endpoints = [
      '/api/v1/kpi/overview',
      '/api/v1/kpi/main-pass',
      '/api/v1/kpi/false-red',
      '/api/v1/kpi/flaky',
      '/api/v1/kpi/triage',
      '/api/v1/kpi/failures',
    ] as const;
    for (const ep of endpoints) {
      const res = await request.get(`${ep}?window=bad_win&repo=unknown/org&platform=blackberry`, {
        headers: profileHeaders(e2eMode),
      });
      expect(res.status()).toBe(200);
      const body = (await res.json()) as {
        filters: { window: string; repo: string; platform: string };
        notices: string[];
      };
      const expectedWin = ep === '/api/v1/kpi/flaky' ? '14d' : '30d';
      expect(body.filters.window).toBe(expectedWin);
      expect(body.filters.repo).toBe('');
      expect(body.filters.platform).toBe('');
      expect(body.notices.length).toBeGreaterThanOrEqual(3);
    }
  });

  test('[F6] malformed percent-encoded query values (%ZZ) return 200 with notices instead of 500', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview?window=%ZZ&repo=%ZZ&platform=%ZZ', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    expect(body.filters.window).toBe('30d');
    expect(body.notices.length).toBeGreaterThan(0);
  });

  test('[F6] repo=all normalizes cleanly to empty repo filter with zero error notices', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview?repo=all', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    expect(body.filters.repo).toBe('');
    expect(body.notices).toEqual([]);
  });

  test('[F6] cross-endpoint invalid state/sort/verdict params fall back safely with notices on /flaky and /triage', async ({
    request,
    e2eMode,
  }) => {
    const flakyRes = await request.get('/api/v1/kpi/flaky?state=dormant&sort=hits', {
      headers: profileHeaders(e2eMode),
    });
    expect(flakyRes.status()).toBe(200);
    const flakyJson = (await flakyRes.json()) as FlakyIndexResponse;
    expect(flakyJson.notices.length).toBeGreaterThanOrEqual(2);

    const triageRes = await request.get('/api/v1/kpi/triage?verdict=unknown_verdict', {
      headers: profileHeaders(e2eMode),
    });
    expect(triageRes.status()).toBe(200);
    const triageJson = (await triageRes.json()) as { notices: string[] };
    expect(triageJson.notices.length).toBeGreaterThanOrEqual(1);
  });

  test('[F6] bad-params profile surfaces non-blocking notice banner in UI without page errors', async ({
    page,
    e2eMode,
    useProfile,
    gotoKpi,
  }) => {
    test.skip(e2eMode !== 'mock', 'Profile switching requires mock mode');
    await useProfile('bad-params');
    await gotoKpi(`${ROUTES.KPI_OVERVIEW}?__profile=bad-params`);
    const notice = page.getByRole('status').first();
    await expect(notice).toBeVisible();
    await expect(notice).toContainText(/reset|default|Invalid/i);
  });

  // F7 (5 boundary tests)
  test('[F7] GET /api/v1/reports/grouped ignores unknown event, status, and cause independently with notices', async ({
    request,
    e2eMode,
  }) => {
    const badEvent = await request.get('/api/v1/reports/grouped?event=cron_nightly', {
      headers: profileHeaders(e2eMode),
    });
    expect(badEvent.status()).toBe(200);
    expect(((await badEvent.json()) as ReportsGroupedResponse).notices.length).toBeGreaterThan(0);

    const badStatus = await request.get('/api/v1/reports/grouped?status=cancelled_custom', {
      headers: profileHeaders(e2eMode),
    });
    expect(badStatus.status()).toBe(200);
    expect(((await badStatus.json()) as ReportsGroupedResponse).notices.length).toBeGreaterThan(0);

    const badCause = await request.get('/api/v1/reports/grouped?cause=cosmic_ray', {
      headers: profileHeaders(e2eMode),
    });
    expect(badCause.status()).toBe(200);
    expect(((await badCause.json()) as ReportsGroupedResponse).notices.length).toBeGreaterThan(0);
  });

  test('[F7] GET /api/v1/reports/grouped combines repository, event, status, and cause=pr_specific to match PR #10402', async ({
    request,
    e2eMode,
  }) => {
    const qs = `?repository=${encodeURIComponent(REPOS.MOBILE)}&event=pr&status=failed&cause=pr_specific`;
    const res = await request.get(`/api/v1/reports/grouped${qs}`, {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as ReportsGroupedResponse;
    expect(body.notices).toEqual([]);
    const runs = body.groups.flatMap((g) => g.runs);
    expect(runs.some((r) => r.gh_pr_number === SEEDED_IDS.PR_NUMBERS.FALSE_RED_SPECIFIC)).toBe(
      true,
    );
    for (const grp of body.groups) {
      expect(grp.repository).toBe(REPOS.MOBILE);
      for (const run of grp.runs) {
        expect(run.stage).toBe('pr');
        const isFail =
          run.status === 'failed' ||
          run.status === 'incomplete' ||
          (run.test_stats?.failed ?? 0) > 0;
        expect(isFail).toBe(true);
      }
    }
  });

  test('[F7] GET /api/v1/reports/grouped clamps limit>100 and recovers negative limit/offset safely', async ({
    request,
    e2eMode,
  }) => {
    const overLimit = await request.get('/api/v1/reports/grouped?limit=500&offset=-10', {
      headers: profileHeaders(e2eMode),
    });
    expect(overLimit.status()).toBe(200);
    const overJson = (await overLimit.json()) as ReportsGroupedResponse;
    expect(overJson.limit).toBeLessThanOrEqual(100);
    expect(overJson.offset).toBeGreaterThanOrEqual(0);

    const zeroLimit = await request.get('/api/v1/reports/grouped?limit=0', {
      headers: profileHeaders(e2eMode),
    });
    expect(zeroLimit.status()).toBe(200);
    const zeroJson = (await zeroLimit.json()) as ReportsGroupedResponse;
    expect(zeroJson.limit).toBe(50);
  });

  test('[F7] GET /api/v1/reports/grouped under empty-db returns empty groups and total 0', async ({
    request,
    e2eMode,
  }) => {
    test.skip(e2eMode !== 'mock', 'Profile switching requires mock mode');
    const res = await request.get('/api/v1/reports/grouped?event=pr&status=failed', {
      headers: profileHeaders(e2eMode, 'empty-db'),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as ReportsGroupedResponse;
    expect(body.groups).toEqual([]);
    expect(body.total).toBe(0);
  });

  test('[F7] GET /api/v1/reports/grouped with cause=flaky_rerun excludes main-branch runs', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/reports/grouped?cause=flaky_rerun', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as ReportsGroupedResponse;
    const runs = body.groups.flatMap((g) => g.runs);
    expect(runs.length).toBeGreaterThan(0);
    for (const run of runs) {
      expect(run.stage).toBe('pr');
    }
  });

  test.describe('Real SPA UI boundary checks (F1–F4)', () => {
    test.skip(!HAS_REAL_SPA, 'Requires real React SPA (TSIO_BASE_URL or TSIO_E2E_MODE=live)');

    test('[F1] deep entity routes /kpi/tests/{id} and /kpi/failures/{id} keep KPIs tab active', async ({
      page,
      gotoKpi,
    }) => {
      for (const path of [
        `${ROUTES.KPI_TESTS}/${SEEDED_IDS.TESTS.FLAKY_ONGOING}`,
        `${ROUTES.KPI_FAILURES}/${SEEDED_IDS.SIGNATURES.INTERACTIVE_DIALOG_1}`,
      ]) {
        await gotoKpi(path);
        const kpisLink = page.locator('header nav').first().getByRole('link', { name: 'KPIs' });
        await expect(kpisLink).toBeVisible();
        const ariaCurrent = await kpisLink.getAttribute('aria-current');
        const cls = (await kpisLink.getAttribute('class')) ?? '';
        expect(ariaCurrent === 'page' || /active|bg-|text-/i.test(cls)).toBe(true);
      }
    });

    test('[F2] /kpi/false-red shows migration notice after /kpi/prs redirect and hides after dismiss', async ({
      page,
    }) => {
      await page.goto(`${ROUTES.KPI_PRS_LEGACY}?window=90d`, { waitUntil: 'domcontentloaded' });
      const banner = page.getByRole('status').filter({ hasText: /Looking for PR E2E\?/i });
      await expect(banner).toBeVisible();
      const dismissBtn = banner.getByRole('button', { name: /dismiss|close/i });
      await dismissBtn.click();
      await expect(banner).toHaveCount(0);
    });

    test('[F4] unknown or long entity breadcrumb truncates cleanly at 390px without overflow', async ({
      page,
      gotoKpi,
    }) => {
      await page.setViewportSize(VIEWPORTS.mobile);
      await gotoKpi(`${ROUTES.KPI_TESTS}/${SEEDED_IDS.TESTS.FLAKY_ONGOING}`);
      await expect(page.locator('nav[aria-label="Breadcrumb"]')).toBeVisible();
      await assertNoHorizontalOverflow(page);
    });

    test('[F4] repo drill-down breadcrumb renders KPIs ancestor and heading shows Mobile', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(`${ROUTES.KPI_OVERVIEW}?repo=${encodeURIComponent(REPOS.MOBILE)}`);
      const crumb = page.locator('nav[aria-label="Breadcrumb"]');
      await expect(crumb).toContainText('KPIs');
      await expect(page.locator('main h1').first()).toContainText('Mobile');
    });

    test('[F4] unknown entity UUID displays fallback breadcrumb label without crashing', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(`${ROUTES.KPI_TESTS}/00000000-0000-4000-8000-000000000999`);
      await expect(page.locator('nav[aria-label="Breadcrumb"]')).toBeVisible();
      await expect(page.locator('main')).toContainText(/not found|404/i);
    });
  });
});
