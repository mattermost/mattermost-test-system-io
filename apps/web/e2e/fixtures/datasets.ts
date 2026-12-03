import {
  NOW_ISO,
  PROPOSED_TARGETS,
  REPOS,
  REPO_LABELS,
  ROUTES,
  SEEDED_IDS,
  makeSeedUuid,
  type FixtureProfile,
} from './constants.ts';
import type {
  FailureDetailResponse,
  FalseRedResponse,
  GroupedRunEntry,
  KPIErrorTypeChip,
  KPIFailureAffectedRepo,
  KPIFailureAffectedTest,
  KPIFailureDailyPoint,
  KPIFailureVerdict,
  KPIFilters,
  KPIFilterOptions,
  KPIFlakyTestRow,
  KPIGradeResult,
  KPILaneCoverage,
  KPIMetricLaneRow,
  KPIOverviewKpiCard,
  KPIOverviewMoMRow,
  KPIOverviewScorecardRow,
  KPIOverviewTopFailureItem,
  KPIOverviewTopFlakyItem,
  KPIOverviewWeeklyTrendsPanel,
  KPIPRTriageVerdictRow,
  KPIRecurringFailureRow,
  KPIRedPRLaneRow,
  KPISharedRootCauseGroup,
  KPITestDetailFailureGroup,
  KPITestDetailLaneRow,
  KPITestDetailRunPoint,
  KPITriageConflict,
  KPITriageWeeklyCount,
  KPIWeeklyTrendPoint,
  OverviewResponse,
  PanelError,
  PanelResult,
  TestDetailResponse,
} from './contracts.ts';

export interface SeededReportRecord {
  repository: string;
  entry: GroupedRunEntry;
  cause: 'flaky_rerun' | 'shared_or_main' | 'pr_specific' | null;
}

export interface ProfileDataset {
  profile: FixtureProfile;
  overview: OverviewResponse;
  weeklyTrendsByMetric: Record<string, KPIOverviewWeeklyTrendsPanel>;
  lanes: KPIMetricLaneRow[];
  flakyTests: KPIFlakyTestRow[];
  testDetails: Record<string, TestDetailResponse>;
  signatures: KPIRecurringFailureRow[];
  signatureDetails: Record<string, FailureDetailResponse>;
  sharedRootCauses: KPISharedRootCauseGroup[];
  errorTypeChips: KPIErrorTypeChip[];
  verdicts: KPIPRTriageVerdictRow[];
  triageConflicts: KPITriageConflict[];
  triageSummaries: Record<string, string>;
  triageWeeklyCounts: KPITriageWeeklyCount[];
  falseRedRuns: KPIRedPRLaneRow[];
  falseRedByRepo: FalseRedResponse['by_repo'];
  falseRedAttribution: FalseRedResponse['attribution'];
  falseRedTestsBehind: FalseRedResponse['tests_behind_false_reds'];
  unsettledRedLanes: number;
  laneCoverage: KPILaneCoverage;
  reports: SeededReportRecord[];
}

export function okPanel<T>(data: T): PanelResult<T> {
  return { data, error: null };
}

export function timeoutPanel<T>(panelName: string): PanelResult<T> {
  const err: PanelError = {
    code: 'QUERY_TIMEOUT',
    message: `${panelName} query exceeded 3s deadline`,
    timed_out: true,
  };
  return { data: null, error: err };
}

export function makeFilters(overrides: Partial<KPIFilters> = {}): KPIFilters {
  const win = overrides.window ?? '30d';
  const windowDays =
    win === '7d' ? 7 : win === '14d' ? 14 : win === '90d' ? 90 : win === '6m' ? 180 : 30;
  return {
    app: overrides.app ?? '',
    repo: overrides.repo ?? '',
    stage: overrides.stage ?? '',
    lane: overrides.lane ?? '',
    platform: overrides.platform ?? '',
    window: win,
    sort: overrides.sort ?? '',
    window_days: overrides.window_days ?? windowDays,
    from: overrides.from ?? '2026-10-31',
    to: overrides.to ?? '2026-11-30',
    ...(overrides.page !== undefined ? { page: overrides.page } : {}),
    ...(overrides.limit !== undefined ? { limit: overrides.limit } : {}),
  };
}

export const DEFAULT_FILTER_OPTIONS: KPIFilterOptions = {
  apps: ['mattermost', 'desktop', 'mobile'],
  repos: [REPOS.DESKTOP, REPOS.WEB_SERVER, REPOS.MOBILE],
  stages: ['main', 'pr'],
  lanes: [
    'playwright-full',
    'cypress-full-enterprise',
    'desktop-main',
    'mobile-main-detox-ios',
    'mobile-main-maestro-android-e2e',
    'mobile-pr-detox-ios',
  ],
  platforms: ['web', 'android', 'ios'],
};

function makeGrade(
  status: KPIGradeResult['status'],
  label: string,
  gapText: string,
  value: number | null,
  target: number,
  direction: 'gte' | 'lte',
): KPIGradeResult {
  return {
    status,
    label,
    gap_text: gapText,
    value,
    target,
    direction,
  };
}

const UTC_MONDAY_WEEKS: readonly string[] = [
  '2026-09-07',
  '2026-09-14',
  '2026-09-21',
  '2026-09-28',
  '2026-10-05', // Intentional empty UTC Monday gap week (null, never 0%)
  '2026-10-12',
  '2026-10-19',
  '2026-10-26',
  '2026-11-02',
  '2026-11-09',
  '2026-11-16',
  '2026-11-23',
  '2026-11-30', // Intentional partial current UTC week (is_partial: true)
];

function makeTrendPoint(
  weekStart: string,
  isPartial: boolean,
  vals: {
    mainPass: number | null;
    firstTry: number | null;
    falseRed: number | null;
    flakyRate: number | null;
    runTimeMs: number | null;
  } | null,
): KPIWeeklyTrendPoint {
  if (!vals) {
    return {
      week_start: weekStart,
      is_partial: isPartial,
      bucket_label: isPartial ? 'Partial week' : '',
      has_activity: false,
      main_pass_rate: null,
      main_lane_pass_rate: null,
      main_strict_lane_pass_rate: null,
      main_tests_total: null,
      main_lanes_total: null,
      first_try_test_rate: null,
      first_try_passed: null,
      first_try_total: null,
      pr_false_red_rate: null,
      pr_false_red_count: null,
      pr_settled_red_count: null,
      flaky_test_rate: null,
      flaky_test_count: null,
      flaky_tests_total: null,
      e2e_p50_ms: null,
      e2e_p90_ms: null,
      e2e_sample_count: null,
      recurring_failures_count: null,
      triage_coverage_rate: null,
    };
  }
  return {
    week_start: weekStart,
    is_partial: isPartial,
    bucket_label: isPartial ? 'Partial week' : '',
    has_activity: true,
    main_pass_rate: vals.mainPass,
    main_lane_pass_rate: vals.mainPass,
    main_strict_lane_pass_rate: vals.mainPass,
    main_tests_total: vals.mainPass !== null ? 450 : null,
    main_lanes_total: vals.mainPass !== null ? 10 : null,
    first_try_test_rate: vals.firstTry,
    first_try_passed: vals.firstTry !== null ? 980 : null,
    first_try_total: vals.firstTry !== null ? 1000 : null,
    pr_false_red_rate: vals.falseRed,
    pr_false_red_count: vals.falseRed !== null ? 1 : null,
    pr_settled_red_count: vals.falseRed !== null ? 12 : null,
    flaky_test_rate: vals.flakyRate,
    flaky_test_count: vals.flakyRate !== null ? 4 : null,
    flaky_tests_total: vals.flakyRate !== null ? 240 : null,
    e2e_p50_ms: vals.runTimeMs,
    e2e_p90_ms: vals.runTimeMs !== null ? Math.round(vals.runTimeMs * 1.45) : null,
    e2e_sample_count: vals.runTimeMs !== null ? 5 : null,
    recurring_failures_count: 4,
    triage_coverage_rate: 100,
  };
}

function buildWeeklyTrendsSeeded(): KPIOverviewWeeklyTrendsPanel {
  const gapIdx = 4;
  const lastIdx = UTC_MONDAY_WEEKS.length - 1;

  const overall = UTC_MONDAY_WEEKS.map((w, idx) =>
    idx === gapIdx
      ? makeTrendPoint(w, false, null)
      : makeTrendPoint(w, idx === lastIdx, {
          mainPass: Number((60 + idx * 0.9).toFixed(1)),
          firstTry: Number((97.2 + idx * 0.12).toFixed(1)),
          falseRed: Number((5.2 - idx * 0.12).toFixed(1)),
          flakyRate: Number((1.9 - idx * 0.02).toFixed(2)),
          runTimeMs: 810_000 - idx * 5_500,
        }),
  );

  const desktopSeries = UTC_MONDAY_WEEKS.map((w, idx) =>
    idx === gapIdx
      ? makeTrendPoint(w, false, null)
      : makeTrendPoint(w, idx === lastIdx, {
          mainPass: Number((52 + idx * 1.1).toFixed(1)),
          firstTry: Number((97.1 + idx * 0.08).toFixed(1)),
          falseRed: Number((1.2 + (idx % 3) * 0.4).toFixed(1)),
          flakyRate: Number((0.6 + idx * 0.04).toFixed(2)),
          runTimeMs: null, // Unorchestrated
        }),
  );

  const webSeries = UTC_MONDAY_WEEKS.map((w, idx) =>
    idx === gapIdx
      ? makeTrendPoint(w, false, null)
      : makeTrendPoint(w, idx === lastIdx, {
          mainPass: Number((96 + (idx % 4)).toFixed(1)),
          firstTry: Number((98.4 + (idx % 3) * 0.2).toFixed(1)),
          falseRed: Number((2.5 - idx * 0.08).toFixed(1)),
          flakyRate: Number((1.2 - idx * 0.03).toFixed(2)),
          runTimeMs: 810_000 - idx * 5_500,
        }),
  );

  const mobileSeries = UTC_MONDAY_WEEKS.map((w, idx) =>
    idx === gapIdx
      ? makeTrendPoint(w, false, null)
      : makeTrendPoint(w, idx === lastIdx, {
          mainPass: Number((22 + idx * 0.8).toFixed(1)),
          firstTry: Number((94.8 + idx * 0.15).toFixed(1)),
          falseRed: Number((9.2 - idx * 0.15).toFixed(1)),
          flakyRate: Number((2.9 - idx * 0.04).toFixed(2)),
          runTimeMs: null, // Unorchestrated
        }),
  );

  return {
    overall,
    by_repo: [
      {
        repository: REPOS.DESKTOP,
        display_name: REPO_LABELS[REPOS.DESKTOP]!,
        series: desktopSeries,
      },
      {
        repository: REPOS.WEB_SERVER,
        display_name: REPO_LABELS[REPOS.WEB_SERVER]!,
        series: webSeries,
      },
      {
        repository: REPOS.MOBILE,
        display_name: REPO_LABELS[REPOS.MOBILE]!,
        series: mobileSeries,
      },
    ],
  };
}

function build30RunHistory(
  testId: string,
  repo: string,
  state: 'new' | 'ongoing' | 'fixed',
): KPITestDetailRunPoint[] {
  const entries: KPITestDetailRunPoint[] = [];
  for (let i = 0; i < 30; i += 1) {
    const dayOffset = 29 - i;
    const createdAt = new Date(Date.parse(NOW_ISO) - dayOffset * 86_400_000).toISOString();
    let outcome: 'passed' | 'flaky' | 'failed' = 'passed';
    if (state === 'new' && i >= 26 && i % 2 === 0) {
      outcome = 'flaky';
    } else if (state === 'ongoing' && (i === 5 || i === 12 || i === 19 || i === 25 || i === 28)) {
      outcome = 'flaky';
    } else if (state === 'fixed' && (i === 4 || i === 9)) {
      outcome = 'flaky';
    } else if (i === 15 && state !== 'fixed') {
      outcome = 'failed';
    }

    const attemptsSummary =
      outcome === 'flaky'
        ? 'Failed, then passed'
        : outcome === 'failed'
          ? 'Failed all attempts'
          : 'Passed first try';
    const rgId = makeSeedUuid('41000000', i + 1);
    const prNumber = 10300 + i;
    const commitSha = `deadbeef${i.toString(16).padStart(4, '0')}`;
    entries.push({
      report_group_id: rgId,
      outcome,
      stage: 'pr',
      lane:
        repo === REPOS.MOBILE
          ? 'mobile-pr-detox-ios'
          : repo === REPOS.DESKTOP
            ? 'desktop-pr'
            : 'playwright-full',
      platform: repo === REPOS.MOBILE ? 'ios' : 'web',
      commit_sha: commitSha,
      short_sha: commitSha.slice(0, 7),
      branch: `pr-${prNumber}`,
      gh_pr_number: prNumber,
      created_at: createdAt,
      report_url: `/reports/g/${rgId}?test=${testId}`,
      github_pr_url: `https://github.com/${repo}/pull/${prNumber}`,
      attempts_summary: attemptsSummary,
      signature_ids: outcome === 'passed' ? [] : [SEEDED_IDS.SIGNATURES.INTERACTIVE_DIALOG_1],
    });
  }
  return entries;
}

function buildSeeded90d(): ProfileDataset {
  const weeklyTrends = buildWeeklyTrendsSeeded();

  const summaryCards: KPIOverviewKpiCard[] = [
    {
      metric: 'main_pass_rate',
      slug: 'main-pass',
      title: 'Main pass rate',
      value: 67.9,
      prior_value: 61.0,
      display_value: '68%',
      comparison_text: 'Oct 61% → Nov 68%',
      direction_label: 'Improving',
      target: PROPOSED_TARGETS.main_pass_rate!,
      target_label: 'Proposed target',
      grade: makeGrade('off_track', 'Off track', '27% below target', 67.9, 95, 'gte'),
      sample_size: 28,
      sample_label: '68% (19 of 28 runs)',
      sparkline: weeklyTrends.overall.map((p) => p.main_pass_rate),
      href: ROUTES.KPI_MAIN_PASS,
    },
    {
      metric: 'first_try_test_rate',
      slug: 'first-try',
      title: 'First-try tests',
      value: 98.4,
      prior_value: 97.9,
      display_value: '98.4%',
      comparison_text: 'Oct 97.9% → Nov 98.4%',
      direction_label: 'Improving',
      target: PROPOSED_TARGETS.first_try_test_rate!,
      target_label: 'Proposed target',
      grade: makeGrade('at_risk', 'At risk', '0.6% below target', 98.4, 99, 'gte'),
      sample_size: 12_683,
      sample_label: '98.4% (12,480 of 12,683 tests)',
      sparkline: weeklyTrends.overall.map((p) => p.first_try_test_rate),
      href: ROUTES.KPI_FIRST_TRY,
    },
    {
      metric: 'pr_false_red_rate',
      slug: 'false-red',
      title: 'PR false-red rate',
      value: 3.6,
      prior_value: 6.2,
      display_value: '3.6%',
      comparison_text: 'Oct 6.2% → Nov 3.6%',
      direction_label: 'Improving',
      target: PROPOSED_TARGETS.pr_false_red_rate!,
      target_label: 'Proposed target',
      grade: makeGrade('on_track', 'On track', 'Within target', 3.6, 5, 'lte'),
      sample_size: 28,
      sample_label: '3.6% (1 of 28 red PR runs)',
      sparkline: weeklyTrends.overall.map((p) => p.pr_false_red_rate),
      href: ROUTES.KPI_FALSE_RED,
    },
    {
      metric: 'flaky_test_rate',
      slug: 'flaky',
      title: 'Flaky test rate',
      value: 1.4,
      prior_value: 1.7,
      display_value: '1.4%',
      comparison_text: 'Oct 1.7% → Nov 1.4%',
      direction_label: 'Improving',
      target: PROPOSED_TARGETS.flaky_test_rate!,
      target_label: 'Proposed target',
      grade: makeGrade('on_track', 'On track', 'Within target', 1.4, 1.5, 'lte'),
      sample_size: 1_280,
      sample_label: '1.4% (18 of 1,280 tests)',
      sparkline: weeklyTrends.overall.map((p) => p.flaky_test_rate),
      href: ROUTES.KPI_FLAKY,
    },
    {
      metric: 'pr_run_time_p50_ms',
      slug: 'run-time',
      title: 'PR run time (median)',
      value: 744_000,
      prior_value: 830_000,
      display_value: '12m 24s',
      comparison_text: 'Oct 13m 50s → Nov 12m 24s',
      direction_label: 'Faster',
      target: PROPOSED_TARGETS.pr_run_time_p50_ms!,
      target_label: 'Proposed target',
      grade: makeGrade('on_track', 'On track', 'Within target', 744_000, 900_000, 'lte'),
      sample_size: 18,
      sample_label: '12m 24s median · p90 20m 52s (18 orchestrated runs)',
      sparkline: weeklyTrends.overall.map((p) => p.e2e_p50_ms),
      href: ROUTES.KPI_RUN_TIME,
    },
  ];

  const momMonths: KPIOverviewMoMRow[] = [
    {
      month_key: '2026-09',
      month_label: 'Sep 2026',
      is_current: false,
      is_partial: false,
      metrics: [
        {
          metric: 'main_pass_rate',
          value: 58,
          display_value: '58%',
          sample_size: 24,
          grade: makeGrade('off_track', 'Off track', '37% below target', 58, 95, 'gte'),
        },
        {
          metric: 'first_try_test_rate',
          value: 97.4,
          display_value: '97.4%',
          sample_size: 10_500,
          grade: makeGrade('at_risk', 'At risk', '1.6% below target', 97.4, 99, 'gte'),
        },
        {
          metric: 'pr_false_red_rate',
          value: 7.4,
          display_value: '7.4%',
          sample_size: 27,
          grade: makeGrade('off_track', 'Off track', '2.4% above target', 7.4, 5, 'lte'),
        },
        {
          metric: 'flaky_test_rate',
          value: 2.1,
          display_value: '2.1%',
          sample_size: 1_100,
          grade: makeGrade('off_track', 'Off track', '0.6% above target', 2.1, 1.5, 'lte'),
        },
        {
          metric: 'pr_run_time_p50_ms',
          value: 875_000,
          display_value: '14m 35s',
          sample_size: 16,
          grade: makeGrade('on_track', 'On track', 'Within target', 875_000, 900_000, 'lte'),
        },
      ],
    },
    {
      month_key: '2026-10',
      month_label: 'Oct 2026',
      is_current: false,
      is_partial: false,
      metrics: [
        {
          metric: 'main_pass_rate',
          value: 61,
          display_value: '61%',
          sample_size: 26,
          grade: makeGrade('off_track', 'Off track', '34% below target', 61, 95, 'gte'),
        },
        {
          metric: 'first_try_test_rate',
          value: 97.9,
          display_value: '97.9%',
          sample_size: 11_400,
          grade: makeGrade('at_risk', 'At risk', '1.1% below target', 97.9, 99, 'gte'),
        },
        {
          metric: 'pr_false_red_rate',
          value: 6.2,
          display_value: '6.2%',
          sample_size: 25,
          grade: makeGrade('off_track', 'Off track', '1.2% above target', 6.2, 5, 'lte'),
        },
        {
          metric: 'flaky_test_rate',
          value: 1.7,
          display_value: '1.7%',
          sample_size: 1_210,
          grade: makeGrade('off_track', 'Off track', '0.2% above target', 1.7, 1.5, 'lte'),
        },
        {
          metric: 'pr_run_time_p50_ms',
          value: 830_000,
          display_value: '13m 50s',
          sample_size: 17,
          grade: makeGrade('on_track', 'On track', 'Within target', 830_000, 900_000, 'lte'),
        },
      ],
    },
    {
      month_key: '2026-11',
      month_label: 'Nov 2026',
      is_current: true,
      is_partial: true,
      metrics: [
        {
          metric: 'main_pass_rate',
          value: 68,
          display_value: '68%',
          sample_size: 28,
          grade: makeGrade('off_track', 'Off track', '27% below target', 68, 95, 'gte'),
        },
        {
          metric: 'first_try_test_rate',
          value: 98.4,
          display_value: '98.4%',
          sample_size: 12_683,
          grade: makeGrade('at_risk', 'At risk', '0.6% below target', 98.4, 99, 'gte'),
        },
        {
          metric: 'pr_false_red_rate',
          value: 3.6,
          display_value: '3.6%',
          sample_size: 28,
          grade: makeGrade('on_track', 'On track', 'Within target', 3.6, 5, 'lte'),
        },
        {
          metric: 'flaky_test_rate',
          value: 1.4,
          display_value: '1.4%',
          sample_size: 1_280,
          grade: makeGrade('on_track', 'On track', 'Within target', 1.4, 1.5, 'lte'),
        },
        {
          metric: 'pr_run_time_p50_ms',
          value: 744_000,
          display_value: '12m 24s',
          sample_size: 18,
          grade: makeGrade('on_track', 'On track', 'Within target', 744_000, 900_000, 'lte'),
        },
      ],
    },
  ];

  const scorecardRepos: KPIOverviewScorecardRow[] = [
    {
      repository: REPOS.DESKTOP,
      display_name: REPO_LABELS[REPOS.DESKTOP]!,
      is_orchestrated: false,
      runs_count: 18,
      main_pass_rate: makeGrade('off_track', 'Off track', '35% below target', 60.0, 95, 'gte'),
      first_try_test_rate: makeGrade('at_risk', 'At risk', '0.9% below target', 98.1, 99, 'gte'),
      pr_false_red_rate: makeGrade('on_track', 'On track', 'Within target', 0.0, 5, 'lte'),
      // Meets <=1.5% target but worsening vs prior 0.7% -> at_risk
      flaky_test_rate: makeGrade(
        'at_risk',
        'At risk',
        'Within target, worsening vs prior',
        1.0,
        1.5,
        'lte',
      ),
      pr_run_time_p50_ms: makeGrade(
        'not_applicable',
        'Not tracked',
        'Not orchestrated yet',
        null,
        900_000,
        'lte',
      ),
      href: `${ROUTES.KPI_OVERVIEW}?repo=${encodeURIComponent(REPOS.DESKTOP)}`,
    },
    {
      repository: REPOS.WEB_SERVER,
      display_name: REPO_LABELS[REPOS.WEB_SERVER]!,
      is_orchestrated: true,
      runs_count: 29,
      main_pass_rate: makeGrade('on_track', 'On track', 'Within target', 100.0, 95, 'gte'),
      first_try_test_rate: makeGrade('on_track', 'On track', 'Within target', 99.2, 99, 'gte'),
      pr_false_red_rate: makeGrade('on_track', 'On track', 'Within target', 0.0, 5, 'lte'),
      flaky_test_rate: makeGrade('on_track', 'On track', 'Within target', 0.9, 1.5, 'lte'),
      pr_run_time_p50_ms: makeGrade(
        'on_track',
        'On track',
        'Within target',
        744_000,
        900_000,
        'lte',
      ),
      href: `${ROUTES.KPI_OVERVIEW}?repo=${encodeURIComponent(REPOS.WEB_SERVER)}`,
    },
    {
      repository: REPOS.MOBILE,
      display_name: REPO_LABELS[REPOS.MOBILE]!,
      is_orchestrated: false,
      runs_count: 21,
      main_pass_rate: makeGrade('off_track', 'Off track', '66.4% below target', 28.6, 95, 'gte'),
      first_try_test_rate: makeGrade('at_risk', 'At risk', '3.8% below target', 95.2, 99, 'gte'),
      pr_false_red_rate: makeGrade('off_track', 'Off track', '2.1% above target', 7.1, 5, 'lte'),
      flaky_test_rate: makeGrade('off_track', 'Off track', '0.9% above target', 2.4, 1.5, 'lte'),
      pr_run_time_p50_ms: makeGrade(
        'not_applicable',
        'Not tracked',
        'Not orchestrated yet',
        null,
        900_000,
        'lte',
      ),
      href: `${ROUTES.KPI_OVERVIEW}?repo=${encodeURIComponent(REPOS.MOBILE)}`,
    },
  ];

  const lanes: KPIMetricLaneRow[] = [
    {
      repository: REPOS.MOBILE,
      display_name: REPO_LABELS[REPOS.MOBILE]!,
      lane: 'mobile-main-maestro-android-e2e',
      stage: 'main',
      runs_count: 1,
      passed_count: 0,
      failed_count: 1,
      value: 0,
      display_value: '0% (0 of 1 runs)',
      grade: makeGrade('not_applicable', 'Too few runs', 'Needs at least 5 runs', 0, 95, 'gte'),
      is_perfect: false,
      is_low_sample: true,
      is_orchestrated: false,
    },
    {
      repository: REPOS.MOBILE,
      display_name: REPO_LABELS[REPOS.MOBILE]!,
      lane: 'mobile-main-detox-ios',
      stage: 'main',
      runs_count: 2,
      passed_count: 1,
      failed_count: 1,
      value: 50.0,
      display_value: '50% (1 of 2 runs)',
      grade: makeGrade('not_applicable', 'Too few runs', 'Needs at least 5 runs', 50, 95, 'gte'),
      is_perfect: false,
      is_low_sample: true,
      is_orchestrated: false,
    },
    {
      repository: REPOS.DESKTOP,
      display_name: REPO_LABELS[REPOS.DESKTOP]!,
      lane: 'desktop-main',
      stage: 'main',
      runs_count: 10,
      passed_count: 6,
      failed_count: 4,
      value: 60.0,
      display_value: '60% (6 of 10 runs)',
      grade: makeGrade('off_track', 'Off track', '35% below target', 60, 95, 'gte'),
      is_perfect: false,
      is_low_sample: false,
      is_orchestrated: false,
    },
    {
      repository: REPOS.WEB_SERVER,
      display_name: REPO_LABELS[REPOS.WEB_SERVER]!,
      lane: 'playwright-full',
      stage: 'main',
      runs_count: 6,
      passed_count: 6,
      failed_count: 0,
      value: 100.0,
      display_value: '100% (6 of 6 runs)',
      grade: makeGrade('on_track', 'On track', 'Within target', 100, 95, 'gte'),
      is_perfect: true,
      is_low_sample: false,
      is_orchestrated: true,
    },
    {
      repository: REPOS.WEB_SERVER,
      display_name: REPO_LABELS[REPOS.WEB_SERVER]!,
      lane: 'cypress-full-enterprise',
      stage: 'main',
      runs_count: 5,
      passed_count: 5,
      failed_count: 0,
      value: 100.0,
      display_value: '100% (5 of 5 runs)',
      grade: makeGrade('on_track', 'On track', 'Within target', 100, 95, 'gte'),
      is_perfect: true,
      is_low_sample: false,
      is_orchestrated: true,
    },
    {
      repository: REPOS.MOBILE,
      display_name: REPO_LABELS[REPOS.MOBILE]!,
      lane: 'mobile-pr-detox-ios',
      stage: 'pr',
      runs_count: 2,
      passed_count: 0,
      failed_count: 2,
      value: 0,
      display_value: '0% (0 of 2 red runs)',
      grade: makeGrade(
        'not_applicable',
        'Too few red runs',
        'Needs at least 5 red runs',
        0,
        5,
        'lte',
      ),
      is_perfect: false,
      is_low_sample: true,
      is_orchestrated: false,
    },
  ];

  // 32 failure signatures covering Active, Quiet (dormant), New, Rising, Resurfaced
  const categorySpecs: Array<{
    category: string;
    categoryClass: string;
    errorClass: string;
  }> = [
    { category: 'UI Timeout', categoryClass: 'kpi-cat-timeout', errorClass: 'TimeoutError' },
    { category: 'API Error', categoryClass: 'kpi-cat-api', errorClass: 'APIError' },
    {
      category: 'Element Missing',
      categoryClass: 'kpi-cat-element',
      errorClass: 'ElementNotFound',
    },
    { category: 'Assertion', categoryClass: 'kpi-cat-assertion', errorClass: 'AssertionError' },
    { category: 'Failure', categoryClass: 'kpi-cat-other', errorClass: 'Error' },
    { category: 'Infra', categoryClass: 'kpi-cat-infra', errorClass: 'InfraError' },
  ];

  const signatureDefs: Array<{
    id: string;
    cat: (typeof categorySpecs)[number];
    message: string;
    shortSummary: string;
    topFrame: string;
    repo: string;
    state: KPIRecurringFailureRow['state'];
    trendDirection: 'New' | 'Rising' | 'Falling' | 'Steady';
    occ: number;
    tests: number;
    runs: number;
    aiTriageLabel: string;
  }> = [
    {
      id: SEEDED_IDS.SIGNATURES.INTERACTIVE_DIALOG_1,
      cat: categorySpecs[0]!,
      message:
        'TimeoutError: interactive_dialog submit button #interactive-dialog-submit remained disabled',
      shortSummary: 'interactive_dialog submit button #interactive-dialog-submit remained disabled',
      topFrame: 'e2e/channels/interactive_dialog.spec.ts:48',
      repo: REPOS.WEB_SERVER,
      state: 'Active',
      trendDirection: 'Steady',
      occ: 34,
      tests: 14,
      runs: 18,
      aiTriageLabel: 'Unblocked (0.89)',
    },
    {
      id: SEEDED_IDS.SIGNATURES.INTERACTIVE_DIALOG_2,
      cat: categorySpecs[2]!,
      message: 'Error: interactive_dialog modal container did not mount after slash command',
      shortSummary: 'interactive_dialog modal container did not mount after slash command',
      topFrame: 'e2e/channels/interactive_dialog_modal.spec.ts:91',
      repo: REPOS.WEB_SERVER,
      state: 'Active',
      trendDirection: 'Rising',
      occ: 38,
      tests: 16,
      runs: 19,
      aiTriageLabel: 'Needs review',
    },
    {
      id: SEEDED_IDS.SIGNATURES.CHANNEL_ATTR_API,
      cat: categorySpecs[1]!,
      message:
        'Channel attribute API returned 500 Internal Server Error on PATCH /api/v4/channels/attrs',
      shortSummary: 'Channel attribute API returned 500 Internal Server Error',
      topFrame: 'e2e/api/channel_attributes.spec.ts:74',
      repo: REPOS.WEB_SERVER,
      state: 'Active',
      trendDirection: 'Steady',
      occ: 27,
      tests: 9,
      runs: 14,
      aiTriageLabel: 'Blocked (0.91)',
    },
    {
      id: SEEDED_IDS.SIGNATURES.UPSTREAM_REFUSED,
      cat: categorySpecs[5]!,
      message: 'connect ECONNREFUSED 127.0.0.1:8065 upstream connection refused during app boot',
      shortSummary: 'upstream connection refused during app boot',
      topFrame: 'detox/e2e/support/server_boot.ts:29',
      repo: REPOS.MOBILE,
      state: 'Active',
      trendDirection: 'Rising',
      occ: 22,
      tests: 11,
      runs: 12,
      aiTriageLabel: 'Not triaged',
    },
    {
      id: SEEDED_IDS.SIGNATURES.RESURFACED,
      cat: categorySpecs[3]!,
      message: 'expect(received).toBe(expected) Expected unread badge count 3 but received 0',
      shortSummary: 'Expected unread badge count 3 but received 0',
      topFrame: 'e2e/desktop/unread_badge.spec.ts:112',
      repo: REPOS.DESKTOP,
      state: 'Resurfaced',
      trendDirection: 'New',
      occ: 19,
      tests: 5,
      runs: 10,
      aiTriageLabel: 'Not triaged',
    },
    {
      id: SEEDED_IDS.SIGNATURES.DORMANT,
      cat: categorySpecs[4]!,
      message: 'Legacy WebSocket reconnect timeout after server restart on cluster node B',
      shortSummary: 'Legacy WebSocket reconnect timeout after server restart',
      topFrame: 'e2e/cluster/ws_reconnect.spec.ts:63',
      repo: REPOS.WEB_SERVER,
      state: 'Quiet',
      trendDirection: 'Falling',
      occ: 8,
      tests: 3,
      runs: 4,
      aiTriageLabel: 'Unblocked (0.86)',
    },
    {
      id: SEEDED_IDS.SIGNATURES.RISING,
      cat: categorySpecs[0]!,
      message:
        'TimeoutError: waiting for selector [data-testid="channel-header-title"] on iOS simulator',
      shortSummary: 'waiting for selector [data-testid="channel-header-title"]',
      topFrame: 'detox/e2e/test/channels/header_nav.e2e.ts:55',
      repo: REPOS.MOBILE,
      state: 'Active',
      trendDirection: 'Rising',
      occ: 29,
      tests: 8,
      runs: 15,
      aiTriageLabel: 'Needs review',
    },
  ];

  const signatures: KPIRecurringFailureRow[] = signatureDefs.map((s, idx) => ({
    signature_id: s.id,
    fingerprint: `sig-fp-${idx + 1}`,
    algo_version: 2,
    error_class: s.cat.errorClass,
    normalized_message: s.message,
    top_frame: s.topFrame,
    category: s.cat.category,
    category_class: s.cat.categoryClass,
    short_summary: s.shortSummary,
    merged_signature_ids: [s.id],
    state: s.state,
    quiet_days: s.state === 'Quiet' ? 35 : 0,
    occurrence_count: s.occ,
    raw_attempt_count: s.occ + 3,
    group_count: s.runs,
    affected_test_count: s.tests,
    affected_test_runs: s.runs,
    rate_per_1k: Number(((s.occ / 200) * 1000).toFixed(1)),
    occurrences_14d: Math.ceil(s.occ / 2),
    affected_runs_14d: Math.ceil(s.runs / 2),
    rate_per_1k_14d: Number(((s.occ / 2 / 100) * 1000).toFixed(1)),
    prior_occurrences_14d: s.trendDirection === 'New' ? 0 : Math.floor(s.occ / 4),
    prior_affected_runs_14d: s.trendDirection === 'New' ? 0 : Math.floor(s.runs / 4),
    prior_rate_per_1k_14d: s.trendDirection === 'New' ? 0 : 12.5,
    delta_rate_per_1k:
      s.trendDirection === 'Rising' ? 8.4 : s.trendDirection === 'Falling' ? -5.2 : 1.0,
    occurrences_7d: Math.max(1, Math.floor(s.occ / 3)),
    affected_runs_7d: Math.max(1, Math.floor(s.runs / 3)),
    trend_14d: [2, 3, 2, 4, 3, 5, 4, 6, 5, 7, 6, 8, 7, 9],
    trend_direction: s.trendDirection,
    first_seen_at: '2026-10-18T04:00:00Z',
    last_seen_at: new Date(
      Date.parse(NOW_ISO) - (s.state === 'Quiet' ? 35 : idx + 1) * 86_400_000,
    ).toISOString(),
    repositories: [s.repo],
    apps: [s.repo.split('/').pop() ?? s.repo],
    lanes: [
      s.repo === REPOS.MOBILE
        ? 'mobile-pr-detox-ios'
        : s.repo === REPOS.DESKTOP
          ? 'desktop-main'
          : 'playwright-full',
    ],
    pr_numbers: [10398],
    latest_verdict_label: s.aiTriageLabel === 'Not triaged' ? null : s.aiTriageLabel,
  }));

  for (let i = signatures.length; i < 32; i += 1) {
    const id = makeSeedUuid('20000000', i + 10);
    const cat = categorySpecs[i % categorySpecs.length]!;
    const state: KPIRecurringFailureRow['state'] = i % 5 === 0 ? 'Quiet' : 'Active';
    const trendDirection: 'New' | 'Rising' | 'Steady' =
      state === 'Quiet' ? 'Steady' : i % 4 === 0 ? 'New' : i % 3 === 0 ? 'Rising' : 'Steady';
    const repo = i % 3 === 0 ? REPOS.MOBILE : i % 2 === 0 ? REPOS.DESKTOP : REPOS.WEB_SERVER;
    const occ = 40 - i;
    const tests = (i % 7) + 1;
    const runs = (i % 9) + 2;
    const hasDialogToken = i % 6 === 0;
    const msg = hasDialogToken
      ? `${cat.errorClass}: interactive_dialog pattern #${i + 1} in suite worker`
      : `${cat.errorClass}: failure pattern #${i + 1} in suite worker`;
    signatures.push({
      signature_id: id,
      fingerprint: `sig-fp-${i + 1}`,
      algo_version: 2,
      error_class: cat.errorClass,
      normalized_message: msg,
      top_frame: `e2e/specs/pattern_${i + 1}.spec.ts:${20 + i}`,
      category: cat.category,
      category_class: cat.categoryClass,
      short_summary: msg,
      merged_signature_ids: [id],
      state,
      quiet_days: state === 'Quiet' ? 34 : 0,
      occurrence_count: occ,
      raw_attempt_count: occ + 1,
      group_count: runs,
      affected_test_count: tests,
      affected_test_runs: runs,
      rate_per_1k: Number(((occ / 200) * 1000).toFixed(1)),
      occurrences_14d: Math.ceil(occ / 2),
      affected_runs_14d: Math.ceil(runs / 2),
      rate_per_1k_14d: Number(((occ / 2 / 100) * 1000).toFixed(1)),
      prior_occurrences_14d: trendDirection === 'New' ? 0 : Math.floor(occ / 4),
      prior_affected_runs_14d: trendDirection === 'New' ? 0 : Math.floor(runs / 4),
      prior_rate_per_1k_14d: trendDirection === 'New' ? 0 : 10.0,
      delta_rate_per_1k: trendDirection === 'Rising' ? 4.2 : 0.5,
      occurrences_7d: Math.max(1, Math.floor(occ / 3)),
      affected_runs_7d: Math.max(1, Math.floor(runs / 3)),
      trend_14d: [1, 1, 2, 1, 2, 3, 2, 2, 3, 2, 3, 4, 3, 4],
      trend_direction: trendDirection,
      first_seen_at: '2026-10-20T04:00:00Z',
      last_seen_at: new Date(
        Date.parse(NOW_ISO) - (state === 'Quiet' ? 34 : (i % 10) + 1) * 86_400_000,
      ).toISOString(),
      repositories: [repo],
      apps: [repo.split('/').pop() ?? repo],
      lanes: [
        repo === REPOS.MOBILE
          ? 'mobile-pr-detox-ios'
          : repo === REPOS.DESKTOP
            ? 'desktop-main'
            : 'playwright-full',
      ],
      pr_numbers: [10400 + i],
      latest_verdict_label: i % 2 === 0 ? null : 'Unblocked (0.88)',
    });
  }

  const sharedRootCauses: KPISharedRootCauseGroup[] = [
    {
      token: 'interactive_dialog',
      label: 'interactive dialog',
      signature_count: 3,
      total_occurrences: 72,
      signature_ids: [
        SEEDED_IDS.SIGNATURES.INTERACTIVE_DIALOG_1,
        SEEDED_IDS.SIGNATURES.INTERACTIVE_DIALOG_2,
      ],
      sample_summary: 'interactive_dialog submit button remained disabled',
    },
    {
      token: 'channel_attr',
      label: 'channel attr',
      signature_count: 2,
      total_occurrences: 27,
      signature_ids: [SEEDED_IDS.SIGNATURES.CHANNEL_ATTR_API],
      sample_summary: 'Channel attribute API returned 500 Internal Server Error',
    },
    {
      token: 'server_boot',
      label: 'server boot',
      signature_count: 2,
      total_occurrences: 22,
      signature_ids: [SEEDED_IDS.SIGNATURES.UPSTREAM_REFUSED],
      sample_summary: 'upstream connection refused during app boot',
    },
  ];

  const chipMap = new Map<string, KPIErrorTypeChip>();
  for (const s of signatures) {
    const cat = s.category ?? 'Failure';
    const cls = s.category_class ?? 'kpi-cat-other';
    const cur = chipMap.get(cat);
    if (cur) {
      cur.count += 1;
    } else {
      chipMap.set(cat, { category: cat, category_class: cls, count: 1 });
    }
  }
  const errorTypeChips = [...chipMap.values()].sort((a, b) => b.count - a.count);

  // Build 32 flaky tests across New, Ongoing, Fixed
  const seedFlakyDefs: Array<{
    id: string;
    key: string;
    title: string;
    file: string;
    repo: string;
    framework: string;
    platform: string;
    lanes: string[];
    state: 'new' | 'ongoing' | 'fixed';
    flake_rate: number;
    flaky_commits: number;
    total_commits: number;
    runs_affected: number;
  }> = [
    {
      id: SEEDED_IDS.TESTS.FLAKY_NEW,
      key: 'MM-T3205',
      title: 'MM-T3205 User opens channel switcher on iOS simulator',
      file: 'detox/e2e/test/channels/channel_switcher.e2e.ts',
      repo: REPOS.MOBILE,
      framework: 'detox',
      platform: 'ios',
      lanes: ['mobile-pr-detox-ios', 'mobile-main-detox-ios'],
      state: 'new',
      flake_rate: 18.2,
      flaky_commits: 4,
      total_commits: 22,
      runs_affected: 14,
    },
    {
      id: SEEDED_IDS.TESTS.FLAKY_ONGOING,
      key: 'MM-T4786_7',
      title: 'MM-T4786_7 Interactive dialog validation preserves input on slow API',
      file: 'e2e/channels/interactive_dialog.spec.ts',
      repo: REPOS.WEB_SERVER,
      framework: 'playwright',
      platform: 'web',
      lanes: ['playwright-full', 'cypress-full-enterprise'],
      state: 'ongoing',
      flake_rate: 24.0,
      flaky_commits: 12,
      total_commits: 50,
      runs_affected: 28,
    },
    {
      id: SEEDED_IDS.TESTS.FLAKY_FIXED,
      key: 'MM-T2190',
      title: 'MM-T2190 Desktop spellcheck context menu renders within 500ms',
      file: 'e2e/desktop/spellcheck_menu.spec.ts',
      repo: REPOS.DESKTOP,
      framework: 'playwright',
      platform: 'web',
      lanes: ['desktop-main', 'desktop-pr'],
      state: 'fixed',
      flake_rate: 0.0,
      flaky_commits: 0,
      total_commits: 18,
      runs_affected: 6,
    },
    {
      id: SEEDED_IDS.TESTS.FALSE_RED_CAUSE,
      key: 'MM-T5102',
      title: 'MM-T5102 Push notification deep link opens target DM thread',
      file: 'detox/e2e/test/notifications/deep_link.e2e.ts',
      repo: REPOS.MOBILE,
      framework: 'detox',
      platform: 'android',
      lanes: ['mobile-pr-detox-android'],
      state: 'ongoing',
      flake_rate: 14.3,
      flaky_commits: 6,
      total_commits: 42,
      runs_affected: 19,
    },
  ];

  const flakyTests: KPIFlakyTestRow[] = seedFlakyDefs.map((t, idx) => ({
    test_id: t.id,
    test_key: t.key,
    zephyr_key: t.key,
    file: t.file,
    full_title: t.title,
    repository: t.repo,
    app: t.repo.split('/').pop() ?? null,
    framework: t.framework,
    project: null,
    platform: t.platform,
    flaky_commit_count: t.flaky_commits,
    total_commit_count: t.total_commits,
    total_runs: t.runs_affected + 10,
    flake_rate: t.flake_rate,
    impact_score: t.flaky_commits * t.runs_affected,
    state: t.state,
    runs_after_last_flaky: t.state === 'fixed' ? 8 : 0,
    last_flaky_at: new Date(
      Date.parse(NOW_ISO) - (t.state === 'fixed' ? 18 : idx + 1) * 86_400_000,
    ).toISOString(),
    last_commit_sha: `deadbeef000${idx}`,
    last_run_url: `/reports/g/${makeSeedUuid('41000000', idx + 1)}?test=${t.id}`,
    lanes: t.lanes,
  }));

  for (let i = flakyTests.length; i < 32; i += 1) {
    const seedIdx = i + 16; // 20..47 matching seed.go extra_test_20..47
    const id = makeSeedUuid('10000000', seedIdx);
    const state: 'new' | 'ongoing' | 'fixed' =
      seedIdx % 6 === 0 ? 'fixed' : seedIdx % 4 === 0 ? 'new' : 'ongoing';
    const repo =
      seedIdx % 3 === 0 ? REPOS.MOBILE : seedIdx % 3 === 1 ? REPOS.DESKTOP : REPOS.WEB_SERVER;
    const platform = repo === REPOS.MOBILE ? 'ios' : 'web';
    const flakyCommits = state === 'fixed' ? 0 : (seedIdx % 7) + 2;
    const runsAffected = (seedIdx % 10) + 5;
    flakyTests.push({
      test_id: id,
      test_key: `MM-T${6000 + seedIdx}`,
      zephyr_key: `MM-T${6000 + seedIdx}`,
      file: `e2e/specs/flaky_${seedIdx}.spec.ts`,
      full_title: `MM-T${6000 + seedIdx} Deterministic flaky scenario #${seedIdx}`,
      repository: repo,
      app: repo.split('/').pop() ?? null,
      framework: repo === REPOS.MOBILE ? 'detox' : 'playwright',
      project: null,
      platform,
      flaky_commit_count: flakyCommits,
      total_commit_count: 25,
      total_runs: runsAffected + 8,
      flake_rate: state === 'fixed' ? 0 : Number(((flakyCommits / 25) * 100).toFixed(1)),
      impact_score: flakyCommits * runsAffected,
      state,
      runs_after_last_flaky: state === 'fixed' ? 6 : 0,
      last_flaky_at: new Date(
        Date.parse(NOW_ISO) - (state === 'fixed' ? 17 : (seedIdx % 9) + 1) * 86_400_000,
      ).toISOString(),
      last_commit_sha: `deadbeef${seedIdx.toString(16).padStart(4, '0')}`,
      last_run_url: `/reports/g/${makeSeedUuid('41000000', (seedIdx % 25) + 1)}?test=${id}`,
      lanes: [
        repo === REPOS.MOBILE
          ? 'mobile-pr-detox-ios'
          : repo === REPOS.DESKTOP
            ? 'desktop-pr'
            : 'playwright-full',
      ],
    });
  }

  flakyTests.sort((a, b) => (b.impact_score ?? 0) - (a.impact_score ?? 0));

  const testDetails: Record<string, TestDetailResponse> = {};
  for (const testItem of flakyTests) {
    const history = build30RunHistory(
      testItem.test_id,
      testItem.repository,
      (testItem.state as 'new' | 'ongoing' | 'fixed') ?? 'ongoing',
    );
    const howItFails: KPITestDetailFailureGroup[] = signatures.slice(0, 2).map((sig) => ({
      signature_id: sig.signature_id,
      category: sig.category ?? 'Failure',
      category_class: sig.category_class ?? 'kpi-cat-other',
      short_summary: sig.short_summary ?? sig.normalized_message,
      error_class: sig.error_class,
      normalized_message: sig.normalized_message,
      top_frame: sig.top_frame,
      occurrence_count: sig.occurrence_count,
      latest_verdict_label: sig.latest_verdict_label,
    }));
    const whereItFlakes: KPITestDetailLaneRow[] = testItem.lanes.map((laneName, idx) => ({
      lane: laneName,
      stage: 'pr',
      platform: testItem.platform ?? 'web',
      runs_count: 15 + idx * 5,
      flaky_count: testItem.state === 'fixed' ? 0 : 3 + idx,
      fail_count: testItem.state === 'fixed' ? 0 : 1,
      flake_rate: testItem.state === 'fixed' ? 0 : 18.5 - idx * 3,
    }));
    testDetails[testItem.test_id] = {
      computed_at: NOW_ISO,
      filters: makeFilters({ repo: testItem.repository, platform: testItem.platform ?? '' }),
      notices: [],
      sample_size: history.length,
      test_id: testItem.test_id,
      test_key: testItem.test_key,
      zephyr_key: testItem.zephyr_key,
      file: testItem.file,
      full_title: testItem.full_title,
      repository: testItem.repository,
      app: testItem.app ?? 'mattermost',
      framework: testItem.framework,
      github_file_url: `https://github.com/${testItem.repository}/blob/main/${testItem.file}`,
      state: testItem.state ?? 'ongoing',
      is_flaky: testItem.state !== 'fixed',
      first_seen_at: '2026-10-12T08:15:00Z',
      last_seen_at: NOW_ISO,
      latest_verdict_label: 'Unblocked (0.88)',
      summary: {
        flake_rate: testItem.flake_rate,
        flaky_commits: testItem.flaky_commit_count,
        total_commits: testItem.total_commit_count,
        runs_affected: Math.max(1, testItem.total_runs - 10),
        total_runs: testItem.total_runs,
        pass_count: testItem.total_runs - 3,
        fail_count: 1,
        flaky_count: testItem.state === 'fixed' ? 0 : 2,
        first_flaky_at: '2026-10-12T08:15:00Z',
        last_flaky_at: testItem.last_flaky_at,
      },
      run_history: history,
      how_it_fails: howItFails,
      where_it_flakes: whereItFlakes,
      recent_runs: [...history].reverse().slice(0, 10),
    };
  }

  // AI Triage verdicts including conflicting PR #40217 lanes & <70% low-confidence verdict
  const verdicts: KPIPRTriageVerdictRow[] = [
    {
      id: SEEDED_IDS.TRIAGE_IDS.CONFLICT_UNBLOCKED,
      report_group_id: SEEDED_IDS.REPORT_GROUPS.CONFLICT_PR_40217_A,
      has_workflow_summary: true,
      repository: REPOS.WEB_SERVER,
      pr_number: SEEDED_IDS.PR_NUMBERS.CONFLICT_PR,
      lane: 'upgrade-from-release-12.0',
      commit_sha: 'pr40217commit001',
      run_url: `/reports/g/${SEEDED_IDS.REPORT_GROUPS.CONFLICT_PR_40217_A}`,
      test_title: 'MM-T4786_7 Interactive dialog validation preserves input on slow API',
      signature_id: SEEDED_IDS.SIGNATURES.INTERACTIVE_DIALOG_1,
      error_class: 'TimeoutError',
      error_message:
        'TimeoutError: interactive_dialog submit button #interactive-dialog-submit remained disabled',
      label: 'flaky-infra',
      outcome: 'unblocked',
      decided_by: 'llm',
      rule: 'ai',
      confidence: 0.88,
      model: 'claude-sonnet',
      summary:
        '### AI Triage Summary\n\n- Matched flaky interactive_dialog pattern; unblocked on lane A.',
      triage_url: 'https://github.com/mattermost/mattermost/actions/runs/900402171',
      reused: false,
      is_conflict: true,
      needs_review: true,
      created_at: '2026-11-29T18:10:00Z',
    },
    {
      id: SEEDED_IDS.TRIAGE_IDS.CONFLICT_BLOCKED,
      report_group_id: SEEDED_IDS.REPORT_GROUPS.CONFLICT_PR_40217_B,
      has_workflow_summary: true,
      repository: REPOS.WEB_SERVER,
      pr_number: SEEDED_IDS.PR_NUMBERS.CONFLICT_PR,
      lane: 'upgrade-from-release-12.1',
      commit_sha: 'pr40217commit001',
      run_url: `/reports/g/${SEEDED_IDS.REPORT_GROUPS.CONFLICT_PR_40217_B}`,
      test_title: 'MM-T4786_7 Interactive dialog validation preserves input on slow API',
      signature_id: SEEDED_IDS.SIGNATURES.INTERACTIVE_DIALOG_1,
      error_class: 'TimeoutError',
      error_message:
        'TimeoutError: interactive_dialog submit button #interactive-dialog-submit remained disabled',
      label: 'product-bug',
      outcome: 'blocked',
      decided_by: 'llm',
      rule: 'ai',
      confidence: 0.87,
      model: 'claude-sonnet',
      summary: '### AI Triage Summary\n\n- Conflicting blocked verdict recorded on lane B.',
      triage_url: 'https://github.com/mattermost/mattermost/actions/runs/900402172',
      reused: false,
      is_conflict: true,
      needs_review: true,
      created_at: '2026-11-29T18:12:00Z',
    },
    {
      id: SEEDED_IDS.TRIAGE_IDS.LOW_CONFIDENCE,
      report_group_id: SEEDED_IDS.REPORT_GROUPS.PR_FALSE_RED_SPECIFIC,
      has_workflow_summary: false,
      repository: REPOS.MOBILE,
      pr_number: SEEDED_IDS.PR_NUMBERS.FALSE_RED_SPECIFIC,
      lane: 'mobile-pr-detox-ios',
      commit_sha: 'pr10402commit001',
      run_url: `/reports/g/${SEEDED_IDS.REPORT_GROUPS.PR_FALSE_RED_SPECIFIC}`,
      test_title: 'MM-T3205 User opens channel switcher on iOS simulator',
      signature_id: SEEDED_IDS.SIGNATURES.RISING,
      error_class: 'TimeoutError',
      error_message: 'TimeoutError: waiting for selector [data-testid="channel-header-title"]',
      label: 'flaky-infra',
      outcome: 'unblocked',
      decided_by: 'llm',
      rule: 'ai',
      confidence: 0.62,
      model: 'claude-sonnet',
      summary: '### AI Triage Summary\n\n- Low confidence (62% < 70%) verdict requiring review.',
      triage_url: 'https://github.com/mattermost/mattermost-mobile/actions/runs/90010402',
      reused: false,
      is_conflict: false,
      needs_review: true,
      created_at: '2026-11-28T11:30:00Z',
    },
    {
      id: SEEDED_IDS.TRIAGE_IDS.HIGH_CONFIDENCE_BLOCKED,
      report_group_id: SEEDED_IDS.REPORT_GROUPS.PR_FALSE_RED_MAIN,
      has_workflow_summary: true,
      repository: REPOS.WEB_SERVER,
      pr_number: SEEDED_IDS.PR_NUMBERS.FALSE_RED_SHARED,
      lane: 'cypress-full',
      commit_sha: 'pr10398commit001',
      run_url: `/reports/g/${SEEDED_IDS.REPORT_GROUPS.PR_FALSE_RED_MAIN}`,
      test_title: 'MM-T4786_7 Interactive dialog validation preserves input on slow API',
      signature_id: SEEDED_IDS.SIGNATURES.CHANNEL_ATTR_API,
      error_class: 'APIError',
      error_message: 'Channel attribute API returned 500 Internal Server Error',
      label: 'product-bug',
      outcome: 'blocked',
      decided_by: 'llm',
      rule: 'R-04',
      confidence: 0.94,
      model: 'claude-sonnet',
      summary:
        '### AI Triage Summary\n\n- Rule R-04 matched active main-branch API 500 regression.',
      triage_url: 'https://github.com/mattermost/mattermost/actions/runs/90010398',
      reused: true,
      is_conflict: false,
      needs_review: false,
      created_at: '2026-11-27T14:00:00Z',
    },
  ];

  const triageConflicts: KPITriageConflict[] = [
    {
      repository: REPOS.WEB_SERVER,
      gh_pr_number: SEEDED_IDS.PR_NUMBERS.CONFLICT_PR,
      signature_id: SEEDED_IDS.SIGNATURES.INTERACTIVE_DIALOG_1,
      signature_summary:
        'interactive_dialog submit button #interactive-dialog-submit remained disabled',
      unblocked: [verdicts[0]!],
      blocked: [verdicts[1]!],
    },
  ];

  const triageSummaries: Record<string, string> = {
    [SEEDED_IDS.REPORT_GROUPS.CONFLICT_PR_40217_A]:
      '### AI Triage Summary\n\n- **PR #40217** (`upgrade-from-release-12.0`)\n- Signature matched prior flaky pattern on `interactive_dialog`.\n- **Needs review**: opposite verdict recorded in `upgrade-from-release-12.1`.',
    [SEEDED_IDS.REPORT_GROUPS.CONFLICT_PR_40217_B]:
      '### AI Triage Summary\n\n- **PR #40217** (`upgrade-from-release-12.1`)\n- Treated as regression risk pending manual verification.',
    [SEEDED_IDS.REPORT_GROUPS.PR_FALSE_RED_SPECIFIC]:
      '### AI Triage Summary\n\n- Low confidence (`62%` < `70%` threshold).\n- Flagged for engineer review.',
    [SEEDED_IDS.REPORT_GROUPS.PR_FALSE_RED_MAIN]:
      '### AI Triage Summary\n\n- Rule `R-04` matched active main-branch API 500 regression.',
  };

  const triageWeeklyCounts: KPITriageWeeklyCount[] = [
    {
      week_start: '2026-11-23',
      is_partial: false,
      bucket_label: '',
      unblocked: 1,
      blocked: 1,
      other: 0,
      total: 2,
    },
    {
      week_start: '2026-11-30',
      is_partial: true,
      bucket_label: 'Partial week',
      unblocked: 1,
      blocked: 1,
      other: 0,
      total: 2,
    },
  ];

  const signatureDetails: Record<string, FailureDetailResponse> = {};
  for (const sig of signatures) {
    const dailySeries: KPIFailureDailyPoint[] = (sig.trend_14d ?? []).map((occ, idx) => ({
      date: new Date(Date.parse(NOW_ISO) - (13 - idx) * 86_400_000).toISOString().slice(0, 10),
      occurrence_count: occ,
      raw_attempt_count: occ + 1,
      group_count: Math.max(1, Math.ceil(occ / 2)),
      affected_test_runs: Math.max(1, Math.ceil(occ / 2)),
      rate_per_1k: Number(((occ / 50) * 1000).toFixed(1)),
    }));
    const repoSlug = sig.repositories[0] ?? REPOS.WEB_SERVER;
    const affectedTests: KPIFailureAffectedTest[] = flakyTests
      .filter((t) => t.repository === repoSlug)
      .slice(0, 5)
      .map((t) => ({
        test_id: t.test_id,
        test_key: t.test_key,
        zephyr_key: t.zephyr_key,
        file: t.file,
        full_title: t.full_title,
        repository: t.repository,
        framework: t.framework,
        group_count: 3,
        run_count: t.total_runs,
        fail_count: 2,
        last_seen_at: sig.last_seen_at,
      }));
    const affectedRepos: KPIFailureAffectedRepo[] = [
      {
        repository: repoSlug,
        app: repoSlug.split('/').pop() ?? repoSlug,
        occurrence_count: sig.occurrence_count,
        group_count: sig.group_count,
        affected_runs: sig.affected_test_runs,
        rate_per_1k: sig.rate_per_1k,
        lanes: sig.lanes,
      },
    ];
    const matchedVerdict = verdicts.find((v) => v.signature_id === sig.signature_id);
    const latestVerdict: KPIFailureVerdict | null = matchedVerdict
      ? {
          id: matchedVerdict.id,
          label: matchedVerdict.label,
          decided_by: matchedVerdict.decided_by,
          rule: matchedVerdict.rule,
          confidence: matchedVerdict.confidence,
          summary: matchedVerdict.summary,
          model: matchedVerdict.model,
          triage_url: matchedVerdict.triage_url,
          created_at: matchedVerdict.created_at,
        }
      : null;

    signatureDetails[sig.signature_id] = {
      computed_at: NOW_ISO,
      notices: [],
      filters: makeFilters({ repo: repoSlug }),
      requested_signature_id: sig.signature_id,
      canonical_signature_id: sig.signature_id,
      merged_into_id: null,
      merged_signature_ids: sig.merged_signature_ids,
      fingerprint: sig.fingerprint,
      algo_version: sig.algo_version,
      error_class: sig.error_class,
      normalized_message: sig.normalized_message,
      top_frame: sig.top_frame,
      category: sig.category,
      category_class: sig.category_class,
      short_summary: sig.short_summary,
      sample_message: sig.normalized_message,
      state: sig.state,
      quiet_days: sig.quiet_days,
      occurrence_count: sig.occurrence_count,
      raw_attempt_count: sig.raw_attempt_count,
      group_count: sig.group_count,
      group_count_7d:
        sig.occurrences_7d > 0
          ? Math.min(sig.group_count, Math.max(1, Math.floor(sig.group_count / 3)))
          : 0,
      affected_test_count: sig.affected_test_count,
      affected_test_runs: sig.affected_test_runs,
      rate_per_1k: sig.rate_per_1k,
      occurrences_14d: sig.occurrences_14d,
      affected_runs_14d: sig.affected_runs_14d,
      rate_per_1k_14d: sig.rate_per_1k_14d,
      prior_occurrences_14d: sig.prior_occurrences_14d,
      prior_affected_runs_14d: sig.prior_affected_runs_14d,
      prior_rate_per_1k_14d: sig.prior_rate_per_1k_14d,
      delta_rate_per_1k: sig.delta_rate_per_1k,
      occurrences_7d: sig.occurrences_7d,
      affected_runs_7d: sig.affected_runs_7d,
      last_seen_at: sig.last_seen_at,
      first_seen: {
        first_seen_at: sig.first_seen_at,
        report_group_id: SEEDED_IDS.REPORT_GROUPS.CONFLICT_PR_40217_A,
        repository: repoSlug,
        lane: sig.lanes[0] ?? 'playwright-full',
        branch: 'pr-40217',
        commit_sha: 'pr40217commit001',
        gh_pr_number: 40217,
        run_url: `/reports/g/${SEEDED_IDS.REPORT_GROUPS.CONFLICT_PR_40217_A}`,
      },
      latest_run_url: `/reports/g/${SEEDED_IDS.REPORT_GROUPS.CONFLICT_PR_40217_A}`,
      latest_verdict: latestVerdict,
      daily_series: dailySeries,
      affected_tests: affectedTests,
      affected_tests_truncated: false,
      affected_tests_limit: 100,
      affected_repos: affectedRepos,
      pr_numbers: sig.pr_numbers,
    };
  }

  const falseRedRuns: KPIRedPRLaneRow[] = [
    {
      report_group_id: SEEDED_IDS.REPORT_GROUPS.PR_FALSE_RED_RERUN,
      repository: REPOS.MOBILE,
      app: 'mattermost-mobile',
      lane: 'mobile-pr-detox-android',
      branch: 'pr-10394',
      gh_pr_number: SEEDED_IDS.PR_NUMBERS.FALSE_RED_RERUN,
      commit_sha: 'a1b2c3d4',
      gh_run_id: 'run-pr-10394',
      gh_run_attempt: '1',
      platform: 'android',
      framework: 'detox',
      has_orchestration: false,
      orch_status: null,
      created_at: '2026-11-28T09:00:00Z',
      age_seconds: 175_000,
      settled: true,
      still_red: false,
      went_green_on_rerun: true,
      failing_on_main: false,
      other_prs_count: 0,
      all_signatures_failing_elsewhere: false,
      failed_signature_count: 1,
      tests_failed: 1,
      reason: 'went_green_on_rerun',
      cause: 'flaky_rerun',
      run_url: `/reports/g/${SEEDED_IDS.REPORT_GROUPS.PR_FALSE_RED_RERUN}`,
      flaky_tests: [
        {
          test_id: SEEDED_IDS.TESTS.FALSE_RED_CAUSE,
          full_title: 'MM-T5102 Push notification deep link opens target DM thread',
          file: 'detox/e2e/test/notifications/deep_link.e2e.ts',
        },
      ],
    },
  ];

  const falseRedByRepo: FalseRedResponse['by_repo'] = [
    {
      repository: REPOS.DESKTOP,
      display_name: REPO_LABELS[REPOS.DESKTOP]!,
      false_red_rate: 0.0,
      grade: makeGrade('on_track', 'On track', 'Within target', 0.0, 5, 'lte'),
      settled_red_lanes: 8,
      settled_false_red_lanes: 0,
      unsettled_red_lanes: 1,
      went_green_on_rerun: 0,
      failing_elsewhere: 2,
      other: 6,
      reports_href: `${ROUTES.REPORTS}?repository=${encodeURIComponent(REPOS.DESKTOP)}&event=pr&status=failed`,
    },
    {
      repository: REPOS.WEB_SERVER,
      display_name: REPO_LABELS[REPOS.WEB_SERVER]!,
      false_red_rate: 0.0,
      grade: makeGrade('on_track', 'On track', 'Within target', 0.0, 5, 'lte'),
      settled_red_lanes: 6,
      settled_false_red_lanes: 0,
      unsettled_red_lanes: 0,
      went_green_on_rerun: 0,
      failing_elsewhere: 3,
      other: 3,
      reports_href: `${ROUTES.REPORTS}?repository=${encodeURIComponent(REPOS.WEB_SERVER)}&event=pr&status=failed`,
    },
    {
      repository: REPOS.MOBILE,
      display_name: REPO_LABELS[REPOS.MOBILE]!,
      false_red_rate: 7.1,
      grade: makeGrade('off_track', 'Off track', '2.1% above target', 7.1, 5, 'lte'),
      settled_red_lanes: 14,
      settled_false_red_lanes: 1,
      unsettled_red_lanes: 1,
      went_green_on_rerun: 1,
      failing_elsewhere: 2,
      other: 11,
      reports_href: `${ROUTES.REPORTS}?repository=${encodeURIComponent(REPOS.MOBILE)}&event=pr&status=failed`,
    },
  ];

  const falseRedAttribution: FalseRedResponse['attribution'] = [
    {
      cause: 'flaky_rerun',
      reason: 'went_green_on_rerun',
      label: 'Flaky rerun',
      description: 'Went green on rerun with no code change.',
      count: 1,
      share: 3.6,
      reports_href: `${ROUTES.REPORTS}?event=pr&status=failed&cause=flaky_rerun`,
    },
    {
      cause: 'shared_or_main',
      reason: 'failing_elsewhere',
      label: 'Shared or main issue',
      description: 'Failure signature also occurring on main or other PRs.',
      count: 7,
      share: 25.0,
      reports_href: `${ROUTES.REPORTS}?event=pr&status=failed&cause=shared_or_main`,
    },
    {
      cause: 'pr_specific',
      reason: 'other',
      label: 'PR-specific',
      description: 'Unique to this PR branch.',
      count: 20,
      share: 71.4,
      reports_href: `${ROUTES.REPORTS}?event=pr&status=failed&cause=pr_specific`,
    },
  ];

  const falseRedTestsBehind: FalseRedResponse['tests_behind_false_reds'] = [
    {
      test_id: SEEDED_IDS.TESTS.FALSE_RED_CAUSE,
      full_title: 'MM-T5102 Push notification deep link opens target DM thread',
      file: 'detox/e2e/test/notifications/deep_link.e2e.ts',
      repository: REPOS.MOBILE,
      false_reds: 1,
      runs_count: 1,
    },
  ];

  const laneCoverage: KPILaneCoverage = {
    total_lanes: lanes.length,
    orchestrated_lanes: 2,
    upload_only_lanes: 4,
    strict_supported_lanes: 2,
    total_runs: 68,
    orchestrated_runs: 29,
    upload_only_runs: 39,
    covered_lanes: lanes.map((l) => l.lane),
    upload_only_lane_names: lanes.filter((l) => !l.is_orchestrated).map((l) => l.lane),
    notes: [],
  };

  const reports: SeededReportRecord[] = [
    {
      repository: REPOS.MOBILE,
      entry: {
        report_id: SEEDED_IDS.REPORT_GROUPS.PR_FALSE_RED_RERUN,
        framework: 'detox',
        name: 'mobile-pr-detox-android',
        status: 'completed',
        branch: 'pr-10394',
        commit: 'a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f60001',
        short_sha: 'a1b2c3d',
        gh_run_attempt: '1',
        gh_run_id: 'run-pr-10394',
        gh_pr_number: SEEDED_IDS.PR_NUMBERS.FALSE_RED_RERUN,
        stage: 'pr',
        platform: 'android',
        test_stats: { total: 10, passed: 9, failed: 1, skipped: 0, flaky: 0 },
        created_at: '2026-11-28T09:00:00Z',
        url_path: `/reports/g/${SEEDED_IDS.REPORT_GROUPS.PR_FALSE_RED_RERUN}`,
      },
      cause: 'flaky_rerun',
    },
    {
      repository: REPOS.WEB_SERVER,
      entry: {
        report_id: SEEDED_IDS.REPORT_GROUPS.PR_FALSE_RED_MAIN,
        framework: 'cypress',
        name: 'cypress-full',
        status: 'completed',
        branch: 'pr-10398',
        commit: 'b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a10002',
        short_sha: 'b2c3d4e',
        gh_run_attempt: '1',
        gh_run_id: 'run-pr-10398',
        gh_pr_number: SEEDED_IDS.PR_NUMBERS.FALSE_RED_SHARED,
        stage: 'pr',
        platform: 'web',
        test_stats: { total: 20, passed: 19, failed: 1, skipped: 0, flaky: 0 },
        created_at: '2026-11-27T14:00:00Z',
        url_path: `/reports/g/${SEEDED_IDS.REPORT_GROUPS.PR_FALSE_RED_MAIN}`,
      },
      cause: 'shared_or_main',
    },
    {
      repository: REPOS.MOBILE,
      entry: {
        report_id: SEEDED_IDS.REPORT_GROUPS.PR_FALSE_RED_SPECIFIC,
        framework: 'detox',
        name: 'mobile-pr-detox-ios',
        status: 'completed',
        branch: 'pr-10402',
        commit: 'c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b20003',
        short_sha: 'c3d4e5f',
        gh_run_attempt: '1',
        gh_run_id: 'run-pr-10402',
        gh_pr_number: SEEDED_IDS.PR_NUMBERS.FALSE_RED_SPECIFIC,
        stage: 'pr',
        platform: 'ios',
        test_stats: { total: 12, passed: 11, failed: 1, skipped: 0, flaky: 0 },
        created_at: '2026-11-28T11:30:00Z',
        url_path: `/reports/g/${SEEDED_IDS.REPORT_GROUPS.PR_FALSE_RED_SPECIFIC}`,
      },
      cause: 'pr_specific',
    },
    {
      repository: REPOS.DESKTOP,
      entry: {
        report_id: makeSeedUuid('40000000', 8),
        framework: 'playwright',
        name: 'desktop-main',
        status: 'completed',
        branch: 'main',
        commit: 'd4e5f6a7b8c9d4e5f6a7b8c9d4e5f6a7b8c90004',
        short_sha: 'd4e5f6a',
        gh_run_attempt: '1',
        gh_run_id: 'run-desktop-main-1',
        stage: 'main',
        platform: 'web',
        test_stats: { total: 50, passed: 48, failed: 2, skipped: 0, flaky: 0 },
        created_at: '2026-11-29T07:00:00Z',
        url_path: `/reports/g/${makeSeedUuid('40000000', 8)}`,
      },
      cause: null,
    },
    {
      repository: REPOS.WEB_SERVER,
      entry: {
        report_id: makeSeedUuid('40000000', 20),
        framework: 'playwright',
        name: 'playwright-full',
        status: 'completed',
        branch: 'main',
        commit: 'e5f6a7b8c9d0e5f6a7b8c9d0e5f6a7b8c9d00005',
        short_sha: 'e5f6a7b',
        gh_run_attempt: '1',
        gh_run_id: 'run-pw-main-1',
        stage: 'main',
        platform: 'web',
        test_stats: { total: 100, passed: 100, failed: 0, skipped: 0, flaky: 0 },
        created_at: '2026-11-29T12:00:00Z',
        url_path: `/reports/g/${makeSeedUuid('40000000', 20)}`,
      },
      cause: null,
    },
  ];

  for (let i = 1; i <= 30; i += 1) {
    const reportId = makeSeedUuid('41000000', i);
    const matchedTest = seedFlakyDefs[i - 1];
    const repo =
      matchedTest?.repo ??
      (i % 3 === 0 ? REPOS.MOBILE : i % 3 === 1 ? REPOS.DESKTOP : REPOS.WEB_SERVER);
    reports.push({
      repository: repo,
      entry: {
        report_id: reportId,
        framework: matchedTest?.framework ?? (repo === REPOS.MOBILE ? 'detox' : 'playwright'),
        name:
          matchedTest?.lanes[0] ??
          (repo === REPOS.MOBILE
            ? 'mobile-pr-detox-ios'
            : repo === REPOS.DESKTOP
              ? 'desktop-pr'
              : 'playwright-full'),
        status: i === 15 ? 'failed' : 'completed',
        branch: `pr-${10300 + i - 1}`,
        commit: `deadbeef${(i - 1).toString(16).padStart(4, '0')}${'0'.repeat(28)}`,
        short_sha: 'deadbef',
        gh_run_attempt: '1',
        gh_run_id: `run-history-${i}`,
        gh_pr_number: 10300 + i - 1,
        stage: 'pr',
        platform: matchedTest?.platform ?? (repo === REPOS.MOBILE ? 'ios' : 'web'),
        test_stats: {
          total: 10,
          passed: i === 15 ? 9 : 10,
          failed: i === 15 ? 1 : 0,
          skipped: 0,
          flaky: 0,
        },
        created_at: new Date(Date.parse(NOW_ISO) - i * 86_400_000).toISOString(),
        url_path: `/reports/g/${reportId}`,
      },
      cause: i % 4 === 0 ? 'flaky_rerun' : null,
    });
  }

  const topFailuresItems: KPIOverviewTopFailureItem[] = signatures.slice(0, 3).map((s) => ({
    signature_id: s.signature_id,
    category: s.category ?? 'Failure',
    category_class: s.category_class ?? 'kpi-cat-other',
    short_summary: s.short_summary ?? s.normalized_message,
    state: s.state,
    occurrence_count: s.occurrence_count,
    rate_per_1k: s.rate_per_1k,
    affected_run_pct: Number(((s.group_count / 200) * 100).toFixed(1)),
    trend_direction: s.trend_direction ?? 'Steady',
    href: `${ROUTES.KPI_FAILURES}/${s.signature_id}`,
  }));

  const topFlakyItems: KPIOverviewTopFlakyItem[] = flakyTests.slice(0, 3).map((t) => ({
    test_id: t.test_id,
    full_title: t.full_title,
    repository: t.repository,
    flaky_commit_count: t.flaky_commit_count,
    total_commit_count: t.total_commit_count,
    total_runs: t.total_runs,
    flake_rate: t.flake_rate,
    impact_score: t.impact_score ?? 0,
    last_run_url: t.last_run_url,
    href: `${ROUTES.KPI_TESTS}/${t.test_id}`,
  }));

  const overview: OverviewResponse = {
    computed_at: NOW_ISO,
    filters: makeFilters({ window: '30d' }),
    highlighted_metric: 'main_pass_rate',
    sample_size: 28,
    filter_options: DEFAULT_FILTER_OPTIONS,
    notices: [],
    degraded: false,
    cards: okPanel({
      cards: summaryCards,
      health_rollup: {
        on_track: 3,
        at_risk: 1,
        off_track: 1,
        not_applicable: 0,
        period_label: 'November health',
        summary_text:
          'All five KPIs improved on October. Main pass rate is still well below target.',
      },
    }),
    weekly_trends: okPanel(weeklyTrends),
    mom_table: okPanel({ months: momMonths }),
    scorecard: okPanel({ repos: scorecardRepos }),
    top_failures: okPanel({
      items: topFailuresItems,
      total_count: signatures.length,
      href: ROUTES.KPI_FAILURES,
    }),
    top_flaky: okPanel({
      items: topFlakyItems,
      total_count: flakyTests.length,
      href: ROUTES.KPI_FLAKY,
    }),
    triage_summary: okPanel({
      total_verdicts: verdicts.length,
      triaged_prs: new Set(verdicts.map((v) => v.pr_number)).size,
      unblocked_count: verdicts.filter((v) => v.outcome === 'unblocked').length,
      blocked_count: verdicts.filter((v) => v.outcome === 'blocked').length,
      needs_review_count: verdicts.filter((v) => v.needs_review).length,
      conflict_count: triageConflicts.length,
      reuse_rate: 25,
      reasons: [
        { reason: 'ai', count: 3 },
        { reason: 'R-04', count: 1 },
      ],
      unblock_reasons: [{ reason: 'ai', count: 2 }],
      block_reasons: [
        { reason: 'ai', count: 1 },
        { reason: 'R-04', count: 1 },
      ],
      total_ai_cost_usd: 1.42,
      href: ROUTES.KPI_TRIAGE,
    }),
  };

  return {
    profile: 'seeded-90d',
    overview,
    weeklyTrendsByMetric: {
      main_pass_rate: weeklyTrends,
      first_try_test_rate: weeklyTrends,
      pr_false_red_rate: weeklyTrends,
      flaky_test_rate: weeklyTrends,
      pr_run_time_p50_ms: weeklyTrends,
    },
    lanes,
    flakyTests,
    testDetails,
    signatures,
    signatureDetails,
    sharedRootCauses,
    errorTypeChips,
    verdicts,
    triageConflicts,
    triageSummaries,
    triageWeeklyCounts,
    falseRedRuns,
    falseRedByRepo,
    falseRedAttribution,
    falseRedTestsBehind,
    unsettledRedLanes: 2,
    laneCoverage,
    reports,
  };
}

function buildEmptyDb(): ProfileDataset {
  const emptyCards: KPIOverviewKpiCard[] = Object.values(PROPOSED_TARGETS).map((target) => ({
    metric: target.metric,
    slug:
      target.metric === 'pr_false_red_rate'
        ? 'false-red'
        : target.metric === 'flaky_test_rate'
          ? 'flaky'
          : target.metric === 'first_try_test_rate'
            ? 'first-try'
            : target.metric === 'pr_run_time_p50_ms'
              ? 'run-time'
              : 'main-pass',
    title:
      target.metric === 'main_pass_rate'
        ? 'Main pass rate'
        : target.metric === 'first_try_test_rate'
          ? 'First-try tests'
          : target.metric === 'pr_false_red_rate'
            ? 'PR false-red rate'
            : target.metric === 'flaky_test_rate'
              ? 'Flaky test rate'
              : 'PR run time (median)',
    value: null,
    prior_value: null,
    display_value: '—',
    comparison_text: 'No prior period',
    direction_label: 'No data',
    target,
    target_label: target.label,
    grade: makeGrade(
      'not_applicable',
      'Not tracked',
      'No data yet',
      null,
      target.threshold,
      target.direction,
    ),
    sample_size: 0,
    sample_label: '0 of 0',
    sparkline: [],
    href:
      target.metric === 'pr_false_red_rate'
        ? ROUTES.KPI_FALSE_RED
        : target.metric === 'flaky_test_rate'
          ? ROUTES.KPI_FLAKY
          : target.metric === 'first_try_test_rate'
            ? ROUTES.KPI_FIRST_TRY
            : target.metric === 'pr_run_time_p50_ms'
              ? ROUTES.KPI_RUN_TIME
              : ROUTES.KPI_MAIN_PASS,
  }));

  const emptyTrends: KPIOverviewWeeklyTrendsPanel = { overall: [], by_repo: [] };

  const overview: OverviewResponse = {
    computed_at: NOW_ISO,
    filters: makeFilters({ window: '30d' }),
    highlighted_metric: 'main_pass_rate',
    sample_size: 0,
    filter_options: { apps: [], repos: [], stages: [], lanes: [], platforms: [] },
    notices: [],
    degraded: false,
    cards: okPanel({
      cards: emptyCards,
      health_rollup: {
        on_track: 0,
        at_risk: 0,
        off_track: 0,
        not_applicable: 5,
        period_label: 'November health',
        summary_text: 'No runs recorded in the selected window yet.',
      },
    }),
    weekly_trends: okPanel(emptyTrends),
    mom_table: okPanel({ months: [] }),
    scorecard: okPanel({ repos: [] }),
    top_failures: okPanel({ items: [], total_count: 0, href: ROUTES.KPI_FAILURES }),
    top_flaky: okPanel({ items: [], total_count: 0, href: ROUTES.KPI_FLAKY }),
    triage_summary: okPanel({
      total_verdicts: 0,
      triaged_prs: 0,
      unblocked_count: 0,
      blocked_count: 0,
      needs_review_count: 0,
      conflict_count: 0,
      reuse_rate: null,
      unblock_reasons: [],
      block_reasons: [],
      href: ROUTES.KPI_TRIAGE,
    }),
  };

  return {
    profile: 'empty-db',
    overview,
    weeklyTrendsByMetric: {
      main_pass_rate: emptyTrends,
      first_try_test_rate: emptyTrends,
      pr_false_red_rate: emptyTrends,
      flaky_test_rate: emptyTrends,
      pr_run_time_p50_ms: emptyTrends,
    },
    lanes: [],
    flakyTests: [],
    testDetails: {},
    signatures: [],
    signatureDetails: {},
    sharedRootCauses: [],
    errorTypeChips: [],
    verdicts: [],
    triageConflicts: [],
    triageSummaries: {},
    triageWeeklyCounts: [],
    falseRedRuns: [],
    falseRedByRepo: [],
    falseRedAttribution: [],
    falseRedTestsBehind: [],
    unsettledRedLanes: 0,
    laneCoverage: {
      total_lanes: 0,
      orchestrated_lanes: 0,
      upload_only_lanes: 0,
      strict_supported_lanes: 0,
      total_runs: 0,
      orchestrated_runs: 0,
      upload_only_runs: 0,
      covered_lanes: [],
      upload_only_lane_names: [],
      notes: [],
    },
    reports: [],
  };
}

function buildSingleRun(): ProfileDataset {
  const sig: KPIRecurringFailureRow = {
    signature_id: SEEDED_IDS.SIGNATURES.SINGLE_RUN_SIG,
    fingerprint: 'single-run-fp-1',
    algo_version: 2,
    error_class: 'AssertionError',
    normalized_message: 'expect(received).toBe(expected) single run assertion failure',
    top_frame: 'e2e/single_run.spec.ts:14',
    category: 'Assertion',
    category_class: 'kpi-cat-assertion',
    short_summary: 'single run assertion failure',
    merged_signature_ids: [SEEDED_IDS.SIGNATURES.SINGLE_RUN_SIG],
    state: 'Active',
    quiet_days: 0,
    occurrence_count: 1,
    raw_attempt_count: 1,
    group_count: 1,
    affected_test_count: 1,
    affected_test_runs: 1,
    rate_per_1k: 333.3,
    occurrences_14d: 1,
    affected_runs_14d: 1,
    rate_per_1k_14d: 333.3,
    prior_occurrences_14d: 0,
    prior_affected_runs_14d: 0,
    prior_rate_per_1k_14d: 0,
    delta_rate_per_1k: 333.3,
    occurrences_7d: 1,
    affected_runs_7d: 1,
    trend_14d: [0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1],
    trend_direction: 'New',
    first_seen_at: NOW_ISO,
    last_seen_at: NOW_ISO,
    repositories: [REPOS.WEB_SERVER],
    apps: ['mattermost'],
    lanes: ['playwright-full'],
    pr_numbers: [],
    latest_verdict_label: null,
  };

  const singleCards: KPIOverviewKpiCard[] = [
    {
      metric: 'main_pass_rate',
      slug: 'main-pass',
      title: 'Main pass rate',
      value: 0,
      prior_value: null,
      display_value: '0%',
      comparison_text: 'No prior period',
      direction_label: 'Steady',
      target: PROPOSED_TARGETS.main_pass_rate!,
      target_label: 'Proposed target',
      grade: makeGrade('not_applicable', 'Too few runs', 'Needs at least 5 runs', 0, 95, 'gte'),
      sample_size: 1,
      sample_label: '0% (0 of 1 runs)',
      sparkline: [0],
      href: ROUTES.KPI_MAIN_PASS,
    },
    {
      metric: 'first_try_test_rate',
      slug: 'first-try',
      title: 'First-try tests',
      value: 66.7,
      prior_value: null,
      display_value: '66.7%',
      comparison_text: 'No prior period',
      direction_label: 'Steady',
      target: PROPOSED_TARGETS.first_try_test_rate!,
      target_label: 'Proposed target',
      grade: makeGrade('off_track', 'Off track', '32.3% below target', 66.7, 99, 'gte'),
      sample_size: 3,
      sample_label: '66.7% (2 of 3 tests)',
      sparkline: [66.7],
      href: ROUTES.KPI_FIRST_TRY,
    },
    {
      metric: 'pr_false_red_rate',
      slug: 'false-red',
      title: 'PR false-red rate',
      value: null,
      prior_value: null,
      display_value: '—',
      comparison_text: 'No prior period',
      direction_label: 'No data',
      target: PROPOSED_TARGETS.pr_false_red_rate!,
      target_label: 'Proposed target',
      grade: makeGrade('not_applicable', 'No red runs', 'No red PR runs', null, 5, 'lte'),
      sample_size: 0,
      sample_label: '0 of 0 red PR runs',
      sparkline: [],
      href: ROUTES.KPI_FALSE_RED,
    },
    {
      metric: 'flaky_test_rate',
      slug: 'flaky',
      title: 'Flaky test rate',
      value: 0,
      prior_value: null,
      display_value: '0.0%',
      comparison_text: 'No prior period',
      direction_label: 'Steady',
      target: PROPOSED_TARGETS.flaky_test_rate!,
      target_label: 'Proposed target',
      grade: makeGrade('on_track', 'On track', 'Within target', 0, 1.5, 'lte'),
      sample_size: 3,
      sample_label: '0.0% (0 of 3 tests)',
      sparkline: [0],
      href: ROUTES.KPI_FLAKY,
    },
    {
      metric: 'pr_run_time_p50_ms',
      slug: 'run-time',
      title: 'PR run time (median)',
      value: null,
      prior_value: null,
      display_value: '—',
      comparison_text: 'No prior period',
      direction_label: 'No data',
      target: PROPOSED_TARGETS.pr_run_time_p50_ms!,
      target_label: 'Proposed target',
      grade: makeGrade('not_applicable', 'Not tracked', 'No PR runs yet', null, 900_000, 'lte'),
      sample_size: 0,
      sample_label: 'No PR runs',
      sparkline: [],
      href: ROUTES.KPI_RUN_TIME,
    },
  ];

  const singlePt = makeTrendPoint('2026-11-30', true, {
    mainPass: 0,
    firstTry: 66.7,
    falseRed: null,
    flakyRate: 0,
    runTimeMs: null,
  });

  const singleTrends: KPIOverviewWeeklyTrendsPanel = {
    overall: [singlePt],
    by_repo: [
      {
        repository: REPOS.WEB_SERVER,
        display_name: REPO_LABELS[REPOS.WEB_SERVER]!,
        series: [singlePt],
      },
    ],
  };

  const lanes: KPIMetricLaneRow[] = [
    {
      repository: REPOS.WEB_SERVER,
      display_name: REPO_LABELS[REPOS.WEB_SERVER]!,
      lane: 'playwright-full',
      stage: 'main',
      runs_count: 1,
      passed_count: 0,
      failed_count: 1,
      value: 0,
      display_value: '0% (0 of 1 runs)',
      grade: makeGrade('not_applicable', 'Too few runs', 'Needs at least 5 runs', 0, 95, 'gte'),
      is_perfect: false,
      is_low_sample: true,
      is_orchestrated: true,
    },
  ];

  const nullCell = (metric: string, target: number, dir: 'gte' | 'lte') => ({
    metric,
    value: null,
    display_value: '—',
    sample_size: 0,
    grade: makeGrade('not_applicable', 'Not tracked', 'No data yet', null, target, dir),
  });

  const momMonths: KPIOverviewMoMRow[] = [
    {
      month_key: '2026-09',
      month_label: 'Sep 2026',
      is_current: false,
      is_partial: false,
      metrics: [
        nullCell('main_pass_rate', 95, 'gte'),
        nullCell('first_try_test_rate', 99, 'gte'),
        nullCell('pr_false_red_rate', 5, 'lte'),
        nullCell('flaky_test_rate', 1.5, 'lte'),
        nullCell('pr_run_time_p50_ms', 900_000, 'lte'),
      ],
    },
    {
      month_key: '2026-10',
      month_label: 'Oct 2026',
      is_current: false,
      is_partial: false,
      metrics: [
        nullCell('main_pass_rate', 95, 'gte'),
        nullCell('first_try_test_rate', 99, 'gte'),
        nullCell('pr_false_red_rate', 5, 'lte'),
        nullCell('flaky_test_rate', 1.5, 'lte'),
        nullCell('pr_run_time_p50_ms', 900_000, 'lte'),
      ],
    },
    {
      month_key: '2026-11',
      month_label: 'Nov 2026',
      is_current: true,
      is_partial: true,
      metrics: [
        {
          metric: 'main_pass_rate',
          value: 0,
          display_value: '0%',
          sample_size: 1,
          grade: singleCards[0]!.grade,
        },
        {
          metric: 'first_try_test_rate',
          value: 66.7,
          display_value: '66.7%',
          sample_size: 3,
          grade: singleCards[1]!.grade,
        },
        nullCell('pr_false_red_rate', 5, 'lte'),
        {
          metric: 'flaky_test_rate',
          value: 0,
          display_value: '0.0%',
          sample_size: 3,
          grade: singleCards[3]!.grade,
        },
        nullCell('pr_run_time_p50_ms', 900_000, 'lte'),
      ],
    },
  ];

  const sigDetail: FailureDetailResponse = {
    computed_at: NOW_ISO,
    notices: [],
    filters: makeFilters({ repo: REPOS.WEB_SERVER }),
    requested_signature_id: sig.signature_id,
    canonical_signature_id: sig.signature_id,
    merged_into_id: null,
    merged_signature_ids: [sig.signature_id],
    fingerprint: sig.fingerprint,
    algo_version: 2,
    error_class: sig.error_class,
    normalized_message: sig.normalized_message,
    top_frame: sig.top_frame,
    category: sig.category,
    category_class: sig.category_class,
    short_summary: sig.short_summary,
    sample_message: sig.normalized_message,
    state: sig.state,
    quiet_days: 0,
    occurrence_count: 1,
    raw_attempt_count: 1,
    group_count: 1,
    group_count_7d: 1,
    affected_test_count: 1,
    affected_test_runs: 1,
    rate_per_1k: 333.3,
    occurrences_14d: 1,
    affected_runs_14d: 1,
    rate_per_1k_14d: 333.3,
    prior_occurrences_14d: 0,
    prior_affected_runs_14d: 0,
    prior_rate_per_1k_14d: 0,
    delta_rate_per_1k: 333.3,
    occurrences_7d: 1,
    affected_runs_7d: 1,
    last_seen_at: NOW_ISO,
    first_seen: {
      first_seen_at: NOW_ISO,
      report_group_id: SEEDED_IDS.REPORT_GROUPS.SINGLE_RUN,
      repository: REPOS.WEB_SERVER,
      lane: 'playwright-full',
      branch: 'main',
      commit_sha: '1111aaaa',
      gh_pr_number: null,
      run_url: `/reports/g/${SEEDED_IDS.REPORT_GROUPS.SINGLE_RUN}`,
    },
    latest_run_url: `/reports/g/${SEEDED_IDS.REPORT_GROUPS.SINGLE_RUN}`,
    latest_verdict: null,
    daily_series: [
      {
        date: NOW_ISO.slice(0, 10),
        occurrence_count: 1,
        raw_attempt_count: 1,
        group_count: 1,
        affected_test_runs: 1,
        rate_per_1k: 333.3,
      },
    ],
    affected_tests: [],
    affected_tests_truncated: false,
    affected_tests_limit: 100,
    affected_repos: [
      {
        repository: REPOS.WEB_SERVER,
        app: 'mattermost',
        occurrence_count: 1,
        group_count: 1,
        affected_runs: 1,
        rate_per_1k: 333.3,
        lanes: ['playwright-full'],
      },
    ],
    pr_numbers: [],
  };

  const overview: OverviewResponse = {
    computed_at: NOW_ISO,
    filters: makeFilters({ window: '30d', repo: REPOS.WEB_SERVER }),
    highlighted_metric: 'main_pass_rate',
    sample_size: 1,
    filter_options: {
      apps: ['mattermost'],
      repos: [REPOS.WEB_SERVER],
      stages: ['main'],
      lanes: ['playwright-full'],
      platforms: ['web'],
    },
    notices: [],
    degraded: false,
    cards: okPanel({
      cards: singleCards,
      health_rollup: {
        on_track: 1,
        at_risk: 0,
        off_track: 1,
        not_applicable: 3,
        period_label: 'November health',
        summary_text: '1 main run recorded; lane grading requires at least 5 runs.',
      },
    }),
    weekly_trends: okPanel(singleTrends),
    mom_table: okPanel({ months: momMonths }),
    scorecard: okPanel({
      repos: [
        {
          repository: REPOS.WEB_SERVER,
          display_name: REPO_LABELS[REPOS.WEB_SERVER]!,
          is_orchestrated: true,
          runs_count: 1,
          main_pass_rate: singleCards[0]!.grade,
          first_try_test_rate: singleCards[1]!.grade,
          pr_false_red_rate: singleCards[2]!.grade,
          flaky_test_rate: singleCards[3]!.grade,
          pr_run_time_p50_ms: singleCards[4]!.grade,
          href: `${ROUTES.KPI_OVERVIEW}?repo=${encodeURIComponent(REPOS.WEB_SERVER)}`,
        },
      ],
    }),
    top_failures: okPanel({
      items: [
        {
          signature_id: sig.signature_id,
          category: sig.category ?? 'Assertion',
          category_class: sig.category_class ?? 'kpi-cat-assertion',
          short_summary: sig.short_summary ?? sig.normalized_message,
          state: sig.state,
          occurrence_count: 1,
          rate_per_1k: 333.3,
          trend_direction: 'New',
          href: `${ROUTES.KPI_FAILURES}/${sig.signature_id}`,
        },
      ],
      total_count: 1,
      href: ROUTES.KPI_FAILURES,
    }),
    top_flaky: okPanel({ items: [], total_count: 0, href: ROUTES.KPI_FLAKY }),
    triage_summary: okPanel({
      total_verdicts: 0,
      triaged_prs: 0,
      unblocked_count: 0,
      blocked_count: 0,
      needs_review_count: 0,
      conflict_count: 0,
      reuse_rate: null,
      unblock_reasons: [],
      block_reasons: [],
      href: ROUTES.KPI_TRIAGE,
    }),
  };

  return {
    profile: 'single-run',
    overview,
    weeklyTrendsByMetric: {
      main_pass_rate: singleTrends,
      first_try_test_rate: singleTrends,
      pr_false_red_rate: singleTrends,
      flaky_test_rate: singleTrends,
      pr_run_time_p50_ms: singleTrends,
    },
    lanes,
    flakyTests: [],
    testDetails: {},
    signatures: [sig],
    signatureDetails: { [sig.signature_id]: sigDetail },
    sharedRootCauses: [],
    errorTypeChips: [{ category: 'Assertion', category_class: 'kpi-cat-assertion', count: 1 }],
    verdicts: [],
    triageConflicts: [],
    triageSummaries: {},
    triageWeeklyCounts: [],
    falseRedRuns: [],
    falseRedByRepo: [],
    falseRedAttribution: [],
    falseRedTestsBehind: [],
    unsettledRedLanes: 0,
    laneCoverage: {
      total_lanes: 1,
      orchestrated_lanes: 1,
      upload_only_lanes: 0,
      strict_supported_lanes: 1,
      total_runs: 1,
      orchestrated_runs: 1,
      upload_only_runs: 0,
      covered_lanes: ['playwright-full'],
      upload_only_lane_names: [],
      notes: [],
    },
    reports: [
      {
        repository: REPOS.WEB_SERVER,
        entry: {
          report_id: SEEDED_IDS.REPORT_GROUPS.SINGLE_RUN,
          framework: 'playwright',
          name: 'playwright-full',
          status: 'completed',
          branch: 'main',
          commit: '1111aaaa1111aaaa1111aaaa1111aaaa1111aaaa',
          short_sha: '1111aaa',
          gh_run_attempt: '1',
          gh_run_id: 'run-single-1',
          stage: 'main',
          platform: 'web',
          test_stats: { total: 3, passed: 2, failed: 1, skipped: 0, flaky: 0 },
          created_at: NOW_ISO,
          url_path: `/reports/g/${SEEDED_IDS.REPORT_GROUPS.SINGLE_RUN}`,
        },
        cause: null,
      },
    ],
  };
}

function buildPanelTimeout(): ProfileDataset {
  const base = buildSeeded90d();
  return {
    ...base,
    profile: 'panel-timeout',
    overview: {
      ...base.overview,
      degraded: true,
      weekly_trends: timeoutPanel('weekly_trends'),
      top_failures: timeoutPanel('top_failures'),
    },
  };
}

function buildBadParams(): ProfileDataset {
  const base = buildSeeded90d();
  return {
    ...base,
    profile: 'bad-params',
    overview: {
      ...base.overview,
      notices: ['Invalid query parameters were reset to safe defaults.'],
    },
  };
}

const DATASET_CACHE = new Map<FixtureProfile, ProfileDataset>();

export function getDataset(profile: FixtureProfile): ProfileDataset {
  const cached = DATASET_CACHE.get(profile);
  if (cached) {
    return cached;
  }
  let created: ProfileDataset;
  switch (profile) {
    case 'empty-db':
      created = buildEmptyDb();
      break;
    case 'single-run':
      created = buildSingleRun();
      break;
    case 'panel-timeout':
      created = buildPanelTimeout();
      break;
    case 'bad-params':
      created = buildBadParams();
      break;
    case 'seeded-90d':
    default:
      created = buildSeeded90d();
      break;
  }
  DATASET_CACHE.set(profile, created);
  return created;
}
