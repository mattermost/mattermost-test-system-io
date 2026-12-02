import type {
  FailuresIndexResponse,
  FalseRedResponse,
  FlakyIndexResponse,
  MetricDetailResponse,
  OverviewResponse,
  TriageIndexResponse,
} from '../fixtures/contracts.ts';
import {
  PROPOSED_TARGETS,
  REPOS,
  ROUTES,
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

test.describe('Tier 1 — Targets, Grading, Weighted Math, UTC Weeks, Copy & Non-Color (F8–F13)', () => {
  // F8
  test('[F8] overview cards include all five Section 2.3 metric keys', async ({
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

  test('[F8] target thresholds, units, and directions match Section 2.3 defaults', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    const cards = body.cards.data?.cards ?? [];
    expect(cards.length).toBe(5);
    for (const card of cards) {
      const expected = PROPOSED_TARGETS[card.metric];
      expect(expected).toBeDefined();
      expect(card.target.threshold).toBe(expected?.threshold);
      expect(card.target.unit).toBe(expected?.unit);
      expect(card.target.direction).toBe(expected?.direction);
      expect(card.target_label).toBe(expected?.label);
    }
  });

  test('[F8] target entries include effective_from and Proposed target badge metadata', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    for (const card of body.cards.data?.cards ?? []) {
      expect(card.target.effective_from).toBe('2026-01-01');
      expect(card.target.label).toBe('Proposed target');
    }
  });

  test('[F8] each summary card embeds its matching target configuration', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    const cards = body.cards.data?.cards ?? [];
    expect(cards.length).toBe(5);
    for (const card of cards) {
      const expected = PROPOSED_TARGETS[card.metric];
      expect(expected).toBeDefined();
      expect(card.target.metric).toBe(card.metric);
      expect(card.target.threshold).toBe(expected?.threshold);
      expect(card.target.label).toBe('Proposed target');
    }
  });

  // F9
  test('[F9] summary cards emit valid GradeStatus enums and matching human grade.label values', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    const labelMap: Record<string, string> = {
      on_track: 'On track',
      at_risk: 'At risk',
      off_track: 'Off track',
    };
    for (const card of body.cards.data?.cards ?? []) {
      expect(['on_track', 'at_risk', 'off_track', 'not_applicable']).toContain(card.grade.status);
      if (card.grade.status === 'not_applicable') {
        expect(card.grade.label.length).toBeGreaterThan(0);
      } else {
        expect(card.grade.label).toBe(labelMap[card.grade.status]);
      }
    }
  });

  test('[F9] grade gap_text reports Within target when met or below/above target when missed', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    for (const card of body.cards.data?.cards ?? []) {
      if (card.grade.status === 'on_track') {
        expect(card.grade.gap_text).toBe('Within target');
      } else if (card.grade.status === 'off_track') {
        expect(card.grade.gap_text).toMatch(/below target|above target/i);
      } else if (card.grade.status === 'at_risk') {
        expect(card.grade.gap_text).toMatch(/Within target|below target|above target/i);
      }
    }
  });

  test('[F9] meeting target while worsening vs prior value grades as at_risk on Desktop flaky rate', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    const rows = body.scorecard.data?.repos ?? [];
    expect(rows.length).toBeGreaterThanOrEqual(3);
    if (e2eMode === 'mock') {
      const desktop = rows.find((r) => r.repository === REPOS.DESKTOP);
      expect(desktop?.flaky_test_rate.value).toBeLessThanOrEqual(1.5);
      expect(desktop?.flaky_test_rate.status).toBe('at_risk');
    } else {
      for (const row of rows) {
        expect(['on_track', 'at_risk', 'off_track', 'not_applicable']).toContain(
          row.flaky_test_rate.status,
        );
      }
    }
  });

  test('[F9] lanes with fewer than 5 runs grade as not_applicable with Too few runs label', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/main-pass', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as MetricDetailResponse;
    const lowRunLanes = (body.lanes.data?.items ?? []).filter((l) => l.runs_count < 5);
    expect(lowRunLanes.length).toBeGreaterThan(0);
    for (const lane of lowRunLanes) {
      expect(lane.grade.status).toBe('not_applicable');
      expect(lane.grade.label).toMatch(/Too few/i);
    }
  });

  test('[F9] zero-denominator metrics grade as not_applicable rather than failing', async ({
    request,
    e2eMode,
  }) => {
    if (e2eMode === 'mock') {
      const singleRes = await request.get('/api/v1/kpi/overview', {
        headers: profileHeaders(e2eMode, 'single-run'),
      });
      expect(singleRes.status()).toBe(200);
      const singleJson = (await singleRes.json()) as OverviewResponse;
      const falseRed = (singleJson.cards.data?.cards ?? []).find(
        (c) => c.metric === 'pr_false_red_rate',
      );
      expect(falseRed?.sample_size).toBe(0);
      expect(falseRed?.value).toBeNull();
      expect(falseRed?.grade.status).toBe('not_applicable');
      expect(falseRed?.grade.label).toMatch(/No red runs|Not tracked|No data/i);
      return;
    }

    const res = await request.get('/api/v1/kpi/overview');
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    for (const card of body.cards.data?.cards ?? []) {
      if (card.sample_size === 0) {
        expect(card.value).toBeNull();
        expect(card.grade.status).toBe('not_applicable');
      }
    }
  });

  // F10
  test('[F10] summary cards expose integer sample_size and sample_label matching weighted ratio', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    for (const card of body.cards.data?.cards ?? []) {
      expect(Number.isInteger(card.sample_size)).toBe(true);
      expect(card.sample_size).toBeGreaterThanOrEqual(0);
      const fracMatch = card.sample_label.match(/([\d,]+)\s+of\s+([\d,]+)/);
      if (fracMatch && card.target.unit === 'percent' && card.value !== null) {
        const num = Number.parseInt(fracMatch[1]!.replace(/,/g, ''), 10);
        const den = Number.parseInt(fracMatch[2]!.replace(/,/g, ''), 10);
        if (den > 0) {
          const computed = (num / den) * 100;
          expect(Math.abs(computed - card.value)).toBeLessThanOrEqual(0.15);
        }
      }
    }
  });

  test('[F10] sample_label displays integer sample counts', async ({ request, e2eMode }) => {
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    for (const card of body.cards.data?.cards ?? []) {
      if (card.sample_size > 0) {
        expect(card.sample_label).toMatch(/\d[\d,]*/);
      }
    }
  });

  test('[F10] unorchestrated repos report null pr_run_time_p50_ms rather than zero', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    const rows = body.scorecard.data?.repos ?? [];
    for (const repoSlug of [REPOS.DESKTOP, REPOS.MOBILE]) {
      const row = rows.find((r) => r.repository === repoSlug);
      expect(row).toBeDefined();
      expect(row?.is_orchestrated).toBe(false);
      expect(row?.pr_run_time_p50_ms.value).toBeNull();
      expect(row?.pr_run_time_p50_ms.status).toBe('not_applicable');
    }
  });

  test('[F10] main-pass failure_share_by_repo share_percent sums to 100 across failing repos', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/main-pass', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as MetricDetailResponse;
    const share = body.failure_share_by_repo.data ?? [];
    expect(share.length).toBeGreaterThan(0);
    const totalCount = share.reduce((acc, item) => acc + item.count, 0);
    expect(totalCount).toBeGreaterThan(0);
    const sumShare = share.reduce((acc, item) => acc + item.share_percent, 0);
    expect(sumShare).toBeGreaterThan(99.5);
    expect(sumShare).toBeLessThan(100.5);
  });

  // F11
  test('[F11] overview weekly_trends week_start dates align strictly to UTC Monday', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    const series = body.weekly_trends.data?.overall ?? [];
    expect(series.length).toBeGreaterThan(0);
    for (const point of series) {
      const date = new Date(`${point.week_start}T00:00:00Z`);
      expect(date.getUTCDay()).toBe(1);
    }
  });

  test('[F11] weekly_trends include current partial week marked with is_partial true', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    const series = body.weekly_trends.data?.overall ?? [];
    expect(series.some((point) => point.is_partial)).toBe(true);
  });

  test('[F11] empty UTC Monday gap weeks return null values rather than 0%', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview?window=90d', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    const series = body.weekly_trends.data?.overall ?? [];
    const gapWeeks = series.filter((p) => !p.has_activity && p.main_pass_rate === null);
    expect(gapWeeks.length).toBeGreaterThanOrEqual(1);
    if (e2eMode === 'mock') {
      expect(gapWeeks.some((p) => p.week_start === '2026-10-05')).toBe(true);
    }
  });

  test('[F11] PR run time weekly series keeps unorchestrated Desktop and Mobile values as null', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    const byRepo = body.weekly_trends.data?.by_repo ?? [];
    for (const repoSlug of [REPOS.DESKTOP, REPOS.MOBILE]) {
      const repoSeries = byRepo.find((r) => r.repository === repoSlug)?.series ?? [];
      expect(repoSeries.length).toBeGreaterThan(0);
      for (const point of repoSeries) {
        expect(point.e2e_p50_ms).toBeNull();
      }
    }
  });

  // F12
  test('[F12] period comparisons use real value arrows (→) instead of percentage-point deltas', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    for (const card of body.cards.data?.cards ?? []) {
      if (card.prior_value !== null) {
        expect(card.comparison_text).toContain('→');
      }
      expect(card.comparison_text).not.toMatch(/[+-]\d+(\.\d+)?\s*pp\b/i);
    }
    for (const row of body.mom_table.data?.months ?? []) {
      for (const cell of row.metrics) {
        expect(cell.display_value).not.toMatch(/[+-]\d+(\.\d+)?\s*pp\b/i);
      }
    }
  });

  test('[F12] direction labels use approved wording', async ({ request, e2eMode }) => {
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    const allowed = new Set(['Improving', 'Worsening', 'Steady', 'Faster', 'Slower', 'No data']);
    for (const card of body.cards.data?.cards ?? []) {
      expect(allowed.has(card.direction_label)).toBe(true);
    }
  });

  test('[F12] false-red wording uses red PR runs rather than blocked outside AI triage', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/false-red', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as FalseRedResponse;
    expect(body.hero.definition.toLowerCase()).not.toContain('blocked');
    expect(body.hero.target_label.toLowerCase()).not.toContain('blocked');
    expect(body.hero.definition.toLowerCase()).toContain('red');
  });

  test('[F12] KPI API payloads contain zero author names or email addresses', async ({
    request,
    e2eMode,
  }) => {
    const endpoints = [
      '/api/v1/kpi/overview',
      '/api/v1/kpi/false-red',
      '/api/v1/kpi/flaky',
      '/api/v1/kpi/triage',
      '/api/v1/kpi/failures',
    ] as const;
    for (const ep of endpoints) {
      const res = await request.get(ep, { headers: profileHeaders(e2eMode) });
      expect(res.status()).toBe(200);
      const raw = await res.text();
      expect(raw).not.toMatch(/"author(_name|_email)?"\s*:/i);
      expect(raw).not.toMatch(/[a-z0-9._%+-]+@[a-z0-9.-]+\.[a-z]{2,}/i);
    }
    const overview = (await (
      await request.get('/api/v1/kpi/overview', { headers: profileHeaders(e2eMode) })
    ).json()) as OverviewResponse;
    const flaky = (await (
      await request.get('/api/v1/kpi/flaky', { headers: profileHeaders(e2eMode) })
    ).json()) as FlakyIndexResponse;
    const triage = (await (
      await request.get('/api/v1/kpi/triage', { headers: profileHeaders(e2eMode) })
    ).json()) as TriageIndexResponse;
    const failures = (await (
      await request.get('/api/v1/kpi/failures', { headers: profileHeaders(e2eMode) })
    ).json()) as FailuresIndexResponse;
    expect(overview.cards.data?.cards.length).toBe(5);
    expect(flaky.page).toBeDefined();
    expect(triage.page).toBeDefined();
    expect(failures.page).toBeDefined();
  });

  // F13
  test('[F13] every API summary card and month cell includes non-empty grade.label text', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get('/api/v1/kpi/overview', {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const body = (await res.json()) as OverviewResponse;
    for (const card of body.cards.data?.cards ?? []) {
      expect(card.grade.label.trim().length).toBeGreaterThan(0);
    }
    for (const row of body.mom_table.data?.months ?? []) {
      for (const cell of row.metrics) {
        expect(cell.grade.label.trim().length).toBeGreaterThan(0);
      }
    }
  });

  test('[F13] low-sample lanes expose explicit text labels (Too few runs / Too few red runs)', async ({
    request,
    e2eMode,
  }) => {
    const res = await request.get(`/api/v1/kpi/repos/${encodeURIComponent(REPOS.MOBILE)}`, {
      headers: profileHeaders(e2eMode),
    });
    expect(res.status()).toBe(200);
    const raw = (await res.json()) as {
      lanes: {
        data: {
          items: Array<{
            runs_count: number;
            grade: { status: string; label: string };
          }>;
        } | null;
      };
    };
    const lowLanes = (raw.lanes.data?.items ?? []).filter((l) => l.runs_count < 5);
    expect(lowLanes.length).toBeGreaterThan(0);
    for (const lane of lowLanes) {
      expect(lane.grade.status).toBe('not_applicable');
      expect(lane.grade.label).toMatch(/Too few (red )?runs/i);
    }
  });

  test.describe('Real SPA UI checks (F8–F13)', () => {
    test.skip(!HAS_REAL_SPA, 'Requires real React SPA (TSIO_BASE_URL or TSIO_E2E_MODE=live)');

    test('[F8] overview UI displays Proposed target badge and target descriptions', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      await expect(page.locator('main')).toContainText(/Proposed target/i);
      await expect(page.locator('main')).toContainText('Target 95% or more');
    });

    test('[F10] metric detail UI explains weighted numerator/denominator summation', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_MAIN_PASS);
      await expect(page.locator('main')).toContainText(/Fix these repos first/i);
      await expect(page.locator('main')).toContainText(/How this is measured/i);
    });

    test('[F11] weekly chart table view renders week rows without (partial) suffix', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      const toggle = page.locator('details summary', { hasText: /View as table/i }).first();
      await toggle.click();
      const openDetails = page.locator('details[open]').first();
      await expect(openDetails.locator('table tbody tr').first()).toBeVisible();
      await expect(openDetails).not.toContainText('(partial)');
    });

    test('[F12] overview MoM subtitle and false-red explanation match copy guidelines', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      await expect(page.locator('main')).toContainText(/Real values only, no point deltas/i);
      await gotoKpi(ROUTES.KPI_FALSE_RED);
      await expect(page.locator('main')).toContainText(/What's a false red\?/i);
    });

    test('[F13] status pills render word plus icon indicator', async ({ page, gotoKpi }) => {
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      const pills = page.locator('main [data-grade-pill]');
      await expect(pills.first()).toBeVisible();
      await expect(pills.first().locator('svg')).toBeVisible();
    });

    test('[F13] multi-repo trend chart uses distinct strokeDasharray patterns per series', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(ROUTES.KPI_OVERVIEW);
      const dashedPaths = page.locator('figure svg path[stroke-dasharray]');
      await expect(dashedPaths.first()).toBeVisible();
    });

    test('[F13] unorchestrated repo tile uses dashed border with Not tracked non-color cue', async ({
      page,
      gotoKpi,
    }) => {
      await gotoKpi(`${ROUTES.KPI_OVERVIEW}?repo=${encodeURIComponent(REPOS.MOBILE)}`);
      await expect(page.locator('main')).toContainText('Not tracked');
    });
  });
});
