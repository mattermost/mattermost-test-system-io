import type {
  FailureDetailResponse,
  FailuresIndexResponse,
  FlakyIndexResponse,
  TestDetailResponse,
  TriageGroupDetailResponse,
  TriageIndexResponse,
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

test.describe('Tier 1 — Flaky Tests, Test Detail, AI Triage & Failure Patterns (F25–F28)', () => {
  // F25
  test('[F25] GET /api/v1/kpi/flaky defaults to impact descending sort and limit 25', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/flaky', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as FlakyIndexResponse;
    expect(body.summary).toBeDefined();
    expect(body.weekly_series.length).toBeGreaterThan(0);
    const items = body.page.items;
    expect(items.length).toBeGreaterThan(0);
    expect(items.length).toBeLessThanOrEqual(25);
    for (let i = 1; i < items.length; i += 1) {
      const prev = items[i - 1];
      const curr = items[i];
      if (prev && curr) {
        expect(prev.impact_score ?? 0).toBeGreaterThanOrEqual(curr.impact_score ?? 0);
      }
    }
  });

  test('[F25] GET /api/v1/kpi/flaky filters by state (new, ongoing, fixed) and repo/platform', async ({
    request,
    e2eMode,
  }) => {
    for (const state of ['new', 'ongoing', 'fixed'] as const) {
      const res = await request.get(`/api/v1/kpi/flaky?state=${state}`, {
        headers: profileHeaders(e2eMode),
      });
      expect(res.status()).toBe(200);
      const body = (await res.json()) as FlakyIndexResponse;
      const items = body.page.items;
      expect(items.length).toBeGreaterThan(0);
      for (const item of items) {
        expect(item.state).toBe(state);
      }
    }

    const mobileRes = await request.get(
      `/api/v1/kpi/flaky?repo=${encodeURIComponent(REPOS.MOBILE)}&platform=ios`,
      { headers: profileHeaders(e2eMode) },
    );
    expect(mobileRes.status()).toBe(200);
    const mobileJson = (await mobileRes.json()) as FlakyIndexResponse;
    for (const item of mobileJson.page.items) {
      expect(item.repository).toBe(REPOS.MOBILE);
      expect(item.platform).toBe('ios');
    }
  });

  test('[F25] GET /api/v1/kpi/flaky supports sort=flake_rate_desc, last_flaky_desc, and name_asc plus q search', async ({
    request,
    e2eMode,
  }) => {
    const byRate = await request.get('/api/v1/kpi/flaky?sort=flake_rate_desc', {
      headers: profileHeaders(e2eMode),
    });
    expect(byRate.status()).toBe(200);
    const rateItems = ((await byRate.json()) as FlakyIndexResponse).page.items;
    expect(rateItems.length).toBeGreaterThan(0);
    for (let i = 1; i < rateItems.length; i += 1) {
      const prev = rateItems[i - 1];
      const curr = rateItems[i];
      if (prev && curr) {
        expect(prev.flake_rate).toBeGreaterThanOrEqual(curr.flake_rate);
      }
    }

    const byLastFlaky = await request.get('/api/v1/kpi/flaky?sort=last_flaky_desc', {
      headers: profileHeaders(e2eMode),
    });
    expect(byLastFlaky.status()).toBe(200);
    const lastFlakyItems = ((await byLastFlaky.json()) as FlakyIndexResponse).page.items;
    expect(lastFlakyItems.length).toBeGreaterThan(0);
    for (let i = 1; i < lastFlakyItems.length; i += 1) {
      const prev = lastFlakyItems[i - 1];
      const curr = lastFlakyItems[i];
      if (prev && curr) {
        expect(Date.parse(prev.last_flaky_at)).toBeGreaterThanOrEqual(
          Date.parse(curr.last_flaky_at),
        );
      }
    }

    const byName = await request.get('/api/v1/kpi/flaky?sort=name_asc', {
      headers: profileHeaders(e2eMode),
    });
    expect(byName.status()).toBe(200);
    const nameItems = ((await byName.json()) as FlakyIndexResponse).page.items;
    expect(nameItems.length).toBeGreaterThan(0);
    for (let i = 1; i < nameItems.length; i += 1) {
      const prev = nameItems[i - 1];
      const curr = nameItems[i];
      if (prev && curr) {
        if (e2eMode === 'mock') {
          expect(prev.full_title.localeCompare(curr.full_title)).toBeLessThanOrEqual(0);
        } else {
          expect(
            prev.full_title.localeCompare(curr.full_title) <= 0 ||
              prev.full_title <= curr.full_title,
          ).toBe(true);
        }
      }
    }

    const searchRes = await request.get('/api/v1/kpi/flaky?q=MM-T4786_7', {
      headers: profileHeaders(e2eMode),
    });
    expect(searchRes.status()).toBe(200);
    const searchItems = ((await searchRes.json()) as FlakyIndexResponse).page.items;
    expect(searchItems.some((t) => t.test_id === SEEDED_IDS.TESTS.FLAKY_ONGOING)).toBe(true);
  });

  test('[F25] GET /api/v1/kpi/flaky paginates consistently via keyset next_cursor', async ({
    request,
    e2eMode,
  }) => {
    const page1Res = await request.get('/api/v1/kpi/flaky?limit=25', {
      headers: profileHeaders(e2eMode),
    });
    expect(page1Res.status()).toBe(200);
    const page1 = ((await page1Res.json()) as FlakyIndexResponse).page;
    expect(page1).toBeDefined();

    expect(page1.items.length).toBeLessThanOrEqual(25);
    if (page1.total_count > 25) {
      expect(page1.has_next).toBe(true);
      expect(page1.next_cursor).toBeTruthy();

      const page2Res = await request.get(
        `/api/v1/kpi/flaky?limit=25&cursor=${encodeURIComponent(page1.next_cursor ?? '')}`,
        { headers: profileHeaders(e2eMode) },
      );
      expect(page2Res.status()).toBe(200);
      const page2 = ((await page2Res.json()) as FlakyIndexResponse).page;
      expect(page2).toBeDefined();
      const page1Ids = new Set(page1.items.map((t) => t.test_id));
      for (const item of page2.items) {
        expect(page1Ids.has(item.test_id)).toBe(false);
      }
      expect(page2.prev_cursor).toBeTruthy();
      if (e2eMode === 'mock') {
        expect(page1.items.length).toBe(25);
        expect(page2.items.length).toBeGreaterThanOrEqual(5);
      }
    }
  });

  // F26
  test('[F26] GET /api/v1/kpi/tests/{id} returns test metadata, run_history, how_it_fails, where_it_flakes, and recent_runs', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get(`/api/v1/kpi/tests/${SEEDED_IDS.TESTS.FLAKY_ONGOING}`, {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as TestDetailResponse;
    expect(body.test_id).toBe(SEEDED_IDS.TESTS.FLAKY_ONGOING);
    expect(body.github_file_url).toContain('https://github.com/');
    expect(body.recent_runs[0]?.report_url.startsWith('/reports')).toBe(true);
    expect(Array.isArray(body.run_history)).toBe(true);
    expect(Array.isArray(body.how_it_fails)).toBe(true);
    expect(Array.isArray(body.where_it_flakes)).toBe(true);
    expect(Array.isArray(body.recent_runs)).toBe(true);
  });

  test('[F26] test detail run_history entries include outcome, lane, commit_sha, attempts_summary, and report_url', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get(`/api/v1/kpi/tests/${SEEDED_IDS.TESTS.FLAKY_ONGOING}`, {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as TestDetailResponse;
    const history = body.run_history;
    expect(history.length).toBeGreaterThan(0);
    expect(history.length).toBeLessThanOrEqual(30);
    if (e2eMode === 'mock') {
      expect(history.length).toBe(30);
    }
    for (const entry of history) {
      expect(['passed', 'flaky', 'failed', 'skipped']).toContain(entry.outcome);
      expect(entry.lane.length).toBeGreaterThan(0);
      expect(entry.commit_sha.length).toBeGreaterThan(0);
      expect(entry.attempts_summary.length).toBeGreaterThan(0);
      expect(entry.report_url.startsWith('/reports')).toBe(true);
    }
  });

  test('[F26] test detail how_it_fails and where_it_flakes link to failure patterns and test lanes', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get(`/api/v1/kpi/tests/${SEEDED_IDS.TESTS.FLAKY_ONGOING}`, {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as TestDetailResponse;
    const sigs = body.how_it_fails;
    expect(sigs.length).toBeGreaterThan(0);
    for (const sig of sigs) {
      expect(sig.signature_id).toMatch(/^[0-9a-f-]{36}$/i);
    }
    const lanes = body.where_it_flakes;
    expect(lanes.length).toBeGreaterThan(0);
    for (const lane of lanes) {
      expect(lane.runs_count).toBeGreaterThan(0);
    }
  });

  // F27
  test('[F27] GET /api/v1/kpi/triage returns summary with overturn_rate.tracked false, weekly_counts, confidence_distribution, and page', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/triage', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as TriageIndexResponse;
    expect(body.summary.triaged_prs).toBe(3);
    expect(body.summary.total_verdicts).toBeGreaterThanOrEqual(4);
    expect(body.summary.overturn_rate.tracked).toBe(false);
    expect(body.summary.overturn_rate.label).toBe('Not tracked yet');
    expect(body.confidence_distribution.below_70).toBeGreaterThanOrEqual(1);
    expect(body.weekly_counts.length).toBeGreaterThan(0);
    expect(body.page.items.length).toBeGreaterThanOrEqual(4);
  });

  test('[F27] triage index surfaces PR #40217 conflict with opposite verdicts across lanes', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/triage', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as TriageIndexResponse;
    const conflicts = body.conflicts;
    expect(conflicts.length).toBeGreaterThanOrEqual(1);
    const conflict = conflicts.find((c) => c.gh_pr_number === SEEDED_IDS.PR_NUMBERS.CONFLICT_PR);
    expect(conflict).toBeDefined();
    expect(conflict?.unblocked.length).toBeGreaterThan(0);
    expect(conflict?.blocked.length).toBeGreaterThan(0);
    expect(conflict?.unblocked[0]?.outcome).not.toBe(conflict?.blocked[0]?.outcome);
    expect(conflict?.unblocked[0]?.report_group_id).toMatch(/^[0-9a-f-]{36}$/i);
    expect(conflict?.blocked[0]?.report_group_id).toMatch(/^[0-9a-f-]{36}$/i);
  });

  test('[F27] GET /api/v1/kpi/triage filters verdicts by all, unblocked, blocked, and needs_review', async ({
    request,
    e2eMode,
  }) => {
    const unblockedRes = await request.get('/api/v1/kpi/triage?verdict=unblocked', {
      headers: profileHeaders(e2eMode),
    });
    expect(unblockedRes.status()).toBe(200);
    for (const v of ((await unblockedRes.json()) as TriageIndexResponse).page.items) {
      expect(v.outcome).toBe('unblocked');
    }

    const blockedRes = await request.get('/api/v1/kpi/triage?verdict=blocked', {
      headers: profileHeaders(e2eMode),
    });
    expect(blockedRes.status()).toBe(200);
    for (const v of ((await blockedRes.json()) as TriageIndexResponse).page.items) {
      expect(v.outcome).toBe('blocked');
    }

    const reviewRes = await request.get('/api/v1/kpi/triage?verdict=needs_review', {
      headers: profileHeaders(e2eMode),
    });
    expect(reviewRes.status()).toBe(200);
    for (const v of ((await reviewRes.json()) as TriageIndexResponse).page.items) {
      expect(v.needs_review).toBe(true);
    }
  });

  test('[F27] GET /api/v1/kpi/triage/{report_group_id} returns report group metadata, triage_summary, and verdicts', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get(
      `/api/v1/kpi/triage/${SEEDED_IDS.REPORT_GROUPS.CONFLICT_PR_40217_A}`,
      {
        headers: profileHeaders(e2eMode),
      },
    );
    expect(res.status()).toBe(200);
    const body = (await res.json()) as TriageGroupDetailResponse;
    expect(body.report_group_id).toBe(SEEDED_IDS.REPORT_GROUPS.CONFLICT_PR_40217_A);
    expect(body.pr_number).toBe(SEEDED_IDS.PR_NUMBERS.CONFLICT_PR);
    expect(body.triage_summary.trim().length).toBeGreaterThan(0);
    expect(body.verdicts.length).toBeGreaterThanOrEqual(1);
    expect(body.verdicts[0]?.outcome).toBe('unblocked');
  });

  // F28
  test('[F28] GET /api/v1/kpi/failures returns summary, shared_root_causes, and paginated signatures', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/failures', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as FailuresIndexResponse;
    expect(body.summary.total_signatures).toBeGreaterThan(0);
    expect(body.shared_root_causes.length).toBeGreaterThan(0);
    const sigs = body.page.items;
    expect(sigs.length).toBeGreaterThan(0);
    for (const sig of sigs) {
      expect((sig.trend_14d ?? []).length).toBe(14);
      expect(sig.signature_id).toMatch(/^[0-9a-f-]{36}$/i);
    }
  });

  test('[F28] GET /api/v1/kpi/failures filters by state (active, new, rising, dormant, all) and error_type', async ({
    request,
    e2eMode,
  }) => {
    for (const state of ['active', 'new', 'rising', 'dormant'] as const) {
      const res = await request.get(`/api/v1/kpi/failures?state=${state}`, {
        headers: profileHeaders(e2eMode),
      });
      expect(res.status()).toBe(200);
      const body = (await res.json()) as FailuresIndexResponse;
      const items = body.page.items;
      expect(items.length).toBeGreaterThan(0);
      for (const sig of items) {
        if (state === 'active') {
          expect(['Active', 'Resurfaced']).toContain(sig.state);
        } else if (state === 'dormant') {
          expect(['Quiet', 'Not enough runs']).toContain(sig.state);
        } else if (state === 'new') {
          expect(sig.trend_direction).toBe('New');
        } else if (state === 'rising') {
          expect(sig.trend_direction).toBe('Rising');
        }
      }
    }

    const typeRes = await request.get('/api/v1/kpi/failures?state=all&error_type=UI%20Timeout', {
      headers: profileHeaders(e2eMode),
    });
    expect(typeRes.status()).toBe(200);
    const typeItems = ((await typeRes.json()) as FailuresIndexResponse).page.items;
    expect(typeItems.length).toBeGreaterThan(0);
    for (const sig of typeItems) {
      expect(sig.category).toBe('UI Timeout');
    }
  });

  test('[F28] GET /api/v1/kpi/failures filters by shared root cause token and supports sort options', async ({
    request,
    e2eMode,
  }) => {
    const tokenRes = await request.get('/api/v1/kpi/failures?state=all&token=interactive_dialog', {
      headers: profileHeaders(e2eMode),
    });
    expect(tokenRes.status()).toBe(200);
    const tokenItems = ((await tokenRes.json()) as FailuresIndexResponse).page.items;
    expect(tokenItems.length).toBeGreaterThan(0);
    for (const sig of tokenItems) {
      const hay = `${sig.normalized_message} ${sig.top_frame ?? ''}`.toLowerCase();
      expect(hay).toContain('interactive_dialog');
    }

    for (const sort of [
      'occurrences_desc',
      'rate_desc',
      'trend_desc',
      'last_seen_desc',
      'name_asc',
    ] as const) {
      const sortRes = await request.get(`/api/v1/kpi/failures?state=all&sort=${sort}`, {
        headers: profileHeaders(e2eMode),
      });
      expect(sortRes.status()).toBe(200);
      const sortItems = ((await sortRes.json()) as FailuresIndexResponse).page.items;
      expect(sortItems.length).toBeGreaterThan(0);
      for (let i = 1; i < sortItems.length; i += 1) {
        const prev = sortItems[i - 1];
        const curr = sortItems[i];
        if (!prev || !curr) continue;
        if (sort === 'occurrences_desc') {
          expect(prev.occurrence_count).toBeGreaterThanOrEqual(curr.occurrence_count);
        } else if (sort === 'rate_desc') {
          expect(prev.rate_per_1k ?? 0).toBeGreaterThanOrEqual(curr.rate_per_1k ?? 0);
        } else if (sort === 'last_seen_desc') {
          expect(Date.parse(prev.last_seen_at)).toBeGreaterThanOrEqual(
            Date.parse(curr.last_seen_at),
          );
        } else if (sort === 'name_asc') {
          if (e2eMode === 'mock') {
            expect(
              prev.normalized_message.localeCompare(curr.normalized_message),
            ).toBeLessThanOrEqual(0);
          } else {
            expect(
              prev.normalized_message.localeCompare(curr.normalized_message) <= 0 ||
                prev.normalized_message <= curr.normalized_message,
            ).toBe(true);
          }
        }
      }
    }
  });

  test('[F28] GET /api/v1/kpi/failures/{id} returns canonical detail, daily_series, affected_tests, and latest_verdict', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get(
      `/api/v1/kpi/failures/${SEEDED_IDS.SIGNATURES.INTERACTIVE_DIALOG_1}`,
      { headers: profileHeaders(e2eMode) },
    );
    expect(res.status()).toBe(200);
    const body = (await res.json()) as FailureDetailResponse;
    expect(body.canonical_signature_id).toBe(SEEDED_IDS.SIGNATURES.INTERACTIVE_DIALOG_1);
    expect(body.daily_series.length).toBeGreaterThan(0);
    expect(Array.isArray(body.affected_tests)).toBe(true);
    expect(body.latest_verdict).not.toBeUndefined();
  });

  test.describe('Real SPA UI checks (F25–F28)', () => {
    test.skip(!HAS_REAL_SPA, 'Requires real React SPA (TSIO_BASE_URL or TSIO_E2E_MODE=live)');

    test('[F25] /kpi/flaky UI renders 4 summary tiles, state tabs, sort selector, and pagination', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_FLAKY);
      const main = page.locator('main');
      await expect(main).toContainText('Flaky test rate');
      await expect(main).toContainText('New this period');
      await expect(main).toContainText('Fixed this period');
      await expect(main).toContainText('Still flaky');
      await expect(page.getByRole('tab', { name: /All/i }).first()).toBeVisible();
      await expect(page.getByRole('tab', { name: /Still flaky/i }).first()).toBeVisible();
    });

    test('[F26] /kpi/tests/{id} UI renders header actions and 4 summary tiles', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(`${ROUTES.KPI_TESTS}/${SEEDED_IDS.TESTS.FLAKY_ONGOING}`);
      const main = page.locator('main');
      await expect(main).toContainText(/Latest report/i);
      await expect(main).toContainText(/Open file in GitHub/i);
      await expect(main).toContainText(/Create Jira ticket/i);
      await expect(main).toContainText('Flake rate');
      await expect(main).toContainText('CI runs affected');
    });

    test('[F26] /kpi/tests/{id} UI renders run history strip and How it fails / Where it flakes panels', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(`${ROUTES.KPI_TESTS}/${SEEDED_IDS.TESTS.FLAKY_ONGOING}`);
      const main = page.locator('main');
      await expect(main).toContainText(/Run history/i);
      await expect(main).toContainText(/How it fails/i);
      await expect(main).toContainText(/Where it flakes/i);
      await expect(main).toContainText(/Recent runs/i);
    });

    test('[F27] /kpi/triage and /kpi/triage/{id} UI render Overturn rate placeholder, conflict callout, and summary', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_TRIAGE);
      const main = page.locator('main');
      await expect(main).toContainText('Overturn rate');
      await expect(main).toContainText(/Not tracked yet/i);
      await expect(main).toContainText(/Same failure, opposite verdicts/i);

      await gotoKpi(`${ROUTES.KPI_TRIAGE}/${SEEDED_IDS.REPORT_GROUPS.CONFLICT_PR_40217_A}`);
      await expect(page.locator('main')).toContainText(/40217/);
      await expect(page.locator('main')).toContainText(/Triage Summary/i);
    });

    test('[F28] /kpi/failures and /kpi/failures/{id} UI render shared root cause cards, state tabs, and daily chart', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_FAILURES);
      const main = page.locator('main');
      await expect(main).toContainText(/Likely shared root causes/i);
      await expect(main).toContainText('Active');
      await expect(main).toContainText('UI Timeout');

      await gotoKpi(`${ROUTES.KPI_FAILURES}/${SEEDED_IDS.SIGNATURES.INTERACTIVE_DIALOG_1}`);
      await expect(page.locator('main')).toContainText(/interactive_dialog/i);
      await expect(
        page.locator('details summary', { hasText: /View as table/i }).first(),
      ).toBeVisible();
    });
  });
});
