import type { Page } from '@playwright/test';
import { REPOS, ROUTES, SEEDED_IDS, expect, test, HAS_REAL_SPA } from '../fixtures/kpi_harness.ts';

async function waitForReady(page: Page): Promise<void> {
  await expect(page.locator('[aria-busy="true"]')).toHaveCount(0);
  await expect(page.getByText(/Data as of/)).toBeVisible();
}

test.describe('Tier 4 — Mock-Mode Resilience Profiles & Scenario Contract Checks', () => {
  test.beforeEach(() => {
    test.skip(HAS_REAL_SPA, 'Mock-harness only');
  });

  test('resilience profiles (empty-db, single-run, panel-timeout, bad-params) render cleanly on mock harness', async ({
    page,
    request,
    useProfile,
    gotoKpi,
  }) => {
    // 1. empty-db
    await useProfile('empty-db');
    await gotoKpi(`${ROUTES.KPI_OVERVIEW}?__profile=empty-db`);
    await waitForReady(page);
    await expect(page.locator('#freshness')).toContainText('0 runs');
    await expect(page.locator('#cards a.panel')).toHaveCount(5);
    await expect(page.locator('#cards')).toContainText('Not tracked');

    // 2. single-run
    await useProfile('single-run');
    await gotoKpi(`${ROUTES.KPI_OVERVIEW}?__profile=single-run`);
    await waitForReady(page);
    await expect(page.locator('#freshness')).toContainText('1 runs');
    await expect(page.locator('#cards')).toContainText('Too few runs');

    // 3. panel-timeout
    await useProfile('panel-timeout');
    await gotoKpi(`${ROUTES.KPI_OVERVIEW}?__profile=panel-timeout`);
    await waitForReady(page);
    await expect(page.locator('[data-panel="weekly_trends"]')).toContainText('Panel timeout');
    await expect(page.locator('#cards a.panel')).toHaveCount(5);

    // 4. bad-params
    await useProfile('bad-params');
    await gotoKpi(
      `${ROUTES.KPI_OVERVIEW}?window=999d&repo=bad/repo&platform=beos&__profile=bad-params`,
    );
    await waitForReady(page);
    await expect(page.locator('#notices [role="status"]')).toBeVisible();
    await expect(page.locator('#cards a.panel')).toHaveCount(5);

    // Verify bad-params API fallback on flaky endpoint too
    const badFlakyRes = await request.get(
      '/api/v1/kpi/flaky?state=dormant&sort=hits&limit=9999&cursor=corrupt',
      { headers: { 'x-tsio-fixture-profile': 'bad-params' } },
    );
    expect(badFlakyRes.status()).toBe(200);
    const badFlaky = (await badFlakyRes.json()) as {
      notices: string[];
      page: { items: unknown[] };
    };
    expect(badFlaky.notices.length).toBeGreaterThanOrEqual(4);
    expect(badFlaky.page.items.length).toBeLessThanOrEqual(100);
  });

  test('Scenario 6a (mock-harness): Dynamic resilience profiles (empty-db, single-run, panel-timeout)', async ({
    page,
    useProfile,
    gotoKpi,
  }) => {
    await useProfile('empty-db');
    await gotoKpi(ROUTES.KPI_OVERVIEW);
    await waitForReady(page);
    await expect(page.getByText(/No data yet|Not tracked/i).first()).toBeVisible();
    await expect(page.locator('#freshness')).toContainText('0 runs');

    await useProfile('single-run');
    await gotoKpi(ROUTES.KPI_OVERVIEW);
    await waitForReady(page);
    await expect(page.locator('#freshness')).toContainText('1 runs');
    await expect(page.getByText(/Too few runs/i).first()).toBeVisible();

    await useProfile('panel-timeout');
    await gotoKpi(ROUTES.KPI_OVERVIEW);
    await waitForReady(page);
    await expect(page.getByRole('alert').first()).toBeVisible();
    await expect(page.getByText('Main pass rate').first()).toBeVisible();
  });
});

test.describe('Tier 4 — 6 Real-World Application Scenarios (Real React SPA)', () => {
  test.beforeEach(() => {
    test.skip(!HAS_REAL_SPA, 'Requires real React SPA (TSIO_BASE_URL or TSIO_E2E_MODE=live)');
  });

  test('Scenario 1: Overview Triage-to-Fix Flow (overview -> weekly trend -> table -> main-pass -> signature -> reports)', async ({
    page,
    e2eMode,
    gotoKpi,
  }) => {
    await gotoKpi(ROUTES.KPI_OVERVIEW);
    await waitForReady(page);

    // Health rollup + 5 graded cards with Proposed target
    await expect(page.getByText(/\d+\s+on track/i).first()).toBeVisible();
    await expect(page.getByText(/Proposed target/i).first()).toBeVisible();
    if (e2eMode === 'mock') {
      await expect(page.getByText(/3\s+on track/i)).toBeVisible();
      await expect(page.getByText(/1\s+at risk/i)).toBeVisible();
      await expect(page.getByText(/1\s+off track/i)).toBeVisible();
      await expect(page.getByText('68%').first()).toBeVisible();
      await expect(page.getByText('98.4%').first()).toBeVisible();
      await expect(page.getByText('3.6%').first()).toBeVisible();
      await expect(page.getByText('1.4%').first()).toBeVisible();
    }
    await page.getByRole('button', { name: '90d', exact: true }).click();
    await expect(page).toHaveURL(/window=90d/);
    await waitForReady(page);
    await expect(page.getByText('12m 24s').first()).toBeVisible();

    // Switch Weekly Trend to Run time -> unorchestrated repos omitted
    const runTimeTab = page.getByRole('tab', { name: /Run time/i });
    await runTimeTab.click();
    await expect(runTimeTab).toHaveAttribute('aria-selected', 'true');

    // Expand <details> "View as table"
    const viewTableSummary = page
      .locator('details > summary', { hasText: /View as table/i })
      .first();
    await viewTableSummary.click();
    const detailsEl = viewTableSummary.locator('..');
    await expect(detailsEl).toHaveAttribute('open', '');
    await expect(detailsEl.locator('table')).toBeVisible();
    if (e2eMode === 'mock') {
      await expect(detailsEl).toContainText('Sep 7');
      await expect(detailsEl).toContainText('Oct 5');
      await expect(detailsEl).toContainText('Nov 30');
    } else {
      const tableText = await detailsEl.locator('table').innerText();
      const dateMatches = tableText.match(/\b[A-Z][a-z]{2}\s+\d{1,2}\b/g) ?? [];
      expect(dateMatches.length).toBeGreaterThanOrEqual(4);
      await expect(detailsEl).not.toContainText('(partial)');
      await expect(detailsEl).toContainText('—');
    }

    // Main pass rate -> /kpi/main-pass -> expand 100% lanes -> worst signature -> /reports
    await page.locator(`main a[href^="${ROUTES.KPI_MAIN_PASS}"]`).first().click();
    await expect(page).toHaveURL(/\/kpi\/main-pass/);
    await waitForReady(page);

    const expandLanes = page.getByRole('button', { name: /Show all .* lanes/i });
    if ((await expandLanes.count()) > 0) {
      await expandLanes.first().click();
    }
    await expect(page.getByRole('link', { name: 'playwright-full' })).toBeVisible();
    await expect(page.getByRole('link', { name: 'cypress-full-enterprise' })).toBeVisible();

    await page.locator(`main a[href*="${SEEDED_IDS.SIGNATURES.RESURFACED}"]`).first().click();
    await expect(page).toHaveURL(new RegExp(`/kpi/failures/${SEEDED_IDS.SIGNATURES.RESURFACED}`));
    await waitForReady(page);

    await gotoKpi(ROUTES.KPI_MAIN_PASS);
    await waitForReady(page);
    await page
      .locator('main a[href*="/reports"][href*="event=main"][href*="status=failed"]')
      .first()
      .click();
    await expect(page).toHaveURL(/\/reports\?.*event=main.*status=failed/);
    await expect(page.getByText('desktop-main').first()).toBeVisible();
  });

  test('Scenario 2: Mobile Platform Drill-Down (unorchestrated dashed tile, Android vs iOS, <5 runs, flaky)', async ({
    page,
    e2eMode,
    gotoKpi,
  }) => {
    await gotoKpi(ROUTES.KPI_OVERVIEW);
    await waitForReady(page);

    await page
      .locator(`main a[href*="repo=${encodeURIComponent(REPOS.MOBILE)}"]`)
      .first()
      .click();
    await expect(page).toHaveURL(/\/kpi\?.*repo=mattermost%2Fmattermost-mobile/);
    await waitForReady(page);

    // PR run time tile shows Not tracked + dashed border
    const notTrackedTile = page
      .locator('main [class*="border-dashed"], main [data-orchestrated="false"]')
      .filter({
        hasText: /PR run time|Not tracked/i,
      });
    await expect(notTrackedTile.first()).toBeVisible();
    await expect(page.getByText(/Not tracked/i).first()).toBeVisible();

    // Android vs iOS platform comparison
    await expect(
      page
        .locator('main table')
        .getByText(/Android/i)
        .first(),
    ).toBeVisible();
    await expect(page.locator('main table').getByText(/iOS/i).first()).toBeVisible();

    // Filter platform=ios
    await page
      .getByRole('button', { name: /^iOS$/i })
      .or(page.getByRole('tab', { name: /^iOS$/i }))
      .first()
      .click();
    await expect(page).toHaveURL(/platform=ios/);

    // < 5-run lane shows fraction & Too few runs pill
    const fewRunsRow = page
      .locator('main table tbody tr')
      .filter({ hasText: /Too few runs/i })
      .first();
    await expect(fewRunsRow).toBeVisible();
    if (e2eMode === 'mock') {
      await expect(fewRunsRow).toContainText(/50%/);
      await expect(fewRunsRow).toContainText(/1 of 2/);
    } else {
      await expect(fewRunsRow).toContainText(/\d+%/);
      await expect(fewRunsRow).toContainText(/\d+ of [1-4]/);
    }
    await expect(page.getByText(/Too few runs/i).first()).toBeVisible();

    // Drill into Mobile flaky tests
    await page.locator('main a[href^="/kpi/flaky?"]').first().click();
    await expect(page).toHaveURL(
      /\/kpi\/flaky\?.*repo=mattermost%2Fmattermost-mobile.*platform=ios/,
    );
  });

  test('Scenario 3: False-Red Rerun Attribution & Legacy Bookmark Migration', async ({ page }) => {
    await page.goto(
      `${ROUTES.KPI_PRS_LEGACY}?repo=${encodeURIComponent(REPOS.WEB_SERVER)}&window=30d`,
      { waitUntil: 'domcontentloaded' },
    );
    await waitForReady(page);
    await expect(page).toHaveURL(/\/kpi\/false-red\?repo=mattermost%2Fmattermost&window=30d/);

    const banner = page
      .getByRole('status')
      .filter({ hasText: /Looking for PR E2E\?|AI triage has moved/i })
      .first();
    await expect(banner).toBeVisible();
    await banner.getByRole('button', { name: /Dismiss|Close/i }).click();
    await expect(page.getByText(/Looking for PR E2E\?|AI triage has moved/i)).toHaveCount(0);

    await page.getByRole('button', { name: 'All Repos' }).click();
    await expect(page).not.toHaveURL(/repo=/);
    await waitForReady(page);

    await expect(page.getByText(/under 24h old/i)).toBeVisible();

    await page.locator('main a[href*="cause=flaky_rerun"]').first().click();
    await expect(page).toHaveURL(/\/reports\?.*event=pr.*status=failed.*cause=flaky_rerun/);
    await expect(page.getByText('mobile-pr-detox-android')).toBeVisible();
  });

  test('Scenario 4: Flaky Lifecycle & 30-Run History Diagnostics', async ({ page, gotoKpi }) => {
    await gotoKpi(ROUTES.KPI_OVERVIEW);
    await waitForReady(page);

    // Command+K jump to test detail
    await page.keyboard.press('Control+k');
    const dialog = page.getByRole('dialog');
    await expect(dialog).toBeVisible();
    await dialog.locator('input').first().fill('MM-T4786_7');
    await dialog
      .getByText(/MM-T4786_7/)
      .first()
      .click();
    await expect(page).toHaveURL(new RegExp(`/kpi/tests/${SEEDED_IDS.TESTS.FLAKY_ONGOING}`));
    await waitForReady(page);

    // 30-run strip, How it fails, Where it flakes
    const runHistoryLinks = page.locator('main a[href^="/reports/"]');
    expect(await runHistoryLinks.count()).toBeGreaterThanOrEqual(30);
    await expect(page.getByText(/How it fails/i)).toBeVisible();
    await expect(page.getByText(/Where it flakes/i)).toBeVisible();
    await expect(page.getByText('playwright-full').first()).toBeVisible();
    await expect(page.getByText('cypress-full-enterprise').first()).toBeVisible();

    // Pagination on /kpi/flaky
    await gotoKpi(ROUTES.KPI_FLAKY);
    await waitForReady(page);
    const flakyTableRows = page
      .getByRole('table', { name: /Flaky tests matching current filters/i })
      .locator('tbody tr');
    await expect(flakyTableRows).toHaveCount(25);
    await page.getByRole('button', { name: /Next/i }).click();
    await expect(page).toHaveURL(/cursor=/);
    await waitForReady(page);
    await expect(flakyTableRows.first()).toBeVisible();
    expect(await flakyTableRows.count()).toBeGreaterThanOrEqual(5);
  });

  test('Scenario 5: AI Triage Conflict & Shared Root-Cause Investigation', async ({
    page,
    e2eMode,
    gotoKpi,
  }) => {
    await gotoKpi(ROUTES.KPI_TRIAGE);
    await waitForReady(page);

    await expect(page.getByText(/Overturn rate/i)).toBeVisible();
    await expect(page.getByText(/Not tracked yet/i)).toBeVisible();
    await expect(page.getByText(/Same failure, opposite verdicts/i)).toBeVisible();
    await expect(page.getByText(/40217/).first()).toBeVisible();
    if (e2eMode === 'mock') {
      await expect(page.getByText('upgrade-from-release-12.0').first()).toBeVisible();
      await expect(page.getByText('upgrade-from-release-12.1').first()).toBeVisible();
    } else {
      const triageScope = page.locator('main table, main ul, main [role="region"]');
      await expect(triageScope.getByText('playwright-full').first()).toBeVisible();
      await expect(triageScope.getByText('cypress-full').first()).toBeVisible();
    }

    await page
      .locator(`main a[href*="${SEEDED_IDS.REPORT_GROUPS.CONFLICT_PR_40217_A}"]`)
      .first()
      .click();
    await expect(page).toHaveURL(
      new RegExp(`/kpi/triage/${SEEDED_IDS.REPORT_GROUPS.CONFLICT_PR_40217_A}`),
    );
    await waitForReady(page);
    await expect(page.getByRole('heading', { name: /AI Triage Summary/i }).first()).toBeVisible();
    await expect(page.getByText(/PR #40217/i).first()).toBeVisible();

    await gotoKpi(ROUTES.KPI_FAILURES);
    await waitForReady(page);
    await page
      .getByRole('button', { name: /interactive[_ ]dialog/i })
      .or(page.getByRole('link', { name: /interactive[_ ]dialog/i }))
      .first()
      .click();
    await expect(
      page
        .locator('main tbody tr, main [data-testid="failure-pattern-row"]')
        .filter({ hasText: /interactive[_ ]dialog/i })
        .first(),
    ).toBeVisible();
    await page.getByRole('tab', { name: /^Rising\b/i }).click();
    await expect(page).toHaveURL(/state=rising/);
    await page.getByRole('tab', { name: /^All\b/i }).click();
    await expect(page).toHaveURL(/state=all/);
    await page
      .getByRole('button', { name: /UI Timeout/i })
      .first()
      .click();
    await expect(
      page
        .locator('main tbody tr, main [data-testid="failure-pattern-row"]')
        .filter({ hasText: /interactive[_ ]dialog/i })
        .first(),
    ).toBeVisible();
  });

  test('Scenario 6a: Dynamic resilience profiles (empty-db, single-run, panel-timeout)', async ({
    page,
    e2eMode,
    useProfile,
    gotoKpi,
  }) => {
    test.skip(
      e2eMode === 'live',
      'Dynamic profile switching requires mock interceptor mode (useProfile)',
    );

    await useProfile('empty-db');
    await gotoKpi(ROUTES.KPI_OVERVIEW);
    await waitForReady(page);
    await expect(page.getByText(/No data yet|Not tracked/i).first()).toBeVisible();

    await useProfile('single-run');
    await gotoKpi(ROUTES.KPI_OVERVIEW);
    await waitForReady(page);
    await expect(page.getByText(/0 of 1/)).toBeVisible();
    await expect(page.getByText(/Too few runs/i).first()).toBeVisible();

    await useProfile('panel-timeout');
    await gotoKpi(ROUTES.KPI_OVERVIEW);
    await waitForReady(page);
    await expect(page.getByRole('alert').first()).toBeVisible();
    await expect(page.getByText('Main pass rate').first()).toBeVisible();
  });

  test('Scenario 6b: Invalid URL params fall back safely without 500s and surface a notice', async ({
    page,
    gotoKpi,
  }) => {
    await gotoKpi(`${ROUTES.KPI_OVERVIEW}?window=999d&repo=bad/repo&platform=beos`);
    await waitForReady(page);
    await expect(page.getByRole('status').first()).toBeVisible();

    await gotoKpi(`${ROUTES.KPI_FLAKY}?state=dormant&sort=hits&limit=9999&cursor=corrupt`);
    await waitForReady(page);
    await expect(page.getByRole('status').first()).toBeVisible();
  });
});
