import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import type * as React from 'react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type {
  KpiMetricDetailResponse,
  KpiOverviewResponse,
  KpiRepoDetailResponse,
} from '@/schemas/kpi';
import { renderFullAppAt } from '@/test_utils/router';

vi.mock('@/contexts/auth_context', () => ({
  AuthProvider: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  useAuth: () => ({ user: null, isLoading: false, login: vi.fn(), logout: vi.fn() }),
}));

vi.mock('@/contexts/websocket_context', () => ({
  WebSocketProvider: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  useWebSocketStatus: () => ({ status: 'disconnected', reconnect: vi.fn() }),
  useWebSocketSubscribe: () => {},
  useOrchestrationSubscription: () => {},
}));

vi.mock('@/services/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/services/api')>();
  return {
    ...actual,
    useClientConfig: () => ({ data: { html_view_enabled: true, search_min_length: 2 } }),
    useServerInfo: () => ({ data: { version: 'test', commit: 'abc', build_time: 'now' } }),
    useReportRepositories: () => ({ data: { repositories: [] } }),
    useBranchFilters: () => ({ data: { options: [] } }),
    useGroupedReports: () => ({
      data: { total: 0, limit: 50, offset: 0, notices: [], groups: [] },
      isLoading: false,
      error: null,
    }),
    useIndividualReports: () => ({ data: undefined, isLoading: false, error: null }),
    useReportDetail: () => ({ data: undefined, isLoading: false, error: null }),
    useReportSuites: () => ({ data: { suites: [], reports: [] }, isLoading: false, error: null }),
  };
});

const useKpiOverviewMock = vi.fn();
const useKpiRepoDetailMock = vi.fn();
const useKpiMetricDetailMock = vi.fn();

vi.mock('@/services/kpi', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/services/kpi')>();
  return {
    ...actual,
    useKpiOverview: (...args: unknown[]) => useKpiOverviewMock(...args),
    useKpiRepoDetail: (...args: unknown[]) => useKpiRepoDetailMock(...args),
    useKpiMetricDetail: (...args: unknown[]) => useKpiMetricDetailMock(...args),
    useKpiFalseRed: () => ({ data: undefined, isLoading: false, error: null, refetch: vi.fn() }),
    useKpiFlaky: () => ({ data: undefined, isLoading: false, error: null, refetch: vi.fn() }),
    useKpiTestDetail: () => ({ data: undefined, isLoading: false, error: null, refetch: vi.fn() }),
    useKpiTriage: () => ({ data: undefined, isLoading: false, error: null, refetch: vi.fn() }),
    useKpiTriageDetail: () => ({
      data: undefined,
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    }),
    useKpiFailures: () => ({ data: undefined, isLoading: false, error: null, refetch: vi.fn() }),
    useKpiFailureDetail: () => ({
      data: undefined,
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    }),
    useKpiSearch: () => ({ data: undefined, isFetching: false, isError: false }),
  };
});

function makeGrade(
  status: 'on_track' | 'at_risk' | 'off_track' | 'not_applicable',
  value: number | null,
  target: number,
  label: string,
  gapText = '',
  direction = 'gte',
) {
  return { status, label, gap_text: gapText, value, target, direction };
}

function makeTrendPoint(
  weekStart: string,
  bucketLabel: string,
  mainPass: number | null,
  p50Ms: number | null,
  isPartial = false,
) {
  return {
    week_start: weekStart,
    bucket_label: bucketLabel,
    is_partial: isPartial,
    has_activity: mainPass !== null || p50Ms !== null,
    main_pass_rate: mainPass,
    main_lane_pass_rate: mainPass,
    main_strict_lane_pass_rate: mainPass,
    main_tests_total: 100,
    main_lanes_total: 4,
    first_try_test_rate: 97.0,
    first_try_passed: 97,
    first_try_total: 100,
    pr_false_red_rate: 3.6,
    pr_false_red_count: 1,
    pr_settled_red_count: 28,
    flaky_test_rate: 1.3,
    flaky_test_count: 31,
    flaky_tests_total: 2311,
    e2e_p50_ms: p50Ms,
    e2e_p90_ms: p50Ms,
    e2e_sample_count: p50Ms !== null ? 10 : 0,
    recurring_failures_count: 2,
    triage_coverage_rate: 100,
  };
}

function makeFullOverviewFixture(): KpiOverviewResponse {
  return {
    computed_at: '2026-12-01T09:42:00Z',
    filters: {
      app: '',
      repo: '',
      stage: '',
      lane: '',
      platform: '',
      window: '30d',
      sort: 'lane_asc',
      window_days: 30,
      from: '2026-11-01T00:00:00Z',
      to: '2026-12-01T09:42:00Z',
    },
    highlighted_metric: 'main_pass_rate',
    sample_size: 28,
    filter_options: {
      apps: ['mattermost'],
      repos: ['mattermost/desktop', 'mattermost/mattermost', 'mattermost/mattermost-mobile'],
      stages: ['main', 'pr'],
      lanes: ['desktop-master', 'playwright-e2e'],
      platforms: ['linux', 'ios', 'android'],
    },
    notices: [],
    degraded: false,
    cards: {
      data: {
        cards: [
          {
            metric: 'main_pass_rate',
            slug: 'main-pass',
            title: 'Main pass rate',
            value: 68,
            prior_value: 61,
            display_value: '68%',
            comparison_text: 'Oct 61% → Nov 68%',
            direction_label: 'Improving',
            target: {
              metric: 'main_pass_rate',
              repository: '*',
              direction: 'gte',
              threshold: 95,
              unit: 'percent',
              min_sample_size: 10,
              label: 'Proposed target',
              effective_from: '2026-01-01T00:00:00Z',
            },
            target_label: 'Proposed target',
            grade: makeGrade('off_track', 68, 95, 'Off track', '27% below target'),
            sample_size: 28,
            sample_label: '60% (6 of 10 runs)',
            sparkline: [61, 64, null, 68],
            href: '/kpi/main-pass',
          },
          {
            metric: 'first_try_test_rate',
            slug: 'first-try',
            title: 'First-try test pass rate',
            value: 97.0,
            prior_value: 96.4,
            display_value: '97.0%',
            comparison_text: 'Oct 96.4% → Nov 97.0%',
            direction_label: 'Improving',
            target: {
              metric: 'first_try_test_rate',
              repository: '*',
              direction: 'gte',
              threshold: 99,
              unit: 'percent',
              min_sample_size: 10,
              label: 'Proposed target',
              effective_from: '2026-01-01T00:00:00Z',
            },
            target_label: 'Proposed target',
            grade: makeGrade('at_risk', 97.0, 99, 'At risk', '2% below target'),
            sample_size: 2311,
            sample_label: '2,242 of 2,311 tests',
            sparkline: [96, 96.5, 97],
            href: '/kpi/first-try',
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
            target: {
              metric: 'pr_false_red_rate',
              repository: '*',
              direction: 'lte',
              threshold: 5,
              unit: 'percent',
              min_sample_size: 10,
              label: 'Proposed target',
              effective_from: '2026-01-01T00:00:00Z',
            },
            target_label: 'Proposed target',
            grade: makeGrade('on_track', 3.6, 5, 'On track', 'Within target', 'lte'),
            sample_size: 28,
            sample_label: '1 of 28 E2E red runs',
            sparkline: [6.2, 4.5, 3.6],
            href: '/kpi/false-red',
          },
          {
            metric: 'flaky_test_rate',
            slug: 'flaky',
            title: 'Flaky test rate',
            value: 1.3,
            prior_value: 1.5,
            display_value: '1.3%',
            comparison_text: 'Oct 1.5% → Nov 1.3%',
            direction_label: 'Improving',
            target: {
              metric: 'flaky_test_rate',
              repository: '*',
              direction: 'lte',
              threshold: 1.5,
              unit: 'percent',
              min_sample_size: 10,
              label: 'Proposed target',
              effective_from: '2026-01-01T00:00:00Z',
            },
            target_label: 'Proposed target',
            grade: makeGrade('on_track', 1.3, 1.5, 'On track', 'Within target', 'lte'),
            sample_size: 2311,
            sample_label: '31 of 2,311 tests',
            sparkline: [1.5, 1.4, 1.3],
            href: '/kpi/flaky',
          },
          {
            metric: 'pr_run_time_p50_ms',
            slug: 'run-time',
            title: 'PR run time (median)',
            value: 744_000,
            prior_value: 785_000,
            display_value: '12m 24s',
            comparison_text: 'Oct 13m 5s → Nov 12m 24s',
            direction_label: 'Faster',
            target: {
              metric: 'pr_run_time_p50_ms',
              repository: '*',
              direction: 'lte',
              threshold: 900_000,
              unit: 'ms',
              min_sample_size: 10,
              label: 'Proposed target',
              effective_from: '2026-01-01T00:00:00Z',
            },
            target_label: 'Proposed target',
            grade: makeGrade('on_track', 744_000, 900_000, 'On track', 'Within target', 'lte'),
            sample_size: 15,
            sample_label: 'Web & Server only',
            sparkline: [785_000, 760_000, 744_000],
            href: '/kpi/run-time',
          },
        ],
        health_rollup: {
          on_track: 3,
          at_risk: 1,
          off_track: 1,
          not_applicable: 0,
          period_label: 'November health',
          summary_text: 'All five KPIs improved on October. Main pass rate is still below target.',
        },
      },
      error: null,
    },
    weekly_trends: {
      data: {
        overall: [
          makeTrendPoint('2026-11-16', 'Nov 16', 65, 760_000, false),
          makeTrendPoint('2026-11-23', 'Nov 23', 68, 744_000, true),
        ],
        by_repo: [
          {
            repository: 'mattermost/desktop',
            display_name: 'Desktop',
            series: [
              makeTrendPoint('2026-11-16', 'Nov 16', 60, null, false),
              makeTrendPoint('2026-11-23', 'Nov 23', 60, null, true),
            ],
          },
          {
            repository: 'mattermost/mattermost',
            display_name: 'Web & Server',
            series: [
              makeTrendPoint('2026-11-16', 'Nov 16', 100, 760_000, false),
              makeTrendPoint('2026-11-23', 'Nov 23', 100, 744_000, true),
            ],
          },
        ],
      },
      error: null,
    },
    mom_table: {
      data: {
        months: [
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
                sample_size: 20,
                grade: makeGrade('off_track', 54, 95, 'Off track'),
              },
              {
                metric: 'pr_run_time_p50_ms',
                value: 850_000,
                display_value: '14m 10s',
                sample_size: 10,
                grade: makeGrade('on_track', 850_000, 900_000, 'On track', '', 'lte'),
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
                sample_size: 22,
                grade: makeGrade('off_track', 61, 95, 'Off track'),
              },
              {
                metric: 'pr_run_time_p50_ms',
                value: 785_000,
                display_value: '13m 5s',
                sample_size: 12,
                grade: makeGrade('on_track', 785_000, 900_000, 'On track', '', 'lte'),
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
                grade: makeGrade('off_track', 68, 95, 'Off track'),
              },
              {
                metric: 'pr_run_time_p50_ms',
                value: 744_000,
                display_value: '12m 24s',
                sample_size: 15,
                grade: makeGrade('on_track', 744_000, 900_000, 'On track', '', 'lte'),
              },
            ],
          },
        ],
      },
      error: null,
    },
    scorecard: {
      data: {
        repos: [
          {
            repository: 'mattermost/desktop',
            display_name: 'Desktop',
            is_orchestrated: false,
            runs_count: 10,
            main_pass_rate: makeGrade('off_track', 60, 95, 'Off track', '6 of 10 runs'),
            first_try_test_rate: makeGrade('at_risk', 96.6, 99, 'At risk'),
            pr_false_red_rate: makeGrade('on_track', 0, 5, 'On track', '', 'lte'),
            flaky_test_rate: makeGrade('on_track', 1.0, 1.5, 'On track', '', 'lte'),
            pr_run_time_p50_ms: makeGrade(
              'not_applicable',
              null,
              900_000,
              'Not tracked',
              '',
              'lte',
            ),
            href: '/kpi?repo=mattermost%2Fdesktop',
          },
          {
            repository: 'mattermost/mattermost',
            display_name: 'Web & Server',
            is_orchestrated: true,
            runs_count: 11,
            main_pass_rate: makeGrade('on_track', 100, 95, 'On track'),
            first_try_test_rate: makeGrade('on_track', 99.2, 99, 'On track'),
            pr_false_red_rate: makeGrade('on_track', 0, 5, 'On track', '', 'lte'),
            flaky_test_rate: makeGrade('on_track', 0.5, 1.5, 'On track', '', 'lte'),
            pr_run_time_p50_ms: makeGrade('on_track', 744_000, 900_000, 'On track', '', 'lte'),
            href: '/kpi?repo=mattermost%2Fmattermost',
          },
        ],
      },
      error: null,
    },
    top_failures: {
      data: {
        items: [
          {
            signature_id: 'sig-1',
            category: 'UI Timeout',
            category_class: 'timeout',
            short_summary: 'Element .react-select__option not found',
            state: 'Active',
            occurrence_count: 33,
            rate_per_1k: 14.2,
            trend_direction: 'Rising',
            href: '/kpi/failures/sig-1',
          },
        ],
        total_count: 162,
        href: '/kpi/failures',
      },
      error: null,
    },
    top_flaky: {
      data: {
        items: [
          {
            test_id: 'test-1',
            full_title: 'MM-T3205 Remove user from private channel',
            repository: 'mattermost/mattermost-mobile',
            flaky_commit_count: 3,
            total_commit_count: 3,
            total_runs: 3,
            flake_rate: 100,
            impact_score: 90,
            href: '/kpi/tests/test-1',
          },
        ],
        total_count: 17,
        href: '/kpi/flaky',
      },
      error: null,
    },
    triage_summary: {
      data: {
        total_verdicts: 3,
        triaged_prs: 1,
        unblocked_count: 2,
        blocked_count: 1,
        needs_review_count: 0,
        conflict_count: 0,
        reuse_rate: 50,
        unblock_reasons: [{ reason: 'ai', count: 2 }],
        block_reasons: [{ reason: 'R-04', count: 1 }],
        href: '/kpi/triage',
      },
      error: null,
    },
  };
}

function makeRepoDetailMobileFixture(includeTwoPlatforms = true): KpiRepoDetailResponse {
  return {
    computed_at: '2026-12-01T09:42:00Z',
    repository: 'mattermost/mattermost-mobile',
    filters: {
      app: '',
      repo: 'mattermost/mattermost-mobile',
      stage: '',
      lane: '',
      platform: '',
      window: '30d',
      sort: 'lane_asc',
      window_days: 30,
      from: '2026-11-01T00:00:00Z',
      to: '2026-12-01T09:42:00Z',
    },
    sample_size: 34,
    notices: [],
    degraded: false,
    header: {
      data: {
        repository: 'mattermost/mattermost-mobile',
        display_name: 'Mobile',
        tracking_mode: 'upload_only',
        is_orchestrated: false,
        available_platforms: includeTwoPlatforms ? ['Android', 'iOS'] : ['Linux'],
        main_runs_count: 7,
        pr_runs_count: 27,
        total_runs_count: 34,
      },
      error: null,
    },
    tiles: {
      data: [
        {
          metric: 'main_pass_rate',
          slug: 'main-pass',
          title: 'Main pass rate',
          value: 28.6,
          prior_value: null,
          display_value: '28.6%',
          comparison_text: 'No prior period',
          direction_label: 'No prior period',
          target: {
            metric: 'main_pass_rate',
            repository: 'mattermost/mattermost-mobile',
            direction: 'gte',
            threshold: 95,
            unit: 'percent',
            min_sample_size: 10,
            label: 'Proposed target',
            effective_from: '2026-01-01T00:00:00Z',
          },
          target_label: 'Proposed target',
          grade: makeGrade('off_track', 28.6, 95, 'Off track', '2 of 7 runs'),
          sample_size: 7,
          sample_label: '2 of 7 runs',
          sparkline: [28.6],
          href: '/kpi/main-pass',
        },
        {
          metric: 'pr_run_time_p50_ms',
          slug: 'run-time',
          title: 'PR run time',
          value: null,
          prior_value: null,
          display_value: 'N/A',
          comparison_text: '',
          direction_label: '',
          target: {
            metric: 'pr_run_time_p50_ms',
            repository: 'mattermost/mattermost-mobile',
            direction: 'lte',
            threshold: 900_000,
            unit: 'ms',
            min_sample_size: 10,
            label: 'Proposed target',
            effective_from: '2026-01-01T00:00:00Z',
          },
          target_label: 'Proposed target',
          grade: makeGrade(
            'not_applicable',
            null,
            900_000,
            'Not tracked',
            "Mobile isn't orchestrated by TSIO yet, so run time isn't measured",
            'lte',
          ),
          sample_size: 0,
          sample_label: '',
          sparkline: [],
          href: '/kpi/run-time',
        },
      ],
      error: null,
    },
    weekly_trends: { data: null, error: null },
    platform_comparison: {
      data: includeTwoPlatforms
        ? [
            {
              platform: 'iOS',
              runs_count: 5,
              main_pass_rate: makeGrade('off_track', 40, 95, 'Off track', '2 of 5 runs'),
              first_try_test_rate: makeGrade('off_track', 90.9, 99, 'Off track'),
              pr_false_red_rate: makeGrade('on_track', 0, 5, 'On track', '', 'lte'),
              flaky_test_rate: makeGrade('off_track', 4.9, 1.5, 'Off track', '', 'lte'),
            },
            {
              platform: 'Android',
              runs_count: 2,
              main_pass_rate: makeGrade('not_applicable', 0, 95, 'Too few runs', '0 of 2 runs'),
              first_try_test_rate: makeGrade('at_risk', 96.2, 99, 'At risk'),
              pr_false_red_rate: makeGrade('on_track', 0, 5, 'On track', '', 'lte'),
              flaky_test_rate: makeGrade('on_track', 1.0, 1.5, 'On track', '', 'lte'),
            },
          ]
        : [
            {
              platform: 'Linux',
              runs_count: 10,
              main_pass_rate: makeGrade('on_track', 100, 95, 'On track'),
              first_try_test_rate: makeGrade('on_track', 99.5, 99, 'On track'),
              pr_false_red_rate: makeGrade('on_track', 0, 5, 'On track', '', 'lte'),
              flaky_test_rate: makeGrade('on_track', 0.5, 1.5, 'On track', '', 'lte'),
            },
          ],
      error: null,
    },
    lanes: {
      data: {
        items: [
          {
            repository: 'mattermost/mattermost-mobile',
            display_name: 'Mobile',
            lane: 'mobile-main-detox-ios',
            stage: 'main',
            runs_count: 2,
            passed_count: 0,
            failed_count: 2,
            value: 0,
            display_value: '0%',
            grade: makeGrade('not_applicable', 0, 95, 'Too few runs'),
            is_perfect: false,
            is_low_sample: true,
            is_orchestrated: false,
          },
        ],
        perfect_lanes_count: 0,
        total_lanes_count: 1,
      },
      error: null,
    },
    top_failures: {
      data: {
        items: [
          {
            signature_id: 'sig-mob-1',
            category: 'UI Timeout',
            category_class: 'timeout',
            short_summary: 'Timed out waiting for interactive_dialog.screen',
            state: 'Active',
            occurrence_count: 31,
            rate_per_1k: 21,
            trend_direction: 'Steady',
            href: '/kpi/failures/sig-mob-1',
          },
        ],
        total_count: 126,
        href: '/kpi/failures',
      },
      error: null,
    },
    top_flaky: {
      data: {
        items: [
          {
            test_id: 'test-mob-1',
            full_title: 'MM-T3205 Remove user from private channel',
            repository: 'mattermost/mattermost-mobile',
            flaky_commit_count: 3,
            total_commit_count: 3,
            total_runs: 3,
            flake_rate: 100,
            impact_score: 95,
            href: '/kpi/tests/test-mob-1',
          },
        ],
        total_count: 17,
        href: '/kpi/flaky',
      },
      error: null,
    },
  };
}

function makeMetricDetailFixture(
  slug: 'main-pass' | 'first-try' | 'run-time',
): KpiMetricDetailResponse {
  const isRunTime = slug === 'run-time';
  return {
    computed_at: '2026-12-01T09:42:00Z',
    metric:
      slug === 'main-pass'
        ? 'main_pass_rate'
        : slug === 'first-try'
          ? 'first_try_test_rate'
          : 'pr_run_time_p50_ms',
    slug,
    filters: {
      app: '',
      repo: '',
      stage: '',
      lane: '',
      platform: '',
      window: '30d',
      sort: 'lane_asc',
      window_days: 30,
      from: '2026-11-01T00:00:00Z',
      to: '2026-12-01T09:42:00Z',
    },
    sample_size: 28,
    notices: [],
    degraded: false,
    hero: {
      data: {
        metric: slug,
        slug,
        title:
          slug === 'main-pass'
            ? 'Main pass rate'
            : slug === 'first-try'
              ? 'First-try test pass rate'
              : 'PR run time (median)',
        definition: 'Counts are summed across repos before dividing.',
        value: isRunTime ? 744_000 : 68,
        prior_value: isRunTime ? 785_000 : 61,
        display_value: isRunTime ? '12m 24s' : '68%',
        comparison_text: isRunTime ? 'Oct 13m 5s → Nov 12m 24s' : 'Oct 61% → Nov 68%',
        direction_label: isRunTime ? 'Faster' : 'Improving',
        target: {
          metric: slug,
          repository: '*',
          direction: isRunTime ? 'lte' : 'gte',
          threshold: isRunTime ? 900_000 : 95,
          unit: isRunTime ? 'ms' : 'percent',
          min_sample_size: 10,
          label: 'Proposed target',
          effective_from: '2026-01-01T00:00:00Z',
        },
        target_label: 'Proposed target',
        grade: makeGrade(
          isRunTime ? 'on_track' : 'off_track',
          isRunTime ? 744_000 : 68,
          isRunTime ? 900_000 : 95,
          isRunTime ? 'On track' : 'Off track',
          isRunTime ? 'Within target' : '27% below target',
          isRunTime ? 'lte' : 'gte',
        ),
        sample_size: 28,
        sample_label: '19 of 28 main-branch runs green',
      },
      error: null,
    },
    weekly_trend: {
      data: {
        overall: [makeTrendPoint('2026-11-23', 'Nov 23', 68, 744_000, true)],
        by_repo: [
          {
            repository: 'mattermost/desktop',
            display_name: 'Desktop',
            series: [makeTrendPoint('2026-11-23', 'Nov 23', 60, null, true)],
          },
          {
            repository: 'mattermost/mattermost',
            display_name: 'Web & Server',
            series: [makeTrendPoint('2026-11-23', 'Nov 23', 100, 744_000, true)],
          },
        ],
      },
      error: null,
    },
    failure_share_by_repo: {
      data: [
        {
          repository: 'mattermost/mattermost-mobile',
          display_name: 'Mobile',
          count: 5,
          total: 7,
          share_percent: 55.6,
        },
        {
          repository: 'mattermost/desktop',
          display_name: 'Desktop',
          count: 4,
          total: 10,
          share_percent: 44.4,
        },
      ],
      error: null,
    },
    lanes: {
      data: {
        items: [
          {
            repository: 'mattermost/desktop',
            display_name: 'Desktop',
            lane: 'desktop-master',
            stage: 'main',
            runs_count: 10,
            passed_count: 6,
            failed_count: 4,
            value: 60,
            display_value: '60%',
            grade: makeGrade('off_track', 60, 95, 'Off track'),
            is_perfect: false,
            is_low_sample: false,
            is_orchestrated: false,
          },
          {
            repository: 'mattermost/mattermost-mobile',
            display_name: 'Mobile',
            lane: 'mobile-main-detox-ios',
            stage: 'main',
            runs_count: 2,
            passed_count: 0,
            failed_count: 2,
            value: 0,
            display_value: '0%',
            grade: makeGrade('not_applicable', 0, 95, 'Too few runs'),
            is_perfect: false,
            is_low_sample: true,
            is_orchestrated: false,
          },
          {
            repository: 'mattermost/mattermost',
            display_name: 'Web & Server',
            lane: 'playwright-e2e',
            stage: 'main',
            runs_count: 11,
            passed_count: 11,
            failed_count: 0,
            value: 100,
            display_value: '100%',
            grade: makeGrade('on_track', 100, 95, 'On track'),
            is_perfect: true,
            is_low_sample: false,
            is_orchestrated: true,
          },
          {
            repository: 'mattermost/mattermost',
            display_name: 'Web & Server',
            lane: 'cypress-smoke',
            stage: 'main',
            runs_count: 5,
            passed_count: 5,
            failed_count: 0,
            value: 100,
            display_value: '100%',
            grade: makeGrade('on_track', 100, 95, 'On track'),
            is_perfect: true,
            is_low_sample: false,
            is_orchestrated: true,
          },
        ],
        perfect_lanes_count: 2,
        total_lanes_count: 4,
      },
      error: null,
    },
    top_reasons: {
      data: [
        {
          signature_id: 'sig-1',
          category: 'Failure',
          category_class: 'failure',
          short_summary: 'Untrusted markdown link must render as a clickable anchor',
          occurrence_count: 7,
          group_count: 3,
          href: '/kpi/failures/sig-1',
        },
      ],
      error: null,
    },
    failed_runs: {
      data: [
        {
          report_group_id: 'rg-1',
          repository: 'mattermost/desktop',
          display_name: 'Desktop',
          lane: 'desktop-master',
          stage: 'main',
          branch: 'master',
          commit_sha: '55f90bf123456',
          short_sha: '55f90bf',
          gh_pr_number: isRunTime ? 412 : null,
          created_at: '2026-11-28T10:00:00Z',
          run_url: '/reports/desktop/master/55f90bf/desktop-master?gh_run_id=88&gh_run_attempt=1',
          tests_failed: 4,
          tests_total: 40,
          duration_ms: 744_000,
        },
      ],
      error: null,
    },
  };
}

describe('M3b KPI pages (Overview, Repo Drill-Down, Metric Detail)', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    useKpiOverviewMock.mockReturnValue({
      data: makeFullOverviewFixture(),
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });
    useKpiRepoDetailMock.mockReturnValue({
      data: makeRepoDetailMobileFixture(true),
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });
    useKpiMetricDetailMock.mockReturnValue({
      data: makeMetricDetailFixture('main-pass'),
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });
  });

  it('renders full Overview with rollup, target thresholds, 5-tab chart, MoM, Scorecard, and 3 action cards', async () => {
    const { router, unmount } = await renderFullAppAt('/kpi');

    expect(await screen.findByRole('heading', { name: 'Test Health KPIs' })).toBeInTheDocument();
    expect(screen.getByText('November health')).toBeInTheDocument();
    expect(screen.getByText('3 on track')).toBeInTheDocument();
    expect(screen.getByText('1 at risk')).toBeInTheDocument();
    expect(screen.getByText('1 off track')).toBeInTheDocument();

    // Target threshold uses formatTargetThresholdText, never "Target Proposed target"
    expect(screen.queryByText(/Target Proposed target/)).toBeNull();
    expect(screen.getAllByText('Target 95% or more').length).toBeGreaterThanOrEqual(1);
    expect(screen.getAllByText('6 of 10 runs').length).toBeGreaterThanOrEqual(1);
    expect(screen.getByText('Oct 61% → Nov 68%')).toBeInTheDocument();

    // Grade legend strip
    expect(screen.getByText('Meets its target')).toBeInTheDocument();

    // Switch metric tab to Run time -> updates ?metric=pr_run_time_p50_ms and target line
    const runTimeTab = screen.getByRole('tab', { name: 'Run time' });
    fireEvent.click(runTimeTab);
    await waitFor(() => {
      expect(router.state.location.search).toMatchObject({ metric: 'pr_run_time_p50_ms' });
    });
    expect(screen.getAllByText('Target 15 min or less').length).toBeGreaterThanOrEqual(1);
    expect(screen.getByText('View as table')).toBeInTheDocument();

    // MoM table + Scorecard + Bottom 3 action cards
    expect(screen.getByText('Month over month · all repos')).toBeInTheDocument();
    expect(screen.getByText('Nov (partial)')).toBeInTheDocument();
    expect(screen.getByText('Sep → Oct')).toBeInTheDocument();
    expect(screen.getByText('Repository scorecard · last 30 days')).toBeInTheDocument();
    expect(screen.getByText('Not orchestrated yet')).toBeInTheDocument();

    expect(screen.getByText('Where to act: failure patterns')).toBeInTheDocument();
    expect(screen.getByText('Element .react-select__option not found')).toBeInTheDocument();
    expect(screen.getByText('Where to act: flaky tests')).toBeInTheDocument();
    expect(screen.getByText('AI triage verdicts')).toBeInTheDocument();
    expect(screen.getByText('1 PR triaged · 3 verdicts')).toBeInTheDocument();
    expect(screen.getByText('2 runs')).toBeInTheDocument();

    unmount();
  });

  it('degrades only the failing PanelBoundary while keeping sibling panels interactive', async () => {
    const partial = makeFullOverviewFixture();
    partial.degraded = true;
    partial.mom_table = {
      data: null,
      error: { code: 'TIMEOUT', message: 'Section query exceeded 3s', timed_out: true },
    };
    const refetchMock = vi.fn();
    useKpiOverviewMock.mockReturnValue({
      data: partial,
      isLoading: false,
      error: null,
      refetch: refetchMock,
    });

    const { unmount } = await renderFullAppAt('/kpi');
    expect(
      await screen.findByText(/Month over month: Section query timed out/),
    ).toBeInTheDocument();
    expect(screen.getByText('Repository scorecard · last 30 days')).toBeInTheDocument();
    expect(screen.getByText('AI triage verdicts')).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: /Retry/i }));
    expect(refetchMock).toHaveBeenCalledTimes(1);
    unmount();
  });

  it('handles empty-DB overview cleanly without crashes', async () => {
    const empty = makeFullOverviewFixture();
    empty.sample_size = 0;
    empty.cards = {
      data: {
        cards: [],
        health_rollup: {
          on_track: 0,
          at_risk: 0,
          off_track: 0,
          not_applicable: 0,
          period_label: 'Last 30 days',
          summary_text: '',
        },
      },
      error: null,
    };
    empty.weekly_trends = { data: { overall: [], by_repo: [] }, error: null };
    empty.mom_table = { data: { months: [] }, error: null };
    empty.scorecard = { data: { repos: [] }, error: null };
    empty.top_failures = {
      data: { items: [], total_count: 0, href: '/kpi/failures' },
      error: null,
    };
    empty.top_flaky = { data: { items: [], total_count: 0, href: '/kpi/flaky' }, error: null };
    empty.triage_summary = {
      data: {
        total_verdicts: 0,
        triaged_prs: 0,
        unblocked_count: 0,
        blocked_count: 0,
        needs_review_count: 0,
        conflict_count: 0,
        reuse_rate: null,
        unblock_reasons: [],
        block_reasons: [],
        href: '/kpi/triage',
      },
      error: null,
    };
    useKpiOverviewMock.mockReturnValue({
      data: empty,
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });

    const { unmount } = await renderFullAppAt('/kpi');
    expect((await screen.findAllByText(/No data yet/)).length).toBeGreaterThanOrEqual(1);
    expect(
      screen.getByText('No KPI summary data recorded in this window yet.'),
    ).toBeInTheDocument();
    expect(screen.getByText('No weekly trend data in this window.')).toBeInTheDocument();
    expect(screen.getByText('No monthly history recorded yet.')).toBeInTheDocument();
    expect(screen.getByText('No repository runs recorded in this window.')).toBeInTheDocument();
    unmount();
  });

  it('renders Repo Drill-Down with dashed Not tracked tile, Platform comparison when >= 2 platforms, and hides when < 2', async () => {
    const first = await renderFullAppAt('/kpi?repo=mattermost/mattermost-mobile');
    expect(await screen.findByRole('heading', { name: 'Mobile' })).toBeInTheDocument();
    expect(screen.getByText(/Results upload \(not orchestrated yet\)/)).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'iOS vs Android' })).toBeInTheDocument();

    // Dashed non-clickable Not tracked tile omits View details link
    const notTrackedHeading = screen.getByRole('heading', { name: 'PR run time' });
    const notTrackedArticle = notTrackedHeading.closest('article');
    expect(notTrackedArticle?.className).toContain('border-dashed');
    if (notTrackedArticle) {
      expect(within(notTrackedArticle).getByText('Not tracked')).toBeInTheDocument();
      expect(within(notTrackedArticle).queryByRole('link', { name: /View details/i })).toBeNull();
    }

    // Lane with < 5 runs shows Too few runs and links to /reports with ?lane=
    expect(screen.getAllByText('Too few runs').length).toBeGreaterThanOrEqual(1);
    const laneLink = screen.getByRole('link', { name: 'mobile-main-detox-ios' });
    const laneHref = laneLink.getAttribute('href') ?? '';
    expect(laneHref).toContain('/reports');
    expect(laneHref).toContain('event=main');
    expect(laneHref).toContain('lane=mobile-main-detox-ios');
    first.unmount();

    // Single platform hides platform comparison table
    const singlePlatformRepo = makeRepoDetailMobileFixture(false);
    if (singlePlatformRepo.header.data) {
      singlePlatformRepo.header.data.repository = 'mattermost/desktop';
      singlePlatformRepo.header.data.display_name = 'Desktop';
    }
    useKpiRepoDetailMock.mockReturnValue({
      data: singlePlatformRepo,
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });
    const second = await renderFullAppAt('/kpi?repo=mattermost/desktop');
    expect(await screen.findByRole('heading', { name: 'Desktop' })).toBeInTheDocument();
    expect(screen.queryByText(/vs/)).toBeNull();
    expect(screen.queryByText('Platform comparison')).toBeNull();
    second.unmount();
  });

  it('renders Metric Detail with How this is measured, D6 hidden filter bar, share bars, lane expand toggle, and failed run links', async () => {
    const mainPass = await renderFullAppAt('/kpi/main-pass');
    expect(await screen.findByRole('heading', { name: 'Main pass rate' })).toBeInTheDocument();
    expect(screen.getByText('How this is measured')).toBeInTheDocument();
    expect(screen.getByText('Where the 9 failed runs come from')).toBeInTheDocument();

    // R1 & D6: no "KPIs" breadcrumb and no repo/platform/lane filter controls on metric detail
    expect(screen.queryByRole('navigation', { name: 'Breadcrumb' })).toBeNull();
    expect(screen.queryByRole('group', { name: 'Repository filter' })).toBeNull();
    expect(screen.queryByLabelText('Filter by platform')).toBeNull();
    expect(screen.queryByLabelText('Filter by lane')).toBeNull();

    // Collapsible perfect lanes toggle
    expect(screen.queryByRole('link', { name: 'playwright-e2e' })).toBeNull();
    const expandBtn = screen.getByRole('button', { name: /\+ 2 more lanes · Show all 4 lanes/i });
    fireEvent.click(expandBtn);
    expect(screen.getByRole('link', { name: 'playwright-e2e' })).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: /Show fewer lanes/i }));
    expect(screen.queryByRole('link', { name: 'playwright-e2e' })).toBeNull();

    // Failed run report link & footer reports link
    const openReportLink = screen.getByRole('link', { name: /Open report/i });
    expect(openReportLink.getAttribute('href')).toContain(
      '/reports/desktop/master/55f90bf/desktop-master',
    );
    expect(openReportLink.getAttribute('href')).toContain('gh_run_id=88');
    mainPass.unmount();

    // Adapted copy for first-try (E8: test results, R1: no KPIs breadcrumb)
    useKpiMetricDetailMock.mockReturnValue({
      data: makeMetricDetailFixture('first-try'),
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });
    const firstTry = await renderFullAppAt('/kpi/first-try');
    expect(
      await screen.findByRole('heading', { name: 'First-try test pass rate' }),
    ).toBeInTheDocument();
    expect(screen.queryByRole('navigation', { name: 'Breadcrumb' })).toBeNull();
    expect(screen.getByTestId('data-freshness')).toHaveTextContent(/test results/i);
    expect(screen.getByText('Where the 9 retried or failed tests come from')).toBeInTheDocument();
    expect(
      screen.getByRole('heading', { name: 'Main lanes by first-try rate, worst first' }),
    ).toBeInTheDocument();
    firstTry.unmount();

    // Adapted copy for run-time
    useKpiMetricDetailMock.mockReturnValue({
      data: makeMetricDetailFixture('run-time'),
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });
    const runTime = await renderFullAppAt('/kpi/run-time');
    expect(
      await screen.findByRole('heading', { name: 'PR run time (median)' }),
    ).toBeInTheDocument();
    expect(screen.queryByText('Orchestrated PR run share by repo')).toBeNull();
    expect(screen.getByRole('heading', { name: 'PR lanes, slowest first' })).toBeInTheDocument();
    expect(screen.getByText('Slowest orchestrated PR runs')).toBeInTheDocument();
    runTime.unmount();
  });

  it('renders single-run-DB state cleanly with Too few runs and No prior period', async () => {
    const singleRun = makeFullOverviewFixture();
    singleRun.sample_size = 1;
    singleRun.cards = {
      data: {
        cards: [
          {
            metric: 'main_pass_rate',
            slug: 'main-pass',
            title: 'Main pass rate',
            value: 0,
            prior_value: null,
            display_value: '0%',
            comparison_text: '0% (no prior period)',
            direction_label: 'No prior period',
            target: {
              metric: 'main_pass_rate',
              repository: '*',
              direction: 'gte',
              threshold: 95,
              unit: 'percent',
              min_sample_size: 5,
              label: 'Proposed target',
              effective_from: '2026-01-01T00:00:00Z',
            },
            target_label: 'Proposed target',
            grade: makeGrade('not_applicable', 0, 95, 'Too few runs', '0 of 1 runs'),
            sample_size: 1,
            sample_label: '0% (0 of 1 runs)',
            sparkline: [0],
            href: '/kpi/main-pass',
          },
        ],
        health_rollup: {
          on_track: 0,
          at_risk: 0,
          off_track: 0,
          not_applicable: 1,
          period_label: 'Last 30 days',
          summary_text: '1 metric has too few runs to grade.',
        },
      },
      error: null,
    };
    useKpiOverviewMock.mockReturnValue({
      data: singleRun,
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });

    const { unmount } = await renderFullAppAt('/kpi');
    expect((await screen.findAllByText('0 of 1 runs')).length).toBeGreaterThanOrEqual(1);
    expect(screen.getByText('Too few runs')).toBeInTheDocument();
    expect(screen.getAllByText('No prior period').length).toBeGreaterThanOrEqual(1);
    unmount();
  });

  it('sanitizes invalid URL parameters on filter navigation (M3a Note 1)', async () => {
    const { router, unmount } = await renderFullAppAt('/kpi?window=99d&state=bogus');
    expect(await screen.findByText(/Invalid URL parameter "window=99d"/)).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: '90d' }));
    await waitFor(() => {
      expect(router.state.location.searchStr).toBe('?window=90d');
    });
    expect(router.state.location.searchStr).not.toContain('state=bogus');
    unmount();
  });

  it('renders capitalized Desktop pill on Overview (minimal controls) and honors URL platform/lane on Metric Detail via inline scope', async () => {
    const overview = await renderFullAppAt('/kpi?platform=arm64&lane=custom-lane');

    const repoGroup = await screen.findByRole('group', { name: 'Repository filter' });
    expect(within(repoGroup).getByRole('button', { name: 'Desktop' })).toBeInTheDocument();
    expect(within(repoGroup).queryByRole('button', { name: 'desktop' })).toBeNull();
    expect(screen.queryByLabelText('Filter by platform')).toBeNull();
    expect(screen.queryByLabelText('Filter by lane')).toBeNull();
    overview.unmount();

    const metric = await renderFullAppAt('/kpi/main-pass?platform=arm64&lane=custom-lane');
    expect(await screen.findByText(/Scoped to Arm64 · custom-lane/)).toBeInTheDocument();
    expect(screen.queryByLabelText('Filter by platform')).toBeNull();
    expect(screen.queryByLabelText('Filter by lane')).toBeNull();
    expect(screen.getByRole('button', { name: 'Clear scope' })).toBeInTheDocument();
    metric.unmount();
  });

  it('keeps sibling default repo pills on Repo Drill-Down when overviewData is unavailable', async () => {
    useKpiOverviewMock.mockReturnValue({
      data: undefined,
      isLoading: false,
      error: new Error('Overview temporarily unavailable'),
      refetch: vi.fn(),
    });

    const { unmount } = await renderFullAppAt('/kpi?repo=mattermost/mattermost-mobile');
    expect(await screen.findByRole('heading', { name: 'Mobile' })).toBeInTheDocument();

    const repoGroup = screen.getByRole('group', { name: 'Repository filter' });
    expect(within(repoGroup).getByRole('button', { name: 'All Repos' })).toBeInTheDocument();
    expect(within(repoGroup).getByRole('button', { name: 'Desktop' })).toBeInTheDocument();
    expect(within(repoGroup).getByRole('button', { name: 'Web & Server' })).toBeInTheDocument();
    expect(within(repoGroup).getByRole('button', { name: 'Mobile' })).toHaveAttribute(
      'aria-pressed',
      'true',
    );
    unmount();
  });

  it('shows empty trend state on /kpi/run-time?repo=mattermost/desktop and preserves target on hero degradation', async () => {
    const runTimeFixture = makeMetricDetailFixture('run-time');
    useKpiMetricDetailMock.mockReturnValue({
      data: runTimeFixture,
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });

    const desktopRunTime = await renderFullAppAt('/kpi/run-time?repo=mattermost/desktop');
    expect(await screen.findByText('No weekly trend data in this window.')).toBeInTheDocument();
    expect(screen.getByText(/Scoped to Desktop/)).toBeInTheDocument();
    expect(screen.queryByRole('group', { name: 'Repository filter' })).toBeNull();
    desktopRunTime.unmount();

    const degradedHero = makeMetricDetailFixture('main-pass');
    degradedHero.degraded = true;
    degradedHero.hero = {
      data: null,
      error: { code: 'TIMEOUT', message: 'Hero query timed out', timed_out: true },
    };
    useKpiMetricDetailMock.mockReturnValue({
      data: degradedHero,
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });

    const metricFallback = await renderFullAppAt('/kpi/main-pass');
    expect(await screen.findByText(/Main pass rate: Section query timed out/)).toBeInTheDocument();
    expect(screen.getByText('Target 95% or more')).toBeInTheDocument();
    metricFallback.unmount();
  });

  it('sanitizes invalid ?window=999d to last 30 days in DataFreshness and query params', async () => {
    const { unmount } = await renderFullAppAt('/kpi?window=999d');
    expect(await screen.findByRole('heading', { name: 'Test Health KPIs' })).toBeInTheDocument();
    expect(screen.getByText(/28 runs · last 30 days/i)).toBeInTheDocument();
    expect(screen.queryByText(/last 999d/i)).toBeNull();
    expect(useKpiOverviewMock).toHaveBeenCalledWith(expect.objectContaining({ window: '30d' }));
    unmount();
  });

  it('resets unknown ?repo=unknown/org back to Overview with fallback notice and without injecting org', async () => {
    const unknownRepoResp = makeRepoDetailMobileFixture(false);
    unknownRepoResp.repository = '';
    unknownRepoResp.filters.repo = '';
    unknownRepoResp.notices = ['unknown repo "unknown/org"; showing fallback summary'];
    if (unknownRepoResp.header.data) {
      unknownRepoResp.header.data.repository = '';
      unknownRepoResp.header.data.display_name = 'All repositories';
    }
    useKpiRepoDetailMock.mockReturnValue({
      data: unknownRepoResp,
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });

    const { router, unmount } = await renderFullAppAt('/kpi?repo=unknown%2Forg');
    expect(await screen.findByRole('heading', { name: 'Test Health KPIs' })).toBeInTheDocument();
    expect(screen.queryByRole('heading', { name: 'org' })).toBeNull();
    expect(
      screen.getByText('unknown repo "unknown/org"; showing fallback summary'),
    ).toBeInTheDocument();
    const repoGroup = screen.getByRole('group', { name: 'Repository filter' });
    expect(within(repoGroup).queryByRole('button', { name: 'org' })).toBeNull();
    await waitFor(() => {
      expect(router.state.location.search).not.toHaveProperty('repo');
    });

    // Changing window on Overview clears the stale fallback notice, and revisiting the
    // same invalid repo re-runs validation and strips ?repo again.
    fireEvent.click(screen.getByRole('button', { name: '7d' }));
    await waitFor(() => {
      expect(screen.queryByText('unknown repo "unknown/org"; showing fallback summary')).toBeNull();
    });

    await router.navigate({
      to: '/kpi',
      search: { repo: 'unknown/org', window: '30d' } as never,
    });
    expect(
      await screen.findByText('unknown repo "unknown/org"; showing fallback summary'),
    ).toBeInTheDocument();
    await waitFor(() => {
      expect(router.state.location.search).not.toHaveProperty('repo');
    });
    unmount();
  });

  it('suppresses stray unknown direction, replaces attempt-1 jargon, and shows Not tracked for un-orchestrated run-time (D7/E8/F1/F2)', async () => {
    const firstTryFixture = makeMetricDetailFixture('first-try');
    if (firstTryFixture.hero.data) {
      firstTryFixture.hero.data.direction_label = 'unknown';
      firstTryFixture.hero.data.comparison_text = 'No prior period data';
      firstTryFixture.hero.data.definition =
        'Share of main-branch test executions that passed on attempt-1 without retry.';
      firstTryFixture.hero.data.sample_label = '97% (2242 of 2311 tests)';
    }
    firstTryFixture.sample_size = 2311;
    useKpiMetricDetailMock.mockReturnValue({
      data: firstTryFixture,
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });

    const firstTry = await renderFullAppAt('/kpi/first-try');
    expect(await screen.findByText('No prior period data')).toBeInTheDocument();
    expect(screen.queryByText(/unknown/i)).toBeNull();
    expect(screen.getByText(/passed on first attempt without retry/i)).toBeInTheDocument();
    expect(screen.queryByText(/attempt[- ]1/i)).toBeNull();
    expect(screen.getByText('2,242 of 2,311 test results')).toBeInTheDocument();
    expect(screen.getByTestId('data-freshness')).toHaveTextContent('2,311 test results');
    firstTry.unmount();

    const desktopRunTime = makeMetricDetailFixture('run-time');
    desktopRunTime.sample_size = 0;
    if (desktopRunTime.hero.data) {
      desktopRunTime.hero.data.grade.status = 'not_applicable';
      desktopRunTime.hero.data.direction_label = 'unknown';
    }
    useKpiMetricDetailMock.mockReturnValue({
      data: desktopRunTime,
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });

    const runTime = await renderFullAppAt('/kpi/run-time?repo=mattermost/desktop');
    expect(await screen.findByTestId('data-freshness')).toHaveTextContent(
      /Not tracked for this repo/i,
    );
    expect(screen.queryByText(/No data yet/i)).toBeNull();
    expect(screen.queryByText(/unknown/i)).toBeNull();
    runTime.unmount();
  });
});
