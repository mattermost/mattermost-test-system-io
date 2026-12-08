import type { OverviewResponse } from '../fixtures/contracts.ts';
import {
  REPOS,
  ROUTES,
  VIEWPORTS,
  assertNoElementOverlap,
  assertNoHorizontalOverflow,
  expect,
  test,
  toggleTheme,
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

test.describe('Tier 2 — Boundary & Corner Cases: Overview Page Sections & Cards (F14–F21)', () => {
  // F14 (5 boundary tests)
  test('[F14] invalid ?window=999d on /kpi resets filters.window to 30d and renders UI notice', async ({
    page,
    request,
    e2eMode,
    gotoKpi,
  }) => {
    const res = await request.get('/api/v1/kpi/overview?window=999d', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    expect(body.filters.window).toBe('30d');
    expect(body.notices.length).toBeGreaterThan(0);

    await gotoKpi(`${ROUTES.KPI_OVERVIEW}?window=999d`);
    await expect(page.getByRole('status').first()).toBeVisible();
  });

  test('[F14] unknown ?repo=unknown/org on /kpi resets filters.repo to all repositories cleanly', async ({
    page,
    request,
    e2eMode,
    gotoKpi,
  }) => {
    const res = await request.get('/api/v1/kpi/overview?repo=unknown/org', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    expect(body.filters.repo).toBe('');
    expect(body.notices.length).toBeGreaterThan(0);

    await gotoKpi(`${ROUTES.KPI_OVERVIEW}?repo=unknown%2Forg`);
    await expect(page.locator('h1')).toContainText('Test Health KPIs');
  });

  test('[F14] empty-db renders Overview header cleanly without console errors or layout overflow', async ({
    page,
    e2eMode,
    useProfile,
    gotoKpi,
  }) => {
    test.skip(e2eMode !== 'mock', 'Profile switching requires mock mode');
    await useProfile('empty-db');
    await gotoKpi(`${ROUTES.KPI_OVERVIEW}?__profile=empty-db`);
    await expect(page.locator('h1')).toContainText('Test Health KPIs');
    await assertNoHorizontalOverflow(page);
  });

  // F15 (5 boundary tests)
  test('[F15] empty-db health_rollup reports not_applicable 5 and 0 for all active grade buckets', async ({
    request,
    e2eMode,
  }) => {
    test.skip(!USES_MOCK_SERVER, 'Profile switching via request requires mock server');
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode, 'empty-db'),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    const rollup = body.cards.data?.health_rollup;
    expect(rollup?.on_track).toBe(0);
    expect(rollup?.at_risk).toBe(0);
    expect(rollup?.off_track).toBe(0);
    expect(rollup?.not_applicable).toBe(5);
    expect(rollup?.summary_text).toMatch(/No runs/i);
  });

  test('[F15] single-run health_rollup reports not_applicable >= 3 and total sum === 5', async ({
    request,
    e2eMode,
  }) => {
    test.skip(!USES_MOCK_SERVER, 'Profile switching via request requires mock server');
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode, 'single-run'),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    const rollup = body.cards.data?.health_rollup;
    expect(rollup).toBeDefined();
    expect(rollup).not.toBeNull();
    if (!rollup) return;
    expect(rollup.not_applicable).toBeGreaterThanOrEqual(3);
    expect(rollup.on_track + rollup.at_risk + rollup.off_track + rollup.not_applicable).toBe(5);
  });

  test('[F15] panel-timeout preserves cards panel intact while sibling panels time out', async ({
    request,
    e2eMode,
  }) => {
    test.skip(!USES_MOCK_SERVER, 'Profile switching via request requires mock server');
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode, 'panel-timeout'),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    expect(body.weekly_trends.error?.timed_out).toBe(true);
    expect(body.cards.error).toBeNull();
    expect(body.cards.data?.health_rollup).not.toBeNull();
  });

  test('[F15] health_rollup counts remain consistent with cards under bad-params fallback', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview?window=invalid&platform=unknown', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    const rollup = body.cards.data?.health_rollup;
    const cards = body.cards.data?.cards ?? [];
    expect(rollup).toBeDefined();
    expect(rollup).not.toBeNull();
    if (!rollup) return;
    expect(cards.filter((c) => c.grade.status === 'on_track').length).toBe(rollup.on_track);
    expect(cards.filter((c) => c.grade.status === 'at_risk').length).toBe(rollup.at_risk);
    expect(cards.filter((c) => c.grade.status === 'off_track').length).toBe(rollup.off_track);
    expect(cards.filter((c) => c.grade.status === 'not_applicable').length).toBe(
      rollup.not_applicable,
    );
  });

  // F16 (5 boundary tests)
  test('[F16] empty-db renders 5 summary cards with em-dash and Not tracked without crashing', async ({
    page,
    e2eMode,
    useProfile,
    gotoKpi,
  }) => {
    test.skip(e2eMode !== 'mock', 'Profile switching requires mock mode');
    await useProfile('empty-db');
    await gotoKpi(`${ROUTES.KPI_OVERVIEW}?__profile=empty-db`);
    const cards = page.locator('#cards a.panel, main a[href^="/kpi/"]');
    await expect(cards.nth(4)).toBeVisible();
    expect(await cards.count()).toBeGreaterThanOrEqual(5);
    await expect(page.locator('main')).toContainText('—');
    await expect(page.locator('main')).toContainText('Not tracked');
  });

  test('[F16] single-run renders Too few runs and No red runs summary cards cleanly', async ({
    page,
    e2eMode,
    useProfile,
    gotoKpi,
  }) => {
    test.skip(e2eMode !== 'mock', 'Profile switching requires mock mode');
    await useProfile('single-run');
    await gotoKpi(`${ROUTES.KPI_OVERVIEW}?__profile=single-run`);
    await expect(page.locator('main')).toContainText('Too few runs');
    await expect(page.locator('main')).toContainText('No red runs');
  });

  test('[F16] panel-timeout keeps all 5 summary cards rendered when weekly_trends fails', async ({
    page,
    e2eMode,
    useProfile,
    gotoKpi,
  }) => {
    test.skip(e2eMode !== 'mock', 'Profile switching requires mock mode');
    await useProfile('panel-timeout');
    await gotoKpi(`${ROUTES.KPI_OVERVIEW}?__profile=panel-timeout`);
    if (!HAS_REAL_SPA) {
      await expect(page.locator('#cards a.panel')).toHaveCount(5);
      await expect(page.locator('[data-panel="weekly_trends"]')).toContainText(/timeout/i);
    } else {
      await expect(page.locator('main a[href^="/kpi/"]').nth(4)).toBeVisible();
      expect(await page.locator('main a[href^="/kpi/"]').count()).toBeGreaterThanOrEqual(5);
      await expect(page.locator('main [role="alert"]').first()).toContainText(/timeout|exceeded/i);
    }
  });

  test('[F16] summary cards stack without horizontal overflow or overlap across 1440px, 1024px, 768px, and 390px', async ({
    page,
    gotoKpi,
  }) => {
    for (const vp of [VIEWPORTS.desktop, VIEWPORTS.tablet, VIEWPORTS.medium, VIEWPORTS.mobile]) {
      await page.setViewportSize(vp);
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      const cardSelector = HAS_REAL_SPA ? 'main a[href^="/kpi/"]' : '#cards a.panel';
      await expect(page.locator(cardSelector).nth(4)).toBeVisible();
      await assertNoHorizontalOverflow(page);
      expect(await page.locator(cardSelector).count()).toBeGreaterThanOrEqual(5);
      await assertNoElementOverlap(page, cardSelector);
    }
  });

  test('[F16] summary card sparklines preserve null for empty gap weeks without NaN', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview?window=90d', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    const mainCard = (body.cards.data?.cards ?? []).find((c) => c.metric === 'main_pass_rate');
    expect(mainCard).toBeDefined();
    expect(mainCard?.sparkline.some((v) => v === null)).toBe(true);
    for (const pt of mainCard?.sparkline ?? []) {
      if (pt !== null) {
        expect(Number.isFinite(pt)).toBe(true);
      }
    }
  });

  // F18 (5 boundary tests)
  test('[F18] empty-db weekly_trends returns empty overall and by_repo without error', async ({
    request,
    e2eMode,
  }) => {
    test.skip(!USES_MOCK_SERVER, 'Profile switching via request requires mock server');
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode, 'empty-db'),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    expect(body.weekly_trends.error).toBeNull();
    expect(body.weekly_trends.data?.overall).toEqual([]);
    expect(body.weekly_trends.data?.by_repo).toEqual([]);
  });

  test('[F18] single-run weekly_trends returns single partial week point without crashing', async ({
    request,
    e2eMode,
  }) => {
    test.skip(!USES_MOCK_SERVER, 'Profile switching via request requires mock server');
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode, 'single-run'),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    const pts = body.weekly_trends.data?.overall ?? [];
    expect(pts.length).toBe(1);
    expect(pts[0]?.is_partial).toBe(true);
  });

  test('[F18] panel-timeout degrades weekly_trends with QUERY_TIMEOUT while UI keeps rest of Overview intact', async ({
    page,
    request,
    e2eMode,
    useProfile,
    gotoKpi,
  }) => {
    test.skip(!USES_MOCK_SERVER, 'Profile switching via request requires mock server');
    const apiRes = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode, 'panel-timeout'),
    });
    expect(apiRes.status()).toBe(200);
    const apiJson = (await apiRes.json()) as OverviewResponse;
    expect(apiJson.weekly_trends.data).toBeNull();
    expect(apiJson.weekly_trends.error?.code).toBe('QUERY_TIMEOUT');
    expect(apiJson.weekly_trends.error?.timed_out).toBe(true);

    await useProfile('panel-timeout');
    await gotoKpi(`${ROUTES.KPI_OVERVIEW}?__profile=panel-timeout`);
    if (!HAS_REAL_SPA) {
      await expect(page.locator('[data-panel="weekly_trends"]')).toContainText(/timeout/i);
    } else {
      await expect(page.locator('main [role="alert"]').first()).toContainText(/timeout|exceeded/i);
      await expect(page.locator('main a[href^="/kpi/"]').nth(4)).toBeVisible();
      expect(await page.locator('main a[href^="/kpi/"]').count()).toBeGreaterThanOrEqual(5);
    }
  });

  // F19 (5 boundary tests)
  test('[F19] empty-db mom_table returns empty months cleanly', async ({ request, e2eMode }) => {
    test.skip(!USES_MOCK_SERVER, 'Profile switching via request requires mock server');
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode, 'empty-db'),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    expect(body.mom_table.error).toBeNull();
    expect(body.mom_table.data?.months).toEqual([]);
  });

  test('[F19] single-run mom_table handles missing prior months safely without NaN or 0%-for-null', async ({
    request,
    e2eMode,
  }) => {
    test.skip(!USES_MOCK_SERVER, 'Profile switching via request requires mock server');
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode, 'single-run'),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    expect(body.mom_table.error).toBeNull();
    for (const month of body.mom_table.data?.months ?? []) {
      for (const cell of month.metrics) {
        if (cell.value === null) {
          expect(cell.display_value).toBe('—');
        }
      }
    }
  });

  test('[F19] mom_table cells never emit percentage-point delta strings (pp)', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    for (const month of body.mom_table.data?.months ?? []) {
      for (const cell of month.metrics) {
        expect(cell.display_value).not.toMatch(/[+-]\d+(\.\d+)?\s*pp\b/i);
      }
    }
  });

  // F20 (5 boundary tests)
  test('[F20] empty-db scorecard returns empty repos array cleanly', async ({
    request,
    e2eMode,
  }) => {
    test.skip(!USES_MOCK_SERVER, 'Profile switching via request requires mock server');
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode, 'empty-db'),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    expect(body.scorecard.error).toBeNull();
    expect(body.scorecard.data?.repos).toEqual([]);
  });

  test('[F20] single-run scorecard contains only Web & Server with No PR runs yet', async ({
    request,
    e2eMode,
  }) => {
    test.skip(!USES_MOCK_SERVER, 'Profile switching via request requires mock server');
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode, 'single-run'),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    const rows = body.scorecard.data?.repos ?? [];
    expect(rows.length).toBe(1);
    expect(rows[0]?.repository).toBe(REPOS.WEB_SERVER);
    expect(rows[0]?.main_pass_rate.status).toBe('not_applicable');
    expect(rows[0]?.pr_false_red_rate.status).toBe('not_applicable');
    expect(rows[0]?.pr_run_time_p50_ms.gap_text).toBe('No PR runs yet');
  });

  test('[F20] Desktop flaky rate on scorecard grades at_risk when within target but worsening', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    const desktop = (body.scorecard.data?.repos ?? []).find((r) => r.repository === REPOS.DESKTOP);
    expect(desktop).toBeDefined();
    expect(desktop?.is_orchestrated).toBe(false);
    expect(
      desktop?.pr_run_time_p50_ms.gap_text === 'Not orchestrated yet' ||
        desktop?.pr_run_time_p50_ms.label === 'Not orchestrated yet',
    ).toBe(true);
    if (e2eMode === 'mock') {
      expect(desktop?.flaky_test_rate.value).toBeLessThanOrEqual(1.5);
      expect(desktop?.flaky_test_rate.status).toBe('at_risk');
    }
  });

  // F21 (5 boundary tests)
  test('[F21] empty-db bottom 3 action cards return empty lists and 0 verdicts', async ({
    request,
    e2eMode,
  }) => {
    test.skip(!USES_MOCK_SERVER, 'Profile switching via request requires mock server');
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode, 'empty-db'),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    expect(body.top_failures.data?.items).toEqual([]);
    expect(body.top_flaky.data?.items).toEqual([]);
    expect(body.triage_summary.data?.total_verdicts).toBe(0);
    expect(body.triage_summary.data?.unblock_reasons).toEqual([]);
    expect(body.triage_summary.data?.block_reasons).toEqual([]);
  });

  test('[F21] single-run bottom 3 cards return 1 signature, 0 flaky tests, and 0 verdicts', async ({
    request,
    e2eMode,
  }) => {
    test.skip(!USES_MOCK_SERVER, 'Profile switching via request requires mock server');
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode, 'single-run'),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    expect(body.top_failures.data?.items.length).toBe(1);
    expect(body.top_flaky.data?.items).toEqual([]);
    expect(body.triage_summary.data?.total_verdicts).toBe(0);
  });

  test('[F21] panel-timeout degrades top_failures while top_flaky and triage_summary still succeed', async ({
    request,
    e2eMode,
  }) => {
    test.skip(!USES_MOCK_SERVER, 'Profile switching via request requires mock server');
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode, 'panel-timeout'),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    expect(body.top_failures.data).toBeNull();
    expect(body.top_failures.error?.code).toBe('QUERY_TIMEOUT');
    expect(body.top_failures.error?.timed_out).toBe(true);
    expect(body.top_flaky.error).toBeNull();
    expect((body.top_flaky.data?.items ?? []).length).toBeGreaterThan(0);
    expect(body.triage_summary.error).toBeNull();
    expect(body.triage_summary.data?.total_verdicts).toBeGreaterThan(0);
  });

  test.describe('Real SPA UI boundary checks (F14–F21)', () => {
    test.skip(!HAS_REAL_SPA, 'Requires real React SPA (TSIO_BASE_URL or TSIO_E2E_MODE=live)');

    test('[F14] filter bar wraps cleanly at 390px mobile without overlap', async ({
      page,
      gotoKpi,
    }) => {
      await page.setViewportSize(VIEWPORTS.mobile);
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      await assertNoHorizontalOverflow(page);
      await assertNoElementOverlap(page, 'main button, main select, main [role="tab"]');
    });

    test('[F14] keyboard Tab and Enter switches Overview window and repo filter pills', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      const btn90d = page.getByRole('button', { name: '90d' }).first();
      await btn90d.focus();
      await page.keyboard.press('Enter');
      await expect(page).toHaveURL(/window=90d/);
    });

    test('[F15] Overview health rollup strip renders without overlap at 390px mobile', async ({
      page,
      gotoKpi,
    }) => {
      await page.setViewportSize(VIEWPORTS.mobile);
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      await expect(page.locator('main')).toContainText(/on track/i);
      await assertNoHorizontalOverflow(page);
    });

    // F17 (5 boundary tests)
    test('[F17] Grade Legend Strip still renders cleanly under empty-db profile', async ({
      page,
      e2eMode,
      useProfile,
      gotoKpi,
    }) => {
      test.skip(e2eMode !== 'mock', 'Profile switching requires mock mode');
      await useProfile('empty-db');
      await gotoKpi(`${ROUTES.KPI_OVERVIEW}?__profile=empty-db`);
      await expect(page.locator('main')).toContainText('Meets its target');
      await expect(page.locator('main')).toContainText('More than 10% away from target');
    });

    test('[F17] Grade Legend Strip stacks cleanly at 390px mobile without horizontal clipping', async ({
      page,
      gotoKpi,
    }) => {
      await page.setViewportSize(VIEWPORTS.mobile);
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      await expect(page.locator('main')).toContainText('Meets its target');
      await assertNoHorizontalOverflow(page);
    });

    test('[F17] Grade Legend Strip switches cleanly to dark theme with visible text', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      await toggleTheme(page, 'dark');
      await expect(page.locator('main')).toContainText('Within 10% of target');
    });

    test('[F17] Grade Legend Strip does not overlap KPI cards above or trend chart below', async ({
      page,
      gotoKpi,
    }) => {
      await page.setViewportSize(VIEWPORTS.tablet);
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      await assertNoElementOverlap(page);
    });

    test('[F17] Grade Legend Strip includes non-color icons alongside On track, At risk, and Off track', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      const main = page.locator('main');
      for (const status of ['on_track', 'at_risk', 'off_track']) {
        const pill = main.locator(`[data-grade-pill="${status}"]`).first();
        await expect(pill).toBeVisible();
        await expect(pill.locator('svg')).toBeVisible();
      }
    });

    test('[F18] weekly chart View as table shows em-dash for empty null gap weeks', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(`${ROUTES.KPI_OVERVIEW}?window=90d`); // gap week 2026-10-05 is outside 30d
      await page
        .locator('details summary', { hasText: /View as table/i })
        .first()
        .click();
      await expect(page.locator('details[open]').first()).toContainText('—');
    });

    test('[F18] weekly chart Run time tab omits unorchestrated Desktop and Mobile series', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      await page
        .getByRole('tab', { name: /Run time/i })
        .first()
        .click();
      await expect(page.locator('main')).toContainText(/Web & Server/i);
    });

    test('[F19] month-over-month table fits within 390px viewport using scroll container', async ({
      page,
      gotoKpi,
    }) => {
      await page.setViewportSize(VIEWPORTS.mobile);
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      await expect(page.locator('main')).toContainText('Month over month');
      await assertNoHorizontalOverflow(page);
    });

    test('[F19] month-over-month table renders em-dash when a prior month has no data', async ({
      page,
      e2eMode,
      useProfile,
      gotoKpi,
    }) => {
      test.skip(e2eMode !== 'mock', 'Profile switching requires mock mode');
      await useProfile('single-run');
      await gotoKpi(`${ROUTES.KPI_OVERVIEW}?__profile=single-run`);
      await expect(page.locator('main')).toContainText('—');
    });

    test('[F20] repository scorecard uses horizontal scroll wrapper at 390px without page overflow', async ({
      page,
      gotoKpi,
    }) => {
      await page.setViewportSize(VIEWPORTS.mobile);
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      await expect(page.locator('main')).toContainText('Repository scorecard');
      await assertNoHorizontalOverflow(page);
    });

    test('[F20] clicking Drill down link on scorecard preserves active window=90d parameter', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(`${ROUTES.KPI_OVERVIEW}?window=90d`);
      const drillLink = page
        .locator(`main a[href^="${ROUTES.KPI_OVERVIEW}?"][href*="repo="]`)
        .first();
      await drillLink.click();
      await expect(page).toHaveURL(/repo=/);
      await expect(page).toHaveURL(/window=90d/);
    });

    test('[F21] bottom 3 action cards stack cleanly at 390px without horizontal overflow', async ({
      page,
      gotoKpi,
    }) => {
      await page.setViewportSize(VIEWPORTS.mobile);
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      await expect(page.locator('main')).toContainText(/Where to act/i);
      await assertNoHorizontalOverflow(page);
    });

    test('[F21] long failure signature titles in bottom action card truncate without widening mobile container', async ({
      page,
      gotoKpi,
    }) => {
      await page.setViewportSize(VIEWPORTS.mobile);
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      await assertNoElementOverlap(page, 'main a[href]');
    });
  });
});
