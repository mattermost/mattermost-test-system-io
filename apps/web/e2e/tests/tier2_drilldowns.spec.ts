import type {
  FalseRedResponse,
  MetricDetailResponse,
  RepoDrilldownResponse,
} from '../fixtures/contracts.ts';
import {
  REPOS,
  ROUTES,
  SEEDED_IDS,
  expect,
  test,
  type FixtureProfile,
  HAS_REAL_SPA,
  USES_MOCK_SERVER,
} from '../fixtures/kpi_harness.ts';

function profileHeaders(
  e2eMode: 'mock' | 'live',
  profile: FixtureProfile = 'seeded-90d',
): Record<string, string> | undefined {
  return e2eMode === 'mock' ? { 'x-tsio-fixture-profile': profile } : undefined;
}

test.describe('Tier 2 — Boundary & Corner Cases: Metric Detail, Repo Drill-Down & PR False-Red (F22–F24)', () => {
  // F22 (5 boundary tests)
  test('[F22] empty-db returns empty lanes, failure_share_by_repo, failed_runs, and not_applicable hero across metric details', async ({
    request,
    e2eMode,
  }) => {
    test.skip(!USES_MOCK_SERVER, 'Profile switching via request requires mock server');
    for (const ep of ['/api/v1/kpi/main-pass', '/api/v1/kpi/first-try', '/api/v1/kpi/run-time']) {
      const res = await request.get(ep, { headers: profileHeaders(e2eMode, 'empty-db') });
      expect(res.status()).toBe(200);
      const body = (await res.json()) as MetricDetailResponse;
      expect(body.hero.data?.grade.status).toBe('not_applicable');
      expect(body.lanes.data?.items).toEqual([]);
      expect(body.failure_share_by_repo.data).toEqual([]);
      expect(body.failed_runs.data).toEqual([]);
    }
  });

  test('[F22] single-run /main-pass surfaces 1 failure_share_by_repo (1 of 1) and 1 <5-run lane as Too few runs', async ({
    request,
    e2eMode,
  }) => {
    test.skip(!USES_MOCK_SERVER, 'Profile switching via request requires mock server');
    const res = await request.get('/api/v1/kpi/main-pass', {
      headers: profileHeaders(e2eMode, 'single-run'),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as MetricDetailResponse;
    expect(body.failure_share_by_repo.data?.length).toBe(1);
    expect(body.failure_share_by_repo.data?.[0]?.count).toBe(1);
    expect(body.failure_share_by_repo.data?.[0]?.total).toBe(1);
    expect(body.lanes.data?.items.length).toBe(1);
    expect(body.lanes.data?.items[0]?.runs_count).toBe(1);
    expect(body.lanes.data?.items[0]?.grade.status).toBe('not_applicable');
    expect(body.lanes.data?.items[0]?.grade.label).toBe('Too few runs');
  });

  test('[F22] /main-pass?repo=mattermost/desktop filters lanes and failed_runs strictly to Desktop', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get(
      `/api/v1/kpi/main-pass?repo=${encodeURIComponent(REPOS.DESKTOP)}`,
      { headers: profileHeaders(e2eMode) },
    );
    expect(res.status()).toBe(200);
    const body = (await res.json()) as MetricDetailResponse;
    expect((body.lanes.data?.items ?? []).length).toBeGreaterThan(0);
    for (const lane of body.lanes.data?.items ?? []) {
      expect(lane.repository).toBe(REPOS.DESKTOP);
    }
    for (const run of body.failed_runs.data ?? []) {
      expect(run.repository).toBe(REPOS.DESKTOP);
    }
  });

  test('[F22] panel-timeout on /main-pass degrades lanes while hero and failure_share_by_repo succeed', async ({
    request,
    e2eMode,
  }) => {
    test.skip(!USES_MOCK_SERVER, 'Profile switching via request requires mock server');
    const res = await request.get('/api/v1/kpi/main-pass', {
      headers: profileHeaders(e2eMode, 'panel-timeout'),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as MetricDetailResponse;
    expect(body.degraded).toBe(true);
    expect(body.lanes.data).toBeNull();
    expect(body.lanes.error?.timed_out).toBe(true);
    expect(body.hero.error).toBeNull();
    expect(body.hero.data).not.toBeNull();
    expect(body.weekly_trend.error).toBeNull();
    expect(body.failure_share_by_repo.error).toBeNull();
    expect(body.top_reasons.error).toBeNull();
    expect(body.failed_runs.error).toBeNull();
  });

  // F23 (5 boundary tests)
  test('[F23] unknown repo slug on /api/v1/kpi/repos/{bad} returns 200 safe fallback with notice (never 500)', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/repos/nonexistent%2Fproject', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as RepoDrilldownResponse;
    expect(body.notices.length).toBeGreaterThan(0);
    expect(body.header.data?.display_name).toBe('All repositories');
    expect((body.tiles.data ?? []).length).toBe(5);
  });

  test('[F23] empty-db repo drill-down returns sample_size 0, empty lanes, and empty platform_comparison', async ({
    request,
    e2eMode,
  }) => {
    test.skip(!USES_MOCK_SERVER, 'Profile switching via request requires mock server');
    const res = await request.get(`/api/v1/kpi/repos/${encodeURIComponent(REPOS.MOBILE)}`, {
      headers: profileHeaders(e2eMode, 'empty-db'),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as RepoDrilldownResponse;
    expect(body.sample_size).toBe(0);
    expect(body.lanes.data?.items).toEqual([]);
    expect(body.platform_comparison.data).toEqual([]);
    expect(body.top_failures.data?.items).toEqual([]);
    expect(body.top_flaky.data?.items).toEqual([]);
  });

  test('[F23] single-run Web & Server drill-down shows 1 Too few runs lane and empty top_flaky', async ({
    request,
    e2eMode,
  }) => {
    test.skip(!USES_MOCK_SERVER, 'Profile switching via request requires mock server');
    const res = await request.get(`/api/v1/kpi/repos/${encodeURIComponent(REPOS.WEB_SERVER)}`, {
      headers: profileHeaders(e2eMode, 'single-run'),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as RepoDrilldownResponse;
    expect(body.header.data?.is_orchestrated).toBe(true);
    expect(body.lanes.data?.items.length).toBe(1);
    expect(body.lanes.data?.items[0]?.grade.label).toBe('Too few runs');
    expect(body.top_flaky.data?.items).toEqual([]);
  });

  test('[F23] Mobile drill-down with ?platform=ios preserves filter and omits unsupported warnings', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get(
      `/api/v1/kpi/repos/${encodeURIComponent(REPOS.MOBILE)}?platform=ios`,
      { headers: profileHeaders(e2eMode) },
    );
    expect(res.status()).toBe(200);
    const body = (await res.json()) as RepoDrilldownResponse;
    expect(body.filters.platform).toBe('ios');
    expect(body.notices).toEqual([]);
    expect(body.header.data?.available_platforms).toContain('ios');
  });

  test('[F23] panel-timeout on repo drill-down degrades lanes while tiles and top_failures succeed', async ({
    request,
    e2eMode,
  }) => {
    test.skip(!USES_MOCK_SERVER, 'Profile switching via request requires mock server');
    const res = await request.get(`/api/v1/kpi/repos/${encodeURIComponent(REPOS.MOBILE)}`, {
      headers: profileHeaders(e2eMode, 'panel-timeout'),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as RepoDrilldownResponse;
    expect(body.lanes.data).toBeNull();
    expect(body.lanes.error?.timed_out).toBe(true);
    expect(body.tiles.error).toBeNull();
    expect((body.tiles.data ?? []).length).toBe(5);
    expect(body.top_failures.error).toBeNull();
    expect(body.top_flaky.error).toBeNull();
  });

  // F24 (5 boundary tests)
  test('[F24] <24h unsettled PR #10415 is excluded from settled false_reds and counted in unsettled_red_lanes', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/false-red', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as FalseRedResponse;
    expect(body.unsettled_red_lanes).toBeGreaterThanOrEqual(1);
    expect(body.settled_after_hours).toBe(24);
    const settledRuns = body.false_reds.items;
    expect(settledRuns.some((r) => r.gh_pr_number === SEEDED_IDS.PR_NUMBERS.UNSETTLED_RED)).toBe(
      false,
    );
  });

  test('[F24] empty-db and single-run false-red return empty attribution, 0 false_reds, and 0 unsettled_red_lanes', async ({
    request,
    e2eMode,
  }) => {
    test.skip(!USES_MOCK_SERVER, 'Profile switching via request requires mock server');
    for (const profile of ['empty-db', 'single-run'] as const) {
      const res = await request.get('/api/v1/kpi/false-red', {
        headers: profileHeaders(e2eMode, profile),
      });
      expect(res.status()).toBe(200);
      const body = (await res.json()) as FalseRedResponse;
      expect(body.unsettled_red_lanes).toBe(0);
      expect(body.attribution).toEqual([]);
      expect(body.false_reds.items).toEqual([]);
      expect(body.false_reds.total_count).toBe(0);
    }
  });

  test('[F24] /api/v1/kpi/false-red?repo=... narrows false_reds strictly to the requested repository', async ({
    request,
    e2eMode,
  }) => {
    const mobileRes = await request.get(
      `/api/v1/kpi/false-red?repo=${encodeURIComponent(REPOS.MOBILE)}`,
      { headers: profileHeaders(e2eMode) },
    );
    expect(mobileRes.status()).toBe(200);
    const mobileJson = (await mobileRes.json()) as FalseRedResponse;
    for (const run of mobileJson.false_reds.items) {
      expect(run.repository).toBe(REPOS.MOBILE);
    }

    const desktopRes = await request.get(
      `/api/v1/kpi/false-red?repo=${encodeURIComponent(REPOS.DESKTOP)}`,
      { headers: profileHeaders(e2eMode) },
    );
    expect(desktopRes.status()).toBe(200);
    const desktopJson = (await desktopRes.json()) as FalseRedResponse;
    expect(desktopJson.false_reds.items).toEqual([]);
  });

  test('[F24] HTTP 500 error on /api/v1/kpi/false-red recovers cleanly on Retry without page crash', async ({
    page,
    e2eMode,
    gotoKpi,
  }) => {
    test.skip(e2eMode !== 'mock', 'Route fault injection requires mock mode');
    let failNext = true;
    await page.route('**/api/v1/kpi/false-red*', async (route) => {
      if (failNext) {
        failNext = false;
        await route.fulfill({
          status: 500,
          contentType: 'application/json',
          body: JSON.stringify({
            error: { code: 'INTERNAL_ERROR', message: 'Simulated upstream error' },
          }),
        });
        return;
      }
      await route.fallback();
    });

    await gotoKpi(ROUTES.KPI_FALSE_RED);
    const retryBtn = page.getByRole('button', { name: /retry/i });
    if (HAS_REAL_SPA) {
      await expect(page.locator('main')).toContainText(/failed|error|unavailable/i);
      await retryBtn.click();
    } else {
      await page.reload({ waitUntil: 'domcontentloaded' });
    }
    await expect(page.locator('h1')).toContainText('PR false-red rate');
    await expect(page.locator('main')).toContainText(/Data as of/i);
  });

  test('[F24] /false-red clamps out-of-range limit and resets malformed cursor safely with notices', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/false-red?limit=999&cursor=!!!bad_cursor!!!', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as FalseRedResponse;
    expect(body.notices.length).toBeGreaterThanOrEqual(2);
    expect(body.false_reds.items.length).toBeLessThanOrEqual(100);
  });

  test.describe('Real SPA UI boundary checks (F22)', () => {
    test.skip(!HAS_REAL_SPA, 'Requires real React SPA (TSIO_BASE_URL or TSIO_E2E_MODE=live)');

    test('[F22] /kpi/main-pass Show all lanes toggle reveals 100% passing lanes cleanly', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_MAIN_PASS);
      const toggle = page.getByRole('button', { name: /Show all .* lanes/i }).first();
      await expect(toggle).toBeVisible();
      await toggle.click();
      await expect(page.locator('main')).toContainText('playwright-full');
      await expect(page.locator('main')).toContainText('100%');
    });
  });
});
