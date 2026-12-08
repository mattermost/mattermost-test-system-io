import type { Page } from '@playwright/test';
import { REPOS, ROUTES, SEEDED_IDS, expect, test, HAS_REAL_SPA } from '../fixtures/kpi_harness.ts';

interface PageGuards {
  pageErrors: string[];
  consoleErrors: string[];
  httpFailures: string[];
}

function attachPageGuards(page: Page): PageGuards {
  const guards: PageGuards = {
    pageErrors: [],
    consoleErrors: [],
    httpFailures: [],
  };

  page.on('pageerror', (err) => {
    guards.pageErrors.push(err.message);
  });

  page.on('console', (msg) => {
    if (msg.type() === 'error') {
      guards.consoleErrors.push(msg.text());
    }
  });

  page.on('response', (res) => {
    const reqUrl = new URL(res.url());
    const baseOrigin = page.url() && page.url() !== 'about:blank' ? new URL(page.url()).origin : '';
    if (baseOrigin && reqUrl.origin !== baseOrigin) {
      return;
    }
    if (res.status() >= 500 || res.status() === 404) {
      guards.httpFailures.push(`${res.status()} ${reqUrl.pathname}${reqUrl.search}`);
    }
  });

  return guards;
}

function assertCleanGuards(guards: PageGuards): void {
  expect(guards.pageErrors, `Uncaught page errors: ${guards.pageErrors.join('; ')}`).toEqual([]);
  expect(guards.consoleErrors, `Console errors: ${guards.consoleErrors.join('; ')}`).toEqual([]);
  expect(
    guards.httpFailures,
    `Unexpected HTTP 404/5xx responses: ${guards.httpFailures.join('; ')}`,
  ).toEqual([]);
}

async function waitForPageReady(page: Page): Promise<void> {
  await expect(page.locator('[aria-busy="true"]')).toHaveCount(0);
  await expect(page.getByText(/Data as of/)).toBeVisible();
}

test.describe('Tier 3 — Mock-Compatible Navigation, Redirects & Filter Integrity', () => {
  test('J1 (mock): primary nav shows Reports and KPIs without PR E2E', async ({
    page,
    gotoKpi,
  }) => {
    const guards = attachPageGuards(page);
    await gotoKpi(ROUTES.KPI_OVERVIEW);
    await waitForPageReady(page);

    const primaryNav = page.locator('header nav[aria-label*="Primary"]');
    await expect(primaryNav).toBeVisible();
    await expect(primaryNav.getByRole('link', { name: 'Reports' })).toBeVisible();
    await expect(primaryNav.getByRole('link', { name: 'KPIs' })).toBeVisible();
    await expect(page.getByRole('link', { name: /PR E2E/i })).toHaveCount(0);
    await expect(page.getByRole('tab', { name: /PR E2E/i })).toHaveCount(0);

    await primaryNav.getByRole('link', { name: 'Reports' }).click();
    await expect(page).toHaveURL(/\/reports$/);
    await expect(primaryNav.getByRole('link', { name: 'KPIs' })).toBeVisible();

    await primaryNav.getByRole('link', { name: 'KPIs' }).click();
    await expect(page).toHaveURL(/\/kpi$/);
    await waitForPageReady(page);
    assertCleanGuards(guards);
  });

  test('J3 (mock): /kpi/prs 301-redirects to /kpi/false-red preserving query params and shows banner', async ({
    page,
    request,
  }) => {
    const guards = attachPageGuards(page);
    const query = `?repo=${encodeURIComponent(REPOS.WEB_SERVER)}&window=90d`;
    const redirectRes = await request.get(`${ROUTES.KPI_PRS_LEGACY}${query}`, {
      maxRedirects: 0,
    });
    expect(redirectRes.status()).toBe(301);
    expect(redirectRes.headers().location).toBe(`${ROUTES.KPI_FALSE_RED}${query}`);

    await page.goto(`${ROUTES.KPI_PRS_LEGACY}${query}`, { waitUntil: 'domcontentloaded' });
    await waitForPageReady(page);
    await expect(page).toHaveURL(
      new RegExp(`/kpi/false-red\\?repo=mattermost%2Fmattermost&window=90d`),
    );
    await expect(
      page
        .getByRole('status')
        .filter({ hasText: /Looking for PR E2E\?|AI triage has moved/ })
        .first(),
    ).toBeVisible();
    assertCleanGuards(guards);
  });

  test('J4 (mock): overview summary cards link cleanly to all 5 metric/drill-down routes', async ({
    page,
    gotoKpi,
  }) => {
    const guards = attachPageGuards(page);
    await gotoKpi(ROUTES.KPI_OVERVIEW);
    await waitForPageReady(page);

    const expectedRoutes = [
      ROUTES.KPI_MAIN_PASS,
      ROUTES.KPI_FIRST_TRY,
      ROUTES.KPI_FALSE_RED,
      ROUTES.KPI_FLAKY,
      ROUTES.KPI_RUN_TIME,
    ];

    for (const targetPath of expectedRoutes) {
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      await waitForPageReady(page);
      const cardLink = page.locator(`main a[href^="${targetPath}"]`).first();
      await expect(cardLink).toBeVisible();
      await cardLink.click();
      await expect(page).toHaveURL(new RegExp(targetPath.replace('/', '\\/')));
      await waitForPageReady(page);
    }

    assertCleanGuards(guards);
  });

  test('J7/J8/J11 (mock): KPI API endpoints return consistent destination hrefs and /reports filters', async ({
    request,
  }) => {
    const overviewRes = await request.get('/api/v1/kpi/overview?window=90d');
    expect(overviewRes.status()).toBe(200);
    const overview = (await overviewRes.json()) as {
      scorecard: { data: { repos: Array<{ repository: string; href: string }> } };
      top_failures: { data: { items: Array<{ signature_id: string; href: string }> } };
      top_flaky: { data: { items: Array<{ test_id: string; href: string }> } };
    };
    expect(overview.scorecard.data.repos.some((r) => r.href.includes('mattermost-mobile'))).toBe(
      true,
    );
    expect(overview.top_failures.data.items[0]?.href).toMatch(/^\/kpi\/failures\//);
    expect(overview.top_flaky.data.items[0]?.href).toMatch(/^\/kpi\/tests\//);

    const falseRedRes = await request.get('/api/v1/kpi/false-red');
    expect(falseRedRes.status()).toBe(200);
    const falseRed = (await falseRedRes.json()) as {
      attribution: Array<{ cause: string; reports_href: string }>;
    };
    const rerunAttr = falseRed.attribution.find((a) => a.cause === 'flaky_rerun');
    expect(rerunAttr?.reports_href).toBe('/reports?event=pr&status=failed&cause=flaky_rerun');

    const reportsRes = await request.get(
      '/api/v1/reports/grouped?event=pr&status=failed&cause=flaky_rerun',
    );
    expect(reportsRes.status()).toBe(200);
    const reportsJson = (await reportsRes.json()) as {
      groups: Array<{ runs: Array<{ gh_pr_number?: number }> }>;
    };
    const runs = reportsJson.groups.flatMap((g) => g.runs);
    expect(runs[0]?.gh_pr_number).toBe(SEEDED_IDS.PR_NUMBERS.FALSE_RED_RERUN);
  });
});

test.describe('Tier 3 — Section 1 End-to-End User Journeys (J1–J12, Real React SPA)', () => {
  test.beforeEach(() => {
    test.skip(!HAS_REAL_SPA, 'Requires real React SPA (TSIO_BASE_URL or TSIO_E2E_MODE=live)');
  });

  test('J1: Top-level primary nav switches Reports <-> KPIs and omits PR E2E', async ({
    page,
    gotoKpi,
  }) => {
    const guards = attachPageGuards(page);
    await gotoKpi(ROUTES.KPI_OVERVIEW);
    await waitForPageReady(page);

    const primaryNav = page.locator('header nav[aria-label*="Primary"]');
    await expect(primaryNav.getByRole('link', { name: 'Reports' })).toBeVisible();
    await expect(primaryNav.getByRole('link', { name: 'KPIs' })).toBeVisible();
    await expect(page.getByRole('link', { name: /PR E2E/i })).toHaveCount(0);

    await primaryNav.getByRole('link', { name: 'Reports' }).click();
    await expect(page).toHaveURL(/\/reports/);
    await expect(page.getByRole('link', { name: /PR E2E/i })).toHaveCount(0);

    await primaryNav.getByRole('link', { name: 'KPIs' }).click();
    await expect(page).toHaveURL(/\/kpi/);
    await waitForPageReady(page);
    assertCleanGuards(guards);
  });

  test('J2: KPI subnav preserves repo, window, platform, and lane query params across tabs', async ({
    page,
    gotoKpi,
  }) => {
    const guards = attachPageGuards(page);
    const startQuery = `repo=${encodeURIComponent(REPOS.MOBILE)}&window=90d&platform=ios&lane=mobile-main-detox-ios`;
    await gotoKpi(`${ROUTES.KPI_OVERVIEW}?${startQuery}`);
    await waitForPageReady(page);

    const subnav = page.locator('nav[aria-label*="KPI"]');
    await subnav.getByRole('link', { name: /Flaky tests/i }).click();
    await expect(page).toHaveURL(/\/kpi\/flaky/);
    let params = new URL(page.url()).searchParams;
    expect(params.get('repo')).toBe(REPOS.MOBILE);
    expect(params.get('window')).toBe('90d');
    expect(params.get('platform')).toBe('ios');
    expect(params.get('lane')).toBe('mobile-main-detox-ios');

    await subnav.getByRole('link', { name: /Failure patterns/i }).click();
    await expect(page).toHaveURL(/\/kpi\/failures/);
    params = new URL(page.url()).searchParams;
    expect(params.get('repo')).toBe(REPOS.MOBILE);
    expect(params.get('window')).toBe('90d');
    if (params.has('platform')) {
      expect(params.get('platform')).toBe('ios');
    }
    if (params.has('lane')) {
      expect(params.get('lane')).toBe('mobile-main-detox-ios');
    }

    await subnav.getByRole('link', { name: /AI triage/i }).click();
    await expect(page).toHaveURL(/\/kpi\/triage/);
    params = new URL(page.url()).searchParams;
    expect(params.get('repo')).toBe(REPOS.MOBILE);
    expect(params.get('window')).toBe('90d');
    if (params.has('platform')) {
      expect(params.get('platform')).toBe('ios');
    }
    if (params.has('lane')) {
      expect(params.get('lane')).toBe('mobile-main-detox-ios');
    }

    await subnav.getByRole('link', { name: /Overview/i }).click();
    await expect(page).toHaveURL(/\/kpi(\?|$)/);
    params = new URL(page.url()).searchParams;
    expect(params.get('repo')).toBe(REPOS.MOBILE);
    expect(params.get('window')).toBe('90d');
    if (params.has('platform')) {
      expect(params.get('platform')).toBe('ios');
    }
    if (params.has('lane')) {
      expect(params.get('lane')).toBe('mobile-main-detox-ios');
    }
    assertCleanGuards(guards);
  });

  test('J3: /kpi/prs 301-redirects to /kpi/false-red with migration banner links and dismiss', async ({
    page,
  }) => {
    const guards = attachPageGuards(page);
    const targetPath = `${ROUTES.KPI_PRS_LEGACY}?repo=${encodeURIComponent(REPOS.WEB_SERVER)}&window=90d`;
    await page.goto(targetPath, { waitUntil: 'domcontentloaded' });
    await waitForPageReady(page);
    await expect(page).toHaveURL(/\/kpi\/false-red\?repo=mattermost%2Fmattermost&window=90d/);

    const banner = page
      .getByRole('status')
      .filter({ hasText: /Looking for PR E2E\?|AI triage/i })
      .first();
    await expect(banner).toBeVisible();

    await banner.getByRole('link', { name: /AI triage/i }).click();
    await expect(page).toHaveURL(/\/kpi\/triage/);
    await waitForPageReady(page);

    await page.goto(targetPath, { waitUntil: 'domcontentloaded' });
    await waitForPageReady(page);
    const bannerAgain = page
      .getByRole('status')
      .filter({ hasText: /Looking for PR E2E\?|AI triage/i })
      .first();
    await bannerAgain.getByRole('link', { name: /Reports/i }).click();
    await expect(page).toHaveURL(/\/reports\?.*event=pr.*status=failed/);

    await page.goto(targetPath, { waitUntil: 'domcontentloaded' });
    await waitForPageReady(page);
    const dismissBtn = page
      .getByRole('status')
      .filter({ hasText: /Looking for PR E2E\?|AI triage has moved/i })
      .getByRole('button', { name: /Dismiss|Close/i });
    await dismissBtn.click();
    await expect(page.getByText(/Looking for PR E2E\?|AI triage has moved/i)).toHaveCount(0);
    assertCleanGuards(guards);
  });

  test('J4: Overview filter controls, 5 KPI cards, trend tabs, scorecard & bottom action cards', async ({
    page,
    gotoKpi,
  }) => {
    const guards = attachPageGuards(page);
    await gotoKpi(ROUTES.KPI_OVERVIEW);
    await waitForPageReady(page);

    // 1. Repo segmented filter: Mobile -> All Repos
    await page
      .getByRole('button', { name: /^Mobile$/i })
      .or(page.getByRole('link', { name: /^Mobile$/i }))
      .first()
      .click();
    await expect(page).toHaveURL(/repo=mattermost%2Fmattermost-mobile/);
    await page
      .getByRole('button', { name: /All repos/i })
      .or(page.getByRole('link', { name: /All repos/i }))
      .first()
      .click();
    await expect(page).not.toHaveURL(/repo=mattermost%2Fmattermost-mobile/);

    // 2. Window selector: 90d -> 30d
    await page
      .getByRole('button', { name: /^90d$/i })
      .or(page.getByRole('tab', { name: /^90d$/i }))
      .first()
      .click();
    await expect(page).toHaveURL(/window=90d/);
    await page
      .getByRole('button', { name: /^30d$/i })
      .or(page.getByRole('tab', { name: /^30d$/i }))
      .first()
      .click();
    await expect(page).toHaveURL(/window=30d/);

    // 3. Weekly trend tab switch
    const runTimeTab = page.getByRole('tab', { name: /Run time/i });
    await runTimeTab.click();
    await expect(runTimeTab).toHaveAttribute('aria-selected', 'true');

    // 4. Click each of the 5 KPI cards preserving non-default window=90d
    for (const dest of [
      ROUTES.KPI_MAIN_PASS,
      ROUTES.KPI_FIRST_TRY,
      ROUTES.KPI_FALSE_RED,
      ROUTES.KPI_FLAKY,
      ROUTES.KPI_RUN_TIME,
    ]) {
      await gotoKpi(`${ROUTES.KPI_OVERVIEW}?window=90d`);
      await waitForPageReady(page);
      await page.locator(`main a[href^="${dest}"]`).first().click();
      await expect(page).toHaveURL(new RegExp(`${dest.replace('/', '\\/')}.*window=90d`));
    }

    // 5. Scorecard row Desktop -> /kpi?repo=mattermost%2Fdesktop
    await gotoKpi(ROUTES.KPI_OVERVIEW);
    await waitForPageReady(page);
    await page
      .locator(`main a[href*="repo=${encodeURIComponent(REPOS.DESKTOP)}"]`)
      .first()
      .click();
    await expect(page).toHaveURL(/\/kpi\?.*repo=mattermost%2Fdesktop/);

    // 6-8. Bottom 3 action cards
    await gotoKpi(ROUTES.KPI_OVERVIEW);
    await waitForPageReady(page);
    await page.locator('main a[href^="/kpi/failures/"]').first().click();
    await expect(page).toHaveURL(/\/kpi\/failures\/.+/);

    await gotoKpi(ROUTES.KPI_OVERVIEW);
    await waitForPageReady(page);
    await page.locator('main a[href^="/kpi/tests/"]').first().click();
    await expect(page).toHaveURL(/\/kpi\/tests\/.+/);

    await gotoKpi(ROUTES.KPI_OVERVIEW);
    await waitForPageReady(page);
    await page.locator('main a[href^="/kpi/triage"]').first().click();
    await expect(page).toHaveURL(/\/kpi\/triage/);
    assertCleanGuards(guards);
  });

  test('J5: Metric Detail (/kpi/main-pass) breadcrumbs, lane expansion, reasons & failed runs', async ({
    page,
    gotoKpi,
  }) => {
    const guards = attachPageGuards(page);
    await gotoKpi(`${ROUTES.KPI_MAIN_PASS}?window=90d`);
    await waitForPageReady(page);

    // 1. Breadcrumb KPIs -> /kpi?window=90d
    const breadcrumb = page.locator('nav[aria-label="Breadcrumb"]');
    await expect(breadcrumb).toBeVisible();
    await breadcrumb.getByRole('link', { name: /^KPIs$/i }).click();
    await expect
      .poll(() => {
        const u = new URL(page.url());
        return { pathname: u.pathname, window: u.searchParams.get('window') };
      })
      .toEqual({ pathname: ROUTES.KPI_OVERVIEW, window: '90d' });

    // Return to /kpi/main-pass?window=90d
    await gotoKpi(`${ROUTES.KPI_MAIN_PASS}?window=90d`);
    await waitForPageReady(page);

    // 2. Failure share link Mobile -> /kpi?repo=mattermost%2Fmattermost-mobile&window=90d
    await page
      .locator(`main a[href*="repo=${encodeURIComponent(REPOS.MOBILE)}"]`)
      .first()
      .click();
    await expect(page).toHaveURL(/\/kpi\?.*repo=mattermost%2Fmattermost-mobile/);

    await gotoKpi(`${ROUTES.KPI_MAIN_PASS}?window=90d`);
    await waitForPageReady(page);

    // 4. Expand "Show all ... lanes" toggle
    const expandLanesBtn = page.getByRole('button', { name: /Show all .* lanes/i });
    if ((await expandLanesBtn.count()) > 0) {
      await expandLanesBtn.first().click();
      await expect(page.getByRole('link', { name: 'playwright-full' })).toBeVisible();
    }

    // 3. Lane row link -> /reports?repository=mattermost%2Fdesktop&lane=desktop-main
    await page.locator('main a[href*="/reports"][href*="lane=desktop-main"]').first().click();
    await expect(page).toHaveURL(/\/reports\?.*lane=desktop-main/);

    // 5-7. Reasons & failed runs links
    await gotoKpi(`${ROUTES.KPI_MAIN_PASS}?window=90d`);
    await waitForPageReady(page);
    await page.locator('main a[href^="/kpi/failures/"]').first().click();
    await expect(page).toHaveURL(/\/kpi\/failures\/.+/);

    await gotoKpi(`${ROUTES.KPI_MAIN_PASS}?window=90d`);
    await waitForPageReady(page);
    await page
      .locator('main a[href*="/reports"][href*="event=main"][href*="status=failed"]')
      .first()
      .click();
    await expect(page).toHaveURL(/\/reports\?.*event=main.*status=failed/);
    assertCleanGuards(guards);
  });

  test('J6: Repo Drill-Down (/kpi?repo=mattermost%2Fmattermost-mobile) platform filter & deep links', async ({
    page,
    gotoKpi,
  }) => {
    const guards = attachPageGuards(page);
    await gotoKpi(`${ROUTES.KPI_OVERVIEW}?repo=${encodeURIComponent(REPOS.MOBILE)}`);
    await waitForPageReady(page);

    // 1. Breadcrumb KPIs -> /kpi
    await page
      .locator('nav[aria-label="Breadcrumb"]')
      .getByRole('link', { name: /^KPIs$/i })
      .click();
    await expect(page).toHaveURL(/\/kpi$/);

    await gotoKpi(`${ROUTES.KPI_OVERVIEW}?repo=${encodeURIComponent(REPOS.MOBILE)}`);
    await waitForPageReady(page);

    // 2. Platform filter iOS
    await page
      .getByRole('button', { name: /^iOS$/i })
      .or(page.getByRole('tab', { name: /^iOS$/i }))
      .first()
      .click();
    await expect(page).toHaveURL(/platform=ios/);

    // 3. Active KPI tile -> /kpi/main-pass?repo=...&platform=ios
    await page.locator(`main a[href^="${ROUTES.KPI_MAIN_PASS}"]`).first().click();
    await expect(page).toHaveURL(
      /\/kpi\/main-pass\?.*repo=mattermost%2Fmattermost-mobile.*platform=ios/,
    );

    await gotoKpi(`${ROUTES.KPI_OVERVIEW}?repo=${encodeURIComponent(REPOS.MOBILE)}&platform=ios`);
    await waitForPageReady(page);

    // 4. Lane link -> /reports?repository=...&lane=mobile-main-detox-ios
    await page.locator('main a[href*="lane=mobile-main-detox-ios"]').first().click();
    await expect(page).toHaveURL(/\/reports\?.*lane=mobile-main-detox-ios/);

    await gotoKpi(`${ROUTES.KPI_OVERVIEW}?repo=${encodeURIComponent(REPOS.MOBILE)}&platform=ios`);
    await waitForPageReady(page);

    // 5-6. Bottom failure patterns & flaky tests deep links
    await page
      .locator('main a[href^="/kpi/failures?"]')
      .or(page.locator('main a[href^="/kpi/failures/"]'))
      .first()
      .click();
    await expect(page).toHaveURL(/\/kpi\/failures/);

    await gotoKpi(`${ROUTES.KPI_OVERVIEW}?repo=${encodeURIComponent(REPOS.MOBILE)}&platform=ios`);
    await waitForPageReady(page);
    await page.locator('main a[href^="/kpi/flaky?"]').first().click();
    await expect(page).toHaveURL(
      /\/kpi\/flaky\?.*repo=mattermost%2Fmattermost-mobile.*platform=ios/,
    );
    assertCleanGuards(guards);
  });

  test('J7: PR False-Red (/kpi/false-red) attribution cards, repo links & test drill-down', async ({
    page,
    gotoKpi,
  }) => {
    const guards = attachPageGuards(page);
    await gotoKpi(ROUTES.KPI_FALSE_RED);
    await waitForPageReady(page);

    // 1. By repo link
    await page
      .locator(`main a[href*="repo=${encodeURIComponent(REPOS.MOBILE)}"]`)
      .first()
      .click();
    await expect(page).toHaveURL(/\/kpi\?.*repo=mattermost%2Fmattermost-mobile/);

    await gotoKpi(ROUTES.KPI_FALSE_RED);
    await waitForPageReady(page);

    // 2. Attribution cards -> /reports?event=pr&status=failed&cause=...
    for (const cause of ['flaky_rerun', 'shared_or_main', 'pr_specific'] as const) {
      await gotoKpi(ROUTES.KPI_FALSE_RED);
      await waitForPageReady(page);
      await page.locator(`main a[href*="cause=${cause}"]`).first().click();
      await expect(page).toHaveURL(
        new RegExp(`/reports\\?.*event=pr.*status=failed.*cause=${cause}`),
      );
    }

    // 3. False reds this period: internal report link & flaky test link
    await gotoKpi(ROUTES.KPI_FALSE_RED);
    await waitForPageReady(page);
    const prRow = page
      .locator('main tr, main [role="row"]')
      .filter({ hasText: String(SEEDED_IDS.PR_NUMBERS.FALSE_RED_RERUN) })
      .first();
    await expect(prRow.locator('a[href^="/reports"]').first()).toBeVisible();
    await page.locator(`main a[href*="${SEEDED_IDS.TESTS.FALSE_RED_CAUSE}"]`).first().click();
    await expect(page).toHaveURL(new RegExp(`/kpi/tests/${SEEDED_IDS.TESTS.FALSE_RED_CAUSE}`));
    assertCleanGuards(guards);
  });

  test('J8: Flaky Tests (/kpi/flaky) filters, tabs, search, sort, keyset pagination & detail', async ({
    page,
    gotoKpi,
  }) => {
    const guards = attachPageGuards(page);
    await gotoKpi(ROUTES.KPI_FLAKY);
    await waitForPageReady(page);

    // 2. State tabs: New, Still flaky, Fixed, All
    await page
      .getByRole('tab', { name: /^New\b/i })
      .or(page.getByRole('button', { name: /^New\b/i }))
      .first()
      .click();
    await expect(page).toHaveURL(/state=new/);
    await page
      .getByRole('tab', { name: /^Still flaky\b/i })
      .or(page.getByRole('button', { name: /^Still flaky\b/i }))
      .first()
      .click();
    await expect(page).toHaveURL(/state=ongoing/);
    await page
      .getByRole('tab', { name: /^Fixed\b/i })
      .or(page.getByRole('button', { name: /^Fixed\b/i }))
      .first()
      .click();
    await expect(page).toHaveURL(/state=fixed/);
    await page
      .getByRole('tablist')
      .getByRole('tab', { name: /^All\b/i })
      .click();

    // 4. Sort select
    const sortSelect = page.getByLabel(/^Sort$/i);
    await sortSelect.selectOption('flake_rate_desc');
    await expect(page).toHaveURL(/sort=flake_rate_desc/);
    await sortSelect.selectOption('impact_desc');
    await expect(page).toHaveURL(/sort=impact_desc/);

    // 5. Keyset Next / Previous pagination
    const nextBtn = page.getByRole('button', { name: /Next/i });
    await expect(nextBtn).toBeEnabled();
    await nextBtn.click();
    await expect(page).toHaveURL(/cursor=/);
    const prevBtn = page.getByRole('button', { name: /Previous|Prev/i });
    await expect(prevBtn).toBeEnabled();
    await prevBtn.click();

    // 3 & 6. Search MM-T4786_7 and navigate to test detail
    const searchInput = page
      .getByPlaceholder(/Search/i)
      .or(page.getByRole('searchbox'))
      .first();
    await searchInput.fill('MM-T4786_7');
    await expect(
      page.locator(`main a[href*="${SEEDED_IDS.TESTS.FLAKY_ONGOING}"]`).first(),
    ).toBeVisible();
    await page.locator(`main a[href*="${SEEDED_IDS.TESTS.FLAKY_ONGOING}"]`).first().click();
    await expect(page).toHaveURL(new RegExp(`/kpi/tests/${SEEDED_IDS.TESTS.FLAKY_ONGOING}`));
    assertCleanGuards(guards);
  });

  test('J9: Test Detail (/kpi/tests/{id}) breadcrumbs, external actions, 30-run strip & failure links', async ({
    page,
    gotoKpi,
  }) => {
    const guards = attachPageGuards(page);
    await gotoKpi(`${ROUTES.KPI_TESTS}/${SEEDED_IDS.TESTS.FLAKY_ONGOING}`);
    await waitForPageReady(page);

    // 1. Breadcrumbs
    const breadcrumb = page.locator('nav[aria-label="Breadcrumb"]');
    await expect(breadcrumb.getByRole('link', { name: /^KPIs$/i })).toBeVisible();
    await expect(breadcrumb.getByRole('link', { name: /^Flaky tests$/i })).toBeVisible();

    // 3. GitHub external link & Jira trigger
    const ghLink = page.getByRole('link', { name: /Open file in GitHub/i });
    await expect(ghLink).toHaveAttribute('href', /^https:\/\/github\.com\//);
    const jiraControl = page
      .getByRole('button', { name: /Create Jira ticket/i })
      .or(page.getByRole('link', { name: /Create Jira ticket/i }))
      .first();
    await expect(jiraControl).toBeVisible();

    // 4. 30-run clickable strip
    const runHistoryLinks = page.locator('main a[href^="/reports/"]');
    expect(await runHistoryLinks.count()).toBeGreaterThanOrEqual(30);

    // 5. How it fails signature link -> /kpi/failures/{id}
    await page.locator('main a[href^="/kpi/failures/"]').first().click();
    await expect(page).toHaveURL(/\/kpi\/failures\/.+/);

    // 2 & 6. Return and check Latest report -> /reports/...
    await gotoKpi(`${ROUTES.KPI_TESTS}/${SEEDED_IDS.TESTS.FLAKY_ONGOING}`);
    await waitForPageReady(page);
    await page.getByRole('link', { name: /Latest report/i }).click();
    await expect(page).toHaveURL(/\/reports\/.+/);
    assertCleanGuards(guards);
  });

  test('J10: AI Triage (/kpi/triage & /kpi/triage/{id}) verdict filters, conflict drill-down & GitHub run URL', async ({
    page,
    gotoKpi,
  }) => {
    const guards = attachPageGuards(page);
    await gotoKpi(ROUTES.KPI_TRIAGE);
    await waitForPageReady(page);

    // 1. Verdict tabs
    await page
      .getByRole('tab', { name: /Unblocked/i })
      .or(page.getByRole('button', { name: /Unblocked/i }))
      .first()
      .click();
    await expect(page).toHaveURL(/verdict=unblocked/);
    await page
      .getByRole('tab', { name: /Needs review/i })
      .or(page.getByRole('button', { name: /Needs review/i }))
      .first()
      .click();
    await expect(page).toHaveURL(/verdict=needs_review/);
    await page
      .getByRole('tab', { name: /All verdicts|All/i })
      .or(page.getByRole('button', { name: /All verdicts|All/i }))
      .first()
      .click();

    // 4. GitHub run external link validity
    const ghRunLink = page.locator('main a[href*="github.com"][href*="/actions/runs/"]').first();
    await expect(ghRunLink).toHaveAttribute('href', /^https:\/\/github\.com\/.*\/actions\/runs\//);

    // 2. Click View verdict on conflict PR #40217
    await page
      .locator(`main a[href*="${SEEDED_IDS.REPORT_GROUPS.CONFLICT_PR_40217_A}"]`)
      .first()
      .click();
    await expect(page).toHaveURL(
      new RegExp(`/kpi/triage/${SEEDED_IDS.REPORT_GROUPS.CONFLICT_PR_40217_A}`),
    );
    await waitForPageReady(page);

    // 3. Breadcrumb back to /kpi/triage
    const breadcrumb = page.locator('nav[aria-label="Breadcrumb"]');
    await expect(breadcrumb.getByRole('link', { name: /^AI triage$/i })).toBeVisible();
    await breadcrumb.getByRole('link', { name: /^AI triage$/i }).click();
    await expect(page).toHaveURL(/\/kpi\/triage(\?|$)/);
    assertCleanGuards(guards);
  });

  test('J11: Failure Patterns (/kpi/failures & /kpi/failures/{id}) shared root cause, state/type filters & detail', async ({
    page,
    gotoKpi,
  }) => {
    const guards = attachPageGuards(page);
    await gotoKpi(ROUTES.KPI_FAILURES);
    await waitForPageReady(page);

    // 1. Shared root cause card click
    await page
      .getByRole('button', { name: /interactive[_ ]dialog/i })
      .or(page.getByRole('link', { name: /interactive[_ ]dialog/i }))
      .first()
      .click();
    await expect(page).toHaveURL(/token=interactive_dialog|q=interactive_dialog/);

    // 2. State tabs
    await page
      .getByRole('tab', { name: /^Rising\b/i })
      .or(page.getByRole('button', { name: /^Rising\b/i }))
      .first()
      .click();
    await expect(page).toHaveURL(/state=rising/);
    await page
      .getByRole('tablist')
      .getByRole('tab', { name: /^All\b/i })
      .click();

    // 3. Error type chip UI Timeout
    await page
      .getByRole('button', { name: /UI Timeout/i })
      .first()
      .click();
    await expect(page).toHaveURL(/error_type=UI\+Timeout|error_type=UI%20Timeout/);

    // 5. Click signature title -> /kpi/failures/{id}
    await page
      .locator(`main a[href*="${SEEDED_IDS.SIGNATURES.INTERACTIVE_DIALOG_1}"]`)
      .first()
      .click();
    await expect(page).toHaveURL(
      new RegExp(`/kpi/failures/${SEEDED_IDS.SIGNATURES.INTERACTIVE_DIALOG_1}`),
    );
    await waitForPageReady(page);
    const breadcrumb = page.locator('nav[aria-label="Breadcrumb"]');
    await expect(breadcrumb.getByRole('link', { name: /^Failure patterns$/i })).toBeVisible();
    assertCleanGuards(guards);
  });

  test('J12: Global Command+K / Ctrl+K search jumps to tests and failure signatures', async ({
    page,
    gotoKpi,
  }) => {
    const guards = attachPageGuards(page);
    await gotoKpi(ROUTES.KPI_OVERVIEW);
    await waitForPageReady(page);

    await page.keyboard.press('Control+k');
    let dialog = page.getByRole('dialog');
    await expect(dialog).toBeVisible();
    await dialog.locator('input').first().fill('MM-T4786_7');
    await expect(dialog.getByText(/MM-T4786_7/).first()).toBeVisible();
    await dialog
      .getByText(/MM-T4786_7/)
      .first()
      .click();
    await expect(page).toHaveURL(new RegExp(`/kpi/tests/${SEEDED_IDS.TESTS.FLAKY_ONGOING}`));
    await waitForPageReady(page);

    await page.keyboard.press('Meta+k');
    dialog = page.getByRole('dialog');
    await expect(dialog).toBeVisible();
    await dialog.locator('input').first().fill('interactive_dialog');
    const failurePatternsGroup = dialog.getByRole('group', { name: 'Failure patterns' });
    await expect(failurePatternsGroup.getByText(/interactive_dialog/i).first()).toBeVisible();
    await failurePatternsGroup
      .getByText(/interactive_dialog/i)
      .first()
      .click();
    await expect(page).toHaveURL(/\/kpi\/failures\/.+/);
    assertCleanGuards(guards);
  });
});
