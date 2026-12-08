import type { OverviewResponse } from '../fixtures/contracts.ts';
import {
  REPO_LABELS,
  REPOS,
  ROUTES,
  expect,
  test,
  type FixtureProfile,
  HAS_REAL_SPA,
} from '../fixtures/kpi_harness.ts';

function profileHeaders(
  e2eMode: 'mock' | 'live',
  profile: FixtureProfile = 'seeded-90d',
): Record<string, string> | undefined {
  return e2eMode === 'mock' ? { 'x-tsio-fixture-profile': profile } : undefined;
}

test.describe('Tier 1 — Overview Page Sections & Cards (F14–F21)', () => {
  // F14
  test('[F14] /kpi overview renders Test Health KPIs H1 heading', async ({ page, gotoKpi }) => {
    await gotoKpi(ROUTES.KPI_OVERVIEW);
    await expect(page.locator('h1')).toContainText('Test Health KPIs');
  });

  // F15
  test('[F15] overview health_rollup returns period_label and non-empty summary_text', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    expect(body.cards.error).toBeNull();
    expect(body.cards.data?.health_rollup.period_label.trim().length).toBeGreaterThan(0);
    expect(body.cards.data?.health_rollup.summary_text.trim().length).toBeGreaterThan(0);
  });

  test('[F15] health_rollup grade counts sum exactly to 5 KPIs', async ({ request, e2eMode }) => {
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    const rollup = body.cards.data?.health_rollup;
    expect(rollup).toBeDefined();
    expect(rollup).not.toBeNull();
    if (!rollup) return;
    const total = rollup.on_track + rollup.at_risk + rollup.off_track + rollup.not_applicable;
    expect(total).toBe(5);
  });

  test('[F15] health_rollup counts match the grades of the 5 summary cards', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    const rollup = body.cards.data?.health_rollup;
    const cards = body.cards.data?.cards ?? [];
    expect(rollup).toBeDefined();
    expect(rollup).not.toBeNull();
    expect(cards.length).toBe(5);
    if (!rollup) return;
    expect(cards.filter((c) => c.grade.status === 'on_track').length).toBe(rollup.on_track);
    expect(cards.filter((c) => c.grade.status === 'at_risk').length).toBe(rollup.at_risk);
    expect(cards.filter((c) => c.grade.status === 'off_track').length).toBe(rollup.off_track);
    expect(cards.filter((c) => c.grade.status === 'not_applicable').length).toBe(
      rollup.not_applicable,
    );
  });

  test('[F15] cards panel succeeds independently with error null', async ({ request, e2eMode }) => {
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    expect(body.cards.error).toBeNull();
    expect(body.cards.data).not.toBeNull();
  });

  // F16
  test('[F16] overview API returns all 5 graded KPI summary cards in canonical order', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    const cards = body.cards.data?.cards ?? [];
    expect(cards.map((c) => c.metric)).toEqual([
      'main_pass_rate',
      'first_try_test_rate',
      'pr_false_red_rate',
      'flaky_test_rate',
      'pr_run_time_p50_ms',
    ]);
  });

  test('[F16] overview UI renders 5 clickable KPI summary card links', async ({
    page,
    gotoKpi,
  }) => {
    await gotoKpi(ROUTES.KPI_OVERVIEW);
    const expectedRoutes = [
      ROUTES.KPI_MAIN_PASS,
      ROUTES.KPI_FIRST_TRY,
      ROUTES.KPI_FALSE_RED,
      ROUTES.KPI_FLAKY,
      ROUTES.KPI_RUN_TIME,
    ];
    for (const route of expectedRoutes) {
      await expect(page.locator(`main a[href^="${route}"]`).first()).toBeVisible();
    }
  });

  test('[F16] each summary card includes a 13-point sparkline array', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    for (const card of body.cards.data?.cards ?? []) {
      expect(Array.isArray(card.sparkline)).toBe(true);
      expect(card.sparkline.length).toBe(13);
      for (const pt of card.sparkline) {
        if (pt !== null) {
          expect(Number.isFinite(pt)).toBe(true);
        }
      }
    }
  });

  test('[F16] each summary card links to its canonical detail route', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    const hrefs = (body.cards.data?.cards ?? []).map((c) => c.href);
    expect(hrefs).toEqual([
      ROUTES.KPI_MAIN_PASS,
      ROUTES.KPI_FIRST_TRY,
      ROUTES.KPI_FALSE_RED,
      ROUTES.KPI_FLAKY,
      ROUTES.KPI_RUN_TIME,
    ]);
  });

  // F18
  test('[F18] overview weekly_trends provides series for all 5 KPI metrics', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    expect(body.weekly_trends.error).toBeNull();
    const overall = body.weekly_trends.data?.overall ?? [];
    expect(overall.length).toBeGreaterThan(0);
    expect(overall.some((pt) => pt.main_pass_rate !== null)).toBe(true);
    expect(overall.some((pt) => pt.first_try_test_rate !== null)).toBe(true);
    expect(overall.some((pt) => pt.pr_false_red_rate !== null)).toBe(true);
    expect(overall.some((pt) => pt.flaky_test_rate !== null)).toBe(true);
    expect(overall.some((pt) => pt.e2e_p50_ms !== null)).toBe(true);
  });

  test('[F18] overview weekly_trends panel loads cleanly in UI', async ({ page, gotoKpi }) => {
    await gotoKpi(ROUTES.KPI_OVERVIEW);
    if (!HAS_REAL_SPA) {
      await expect(page.locator('[data-panel="weekly_trends"]')).toBeVisible();
    } else {
      await expect(
        page
          .locator('main')
          .getByText(/weekly trend/i)
          .first(),
      ).toBeVisible();
    }
  });

  // F19
  test('[F19] overview mom_table returns 3 monthly rows with all 5 KPI metrics', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    expect(body.mom_table.error).toBeNull();
    const months = body.mom_table.data?.months ?? [];
    expect(months.length).toBe(3);
    for (const month of months) {
      expect(month.metrics.length).toBe(5);
    }
  });

  test('[F19] mom_table has one month flagged is_current', async ({ request, e2eMode }) => {
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    const months = body.mom_table.data?.months ?? [];
    expect(months.length).toBe(3);
    expect(months.filter((m) => m.is_current).length).toBe(1);
  });

  test('[F19] overview cards and mom_table include target_label, comparison_text, direction_label, and grade.label', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    for (const card of body.cards.data?.cards ?? []) {
      expect(card.target_label.length).toBeGreaterThan(0);
      expect(card.comparison_text.length).toBeGreaterThan(0);
      expect(card.direction_label.length).toBeGreaterThan(0);
      expect(card.grade.label.length).toBeGreaterThan(0);
    }
    for (const month of body.mom_table.data?.months ?? []) {
      for (const cell of month.metrics) {
        expect(cell.display_value.length).toBeGreaterThan(0);
        expect(cell.grade.label.length).toBeGreaterThan(0);
      }
    }
  });

  // F20
  test('[F20] overview scorecard lists Desktop, Web & Server, and Mobile rows', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    const rows = body.scorecard.data?.repos ?? [];
    expect(rows.map((r) => r.repository).sort()).toEqual(
      [REPOS.DESKTOP, REPOS.WEB_SERVER, REPOS.MOBILE].sort(),
    );
    for (const row of rows) {
      expect(row.display_name).toBe(REPO_LABELS[row.repository]);
    }
  });

  test('[F20] Web & Server scorecard row reports orchestrated mode and non-null PR run time', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    const web = (body.scorecard.data?.repos ?? []).find((r) => r.repository === REPOS.WEB_SERVER);
    expect(web).toBeDefined();
    expect(web?.is_orchestrated).toBe(true);
    expect(web?.pr_run_time_p50_ms.value).not.toBeNull();
    expect(web?.pr_run_time_p50_ms.status).not.toBe('not_applicable');
  });

  test('[F20] Desktop and Mobile scorecard rows report unorchestrated and Not orchestrated yet', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    for (const slug of [REPOS.DESKTOP, REPOS.MOBILE]) {
      const row = (body.scorecard.data?.repos ?? []).find((r) => r.repository === slug);
      expect(row?.is_orchestrated).toBe(false);
      expect(row?.pr_run_time_p50_ms.value).toBeNull();
      expect(row?.pr_run_time_p50_ms.status).toBe('not_applicable');
      expect(row?.pr_run_time_p50_ms.gap_text).toBe('Not orchestrated yet');
    }
  });

  test('[F20] scorecard rows include Drill down hrefs pointing to /kpi?repo=...', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    for (const row of body.scorecard.data?.repos ?? []) {
      expect(row.href).toBe(`${ROUTES.KPI_OVERVIEW}?repo=${encodeURIComponent(row.repository)}`);
    }
  });

  // F21
  test('[F21] overview top_failures returns top failure patterns linking to /kpi/failures/{id}', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    const patterns = body.top_failures.data?.items ?? [];
    expect(patterns.length).toBeGreaterThan(0);
    for (const item of patterns) {
      expect(item.href).toBe(`${ROUTES.KPI_FAILURES}/${item.signature_id}`);
    }
  });

  test('[F21] overview top_flaky returns top flaky tests linking to /kpi/tests/{id}', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    const flaky = body.top_flaky.data?.items ?? [];
    expect(flaky.length).toBeGreaterThan(0);
    for (const item of flaky) {
      expect(item.href).toBe(`${ROUTES.KPI_TESTS}/${item.test_id}`);
    }
  });

  test('[F21] overview triage_summary returns triaged_prs, total_verdicts, unblocked_count, and blocked_count', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    const triage = body.triage_summary.data;
    expect(triage).toBeDefined();
    expect(triage).not.toBeNull();
    if (!triage) return;
    // Live runs expect TestKpiRedesignLiveServer (TSIO_KPI_LIVE_SERVER=1) seeded with seeded-90d.
    expect(triage.triaged_prs).toBe(3);
    expect(triage.total_verdicts).toBeGreaterThanOrEqual(4);
    expect(triage.unblocked_count + triage.blocked_count).toBeLessThanOrEqual(
      triage.total_verdicts,
    );
    expect(triage.unblock_reasons.length + triage.block_reasons.length).toBeGreaterThan(0);
  });

  test.describe('Real SPA UI checks (F14–F21)', () => {
    test.skip(!HAS_REAL_SPA, 'Requires real React SPA (TSIO_BASE_URL or TSIO_E2E_MODE=live)');

    test('[F14] overview header displays subtitle and Proposed target badge', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      await expect(page.locator('main')).toContainText(/Five KPIs, each graded against a target/i);
      await expect(page.locator('main')).toContainText(/Proposed target/i);
    });

    test('[F14] overview renders repository segmented control for All Repos, Desktop, Web & Server, Mobile', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      for (const label of ['All Repos', 'Desktop', 'Web & Server', 'Mobile']) {
        await expect(page.getByRole('button', { name: label }).first()).toBeVisible();
      }
    });

    test('[F14] overview renders window selector pills for 7d, 30d, 90d, and 6m', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      for (const win of ['7d', '30d', '90d', '6m']) {
        await expect(page.getByRole('button', { name: win, exact: true }).first()).toBeVisible();
      }
    });

    test('[F14] clicking a window or repo filter updates URL and reloads overview data', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      await expect(page.locator('[data-testid="data-freshness"]')).toBeVisible();
      await page.getByRole('button', { name: '90d', exact: true }).click();
      await expect(page).toHaveURL(/window=90d/);
      await page.getByRole('button', { name: 'Web & Server' }).click();
      await expect(page).toHaveURL(/repo=mattermost%2Fmattermost/);
    });

    test('[F15] overview UI renders health rollup strip with status counts and summary', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      await expect(page.locator('main')).toContainText(/on track/i);
      await expect(page.locator('main')).toContainText(/at risk|off track/i);
    });

    test('[F16] summary cards display target, gap text, period comparison, and sparkline SVG', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      const main = page.locator('main');
      await expect(main).toContainText('Target 95% or more');
      await expect(main).toContainText('Within target');
      await expect(main).toContainText('View details');
      expect(await main.locator('svg').count()).toBeGreaterThanOrEqual(5);
    });

    test('[F17] grade legend strip renders On track, At risk, and Off track boxes', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      const main = page.locator('main');
      await expect(main).toContainText('On track');
      await expect(main).toContainText('At risk');
      await expect(main).toContainText('Off track');
    });

    test('[F17] grade legend On track box explains Meets its target', async ({ page, gotoKpi }) => {
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      await expect(page.locator('main')).toContainText(/Meets its target/i);
    });

    test('[F17] grade legend At risk box explains 10% margin or worsening trend', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      await expect(page.locator('main')).toContainText(
        /Within 10% of target, or meets it but getting worse/i,
      );
    });

    test('[F17] grade legend Off track box explains More than 10% away from target', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      await expect(page.locator('main')).toContainText(/More than 10% away from target/i);
    });

    test('[F17] grade legend boxes pair status icons with labels', async ({ page, gotoKpi }) => {
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      const main = page.locator('main');
      for (const status of ['on_track', 'at_risk', 'off_track']) {
        const pill = main.locator(`[data-grade-pill="${status}"]`).first();
        await expect(pill).toBeVisible();
        await expect(pill.locator('svg')).toBeVisible();
      }
    });

    test('[F18] weekly trend chart renders metric switcher tabs and updates active series', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      for (const tabLabel of ['Main pass', 'First-try', 'False-red', 'Flaky rate', 'Run time']) {
        await expect(page.getByRole('tab', { name: tabLabel }).first()).toBeVisible();
      }
      await page.getByRole('tab', { name: 'Run time' }).first().click();
      await expect(page.locator('main')).toContainText(/PR run time|orchestrated/i);
    });

    test('[F18] weekly trend chart renders accessible SVG with aria-label and repo legend', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      const chartSvg = page.locator('svg[aria-label], [aria-label] svg').first();
      await expect(chartSvg).toBeVisible();
      await expect(page.locator('main')).toContainText('Desktop');
      await expect(page.locator('main')).toContainText('Web & Server');
      await expect(page.locator('main')).toContainText('Mobile');
    });

    test('[F18] weekly trend chart View as table details toggle reveals numeric table', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      const summary = page.locator('details summary', { hasText: /View as table/i }).first();
      await expect(summary).toBeVisible();
      await summary.click();
      await expect(page.locator('details[open] table').first()).toBeVisible();
    });

    test('[F19] overview UI renders Month over month table with Real values only subtitle', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      await expect(page.locator('main')).toContainText(/Month over month/i);
      await expect(page.locator('main')).toContainText(/Real values only, no point deltas/i);
    });

    test('[F19] Month over month table displays all 5 KPI row labels', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      const main = page.locator('main');
      for (const label of [
        'Main pass rate',
        'First-try tests',
        'PR false-red rate',
        'Flaky test rate',
        'PR run time (median)',
      ]) {
        await expect(main).toContainText(label);
      }
    });

    test('[F20] Repository scorecard UI renders rows and Drill down links navigate to repo view', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      await expect(page.locator('main')).toContainText('Repository scorecard');
      await expect(page.locator('main')).toContainText('Not orchestrated yet');
      const mobileDrill = page
        .locator(`main a[href*="${encodeURIComponent(REPOS.MOBILE)}"]`)
        .first();
      await mobileDrill.click();
      await expect(page).toHaveURL(/repo=mattermost%2Fmattermost-mobile/);
    });

    test('[F21] overview UI renders failure patterns and flaky tests action cards with footer links', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      await expect(page.locator('main')).toContainText(/Where to act: failure patterns/i);
      await expect(page.locator('main')).toContainText(/Where to act: flaky tests/i);
      await expect(page.locator(`main a[href="${ROUTES.KPI_FAILURES}"]`).first()).toBeVisible();
      await expect(page.locator(`main a[href="${ROUTES.KPI_FLAKY}"]`).first()).toBeVisible();
    });

    test('[F21] overview UI renders AI triage verdicts summary card linking to /kpi/triage', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      await expect(page.locator('main')).toContainText(/AI triage verdicts/i);
      await expect(page.locator(`main a[href="${ROUTES.KPI_TRIAGE}"]`).first()).toBeVisible();
    });
  });
});
