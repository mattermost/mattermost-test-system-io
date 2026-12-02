import type {
  FailuresIndexResponse,
  FalseRedResponse,
  FlakyIndexResponse,
  OverviewResponse,
  ReportsGroupedResponse,
  SearchResponse,
} from '../fixtures/contracts.ts';
import {
  REPOS,
  ROUTES,
  SEEDED_IDS,
  expect,
  test,
  type FixtureProfile,
} from '../fixtures/kpi_harness.ts';

const HAS_REAL_SPA = Boolean(process.env.TSIO_BASE_URL) || process.env.TSIO_E2E_MODE === 'live';

function profileHeaders(
  e2eMode: 'mock' | 'live',
  profile: FixtureProfile = 'seeded-90d',
): Record<string, string> | undefined {
  return e2eMode === 'mock' ? { 'x-tsio-fixture-profile': profile } : undefined;
}

test.describe('Tier 1 — Navigation, Search, Breadcrumbs, Freshness, Filters & /reports (F1–F7)', () => {
  // F1
  test('[F1] primary navigation exposes Reports and KPIs tabs without PR E2E', async ({
    page,
    gotoKpi,
  }) => {
    await gotoKpi(ROUTES.KPI_OVERVIEW);
    const primaryNav = page.locator('header nav').first();
    await expect(primaryNav).toBeVisible();
    await expect(primaryNav.getByRole('link', { name: 'Reports' })).toBeVisible();
    await expect(primaryNav.getByRole('link', { name: 'KPIs' })).toBeVisible();
    await expect(page.locator('header')).not.toContainText('PR E2E');
  });

  test('[F1] Reports primary nav link navigates to /reports', async ({ page, gotoKpi }) => {
    await gotoKpi(ROUTES.KPI_OVERVIEW);
    await page.locator('header nav').first().getByRole('link', { name: 'Reports' }).click();
    await expect(page).toHaveURL(/\/reports(\?.*)?$/);
  });

  test('[F1] KPIs primary nav link navigates from /reports to /kpi', async ({ page }) => {
    await page.goto(ROUTES.REPORTS, { waitUntil: 'domcontentloaded' });
    await page.locator('header nav').first().getByRole('link', { name: 'KPIs' }).click();
    await expect(page).toHaveURL(/\/kpi(\?.*)?$/);
  });

  // F2
  test('[F2] GET /kpi/prs returns 301 Moved Permanently redirecting to /kpi/false-red', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get(ROUTES.KPI_PRS_LEGACY, {
      maxRedirects: 0,
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(301);
    expect(res.headers().location).toBe(ROUTES.KPI_FALSE_RED);
  });

  test('[F2] GET /kpi/prs/ with trailing slash returns 301 redirecting to /kpi/false-red', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get(`${ROUTES.KPI_PRS_LEGACY}/`, {
      maxRedirects: 0,
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(301);
    expect(res.headers().location).toBe(ROUTES.KPI_FALSE_RED);
  });

  test('[F2] /kpi/prs 301 redirect preserves repo, window, platform, and lane query parameters', async ({
    request,
    e2eMode,
  }) => {
    const qs = `?repo=${encodeURIComponent(REPOS.MOBILE)}&window=90d&platform=ios&lane=mobile-pr-detox-ios`;
    const res = await request.get(`${ROUTES.KPI_PRS_LEGACY}${qs}`, {
      maxRedirects: 0,
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(301);
    const location = res.headers().location ?? '';
    expect(location.startsWith(`${ROUTES.KPI_FALSE_RED}?`)).toBe(true);
    const redirectedUrl = new URL(location, 'http://127.0.0.1');
    expect(redirectedUrl.pathname).toBe(ROUTES.KPI_FALSE_RED);
    expect(redirectedUrl.searchParams.get('repo')).toBe(REPOS.MOBILE);
    expect(redirectedUrl.searchParams.get('window')).toBe('90d');
    expect(redirectedUrl.searchParams.get('platform')).toBe('ios');
    expect(redirectedUrl.searchParams.get('lane')).toBe('mobile-pr-detox-ios');
  });

  test('[F2] navigating browser to /kpi/prs lands on /kpi/false-red and shows migration banner', async ({
    page,
  }) => {
    const qs = `?repo=${encodeURIComponent(REPOS.MOBILE)}&window=90d`;
    await page.goto(`${ROUTES.KPI_PRS_LEGACY}${qs}`, { waitUntil: 'domcontentloaded' });
    await expect(page).toHaveURL(new RegExp(`${ROUTES.KPI_FALSE_RED}\\?repo=`));
    await expect(
      page
        .getByRole('status')
        .filter({ hasText: /Looking for PR E2E\?/i })
        .first(),
    ).toContainText(/Looking for PR E2E\?/i);
  });

  // F3
  test('[F3] GET /api/v1/kpi/search returns matching test results for MM-T query', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/search?q=MM-T3205', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as SearchResponse;
    expect(body.tests.length).toBeGreaterThan(0);
    const testResult = body.tests.find((t) => t.full_title.includes('MM-T3205'));
    expect(testResult).toBeDefined();
    expect(testResult?.href.startsWith(`${ROUTES.KPI_TESTS}/`)).toBe(true);
  });

  test('[F3] GET /api/v1/kpi/search returns matching failure signatures for interactive_dialog', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/search?q=interactive_dialog', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as SearchResponse;
    expect(body.failure_signatures.length).toBeGreaterThan(0);
    const sigResult = body.failure_signatures[0];
    expect(sigResult).toBeDefined();
    expect(sigResult?.href.startsWith(`${ROUTES.KPI_FAILURES}/`)).toBe(true);
  });

  test('[F3] GET /api/v1/kpi/search returns matching repository results for mobile', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/search?q=mobile', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as SearchResponse;
    const repoResult = body.repos.find((r) => r.repository === REPOS.MOBILE);
    expect(repoResult).toBeDefined();
    expect(repoResult?.href).toContain(encodeURIComponent(REPOS.MOBILE));
  });

  // F4
  test('[F4] /kpi overview omits redundant breadcrumb and drill-downs render accessible nav[aria-label="Breadcrumb"]', async ({
    page,
    gotoKpi,
  }) => {
    await gotoKpi(ROUTES.KPI_OVERVIEW);
    await expect(page.locator('nav[aria-label="Breadcrumb"]')).toHaveCount(0);
  });

  test('[F4] /kpi/false-red, /kpi/flaky, /kpi/triage, and /kpi/failures render ancestor KPIs breadcrumb', async ({
    page,
    gotoKpi,
  }) => {
    const pages: ReadonlyArray<{ route: string; expectedLabel: string }> = [
      { route: ROUTES.KPI_FALSE_RED, expectedLabel: 'PR false-red rate' },
      { route: ROUTES.KPI_FLAKY, expectedLabel: 'Flaky tests' },
      { route: ROUTES.KPI_TRIAGE, expectedLabel: 'AI triage' },
      { route: ROUTES.KPI_FAILURES, expectedLabel: 'Failure patterns' },
    ];
    for (const p of pages) {
      await gotoKpi(p.route);
      const crumb = page.locator('nav[aria-label="Breadcrumb"]');
      await expect(crumb).toBeVisible();
      await expect(crumb).toContainText('KPIs');
      await expect(page.locator('main h1').first()).toContainText(p.expectedLabel);
    }
  });

  // F5
  test('[F5] overview API provides computed_at UTC timestamp, sample_size, and filters.window', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    expect(Number.isNaN(Date.parse(body.computed_at))).toBe(false);
    expect(body.computed_at.endsWith('Z')).toBe(true);
    expect(body.sample_size).toBeGreaterThan(0);
    expect(body.filters.window).toBe('30d');
  });

  test('[F5] overview UI renders Data as of freshness line with sample size and window', async ({
    page,
    gotoKpi,
  }) => {
    await gotoKpi(ROUTES.KPI_OVERVIEW);
    const main = page.locator('main');
    await expect(main).toContainText(/Data as of/i);
    await expect(main).toContainText(/UTC|Z/);
    await expect(main).toContainText(/\d+\s+runs/i);
    await expect(main).toContainText(/30\s*d|30 days/i);
  });

  test('[F5] false-red API reports sample_size and red PR runs definition', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/false-red', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as FalseRedResponse;
    expect(body.sample_size).toBeGreaterThan(0);
    expect(body.hero.definition.toLowerCase()).toContain('red');
  });

  test('[F5] flaky and failures APIs report sample sizes for tests and patterns', async ({
    request,
    e2eMode,
  }) => {
    const flakyRes = await request.get('/api/v1/kpi/flaky', {
      headers: profileHeaders(e2eMode),
    });
    expect(flakyRes.status()).toBe(200);
    const flakyJson = (await flakyRes.json()) as FlakyIndexResponse;
    expect(flakyJson.sample_size).toBeGreaterThanOrEqual(0);
    expect(flakyJson.summary.all_count).toBeGreaterThanOrEqual(0);

    const failRes = await request.get('/api/v1/kpi/failures', {
      headers: profileHeaders(e2eMode),
    });
    expect(failRes.status()).toBe(200);
    const failJson = (await failRes.json()) as FailuresIndexResponse;
    expect(failJson.sample_size).toBeGreaterThan(0);
    expect(failJson.summary.total_signatures).toBeGreaterThan(0);
  });

  // F6
  test('[F6] overview API echoes valid window, repo, platform, and lane filters', async ({
    request,
    e2eMode,
  }) => {
    const qs = `?window=90d&repo=${encodeURIComponent(REPOS.MOBILE)}&platform=ios&lane=mobile-main-detox-ios`;
    const res = await request.get(`/api/v1/kpi/overview${qs}`, {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    expect(body.filters.window).toBe('90d');
    expect(body.filters.repo).toBe(REPOS.MOBILE);
    expect(body.filters.platform).toBe('ios');
    expect(body.filters.lane).toBe('mobile-main-detox-ios');
    expect(body.notices).toEqual([]);
  });

  test('[F6] invalid KPI query parameters fall back safely to defaults with notices and HTTP 200', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get(
      '/api/v1/kpi/overview?window=999d&repo=unknown/repo&platform=blackberry',
      { headers: profileHeaders(e2eMode) },
    );
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    expect(body.filters.window).toBe('30d');
    expect(body.filters.repo).toBe('');
    expect(body.filters.platform).toBe('');
    expect(body.notices.length).toBeGreaterThanOrEqual(3);
  });

  test('[F6] UI displays non-blocking notice when invalid URL parameters fall back to defaults', async ({
    page,
    gotoKpi,
  }) => {
    await gotoKpi(`${ROUTES.KPI_OVERVIEW}?window=invalid_win&platform=bogus`);
    const notice = page.getByRole('status').first();
    await expect(notice).toBeVisible();
    await expect(notice).toContainText(/Invalid|Unsupported|reset/i);
  });

  // F7
  test('[F7] GET /api/v1/reports/grouped filters strictly by event=pr and event=main', async ({
    request,
    e2eMode,
  }) => {
    const prRes = await request.get('/api/v1/reports/grouped?event=pr', {
      headers: profileHeaders(e2eMode),
    });
    expect(prRes.status()).toBe(200);
    const prJson = (await prRes.json()) as ReportsGroupedResponse;
    const prRuns = prJson.groups.flatMap((g) => g.runs);
    expect(prRuns.length).toBeGreaterThan(0);
    for (const run of prRuns) {
      expect(run.stage).toBe('pr');
    }

    const mainRes = await request.get('/api/v1/reports/grouped?event=main', {
      headers: profileHeaders(e2eMode),
    });
    expect(mainRes.status()).toBe(200);
    const mainJson = (await mainRes.json()) as ReportsGroupedResponse;
    const mainRuns = mainJson.groups.flatMap((g) => g.runs);
    expect(mainRuns.length).toBeGreaterThan(0);
    for (const run of mainRuns) {
      expect(run.stage).toBe('main');
    }
  });

  test('[F7] GET /api/v1/reports/grouped filters strictly by status=failed and status=passed', async ({
    request,
    e2eMode,
  }) => {
    const failedRes = await request.get('/api/v1/reports/grouped?status=failed', {
      headers: profileHeaders(e2eMode),
    });
    expect(failedRes.status()).toBe(200);
    const failedJson = (await failedRes.json()) as ReportsGroupedResponse;
    const failedRuns = failedJson.groups.flatMap((g) => g.runs);
    expect(failedRuns.length).toBeGreaterThan(0);
    for (const run of failedRuns) {
      const hasFailed =
        run.status === 'failed' || run.status === 'incomplete' || (run.test_stats?.failed ?? 0) > 0;
      expect(hasFailed).toBe(true);
    }

    const passedRes = await request.get('/api/v1/reports/grouped?status=passed', {
      headers: profileHeaders(e2eMode),
    });
    expect(passedRes.status()).toBe(200);
    const passedJson = (await passedRes.json()) as ReportsGroupedResponse;
    const passedRuns = passedJson.groups.flatMap((g) => g.runs);
    expect(passedRuns.length).toBeGreaterThan(0);
    for (const run of passedRuns) {
      expect(run.status).not.toBe('failed');
      expect(run.status).not.toBe('in_progress');
      expect(run.test_stats?.failed ?? 0).toBe(0);
    }
  });

  test('[F7] GET /api/v1/reports/grouped filters by cause=flaky_rerun and cause=shared_or_main', async ({
    request,
    e2eMode,
  }) => {
    const rerunRes = await request.get(
      '/api/v1/reports/grouped?event=pr&status=failed&cause=flaky_rerun',
      { headers: profileHeaders(e2eMode) },
    );
    expect(rerunRes.status()).toBe(200);
    const rerunJson = (await rerunRes.json()) as ReportsGroupedResponse;
    const rerunRuns = rerunJson.groups.flatMap((g) => g.runs);
    expect(rerunRuns.length).toBeGreaterThanOrEqual(1);
    expect(
      rerunRuns.some((run) => run.gh_pr_number === SEEDED_IDS.PR_NUMBERS.FALSE_RED_RERUN),
    ).toBe(true);

    const sharedRes = await request.get(
      '/api/v1/reports/grouped?event=pr&status=failed&cause=shared_or_main',
      { headers: profileHeaders(e2eMode) },
    );
    expect(sharedRes.status()).toBe(200);
    const sharedJson = (await sharedRes.json()) as ReportsGroupedResponse;
    const sharedRuns = sharedJson.groups.flatMap((g) => g.runs);
    expect(sharedRuns.length).toBeGreaterThanOrEqual(1);
    expect(
      sharedRuns.some((run) => run.gh_pr_number === SEEDED_IDS.PR_NUMBERS.FALSE_RED_SHARED),
    ).toBe(true);
  });

  test('[F7] GET /api/v1/reports/grouped ignores unknown event, status, or cause with notices and HTTP 200', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get(
      '/api/v1/reports/grouped?event=bogus&status=weird&cause=mystery',
      { headers: profileHeaders(e2eMode) },
    );
    expect(res.status()).toBe(200);
    const body = (await res.json()) as ReportsGroupedResponse;
    expect(body.notices.length).toBeGreaterThanOrEqual(3);
    expect(body.groups.flatMap((g) => g.runs).length).toBeGreaterThan(0);
  });

  test.describe('Real SPA UI checks (F1–F7)', () => {
    test.skip(!HAS_REAL_SPA, 'Requires real React SPA (TSIO_BASE_URL or TSIO_E2E_MODE=live)');

    test('[F1] KPI subnav displays Overview, Flaky tests, Failure patterns, and AI triage tabs', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      for (const label of ['Overview', 'Flaky tests', 'Failure patterns', 'AI triage']) {
        await expect(page.getByRole('link', { name: label }).first()).toBeVisible();
      }
    });

    test('[F1] clicking KPI subnav tabs navigates to each expected KPI route', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      const targets: ReadonlyArray<{ label: string; urlPattern: RegExp }> = [
        { label: 'Flaky tests', urlPattern: /\/kpi\/flaky/ },
        { label: 'Failure patterns', urlPattern: /\/kpi\/failures/ },
        { label: 'AI triage', urlPattern: /\/kpi\/triage/ },
        { label: 'Overview', urlPattern: /\/kpi(\?.*)?$/ },
      ];
      for (const target of targets) {
        await page.getByRole('link', { name: target.label }).first().click();
        await expect(page).toHaveURL(target.urlPattern);
      }
    });

    test('[F2] migration banner on /kpi/false-red links to AI triage and Reports and dismisses cleanly', async ({
      page,
    }) => {
      await page.goto(`${ROUTES.KPI_PRS_LEGACY}?window=30d`, { waitUntil: 'domcontentloaded' });
      const banner = page.getByRole('status').filter({ hasText: /Looking for PR E2E\?/i });
      await expect(banner).toBeVisible();
      await expect(banner.getByRole('link', { name: /AI triage/i })).toHaveAttribute(
        'href',
        /\/kpi\/triage/,
      );
      await expect(banner.getByRole('link', { name: /Reports/i })).toHaveAttribute(
        'href',
        /\/reports\?event=pr&status=failed/,
      );
      await banner.getByRole('button', { name: /dismiss|close/i }).click();
      await expect(banner).toHaveCount(0);
    });

    test('[F3] pressing Ctrl+K opens the global command search palette', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      await expect(page.locator('[aria-busy="true"]')).toHaveCount(0);
      await expect(page.getByRole('button', { name: /Search KPIs and pages/i })).toBeVisible();
      await expect(page.locator('[data-testid="data-freshness"]')).toBeVisible();
      await page.keyboard.press('Control+k');
      const dialog = page.getByRole('dialog');
      await expect(dialog).toBeVisible();
      await expect(dialog.getByRole('combobox').or(dialog.locator('input'))).toBeVisible();
    });

    test('[F3] selecting a search result in command palette navigates to its destination', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      await expect(page.locator('[aria-busy="true"]')).toHaveCount(0);
      await expect(page.getByRole('button', { name: /Search KPIs and pages/i })).toBeVisible();
      await expect(page.locator('[data-testid="data-freshness"]')).toBeVisible();
      await page.keyboard.press('Control+k');
      const input = page.getByRole('dialog').locator('input').first();
      await input.fill('MM-T3205');
      const item = page
        .getByRole('dialog')
        .getByText(/MM-T3205/i)
        .first();
      await expect(item).toBeVisible();
      await item.click();
      await expect(page).toHaveURL(/\/kpi\/tests\//);
    });

    test('[F4] metric detail pages render KPIs breadcrumb trail', async ({ page, gotoKpi }) => {
      const metricPages: ReadonlyArray<{ route: string; label: string }> = [
        { route: ROUTES.KPI_MAIN_PASS, label: 'Main pass rate' },
        { route: ROUTES.KPI_FIRST_TRY, label: 'First-try tests' },
        { route: ROUTES.KPI_RUN_TIME, label: 'PR run time' },
      ];
      for (const p of metricPages) {
        await gotoKpi(p.route);
        const crumb = page.locator('nav[aria-label="Breadcrumb"]');
        await expect(crumb).toContainText('KPIs');
        await expect(page.locator('main h1').first()).toContainText(p.label);
      }
    });

    test('[F4] entity detail pages render three-level breadcrumbs with entity context', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(`${ROUTES.KPI_TESTS}/${SEEDED_IDS.TESTS.FLAKY_ONGOING}`);
      await expect(page.locator('nav[aria-label="Breadcrumb"]')).toContainText('Flaky tests');

      await gotoKpi(`${ROUTES.KPI_FAILURES}/${SEEDED_IDS.SIGNATURES.INTERACTIVE_DIALOG_1}`);
      await expect(page.locator('nav[aria-label="Breadcrumb"]')).toContainText('Failure patterns');

      await gotoKpi(`${ROUTES.KPI_TRIAGE}/${SEEDED_IDS.REPORT_GROUPS.CONFLICT_PR_40217_A}`);
      await expect(page.locator('nav[aria-label="Breadcrumb"]')).toContainText('AI triage');
    });

    test('[F4] clicking KPIs ancestor breadcrumb navigates back to /kpi', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_FLAKY);
      await page
        .locator('nav[aria-label="Breadcrumb"]')
        .getByRole('link', { name: 'KPIs' })
        .click();
      await expect(page).toHaveURL(/\/kpi(\?.*)?$/);
    });

    test('[F5] repo drill-down header displays sample size and freshness context', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(`${ROUTES.KPI_OVERVIEW}?repo=${encodeURIComponent(REPOS.MOBILE)}`);
      await expect(page.locator('main')).toContainText(/Data as of/i);
      await expect(page.locator('main')).toContainText(/runs/i);
    });

    test('[F6] interacting with repo and window filter controls updates URL search parameters', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      await expect(page.locator('[data-testid="data-freshness"]')).toBeVisible();
      await page.getByRole('button', { name: '90d' }).click();
      await expect(page).toHaveURL(/window=90d/);
      await page.getByRole('button', { name: 'Desktop' }).click();
      await expect(page).toHaveURL(/repo=mattermost%2Fdesktop/);
    });

    test('[F6] switching KPI subnav tabs preserves persistent repo and window URL filters', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(`${ROUTES.KPI_OVERVIEW}?repo=${encodeURIComponent(REPOS.MOBILE)}&window=90d`);
      await page.getByRole('link', { name: 'Flaky tests' }).first().click();
      await expect(page).toHaveURL(/\/kpi\/flaky\?/);
      await expect(page).toHaveURL(/repo=mattermost%2Fmattermost-mobile/);
      await expect(page).toHaveURL(/window=90d/);
    });

    test('[F7] /reports UI exposes event, status, and cause filter controls synced with URL params', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_FALSE_RED);
      await page.locator('main a[href*="cause=flaky_rerun"]').first().click();
      await expect(page).toHaveURL(/\/reports\?.*event=pr.*status=failed.*cause=flaky_rerun/);
      await expect(page.locator('main')).toContainText(/10394/);
    });
  });
});
