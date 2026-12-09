import { describe, expect, it, vi } from 'vitest';
import { z } from 'zod';
import {
  buildFailureDailyTrendChartModel,
  buildFailureSparklineModel,
  buildFalseRedMixSegments,
  buildFlakyWeeklyChartModel,
  buildJiraCreateUrl,
  buildJiraIssueSummary,
  buildJiraTemplateText,
  buildKpiScopeParts,
  buildMoMKpiRows,
  buildReportsLinkSearchForLane,
  buildRunHistoryStripItems,
  buildSparklineSegments,
  buildTriageConfidenceModel,
  buildTriageWeeklyBarChartModel,
  buildWeeklyChartModel,
  clampBarPercent,
  classifyRunOutcomeView,
  computeKpiBarLayout,
  computePaginationRange,
  computePeriodDirectionLabel,
  formatAffectedRunPct,
  formatAiCostUsd,
  formatAttemptsSummary,
  formatConfidencePercent,
  formatDurationMinutes,
  formatDurationPrecise,
  formatFailureStateBadge,
  formatFailureTrendBadge,
  formatFalseRedReasonLabel,
  formatFlakeRateBar,
  formatFlakyRowStateBadge,
  formatGapText,
  formatGradeDisplayValue,
  formatPlatformLabel,
  formatReadableTriageSource,
  formatRelativeAge,
  formatShareLabel,
  formatSharePercent,
  formatShortMonthDay,
  formatTargetThresholdText,
  formatTestStateBadge,
  formatTrendValue,
  formatTriageOutcomeBadge,
  formatTriageReasonLabel,
  formatUtcHhMm,
  formatWindowLabel,
  getDirectionTone,
  getRepoSeriesStyle,
  isDisplayableDirection,
  isSafeHttpUrl,
  KPI_DIRECTION_TEXT_CLASSES,
  KPI_STATUS_BAR_COLORS,
  matchesRepoSlug,
  mergeKpiRepoOptions,
  mergeUniqueFilterStrings,
  normalizeDisplayValue,
  normalizeKpiRepoOptions,
  resolveCanonicalMetricKey,
  resolveCanonicalRepoAlias,
  shortFrameLocation,
  shouldShowDistinctApp,
  splitPreviewRows,
  stripLastLogLines,
  sumFailureActiveCount,
  sumShareCounts,
  summarizeTriageGroupVerdicts,
  TRIAGE_BOILERPLATE_RE,
} from '@/lib/kpi_bar';
import { DEFAULT_KPI_REPOS } from '@/components/kpi/filter_toolbar';
import { splitPathAndSearch } from '@/lib/report_urls';
import { ApiError } from '@/services/api';
import { fetchKpiJson } from '@/services/kpi';
import { createAppQueryClient, shouldRetryQuery } from '@/lib/query_client';
import { SchemaValidationError } from '@/schemas/parse';

describe('kpi_bar helpers', () => {
  it('computes clamped percent bar layout and duration target centering', () => {
    expect(computeKpiBarLayout(68, { threshold: 95, unit: 'percent', direction: 'gte' })).toEqual({
      fillPercent: 68,
      targetPercent: 95,
      targetLeftCss: 'calc(95% - 1px)',
    });

    expect(computeKpiBarLayout(null, { threshold: 95, unit: 'percent', direction: 'gte' })).toEqual(
      {
        fillPercent: 0,
        targetPercent: 95,
        targetLeftCss: 'calc(95% - 1px)',
      },
    );

    expect(computeKpiBarLayout(125, { threshold: 105, unit: 'percent', direction: 'gte' })).toEqual(
      {
        fillPercent: 100,
        targetPercent: 100,
        targetLeftCss: 'calc(100% - 1px)',
      },
    );

    // Duration target sits at 75% on 20-min (1,200,000ms) prototype scale
    expect(
      computeKpiBarLayout(900_000, { threshold: 900_000, unit: 'ms', direction: 'lte' }),
    ).toEqual({
      fillPercent: 75,
      targetPercent: 75,
      targetLeftCss: 'calc(75% - 1px)',
    });

    expect(clampBarPercent(-5)).toBe(0);
    expect(clampBarPercent(Number.NaN)).toBe(0);
    expect(clampBarPercent(102.4)).toBe(100);
    expect(clampBarPercent(55.56)).toBe(55.6);
  });

  it('formats UTC HH:MM and window labels cleanly', () => {
    expect(formatUtcHhMm('2026-12-01T09:42:15Z')).toBe('09:42 UTC');
    expect(formatUtcHhMm('invalid-date')).toBeNull();
    expect(formatUtcHhMm(null)).toBeNull();

    expect(formatWindowLabel('7d')).toBe('last 7 days');
    expect(formatWindowLabel('30d')).toBe('last 30 days');
    expect(formatWindowLabel('6m')).toBe('last 6 months');
  });

  it('breaks sparkline segments on null gaps instead of interpolating zeros', () => {
    const segs = buildSparklineSegments([90, 92, null, 95, 98]);
    expect(segs).toHaveLength(2);
    expect(segs[0]).toHaveLength(2);
    expect(segs[1]).toHaveLength(2);

    expect(buildSparklineSegments([null, null])).toEqual([]);
    expect(buildSparklineSegments([95])).toEqual([[{ x: 50, y: 12 }]]);
  });

  it('splits internal paths and query strings cleanly', () => {
    expect(
      splitPathAndSearch('/reports/mattermost/main/abcdef1/e2e?gh_run_id=42&gh_run_attempt=2'),
    ).toEqual({
      pathname: '/reports/mattermost/main/abcdef1/e2e',
      search: { gh_run_id: '42', gh_run_attempt: '2' },
    });
    expect(splitPathAndSearch('/reports/mattermost/main/abcdef1?tab=failed#test-123')).toEqual({
      pathname: '/reports/mattermost/main/abcdef1',
      search: { tab: 'failed' },
    });
    expect(splitPathAndSearch('/kpi/main-pass#section')).toEqual({
      pathname: '/kpi/main-pass',
      search: {},
    });
  });

  it('strips trailing Last log lines suffixes cleanly', () => {
    expect(stripLastLogLines('Timeout waiting for button. Last log lines: step 1\nstep 2')).toBe(
      'Timeout waiting for button',
    );
    expect(stripLastLogLines('Network request failed — last log lines: 502 Bad Gateway')).toBe(
      'Network request failed —',
    );
    expect(stripLastLogLines(null)).toBe('');
  });

  it('never retries 4xx ApiError or SchemaValidationError and retries network/5xx up to 2 times', async () => {
    expect(shouldRetryQuery(0, new ApiError(400, 'BAD_REQUEST', 'bad'))).toBe(false);
    expect(shouldRetryQuery(0, new ApiError(404, 'NOT_FOUND', 'missing'))).toBe(false);
    expect(shouldRetryQuery(0, new SchemaValidationError('/api/v1/kpi/overview', []))).toBe(false);
    expect(shouldRetryQuery(0, new ApiError(500, 'INTERNAL', 'boom'))).toBe(true);
    expect(shouldRetryQuery(1, new ApiError(503, 'UNAVAILABLE', 'retry'))).toBe(true);
    expect(shouldRetryQuery(2, new ApiError(503, 'UNAVAILABLE', 'done'))).toBe(false);
    expect(shouldRetryQuery(1, new TypeError('Failed to fetch'))).toBe(true);

    const client = createAppQueryClient();
    const queryFn = vi
      .fn()
      .mockRejectedValue(new SchemaValidationError('/api/v1/kpi/overview', []));
    await expect(client.fetchQuery({ queryKey: ['schema-err-test'], queryFn })).rejects.toThrow(
      SchemaValidationError,
    );
    expect(queryFn).toHaveBeenCalledTimes(1);
    client.clear();
  });

  it('exercises fetchKpiJson + createAppQueryClient against mocked HTTP 404, 503, and invalid schema payloads', async () => {
    const testSchema = z.object({ ok: z.boolean() });
    const client = createAppQueryClient();
    const fetchSpy = vi.spyOn(globalThis, 'fetch');

    vi.useFakeTimers();
    try {
      // HTTP 404 -> ApiError(404), fetch called once (no retry)
      fetchSpy.mockResolvedValueOnce(
        new Response(JSON.stringify({ error: 'NOT_FOUND', message: 'missing' }), {
          status: 404,
          statusText: 'Not Found',
        }),
      );
      await expect(
        client.fetchQuery({
          queryKey: ['fetch-404'],
          queryFn: () => fetchKpiJson('/kpi/overview', testSchema),
        }),
      ).rejects.toMatchObject({ name: 'ApiError', status: 404, code: 'NOT_FOUND' });
      expect(fetchSpy).toHaveBeenCalledTimes(1);

      // HTTP 503 -> ApiError(503), retried twice (3 total fetch calls)
      fetchSpy.mockClear();
      fetchSpy.mockImplementation(
        async () =>
          new Response(JSON.stringify({ error: 'UNAVAILABLE', message: 'busy' }), {
            status: 503,
            statusText: 'Service Unavailable',
          }),
      );
      const p503 = expect(
        client.fetchQuery({
          queryKey: ['fetch-503'],
          queryFn: () => fetchKpiJson('/kpi/overview', testSchema),
        }),
      ).rejects.toMatchObject({ name: 'ApiError', status: 503, code: 'UNAVAILABLE' });
      await vi.runAllTimersAsync();
      await p503;
      expect(fetchSpy).toHaveBeenCalledTimes(3);

      // HTTP 200 with malformed schema payload -> SchemaValidationError, fetch called once (no retry)
      fetchSpy.mockClear();
      fetchSpy.mockResolvedValueOnce(
        new Response(JSON.stringify({ ok: 'not-a-boolean' }), { status: 200 }),
      );
      await expect(
        client.fetchQuery({
          queryKey: ['fetch-malformed'],
          queryFn: () => fetchKpiJson('/kpi/overview', testSchema),
        }),
      ).rejects.toThrow(SchemaValidationError);
      expect(fetchSpy).toHaveBeenCalledTimes(1);
    } finally {
      vi.useRealTimers();
      vi.restoreAllMocks();
      client.clear();
    }
  });

  it('formats durations and trend values outside React', () => {
    expect(formatDurationMinutes(900_000)).toBe('15m');
    expect(formatDurationMinutes(25_000)).toBe('25s');
    expect(formatDurationMinutes(0)).toBe('0m');
    expect(formatDurationPrecise(744_000)).toBe('12m 24s');
    expect(formatDurationPrecise(900_000)).toBe('15m');
    expect(formatDurationPrecise(3_900_000)).toBe('1h 5m');
    expect(formatDurationPrecise(3_600_000)).toBe('1h');
    expect(formatDurationPrecise(25_000)).toBe('25s');
    expect(formatDurationPrecise(0)).toBe('0s');
    expect(formatDurationPrecise(null)).toBe('—');
    expect(formatTrendValue(null, 'percent')).toBe('—');
    expect(formatTrendValue(94.5, 'percent')).toBe('94.5%');
    expect(formatTrendValue(900_000, 'ms')).toBe('15m');
    expect(formatTrendValue(42, 'count')).toBe('42');
  });

  it('formats target threshold text, display normalization, and period directions', () => {
    expect(formatTargetThresholdText({ direction: 'gte', threshold: 95, unit: 'percent' })).toBe(
      '95% or more',
    );
    expect(formatTargetThresholdText({ direction: 'lte', threshold: 1.5, unit: 'percent' })).toBe(
      '1.5% or less',
    );
    expect(formatTargetThresholdText({ direction: 'lte', threshold: 900_000, unit: 'ms' })).toBe(
      '15 min or less',
    );

    expect(normalizeDisplayValue('N/A', null)).toBe('—');
    expect(normalizeDisplayValue('N/A')).toBe('—');
    expect(normalizeDisplayValue('', 68)).toBe('—');
    expect(normalizeDisplayValue('68%', 68)).toBe('68%');

    expect(formatGradeDisplayValue({ value: null }, 'percent')).toBe('—');
    expect(formatGradeDisplayValue({ value: 60 }, 'percent')).toBe('60%');
    expect(formatGradeDisplayValue({ value: 91.5 }, 'percent')).toBe('91.5%');
    expect(formatGradeDisplayValue({ value: 744_000 }, 'ms')).toBe('12m 24s');

    expect(computePeriodDirectionLabel('main_pass_rate', 68, 61)).toBe('Improving');
    expect(computePeriodDirectionLabel('main_pass_rate', 61, 68)).toBe('Worsening');
    expect(computePeriodDirectionLabel('pr_false_red_rate', 3.6, 6.2)).toBe('Improving');
    expect(computePeriodDirectionLabel('pr_run_time_p50_ms', 744_000, 785_000)).toBe('Faster');
    expect(computePeriodDirectionLabel('pr_run_time_p50_ms', 800_000, 744_000)).toBe('Slower');
    expect(computePeriodDirectionLabel('main_pass_rate', 68, null)).toBe('No prior period');
    expect(computePeriodDirectionLabel('main_pass_rate', 68, 68)).toBe('Steady');

    expect(getDirectionTone('Improving')).toBe('ok');
    expect(getDirectionTone('Faster')).toBe('ok');
    expect(getDirectionTone('Worsening')).toBe('of');
    expect(getDirectionTone('Slower')).toBe('of');
    expect(getDirectionTone('Steady')).toBe('muted');
  });

  it('transposes Month-over-Month server months into 5 KPI-major rows', () => {
    const empty = buildMoMKpiRows([]);
    expect(empty.rows).toEqual([]);

    const grade = (
      value: number | null,
      status: 'on_track' | 'at_risk' | 'off_track' | 'not_applicable',
    ) => ({
      status,
      label:
        status === 'on_track'
          ? 'On track'
          : status === 'at_risk'
            ? 'At risk'
            : status === 'off_track'
              ? 'Off track'
              : 'No data',
      gap_text: '',
      value,
      target: 95,
      direction: 'gte',
    });

    const vm = buildMoMKpiRows([
      {
        month_key: '2026-09',
        month_label: 'Sep',
        is_current: false,
        is_partial: false,
        metrics: [
          {
            metric: 'main_pass_rate',
            value: 54,
            display_value: '54%',
            sample_size: 18,
            grade: grade(54, 'off_track'),
          },
          {
            metric: 'pr_run_time_p50_ms',
            value: 810_000,
            display_value: '13m 30s',
            sample_size: 8,
            grade: grade(810_000, 'on_track'),
          },
        ],
      },
      {
        month_key: '2026-10',
        month_label: 'Oct',
        is_current: false,
        is_partial: false,
        metrics: [
          {
            metric: 'main_pass_rate',
            value: 61,
            display_value: '61%',
            sample_size: 20,
            grade: grade(61, 'off_track'),
          },
          {
            metric: 'pr_run_time_p50_ms',
            value: 785_000,
            display_value: '13m 5s',
            sample_size: 10,
            grade: grade(785_000, 'on_track'),
          },
        ],
      },
      {
        month_key: '2026-11',
        month_label: 'Nov',
        is_current: true,
        is_partial: true,
        metrics: [
          {
            metric: 'main_pass_rate',
            value: 68,
            display_value: '68%',
            sample_size: 28,
            grade: grade(68, 'off_track'),
          },
          {
            metric: 'pr_run_time_p50_ms',
            value: 744_000,
            display_value: '12m 24s',
            sample_size: 12,
            grade: grade(744_000, 'on_track'),
          },
        ],
      },
    ]);

    expect(vm.comparisonHeader).toBe('Sep → Oct');
    expect(vm.monthHeaders[2]?.isPartial).toBe(true);
    expect(vm.rows).toHaveLength(5);
    expect(vm.rows[0]).toMatchObject({
      metric: 'main_pass_rate',
      targetText: '95% or more',
      directionLabel: 'Improving',
      directionTone: 'ok',
    });
    expect(vm.rows[0]?.cells[2]).toMatchObject({
      displayValue: '68%',
      isCurrent: true,
      isPartial: true,
    });
    expect(vm.rows[4]).toMatchObject({
      metric: 'pr_run_time_p50_ms',
      targetText: '15 min or less',
      directionLabel: 'Faster',
    });
    // Missing metric falls back to '—'
    expect(vm.rows[1]?.cells[0]?.displayValue).toBe('—');
  });

  it('builds multi-repo and single-repo weekly chart models filtering out all-null series', () => {
    const pt = (week: string, pass: number | null, p50: number | null, partial = false) => ({
      week_start: week,
      bucket_label: week,
      is_partial: partial,
      has_activity: pass !== null || p50 !== null,
      main_pass_rate: pass,
      main_lane_pass_rate: pass,
      main_strict_lane_pass_rate: pass,
      main_tests_total: 10,
      main_lanes_total: 1,
      first_try_test_rate: 99,
      first_try_passed: 99,
      first_try_total: 100,
      pr_false_red_rate: 2,
      pr_false_red_count: 1,
      pr_settled_red_count: 50,
      flaky_test_rate: 1,
      flaky_test_count: 1,
      flaky_tests_total: 100,
      e2e_p50_ms: p50,
      e2e_p90_ms: p50,
      e2e_sample_count: p50 ? 5 : 0,
      recurring_failures_count: 0,
      triage_coverage_rate: null,
    });

    const weekly = {
      overall: [pt('Nov 16', 70, 740_000), pt('Nov 23', 75, 720_000, true)],
      by_repo: [
        {
          repository: 'mattermost/desktop',
          display_name: 'Desktop',
          series: [pt('Nov 16', 60, null), pt('Nov 23', 65, null, true)],
        },
        {
          repository: 'mattermost/mattermost',
          display_name: 'Web & Server',
          series: [pt('Nov 16', 98, 740_000), pt('Nov 23', 100, 720_000, true)],
        },
      ],
    };

    const mainModel = buildWeeklyChartModel(weekly, 'main_pass_rate');
    expect(mainModel.series).toHaveLength(2);
    expect(mainModel.series[0]?.strokeDasharray).toBeUndefined();
    expect(mainModel.series[1]?.strokeDasharray).toBe('9 5');
    expect(mainModel.data[1]?.isPartial).toBe(true);

    // Run time filters out Desktop (all-null p50) and keeps Web & Server
    const timeModel = buildWeeklyChartModel(weekly, 'run-time');
    expect(timeModel.valueUnit).toBe('ms');
    expect(timeModel.series).toHaveLength(1);
    expect(timeModel.series[0]?.label).toBe('Web & Server');

    expect(resolveCanonicalMetricKey('first-try')).toBe('first_try_test_rate');
    expect(resolveCanonicalMetricKey('run-time')).toBe('pr_run_time_p50_ms');
  });

  it('splits preview rows, builds safe /reports lane links, formats share labels & relative age', () => {
    const allPerfect = splitPreviewRows(
      [{ is_perfect: true }, { is_perfect: true }],
      (r) => r.is_perfect,
    );
    expect(allPerfect.canCollapse).toBe(false);
    expect(allPerfect.preview).toHaveLength(2);

    const mixed = splitPreviewRows(
      [{ is_perfect: false }, { is_perfect: true }, { is_perfect: true }],
      (r) => r.is_perfect,
    );
    expect(mixed.canCollapse).toBe(true);
    expect(mixed.preview).toHaveLength(1);
    expect(mixed.hiddenCount).toBe(2);
    expect(mixed.totalCount).toBe(3);

    expect(buildReportsLinkSearchForLane('mattermost/mattermost', 'main')).toEqual({
      repository: 'mattermost/mattermost',
      event: 'main',
    });
    expect(buildReportsLinkSearchForLane('mattermost/mattermost', 'main', 'desktop-main')).toEqual({
      repository: 'mattermost/mattermost',
      event: 'main',
      lane: 'desktop-main',
    });
    expect(buildReportsLinkSearchForLane('mattermost/mattermost', 'unknown-stage')).toEqual({
      repository: 'mattermost/mattermost',
    });

    const rows = [
      {
        repository: 'mattermost/desktop',
        display_name: 'Desktop',
        count: 4,
        total: 10,
        share_percent: 44.4,
      },
      {
        repository: 'mattermost/mattermost-mobile',
        display_name: 'Mobile',
        count: 5,
        total: 7,
        share_percent: 55.6,
      },
    ];
    expect(sumShareCounts(rows)).toBe(9);
    const firstRow = rows[0];
    expect(firstRow).toBeDefined();
    if (firstRow) {
      expect(formatShareLabel('main-pass', firstRow, 9)).toEqual({
        barWidth: 44.4,
        summaryText: '4 of 9 failures',
        detailText: '60% pass (6 of 10)',
        tone: 'bad',
      });
    }

    const now = Date.parse('2026-12-01T12:00:00Z');
    expect(formatRelativeAge('2026-11-27T12:00:00Z', now)).toBe('4d ago');
    expect(formatRelativeAge('2026-12-01T09:00:00Z', now)).toBe('3h ago');
    expect(formatRelativeAge('bad-date', now)).toBe('—');
  });

  it('matches repo slugs strictly on exact or slash boundaries and merges options cleanly', () => {
    expect(matchesRepoSlug('', '')).toBe(true);
    expect(matchesRepoSlug('mattermost', '')).toBe(false);
    expect(matchesRepoSlug('mattermost/mattermost', 'mattermost')).toBe(true);
    expect(matchesRepoSlug('mattermost', 'mattermost/mattermost')).toBe(true);
    expect(matchesRepoSlug('mattermost/mattermost-desktop', 'mattermost')).toBe(false);
    expect(matchesRepoSlug('other/foo-mattermost', 'mattermost')).toBe(false);

    const opts = normalizeKpiRepoOptions(
      ['mattermost/mattermost', 'mattermost/mattermost-desktop'],
      [
        { value: '', label: 'All Repos' },
        { value: 'mattermost-desktop', label: 'Desktop' },
        { value: 'mattermost', label: 'Web & Server' },
      ],
    );
    expect(opts).toEqual([
      { value: '', label: 'All Repos' },
      { value: 'mattermost/mattermost', label: 'Web & Server' },
      { value: 'mattermost/mattermost-desktop', label: 'Desktop' },
    ]);

    const mergedRepos = mergeKpiRepoOptions(
      ['mattermost/mattermost'],
      ['mattermost/mattermost', 'mattermost/mattermost-mobile'],
      undefined,
      [{ value: '', label: 'All Repos' }],
    );
    expect(mergedRepos.map((r) => r.value)).toEqual([
      '',
      'mattermost/mattermost',
      'mattermost/mattermost-mobile',
    ]);

    expect(mergeUniqueFilterStrings(['linux', 'ios'], 'linux', ['android'])).toEqual([
      'linux',
      'ios',
      'android',
    ]);
  });

  it('matches desktop aliases identically across slug matching, repo options, and series styles (Finding 1)', () => {
    expect(resolveCanonicalRepoAlias('mattermost/desktop')).toBe('mattermost/desktop');
    expect(resolveCanonicalRepoAlias('desktop')).toBe('mattermost/desktop');
    expect(resolveCanonicalRepoAlias('mattermost-desktop')).toBe('mattermost/desktop');

    expect(matchesRepoSlug('mattermost/desktop', 'mattermost-desktop')).toBe(true);
    expect(matchesRepoSlug('mattermost-desktop', 'mattermost/desktop')).toBe(true);
    expect(matchesRepoSlug('desktop', 'mattermost-desktop')).toBe(true);
    expect(matchesRepoSlug('desktop', 'mattermost/desktop')).toBe(true);
    expect(matchesRepoSlug('mattermost/desktop', 'mattermost')).toBe(false);

    expect(
      normalizeKpiRepoOptions(
        ['mattermost/desktop', 'mattermost/mattermost', 'mattermost/mattermost-mobile'],
        DEFAULT_KPI_REPOS,
      ),
    ).toEqual([
      { value: '', label: 'All Repos' },
      { value: 'mattermost/desktop', label: 'Desktop' },
      { value: 'mattermost/mattermost', label: 'Web & Server' },
      { value: 'mattermost/mattermost-mobile', label: 'Mobile' },
    ]);

    const desktopStyleAtIdx1 = getRepoSeriesStyle('mattermost/desktop', 1);
    expect(desktopStyleAtIdx1).toEqual({ color: 'var(--kpi-chart-desktop)' });
    expect(desktopStyleAtIdx1.strokeDasharray).toBeUndefined();
    expect(getRepoSeriesStyle('desktop', 2)).toEqual({ color: 'var(--kpi-chart-desktop)' });
  });

  it('returns empty chart model when single-repo series has all-null metric values (Finding 2)', () => {
    const pt = (week: string, pass: number | null, p50: number | null) => ({
      week_start: week,
      bucket_label: week,
      is_partial: false,
      has_activity: pass !== null || p50 !== null,
      main_pass_rate: pass,
      main_lane_pass_rate: pass,
      main_strict_lane_pass_rate: pass,
      main_tests_total: 10,
      main_lanes_total: 1,
      first_try_test_rate: 99,
      first_try_passed: 99,
      first_try_total: 100,
      pr_false_red_rate: 2,
      pr_false_red_count: 1,
      pr_settled_red_count: 50,
      flaky_test_rate: 1,
      flaky_test_count: 1,
      flaky_tests_total: 100,
      e2e_p50_ms: p50,
      e2e_p90_ms: p50,
      e2e_sample_count: p50 ? 5 : 0,
      recurring_failures_count: 0,
      triage_coverage_rate: null,
    });

    // Desktop has all-null e2e_p50_ms even though overall has non-null p50 from Web & Server.
    const weekly = {
      overall: [pt('Nov 16', 70, 740_000), pt('Nov 23', 75, 720_000)],
      by_repo: [
        {
          repository: 'mattermost/desktop',
          display_name: 'Desktop',
          series: [pt('Nov 16', 60, null), pt('Nov 23', 65, null)],
        },
        {
          repository: 'mattermost/mattermost',
          display_name: 'Web & Server',
          series: [pt('Nov 16', 98, 740_000), pt('Nov 23', 100, 720_000)],
        },
      ],
    };

    expect(
      buildWeeklyChartModel(weekly, 'run-time', { singleRepoSlug: 'mattermost/desktop' }),
    ).toEqual({
      series: [],
      data: [],
      valueUnit: 'ms',
    });

    // Also handles by_repo empty with all-null overall buckets.
    expect(
      buildWeeklyChartModel(
        {
          overall: [pt('Nov 16', 60, null), pt('Nov 23', 65, null)],
          by_repo: [],
        },
        'run-time',
        { singleRepoSlug: 'mattermost/desktop' },
      ),
    ).toEqual({
      series: [],
      data: [],
      valueUnit: 'ms',
    });
  });

  it('retains DEFAULT_KPI_REPOS siblings when primaryRepos is undefined or empty (Challenge 2)', () => {
    const optsWhenUndefined = mergeKpiRepoOptions(
      undefined,
      ['mattermost/mattermost-mobile'],
      'mattermost/mattermost-mobile',
      DEFAULT_KPI_REPOS,
    );
    expect(optsWhenUndefined).toEqual([
      { value: '', label: 'All Repos' },
      { value: 'mattermost/desktop', label: 'Desktop' },
      { value: 'mattermost/mattermost', label: 'Web & Server' },
      { value: 'mattermost/mattermost-mobile', label: 'Mobile' },
    ]);

    const optsWhenEmptyWithExtra = mergeKpiRepoOptions(
      [],
      ['unknown/org'],
      'unknown/org',
      DEFAULT_KPI_REPOS,
    );
    expect(optsWhenEmptyWithExtra.map((o) => o.label)).toEqual([
      'All Repos',
      'Desktop',
      'Web & Server',
      'Mobile',
      'org',
    ]);
  });

  it('hardens -0 clamping, non-finite formatting, and unsorted MoM months (Challenge 5)', () => {
    expect(Object.is(clampBarPercent(-0), 0)).toBe(true);
    expect(Object.is(clampBarPercent(-0.01), 0)).toBe(true);

    expect(
      formatTargetThresholdText({ direction: 'gte', threshold: Number.NaN, unit: 'percent' }),
    ).toBe('—');
    expect(
      formatTargetThresholdText({
        direction: 'lte',
        threshold: Number.POSITIVE_INFINITY,
        unit: 'ms',
      }),
    ).toBe('—');

    expect(normalizeDisplayValue('NaN%', Number.NaN)).toBe('—');
    expect(normalizeDisplayValue('Infinity%', Number.POSITIVE_INFINITY)).toBe('—');

    const grade = (value: number | null) => ({
      status: 'off_track' as const,
      label: 'Off track',
      gap_text: '',
      value,
      target: 95,
      direction: 'gte',
    });
    const unsortedMoM = buildMoMKpiRows([
      {
        month_key: '2026-11',
        month_label: 'Nov',
        is_current: true,
        is_partial: true,
        metrics: [
          {
            metric: 'main_pass_rate',
            value: 68,
            display_value: '68%',
            sample_size: 28,
            grade: grade(68),
          },
        ],
      },
      {
        month_key: '2026-09',
        month_label: 'Sep',
        is_current: false,
        is_partial: false,
        metrics: [
          {
            metric: 'main_pass_rate',
            value: 54,
            display_value: '54%',
            sample_size: 18,
            grade: grade(54),
          },
        ],
      },
      {
        month_key: '2026-10',
        month_label: 'Oct',
        is_current: false,
        is_partial: false,
        metrics: [
          {
            metric: 'main_pass_rate',
            value: 61,
            display_value: '61%',
            sample_size: 20,
            grade: grade(61),
          },
        ],
      },
    ]);
    expect(unsortedMoM.monthHeaders.map((h) => h.monthLabel)).toEqual(['Sep', 'Oct', 'Nov']);
    expect(unsortedMoM.comparisonHeader).toBe('Sep → Oct');
    expect(unsortedMoM.rows[0]?.directionLabel).toBe('Improving');
  });

  it('rounds irrational floats cleanly so no rendered output matches /\\d\\.\\d{3,}/', () => {
    const rawFloats = [885.7142857142857, 97.01492537313433, 666.6666666666666, 28.57142857142857];
    for (const v of rawFloats) {
      expect(formatTrendValue(v, 'percent')).not.toMatch(/\d\.\d{3,}/);
      expect(formatGradeDisplayValue({ value: v }, 'percent')).not.toMatch(/\d\.\d{3,}/);
    }
    expect(
      shortFrameLocation('Helper.open (/repo/e2e/interactive_dialog_plugin_helper.ts:224:78)'),
    ).toBe('e2e/interactive_dialog_plugin_helper.ts:224:78');
    expect(shortFrameLocation('at interactive_dialog_plugin_helper.ts:224:78)')).toBe(
      'interactive_dialog_plugin_helper.ts:224:78',
    );
  });

  it('formats M4a drill-down dates, attempt summaries, outcomes, state badges, and pagination ranges', () => {
    expect(formatShortMonthDay('2026-11-26T10:00:00Z')).toBe('Nov 26');
    expect(formatShortMonthDay(null)).toBe('—');
    expect(formatShortMonthDay('invalid')).toBe('—');

    expect(formatAttemptsSummary('a1:passed')).toBe('Passed first try');
    expect(formatAttemptsSummary('a1:failed, a2:passed')).toBe('Failed, then passed');
    expect(formatAttemptsSummary('a1:failed, a2:failed')).toBe('Failed twice');
    expect(formatAttemptsSummary('')).toBe('—');

    expect(classifyRunOutcomeView('passed')).toMatchObject({ symbol: '✓', shortLabel: 'Passed' });
    expect(classifyRunOutcomeView('flaky')).toMatchObject({ symbol: '↻', shortLabel: 'Flaky' });
    expect(classifyRunOutcomeView('failed')).toMatchObject({ symbol: '✕', shortLabel: 'Failed' });
    expect(classifyRunOutcomeView('skipped')).toMatchObject({ symbol: '–', shortLabel: 'Skipped' });

    expect(formatFlakyRowStateBadge('new')).toEqual({ status: 'new', label: 'New' });
    expect(formatFlakyRowStateBadge('fixed')).toEqual({ status: 'on_track', label: 'Fixed' });
    expect(formatFlakyRowStateBadge('ongoing')).toEqual({
      status: 'at_risk',
      label: 'Still flaky',
    });

    expect(formatTestStateBadge('new')).toEqual({ status: 'new', label: 'New flaky' });
    expect(formatTestStateBadge('new', false)).toEqual({ status: 'new', label: 'New' });
    expect(formatTestStateBadge('new', true)).toEqual({ status: 'new', label: 'New flaky' });
    expect(formatTestStateBadge('fixed', false)).toEqual({ status: 'on_track', label: 'Fixed' });
    expect(formatTestStateBadge('known', true)).toEqual({
      status: 'not_applicable',
      label: 'Known flaky',
    });

    expect(computePaginationRange(0, 25, 0, 0)).toEqual({
      start: 0,
      end: 0,
      label: 'Showing 0 of 0',
    });
    expect(computePaginationRange(1, 25, 10, 35)).toEqual({
      start: 26,
      end: 35,
      label: 'Showing 26–35 of 35',
    });

    expect(formatFlakeRateBar(30)).toMatchObject({
      widthPercent: 30,
      label: '30%',
      barClass: 'bg-[var(--kpi-of-bar)]',
    });
    expect(formatFlakeRateBar(12.4)).toMatchObject({
      widthPercent: 12.4,
      label: '12.4%',
      barClass: 'bg-[var(--kpi-rk-bar)]',
    });

    expect(formatFalseRedReasonLabel('went_green_on_rerun')).toBe('Flaky rerun');
    expect(formatFalseRedReasonLabel('shared_or_main')).toBe('Shared or main issue');
    expect(isSafeHttpUrl('https://github.com/mattermost/desktop')).toBe(true);
    expect(isSafeHttpUrl('http://example.com')).toBe(true);
    expect(isSafeHttpUrl('javascript:alert(1)')).toBe(false);
    expect(isSafeHttpUrl('data:text/html,<script>alert(1)</script>')).toBe(false);
    expect(isSafeHttpUrl('vbscript:msgbox(1)')).toBe(false);
    expect(isSafeHttpUrl('//evil.com')).toBe(false);
    expect(isSafeHttpUrl('\njavascript:alert(1)')).toBe(false);
    expect(isSafeHttpUrl('')).toBe(false);
    expect(isSafeHttpUrl(null)).toBe(false);
    expect(isSafeHttpUrl(undefined)).toBe(false);
  });

  it('builds M4a flaky weekly chart model, false-red mix segments, run strip items, and Jira ticket templates', () => {
    expect(buildFlakyWeeklyChartModel([])).toEqual({
      series: [],
      data: [],
      valueUnit: 'percent',
    });

    const flakySeries = [
      {
        week_start: '2026-11-16',
        bucket_label: 'Nov 16',
        is_partial: false,
        has_activity: true,
        main_pass_rate: null,
        main_lane_pass_rate: null,
        main_strict_lane_pass_rate: null,
        main_tests_total: 0,
        main_lanes_total: 0,
        first_try_test_rate: null,
        first_try_passed: 0,
        first_try_total: 0,
        pr_false_red_rate: null,
        pr_false_red_count: 0,
        pr_settled_red_count: 0,
        flaky_test_rate: 1.8,
        flaky_test_count: 4,
        flaky_tests_total: 220,
        e2e_p50_ms: null,
        e2e_p90_ms: null,
        e2e_sample_count: 0,
        recurring_failures_count: 0,
        triage_coverage_rate: null,
      },
      {
        week_start: '2026-11-23',
        bucket_label: 'Nov 23',
        is_partial: true,
        has_activity: false,
        main_pass_rate: null,
        main_lane_pass_rate: null,
        main_strict_lane_pass_rate: null,
        main_tests_total: 0,
        main_lanes_total: 0,
        first_try_test_rate: null,
        first_try_passed: 0,
        first_try_total: 0,
        pr_false_red_rate: null,
        pr_false_red_count: 0,
        pr_settled_red_count: 0,
        flaky_test_rate: null,
        flaky_test_count: 0,
        flaky_tests_total: 0,
        e2e_p50_ms: null,
        e2e_p90_ms: null,
        e2e_sample_count: 0,
        recurring_failures_count: 0,
        triage_coverage_rate: null,
      },
    ];
    const flakyChart = buildFlakyWeeklyChartModel(flakySeries, 'Desktop');
    expect(flakyChart.series[0]?.label).toBe('Desktop');
    expect(flakyChart.data).toEqual([
      { label: 'Nov 16', isPartial: false, values: { flaky_test_rate: 1.8 } },
      { label: 'Nov 23', isPartial: true, values: { flaky_test_rate: null } },
    ]);

    const mix = buildFalseRedMixSegments(
      { went_green_on_rerun: 1, failing_elsewhere: 4, other: 23, total: 28 },
      [],
    );
    expect(mix.ariaLabel).toBe(
      'Of 28 red PR runs: 1 flaky rerun, 4 shared or main issue, 23 PR-specific',
    );
    expect(mix.segments[1]?.barClass).toBe('kpi-bar-striped');

    const strip = buildRunHistoryStripItems([
      {
        report_group_id: 'rg-1',
        outcome: 'flaky',
        stage: 'pr',
        lane: 'desktop-pr',
        commit_sha: 'abcdef1234',
        short_sha: 'abcdef1',
        branch: 'pr-12',
        gh_pr_number: 12,
        created_at: '2026-11-26T10:00:00Z',
        report_url: '/reports/desktop/pr-12/abcdef1/desktop-pr',
        attempts_summary: 'a1:failed, a2:passed',
        signature_ids: [],
      },
    ]);
    expect(strip[0]?.ariaLabel).toBe('Run 1 of 1: Flaky · desktop-pr · abcdef1 · PR #12');

    const testInfo = {
      test_id: 'tid-1',
      full_title: 'Channel message send',
      file: 'e2e/msg.spec.ts',
      repository: 'mattermost/desktop',
      framework: 'playwright',
      zephyr_key: 'MM-T100',
      summary: {
        flake_rate: 15,
        flaky_commits: 3,
        total_commits: 20,
        runs_affected: 4,
        total_runs: 20,
        pass_count: 16,
        fail_count: 1,
        flaky_count: 3,
        first_flaky_at: null,
        last_flaky_at: null,
      },
    };
    expect(buildJiraIssueSummary(testInfo)).toBe('[Flaky E2E] MM-T100: Channel message send');
    const jiraText = buildJiraTemplateText(
      testInfo,
      [{ category: 'Timeout', short_summary: 'Timed out', occurrence_count: 1 }],
      '/reports/desktop/main/abc/desktop-master',
    );
    expect(jiraText).toContain('Repository: Desktop (mattermost/desktop)');
    expect(jiraText).toContain('(1 run)');
    expect(jiraText).not.toContain('(1 runs)');
    expect(jiraText).toMatch(
      /Latest report: https?:\/\/.+\/reports\/desktop\/main\/abc\/desktop-master/,
    );
    expect(buildJiraCreateUrl(testInfo, [])).toContain(
      'https://mattermost.atlassian.net/secure/CreateIssueDetails!init.jspa',
    );
  });

  it('handles M4a defensive polish boundaries in computePaginationRange and buildFalseRedMixSegments', () => {
    expect(computePaginationRange(Number.NaN, 25, 10, 10)).toEqual({
      start: 1,
      end: 10,
      label: 'Showing 1–10 of 10',
    });
    expect(computePaginationRange(2, 25, 10, 10)).toEqual({
      start: 10,
      end: 10,
      label: 'Showing 10–10 of 10',
    });
    expect(computePaginationRange(0, Number.POSITIVE_INFINITY, Number.NaN, 10)).toEqual({
      start: 0,
      end: 0,
      label: 'Showing 0 of 0',
    });

    const zeroMix = buildFalseRedMixSegments(
      { went_green_on_rerun: 0, failing_elsewhere: 0, other: 0, total: 0 },
      [
        {
          cause: 'flaky_rerun',
          reason: 'went_green_on_rerun',
          label: 'Flaky rerun',
          description: 'Passed on rerun',
          count: 0,
          share: 88.5,
          reports_href: '/reports',
        },
      ],
    );
    expect(zeroMix.total).toBe(0);
    expect(zeroMix.segments[0]?.sharePercent).toBe(0);
    expect(zeroMix.segments[0]?.widthPercent).toBe(0);

    const explicitZeroWithNonZeroRaw = buildFalseRedMixSegments(
      { went_green_on_rerun: 3, failing_elsewhere: 1, other: 0, total: 0 },
      [
        {
          cause: 'flaky_rerun',
          reason: 'went_green_on_rerun',
          label: 'Flaky rerun',
          description: 'Passed on rerun',
          count: 3,
          share: 75,
          reports_href: '/reports',
        },
      ],
    );
    expect(explicitZeroWithNonZeroRaw.total).toBe(0);
    expect(explicitZeroWithNonZeroRaw.segments.every((seg) => seg.sharePercent === 0)).toBe(true);
    expect(explicitZeroWithNonZeroRaw.segments.every((seg) => seg.widthPercent === 0)).toBe(true);
  });

  it('computes M4b triage and failure pattern formatting/chart models cleanly', () => {
    expect(formatSharePercent(2, 3)).toBe('67%');
    expect(formatSharePercent(1, 0)).toBe('0%');
    expect(formatConfidencePercent(0.874)).toBe('87%');
    expect(formatConfidencePercent(92)).toBe('92%');
    expect(formatConfidencePercent(null)).toBe('Unscored');
    expect(formatTriageOutcomeBadge('unblocked')).toEqual({
      status: 'on_track',
      label: 'Unblocked',
    });
    expect(formatTriageOutcomeBadge('blocked')).toEqual({
      status: 'off_track',
      label: 'Blocked',
    });
    expect(
      summarizeTriageGroupVerdicts([
        { outcome: 'unblocked', needs_review: false },
        { outcome: 'blocked', needs_review: true },
        { outcome: 'manual', needs_review: false },
      ]),
    ).toEqual({
      unblockedCount: 1,
      blockedCount: 1,
      otherCount: 1,
      needsReviewCount: 1,
    });

    const conf = buildTriageConfidenceModel({
      below_70: 1,
      mid_70_85: 1,
      above_85: 2,
      unscored: 0,
    });
    expect(conf.total).toBe(4);
    expect(conf.rows).toHaveLength(3);
    expect(conf.rows[2]?.shareText).toBe('50%');

    const weeklyBar = buildTriageWeeklyBarChartModel([
      {
        week_start: '2026-11-23',
        bucket_label: 'Nov 23',
        is_partial: true,
        unblocked: 2,
        blocked: 1,
        other: 0,
        total: 3,
      },
    ]);
    expect(weeklyBar.hasOther).toBe(false);
    expect(weeklyBar.series.map((s) => s.pattern)).toEqual(['solid', 'diagonal-stripe']);
    expect(weeklyBar.data[0]?.isPartial).toBe(true);

    expect(sumFailureActiveCount(10, 2)).toBe(12);
    expect(formatFailureStateBadge('Active')).toEqual({ status: 'off_track', label: 'Active' });
    expect(formatFailureStateBadge('Resurfaced')).toEqual({
      status: 'at_risk',
      label: 'Resurfaced',
    });
    expect(formatFailureStateBadge('Quiet', 9)).toEqual({
      status: 'on_track',
      label: 'Quiet (9d)',
    });
    expect(formatFailureStateBadge('Not enough runs')).toEqual({
      status: 'not_applicable',
      label: 'Not enough runs',
    });
    expect(formatFailureTrendBadge('Rising')).toEqual({
      label: 'Rising',
      tone: 'rising',
      isHighlighted: true,
    });
    expect(shortFrameLocation('/workspace/e2e/specs/interactive_dialog.spec.ts:44')).toBe(
      'specs/interactive_dialog.spec.ts:44',
    );

    const spark = buildFailureSparklineModel([0, 1, 3, 2]);
    expect(spark.hasData).toBe(true);
    expect(spark.totalHits).toBe(6);
    expect(spark.segments[0]).toHaveLength(4);

    const daily = buildFailureDailyTrendChartModel([
      {
        date: '2026-11-30',
        occurrence_count: 5,
        raw_attempt_count: 6,
        group_count: 3,
        affected_test_runs: 3,
        rate_per_1k: 2.5,
      },
    ]);
    expect(daily.valueUnit).toBe('count');
    expect(daily.data[0]?.label).toBe('Nov 30');
  });

  it('formats consolidated KPI helpers, triage sources, scope parts, and run pct nouns', () => {
    expect(
      TRIAGE_BOILERPLATE_RE.test('Real prod failure signature triaged during replay verification.'),
    ).toBe(true);
    expect(TRIAGE_BOILERPLATE_RE.test('Genuine timeout in selector')).toBe(false);

    expect(formatAiCostUsd(null)).toBeNull();
    expect(formatAiCostUsd(-0.01)).toBeNull();
    expect(formatAiCostUsd(0)).toBe('$0.00');
    expect(formatAiCostUsd(0.0062)).toBe('$0.0062');
    expect(formatAiCostUsd(0.05)).toBe('$0.05');
    expect(formatAiCostUsd(1.2)).toBe('$1.20');

    expect(formatTriageReasonLabel('')).toBe('AI');
    expect(formatTriageReasonLabel('ai')).toBe('AI');
    expect(formatTriageReasonLabel('rules')).toBe('Rules');
    expect(formatTriageReasonLabel('rules+ai')).toBe('Rules + AI');
    expect(formatTriageReasonLabel('r-04')).toBe('Rule R-04');
    expect(formatTriageReasonLabel('Manual override')).toBe('Manual override');

    expect(formatReadableTriageSource('R-04', 'AI', 0.92)).toBe('Rule R-04 + AI · 92% confidence');
    expect(formatReadableTriageSource('', 'rules+ai', 85)).toBe('Rules + AI · 85% confidence');
    expect(formatReadableTriageSource('R-01', '', null)).toBe('Rule R-01 · Unscored');

    expect(formatGapText(null)).toBe('');
    expect(formatGapText('0 tests below limit')).toBe('at limit');
    expect(formatGapText('5 tests below limit')).toBe('5 tests below limit');

    expect(shouldShowDistinctApp('mattermost/mattermost-mobile', 'mobile')).toBe(false);
    expect(shouldShowDistinctApp('mattermost/desktop', 'Desktop')).toBe(false);
    expect(shouldShowDistinctApp('mattermost/mattermost', 'calls')).toBe(true);
    expect(shouldShowDistinctApp('mattermost/mattermost', '')).toBe(false);

    expect(isDisplayableDirection('Improving')).toBe(true);
    expect(isDisplayableDirection('unknown')).toBe(false);
    expect(isDisplayableDirection('No data')).toBe(false);
    expect(isDisplayableDirection('')).toBe(false);
    expect(isDisplayableDirection(null)).toBe(false);

    expect(formatPlatformLabel('ios')).toBe('iOS');
    expect(formatPlatformLabel('android')).toBe('Android');
    expect(formatPlatformLabel('macos')).toBe('macOS');
    expect(formatPlatformLabel('arm64')).toBe('Arm64');

    expect(buildKpiScopeParts('mattermost/mattermost-mobile', 'arm64', 'custom-lane')).toEqual([
      'Mobile',
      'Arm64',
      'custom-lane',
    ]);
    expect(buildKpiScopeParts('mattermost/desktop', 'macos', '')).toEqual(['Desktop', 'macOS']);
    expect(buildKpiScopeParts('mattermost/mattermost-mobile', 'ios', '')).toEqual([
      'Mobile',
      'iOS',
    ]);

    expect(formatAffectedRunPct(1.24, null)).toBe('1.2% of runs');
    expect(formatAffectedRunPct(1.24, null, 'test runs')).toBe('1.2% of test runs');
    expect(formatAffectedRunPct(null, 25, 'test runs')).toBe('2.5% of test runs');
    expect(formatAffectedRunPct(null, null, 'test runs')).toBe('—');

    expect(Object.keys(KPI_STATUS_BAR_COLORS)).toEqual([
      'on_track',
      'at_risk',
      'off_track',
      'not_applicable',
    ]);
    expect(Object.keys(KPI_DIRECTION_TEXT_CLASSES)).toEqual(['ok', 'of', 'muted']);
  });
});
