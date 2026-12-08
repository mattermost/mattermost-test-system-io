import {
  PROPOSED_TARGETS,
  REPOS,
  ROUTES,
  SEEDED_IDS,
  VIEWPORTS,
  assertNoElementOverlap,
  assertNoHorizontalOverflow,
  expect,
  test,
  toggleTheme,
  HAS_REAL_SPA,
  USES_MOCK_SERVER,
} from '../fixtures/kpi_harness.ts';

test.describe('E2E-1 Infrastructure Smoke Self-Test', () => {
  test('serves all 5 fixture profiles cleanly without 500s', async ({
    page,
    request,
    useProfile,
    gotoKpi,
  }) => {
    test.skip(!USES_MOCK_SERVER, 'Profile switching via request requires mock server');
    const profiles = [
      'empty-db',
      'single-run',
      'seeded-90d',
      'panel-timeout',
      'bad-params',
    ] as const;

    for (const profile of profiles) {
      await useProfile(profile);
      await gotoKpi(`${ROUTES.KPI_OVERVIEW}?__profile=${profile}`);
      await expect(
        page.locator(HAS_REAL_SPA ? '[data-testid="data-freshness"]' : '#freshness'),
      ).not.toHaveText('Loading...');

      const res = await request.get('/api/v1/kpi/overview', {
        headers: { 'x-tsio-fixture-profile': profile },
      });
      expect(res.status()).toBe(200);
      const body = (await res.json()) as {
        notices: string[];
        weekly_trends: { error: { timed_out: boolean } | null };
        cards: {
          data: {
            cards: Array<{
              metric: string;
              target: { metric: string; effective_from: string };
            }>;
          } | null;
          error: unknown;
        };
        triage_summary: { data: { triaged_prs: number } | null };
      };
      expect(body.cards.error).toBeNull();
      expect(Array.isArray(body.cards.data?.cards)).toBe(true);
      const cards = body.cards.data?.cards ?? [];
      expect(cards.map((c) => c.metric)).toEqual([
        'main_pass_rate',
        'first_try_test_rate',
        'pr_false_red_rate',
        'flaky_test_rate',
        'pr_run_time_p50_ms',
      ]);
      for (const card of cards) {
        expect(card.target.effective_from).toBe('2026-01-01');
      }

      if (profile === 'panel-timeout') {
        expect(body.weekly_trends.error?.timed_out).toBe(true);
      }
      if (profile === 'bad-params') {
        expect(body.notices.length).toBeGreaterThan(0);
      }
      if (profile === 'seeded-90d') {
        expect(body.triage_summary.data?.triaged_prs).toBe(3);
      }
    }

    expect(PROPOSED_TARGETS.first_try_test_rate?.effective_from).toBe('2026-01-01');
    expect(PROPOSED_TARGETS.pr_run_time_p50_ms?.effective_from).toBe('2026-01-01');
  });

  test('redirects /kpi/prs and /kpi/prs/ 301 -> /kpi/false-red preserving query params', async ({
    page,
    request,
  }) => {
    const query = `?repo=${encodeURIComponent(REPOS.MOBILE)}&window=90d`;
    for (const legacyPath of [ROUTES.KPI_PRS_LEGACY, `${ROUTES.KPI_PRS_LEGACY}/`]) {
      const redirectRes = await request.get(`${legacyPath}${query}`, {
        maxRedirects: 0,
      });
      expect(redirectRes.status()).toBe(301);
      expect(redirectRes.headers().location).toBe(`${ROUTES.KPI_FALSE_RED}${query}`);
    }

    const trailingNoQuery = await request.get(`${ROUTES.KPI_PRS_LEGACY}/`, {
      maxRedirects: 0,
    });
    expect(trailingNoQuery.status()).toBe(301);
    expect(trailingNoQuery.headers().location).toBe(ROUTES.KPI_FALSE_RED);

    await page.goto(`${ROUTES.KPI_PRS_LEGACY}${query}`);
    await expect(page).toHaveURL(new RegExp(`${ROUTES.KPI_FALSE_RED}\\?repo=`));
    await expect(page.getByRole('status')).toContainText('Looking for PR E2E?');
  });

  test('enforces ETag / If-None-Match 304, cross-endpoint allowlists, and profile/repo invariants', async ({
    request,
  }) => {
    const first = await request.get('/api/v1/kpi/overview');
    expect(first.status()).toBe(200);
    const etag = first.headers().etag;
    expect(etag).toBeTruthy();

    const cached = await request.get('/api/v1/kpi/overview', {
      headers: { 'if-none-match': etag ?? '' },
    });
    expect(cached.status()).toBe(304);

    const bad = await request.get(
      '/api/v1/kpi/flaky?window=999d&repo=unknown/repo&platform=blackberry&sort=bogus&state=invalid&limit=9999&cursor=corrupt',
    );
    expect(bad.status()).toBe(200);
    const badJson = (await bad.json()) as {
      filters: { window: string; platform: string };
      notices: string[];
      page: { items: unknown[] };
    };
    expect(badJson.filters.window).toBe('14d');
    expect(badJson.filters.platform).toBe('');
    expect(badJson.notices.length).toBeGreaterThanOrEqual(5);
    expect(badJson.page.items.length).toBeGreaterThan(0);

    // Cross-endpoint invalid state/sort must emit notices instead of silent fallback
    const crossFlaky = await request.get('/api/v1/kpi/flaky?state=dormant&sort=hits');
    expect(crossFlaky.status()).toBe(200);
    const crossFlakyJson = (await crossFlaky.json()) as {
      notices: string[];
      page: { items: unknown[] };
    };
    expect(crossFlakyJson.notices.length).toBeGreaterThanOrEqual(2);
    expect(crossFlakyJson.notices.some((n) => n.includes('dormant'))).toBe(true);
    expect(crossFlakyJson.notices.some((n) => n.includes('hits'))).toBe(true);
    expect(crossFlakyJson.page.items.length).toBeGreaterThan(0);

    const crossFailures = await request.get('/api/v1/kpi/failures?state=ongoing&sort=impact');
    expect(crossFailures.status()).toBe(200);
    const crossFailuresJson = (await crossFailures.json()) as {
      notices: string[];
      page: { items: unknown[] };
    };
    expect(crossFailuresJson.notices.length).toBeGreaterThanOrEqual(2);
    expect(crossFailuresJson.notices.some((n) => n.includes('ongoing'))).toBe(true);
    expect(crossFailuresJson.notices.some((n) => n.includes('impact'))).toBe(true);
    expect(crossFailuresJson.page.items.length).toBeGreaterThan(0);

    if (USES_MOCK_SERVER) {
      // empty-db repo drilldown must report sample_size === 0
      const emptyRepo = await request.get(`/api/v1/kpi/repos/${REPOS.MOBILE}`, {
        headers: { 'x-tsio-fixture-profile': 'empty-db' },
      });
      expect(emptyRepo.status()).toBe(200);
      const emptyRepoJson = (await emptyRepo.json()) as {
        sample_size: number;
        lanes: { data: { items: unknown[] } };
      };
      expect(emptyRepoJson.sample_size).toBe(0);
      expect(emptyRepoJson.lanes.data.items).toEqual([]);

      // single-run main-pass failure_share_by_repo must reflect the 1 failed run (not hardcoded 0/9)
      const singleMain = await request.get('/api/v1/kpi/main-pass', {
        headers: { 'x-tsio-fixture-profile': 'single-run' },
      });
      expect(singleMain.status()).toBe(200);
      const singleMainJson = (await singleMain.json()) as {
        failure_share_by_repo: {
          data: Array<{ repository: string; count: number; total: number }>;
        };
        failed_runs: { data: Array<{ repository: string }> };
      };
      expect(singleMainJson.failure_share_by_repo.data).toHaveLength(1);
      expect(singleMainJson.failure_share_by_repo.data[0]?.repository).toBe(REPOS.WEB_SERVER);
      expect(singleMainJson.failure_share_by_repo.data[0]?.count).toBe(1);
      expect(singleMainJson.failure_share_by_repo.data[0]?.total).toBe(1);
      expect(singleMainJson.failed_runs.data).toHaveLength(1);
    }

    // repo-filtered main-pass failed_runs must only include that repo
    const desktopMain = await request.get(
      `/api/v1/kpi/main-pass?repo=${encodeURIComponent(REPOS.DESKTOP)}`,
    );
    expect(desktopMain.status()).toBe(200);
    const desktopMainJson = (await desktopMain.json()) as {
      failed_runs: { data: Array<{ repository: string; report_group_id: string }> };
      lanes: { data: { items: Array<{ repository: string; lane: string }> } };
    };
    expect(desktopMainJson.failed_runs.data.length).toBeGreaterThan(0);
    for (const run of desktopMainJson.failed_runs.data) {
      expect(run.repository).toBe(REPOS.DESKTOP);
      expect(run.report_group_id).not.toBe(SEEDED_IDS.REPORT_GROUPS.SINGLE_RUN);
    }
    for (const lane of desktopMainJson.lanes.data.items) {
      expect(lane.repository).toBe(REPOS.DESKTOP);
    }
  });

  test('isolates panel-timeout errors while sibling panels succeed', async ({
    page,
    e2eMode,
    useProfile,
    gotoKpi,
  }) => {
    test.skip(e2eMode !== 'mock', 'Profile switching requires mock mode');
    await useProfile('panel-timeout');
    await gotoKpi(`${ROUTES.KPI_OVERVIEW}?__profile=panel-timeout`);
    if (HAS_REAL_SPA) {
      await expect(
        page.getByRole('alert').filter({ hasText: 'Weekly KPI Trends: Section query timed out' }),
      ).toBeVisible();
      await expect(page.locator('main article.kpi-card')).toHaveCount(5);
    } else {
      await expect(page.locator('[data-panel="weekly_trends"]')).toContainText('Panel timeout');
      await expect(page.locator('#cards a.panel')).toHaveCount(5);
    }
  });

  test('supports seeded-90d keyset pagination, entity details, triage parity, and /reports/grouped filters', async ({
    request,
  }) => {
    const flakyPage1 = await request.get('/api/v1/kpi/flaky?limit=25');
    expect(flakyPage1.status()).toBe(200);
    const flaky1Json = (await flakyPage1.json()) as {
      page: { items: unknown[]; has_next: boolean; next_cursor: string | null };
    };
    expect(flaky1Json.page.items.length).toBe(25);
    expect(flaky1Json.page.has_next).toBe(true);
    expect(flaky1Json.page.next_cursor).toBeTruthy();

    const flakyPage2 = await request.get(
      `/api/v1/kpi/flaky?limit=25&cursor=${flaky1Json.page.next_cursor}`,
    );
    expect(flakyPage2.status()).toBe(200);
    const flaky2Json = (await flakyPage2.json()) as {
      page: { items: unknown[]; has_next: boolean };
    };
    expect(flaky2Json.page.items.length).toBeGreaterThanOrEqual(5);
    expect(flaky2Json.page.has_next).toBe(false);

    const testDetail = await request.get(`/api/v1/kpi/tests/${SEEDED_IDS.TESTS.FLAKY_ONGOING}`);
    expect(testDetail.status()).toBe(200);
    const testJson = (await testDetail.json()) as { run_history: unknown[] };
    expect(testJson.run_history.length).toBe(30);

    const triageIndex = await request.get('/api/v1/kpi/triage');
    expect(triageIndex.status()).toBe(200);
    const triageIndexJson = (await triageIndex.json()) as {
      summary: { triaged_prs: number };
    };
    expect(triageIndexJson.summary.triaged_prs).toBe(3);

    const triageDetail = await request.get(
      `/api/v1/kpi/triage/${SEEDED_IDS.REPORT_GROUPS.CONFLICT_PR_40217_A}`,
    );
    expect(triageDetail.status()).toBe(200);

    const failureDetail = await request.get(
      `/api/v1/kpi/failures/${SEEDED_IDS.SIGNATURES.INTERACTIVE_DIALOG_1}`,
    );
    expect(failureDetail.status()).toBe(200);

    const reportsFiltered = await request.get(
      '/api/v1/reports/grouped?event=pr&status=failed&cause=flaky_rerun',
    );
    expect(reportsFiltered.status()).toBe(200);
    const reportsJson = (await reportsFiltered.json()) as {
      groups: Array<{ runs: Array<{ gh_pr_number?: number; stage?: string }> }>;
    };
    const flatRuns = reportsJson.groups.flatMap((g) => g.runs);
    expect(flatRuns.length).toBe(1);
    expect(flatRuns[0]?.gh_pr_number).toBe(SEEDED_IDS.PR_NUMBERS.FALSE_RED_RERUN);
    expect(flatRuns[0]?.stage).toBe('pr');
  });

  test('verifies zero overflow, zero overlap, and theme toggle across desktop/tablet/mobile', async ({
    page,
    useProfile,
    gotoKpi,
  }) => {
    await useProfile('seeded-90d');
    const matrix = [
      { name: 'desktop', viewport: VIEWPORTS.desktop },
      { name: 'tablet', viewport: VIEWPORTS.tablet },
      { name: 'mobile', viewport: VIEWPORTS.mobile },
    ] as const;

    for (const { viewport } of matrix) {
      await page.setViewportSize(viewport);
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      if (HAS_REAL_SPA) {
        await expect(page.locator('[data-testid="data-freshness"]')).toBeVisible();
        await expect(page.locator('main article.kpi-card')).toHaveCount(5);
        expect(await page.locator('main a[href^="/kpi/"]').count()).toBeGreaterThanOrEqual(5);
      } else {
        await expect(page.locator('#cards a.panel')).toHaveCount(5);
      }

      for (const theme of ['light', 'dark'] as const) {
        await toggleTheme(page, theme);
        await assertNoHorizontalOverflow(page);
        await assertNoElementOverlap(page);
      }
    }
  });

  test('detects overlapping <main> buttons and left-clipped <a href> while allowing scroll-container tables', async ({
    page,
  }) => {
    await page.setViewportSize(VIEWPORTS.mobile);

    // 1. Overlapping <button> controls inside <main> must fail
    await page.setContent(`
      <!doctype html>
      <html><body>
        <main style="position:relative;height:200px">
          <button type="button" style="position:absolute;left:16px;top:16px;width:140px;height:40px">Filter A</button>
          <button type="button" style="position:absolute;left:40px;top:20px;width:140px;height:40px">Filter B</button>
        </main>
      </body></html>
    `);
    await expect(assertNoElementOverlap(page)).rejects.toThrow(/Element overlap detected/);

    // 2. Left-clipped <a href> inside <main> must fail
    await page.setContent(`
      <!doctype html>
      <html><body style="margin:0">
        <main>
          <a href="/kpi" style="position:relative;left:-40px;display:inline-block;width:120px;height:32px">Clipped link</a>
        </main>
      </body></html>
    `);
    await expect(assertNoElementOverlap(page)).rejects.toThrow(/Viewport clipping detected/);

    // 3. Wide table inside an overflow-x:auto wrapper on 390px mobile must pass cleanly
    await page.setContent(`
      <!doctype html>
      <html><body style="margin:0;padding:12px">
        <main>
          <div style="overflow-x:auto;width:100%">
            <table style="width:720px;border-collapse:collapse">
              <thead><tr><th>Repo</th><th>Main pass</th><th>False red</th><th>Flaky</th></tr></thead>
              <tbody><tr><td><a href="/kpi">Web &amp; Server</a></td><td>100%</td><td>0%</td><td>0.9%</td></tr></tbody>
            </table>
          </div>
        </main>
      </body></html>
    `);
    await assertNoHorizontalOverflow(page);
    await assertNoElementOverlap(page);
  });
});
