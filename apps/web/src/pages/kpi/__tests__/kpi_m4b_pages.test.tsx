import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import type * as React from 'react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type {
  KpiFailureDetailResponse,
  KpiFailuresIndexResponse,
  KpiOverviewResponse,
  KpiTriageGroupDetail,
  KpiTriageIndexResponse,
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
const useKpiTriageMock = vi.fn();
const useKpiTriageDetailMock = vi.fn();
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
    useKpiFlaky: () => ({ data: undefined, isLoading: false, error: null, refetch: vi.fn() }),
    useKpiTestDetail: () => ({ data: undefined, isLoading: false, error: null, refetch: vi.fn() }),
    useKpiTriage: (...args: unknown[]) => useKpiTriageMock(...args),
    useKpiTriageDetail: (...args: unknown[]) => useKpiTriageDetailMock(...args),
    useKpiFailures: (...args: unknown[]) => useKpiFailuresMock(...args),
    useKpiFailureDetail: (...args: unknown[]) => useKpiFailureDetailMock(...args),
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
      lanes: ['upgrade-from-release-12.0', 'upgrade-from-release-12.1'],
      platforms: ['linux'],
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

function makeTriageIndexFixture(
  overrides?: Partial<KpiTriageIndexResponse>,
): KpiTriageIndexResponse {
  const unblockedRow = {
    id: 'v-1',
    report_group_id: 'rg-unblocked-1',
    has_workflow_summary: true,
    repository: 'mattermost/mattermost',
    pr_number: 40217,
    lane: 'upgrade-from-release-12.0',
    commit_sha: '8ef4397abc',
    run_url: '/reports/mattermost/pr-40217/8ef4397/upgrade-from-release-12.0?gh_run_id=9001',
    test_title: 'MM-T3205 Interactive dialog timeout',
    signature_id: 'sig-dialog-1',
    error_class: 'TimeoutError',
    error_message: 'Timed out waiting for interactive_dialog',
    label: 'Unblocked',
    outcome: 'unblocked',
    decided_by: 'ai',
    rule: 'Rule R-04',
    confidence: 0.92,
    model: 'claude-sonnet',
    summary: 'Matches known transient modal flake on main.',
    triage_url: 'https://github.com/mattermost/mattermost/actions/runs/9001',
    reused: true,
    is_conflict: true,
    needs_review: true,
    created_at: '2026-12-01T08:00:00Z',
  };

  const blockedRow = {
    ...unblockedRow,
    id: 'v-2',
    report_group_id: 'rg-blocked-2',
    lane: 'upgrade-from-release-12.1',
    label: 'Blocked',
    outcome: 'blocked',
    rule: '',
    confidence: 0.65,
    summary: 'Fails consistently in 12.1 upgrade path.',
    triage_url: 'https://github.com/mattermost/mattermost/actions/runs/9002',
    reused: false,
  };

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
    verdict_filter: 'all',
    sample_size: 2,
    notices: [],
    summary: {
      total_verdicts: 2,
      triaged_prs: 1,
      unblocked_count: 1,
      blocked_count: 1,
      needs_review_count: 2,
      conflict_count: 1,
      reused_count: 1,
      reuse_rate: 50,
      overturn_rate: {
        tracked: false,
        label: 'Not tracked yet',
        description: 'Override tracking planned',
      },
    },
    conflicts: [
      {
        repository: 'mattermost/mattermost',
        gh_pr_number: 40217,
        signature_id: 'sig-dialog-1',
        signature_summary: 'Timed out waiting for interactive_dialog',
        unblocked: [unblockedRow],
        blocked: [blockedRow],
      },
    ],
    weekly_counts: [
      {
        week_start: '2026-11-23',
        bucket_label: 'Nov 23',
        is_partial: true,
        unblocked: 1,
        blocked: 1,
        other: 0,
        total: 2,
      },
    ],
    confidence_distribution: {
      below_70: 1,
      mid_70_85: 0,
      above_85: 1,
      unscored: 0,
    },
    unblock_reasons: [{ reason: 'Known flake', count: 1 }],
    block_reasons: [{ reason: 'Upgrade regression', count: 1 }],
    page: {
      items: [unblockedRow, blockedRow],
      next_cursor: 'cursor-page-2',
      prev_cursor: null,
      has_next: true,
      total_count: 28,
    },
    ...overrides,
  };
}

function makeTriageDetailFixture(overrides?: Partial<KpiTriageGroupDetail>): KpiTriageGroupDetail {
  return {
    report_group_id: 'rg-unblocked-1',
    repository: 'mattermost/mattermost',
    branch: 'pr-40217',
    commit_sha: '8ef4397abc1234',
    lane: 'upgrade-from-release-12.0',
    framework: 'playwright',
    stage: 'pr',
    status: 'failed',
    gh_run_id: '9001',
    gh_run_attempt: '1',
    pr_number: 40217,
    run_url: '/reports/mattermost/pr-40217/8ef4397/upgrade-from-release-12.0?gh_run_id=9001',
    triage_url: 'https://github.com/mattermost/mattermost/actions/runs/9001',
    triage_summary: [
      '## AI Decision',
      '',
      '| Test | Verdict |',
      '| --- | --- |',
      '| `interactive_dialog` | **Unblocked** |',
      '',
      '<script>alert(1)</script>',
    ].join('\n'),
    created_at: '2026-12-01T08:00:00Z',
    verdicts: [
      {
        id: 'v-1',
        report_group_id: 'rg-unblocked-1',
        has_workflow_summary: true,
        repository: 'mattermost/mattermost',
        pr_number: 40217,
        lane: 'upgrade-from-release-12.0',
        commit_sha: '8ef4397abc1234',
        run_url: '/reports/mattermost/pr-40217/8ef4397/upgrade-from-release-12.0?gh_run_id=9001',
        test_title: 'MM-T3205 Interactive dialog timeout',
        signature_id: 'sig-dialog-1',
        error_class: 'TimeoutError',
        error_message: 'Timed out waiting for interactive_dialog',
        label: 'Unblocked',
        outcome: 'unblocked',
        decided_by: 'ai',
        rule: 'Rule R-04',
        confidence: 0.92,
        model: 'claude-sonnet',
        summary: 'Matches known transient modal flake on main.',
        triage_url: 'https://github.com/mattermost/mattermost/actions/runs/9001',
        reused: true,
        is_conflict: false,
        needs_review: false,
        created_at: '2026-12-01T08:00:00Z',
      },
    ],
    computed_at: '2026-12-01T09:42:00Z',
    ...overrides,
  };
}

function makeFailuresIndexFixture(
  overrides?: Partial<KpiFailuresIndexResponse>,
): KpiFailuresIndexResponse {
  return {
    computed_at: '2026-12-01T09:42:00Z',
    filters: {
      app: '',
      repo: '',
      stage: '',
      lane: '',
      platform: '',
      window: '30d',
      sort: 'occurrences_desc',
      window_days: 30,
      from: '2026-11-01T00:00:00Z',
      to: '2026-12-01T09:42:00Z',
    },
    state_filter: 'active',
    window_days: 30,
    sample_size: 42,
    notices: [],
    summary: {
      total_signatures: 12,
      active_count: 5,
      resurfaced_count: 1,
      quiet_count: 4,
      not_enough_runs_count: 2,
      dormant_count: 6,
      new_count: 2,
      rising_count: 3,
      history_too_short: false,
      total_occurrences: 42,
      triaged_count: 4,
    },
    shared_root_causes: [
      {
        token: 'interactive_dialog',
        label: 'interactive_dialog',
        signature_count: 3,
        total_occurrences: 18,
        signature_ids: ['sig-dialog-1', 'sig-dialog-2'],
        sample_summary: 'Timed out waiting for interactive_dialog selector',
      },
    ],
    error_type_chips: [
      { category: 'UI Timeout', category_class: 'timeout', count: 6 },
      { category: 'API Error', category_class: 'api', count: 3 },
    ],
    lane_coverage: {
      total_lanes: 5,
      orchestrated_lanes: 4,
      upload_only_lanes: 1,
      strict_supported_lanes: 4,
      total_runs: 20,
      orchestrated_runs: 18,
      upload_only_runs: 2,
      covered_lanes: ['upgrade-from-release-12.0'],
      upload_only_lane_names: [],
      notes: [],
    },
    page: {
      items: [
        {
          signature_id: 'sig-dialog-1',
          fingerprint: 'fp-dialog-1',
          algo_version: 1,
          error_class: 'TimeoutError',
          normalized_message: 'Timed out waiting for interactive_dialog',
          top_frame: 'e2e/specs/interactive_dialog.spec.ts:42',
          category: 'UI Timeout',
          category_class: 'timeout',
          short_summary: 'interactive_dialog selector timeout',
          merged_signature_ids: ['sig-dialog-1'],
          state: 'Active',
          quiet_days: null,
          occurrence_count: 14,
          raw_attempt_count: 18,
          group_count: 7,
          affected_test_count: 2,
          affected_test_runs: 7,
          rate_per_1k: 5.4,
          occurrences_14d: 9,
          affected_runs_14d: 5,
          rate_per_1k_14d: 5.1,
          prior_occurrences_14d: 5,
          prior_affected_runs_14d: 4,
          prior_rate_per_1k_14d: 3.0,
          delta_rate_per_1k: 2.1,
          occurrences_7d: 6,
          affected_runs_7d: 4,
          trend_14d: [0, 0, 1, 0, 1, 2, 1, 0, 1, 1, 0, 1, 0, 1],
          trend_direction: 'Rising',
          first_seen_at: '2026-11-10T09:00:00Z',
          last_seen_at: '2026-12-01T08:30:00Z',
          repositories: ['mattermost/mattermost'],
          apps: ['mattermost'],
          lanes: ['upgrade-from-release-12.0'],
          pr_numbers: [40217],
          latest_verdict_label: null,
        },
      ],
      next_cursor: 'fail-cursor-2',
      prev_cursor: null,
      has_next: true,
      total_count: 30,
    },
    ...overrides,
  };
}

function makeFailureDetailFixture(
  overrides?: Partial<KpiFailureDetailResponse>,
): KpiFailureDetailResponse {
  return {
    computed_at: '2026-12-01T09:42:00Z',
    notices: [],
    filters: {
      app: '',
      repo: '',
      stage: '',
      lane: '',
      platform: '',
      window: '30d',
      sort: '',
      window_days: 30,
      from: '2026-11-01T00:00:00Z',
      to: '2026-12-01T09:42:00Z',
    },
    requested_signature_id: 'sig-dialog-1',
    canonical_signature_id: 'sig-dialog-1',
    merged_into_id: null,
    merged_signature_ids: ['sig-dialog-1', 'sig-dialog-alias'],
    fingerprint: 'fp-dialog-1',
    algo_version: 1,
    error_class: 'TimeoutError',
    normalized_message: 'Timed out waiting for interactive_dialog',
    top_frame: 'e2e/specs/interactive_dialog.spec.ts:42',
    category: 'UI Timeout',
    category_class: 'timeout',
    short_summary: 'interactive_dialog selector timeout',
    sample_message: 'TimeoutError: waiting for [data-testid="interactive_dialog"]',
    state: 'Active',
    quiet_days: null,
    occurrence_count: 14,
    raw_attempt_count: 18,
    group_count: 7,
    group_count_7d: 4,
    affected_test_count: 120,
    affected_test_runs: 7,
    rate_per_1k: 5.4,
    occurrences_14d: 9,
    affected_runs_14d: 5,
    rate_per_1k_14d: 5.1,
    prior_occurrences_14d: 5,
    prior_affected_runs_14d: 4,
    prior_rate_per_1k_14d: 3.0,
    delta_rate_per_1k: 2.1,
    occurrences_7d: 6,
    affected_runs_7d: 4,
    last_seen_at: '2026-12-01T08:30:00Z',
    first_seen: {
      first_seen_at: '2026-11-10T09:00:00Z',
      report_group_id: 'rg-first',
      repository: 'mattermost/mattermost',
      lane: 'upgrade-from-release-12.0',
      branch: 'pr-40217',
      commit_sha: '8ef4397abc',
      gh_pr_number: 40217,
      run_url: '/reports/mattermost/pr-40217/8ef4397/upgrade-from-release-12.0',
    },
    latest_run_url: '/reports/mattermost/pr-40217/8ef4397/upgrade-from-release-12.0',
    latest_verdict: null,
    daily_series: [
      {
        date: '2026-11-29',
        occurrence_count: 2,
        raw_attempt_count: 3,
        group_count: 2,
        affected_test_runs: 2,
        rate_per_1k: 2.1,
      },
      {
        date: '2026-11-30',
        occurrence_count: 4,
        raw_attempt_count: 5,
        group_count: 3,
        affected_test_runs: 3,
        rate_per_1k: 4.5,
      },
    ],
    affected_tests: [
      {
        test_id: 'test-dialog-1',
        test_key: 'interactive_dialog',
        zephyr_key: 'MM-T3205',
        file: 'e2e/specs/interactive_dialog.spec.ts',
        full_title: 'MM-T3205 Interactive dialog timeout',
        repository: 'mattermost/mattermost',
        framework: 'playwright',
        group_count: 5,
        run_count: 7,
        fail_count: 5,
        last_seen_at: '2026-12-01T08:30:00Z',
      },
    ],
    affected_tests_truncated: true,
    affected_tests_limit: 100,
    affected_repos: [
      {
        repository: 'mattermost/mattermost',
        app: 'mattermost',
        occurrence_count: 14,
        group_count: 7,
        affected_runs: 7,
        rate_per_1k: 5.4,
        lanes: ['upgrade-from-release-12.0'],
      },
    ],
    pr_numbers: [40217],
    ...overrides,
  };
}

describe('M4b KPI drill-down pages', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    useKpiOverviewMock.mockReturnValue({
      data: makeOverviewFilterOptionsFixture(),
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });
    useKpiTriageMock.mockReturnValue({
      data: makeTriageIndexFixture(),
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });
    useKpiTriageDetailMock.mockReturnValue({
      data: makeTriageDetailFixture(),
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });
    useKpiFailuresMock.mockReturnValue({
      data: makeFailuresIndexFixture(),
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

  it('renders /kpi/triage with 5 tiles, Overturn rate placeholder, conflict callout, charts, and pagination', async () => {
    const { router, unmount } = await renderFullAppAt('/kpi/triage');

    expect(await screen.findByRole('heading', { name: 'AI triage' })).toBeInTheDocument();
    expect(screen.queryByRole('navigation', { name: 'Breadcrumb' })).not.toBeInTheDocument();

    // Planned Overturn rate dashed placeholder
    expect(screen.getByText('Overturn rate')).toBeInTheDocument();
    expect(screen.getByText('Not tracked yet')).toBeInTheDocument();

    // Conflict alert callout
    expect(screen.getByText('Same failure, opposite verdicts')).toBeInTheDocument();
    expect(screen.getByText(/PR #40217 · Web & Server/)).toBeInTheDocument();

    // Charts & table fallback
    expect(screen.getByText('Verdicts per week')).toBeInTheDocument();
    expect(
      screen.getByText(/All verdicts so far come from one PR, so the history is short\./),
    ).toBeInTheDocument();
    expect(screen.getByText('View as table')).toBeInTheDocument();
    expect(screen.getByText('AI call cost is not recorded in this dataset.')).toBeInTheDocument();

    // Verdict filter click updates URL
    fireEvent.click(screen.getByRole('button', { name: 'Needs review' }));
    await waitFor(() => {
      expect(router.state.location.search).toMatchObject({ verdict: 'needs_review' });
    });

    // Pagination Next updates cursor
    fireEvent.click(screen.getByRole('button', { name: 'Next page' }));
    await waitFor(() => {
      expect(router.state.location.search).toMatchObject({ cursor: 'cursor-page-2' });
    });

    // View verdict link points to /kpi/triage/$id and GitHub run points to triage_url
    const table = screen.getByRole('table', { name: 'AI triage verdicts' });
    expect(within(table).getAllByRole('link', { name: /View verdict/i })[0]).toHaveAttribute(
      'href',
      '/kpi/triage/rg-unblocked-1',
    );
    expect(within(table).getAllByRole('link', { name: /GitHub run/i })[0]).toHaveAttribute(
      'href',
      'https://github.com/mattermost/mattermost/actions/runs/9001',
    );

    unmount();
  });

  it('renders /kpi/triage/$id with safe Markdown summary, metadata, and 404/400 states', async () => {
    const { container, unmount } = await renderFullAppAt('/kpi/triage/rg-unblocked-1');

    expect(
      await screen.findByRole('heading', { name: 'upgrade-from-release-12.0' }),
    ).toBeInTheDocument();
    expect(screen.getByText(/PR #40217/)).toBeInTheDocument();
    expect(screen.getByText('AI Triage Summary')).toBeInTheDocument();
    expect(screen.getByText('AI Decision')).toBeInTheDocument();
    // Script tag in Markdown is neutralized to plain text
    expect(container.querySelector('script')).toBeNull();
    expect(screen.getByText('<script>alert(1)</script>')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: /Open test report/i })).toHaveAttribute(
      'href',
      '/reports/mattermost/pr-40217/8ef4397/upgrade-from-release-12.0?gh_run_id=9001',
    );
    unmount();

    useKpiTriageDetailMock.mockReturnValue({
      data: undefined,
      isLoading: false,
      error: new ApiError(404, 'NOT_FOUND', 'missing'),
      refetch: vi.fn(),
    });
    const notFound = await renderFullAppAt('/kpi/triage/00000000-0000-4000-8000-000000000000');
    expect(
      await screen.findByRole('heading', { name: 'Triage run not found' }),
    ).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Back to AI triage' })).toHaveAttribute(
      'href',
      '/kpi/triage',
    );
    notFound.unmount();
  });

  it('renders /kpi/failures with shared root causes, state tabs, error chips, sparklines, and pagination', async () => {
    const { router, unmount } = await renderFullAppAt('/kpi/failures');

    expect(await screen.findByRole('heading', { name: 'Failure patterns' })).toBeInTheDocument();
    expect(screen.getByText('Likely shared root causes')).toBeInTheDocument();

    // Clicking shared root cause card toggles token in URL
    const tokenBtn = screen.getByRole('button', { name: /interactive_dialog/i });
    fireEvent.click(tokenBtn);
    await waitFor(() => {
      expect(router.state.location.search).toMatchObject({ token: 'interactive_dialog' });
    });

    // Clicking Rising tab updates state in URL
    fireEvent.click(screen.getByRole('tab', { name: /^Rising\b/i }));
    await waitFor(() => {
      expect(router.state.location.search).toMatchObject({ state: 'rising' });
    });

    // Clicking error type chip sets error_type
    fireEvent.click(screen.getByRole('button', { name: /UI Timeout/i }));
    await waitFor(() => {
      expect(router.state.location.search).toMatchObject({ error_type: 'UI Timeout' });
    });

    // Rows show failure-pattern-row testid, Not triaged label, and link to /kpi/failures/$id
    const rows = screen.getAllByTestId('failure-pattern-row');
    expect(rows).toHaveLength(1);
    const firstRow = rows[0];
    expect(firstRow).toBeDefined();
    if (firstRow) {
      expect(within(firstRow).getByText('Not triaged')).toBeInTheDocument();
      expect(
        within(firstRow).getByRole('link', { name: 'interactive_dialog selector timeout' }),
      ).toHaveAttribute('href', expect.stringContaining('/kpi/failures/sig-dialog-1'));
    }

    unmount();
  });

  it('normalizes ?sort=count_desc to Most hits and constrains state tabs container width on /kpi/failures', async () => {
    const { unmount } = await renderFullAppAt('/kpi/failures?sort=count_desc');

    expect(await screen.findByRole('heading', { name: 'Failure patterns' })).toBeInTheDocument();
    const sortSelect = screen.getByLabelText('Sort') as HTMLSelectElement;
    expect(sortSelect.value).toBe('occurrences_desc');

    const tablist = screen.getByRole('tablist', { name: 'Pattern activity state' });
    expect(tablist.className).toContain('max-w-full');
    expect(tablist.className).toContain('overflow-x-auto');
    expect(tablist.parentElement?.className).toContain('w-full');
    expect(tablist.parentElement?.className).toContain('min-w-0');
    expect(tablist.parentElement?.className).not.toMatch(/(?:^|\s)w-auto(?:\s|$)/);

    unmount();
  });

  it('renders /kpi/failures/$id with untriaged null verdict, daily chart table, truncation banner, and 404/400 states', async () => {
    const { unmount } = await renderFullAppAt('/kpi/failures/sig-dialog-1');

    expect(
      await screen.findByRole('heading', { name: 'interactive_dialog selector timeout' }),
    ).toBeInTheDocument();
    expect(screen.getByText(/14 occurrences/)).toBeInTheDocument();
    expect(screen.getByText('Not triaged')).toBeInTheDocument();
    expect(
      screen.getByText('No AI triage verdict recorded for this signature yet.'),
    ).toBeInTheDocument();
    expect(
      screen.getByText('Showing top 100 of 120 affected tests in this window.'),
    ).toBeInTheDocument();
    expect(screen.getByText('View as table')).toBeInTheDocument();
    expect(
      screen.getByRole('link', { name: 'MM-T3205 Interactive dialog timeout' }),
    ).toHaveAttribute('href', '/kpi/tests/test-dialog-1');
    unmount();

    useKpiFailureDetailMock.mockReturnValue({
      data: undefined,
      isLoading: false,
      error: new ApiError(400, 'BAD_REQUEST', 'invalid signature id'),
      refetch: vi.fn(),
    });
    const badId = await renderFullAppAt('/kpi/failures/not-a-uuid');
    expect(
      await screen.findByRole('heading', { name: 'Invalid signature ID' }),
    ).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Back to failure patterns' })).toHaveAttribute(
      'href',
      '/kpi/failures',
    );
    badId.unmount();
  });

  it('renders empty states cleanly on /kpi/triage and /kpi/failures', async () => {
    useKpiTriageMock.mockReturnValue({
      data: makeTriageIndexFixture({
        sample_size: 0,
        conflicts: [],
        weekly_counts: [],
        page: { items: [], next_cursor: null, prev_cursor: null, has_next: false, total_count: 0 },
      }),
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });
    const emptyTriage = await renderFullAppAt('/kpi/triage');
    expect(
      await screen.findByText('No AI triage verdicts recorded in this window.'),
    ).toBeInTheDocument();
    expect(screen.getByText('No triage verdicts match these filters.')).toBeInTheDocument();
    emptyTriage.unmount();

    useKpiFailuresMock.mockReturnValue({
      data: makeFailuresIndexFixture({
        sample_size: 0,
        shared_root_causes: [],
        error_type_chips: [],
        page: { items: [], next_cursor: null, prev_cursor: null, has_next: false, total_count: 0 },
      }),
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });
    const emptyFailures = await renderFullAppAt('/kpi/failures');
    expect(
      await screen.findByText('No recurring failure patterns match these filters.'),
    ).toBeInTheDocument();
    expect(screen.queryByText('Likely shared root causes')).not.toBeInTheDocument();
    emptyFailures.unmount();
  });
});
