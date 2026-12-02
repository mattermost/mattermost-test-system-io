import type {
  FailureDetailResponse,
  FailuresIndexResponse,
  FlakyIndexResponse,
  TestDetailResponse,
  TriageIndexResponse,
} from '../fixtures/contracts.ts';
import { ROUTES, SEEDED_IDS, expect, test, type FixtureProfile } from '../fixtures/kpi_harness.ts';

const HAS_REAL_SPA = Boolean(process.env.TSIO_BASE_URL) || process.env.TSIO_E2E_MODE === 'live';
const SENTINEL_MARKER = 'tsio-sentinel-marker-do-not-leak-9f3a';

function profileHeaders(
  e2eMode: 'mock' | 'live',
  profile: FixtureProfile = 'seeded-90d',
): Record<string, string> | undefined {
  return e2eMode === 'mock' ? { 'x-tsio-fixture-profile': profile } : undefined;
}

test.describe('Tier 2 — Boundary & Corner Cases: Flaky Tests, Test Detail, AI Triage & Failure Patterns (F25–F28)', () => {
  // F25 (5 boundary tests)
  test('[F25] /api/v1/kpi/flaky clamps limit=9999 to 100 and resets limit=0/-1 to 25 with notices', async ({
    request,
    e2eMode,
  }) => {
    const overRes = await request.get('/api/v1/kpi/flaky?limit=9999', {
      headers: profileHeaders(e2eMode),
    });
    expect(overRes.status()).toBe(200);
    const overJson = (await overRes.json()) as FlakyIndexResponse;
    expect(overJson.notices.some((n) => /100/.test(n))).toBe(true);
    expect(overJson.page.items.length).toBeLessThanOrEqual(100);

    for (const badLimit of ['0', '-1']) {
      const badRes = await request.get(`/api/v1/kpi/flaky?limit=${badLimit}`, {
        headers: profileHeaders(e2eMode),
      });
      expect(badRes.status()).toBe(200);
      const badJson = (await badRes.json()) as FlakyIndexResponse;
      expect(badJson.notices.some((n) => /25/.test(n))).toBe(true);
      expect(badJson.page.items.length).toBeLessThanOrEqual(25);
    }
  });

  test('[F25] /api/v1/kpi/flaky resets corrupt cursor to page 1 with notice and handles past-end cursor', async ({
    request,
    e2eMode,
  }) => {
    const corruptRes = await request.get('/api/v1/kpi/flaky?cursor=!!!invalid_cursor!!!', {
      headers: profileHeaders(e2eMode),
    });
    expect(corruptRes.status()).toBe(200);
    const corruptJson = (await corruptRes.json()) as FlakyIndexResponse;
    expect(corruptJson.notices.length).toBeGreaterThan(0);
    expect(corruptJson.page.prev_cursor).toBeNull();

    const farCursor =
      e2eMode === 'mock'
        ? Buffer.from('offset:99999', 'utf8').toString('base64url')
        : Buffer.from(
            JSON.stringify({
              s: 'impact_desc',
              t: 'ffffffff-ffff-4fff-8fff-ffffffffffff',
              p: '',
              pl: '',
              im: -1,
              fc: -1,
              tr: -1,
              fr: 0,
              lf: '1970-01-01T00:00:00Z',
            }),
            'utf8',
          ).toString('base64url');
    const farRes = await request.get(`/api/v1/kpi/flaky?cursor=${farCursor}`, {
      headers: profileHeaders(e2eMode),
    });
    expect(farRes.status()).toBe(200);
    const farJson = (await farRes.json()) as FlakyIndexResponse;
    expect(farJson.notices).toEqual([]);
    expect(farJson.page.items).toEqual([]);
    expect(farJson.page.has_next).toBe(false);
    expect(farJson.page.next_cursor).toBeNull();
  });

  test('[F25] /api/v1/kpi/flaky rejects failure-only state=dormant and sort=hits with safe fallback notices', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/flaky?state=dormant&sort=hits', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as FlakyIndexResponse;
    expect(body.notices.length).toBeGreaterThanOrEqual(2);
    const items = body.page.items;
    for (let i = 1; i < items.length; i += 1) {
      const prev = items[i - 1];
      const curr = items[i];
      if (prev && curr) {
        expect(prev.impact_score ?? 0).toBeGreaterThanOrEqual(curr.impact_score ?? 0);
      }
    }
  });

  test('[F25] mobile platform-split test MM-T4901 is excluded from /api/v1/kpi/flaky', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/flaky?limit=100&state=all', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as FlakyIndexResponse;
    const items = body.page.items;
    expect(items.some((t) => t.test_id === SEEDED_IDS.TESTS.MOBILE_PLATFORM_SPLIT)).toBe(false);
    expect(items.some((t) => t.test_key === 'MM-T4901')).toBe(false);
  });

  test('[F25] /api/v1/kpi/flaky returns clean empty page under empty-db, single-run, and unmatched q search', async ({
    request,
    e2eMode,
  }) => {
    const noMatchRes = await request.get('/api/v1/kpi/flaky?q=zzz_nonexistent_test_999', {
      headers: profileHeaders(e2eMode),
    });
    expect(noMatchRes.status()).toBe(200);
    const noMatchJson = (await noMatchRes.json()) as FlakyIndexResponse;
    expect(noMatchJson.page.items).toEqual([]);
    expect(noMatchJson.page.total_count).toBe(0);
    expect(noMatchJson.page.has_next).toBe(false);

    if (e2eMode === 'mock') {
      for (const profile of ['empty-db', 'single-run'] as const) {
        const res = await request.get('/api/v1/kpi/flaky', {
          headers: profileHeaders(e2eMode, profile),
        });
        expect(res.status()).toBe(200);
        const body = (await res.json()) as FlakyIndexResponse;
        expect(body.page.items).toEqual([]);
        expect(body.page.total_count).toBe(0);
      }
    }
  });

  // F26 (5 boundary tests)
  test('[F26] unknown UUID on /api/v1/kpi/tests/{id} returns 404 JSON error', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/tests/00000000-0000-4000-8000-000000000999', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(404);
    expect(res.headers()['content-type']).toContain('application/json');
    const body = (await res.json()) as { error?: string; message?: string };
    expect(typeof body.error).toBe('string');
    expect(body.message).toBeTruthy();
  });

  test('[F26] non-UUID test ID on /api/v1/kpi/tests/{id} returns 400 or 404 JSON (never 500)', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/tests/not-a-valid-uuid', {
      headers: profileHeaders(e2eMode),
    });
    expect([400, 404]).toContain(res.status());
    expect(res.headers()['content-type']).toContain('application/json');
  });

  test('[F26] Fixed test FLAKY_FIXED (MM-T2190) reports fixed state, 0% flake_rate, and 0 recent flaky runs', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get(`/api/v1/kpi/tests/${SEEDED_IDS.TESTS.FLAKY_FIXED}`, {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as TestDetailResponse;
    expect(body.test_id).toBe(SEEDED_IDS.TESTS.FLAKY_FIXED);
    expect(body.state).toBe('fixed');
    for (const run of body.recent_runs) {
      expect(run.outcome).not.toBe('flaky');
    }
    if (e2eMode === 'mock') {
      expect(body.summary.flake_rate).toBe(0);
      for (const lane of body.where_it_flakes) {
        expect(lane.flaky_count).toBe(0);
      }
    }

    const w7Res = await request.get(`/api/v1/kpi/tests/${SEEDED_IDS.TESTS.FLAKY_FIXED}?window=7d`, {
      headers: profileHeaders(e2eMode),
    });
    expect(w7Res.status()).toBe(200);
    const w7Body = (await w7Res.json()) as TestDetailResponse;
    expect(w7Body.state).toBe('fixed');
    expect(w7Body.summary.flake_rate).toBe(0);
    for (const lane of w7Body.where_it_flakes) {
      expect(lane.flaky_count).toBe(0);
    }
  });

  // F27 (5 boundary tests)
  test('[F27] low-confidence verdict (<70%) is bucketed in below_70 and flagged needs_review true', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/triage', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as TriageIndexResponse;
    expect(body.confidence_distribution.below_70).toBeGreaterThanOrEqual(1);
    const lowConf = body.page.items.find((v) => v.id === SEEDED_IDS.TRIAGE_IDS.LOW_CONFIDENCE);
    expect(lowConf).toBeDefined();
    expect(lowConf?.confidence).toBeLessThan(0.7);
    expect(lowConf?.needs_review).toBe(true);
  });

  test('[F27] unknown triage ID returns 404 JSON and non-UUID returns 400 or 404 (never 500)', async ({
    request,
    e2eMode,
  }) => {
    const unknownRes = await request.get(
      '/api/v1/kpi/triage/00000000-0000-4000-8000-000000000999',
      { headers: profileHeaders(e2eMode) },
    );
    expect(unknownRes.status()).toBe(404);
    expect(unknownRes.headers()['content-type']).toContain('application/json');

    const badIdRes = await request.get('/api/v1/kpi/triage/not-a-uuid', {
      headers: profileHeaders(e2eMode),
    });
    expect([400, 404]).toContain(badIdRes.status());
  });

  test('[F27] empty-db and single-run triage return 0 verdicts, untracked overturn_rate, and empty weekly_counts', async ({
    request,
    e2eMode,
  }) => {
    test.skip(e2eMode !== 'mock', 'Profile switching requires mock mode');
    for (const profile of ['empty-db', 'single-run'] as const) {
      const res = await request.get('/api/v1/kpi/triage', {
        headers: profileHeaders(e2eMode, profile),
      });
      expect(res.status()).toBe(200);
      const body = (await res.json()) as TriageIndexResponse;
      expect(body.summary.total_verdicts).toBe(0);
      expect(body.summary.overturn_rate.tracked).toBe(false);
      expect(body.weekly_counts).toEqual([]);
      expect(body.conflicts).toEqual([]);
      expect(body.page.items).toEqual([]);
    }
  });

  test('[F27] HTTP 500 error on /api/v1/kpi/triage recovers cleanly on Retry without page crash', async ({
    page,
    e2eMode,
    gotoKpi,
  }) => {
    test.skip(e2eMode !== 'mock', 'Route fault injection requires mock mode');
    let failNext = true;
    await page.route('**/api/v1/kpi/triage*', async (route) => {
      if (failNext) {
        failNext = false;
        await route.fulfill({
          status: 500,
          contentType: 'application/json',
          body: JSON.stringify({
            error: { code: 'INTERNAL_ERROR', message: 'Simulated triage upstream error' },
          }),
        });
        return;
      }
      await route.fallback();
    });

    await gotoKpi(ROUTES.KPI_TRIAGE);
    if (HAS_REAL_SPA) {
      await expect(page.locator('main')).toContainText(/failed|error|unavailable/i);
      await page.getByRole('button', { name: /retry/i }).click();
    } else {
      await page.reload({ waitUntil: 'domcontentloaded' });
    }
    await expect(page.locator('h1')).toContainText('AI triage');
    await expect(page.locator('main')).toContainText(/Data as of/i);
  });

  test('[F27] triage index and all seeded triage group detail endpoints never leak error_context sentinel secret', async ({
    request,
    e2eMode,
  }) => {
    const groupIds = [
      SEEDED_IDS.REPORT_GROUPS.CONFLICT_PR_40217_A,
      SEEDED_IDS.REPORT_GROUPS.CONFLICT_PR_40217_B,
      SEEDED_IDS.REPORT_GROUPS.PR_FALSE_RED_SPECIFIC,
      SEEDED_IDS.REPORT_GROUPS.PR_FALSE_RED_MAIN,
    ];
    const urls = ['/api/v1/kpi/triage', ...groupIds.map((id) => `/api/v1/kpi/triage/${id}`)];
    for (const url of urls) {
      const res = await request.get(url, { headers: profileHeaders(e2eMode) });
      expect(res.status()).toBe(200);
      const text = await res.text();
      expect(text).not.toContain(SENTINEL_MARKER);
      expect(text).not.toContain('error_context');
    }
  });

  // F28 (5 boundary tests)
  test('[F28] /api/v1/kpi/failures rejects flaky-only state=ongoing and sort=impact with 2 notices and safe fallback', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/failures?state=ongoing&sort=impact', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as FailuresIndexResponse;
    expect(body.notices.length).toBeGreaterThanOrEqual(2);
    for (const sig of body.page.items) {
      expect(['Active', 'Resurfaced']).toContain(sig.state);
    }
  });

  test('[F28] unknown failure signature ID returns 404 JSON and non-UUID returns 400 or 404', async ({
    request,
    e2eMode,
  }) => {
    const unknownRes = await request.get(
      '/api/v1/kpi/failures/00000000-0000-4000-8000-000000000999',
      { headers: profileHeaders(e2eMode) },
    );
    expect(unknownRes.status()).toBe(404);
    expect(unknownRes.headers()['content-type']).toContain('application/json');

    const badRes = await request.get('/api/v1/kpi/failures/not-a-uuid', {
      headers: profileHeaders(e2eMode),
    });
    expect([400, 404]).toContain(badRes.status());
  });

  test('[F28] /api/v1/kpi/failures paginates >=32 signatures via keyset cursor with zero duplicates and clamps limit=101', async ({
    request,
    e2eMode,
  }) => {
    const clampedRes = await request.get('/api/v1/kpi/failures?state=all&limit=101', {
      headers: profileHeaders(e2eMode),
    });
    expect(clampedRes.status()).toBe(200);
    const clampedJson = (await clampedRes.json()) as FailuresIndexResponse;
    expect(clampedJson.notices.some((n) => /100/.test(n))).toBe(true);
    expect(clampedJson.page.items.length).toBeLessThanOrEqual(100);

    const p1Res = await request.get('/api/v1/kpi/failures?state=all&limit=25', {
      headers: profileHeaders(e2eMode),
    });
    expect(p1Res.status()).toBe(200);
    const p1 = ((await p1Res.json()) as FailuresIndexResponse).page;
    expect(p1).toBeDefined();
    expect(p1.total_count).toBeGreaterThan(25);
    if (e2eMode === 'mock') {
      expect(p1.total_count).toBeGreaterThanOrEqual(32);
    }
    expect(p1.has_next).toBe(true);
    expect(p1.next_cursor).toBeTruthy();

    const p2Res = await request.get(
      `/api/v1/kpi/failures?state=all&limit=25&cursor=${encodeURIComponent(p1.next_cursor ?? '')}`,
      { headers: profileHeaders(e2eMode) },
    );
    expect(p2Res.status()).toBe(200);
    const p2 = ((await p2Res.json()) as FailuresIndexResponse).page;
    expect(p2).toBeDefined();
    const p1Ids = new Set(p1.items.map((s) => s.signature_id));
    for (const s of p2.items) {
      expect(p1Ids.has(s.signature_id)).toBe(false);
    }
    expect(p2.prev_cursor).toBeTruthy();
  });

  test('[F28] empty-db and HTTP 500 error on /api/v1/kpi/failures degrade/recover cleanly', async ({
    page,
    request,
    e2eMode,
    gotoKpi,
  }) => {
    test.skip(e2eMode !== 'mock', 'Profile switching requires mock mode');
    const emptyRes = await request.get('/api/v1/kpi/failures?state=all', {
      headers: profileHeaders(e2eMode, 'empty-db'),
    });
    expect(emptyRes.status()).toBe(200);
    const emptyJson = (await emptyRes.json()) as FailuresIndexResponse;
    expect(emptyJson.page.items).toEqual([]);
    expect(emptyJson.shared_root_causes).toEqual([]);

    let failNext = true;
    await page.route('**/api/v1/kpi/failures*', async (route) => {
      if (failNext) {
        failNext = false;
        await route.fulfill({
          status: 500,
          contentType: 'application/json',
          body: JSON.stringify({
            error: { code: 'INTERNAL_ERROR', message: 'Simulated failures upstream error' },
          }),
        });
        return;
      }
      await route.fallback();
    });

    await gotoKpi(ROUTES.KPI_FAILURES);
    if (HAS_REAL_SPA) {
      await expect(page.locator('main')).toContainText(/failed|error|unavailable/i);
      await page.getByRole('button', { name: /retry/i }).click();
    } else {
      await page.reload({ waitUntil: 'domcontentloaded' });
    }
    await expect(page.locator('h1')).toContainText('Failure patterns');
    await expect(page.locator('main')).toContainText(/Data as of/i);
  });

  test('[F28] single-run failure signature reports null latest_verdict on list and detail endpoints', async ({
    request,
    e2eMode,
  }) => {
    test.skip(e2eMode !== 'mock', 'Profile switching requires mock mode');
    const listRes = await request.get('/api/v1/kpi/failures?state=all', {
      headers: profileHeaders(e2eMode, 'single-run'),
    });
    expect(listRes.status()).toBe(200);
    const listJson = (await listRes.json()) as FailuresIndexResponse;
    expect(listJson.page.items.length).toBe(1);
    expect(listJson.page.items[0]?.latest_verdict_label).toBeNull();

    const detailRes = await request.get(
      `/api/v1/kpi/failures/${SEEDED_IDS.SIGNATURES.SINGLE_RUN_SIG}`,
      { headers: profileHeaders(e2eMode, 'single-run') },
    );
    expect(detailRes.status()).toBe(200);
    const detailJson = (await detailRes.json()) as FailureDetailResponse;
    expect(detailJson.latest_verdict).toBeNull();
  });

  test.describe('Real SPA UI boundary checks (F26)', () => {
    test.skip(!HAS_REAL_SPA, 'Requires real React SPA (TSIO_BASE_URL or TSIO_E2E_MODE=live)');

    test('[F26] Create Jira ticket action activates prefilled Jira creation UI without page errors', async ({
      page,
      gotoKpi,
    }) => {
      const pageErrors: string[] = [];
      page.on('pageerror', (err) => pageErrors.push(err.message));
      await gotoKpi(`${ROUTES.KPI_TESTS}/${SEEDED_IDS.TESTS.FLAKY_ONGOING}`);
      const jiraBtn = page
        .getByRole('button', { name: /Create Jira ticket/i })
        .or(page.getByRole('link', { name: /Create Jira ticket/i }))
        .first();
      await expect(jiraBtn).toBeVisible();
      await jiraBtn.click();
      expect(pageErrors).toEqual([]);
    });

    test('[F26] 30-run history squares include clickable links or interactive elements to run reports', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(`${ROUTES.KPI_TESTS}/${SEEDED_IDS.TESTS.FLAKY_ONGOING}`);
      const runSquareLink = page.locator(`main a[href*="/reports"]`).first();
      await expect(runSquareLink).toBeVisible();
    });
  });
});
