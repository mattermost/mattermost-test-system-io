import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import type * as React from 'react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type {
  KpiFailureDetailResponse,
  KpiFailuresIndexResponse,
  KpiFlakyIndexResponse,
  KpiOverviewResponse,
  KpiTestDetailResponse,
} from '@/schemas/kpi';
import { TopFailuresCard, TriageSummaryCard } from '@/components/kpi/kpi_action_panels';
import { renderFullAppAt, renderWithTestRouter } from '@/test_utils/router';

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

function makeFlakyFixture(overrides: Partial<KpiFlakyIndexResponse> = {}): KpiFlakyIndexResponse {
  return {
    computed_at: '2026-12-02T05:00:00Z',
    sample_size: 1243,
    window_days: 7,
    min_flaky_commits: 1,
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
    lane_coverage: {
      total_lanes: 1,
      orchestrated_lanes: 1,
      upload_only_lanes: 0,
      strict_supported_lanes: 1,
      total_runs: 12,
      orchestrated_runs: 12,
      upload_only_runs: 0,
      covered_lanes: ['desktop-pr'],
      upload_only_lane_names: [],
      notes: [],
    },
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

function makeFailuresFixture(
  overrides: Partial<KpiFailuresIndexResponse> = {},
): KpiFailuresIndexResponse {
  return {
    computed_at: '2026-12-02T05:00:00Z',
    state_filter: 'active',
    window_days: 30,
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
    lane_coverage: {
      total_lanes: 1,
      orchestrated_lanes: 1,
      upload_only_lanes: 0,
      strict_supported_lanes: 1,
      total_runs: 1,
      orchestrated_runs: 1,
      upload_only_runs: 0,
      covered_lanes: ['playwright-pr'],
      upload_only_lane_names: [],
      notes: [],
    },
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
          prior_affected_runs_14d: 0,
          prior_rate_per_1k_14d: 0,
          delta_rate_per_1k: 45,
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
          affected_test_runs: 1,
          occurrences_14d: 1,
          affected_runs_14d: 1,
          rate_per_1k_14d: 45,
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

function makeFailureDetailFixture(
  overrides: Partial<KpiFailureDetailResponse> = {},
): KpiFailureDetailResponse {
  return {
    computed_at: '2026-12-02T05:00:00Z',
    filters: BASE_FILTERS,
    notices: [],
    requested_signature_id: 'sig-1',
    canonical_signature_id: 'sig-1',
    merged_into_id: null,
    fingerprint: 'fp-1',
    algo_version: 1,
    raw_attempt_count: 1,
    affected_test_runs: 1,
    occurrences_14d: 1,
    affected_runs_14d: 1,
    rate_per_1k_14d: 25,
    prior_occurrences_14d: 0,
    prior_affected_runs_14d: 0,
    prior_rate_per_1k_14d: 0,
    delta_rate_per_1k: 25,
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
    expect(
      screen.getByText('No flaky result in the last 7 days, 5+ runs since'),
    ).toBeInTheDocument();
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

describe('KPI UI audit fixes (SEC-11648)', () => {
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

  const DORMANT_ONLY_SUMMARY = {
    ...makeFailuresFixture().summary,
    active_count: 0,
    new_count: 0,
    rising_count: 0,
    dormant_count: 5,
    not_enough_runs_count: 5,
    total_signatures: 5,
  };

  it('H1: bounds the flaky Lanes cell to two lines with the rest behind a disclosure', async () => {
    const lanes = Array.from({ length: 11 }, (_, i) => `playwright-lane-${i + 1}`);
    const base = makeFlakyFixture();
    useKpiFlakyMock.mockReturnValue({
      data: makeFlakyFixture({
        page: { ...base.page, items: [{ ...base.page.items[0]!, lanes }] },
      }),
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });
    const { unmount } = await renderFullAppAt('/kpi/flaky');
    const table = await screen.findByRole('table', {
      name: 'Flaky tests matching current filters',
    });
    const disclosure = within(table).getByText('+10 more', { exact: false });
    expect(disclosure.closest('summary')).not.toBeNull();
    // Only the first lane is on its own line; all 11 stay in the DOM for AT and find-in-page.
    expect(within(table).getByText('playwright-lane-1').closest('details')).toBeNull();
    expect(within(table).getByText('playwright-lane-11').closest('details')).not.toBeNull();
    unmount();
  });

  it('H3: says how many patterns are dormant when none are active, and opens /kpi/failures on the first non-empty tab', async () => {
    useKpiFailuresMock.mockReturnValue({
      data: makeFailuresFixture({ summary: DORMANT_ONLY_SUMMARY }),
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });
    const card = await renderWithTestRouter(
      <TopFailuresCard
        panel={{ data: { items: [], total_count: 0, href: '/kpi/failures' }, error: null }}
        isLoading={false}
        error={null}
        onRetry={vi.fn()}
        persistentSearch={{ window: '30d' }}
      />,
    );
    expect(screen.getByText('No active patterns in the last 7 days.')).toBeInTheDocument();
    expect(screen.queryByText(/No failure patterns recorded/)).not.toBeInTheDocument();
    expect(screen.getByRole('link', { name: /5 dormant patterns/ })).toHaveAttribute(
      'href',
      '/kpi/failures?window=30d&state=dormant',
    );
    card.unmount();

    const { router, unmount } = await renderFullAppAt('/kpi/failures');
    await waitFor(() => expect(router.state.location.search).toMatchObject({ state: 'dormant' }));
    expect(await screen.findByRole('tab', { name: /Dormant/, selected: true })).toBeInTheDocument();
    unmount();
  });

  it('M2: the failure detail back link returns to the originating list view (tab, sort, window)', async () => {
    const { unmount } = await renderFullAppAt(
      '/kpi/failures?state=dormant&sort=last_seen_desc&window=90d',
    );
    fireEvent.click(await screen.findByRole('link', { name: 'Timeout waiting for dialog' }));
    await screen.findByRole('heading', { name: 'Timeout waiting for dialog', level: 1 });
    const back = [
      screen.getByRole('link', { name: 'Back to failure patterns' }),
      screen.getByRole('link', { name: 'All failure patterns' }),
    ];
    for (const link of back) {
      expect(link.getAttribute('href')).toContain('state=dormant');
      expect(link.getAttribute('href')).toContain('sort=last_seen_desc');
      expect(link.getAttribute('href')).toContain('window=90d');
    }
    unmount();
  });

  it('M3: reserves layout while loading and on empty list results', async () => {
    useKpiOverviewMock.mockReturnValue({
      data: undefined,
      isLoading: true,
      error: null,
      refetch: vi.fn(),
    });
    const overview = await renderFullAppAt('/kpi');
    const skeleton = await screen.findByTestId('kpi-card-grid-skeleton');
    expect(skeleton.querySelectorAll('.lg\\:h-\\[320px\\]')).toHaveLength(5);
    overview.unmount();

    useKpiFailuresMock.mockReturnValue({
      data: makeFailuresFixture({
        page: { items: [], next_cursor: null, prev_cursor: null, has_next: false, total_count: 0 },
      }),
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });
    const failures = await renderFullAppAt('/kpi/failures?state=active');
    const empty = await screen.findByText('No recurring failure patterns match these filters.');
    expect(empty.className).toContain('min-h-96');
    failures.unmount();
  });

  it('M4: Affected repositories gets the full width instead of a 5/12 column', async () => {
    const { unmount } = await renderFullAppAt('/kpi/failures/sig-1');
    const region = await screen.findByRole('region', {
      name: 'Repositories affected by this failure signature',
    });
    expect(region.closest('[class*="col-span"]')).toBeNull();
    unmount();
  });

  it('M5: every flaky card names its real window instead of "this period"', async () => {
    const { unmount } = await renderFullAppAt('/kpi/flaky');
    expect(
      await screen.findByText(/31 of 1,243 distinct tests in the last 30 days/),
    ).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'New' })).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'Fixed' })).toBeInTheDocument();
    expect(screen.getByText('Flaky before the last 14 days and still flaking')).toBeInTheDocument();
    expect(screen.queryByText(/this period/i)).not.toBeInTheDocument();
    unmount();
  });

  it('M6: test detail labels the commit-based and run-based rates distinctly', async () => {
    useKpiTestDetailMock.mockReturnValue({
      data: makeTestDetailFixture({
        where_it_flakes: [
          {
            lane: 'desktop-pr',
            stage: 'pr',
            runs_count: 12,
            flaky_count: 2,
            fail_count: 0,
            flake_rate: 16.7,
          },
        ],
      }),
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });
    const { unmount } = await renderFullAppAt('/kpi/tests/22222222-2222-4222-8222-222222222222');
    expect(await screen.findByRole('heading', { name: 'Flaky commit rate' })).toBeInTheDocument();
    expect(screen.getByRole('columnheader', { name: 'Flaky run rate' })).toBeInTheDocument();
    expect(screen.queryByText('Flake rate')).not.toBeInTheDocument();
    unmount();
  });

  it('M7: tables and tab rows show a scroll affordance and the app title can wrap', async () => {
    const { container, unmount } = await renderFullAppAt('/kpi/flaky');
    const table = await screen.findByRole('table', {
      name: 'Flaky tests matching current filters',
    });
    expect(table.closest('[role="region"]')?.className).toContain('kpi-scroll-shadow-x');
    expect(screen.getByRole('navigation', { name: 'KPI sections' }).className).toContain(
      'kpi-scroll-fade-x',
    );
    expect(
      screen.getByRole('tablist', { name: 'Filter flaky tests by state' }).className,
    ).toContain('kpi-scroll-fade-x');
    const title = within(container.querySelector('header') as HTMLElement).getByRole('link', {
      name: 'Mattermost Test System IO',
    });
    expect(title.className).not.toContain('truncate');
    unmount();
  });

  it('M8: maps raw verdict labels and triage reasons to one readable vocabulary', async () => {
    const base = makeFailuresFixture();
    useKpiFailuresMock.mockReturnValue({
      data: makeFailuresFixture({
        page: {
          ...base.page,
          items: [{ ...base.page.items[0]!, latest_verdict_label: 'cleared' }],
        },
      }),
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });
    const failures = await renderFullAppAt('/kpi/failures');
    const table = await screen.findByRole('table', { name: 'Recurring failure patterns' });
    expect(within(table).getByText('Unblocked')).toBeInTheDocument();
    expect(within(table).queryByText('cleared')).not.toBeInTheDocument();
    failures.unmount();

    const triage = await renderWithTestRouter(
      <TriageSummaryCard
        panel={{
          data: {
            total_verdicts: 3,
            triaged_prs: 1,
            unblocked_count: 2,
            blocked_count: 1,
            needs_review_count: 0,
            conflict_count: 0,
            reuse_rate: 0,
            reasons: [
              { reason: 'ai', count: 2 },
              { reason: 'R-04', count: 1 },
            ],
            unblock_reasons: [],
            block_reasons: [],
            href: '/kpi/triage',
          },
          error: null,
        }}
        isLoading={false}
        error={null}
        onRetry={vi.fn()}
        persistentSearch={{}}
      />,
    );
    expect(screen.getByText('Decided by AI (2) · Rule R-04 (1)')).toBeInTheDocument();
    triage.unmount();
  });

  it('L9: an out-of-list limit is reported and the Per page select shows the limit in effect', async () => {
    const { unmount } = await renderFullAppAt('/kpi/flaky?limit=7');
    expect(await screen.findByText(/Invalid URL parameter "limit=7"/)).toBeInTheDocument();
    expect(screen.getByRole('combobox', { name: 'Per page' })).toHaveValue('25');
    expect(useKpiFlakyMock).toHaveBeenLastCalledWith(expect.objectContaining({ limit: 25 }));
    unmount();
  });

  it('preserves user-typed search text when URL catches up to an earlier debounced value and syncs on external navigation', async () => {
    for (const path of ['/kpi/flaky', '/kpi/failures'] as const) {
      const { router, unmount } = await renderFullAppAt(path);
      const input = await screen.findByRole('searchbox', { name: 'Search' });

      vi.useFakeTimers();
      try {
        fireEvent.change(input, { target: { value: 'abc' } });
        vi.advanceTimersByTime(250);
        // Type 'd' before the async router navigation for 'abc' commits.
        fireEvent.change(input, { target: { value: 'abcd' } });
        // Flush the pending 'abc' navigation without advancing the 'abcd' debounce.
        await vi.advanceTimersByTimeAsync(0);
        expect(router.state.location.search).toMatchObject({ q: 'abc' });
        expect(input).toHaveValue('abcd');

        // Advance the 'abcd' debounce and let it commit.
        await vi.advanceTimersByTimeAsync(250);
        expect(router.state.location.search).toMatchObject({ q: 'abcd' });
        expect(input).toHaveValue('abcd');
      } finally {
        vi.useRealTimers();
      }

      // External URL change (e.g. browser Back) still syncs the input draft.
      await router.navigate({ to: path, search: { q: 'external' } });
      await waitFor(() => expect(input).toHaveValue('external'));
      unmount();
    }
  });

  it('falls back to Active tab and updates state filter when state=new is in URL and history_too_short is true', async () => {
    useKpiFailuresMock.mockReturnValue({
      data: makeFailuresFixture({
        summary: {
          ...makeFailuresFixture().summary,
          history_too_short: true,
        },
      }),
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });

    const { router, unmount } = await renderFullAppAt('/kpi/failures?state=new');
    const activeTab = await screen.findByRole('tab', { name: /Active/ });
    expect(activeTab).toHaveAttribute('aria-selected', 'true');
    expect(screen.queryByRole('tab', { name: /New/ })).not.toBeInTheDocument();
    await waitFor(() => expect(router.state.location.search).toMatchObject({ state: 'active' }));
    unmount();
  });
});
