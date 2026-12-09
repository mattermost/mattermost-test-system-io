import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import type * as React from 'react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type {
  KpiFalseRedResponse,
  KpiFlakyIndexResponse,
  KpiOverviewResponse,
  KpiTestDetailResponse,
} from '@/schemas/kpi';
import { ApiError } from '@/services/api';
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
const useKpiFalseRedMock = vi.fn();
const useKpiFlakyMock = vi.fn();
const useKpiTestDetailMock = vi.fn();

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
    useKpiFalseRed: (...args: unknown[]) => useKpiFalseRedMock(...args),
    useKpiFlaky: (...args: unknown[]) => useKpiFlakyMock(...args),
    useKpiTestDetail: (...args: unknown[]) => useKpiTestDetailMock(...args),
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

function makeOverviewFilterOptionsFixture(): KpiOverviewResponse {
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
      lanes: ['mobile-pr-detox-ios', 'desktop-pr'],
      platforms: ['Android', 'iOS'],
    },
    notices: [],
    degraded: false,
    cards: { data: null, error: null },
    weekly_trends: { data: null, error: null },
    mom_table: { data: null, error: null },
    scorecard: { data: null, error: null },
    top_failures: { data: null, error: null },
    top_flaky: { data: null, error: null },
    triage_summary: { data: null, error: null },
  };
}

function makeFalseRedFixture(overrides?: Partial<KpiFalseRedResponse>): KpiFalseRedResponse {
  return {
    computed_at: '2026-12-01T09:42:00Z',
    filters: {
      app: '',
      repo: '',
      stage: '',
      lane: '',
      platform: '',
      window: '30d',
      sort: 'created_desc',
      window_days: 30,
      from: '2026-11-01T00:00:00Z',
      to: '2026-12-01T09:42:00Z',
    },
    cause_filter: '',
    window_days: 30,
    settled_after_hours: 24,
    is_lower_bound: true,
    rate_qualifier: 'at least',
    sample_size: 28,
    notices: [],
    hero: {
      grade: {
        status: 'on_track',
        label: 'On track',
        gap_text: 'Within target',
        value: 3.6,
        target: 5,
        direction: 'lte',
      },
      false_red_rate: 3.6,
      prior_false_red_rate: 6.2,
      comparison_text: 'Oct 6.2% → Nov 3.6%',
      direction_label: 'Improving',
      target_label: 'Proposed target',
      settled_red_lanes: 28,
      settled_false_red_lanes: 1,
      unsettled_red_lanes: 2,
      still_red_lanes: 27,
      definition:
        'Share of settled (>24h) red PR E2E lanes that went green on rerun of the same commit (lower bound).',
    },
    by_repo: [
      {
        repository: 'mattermost/mattermost-mobile',
        display_name: 'Mobile',
        false_red_rate: 7.1,
        grade: {
          status: 'off_track',
          label: 'Off track',
          gap_text: '2.1% above target',
          value: 7.1,
          target: 5,
          direction: 'lte',
        },
        settled_red_lanes: 14,
        settled_false_red_lanes: 1,
        unsettled_red_lanes: 2,
        went_green_on_rerun: 1,
        failing_elsewhere: 2,
        other: 11,
        reports_href: '/reports?event=pr&status=failed&repository=mattermost%2Fmattermost-mobile',
      },
      {
        repository: 'mattermost/desktop',
        display_name: 'Desktop',
        false_red_rate: 0,
        grade: {
          status: 'on_track',
          label: 'On track',
          gap_text: 'Within target',
          value: 0,
          target: 5,
          direction: 'lte',
        },
        settled_red_lanes: 8,
        settled_false_red_lanes: 0,
        unsettled_red_lanes: 0,
        went_green_on_rerun: 0,
        failing_elsewhere: 1,
        other: 7,
        reports_href: '/reports?event=pr&status=failed&repository=mattermost%2Fdesktop',
      },
    ],
    attribution: [
      {
        cause: 'flaky_rerun',
        reason: 'went_green_on_rerun',
        label: 'Flaky rerun',
        description: 'Passed on rerun with the same commit',
        count: 1,
        share: 3.6,
        reports_href: '/reports?event=pr&status=failed&cause=flaky_rerun',
      },
      {
        cause: 'shared_or_main',
        reason: 'failing_elsewhere',
        label: 'Shared or main issue',
        description: 'Same failure also on main or other PRs',
        count: 4,
        share: 14.3,
        reports_href: '/reports?event=pr&status=failed&cause=shared_or_main',
      },
      {
        cause: 'pr_specific',
        reason: 'other',
        label: 'PR-specific',
        description: 'Only this PR fails: likely a real regression',
        count: 23,
        share: 82.1,
        reports_href: '/reports?event=pr&status=failed&cause=pr_specific',
      },
    ],
    reason_mix: {
      went_green_on_rerun: 1,
      failing_elsewhere: 4,
      other: 23,
      total: 28,
    },
    false_reds: {
      items: [
        {
          report_group_id: 'rg-1',
          repository: 'mattermost/mattermost-mobile',
          app: 'mobile',
          lane: 'mobile-pr-detox-ios',
          branch: 'pr-9102',
          gh_pr_number: 9102,
          commit_sha: 'abc1234deadbeef',
          gh_run_id: '701',
          gh_run_attempt: '1',
          platform: 'iOS',
          framework: 'detox',
          has_orchestration: false,
          orch_status: null,
          created_at: '2026-11-30T10:00:00Z',
          age_seconds: 85_200,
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
          run_url: '/reports/mattermost-mobile/pr-9102/abc1234/mobile-pr-detox-ios',
          flaky_tests: [
            {
              test_id: '11111111-1111-4111-8111-111111111111',
              full_title: 'MM-T4786_7 Post channel message',
              file: 'e2e/tests/messaging.e2e.js',
            },
          ],
        },
      ],
      next_cursor: 'cursor-page-2',
      prev_cursor: null,
      has_next: true,
      total_count: 2,
    },
    tests_behind_false_reds: [
      {
        test_id: '11111111-1111-4111-8111-111111111111',
        full_title: 'MM-T4786_7 Post channel message',
        file: 'e2e/tests/messaging.e2e.js',
        repository: 'mattermost/desktop',
        false_reds: 1,
        runs_count: 10,
      },
    ],
    unsettled_red_lanes: 2,
    lane_coverage: {
      total_lanes: 4,
      orchestrated_lanes: 1,
      upload_only_lanes: 3,
      strict_supported_lanes: 1,
      total_runs: 28,
      orchestrated_runs: 8,
      upload_only_runs: 20,
      covered_lanes: ['desktop-pr'],
      upload_only_lane_names: ['mobile-pr-detox-ios'],
      notes: [],
    },
    ...overrides,
  };
}

function makeFlakyFixture(overrides?: Partial<KpiFlakyIndexResponse>): KpiFlakyIndexResponse {
  return {
    computed_at: '2026-12-01T09:42:00Z',
    filters: {
      app: '',
      repo: '',
      stage: '',
      lane: '',
      platform: '',
      window: '30d',
      sort: 'impact_desc',
      window_days: 30,
      from: '2026-11-01T00:00:00Z',
      to: '2026-12-01T09:42:00Z',
    },
    state_filter: 'all',
    window_days: 30,
    min_flaky_commits: 2,
    sample_size: 348,
    notices: [],
    summary: {
      flaky_rate: {
        status: 'off_track',
        label: 'Off track',
        gap_text: '3.4% above target',
        value: 4.9,
        target: 1.5,
        direction: 'lte',
      },
      flaky_count: 17,
      total_tested: 348,
      prior_flaky_rate: 5.5,
      comparison_text: 'Oct 5.5% → Nov 4.9%',
      direction_label: 'Improving',
      target_label: 'Proposed target',
      new_count: 4,
      ongoing_count: 10,
      fixed_count: 3,
      all_count: 17,
    },
    by_app: [{ app: 'desktop', count: 5, prior_count: 6, delta: -1 }],
    lane_coverage: {
      total_lanes: 4,
      orchestrated_lanes: 1,
      upload_only_lanes: 3,
      strict_supported_lanes: 1,
      total_runs: 28,
      orchestrated_runs: 8,
      upload_only_runs: 20,
      covered_lanes: ['desktop-pr'],
      upload_only_lane_names: ['mobile-pr-detox-ios'],
      notes: [],
    },
    weekly_series: [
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
        flaky_test_rate: 5.2,
        flaky_test_count: 18,
        flaky_tests_total: 348,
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
        flaky_test_rate: 4.9,
        flaky_test_count: 17,
        flaky_tests_total: 348,
        e2e_p50_ms: null,
        e2e_p90_ms: null,
        e2e_sample_count: 0,
        recurring_failures_count: 0,
        triage_coverage_rate: null,
      },
    ],
    page: {
      items: [
        {
          test_id: '22222222-2222-4222-8222-222222222222',
          test_key: 'mm-t3205',
          zephyr_key: 'MM-T3205',
          file: 'e2e/tests/channel.spec.ts',
          full_title: 'MM-T3205 Remove user from private channel',
          repository: 'mattermost/desktop',
          app: 'desktop',
          framework: 'playwright',
          project: 'desktop',
          platform: 'linux',
          flaky_commit_count: 4,
          total_commit_count: 16,
          total_runs: 20,
          flake_rate: 25,
          impact_score: 80,
          state: 'new',
          runs_after_last_flaky: 1,
          last_flaky_at: '2026-12-01T08:00:00Z',
          last_commit_sha: 'deadbeef1234567',
          last_run_url: '/reports/desktop/main/deadbee/desktop-master',
          lanes: ['desktop-master', 'desktop-pr'],
        },
      ],
      next_cursor: 'flaky-cur-2',
      prev_cursor: null,
      has_next: true,
      total_count: 17,
    },
    ...overrides,
  };
}

function makeTestDetailFixture(overrides?: Partial<KpiTestDetailResponse>): KpiTestDetailResponse {
  return {
    computed_at: '2026-12-01T09:42:00Z',
    filters: {
      app: '',
      repo: '',
      stage: '',
      lane: '',
      platform: '',
      window: '30d',
      sort: 'created_desc',
      window_days: 30,
      from: '2026-11-01T00:00:00Z',
      to: '2026-12-01T09:42:00Z',
    },
    notices: [],
    sample_size: 16,
    test_id: '22222222-2222-4222-8222-222222222222',
    test_key: 'mm-t3205',
    zephyr_key: 'MM-T3205',
    file: 'e2e/tests/channel.spec.ts',
    full_title: 'MM-T3205 Remove user from private channel',
    repository: 'mattermost/desktop',
    app: 'desktop',
    framework: 'playwright',
    github_file_url: 'https://github.com/mattermost/desktop/blob/main/e2e/tests/channel.spec.ts',
    state: 'new',
    is_flaky: true,
    first_seen_at: '2026-11-10T09:00:00Z',
    last_seen_at: '2026-12-01T08:00:00Z',
    latest_verdict_label: 'Flake suspected',
    summary: {
      flake_rate: 25,
      flaky_commits: 4,
      total_commits: 16,
      runs_affected: 6,
      total_runs: 16,
      pass_count: 10,
      fail_count: 2,
      flaky_count: 4,
      first_flaky_at: '2026-11-26T10:00:00Z',
      last_flaky_at: '2026-12-01T08:00:00Z',
    },
    run_history: [
      {
        report_group_id: 'rg-old',
        outcome: 'passed',
        stage: 'main',
        lane: 'desktop-master',
        commit_sha: '1111111aaaaaaa',
        short_sha: '1111111',
        branch: 'main',
        gh_pr_number: null,
        created_at: '2026-11-25T10:00:00Z',
        report_url: '/reports/desktop/main/1111111/desktop-master',
        attempts_summary: 'a1:passed',
        signature_ids: [],
      },
      {
        report_group_id: 'rg-mid',
        outcome: 'flaky',
        stage: 'pr',
        lane: 'desktop-pr',
        commit_sha: '2222222bbbbbbb',
        short_sha: '2222222',
        branch: 'pr-101',
        gh_pr_number: 101,
        created_at: '2026-11-26T10:00:00Z',
        report_url: '/reports/desktop/pr-101/2222222/desktop-pr',
        github_pr_url: 'https://github.com/mattermost/desktop/pull/101',
        attempts_summary: 'a1:failed, a2:passed',
        signature_ids: ['sig-1'],
      },
      {
        report_group_id: 'rg-new',
        outcome: 'failed',
        stage: 'main',
        lane: 'desktop-master',
        commit_sha: '3333333ccccccc',
        short_sha: '3333333',
        branch: 'main',
        gh_pr_number: null,
        created_at: '2026-12-01T08:00:00Z',
        report_url: '/reports/desktop/main/3333333/desktop-master',
        attempts_summary: 'a1:failed, a2:failed',
        signature_ids: ['sig-1'],
      },
    ],
    how_it_fails: [
      {
        signature_id: 'sig-1',
        category: 'UI Timeout',
        category_class: 'timeout',
        short_summary: 'Timed out waiting for remove member button',
        error_class: 'TimeoutError',
        normalized_message: 'TimeoutError: waiting for selector',
        top_frame: 'at channel.spec.ts:44',
        occurrence_count: 5,
        latest_verdict_label: 'Flake',
      },
    ],
    where_it_flakes: [
      {
        lane: 'desktop-pr',
        stage: 'pr',
        platform: 'linux',
        runs_count: 10,
        flaky_count: 3,
        fail_count: 1,
        flake_rate: 30,
      },
    ],
    recent_runs: [
      {
        report_group_id: 'rg-mid',
        outcome: 'flaky',
        stage: 'pr',
        lane: 'desktop-pr',
        platform: 'linux',
        commit_sha: '2222222bbbbbbb',
        short_sha: '2222222',
        branch: 'pr-101',
        gh_pr_number: 101,
        created_at: '2026-11-26T10:00:00Z',
        report_url: '/reports/desktop/pr-101/2222222/desktop-pr',
        github_pr_url: 'https://github.com/mattermost/desktop/pull/101',
        attempts_summary: 'a1:failed, a2:passed',
        signature_ids: ['sig-1'],
      },
    ],
    ...overrides,
  };
}

describe('M4a Drill-Down Pages Part 1', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    document.cookie = 'tsio_kpi_from=; Path=/; Max-Age=0; SameSite=Lax';
    useKpiOverviewMock.mockReturnValue({
      data: makeOverviewFilterOptionsFixture(),
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });
    useKpiFalseRedMock.mockReturnValue({
      data: makeFalseRedFixture(),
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
  });

  it('renders /kpi/false-red with ?from=prs dismissible banner, attribution links, unsettled notice, and cursor pagination', async () => {
    const { router, unmount } = await renderFullAppAt('/kpi/false-red?from=prs');

    const statuses = await screen.findAllByRole('status');
    const banner = statuses.find((el) => /Looking for PR E2E\?/i.test(el.textContent ?? ''));
    expect(banner).toBeDefined();
    if (!banner) throw new Error('Expected ?from=prs status banner');
    expect(banner).toHaveTextContent(/Looking for PR E2E\?/i);
    expect(banner).not.toHaveTextContent(/\/kpi\/triage/);
    expect(within(banner).getByRole('link', { name: 'AI triage' })).toHaveAttribute(
      'href',
      '/kpi/triage',
    );
    expect(within(banner).getByRole('link', { name: 'Reports' })).toHaveAttribute(
      'href',
      '/reports?event=pr&status=failed',
    );

    // Dismiss banner
    fireEvent.click(screen.getByRole('button', { name: 'Dismiss notice' }));
    await waitFor(() => {
      expect(router.state.location.search).not.toHaveProperty('from');
    });

    // Hero, "E2E red" wording (no "blocked"), unsettled notice
    expect(screen.getAllByText('3.6%').length).toBeGreaterThanOrEqual(1);
    expect(screen.getByText(/1 false red across 28 settled red PR runs/)).toBeInTheDocument();
    expect(screen.getByText(/went E2E red, then passed on rerun/i)).toBeInTheDocument();
    expect(screen.queryByText(/\bblocked\b/i)).toBeNull();
    expect(screen.getByText(/2 red PR runs are under 24h old/i)).toBeInTheDocument();

    // 3-way stacked bar + table fallback + attribution links
    expect(
      screen.getByRole('img', {
        name: 'Of 28 red PR runs: 1 flaky rerun, 4 shared or main issue, 23 PR-specific',
      }),
    ).toBeInTheDocument();
    expect(screen.getByText('View as table')).toBeInTheDocument();

    const flakyCardLink = screen.getByRole('link', { name: /Flaky rerun/i });
    expect(flakyCardLink).toHaveAttribute(
      'href',
      '/reports?event=pr&status=failed&cause=flaky_rerun',
    );
    expect(screen.getByRole('link', { name: /Shared or main issue/i })).toHaveAttribute(
      'href',
      '/reports?event=pr&status=failed&cause=shared_or_main',
    );
    expect(screen.getByRole('link', { name: /PR-specific/i })).toHaveAttribute(
      'href',
      '/reports?event=pr&status=failed&cause=pr_specific',
    );

    // Filter table by cause
    const filterButtons = screen.getAllByRole('button', { name: 'Filter table' });
    const firstFilterBtn = filterButtons[0];
    expect(firstFilterBtn).toBeDefined();
    if (firstFilterBtn) {
      fireEvent.click(firstFilterBtn);
    }
    await waitFor(() => {
      expect(router.state.location.search).toMatchObject({ cause: 'flaky_rerun' });
    });

    // Keyset pagination Next -> Previous
    fireEvent.click(screen.getByRole('button', { name: 'Next page' }));
    await waitFor(() => {
      expect(router.state.location.search).toMatchObject({ cursor: 'cursor-page-2' });
    });
    fireEvent.click(screen.getByRole('button', { name: 'Previous page' }));
    await waitFor(() => {
      expect(router.state.location.search).not.toHaveProperty('cursor');
    });

    // Tests behind false reds uses Desktop label (for mattermost/desktop)
    expect(screen.getByText(/e2e\/tests\/messaging\.e2e\.js · Desktop/)).toBeInTheDocument();

    unmount();
  });

  it('renders /kpi/false-red migration banner via tsio_kpi_from=prs cookie, clears cookie, and dismisses without mutating URL', async () => {
    document.cookie = 'tsio_kpi_from=prs; Path=/';
    const { router, unmount } = await renderFullAppAt(
      '/kpi/false-red?repo=mattermost%2Fmattermost&window=90d',
    );

    const statuses = await screen.findAllByRole('status');
    const banner = statuses.find((el) => /Looking for PR E2E\?/i.test(el.textContent ?? ''));
    expect(banner).toBeDefined();
    expect(router.state.location.search).toMatchObject({
      repo: 'mattermost/mattermost',
      window: '90d',
    });
    expect(router.state.location.search).not.toHaveProperty('from');

    await waitFor(() => {
      expect(document.cookie.split(';').some((c) => c.trim() === 'tsio_kpi_from=prs')).toBe(false);
    });

    expect(
      screen.getByRole('heading', { level: 2, name: "What's a false red?" }),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Dismiss notice' }));
    await waitFor(() => {
      const remaining = screen
        .queryAllByRole('status')
        .find((el) => /Looking for PR E2E\?/i.test(el.textContent ?? ''));
      expect(remaining).toBeUndefined();
    });
    expect(router.state.location.search).toMatchObject({
      repo: 'mattermost/mattermost',
      window: '90d',
    });
    expect(router.state.location.search).not.toHaveProperty('from');

    unmount();
  });

  it('renders /kpi/flaky with 4 tiles, chart table fallback, state tabs, Impact default sort, search, and pagination', async () => {
    const { router, unmount } = await renderFullAppAt('/kpi/flaky');

    expect(await screen.findByRole('heading', { name: 'Flaky tests' })).toBeInTheDocument();
    expect(screen.getAllByText('4.9%').length).toBeGreaterThanOrEqual(1);
    expect(
      screen.getByText(/17 of 348 distinct tests in the last \d+ days · Target 1.5% or less/),
    ).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'New' })).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'Fixed' })).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'Still flaky' })).toBeInTheDocument();

    // Weekly chart & View as table fallback
    expect(screen.getByText('Flaky test rate · All Repos · weekly')).toBeInTheDocument();
    expect(screen.getByText('View as table')).toBeInTheDocument();

    // Sort defaults to impact_desc and updates on change
    const sortSelect = screen.getByLabelText('Sort');
    expect(sortSelect).toHaveValue('impact_desc');
    fireEvent.change(sortSelect, { target: { value: 'flake_rate_desc' } });
    await waitFor(() => {
      expect(router.state.location.search).toMatchObject({ sort: 'flake_rate_desc' });
    });

    // State tab updates URL
    fireEvent.click(screen.getByRole('tab', { name: /Still flaky/i }));
    await waitFor(() => {
      expect(router.state.location.search).toMatchObject({ state: 'ongoing' });
    });

    // Search form updates q
    const searchInput = screen.getByLabelText('Search');
    fireEvent.change(searchInput, { target: { value: 'MM-T3205' } });
    const searchForm = searchInput.closest('form');
    expect(searchForm).not.toBeNull();
    if (searchForm) {
      fireEvent.submit(searchForm);
    }
    await waitFor(() => {
      expect(router.state.location.search).toMatchObject({ q: 'MM-T3205' });
    });

    // Row links to /kpi/tests/$id and formats mattermost/desktop -> Desktop
    const testLink = screen.getByRole('link', {
      name: 'MM-T3205 Remove user from private channel',
    });
    expect(testLink).toHaveAttribute(
      'href',
      expect.stringContaining('/kpi/tests/22222222-2222-4222-8222-222222222222'),
    );
    const rowEl = testLink.closest('tr');
    expect(rowEl).not.toBeNull();
    if (rowEl) {
      expect(within(rowEl).getByText('Desktop')).toBeInTheDocument();
    }

    // Keyset pagination Next -> Previous
    fireEvent.click(screen.getByRole('button', { name: 'Next page' }));
    await waitFor(() => {
      expect(router.state.location.search).toMatchObject({ cursor: 'flaky-cur-2' });
    });
    fireEvent.click(screen.getByRole('button', { name: 'Previous page' }));
    await waitFor(() => {
      expect(router.state.location.search).not.toHaveProperty('cursor');
    });

    unmount();
  });

  it('renders /kpi/tests/$id with 30-run clickable strip, How it fails, Where it flakes, Recent runs, and Jira dialog', async () => {
    const { unmount } = await renderFullAppAt('/kpi/tests/22222222-2222-4222-8222-222222222222');

    expect(
      await screen.findByRole('heading', { name: 'MM-T3205 Remove user from private channel' }),
    ).toBeInTheDocument();
    expect(screen.getByText(/Desktop · playwright/)).toBeInTheDocument();
    expect(screen.getByText('25%')).toBeInTheDocument();
    expect(screen.getByText('Nov 26')).toBeInTheDocument();

    // 30-run strip oldest -> newest
    const run1Link = screen.getByRole('link', { name: /Run 1 of 3: Passed/ });
    const run2Link = screen.getByRole('link', { name: /Run 2 of 3: Flaky/ });
    const run3Link = screen.getByRole('link', { name: /Run 3 of 3: Failed/ });
    expect(run1Link).toHaveAttribute('href', '/reports/desktop/main/1111111/desktop-master');
    expect(run2Link).toHaveAttribute('href', '/reports/desktop/pr-101/2222222/desktop-pr');
    expect(run3Link).toHaveAttribute('href', '/reports/desktop/main/3333333/desktop-master');

    // How it fails -> /kpi/failures/$id
    expect(
      screen.getByRole('link', { name: 'Timed out waiting for remove member button' }),
    ).toHaveAttribute('href', '/kpi/failures/sig-1');

    // Plain-English attempts summary
    expect(screen.getByText('Failed, then passed')).toBeInTheDocument();

    // Create Jira ticket dialog
    fireEvent.click(screen.getByRole('button', { name: 'Create Jira ticket' }));
    expect(await screen.findByRole('dialog')).toBeInTheDocument();
    expect(screen.getByLabelText('Summary')).toHaveValue(
      '[Flaky E2E] MM-T3205: MM-T3205 Remove user from private channel',
    );
    expect(screen.getByRole('link', { name: 'Open in Jira' })).toHaveAttribute(
      'href',
      expect.stringContaining(
        'https://mattermost.atlassian.net/secure/CreateIssueDetails!init.jspa',
      ),
    );

    // M4a Polish #3: clipboard rejection surfaces accessible role="status" fallback
    const writeTextMock = vi.fn().mockRejectedValue(new Error('Permission denied'));
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText: writeTextMock },
      configurable: true,
    });
    fireEvent.click(screen.getByRole('button', { name: 'Copy details' }));
    expect(
      await screen.findByText('Clipboard permission denied — copy from the fields above.'),
    ).toBeInTheDocument();

    // Unavailable navigator.clipboard also surfaces accessible fallback
    Object.defineProperty(navigator, 'clipboard', {
      value: undefined,
      configurable: true,
    });
    fireEvent.click(screen.getByRole('button', { name: 'Copy details' }));
    expect(
      await screen.findByText('Clipboard unavailable — copy from the fields above.'),
    ).toBeInTheDocument();

    unmount();
  });

  it('renders clean 404 / 400 Test not found card on /kpi/tests/$id without crashing', async () => {
    useKpiTestDetailMock.mockReturnValue({
      data: undefined,
      isLoading: false,
      error: new ApiError(404, 'NOT_FOUND', 'not found'),
      refetch: vi.fn(),
    });

    const notFound = await renderFullAppAt('/kpi/tests/00000000-0000-4000-8000-000000000000');
    expect(await screen.findByRole('heading', { name: 'Test not found' })).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Back to flaky tests' })).toHaveAttribute(
      'href',
      '/kpi/flaky',
    );
    notFound.unmount();

    useKpiTestDetailMock.mockReturnValue({
      data: undefined,
      isLoading: false,
      error: new ApiError(400, 'BAD_REQUEST', 'invalid test id'),
      refetch: vi.fn(),
    });
    const badId = await renderFullAppAt('/kpi/tests/not-a-uuid');
    expect(await screen.findByRole('heading', { name: 'Invalid test ID' })).toBeInTheDocument();
    badId.unmount();
  });

  it('renders empty states cleanly on /kpi/false-red and /kpi/flaky', async () => {
    useKpiFalseRedMock.mockReturnValue({
      data: makeFalseRedFixture({
        sample_size: 0,
        unsettled_red_lanes: 0,
        hero: {
          grade: {
            status: 'not_applicable',
            label: 'No data',
            gap_text: '',
            value: null,
            target: 5,
            direction: 'lte',
          },
          false_red_rate: null,
          prior_false_red_rate: null,
          comparison_text: '',
          direction_label: 'No prior period',
          target_label: 'Proposed target',
          settled_red_lanes: 0,
          settled_false_red_lanes: 0,
          unsettled_red_lanes: 0,
          still_red_lanes: 0,
          definition: 'No settled red PR runs yet.',
        },
        by_repo: [],
        reason_mix: { went_green_on_rerun: 0, failing_elsewhere: 0, other: 0, total: 0 },
        false_reds: {
          items: [],
          next_cursor: null,
          prev_cursor: null,
          has_next: false,
          total_count: 0,
        },
        tests_behind_false_reds: [],
      }),
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });

    const emptyFalseRed = await renderFullAppAt('/kpi/false-red');
    expect(await screen.findByText('No red PR runs recorded in this window.')).toBeInTheDocument();
    expect(screen.getByText('No matching red PR runs in this window.')).toBeInTheDocument();
    emptyFalseRed.unmount();

    useKpiFlakyMock.mockReturnValue({
      data: makeFlakyFixture({
        sample_size: 0,
        weekly_series: [],
        page: { items: [], next_cursor: null, prev_cursor: null, has_next: false, total_count: 0 },
      }),
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });
    const emptyFlaky = await renderFullAppAt('/kpi/flaky');
    expect(await screen.findByText('No weekly trend data in this window.')).toBeInTheDocument();
    expect(screen.getByText('No flaky tests recorded in this window.')).toBeInTheDocument();
    emptyFlaky.unmount();
  });

  it('pushes browser history entries on setCursor pagination and matches mobile repo aliases', async () => {
    const flakyPage1 = makeFlakyFixture({
      page: {
        items: makeFlakyFixture().page.items,
        next_cursor: 'cursor-page-2',
        prev_cursor: null,
        has_next: true,
        total_count: 50,
      },
    });
    flakyPage1.filter_options = {
      apps: flakyPage1.filter_options?.apps ?? [],
      repos: flakyPage1.filter_options?.repos ?? [],
      stages: flakyPage1.filter_options?.stages ?? [],
      lanes: flakyPage1.filter_options?.lanes ?? [],
      platforms: ['Android', 'iOS'],
    };
    useKpiFlakyMock.mockReturnValue({
      data: flakyPage1,
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });

    const flaky = await renderFullAppAt('/kpi/flaky?repo=mattermost-mobile');
    expect(await screen.findByLabelText(/Platform/i)).toBeInTheDocument();
    expect(flaky.router.history.canGoBack()).toBe(false);

    fireEvent.click(screen.getByRole('button', { name: 'Next page' }));
    await waitFor(() => {
      expect(flaky.router.state.location.search).toMatchObject({ cursor: 'cursor-page-2' });
    });
    expect(flaky.router.history.canGoBack()).toBe(true);

    flaky.router.history.back();
    await waitFor(() => {
      expect(flaky.router.state.location.search).not.toHaveProperty('cursor');
    });
    flaky.unmount();

    const falseRedMobile = makeFalseRedFixture();
    falseRedMobile.filters.repo = 'mattermost/mattermost-mobile';
    falseRedMobile.filters.platform = 'ios';
    useKpiFalseRedMock.mockReturnValue({
      data: falseRedMobile,
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });
    const fr = await renderFullAppAt('/kpi/false-red?repo=mattermost-mobile&platform=ios');
    expect(await screen.findByRole('heading', { name: 'PR false-red rate' })).toBeInTheDocument();
    expect(screen.queryByText('Not applicable')).toBeNull();
    fr.unmount();
  });
});
