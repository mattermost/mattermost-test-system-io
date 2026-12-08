import type { Page } from '@playwright/test';
import { E2E_MODE, REPOS, ROUTES, expect, test, HAS_REAL_SPA } from '../fixtures/kpi_harness.ts';

const ALL_AUDIT_ROUTES = [
  ROUTES.KPI_OVERVIEW,
  `${ROUTES.KPI_OVERVIEW}?repo=${encodeURIComponent(REPOS.MOBILE)}`,
  ROUTES.KPI_MAIN_PASS,
  ROUTES.KPI_FIRST_TRY,
  ROUTES.KPI_FALSE_RED,
  ROUTES.KPI_RUN_TIME,
  ROUTES.KPI_FLAKY,
  ROUTES.KPI_FAILURES,
  ROUTES.KPI_TRIAGE,
] as const;

async function waitForReady(page: Page): Promise<void> {
  if (E2E_MODE === 'live') {
    await expect(async () => {
      await expect(page.locator('[aria-busy="true"]')).toHaveCount(0);
      const retryBtn = page.getByRole('button', { name: /Retry/i }).first();
      if (await retryBtn.isVisible().catch(() => false)) {
        await retryBtn.click();
        await expect(page.locator('[aria-busy="true"]')).toHaveCount(0);
      }
      await expect(page.getByText(/Data as of/)).toBeVisible();
    }).toPass({ timeout: 15_000, intervals: [500, 1000, 1500] });
    return;
  }
  await expect(page.locator('[aria-busy="true"]')).toHaveCount(0);
  await expect(page.getByText(/Data as of/)).toBeVisible();
}

async function fetchKpiJson<T>(
  page: Page,
  path: string,
): Promise<{ ok: boolean; status: number; body: T }> {
  return page.evaluate(async (url: string) => {
    const res = await fetch(url);
    const body = (await res.json()) as T;
    return { ok: res.ok, status: res.status, body };
  }, path);
}

function assertRatioMatchesPct(
  numerator: number,
  denominator: number,
  shownPct: number,
  label: string,
): void {
  expect(denominator, `${label}: denominator must be > 0`).toBeGreaterThan(0);
  const computed = (numerator / denominator) * 100;
  expect(
    Math.abs(computed - shownPct),
    `${label}: ${numerator}/${denominator} = ${computed.toFixed(2)}% contradicts displayed ${shownPct}%`,
  ).toBeLessThanOrEqual(0.6);
}

test.describe('Tier 4 — Data Quality & Design Alignment Audit (Real React SPA)', () => {
  test.beforeEach(() => {
    test.skip(!HAS_REAL_SPA, 'Requires real React SPA (TSIO_BASE_URL or TSIO_E2E_MODE=live)');
  });

  test('1. X of Y counts match displayed percentages in compact flaky widgets, tables, First-try, and Test detail', async ({
    page,
    gotoKpi,
  }) => {
    await gotoKpi(ROUTES.KPI_OVERVIEW);
    await waitForReady(page);

    const flakyRes = await fetchKpiJson<{
      page?: {
        items?: Array<{
          test_id: string;
          flaky_commit_count: number;
          total_commit_count: number;
          flake_rate: number;
        }>;
      };
    }>(page, '/api/v1/kpi/flaky?limit=25');
    expect(flakyRes.ok).toBe(true);
    for (const item of flakyRes.body.page?.items ?? []) {
      if (item.total_commit_count > 0) {
        assertRatioMatchesPct(
          item.flaky_commit_count,
          item.total_commit_count,
          item.flake_rate,
          `flaky API test ${item.test_id}`,
        );
      }
    }

    const overviewRes = await fetchKpiJson<{
      top_flaky?: {
        data?: {
          items?: Array<{
            test_id: string;
            flaky_commit_count: number;
            total_commit_count: number;
            flake_rate: number;
          }>;
        };
      };
    }>(page, '/api/v1/kpi/overview');
    expect(overviewRes.ok).toBe(true);
    for (const item of overviewRes.body.top_flaky?.data?.items ?? []) {
      if (item.total_commit_count > 0) {
        assertRatioMatchesPct(
          item.flaky_commit_count,
          item.total_commit_count,
          item.flake_rate,
          `overview top_flaky ${item.test_id}`,
        );
      }
    }

    const topFlakyRows = page.locator('[data-testid="kpi-top-flaky-row"]');
    const topFlakyRowCount = await topFlakyRows.count();
    for (let i = 0; i < topFlakyRowCount; i += 1) {
      const rowText = await topFlakyRows.nth(i).innerText();
      const match = rowText.match(
        /(\d[\d,]*)\s+of\s+(\d[\d,]*)\s+commits?[\s\S]*?(\d+(?:\.\d+)?)%\s+flake rate/i,
      );
      expect(match, `Unexpected top-flaky widget row format: ${rowText}`).not.toBeNull();
      if (match) {
        const flakyCount = Number(match[1]!.replaceAll(',', ''));
        const totalCount = Number(match[2]!.replaceAll(',', ''));
        const shownPct = Number(match[3]!);
        if (totalCount > 0) {
          assertRatioMatchesPct(flakyCount, totalCount, shownPct, `rendered top_flaky row ${i}`);
        }
      }
    }

    await gotoKpi(ROUTES.KPI_FLAKY);
    await waitForReady(page);
    const flakyTable = page.getByRole('table', { name: /Flaky tests matching current filters/i });
    if ((await flakyTable.count()) === 0) {
      await expect(page.getByText(/No flaky tests recorded/i)).toBeVisible();
    } else {
      const flakyTableRows = flakyTable.locator('tbody tr');
      const flakyTableRowCount = await flakyTableRows.count();
      expect(
        flakyTableRowCount,
        'Populated flaky table must render at least one row',
      ).toBeGreaterThan(0);
      for (let i = 0; i < Math.min(flakyTableRowCount, 10); i += 1) {
        const rowText = await flakyTableRows.nth(i).innerText();
        const countMatch = rowText.match(/(\d[\d,]*)\s+of\s+(\d[\d,]*)/);
        const pctMatch = rowText.match(/(\d+(?:\.\d+)?)%/);
        expect(countMatch, `Flaky row ${i} missing "X of Y" count: ${rowText}`).not.toBeNull();
        expect(pctMatch, `Flaky row ${i} missing percentage rate: ${rowText}`).not.toBeNull();
        const flakyCount = Number(countMatch![1]!.replaceAll(',', ''));
        const totalCount = Number(countMatch![2]!.replaceAll(',', ''));
        const shownPct = Number(pctMatch![1]!);
        if (totalCount > 0) {
          assertRatioMatchesPct(flakyCount, totalCount, shownPct, `rendered flaky table row ${i}`);
        }
      }
    }

    await gotoKpi(ROUTES.KPI_FIRST_TRY);
    await waitForReady(page);
    const firstTryMain = await page.locator('main').innerText();
    expect(firstTryMain).not.toMatch(/\bRUNS GREEN\b/i);
    if ((await page.locator('main table:visible').count()) > 0) {
      const headers = await page.locator('main table:visible thead').first().innerText();
      expect(headers).toMatch(/First-try tests/i);
      expect(headers).toMatch(/Runs/i);
    }

    await gotoKpi(ROUTES.KPI_OVERVIEW);
    await waitForReady(page);
    const firstTestHref = await page
      .locator('main a[href^="/kpi/tests/"]')
      .first()
      .getAttribute('href');
    if (firstTestHref) {
      await gotoKpi(firstTestHref);
      await waitForReady(page);
      const testBody = await page.locator('main').innerText();
      expect(testBody).toMatch(/Run history/i);
    }
  });

  test('2. Cross-page parity: Failures count and Flaky repo chips sum match summaries', async ({
    gotoKpi,
    page,
  }) => {
    await gotoKpi(ROUTES.KPI_FAILURES);
    await waitForReady(page);

    const failuresRes = await fetchKpiJson<{
      sample_size: number;
      summary: { total_signatures: number; active_count: number; dormant_count: number };
    }>(page, '/api/v1/kpi/failures?state=all&limit=25');
    expect(failuresRes.ok).toBe(true);
    expect(failuresRes.body.sample_size).toBe(failuresRes.body.summary.total_signatures);

    await expect(page.locator('main')).toContainText(
      new RegExp(`${failuresRes.body.summary.total_signatures.toLocaleString()}\\s+patterns?`, 'i'),
    );

    const flakyRes = await fetchKpiJson<{
      summary: {
        active_count?: number;
        flaky_count: number;
        new_count: number;
        ongoing_count: number;
        fixed_count: number;
      };
      by_app: Array<{ app: string; count: number }>;
    }>(page, '/api/v1/kpi/flaky?state=all&limit=25');
    expect(flakyRes.ok).toBe(true);
    const byAppSum = flakyRes.body.by_app.reduce((acc, row) => acc + row.count, 0);
    expect(byAppSum).toBe(flakyRes.body.summary.flaky_count);
    expect(flakyRes.body.summary.new_count + flakyRes.body.summary.ongoing_count).toBe(
      flakyRes.body.summary.flaky_count,
    );

    await gotoKpi(ROUTES.KPI_FLAKY);
    await waitForReady(page);
    const flakyText = await page.locator('main').innerText();
    expect(flakyText).not.toMatch(/\bmattermost-mobile\b|\bmattermost\s*\(\d+\)/i);
  });

  test('3. Zero unrounded floats, raw /kpi/ paths, stray frame parens, or Last log lines junk', async ({
    page,
    gotoKpi,
  }) => {
    const routesToCheck: string[] = [...ALL_AUDIT_ROUTES];
    await gotoKpi(ROUTES.KPI_FAILURES);
    await waitForReady(page);
    const failureHref = await page
      .locator('main a[href^="/kpi/failures/"]')
      .first()
      .getAttribute('href');
    if (failureHref) {
      routesToCheck.push(failureHref);
    }

    for (const route of routesToCheck) {
      await gotoKpi(route);
      await waitForReady(page);
      const mainText = await page.locator('main').innerText();
      expect(mainText, `Route ${route} leaked unrounded float`).not.toMatch(/\d\.\d{3,}/);
      expect(mainText, `Route ${route} leaked raw /kpi/ path`).not.toMatch(/\/kpi\/[a-z-]+/);
      expect(mainText, `Route ${route} leaked trailing ) in frame`).not.toMatch(/:\d+\)/);
      expect(mainText, `Route ${route} leaked Last log lines`).not.toMatch(/Last log lines:/i);
      expect(mainText, `Route ${route} leaked unexplained /1k unit`).not.toMatch(/\/1k\b/);
    }
  });

  test('4. Low-sample (<5) cells and comparisons omit grade pills and directional labels', async ({
    page,
    gotoKpi,
  }) => {
    await gotoKpi(`${ROUTES.KPI_OVERVIEW}?repo=${encodeURIComponent(REPOS.MOBILE)}`);
    await waitForReady(page);

    const mobileRes = await fetchKpiJson<{
      platform_comparison?: {
        data?: Array<{
          platform: string;
          main_pass_rate: { sample_size: number; status: string };
          pr_false_red_rate: { sample_size: number; status: string };
        }>;
      };
    }>(page, `/api/v1/kpi/repos/${encodeURIComponent(REPOS.MOBILE)}?window=30d`);
    expect(mobileRes.ok).toBe(true);
    for (const row of mobileRes.body.platform_comparison?.data ?? []) {
      if (row.main_pass_rate.sample_size > 0 && row.main_pass_rate.sample_size < 5) {
        expect(row.main_pass_rate.status).toBe('not_applicable');
      }
      if (row.pr_false_red_rate.sample_size > 0 && row.pr_false_red_rate.sample_size < 5) {
        expect(row.pr_false_red_rate.status).toBe('not_applicable');
      }
    }

    const lowSampleRows = page.locator('main table tbody tr').filter({ hasText: 'Too few runs' });
    const count = await lowSampleRows.count();
    for (let i = 0; i < count; i += 1) {
      const rowText = await lowSampleRows.nth(i).innerText();
      if (!rowText.includes('pr')) {
        expect(rowText).not.toMatch(/On track|At risk|Off track/);
      }
    }
  });

  test('5 & 6. Failure detail 7d counts <= window counts; New & Rising are subsets of Active', async ({
    page,
    gotoKpi,
  }) => {
    await gotoKpi(ROUTES.KPI_FAILURES);
    await waitForReady(page);

    const failuresRes = await fetchKpiJson<{
      summary: { active_count: number; new_count: number; rising_count: number };
      page?: { items?: Array<{ signature_id: string }> };
    }>(page, '/api/v1/kpi/failures?window=30d&limit=25');
    expect(failuresRes.ok).toBe(true);
    expect(failuresRes.body.summary.new_count).toBeLessThanOrEqual(
      failuresRes.body.summary.active_count,
    );
    expect(failuresRes.body.summary.rising_count).toBeLessThanOrEqual(
      failuresRes.body.summary.active_count,
    );

    const fetchAllFailureSignatureIds = async (state: 'active' | 'new' | 'rising') => {
      const ids: string[] = [];
      let cursor: string | null = null;
      do {
        const qs: string = cursor
          ? `/api/v1/kpi/failures?window=30d&state=${state}&limit=100&cursor=${encodeURIComponent(cursor)}`
          : `/api/v1/kpi/failures?window=30d&state=${state}&limit=100`;
        const res = await fetchKpiJson<{
          page?: {
            items?: Array<{ signature_id: string }>;
            has_next?: boolean;
            next_cursor?: string | null;
          };
        }>(page, qs);
        expect(res.ok).toBe(true);
        for (const item of res.body.page?.items ?? []) {
          ids.push(item.signature_id);
        }
        cursor = res.body.page?.has_next ? (res.body.page.next_cursor ?? null) : null;
      } while (cursor);
      return ids;
    };

    const activeIds = new Set(await fetchAllFailureSignatureIds('active'));
    for (const sigId of await fetchAllFailureSignatureIds('new')) {
      expect(
        activeIds.has(sigId),
        `New signature ${sigId} must also belong to state=active for window=30d`,
      ).toBe(true);
    }
    for (const sigId of await fetchAllFailureSignatureIds('rising')) {
      expect(
        activeIds.has(sigId),
        `Rising signature ${sigId} must also belong to state=active for window=30d`,
      ).toBe(true);
    }

    const advertisedItems = failuresRes.body.page?.items ?? [];
    if (advertisedItems.length === 0) {
      return;
    }
    const firstSigId = advertisedItems[0]!.signature_id;
    const detailRes = await fetchKpiJson<{
      group_count: number;
      group_count_7d: number;
      occurrence_count: number;
      occurrences_7d: number;
      affected_test_runs: number;
      affected_runs_7d: number;
    }>(page, `/api/v1/kpi/failures/${firstSigId}?window=30d`);
    expect(
      detailRes.ok,
      `Failed loading detail for advertised signature ${firstSigId}: HTTP ${detailRes.status}`,
    ).toBe(true);
    const detail = detailRes.body;
    expect(detail.group_count_7d).toBeLessThanOrEqual(detail.group_count);
    expect(detail.occurrences_7d).toBeLessThanOrEqual(detail.occurrence_count);
    expect(detail.affected_runs_7d).toBeLessThanOrEqual(detail.affected_test_runs);

    await gotoKpi(`${ROUTES.KPI_FAILURES}/${firstSigId}?window=30d`);
    await waitForReady(page);
    const detailText = await page.locator('main').innerText();
    expect(detailText).toMatch(/CI runs/i);
  });

  test('7 & 8. MoM compares complete months without duplicate text/headings/status strips', async ({
    page,
    gotoKpi,
  }) => {
    await gotoKpi(ROUTES.KPI_OVERVIEW);
    await waitForReady(page);

    const overviewRes = await fetchKpiJson<{
      mom_table?: {
        data?: {
          compare_from?: string | null;
          compare_to?: string | null;
          months?: Array<{ month_key: string; is_partial: boolean }>;
        };
      };
    }>(page, '/api/v1/kpi/overview');
    expect(overviewRes.ok).toBe(true);
    const partialMonths = new Set(
      (overviewRes.body.mom_table?.data?.months ?? [])
        .filter((m) => m.is_partial)
        .map((m) => m.month_key),
    );
    const momData = overviewRes.body.mom_table?.data;
    if (momData?.compare_from) {
      expect(partialMonths.has(momData.compare_from)).toBe(false);
    }
    if (momData?.compare_to) {
      expect(partialMonths.has(momData.compare_to)).toBe(false);
    }

    for (const route of ALL_AUDIT_ROUTES) {
      await gotoKpi(route);
      await waitForReady(page);
      const mainText = await page.locator('main').innerText();
      expect(mainText).not.toMatch(/\bUnblocked\s+Unblocked\b/);
      expect(mainText).not.toMatch(/\bBlocked\s+Blocked\b/);
      expect(mainText).not.toMatch(/No data\s*\/\s*No data/i);
      const dataAsOfMatches = mainText.match(/Data as of/gi) ?? [];
      expect(dataAsOfMatches.length, `Duplicate Data as of on ${route}`).toBeLessThanOrEqual(1);
    }

    await gotoKpi(ROUTES.KPI_OVERVIEW);
    await waitForReady(page);
    const overviewMain = await page.locator('main').innerText();
    const rollupMatches = overviewMain.match(/\d+\s+on track\s+·\s+\d+\s+at risk/gi) ?? [];
    expect(rollupMatches.length).toBeLessThanOrEqual(1);
    const cardCount = await page.locator('article.kpi-card').count();
    expect(cardCount).toBe(5);
    for (let i = 0; i < cardCount; i += 1) {
      const cardText = await page.locator('article.kpi-card').nth(i).innerText();
      expect(cardText).not.toMatch(/Proposed target/i);
    }
  });

  test('9 & 10. Overview minimal controls, detail repo chip, ungraded PR pass rate & run-time sorting', async ({
    page,
    gotoKpi,
  }) => {
    await gotoKpi(ROUTES.KPI_OVERVIEW);
    await waitForReady(page);
    await expect(page.locator('nav[aria-label="Breadcrumb"]')).toHaveCount(0);
    await expect(page.locator('main select')).toHaveCount(0);
    await expect(page.getByRole('button', { name: /Proposed target/i })).toBeVisible();

    await gotoKpi(`${ROUTES.KPI_FLAKY}?repo=${encodeURIComponent(REPOS.MOBILE)}`);
    await waitForReady(page);
    await expect(
      page
        .getByRole('group', { name: 'Repository filter' })
        .getByRole('button', { name: 'Mobile', exact: true }),
    ).toHaveAttribute('aria-pressed', 'true');

    await gotoKpi(`${ROUTES.KPI_OVERVIEW}?repo=${encodeURIComponent(REPOS.MOBILE)}`);
    await waitForReady(page);
    const prRows = page.locator('main table tbody tr').filter({ hasText: /\bpr\b/i });
    const prCount = await prRows.count();
    expect(prCount).toBeGreaterThan(0);
    for (let i = 0; i < prCount; i += 1) {
      const cells = await prRows.nth(i).locator('td').allInnerTexts();
      const passRateCell = cells[3] ?? '';
      expect(passRateCell).not.toMatch(/Off track|At risk|On track/i);
    }

    const rtRes = await fetchKpiJson<{
      lanes?: {
        data?: { items?: Array<{ lane: string; value: number | null; is_orchestrated: boolean }> };
      };
      failed_runs?: { data?: Array<{ duration_ms: number | null }> };
    }>(page, '/api/v1/kpi/metrics/run-time?window=30d');
    expect(rtRes.ok).toBe(true);
    const rtLanes = rtRes.body.lanes?.data?.items ?? [];
    for (const lane of rtLanes) {
      expect(lane.is_orchestrated).toBe(true);
    }
    for (let i = 1; i < rtLanes.length; i += 1) {
      const prev = rtLanes[i - 1]?.value ?? -1;
      const curr = rtLanes[i]?.value ?? -1;
      if (prev >= 0 && curr >= 0) {
        expect(prev).toBeGreaterThanOrEqual(curr);
      }
    }
    for (const run of rtRes.body.failed_runs?.data ?? []) {
      expect(run.duration_ms ?? 0).toBeGreaterThan(0);
    }
  });
});
