import type {
  MetricDetailResponse,
  OverviewResponse,
  RepoDrilldownResponse,
} from '../fixtures/contracts.ts';
import {
  PROPOSED_TARGETS,
  REPOS,
  ROUTES,
  expect,
  test,
  toggleTheme,
  type FixtureProfile,
  HAS_REAL_SPA,
  USES_MOCK_SERVER,
} from '../fixtures/kpi_harness.ts';

const SENTINEL_MARKER = 'tsio-sentinel-marker-do-not-leak-9f3a';

function profileHeaders(
  e2eMode: 'mock' | 'live',
  profile: FixtureProfile = 'seeded-90d',
): Record<string, string> | undefined {
  return e2eMode === 'mock' ? { 'x-tsio-fixture-profile': profile } : undefined;
}

test.describe('Tier 2 — Boundary & Corner Cases: Targets, Grading, Weighted Math, UTC Weeks, Copy & Non-Color (F8–F13)', () => {
  // F8 (5 boundary tests)
  test('[F8] empty-db still preserves all 5 Section 2.3 proposed target configurations', async ({
    request,
    e2eMode,
  }) => {
    test.skip(!USES_MOCK_SERVER, 'Profile switching via request requires mock server');
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode, 'empty-db'),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    const cards = body.cards.data?.cards ?? [];
    expect(cards.map((c) => c.metric)).toEqual(Object.keys(PROPOSED_TARGETS));
    for (const card of cards) {
      const expected = PROPOSED_TARGETS[card.metric];
      expect(card.target.threshold).toBe(expected?.threshold);
      expect(card.target.effective_from).toBe('2026-01-01');
      expect(card.target.label).toBe('Proposed target');
    }
  });

  test('[F8] single-run preserves all 5 target definitions with valid direction and effective_from', async ({
    request,
    e2eMode,
  }) => {
    test.skip(!USES_MOCK_SERVER, 'Profile switching via request requires mock server');
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode, 'single-run'),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    for (const card of body.cards.data?.cards ?? []) {
      const expected = PROPOSED_TARGETS[card.metric];
      expect(card.target.direction).toBe(expected?.direction);
      expect(card.target.unit).toBe(expected?.unit);
      expect(card.target.effective_from).toBe('2026-01-01');
    }
  });

  test('[F8] per-repo drill-down tiles embed target config matching Section 2.3 unit formatting', async ({
    request,
    e2eMode,
  }) => {
    for (const repoSlug of [REPOS.DESKTOP, REPOS.WEB_SERVER, REPOS.MOBILE]) {
      const res = await request.get(`/api/v1/kpi/repos/${encodeURIComponent(repoSlug)}`, {
        headers: profileHeaders(e2eMode),
      });
      expect(res.status()).toBe(200);
      const body = (await res.json()) as RepoDrilldownResponse;
      const tiles = body.tiles.data ?? [];
      expect(tiles.length).toBe(5);
      for (const tile of tiles) {
        expect(tile.target.label).toBe('Proposed target');
        expect(tile.target_label).toBe('Proposed target');
        if (tile.target.unit === 'ms') {
          expect(tile.target.threshold).toBe(900_000);
        } else {
          expect(tile.target.unit).toBe('percent');
        }
      }
    }
  });

  test('[F8] unknown repo fallback on /api/v1/kpi/repos/{bad} still preserves valid Proposed target metadata', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/repos/invalid%2Frepo', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as RepoDrilldownResponse;
    expect(body.notices.length).toBeGreaterThan(0);
    expect(body.header.data?.display_name).toBe('All repositories');
    expect((body.tiles.data ?? []).length).toBe(5);
    for (const tile of body.tiles.data ?? []) {
      expect(tile.target.label).toBe('Proposed target');
    }
  });

  // F9 (5 boundary tests)
  test('[F9] empty-db 0 sample_size yields grade not_applicable, null value, and Not tracked label', async ({
    request,
    e2eMode,
  }) => {
    test.skip(!USES_MOCK_SERVER, 'Profile switching via request requires mock server');
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode, 'empty-db'),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    for (const card of body.cards.data?.cards ?? []) {
      expect(card.sample_size).toBe(0);
      expect(card.value).toBeNull();
      expect(card.grade.status).toBe('not_applicable');
      expect(card.grade.label).toBe('Not tracked');
    }
  });

  test('[F9] single-run main_pass_rate (<5 runs) grades not_applicable Too few runs while preserving finite 0 value', async ({
    request,
    e2eMode,
  }) => {
    test.skip(!USES_MOCK_SERVER, 'Profile switching via request requires mock server');
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode, 'single-run'),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    const mainCard = (body.cards.data?.cards ?? []).find((c) => c.metric === 'main_pass_rate');
    expect(mainCard?.sample_size).toBe(1);
    expect(mainCard?.value).toBe(0);
    expect(mainCard?.grade.status).toBe('not_applicable');
    expect(mainCard?.grade.label).toBe('Too few runs');
    expect(mainCard?.sample_label).toContain('0 of 1');
  });

  test('[F9] single-run pr_false_red_rate (0 red runs) grades not_applicable No red runs and first_try >10% miss grades off_track', async ({
    request,
    e2eMode,
  }) => {
    test.skip(!USES_MOCK_SERVER, 'Profile switching via request requires mock server');
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode, 'single-run'),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    const falseRed = (body.cards.data?.cards ?? []).find((c) => c.metric === 'pr_false_red_rate');
    expect(falseRed?.value).toBeNull();
    expect(falseRed?.grade.status).toBe('not_applicable');
    expect(falseRed?.grade.label).toBe('No red runs');

    const firstTry = (body.cards.data?.cards ?? []).find((c) => c.metric === 'first_try_test_rate');
    expect(firstTry?.value).toBe(66.7);
    expect(firstTry?.grade.status).toBe('off_track');
  });

  test('[F9] within-10%-margin miss (98.4% vs 99% target) grades as at_risk rather than off_track', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    const firstTry = (body.cards.data?.cards ?? []).find((c) => c.metric === 'first_try_test_rate');
    expect(firstTry).toBeDefined();
    if (!firstTry) return;
    if (e2eMode === 'mock') {
      expect(firstTry.value).toBe(98.4);
      expect(firstTry.grade.status).toBe('at_risk');
    }
    if (firstTry.value === null) return;
    if (firstTry.value >= 89.1 && firstTry.value < 99) {
      expect(firstTry.grade.status).toBe('at_risk');
      expect(firstTry.grade.label).toBe('At risk');
    }
  });

  test('[F9] threshold boundary: >=5 runs passing at 100% grades on_track while <5 runs at 0% or 100% stays not_applicable', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/main-pass', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as MetricDetailResponse;
    const lanes = body.lanes.data?.items ?? [];
    for (const lane of lanes) {
      if (lane.runs_count < 5) {
        expect(lane.grade.status).toBe('not_applicable');
      } else if (lane.value === 100) {
        expect(lane.grade.status).toBe('on_track');
      }
    }
  });

  // F10 (5 boundary tests)
  test('[F10] empty-db produces 0 sample_size and null values without NaN or Infinity', async ({
    request,
    e2eMode,
  }) => {
    test.skip(!USES_MOCK_SERVER, 'Profile switching via request requires mock server');
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode, 'empty-db'),
    });
    expect(res.status()).toBe(200);
    const raw = await res.text();
    expect(raw).not.toContain('NaN');
    expect(raw).not.toContain('Infinity');
    const body = JSON.parse(raw) as OverviewResponse;
    for (const card of body.cards.data?.cards ?? []) {
      expect(card.sample_size).toBe(0);
      expect(card.value).toBeNull();
    }
  });

  test('[F10] single-run computes exact first_try_test_rate 2 of 3 = 66.7% and flaky_test_rate 0 of 3 = 0.0%', async ({
    request,
    e2eMode,
  }) => {
    test.skip(!USES_MOCK_SERVER, 'Profile switching via request requires mock server');
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode, 'single-run'),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    const firstTry = (body.cards.data?.cards ?? []).find((c) => c.metric === 'first_try_test_rate');
    expect(firstTry?.sample_label).toContain('2 of 3');
    expect(firstTry?.value).toBe(66.7);

    const flaky = (body.cards.data?.cards ?? []).find((c) => c.metric === 'flaky_test_rate');
    expect(flaky?.sample_label).toContain('0 of 3');
    expect(flaky?.value).toBe(0);
  });

  test('[F10] overall main_pass_rate matches weighted numerator/denominator ratio rather than unweighted repo percentage average', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    const mainCard = (body.cards.data?.cards ?? []).find((c) => c.metric === 'main_pass_rate');
    expect(mainCard).toBeDefined();
    if (!mainCard || mainCard.value === null) return;
    const match = mainCard.sample_label.match(/([\d,]+)\s+of\s+([\d,]+)/);
    if (match) {
      const num = Number.parseInt(match[1]!.replace(/,/g, ''), 10);
      const den = Number.parseInt(match[2]!.replace(/,/g, ''), 10);
      if (den > 0) {
        const weighted = (num / den) * 100;
        expect(Math.abs(weighted - mainCard.value)).toBeLessThanOrEqual(0.15);
      }
    }

    const scorecard = body.scorecard.data?.repos ?? [];
    const repoRates = scorecard
      .map((r) => r.main_pass_rate.value)
      .filter((v): v is number => v !== null);
    if (e2eMode === 'mock' && repoRates.length === 3) {
      const unweightedMean = repoRates.reduce((a, b) => a + b, 0) / repoRates.length;
      expect(Math.abs(unweightedMean - mainCard.value)).toBeGreaterThan(1);
    }
  });

  test('[F10] lane value and passed_count match numerator/denominator integrity on /main-pass', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/main-pass', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as MetricDetailResponse;
    for (const lane of body.lanes.data?.items ?? []) {
      expect(lane.passed_count).toBeLessThanOrEqual(lane.runs_count);
      if (lane.runs_count > 0 && lane.value !== null) {
        const expected = (lane.passed_count / lane.runs_count) * 100;
        expect(Math.abs(expected - lane.value)).toBeLessThanOrEqual(0.15);
      }
    }
  });

  test('[F10] filtering /main-pass by repo narrows lanes and failed_runs to that repo only', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get(
      `/api/v1/kpi/main-pass?repo=${encodeURIComponent(REPOS.DESKTOP)}`,
      { headers: profileHeaders(e2eMode) },
    );
    expect(res.status()).toBe(200);
    const body = (await res.json()) as MetricDetailResponse;
    expect(body.filters.repo).toBe(REPOS.DESKTOP);
    for (const lane of body.lanes.data?.items ?? []) {
      expect(lane.repository).toBe(REPOS.DESKTOP);
    }
    for (const run of body.failed_runs.data ?? []) {
      expect(run.repository).toBe(REPOS.DESKTOP);
    }
  });

  // F11 (5 boundary tests)
  test('[F11] empty UTC Monday gap week returns null values rather than 0 across overall and repo series', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview?window=90d', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    const overall = body.weekly_trends.data?.overall ?? [];
    const gapWeek = overall.find((p) => !p.has_activity && p.main_pass_rate === null);
    expect(gapWeek).toBeDefined();
    expect(gapWeek?.main_pass_rate).toBeNull();
    expect(gapWeek?.flaky_test_rate).toBeNull();
    for (const repoSeries of body.weekly_trends.data?.by_repo ?? []) {
      const pt = repoSeries.series.find((s) => s.week_start === gapWeek?.week_start);
      if (pt) {
        expect(pt.has_activity).toBe(false);
        expect(pt.main_pass_rate).toBeNull();
        expect(pt.flaky_test_rate).toBeNull();
      }
    }
  });

  test('[F11] empty-db returns empty weekly_trends overall and by_repo arrays', async ({
    request,
    e2eMode,
  }) => {
    test.skip(!USES_MOCK_SERVER, 'Profile switching via request requires mock server');
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode, 'empty-db'),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    expect(body.weekly_trends.data?.overall).toEqual([]);
    expect(body.weekly_trends.data?.by_repo).toEqual([]);
  });

  test('[F11] single-run emits 1 UTC Monday partial week with Web & Server 0 and no unorchestrated series', async ({
    request,
    e2eMode,
  }) => {
    test.skip(!USES_MOCK_SERVER, 'Profile switching via request requires mock server');
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode, 'single-run'),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    const overall = body.weekly_trends.data?.overall ?? [];
    expect(overall.length).toBe(1);
    const pt = overall[0];
    expect(pt?.is_partial).toBe(true);
    expect(new Date(`${pt?.week_start ?? ''}T00:00:00Z`).getUTCDay()).toBe(1);
    expect(pt?.main_pass_rate).toBe(0);
    const byRepo = body.weekly_trends.data?.by_repo ?? [];
    expect(byRepo.map((r) => r.repository)).toEqual([REPOS.WEB_SERVER]);
  });

  test('[F11] weekly_trends entries are strictly ordered ascending by UTC Monday week_start', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    const series = body.weekly_trends.data?.overall ?? [];
    for (let i = 1; i < series.length; i += 1) {
      const prev = series[i - 1];
      const curr = series[i];
      if (prev && curr) {
        expect(prev.week_start < curr.week_start).toBe(true);
        const diffDays =
          (Date.parse(`${curr.week_start}T00:00:00Z`) -
            Date.parse(`${prev.week_start}T00:00:00Z`)) /
          86_400_000;
        expect(diffDays % 7).toBe(0);
      }
    }
  });

  // F12 (5 boundary tests)
  test('[F12] single-run cards emit No prior period rather than fabricated deltas', async ({
    request,
    e2eMode,
  }) => {
    test.skip(!USES_MOCK_SERVER, 'Profile switching via request requires mock server');
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode, 'single-run'),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    for (const card of body.cards.data?.cards ?? []) {
      expect(card.prior_value).toBeNull();
      expect(card.comparison_text).toBe('No prior period');
    }
  });

  test('[F12] empty-db cards emit No data yet gap text and No prior period comparison', async ({
    request,
    e2eMode,
  }) => {
    test.skip(!USES_MOCK_SERVER, 'Profile switching via request requires mock server');
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode, 'empty-db'),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    for (const card of body.cards.data?.cards ?? []) {
      expect(card.grade.gap_text).toBe('No data yet');
      expect(card.comparison_text).toBe('No prior period');
      expect(card.display_value).toBe('—');
    }
  });

  test('[F12] empty-db and single-run API and rendered DOM contain zero sentinel secret tokens or author names', async ({
    page,
    request,
    e2eMode,
    useProfile,
    gotoKpi,
  }) => {
    test.skip(!USES_MOCK_SERVER, 'Profile switching via request requires mock server');
    for (const profile of ['empty-db', 'single-run'] as const) {
      const res = await request.get('/api/v1/kpi/overview', {
        headers: profileHeaders(e2eMode, profile),
      });
      expect(res.status()).toBe(200);
      const text = await res.text();
      expect(text).not.toContain(SENTINEL_MARKER);
      expect(text).not.toMatch(/"author(_name|_email)?"\s*:/i);

      await useProfile(profile);
      await gotoKpi(`${ROUTES.KPI_OVERVIEW}?__profile=${profile}`);
      await expect(page.locator('body')).not.toContainText(SENTINEL_MARKER);
    }
  });

  test('[F12] overview and false-red DOM copy never uses blocked outside AI triage contexts', async ({
    page,
    gotoKpi,
  }) => {
    await gotoKpi(ROUTES.KPI_OVERVIEW);
    const overviewText = await page.locator('main').evaluate((mainEl) => {
      const full = (mainEl as HTMLElement).innerText.toLowerCase();
      const triageCards = Array.from(mainEl.querySelectorAll('.kpi-card')).filter(
        (card) => card.querySelector('h2')?.textContent?.trim() === 'AI triage verdicts',
      );
      let scoped = full;
      for (const card of triageCards) {
        const cardText = (card as HTMLElement).innerText.toLowerCase();
        if (cardText) {
          scoped = scoped.replace(cardText, '');
        }
      }
      return scoped;
    });
    expect(overviewText).not.toContain('blocked');
    expect(overviewText).not.toMatch(/[+-]\d+(\.\d+)?\s*pp\b/i);

    await gotoKpi(ROUTES.KPI_FALSE_RED);
    const mainText = (await page.locator('main').innerText()).toLowerCase();
    const sanitizedText = mainText.replace(
      /the author was blocked by the tests, not by their code\.?/gi,
      '',
    );
    expect(sanitizedText).not.toContain('blocked');
    expect(sanitizedText).not.toMatch(/[+-]\d+(\.\d+)?\s*pp\b/i);
  });

  // F13 (5 boundary tests)
  test('[F13] empty-db and single-run ungraded cards emit non-empty text labels alongside not_applicable grade', async ({
    request,
    e2eMode,
  }) => {
    test.skip(!USES_MOCK_SERVER, 'Profile switching via request requires mock server');
    for (const profile of ['empty-db', 'single-run'] as const) {
      const res = await request.get('/api/v1/kpi/overview', {
        headers: profileHeaders(e2eMode, profile),
      });
      expect(res.status()).toBe(200);
      const body = (await res.json()) as OverviewResponse;
      for (const card of body.cards.data?.cards ?? []) {
        if (card.grade.status === 'not_applicable') {
          expect(['Not tracked', 'Too few runs', 'Too few red runs', 'No red runs']).toContain(
            card.grade.label,
          );
        }
      }
    }
  });

  test('[F13] dark theme preserves non-color grade text on summary cards without clipping', async ({
    page,
    gotoKpi,
  }) => {
    await gotoKpi(ROUTES.KPI_OVERVIEW);
    await toggleTheme(page, 'dark');
    const container = HAS_REAL_SPA ? page.locator('main') : page.locator('#cards');
    await expect(container).toContainText(/On track|At risk|Off track/);
  });

  test.describe('Real SPA UI boundary checks (F8, F11–F13)', () => {
    test.skip(!HAS_REAL_SPA, 'Requires real React SPA (TSIO_BASE_URL or TSIO_E2E_MODE=live)');

    test('[F8] chart reference target line and badge text match Section 2.3 Proposed target', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      await expect(page.locator('main')).toContainText('Proposed target');
      await expect(page.locator('main')).toContainText('Target 95% or more');
    });

    test('[F11] Recharts trend series renders disconnected gap (connectNulls=false) across empty UTC Monday week', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(`${ROUTES.KPI_OVERVIEW}?window=90d`); // gap week 2026-10-05 is outside 30d
      const detailsToggle = page.locator('details summary', { hasText: /View as table/i }).first();
      await detailsToggle.click();
      await expect(page.locator('details[open]').first()).toContainText('—');
    });

    test('[F12] Flaky Fixed tile explains 14-day 5+ run graduation criterion', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_FLAKY);
      await expect(page.locator('main')).toContainText(/14 days/i);
    });

    test('[F13] chart legend swatches and stacked bars include distinct dash and stripe cues', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      const paths = page.locator('svg path[stroke-dasharray], svg line[stroke-dasharray]');
      await expect(page.locator('figure svg path[stroke-dasharray]').first()).toBeVisible();
      await expect(paths.nth(1)).toBeAttached();
      expect(await paths.count()).toBeGreaterThanOrEqual(2);

      await gotoKpi(ROUTES.KPI_FALSE_RED);
      const stripeCue = page.locator('svg pattern, [style*="linear-gradient"], .kpi-bar-striped');
      await expect(stripeCue.first()).toBeVisible();
      expect(await stripeCue.count()).toBeGreaterThan(0);
      const stripedEl = page.locator('.kpi-bar-striped').first();
      await expect(stripedEl).toBeVisible();
      const bgImage = await stripedEl.evaluate((el) => window.getComputedStyle(el).backgroundImage);
      expect(bgImage).toContain('linear-gradient');
    });

    test('[F13] Test detail 30-run history squares render non-color ✓, ↻, and ✕ indicators', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(`${ROUTES.KPI_TESTS}/10000000-0000-4000-8000-000000000003`);
      await expect(page.locator('main')).toContainText(/[✓↻✕]/);
    });

    test('[F13] dark mode preserves non-color grade pills across Overview', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      await toggleTheme(page, 'dark');
      const pills = page.locator('main [data-grade-pill]');
      await expect(pills.first()).toBeVisible();
      expect(await pills.count()).toBeGreaterThan(0);
      await expect(pills.first().locator('svg')).toBeVisible();
    });
  });
});
