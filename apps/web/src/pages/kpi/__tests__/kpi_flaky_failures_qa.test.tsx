import { screen } from '@testing-library/react';
import type * as React from 'react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type {
  KpiFailureDetailResponse,
  KpiFailuresIndexResponse,
  KpiFlakyIndexResponse,
  KpiOverviewResponse,
  KpiTestDetailResponse,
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
const useKpiFlakyMock = vi.fn();
const useKpiTestDetailMock = vi.fn();
const useKpiFailuresMock = vi.fn();
const useKpiFailureDetailMock = vi.fn();

vi.mock('@/services/kpi', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/services/kpi')>();
  return {
    ...actual,
    useKpiOverview: (...args: unknown[]) => useKpiOverviewMock(...args),
    useKpiRepoDetail: () => ({ data: undefined, isLoading: false, error: null, refetch: vi.fn() }),
    useKpiMetricDetail: () => ({
      data: undefined,
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    }),
    useKpiFalseRed: () => ({ data: undefined, isLoading: false, error: null, refetch: vi.fn() }),
    useKpiFlaky: (...args: unknown[]) => useKpiFlakyMock(...args),
    useKpiTestDetail: (...args: unknown[]) => useKpiTestDetailMock(...args),
    useKpiTriage: () => ({ data: undefined, isLoading: false, error: null, refetch: vi.fn() }),
    useKpiTriageDetail: () => ({
      data: undefined,
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    }),
    useKpiFailures: (...args: unknown[]) => useKpiFailuresMock(...args),
    useKpiFailureDetail: (...args: unknown[]) => useKpiFailureDetailMock(...args),
    useKpiSearch: () => ({ data: undefined, isFetching: false, isError: false }),
  };
});

const BASE_FILTERS = {
  app: '',
  repo: '',
  stage: '',
  lane: '',
  platform: '',
  window: '30d',
  sort: '',
  window_days: 30,
  from: '2026-11-02T00:00:00Z',
  to: '2026-12-02T00:00:00Z',
};

function makeOverviewFixture(): Pick<
  KpiOverviewResponse,
  'computed_at' | 'sample_size' | 'filters' | 'filter_options' | 'notices'
> {
  return {
    computed_at: '2026-12-02T05:00:00Z',
    sample_size: 100,
    filters: BASE_FILTERS,
    filter_options: {
      repos: ['mattermost/desktop', 'mattermost/mattermost-mobile'],
      platforms: ['android', 'ios'],
      lanes: ['alpha-lane', 'beta-lane'],
      apps: [],
      stages: [],
    },
    notices: [],
  };
}

function makeFlakyFixture(overrides: Partial<KpiFlakyIndexResponse> = {}) {
  return {
    computed_at: '2026-12-02T05:00:00Z',
    sample_size: 1243,
    window_days: 7,
    state_filter: 'all',
    search_query: '',
    filters: { ...BASE_FILTERS, window: '7d', window_days: 7 },
    notices: [],
    summary: {
      flaky_rate: {
        status: 'off_track',
        label: 'Off track',
        gap_text: '1.0pp over target',
        value: 2.5,
        target: 1.5,
        direction: 'lte',
      },
      prior_flaky_rate: 2.1,
      target_label: 'Proposed target',
      flaky_count: 31,
      total_tested: 1243,
      new_count: 4,
      fixed_count: 2,
      ongoing_count: 27,
      all_count: 33,
      comparison_text: '2.1% -> 2.5%',
      direction_label: 'Worsening',
    },
    weekly_series: [],
    by_app: [{ app: 'mattermost/desktop', count: 1200, prior_count: 1100, delta: 100 }],
    page: {
      items: [
        {
          test_id: '22222222-2222-4222-8222-222222222222',
          test_key: 'channels::remove-user',
          full_title: 'MM-T3205 Remove user from private channel',
          file: 'e2e/channels.spec.ts',
          repository: 'mattermost/desktop',
          app: 'desktop',
          project: null,
          framework: 'playwright',
          platform: '',
          zephyr_key: 'MM-T3205',
          lanes: ['desktop-pr'],
          flake_rate: 25,
          flaky_commit_count: 1,
          total_commit_count: 4,
          total_runs: 12,
          impact_score: 1250,
          last_flaky_at: '2026-12-01T12:00:00Z',
          last_commit_sha: 'abcdef123456',
          last_run_url: '/reports/desktop/main/1/desktop-pr',
          state: 'ongoing',
        },
      ],
      next_cursor: 'stale-cursor',
      prev_cursor: null,
      has_next: true,
      total_count: 1,
    },
    ...overrides,
  };
}

function makeTestDetailFixture(
  overrides: Partial<KpiTestDetailResponse> = {},
): KpiTestDetailResponse {
  return {
    computed_at: '2026-12-02T05:00:00Z',
    sample_size: 1,
    filters: BASE_FILTERS,
    notices: [],
    test_id: '22222222-2222-4222-8222-222222222222',
    test_key: 'channels::remove-user',
    first_seen_at: '2026-11-26T12:00:00Z',
    last_seen_at: '2026-12-01T12:00:00Z',
    full_title: 'MM-T3205 Remove user from private channel',
    file: 'e2e/channels.spec.ts',
    repository: 'mattermost/desktop',
    framework: 'playwright',
    app: 'desktop',
    zephyr_key: 'MM-T3205',
    state: 'ongoing',
    is_flaky: true,
    latest_verdict_label: null,
    github_file_url: 'https://github.com/mattermost/desktop/blob/main/e2e/channels.spec.ts',
    summary: {
      flake_rate: 25,
      flaky_commits: 1,
      total_commits: 1,
      runs_affected: 1,
      total_runs: 1,
      pass_count: 0,
      first_flaky_at: '2026-11-26T12:00:00Z',
      last_flaky_at: '2026-12-01T12:00:00Z',
      flaky_count: 1,
      fail_count: 0,
    },
    run_history: [
      {
        report_group_id: 'rg-1',
        stage: 'pr',
        commit_sha: 'abcdef123456',
        signature_ids: [],
        created_at: '2026-12-01T12:00:00Z',
        lane: 'desktop-pr',
        platform: '',
        branch: 'main',
        short_sha: 'abcdef1',
        gh_pr_number: null,
        github_pr_url: '',
        outcome: 'flaky',
        attempts_summary: 'failed_then_passed',
        report_url: '/reports/desktop/main/1/desktop-pr',
      },
    ],
    how_it_fails: [],
    where_it_flakes: [],
    recent_runs: [],
    ...overrides,
  };
}

function makeFailuresFixture(overrides: Partial<KpiFailuresIndexResponse> = {}) {
  return {
    computed_at: '2026-12-02T05:00:00Z',
    window: '30d',
    sample_size: 1,
    filters: BASE_FILTERS,
    notices: [],
    summary: {
      active_count: 1,
      resurfaced_count: 0,
      quiet_count: 0,
      not_enough_runs_count: 0,
      dormant_count: 0,
      new_count: 1,
      rising_count: 1,
      total_signatures: 1,
      total_occurrences: 1200,
      triaged_count: 0,
      history_too_short: false,
    },
    shared_root_causes: [],
    error_type_chips: [{ category: 'UI Timeout', category_class: 'timeout', count: 1 }],
    page: {
      items: [
        {
          signature_id: 'sig-1',
          fingerprint: 'fp-1',
          algo_version: 1,
          merged_signature_ids: ['sig-1'],
          raw_attempt_count: 1200,
          occurrences_7d: 1,
          prior_occurrences_14d: 0,
          affected_runs_7d: 1,
          first_seen_at: '2026-11-30T12:00:00Z',
          apps: ['webapp'],
          lanes: ['playwright-pr'],
          pr_numbers: [],
          short_summary: 'Timeout waiting for dialog',
          normalized_message: 'Timeout waiting for dialog',
          category: 'UI Timeout',
          error_class: 'TimeoutError',
          top_frame: 'dialog.spec.ts:12',
          repositories: ['mattermost/mattermost'],
          state: 'Active',
          quiet_days: null,
          occurrence_count: 1200,
          occurrences_14d: 1,
          affected_run_pct: 4.5,
          rate_per_1k: 45,
          affected_test_count: 1,
          group_count: 1,
          trend_14d: [0, 1],
          trend_direction: 'new',
          latest_verdict_label: null,
          last_seen_at: '2026-12-01T12:00:00Z',
        },
      ],
      next_cursor: 'stale-cursor',
      prev_cursor: null,
      has_next: true,
      total_count: 1,
    },
    ...overrides,
  };
}

function makeFailureDetailFixture(overrides: Partial<KpiFailureDetailResponse> = {}) {
  return {
    computed_at: '2026-12-02T05:00:00Z',
    filters: BASE_FILTERS,
    notices: [],
    signature_id: 'sig-1',
    short_summary: 'Timeout waiting for dialog',
    normalized_message: 'Timeout waiting for dialog',
    sample_message: 'Error: Timeout waiting for dialog',
    category: 'UI Timeout',
    error_class: 'TimeoutError',
    top_frame: 'dialog.spec.ts:12',
    state: 'Active',
    quiet_days: null,
    occurrence_count: 1,
    occurrences_7d: 1,
    group_count: 1,
    group_count_7d: 1,
    affected_runs_7d: 1,
    affected_test_count: 1,
    affected_tests_truncated: false,
    affected_tests_limit: 100,
    affected_run_pct: 2.5,
    rate_per_1k: 25,
    last_seen_at: '2026-12-01T12:00:00Z',
    latest_run_url: '/reports/desktop/main/1/desktop-pr',
    merged_signature_ids: ['sig-1'],
    pr_numbers: [],
    first_seen: {
      first_seen_at: '2026-11-30T12:00:00Z',
      report_group_id: 'rg-1',
      repository: 'mattermost/desktop',
      lane: 'desktop-pr',
      branch: 'main',
      commit_sha: 'abcdef123456',
      gh_pr_number: null,
      run_url: '/reports/desktop/main/1/desktop-pr',
    },
    latest_verdict: null,
    daily_series: [],
    affected_tests: [],
    affected_repos: [
      {
        repository: 'mattermost/desktop',
        app: 'desktop',
        lanes: ['desktop-pr'],
        occurrence_count: 1,
        group_count: 1,
        affected_runs: 1,
        affected_run_pct: 2.5,
        rate_per_1k: 25,
      },
    ],
    ...overrides,
  };
}

describe('KPI Flaky & Failures QA fixes', () => {
  beforeEach(() => {
    useKpiOverviewMock.mockReturnValue({
      data: makeOverviewFixture(),
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });
    useKpiFlakyMock.mockReturnValue({
      data: makeFlakyFixture(),
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });
    useKpiTestDetailMock.mockReturnValue({
      data: makeTestDetailFixture(),
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });
    useKpiFailuresMock.mockReturnValue({
      data: makeFailuresFixture(),
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });
    useKpiFailureDetailMock.mockReturnValue({
      data: makeFailureDetailFixture(),
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });
  });

  it('fixes R1, E5 (7d window), E8 (distinct tests), C5 (disabled Next on last page), D8 (aria-label), E12 on /kpi/flaky', async () => {
    const { unmount } = await renderFullAppAt('/kpi/flaky?window=7d');

    expect(await screen.findByRole('heading', { name: 'Flaky tests' })).toBeInTheDocument();
    // R1: No KPIs breadcrumb
    expect(screen.queryByRole('navigation', { name: 'Breadcrumb' })).not.toBeInTheDocument();
    // E5: 7d window uses 7-day state windows (no 14-day contradiction)
    expect(screen.getByText('First flaky in the last 7 days')).toBeInTheDocument();
    expect(screen.getByText('No flaky result in 7 days, 5+ runs since')).toBeInTheDocument();
    expect(screen.getByText(/State counts use 7-day windows\./)).toBeInTheDocument();
    expect(screen.queryByText(/14 days|14-day/)).not.toBeInTheDocument();
    // E8: distinct tests unit
    expect(screen.getByText(/31 of 1,243 distinct tests/)).toBeInTheDocument();
    // E12: comma formatting
    expect(screen.getByText('1,250')).toBeInTheDocument();
    // D2: platform dropdown hidden on All repos
    expect(screen.queryByLabelText('Filter by platform')).not.toBeInTheDocument();
    // D8: Sort select has accessible label
    expect(screen.getByRole('combobox', { name: 'Sort' })).toHaveAttribute('aria-label', 'Sort');
    // C5: Previous & Next disabled on 1-of-1 page
    expect(screen.getByRole('button', { name: 'Previous page' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Next page' })).toBeDisabled();

    unmount();
  });

  it('fixes R1, F4 (deduped repo/app), F5 (no repeated Flaky tests breadcrumb), E13 on /kpi/tests/$id', async () => {
    const { unmount } = await renderFullAppAt('/kpi/tests/22222222-2222-4222-8222-222222222222');

    expect(
      await screen.findByRole('heading', { name: 'MM-T3205 Remove user from private channel' }),
    ).toBeInTheDocument();
    // R1 & F5: no Breadcrumb repeating "KPIs" or "Flaky tests"
    expect(screen.queryByRole('navigation', { name: 'Breadcrumb' })).not.toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Back to flaky tests' })).toHaveAttribute(
      'href',
      '/kpi/flaky',
    );
    // F4: Desktop · playwright (not Desktop · playwright · desktop)
    expect(screen.getByText('Desktop · playwright')).toBeInTheDocument();
    expect(screen.queryByText(/Desktop · playwright · desktop/i)).not.toBeInTheDocument();
    // E13: singular grammar
    expect(screen.getByText('1 of 1 commit flaky')).toBeInTheDocument();
    expect(screen.getByText(/1 total run ·/)).toBeInTheDocument();
    expect(screen.getByText('Run history · 1 run in window')).toBeInTheDocument();

    unmount();
  });

  it('fixes R1, E1 (hides empty root causes), E10 (% of runs sort), C5, D8, E13 on /kpi/failures', async () => {
    const { unmount } = await renderFullAppAt('/kpi/failures');

    expect(await screen.findByRole('heading', { name: 'Failure patterns' })).toBeInTheDocument();
    // R1: no KPIs breadcrumb
    expect(screen.queryByRole('navigation', { name: 'Breadcrumb' })).not.toBeInTheDocument();
    // E1: empty shared root causes hidden cleanly
    expect(screen.queryByText('Likely shared root causes')).not.toBeInTheDocument();
    // E10: sort option uses Highest failure rate (not per 1k runs), row shows % of test runs & CI runs
    expect(screen.getByRole('option', { name: 'Highest failure rate' })).toBeInTheDocument();
    expect(screen.queryByRole('option', { name: /per 1k runs/i })).not.toBeInTheDocument();
    expect(screen.getByText('4.5% of test runs')).toBeInTheDocument();
    expect(screen.getByText('1 test · 1 CI run')).toBeInTheDocument();
    // D8: Sort select has aria-label
    expect(screen.getByRole('combobox', { name: 'Sort' })).toHaveAttribute('aria-label', 'Sort');
    // C5: Previous & Next disabled when total_count <= limit
    expect(screen.getByRole('button', { name: 'Previous page' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Next page' })).toBeDisabled();
    // E13: singular 1 hit
    expect(screen.getByText('1 hit')).toBeInTheDocument();

    unmount();
  });

  it('fixes R1, F4, E13 singular grammar on /kpi/failures/$id', async () => {
    const { unmount } = await renderFullAppAt('/kpi/failures/sig-1');

    expect(
      await screen.findByRole('heading', { name: 'Timeout waiting for dialog' }),
    ).toBeInTheDocument();
    // R1: no KPIs breadcrumb
    expect(screen.queryByRole('navigation', { name: 'Breadcrumb' })).not.toBeInTheDocument();
    // E13: singular hit/run/test
    expect(screen.getByText('1 hit')).toBeInTheDocument();
    expect(screen.getByText(/1 CI run · 1 test · 2\.5% of test runs/)).toBeInTheDocument();
    expect(
      screen.getByText(/Last 7 days: 1 hit across 1 CI run \(1 test run\)/),
    ).toBeInTheDocument();

    unmount();
  });
});
