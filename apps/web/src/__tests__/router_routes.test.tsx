import { fireEvent, screen, waitFor } from '@testing-library/react';
import type * as React from 'react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { RepoGroupCard } from '@/components/repo_group_card';
import { RunAttemptSelector } from '@/components/run_attempt_selector';
import type {
  KpiMetricDetailResponse,
  KpiOverviewResponse,
  KpiRepoDetailResponse,
} from '@/schemas/kpi';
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

const useReportDetailMock = vi.fn();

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
    useReportDetail: (...args: unknown[]) => useReportDetailMock(...args),
    useReportSuites: () => ({ data: { suites: [], reports: [] }, isLoading: false, error: null }),
  };
});

const useKpiOverviewMock = vi.fn();
const useKpiMetricDetailMock = vi.fn();
const useKpiRepoDetailMock = vi.fn();

vi.mock('@/services/kpi', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/services/kpi')>();
  return {
    ...actual,
    useKpiOverview: (...args: unknown[]) => useKpiOverviewMock(...args),
    useKpiMetricDetail: (...args: unknown[]) => useKpiMetricDetailMock(...args),
    useKpiRepoDetail: (...args: unknown[]) => useKpiRepoDetailMock(...args),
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

function makeOverviewFixture(): KpiOverviewResponse {
  return {
    computed_at: '2026-12-01T10:00:00Z',
    filters: {
      app: '',
      repo: 'mattermost/mattermost',
      stage: '',
      lane: '',
      platform: '',
      window: '30d',
      sort: 'lane_asc',
      window_days: 30,
      from: '2026-11-01T00:00:00Z',
      to: '2026-12-01T10:00:00Z',
    },
    highlighted_metric: 'main_pass_rate',
    sample_size: 42,
    filter_options: {
      apps: ['mattermost'],
      repos: ['mattermost/mattermost', 'mattermost/mattermost-desktop'],
      stages: ['main', 'pr'],
      lanes: ['playwright-e2e'],
      platforms: ['linux'],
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
            value: 91.5,
            prior_value: 89.0,
            display_value: '91.5%',
            comparison_text: 'Oct 89% → Nov 91.5%',
            direction_label: 'Improving',
            target: {
              metric: 'main_pass_rate',
              repository: 'mattermost/mattermost',
              direction: 'gte',
              threshold: 92,
              unit: 'percent',
              min_sample_size: 10,
              label: 'Proposed target',
              effective_from: '2026-01-01T00:00:00Z',
            },
            target_label: '≥ 92%',
            grade: {
              status: 'at_risk',
              label: 'At risk',
              gap_text: '0.5 pp below target',
              value: 91.5,
              target: 92,
              direction: 'gte',
            },
            sample_size: 42,
            sample_label: '42 main runs',
            sparkline: [88, 90, 91.5],
            href: '/kpi/main-pass',
          },
        ],
        health_rollup: {
          on_track: 0,
          at_risk: 1,
          off_track: 0,
          not_applicable: 0,
          period_label: 'Last 30 days',
          summary_text: '1 at risk',
        },
      },
      error: null,
    },
    weekly_trends: {
      data: {
        overall: [
          {
            week_start: '2026-11-23',
            bucket_label: 'Nov 23',
            is_partial: false,
            has_activity: true,
            main_pass_rate: 91.5,
            main_lane_pass_rate: 91.5,
            main_strict_lane_pass_rate: 91.5,
            main_tests_total: 100,
            main_lanes_total: 4,
            first_try_test_rate: 98.5,
            first_try_passed: 98,
            first_try_total: 100,
            pr_false_red_rate: 2.1,
            pr_false_red_count: 1,
            pr_settled_red_count: 48,
            flaky_test_rate: 1.0,
            flaky_test_count: 1,
            flaky_tests_total: 100,
            e2e_p50_ms: 720_000,
            e2e_p90_ms: 960_000,
            e2e_sample_count: 42,
            recurring_failures_count: 2,
            triage_coverage_rate: 100,
          },
        ],
        by_repo: [],
      },
      error: null,
    },
    mom_table: { data: null, error: null },
    scorecard: { data: null, error: null },
    top_failures: { data: null, error: null },
    top_flaky: { data: null, error: null },
    triage_summary: { data: null, error: null },
  };
}

function makeMetricDetailFixture(): KpiMetricDetailResponse {
  return {
    computed_at: '2026-12-01T10:00:00Z',
    metric: 'main_pass_rate',
    slug: 'main-pass',
    filters: {
      app: '',
      repo: 'mattermost/mattermost',
      stage: '',
      lane: 'playwright-e2e',
      platform: 'linux',
      window: '30d',
      sort: 'lane_asc',
      window_days: 30,
      from: '2026-11-01T00:00:00Z',
      to: '2026-12-01T10:00:00Z',
    },
    sample_size: 12,
    notices: [],
    degraded: false,
    hero: { data: null, error: null },
    weekly_trend: { data: null, error: null },
    failure_share_by_repo: {
      data: [
        {
          repository: 'mattermost/mattermost',
          display_name: 'Web & Server',
          count: 3,
          total: 12,
          share_percent: 25,
        },
        {
          repository: 'mattermost/mattermost-desktop',
          display_name: 'Desktop',
          count: 1,
          total: 12,
          share_percent: 8.3,
        },
      ],
      error: null,
    },
    lanes: { data: null, error: null },
    top_reasons: { data: null, error: null },
    failed_runs: { data: null, error: null },
  };
}

function makeRepoDetailFixture(): KpiRepoDetailResponse {
  return {
    computed_at: '2026-12-01T10:00:00Z',
    repository: 'mattermost/mattermost',
    filters: {
      app: '',
      repo: 'mattermost/mattermost',
      stage: '',
      lane: '',
      platform: '',
      window: '30d',
      sort: 'lane_asc',
      window_days: 30,
      from: '2026-11-01T00:00:00Z',
      to: '2026-12-01T10:00:00Z',
    },
    sample_size: 24,
    notices: [],
    degraded: false,
    header: {
      data: {
        repository: 'mattermost/mattermost',
        display_name: 'Web & Server',
        tracking_mode: 'orchestrated',
        is_orchestrated: true,
        available_platforms: ['linux'],
        main_runs_count: 10,
        pr_runs_count: 14,
        total_runs_count: 24,
      },
      error: null,
    },
    tiles: { data: [], error: null },
    weekly_trends: { data: null, error: null },
    platform_comparison: { data: [], error: null },
    lanes: { data: null, error: null },
    top_failures: { data: null, error: null },
    top_flaky: { data: null, error: null },
  };
}

describe('TanStack Router route resolution & KPI lazy shells/stubs', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    useReportDetailMock.mockReturnValue({ data: undefined, isLoading: false, error: null });
    useKpiOverviewMock.mockReturnValue({
      data: undefined,
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });
    useKpiMetricDetailMock.mockReturnValue({
      data: undefined,
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });
    useKpiRepoDetailMock.mockReturnValue({
      data: undefined,
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });
  });

  it('redirects /kpi/prs to /kpi/false-red while preserving persistent filters and showing move notice', async () => {
    const { router } = await renderFullAppAt('/kpi/prs?repo=mattermost&window=90d');

    await waitFor(() => {
      expect(router.state.location.pathname).toBe('/kpi/false-red');
    });
    expect(
      await screen.findByRole('heading', { level: 1, name: 'PR false-red rate' }),
    ).toBeInTheDocument();
    expect(screen.getByText(/Looking for PR E2E\?/i)).toBeInTheDocument();
    expect(screen.queryByText(/\/kpi\/triage/)).toBeNull();
    expect(router.state.location.search).toMatchObject({
      repo: 'mattermost',
      window: '90d',
      from: 'prs',
    });
  });

  it('renders KPI subnav without PR E2E tab and resolves M3/M4 lazy routes', async () => {
    const overview = await renderFullAppAt('/kpi?window=7d');
    expect(await screen.findByText('Test Health KPIs')).toBeInTheDocument();
    const subnav = screen.getByRole('navigation', { name: 'KPI sections' });
    expect(subnav).toHaveTextContent('Overview');
    expect(subnav).toHaveTextContent('Flaky tests');
    expect(subnav).toHaveTextContent('Failure patterns');
    expect(subnav).toHaveTextContent('AI triage');
    expect(subnav).not.toHaveTextContent('PR E2E');
    overview.unmount();

    const flaky = await renderFullAppAt('/kpi/flaky');
    expect(await screen.findByRole('heading', { name: 'Flaky tests' })).toBeInTheDocument();
    flaky.unmount();

    const failures = await renderFullAppAt('/kpi/failures');
    expect(await screen.findByRole('heading', { name: 'Failure patterns' })).toBeInTheDocument();
    failures.unmount();

    const triage = await renderFullAppAt('/kpi/triage');
    expect(await screen.findByRole('heading', { name: 'AI triage' })).toBeInTheDocument();
    triage.unmount();

    const mainPass = await renderFullAppAt('/kpi/main-pass');
    expect(await screen.findByRole('heading', { name: 'Main pass rate' })).toBeInTheDocument();
    mainPass.unmount();
  });

  it('resolves /reports/$param (repo vs SHA) and /reports/$repo/$ splat cleanly', async () => {
    const repoView = await renderFullAppAt('/reports/mattermost');
    expect(screen.getByRole('navigation', { name: 'Breadcrumb' })).toHaveTextContent('mattermost');
    repoView.unmount();

    const shaView = await renderFullAppAt('/reports/abcdef1');
    expect(screen.getByRole('navigation', { name: 'Breadcrumb' })).toHaveTextContent('abcdef1');
    shaView.unmount();
  });

  it('serializes numeric-looking string params cleanly without %22 quoting', async () => {
    const groupRender = await renderWithTestRouter(
      <RepoGroupCard
        group={{
          repository: 'mattermost/mattermost',
          repository_name: 'mattermost',
          latest_run_at: '2026-12-01T10:00:00Z',
          runs: [
            {
              report_id: 'rep-1',
              framework: 'playwright',
              name: 'e2e',
              status: 'completed',
              branch: 'main',
              commit: 'abcdef1234567890',
              short_sha: 'abcdef1',
              gh_run_attempt: '2',
              gh_run_id: '555',
              created_at: '2026-12-01T10:00:00Z',
              url_path:
                '/reports/mattermost/main/abcdef1/e2e?foo=bar&gh_run_id=555&gh_run_attempt=2',
            },
          ],
        }}
      />,
    );
    const runLink = screen.getByRole('link');
    const href = runLink.getAttribute('href') ?? '';
    expect(href).toContain('gh_run_id=555&gh_run_attempt=2');
    expect(href).not.toContain('%22');
    groupRender.unmount();

    useReportDetailMock.mockReturnValue({
      data: {
        id: 'rep-123',
        name: 'e2e',
        run_group: 'e2e-group',
        framework: 'playwright',
        status: 'completed',
        repository: 'mattermost/mattermost',
        branch: 'main',
        commit: 'abcdef1234567890',
        gh_run_id: '777',
        gh_run_attempt: '2',
        created_at: '2026-12-01T10:00:00Z',
        updated_at: '2026-12-01T10:00:00Z',
        reports: [],
      },
      isLoading: false,
      error: null,
    });
    const detailRedirect = await renderFullAppAt('/reports/r/rep-123');
    await waitFor(() => {
      expect(detailRedirect.router.state.location.searchStr).toBe(
        '?gh_run_id=777&gh_run_attempt=2',
      );
    });
    expect(detailRedirect.router.state.location.searchStr).not.toContain('%22');
    detailRedirect.unmount();

    const attemptRender = await renderWithTestRouter(
      <RunAttemptSelector available_attempts={[1, 2]} current_attempt={1} />,
      {
        initialEntry: '/reports/mattermost/main/abcdef1/e2e',
        routePath: '/reports/$repo/$branch/$commit/$name',
      },
    );
    fireEvent.click(screen.getByRole('button', { name: '#2' }));
    await waitFor(() => {
      expect(attemptRender.router.state.location.searchStr).toBe('?run_attempt=2');
    });
    expect(attemptRender.router.state.location.searchStr).not.toContain('%22');
    attemptRender.unmount();
  });

  it('surfaces visible fallback notices for invalid child-route KPI search params', async () => {
    const flakyInvalid = await renderFullAppAt('/kpi/flaky?state=bogus&limit=999');
    await waitFor(() => {
      const banner = screen.getByRole('status');
      expect(banner).toHaveTextContent(/Invalid URL parameter "state=bogus"/);
      expect(banner).toHaveTextContent(/Invalid URL parameter "limit=999"/);
    });
    flakyInvalid.unmount();

    const falseRedInvalid = await renderFullAppAt('/kpi/false-red?cause=nope');
    await waitFor(() => {
      expect(screen.getByRole('status')).toHaveTextContent(/Invalid URL parameter "cause=nope"/);
    });
    falseRedInvalid.unmount();

    const overviewInvalid = await renderFullAppAt('/kpi?metric=bogus&sort=bad');
    await waitFor(() => {
      const banner = screen.getByRole('status');
      expect(banner).toHaveTextContent(/Invalid URL parameter "metric=bogus"/);
      expect(banner).toHaveTextContent(/Invalid URL parameter "sort=bad"/);
    });
    overviewInvalid.unmount();
  });

  it('renders Overview chart title, server target, and Repo Drill-Down active repo pills across short and canonical slugs', async () => {
    useKpiOverviewMock.mockReturnValue({
      data: makeOverviewFixture(),
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });
    useKpiRepoDetailMock.mockReturnValue({
      data: makeRepoDetailFixture(),
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });

    const overview = await renderFullAppAt('/kpi');
    expect(await screen.findByText('Main pass rate · last 30 days')).toBeInTheDocument();
    expect(screen.queryByText(/&amp;/)).toBeNull();
    expect(screen.getAllByText('Target 92% or more').length).toBeGreaterThanOrEqual(1);
    expect(screen.getByRole('button', { name: 'All Repos' })).toHaveAttribute(
      'aria-pressed',
      'true',
    );
    overview.unmount();

    const shortSlugRepo = await renderFullAppAt('/kpi?repo=mattermost');
    expect(
      await screen.findByRole('heading', { name: 'Web & Server' }, { timeout: 10000 }),
    ).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Web & Server' })).toHaveAttribute(
      'aria-pressed',
      'true',
    );
    shortSlugRepo.unmount();

    const canonicalSlugRepo = await renderFullAppAt('/kpi?repo=mattermost/mattermost');
    expect(await screen.findByRole('button', { name: 'Web & Server' })).toHaveAttribute(
      'aria-pressed',
      'true',
    );
    canonicalSlugRepo.unmount();

    useKpiMetricDetailMock.mockReturnValue({
      data: makeMetricDetailFixture(),
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });
    const detailCanonical = await renderFullAppAt(
      '/kpi/main-pass?repo=mattermost/mattermost&platform=linux&lane=playwright-e2e',
    );
    expect(await screen.findByRole('heading', { name: 'Main pass rate' })).toBeInTheDocument();
    expect(screen.queryByLabelText('Filter by platform')).toBeNull();
    expect(screen.queryByLabelText('Filter by lane')).toBeNull();
    expect(screen.getByRole('group', { name: 'Time window' })).toBeInTheDocument();
    expect(useKpiMetricDetailMock).toHaveBeenCalledWith(
      'main-pass',
      expect.objectContaining({
        repo: 'mattermost/mattermost',
        platform: 'linux',
        lane: 'playwright-e2e',
      }),
    );
    detailCanonical.unmount();
  }, 15_000);
});
