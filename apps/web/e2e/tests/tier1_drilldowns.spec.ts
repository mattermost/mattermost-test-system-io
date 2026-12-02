import type {
  FalseRedResponse,
  MetricDetailResponse,
  RepoDrilldownResponse,
} from '../fixtures/contracts.ts';
import {
  REPO_LABELS,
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

test.describe('Tier 1 — Metric Detail, Repo Drill-Down & PR False-Red Detail (F22–F24)', () => {
  // F22
  test('[F22] GET /api/v1/kpi/main-pass, /first-try, and /run-time return complete MetricDetailResponse panels', async ({
    request,
    e2eMode,
  }) => {
    const endpoints = [
      { path: '/api/v1/kpi/main-pass', metric: 'main_pass_rate' },
      { path: '/api/v1/kpi/first-try', metric: 'first_try_test_rate' },
      { path: '/api/v1/kpi/run-time', metric: 'pr_run_time_p50_ms' },
    ] as const;

    for (const ep of endpoints) {
      const res = await request.get(ep.path, { headers: profileHeaders(e2eMode) });
      expect(res.status()).toBe(200);
      const body = (await res.json()) as MetricDetailResponse;
      expect(body.metric).toBe(ep.metric);
      expect(body.hero.error).toBeNull();
      expect(body.hero.data?.metric).toBe(ep.metric);
      expect(body.weekly_trend.error).toBeNull();
      expect(body.failure_share_by_repo.error).toBeNull();
      expect(body.lanes.error).toBeNull();
      expect(body.top_reasons.error).toBeNull();
      expect(body.failed_runs.error).toBeNull();
    }
  });

  test('[F22] metric detail lanes panel includes both graded lanes and <5-run ungraded lanes', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/main-pass', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as MetricDetailResponse;
    const lanes = body.lanes.data?.items ?? [];
    expect(lanes.length).toBeGreaterThan(0);
    const graded = lanes.filter((l) => l.runs_count >= 5 && l.grade.status !== 'not_applicable');
    const ungraded = lanes.filter((l) => l.runs_count < 5 && l.grade.status === 'not_applicable');
    expect(graded.length).toBeGreaterThan(0);
    expect(ungraded.length).toBeGreaterThan(0);
  });

  test('[F22] metric detail failure_share_by_repo and failed_runs carry valid repo and report links', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/main-pass', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as MetricDetailResponse;
    const shares = body.failure_share_by_repo.data ?? [];
    expect(shares.length).toBeGreaterThan(0);
    for (const share of shares) {
      expect(share.repository.length).toBeGreaterThan(0);
      expect(share.total).toBeGreaterThan(0);
    }
    const failedRuns = body.failed_runs.data ?? [];
    expect(failedRuns.length).toBeGreaterThan(0);
    for (const run of failedRuns) {
      expect(run.run_url.startsWith('/reports')).toBe(true);
    }
  });

  // F23
  test('[F23] GET /api/v1/kpi/repos/{repo} returns repo drill-down data for all 3 repos', async ({
    request,
    e2eMode,
  }) => {
    for (const repoSlug of [REPOS.DESKTOP, REPOS.WEB_SERVER, REPOS.MOBILE]) {
      const res = await request.get(`/api/v1/kpi/repos/${encodeURIComponent(repoSlug)}`, {
        headers: profileHeaders(e2eMode),
      });
      expect(res.status()).toBe(200);
      const body = (await res.json()) as RepoDrilldownResponse;
      expect(body.repository).toBe(repoSlug);
      expect(body.header.data?.display_name).toBe(REPO_LABELS[repoSlug]);
      expect(body.tiles.data?.length).toBe(5);
      expect(body.lanes.error).toBeNull();
      expect(body.top_failures.error).toBeNull();
      expect(body.top_flaky.error).toBeNull();
    }
  });

  test('[F23] Mobile repo drill-down exposes android and ios available_platforms and platform_comparison', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get(`/api/v1/kpi/repos/${encodeURIComponent(REPOS.MOBILE)}`, {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as RepoDrilldownResponse;
    expect([...(body.header.data?.available_platforms ?? [])].sort()).toEqual(['android', 'ios']);
    const platforms = body.platform_comparison.data ?? [];
    expect(platforms.map((p) => p.platform).sort()).toEqual(['android', 'ios']);
    for (const p of platforms) {
      expect(p.runs_count).toBeGreaterThan(0);
    }
  });

  test('[F23] unorchestrated Desktop and Mobile drill-downs mark pr_run_time_p50_ms as Not tracked', async ({
    request,
    e2eMode,
  }) => {
    for (const slug of [REPOS.DESKTOP, REPOS.MOBILE]) {
      const res = await request.get(`/api/v1/kpi/repos/${encodeURIComponent(slug)}`, {
        headers: profileHeaders(e2eMode),
      });
      expect(res.status()).toBe(200);
      const body = (await res.json()) as RepoDrilldownResponse;
      expect(body.header.data?.is_orchestrated).toBe(false);
      const runTimeTile = (body.tiles.data ?? []).find((t) => t.metric === 'pr_run_time_p50_ms');
      expect(runTimeTile).toBeDefined();
      expect(runTimeTile?.value).toBeNull();
      expect(runTimeTile?.grade.status).toBe('not_applicable');
      expect(runTimeTile?.grade.label).toBe('Not tracked');
    }
  });

  // F24
  test('[F24] GET /api/v1/kpi/false-red returns hero, by_repo, attribution, false_reds, and tests_behind_false_reds', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/false-red', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as FalseRedResponse;
    expect(body.hero.grade).toBeDefined();
    expect(body.hero.definition.toLowerCase()).toContain('red pr');
    expect(body.by_repo.length).toBeGreaterThanOrEqual(3);
    expect(body.attribution.length).toBeGreaterThanOrEqual(3);
    expect(body.false_reds.items).toBeDefined();
    expect(body.tests_behind_false_reds).toBeDefined();
    expect(body.unsettled_red_lanes).toBeGreaterThanOrEqual(1);
    expect(body.settled_after_hours).toBe(24);
  });

  test('[F24] false-red attribution covers flaky_rerun, shared_or_main, and pr_specific with /reports links', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/false-red', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as FalseRedResponse;
    const buckets = body.attribution;
    for (const cause of ['flaky_rerun', 'shared_or_main', 'pr_specific'] as const) {
      const bucket = buckets.find((b) => b.cause === cause);
      expect(bucket).toBeDefined();
      expect(bucket?.count).toBeGreaterThanOrEqual(1);
      expect(bucket?.reports_href).toContain(`cause=${cause}`);
    }
  });

  test('[F24] false-red runs list PR #10394 with flaky test MM-T5102 linking via test_id', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/false-red', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as FalseRedResponse;
    const runs = body.false_reds.items;
    const pr10394 = runs.find((r) => r.gh_pr_number === SEEDED_IDS.PR_NUMBERS.FALSE_RED_RERUN);
    expect(pr10394).toBeDefined();
    expect(pr10394?.cause === 'flaky_rerun' || pr10394?.reason === 'went_green_on_rerun').toBe(
      true,
    );
    expect(pr10394?.run_url.startsWith('/reports')).toBe(true);
    const behind = body.tests_behind_false_reds;
    expect(behind.length).toBeGreaterThan(0);
    expect(behind.some((t) => t.test_id === SEEDED_IDS.TESTS.FALSE_RED_CAUSE)).toBe(true);
    for (const t of behind) {
      expect(t.test_id).toMatch(/^[0-9a-f-]{36}$/i);
    }
  });

  test.describe('Real SPA UI checks (F22–F24)', () => {
    test.skip(!HAS_REAL_SPA, 'Requires real React SPA (TSIO_BASE_URL or TSIO_E2E_MODE=live)');

    test('[F22] /kpi/main-pass UI renders hero card, How this is measured box, and failure share', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_MAIN_PASS);
      const main = page.locator('main');
      await expect(main).toContainText('Main pass rate');
      await expect(main).toContainText(/How this is measured/i);
      await expect(main).toContainText(/Where the .* failed runs come from/i);
    });

    test('[F22] /kpi/main-pass UI links Failed main runs to /reports and expands 100% lanes', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_MAIN_PASS);
      const reportsLink = page
        .locator(`main a[href^="${ROUTES.REPORTS}?event=main&status=failed"]`)
        .first();
      await expect(reportsLink).toBeVisible();
      const showAllBtn = page.getByRole('button', { name: /Show all .* lanes/i }).first();
      if ((await showAllBtn.count()) > 0) {
        await showAllBtn.click();
        await expect(page.locator('main')).toContainText('playwright-full');
      }
    });

    test('[F23] /kpi?repo=mattermost%2Fmattermost-mobile UI renders Mobile breadcrumb, Not tracked tile, and Android vs iOS', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(`${ROUTES.KPI_OVERVIEW}?repo=${encodeURIComponent(REPOS.MOBILE)}`);
      await expect(page.locator('nav[aria-label="Breadcrumb"]')).toContainText('KPIs');
      await expect(page.locator('main h1').first()).toContainText('Mobile');
      await expect(page.locator('main')).toContainText('Not tracked');
      await expect(page.locator('main')).toContainText(/Android vs iOS/i);
    });

    test('[F23] repo drill-down UI renders Lanes table and repo-scoped failure/flaky footer links', async ({
      page,
      gotoKpi,
    }) => {
      const encodedRepo = encodeURIComponent(REPOS.MOBILE);
      await gotoKpi(`${ROUTES.KPI_OVERVIEW}?repo=${encodedRepo}`);
      await expect(page.locator('main')).toContainText('Lanes');
      await expect(
        page.locator(`main a[href*="${ROUTES.KPI_FAILURES}?repo=${encodedRepo}"]`).first(),
      ).toBeVisible();
      await expect(
        page.locator(`main a[href*="${ROUTES.KPI_FLAKY}?repo=${encodedRepo}"]`).first(),
      ).toBeVisible();
    });

    test("[F24] /kpi/false-red UI renders hero card, What's a false red? box, and unsettled note", async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_FALSE_RED);
      const main = page.locator('main');
      await expect(main).toContainText('PR false-red rate');
      await expect(main).toContainText(/What's a false red\?/i);
      await expect(main).toContainText(/24h/i);
    });

    test('[F24] /kpi/false-red UI renders clickable 3-way attribution cards linking to /reports', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_FALSE_RED);
      for (const cause of ['flaky_rerun', 'shared_or_main', 'pr_specific']) {
        await expect(
          page.locator(`main a[href*="${ROUTES.REPORTS}"][href*="cause=${cause}"]`).first(),
        ).toBeVisible();
      }
    });
  });
});
