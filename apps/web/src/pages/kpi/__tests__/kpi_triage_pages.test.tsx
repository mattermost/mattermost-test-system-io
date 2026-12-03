import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import type * as React from 'react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { KpiTriageGroupDetail, KpiTriageIndexResponse } from '@/schemas/kpi';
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

const useKpiTriageMock = vi.fn();
const useKpiTriageDetailMock = vi.fn();

vi.mock('@/services/kpi', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/services/kpi')>();
  return {
    ...actual,
    useKpiOverview: () => ({ data: undefined, isLoading: false, error: null, refetch: vi.fn() }),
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

function makeTriageFixture(overrides?: Partial<KpiTriageIndexResponse>): KpiTriageIndexResponse {
  const unblockedRow = {
    id: 'v-1',
    report_group_id: 'rg-1',
    has_workflow_summary: true,
    repository: 'mattermost/mattermost',
    pr_number: 40217,
    lane: 'upgrade-from-release-12.0',
    commit_sha: '8ef4397abc',
    test_title: 'upgrade path renders sidebar',
    signature_id: 'sig-1',
    error_class: 'TimeoutError',
    error_message: 'Timed out waiting for sidebar',
    label: 'flaky_test',
    outcome: 'unblocked',
    decided_by: 'rules+ai',
    rule: 'R-04',
    confidence: 0.92,
    model: 'claude-3-7',
    summary: 'Known transient startup race.',
    triage_url: 'https://github.com/mattermost/mattermost/actions/runs/9001',
    run_url: '/reports/mattermost/pr-40217/8ef4397/upgrade-from-release-12.0?gh_run_id=9001',
    reused: false,
    needs_review: true,
    is_conflict: true,
    created_at: '2026-11-28T09:00:00Z',
  };

  const blockedRow = {
    ...unblockedRow,
    id: 'v-2',
    report_group_id: 'rg-2',
    lane: 'upgrade-from-release-12.1',
    outcome: 'blocked',
    decided_by: 'ai',
    rule: '',
    confidence: 0.88,
    needs_review: false,
    is_conflict: false,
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
      sort: '',
      window_days: 30,
      from: '2026-11-01T00:00:00Z',
      to: '2026-12-01T09:42:00Z',
    },
    sample_size: 2,
    verdict_filter: 'all',
    notices: [],
    summary: {
      total_verdicts: 2,
      triaged_prs: 1,
      unblocked_count: 1,
      blocked_count: 1,
      needs_review_count: 1,
      conflict_count: 1,
      reused_count: 0,
      reuse_rate: 0,
      total_ai_cost_usd: 0.05,
      overturn_rate: {
        tracked: false,
        label: 'Not tracked yet',
        description: 'Requires post-merge rerun attribution.',
      },
    },
    conflicts: [
      {
        repository: 'mattermost/mattermost',
        gh_pr_number: 40217,
        signature_id: 'sig-1',
        signature_summary: 'Timed out waiting for sidebar',
        unblocked: [unblockedRow],
        blocked: [blockedRow],
      },
    ],
    weekly_counts: [
      {
        week_start: '2026-11-23',
        bucket_label: 'Nov 23',
        is_partial: false,
        unblocked: 1,
        blocked: 1,
        other: 0,
        total: 2,
      },
    ],
    confidence_distribution: { below_70: 0, mid_70_85: 0, above_85: 2, unscored: 0 },
    unblock_reasons: [{ reason: 'R-04', count: 1 }],
    block_reasons: [{ reason: 'ai', count: 1 }],
    page: {
      items: [unblockedRow, blockedRow],
      total_count: 2,
      has_next: true,
      next_cursor: 'stale-cursor',
      prev_cursor: null,
    },
    ...overrides,
  };
}

function makeTriageDetailFixture(overrides?: Partial<KpiTriageGroupDetail>): KpiTriageGroupDetail {
  return {
    computed_at: '2026-12-01T09:42:00Z',
    report_group_id: 'rg-1',
    repository: 'mattermost/mattermost',
    branch: 'pr-40217',
    commit_sha: '8ef4397abc',
    lane: 'upgrade-from-release-12.0',
    framework: 'playwright',
    stage: 'pr',
    status: 'failed',
    gh_run_id: '9001',
    gh_run_attempt: '1',
    pr_number: 40217,
    triage_summary: '## AI Decision\n\nAI calls: 1 ($0.0062)',
    run_url: '/reports/mattermost/pr-40217/8ef4397/upgrade-from-release-12.0?gh_run_id=9001',
    triage_url: 'https://github.com/mattermost/mattermost/actions/runs/9001',
    ai_cost_usd: 0.0062,
    created_at: '2026-11-20T09:00:00Z',
    verdicts: [
      {
        id: 'v-1',
        report_group_id: 'rg-1',
        has_workflow_summary: true,
        repository: 'mattermost/mattermost',
        pr_number: 40217,
        lane: 'upgrade-from-release-12.0',
        commit_sha: '8ef4397abc',
        test_title: 'upgrade path renders sidebar',
        signature_id: 'sig-1',
        error_class: 'TimeoutError',
        error_message: 'Timed out waiting for sidebar',
        label: 'flaky_test',
        outcome: 'blocked',
        decided_by: 'rules+ai',
        rule: 'R-04',
        confidence: 0.92,
        model: 'claude-3-7',
        summary: 'Real prod failure signature triaged during replay verification.',
        triage_url: 'https://github.com/mattermost/mattermost/actions/runs/9001',
        run_url: '/reports/mattermost/pr-40217/8ef4397/upgrade-from-release-12.0?gh_run_id=9001',
        reused: false,
        needs_review: true,
        is_conflict: true,
        created_at: '2026-11-28T09:00:00Z',
      },
    ],
    ...overrides,
  };
}

describe('KPI Triage QA fixes (R1-R4, C5, D6-D7, E2-E3, E6-E7, E13, F2, F5)', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    useKpiTriageMock.mockReturnValue({
      data: makeTriageFixture(),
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
  });

  it('fixes R1, R3, R4, C5, D6, E2, E3, E13, F2 on /kpi/triage', async () => {
    const { router, unmount } = await renderFullAppAt(
      '/kpi/triage?repo=mattermost%2Fmattermost&lane=upgrade-from-release-12.0',
    );

    expect(await screen.findByRole('heading', { name: 'AI triage' })).toBeInTheDocument();

    // R1: No "KPIs" breadcrumb
    expect(screen.queryByRole('navigation', { name: 'Breadcrumb' })).not.toBeInTheDocument();

    // R3: "Filter to needs review" button is completely removed
    expect(
      screen.queryByRole('button', { name: /Filter to needs review/i }),
    ).not.toBeInTheDocument();

    // Section G: Conflict callout intact
    expect(screen.getByText('Same failure, opposite verdicts')).toBeInTheDocument();

    // D6: No repo/platform/lane filter controls; honors URL params & shows Clear scope
    expect(screen.queryByRole('group', { name: 'Repository filter' })).not.toBeInTheDocument();
    expect(screen.queryByLabelText('Filter by platform')).not.toBeInTheDocument();
    expect(screen.queryByLabelText('Filter by lane')).not.toBeInTheDocument();
    expect(
      screen.getByText(/Scoped to: Web & Server · upgrade-from-release-12.0/),
    ).toBeInTheDocument();
    expect(useKpiTriageMock).toHaveBeenCalledWith(
      expect.objectContaining({
        repo: 'mattermost/mattermost',
        lane: 'upgrade-from-release-12.0',
      }),
    );

    // E2: Consistent AI cost across Verdicts tile and Confidence card (no contradictory "not recorded")
    expect(screen.getByText(/\$0\.05 AI cost/)).toBeInTheDocument();
    expect(screen.getByText(/Total AI call cost: \$0\.05 across 2 verdicts\./)).toBeInTheDocument();
    expect(
      screen.queryByText('AI call cost is not recorded in this dataset.'),
    ).not.toBeInTheDocument();

    // E3: Confidence bucket no longer conflates "Below 70%" with "needs review"
    expect(screen.getByText('Low confidence (< 70%)')).toBeInTheDocument();
    expect(screen.queryByText('Below 70% · needs review')).not.toBeInTheDocument();

    // E13 & F2: Singular grammar, no "0 reused (0%)", human-readable reasons & source
    expect(screen.getByText('1 needs review')).toBeInTheDocument();
    expect(screen.queryByText(/0 reused/i)).not.toBeInTheDocument();
    expect(screen.getByText('Rule R-04 (1)')).toBeInTheDocument();
    expect(screen.getByText('AI (1)')).toBeInTheDocument();

    // R4: Verdict row needing review has ONE status badge ("Needs review"), not competing badges
    const table = screen.getByRole('table', { name: 'AI triage verdicts' });
    const rows = within(table).getAllByRole('row');
    const firstDataRow = rows[1];
    expect(firstDataRow).toBeDefined();
    if (!firstDataRow) throw new Error('Expected first data row');
    expect(within(firstDataRow).getByText('Needs review')).toBeInTheDocument();
    expect(within(firstDataRow).queryByText('Unblocked')).not.toBeInTheDocument();
    expect(
      within(firstDataRow).getByText('Unblocked · Rule R-04 + AI · 92% confidence'),
    ).toBeInTheDocument();

    // C5: Previous disabled on page 1 AND Next disabled when all 2 of 2 items are shown
    expect(screen.getByRole('button', { name: 'Previous page' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Next page' })).toBeDisabled();

    // Clear scope clears URL params
    fireEvent.click(screen.getByRole('button', { name: 'Clear scope' }));
    await waitFor(() => {
      expect(router.state.location.search).not.toHaveProperty('repo');
      expect(router.state.location.search).not.toHaveProperty('lane');
    });

    unmount();
  });

  it('fixes D7 and E6 on /kpi/triage?repo=mattermost/desktop with 0 verdicts', async () => {
    useKpiTriageMock.mockReturnValue({
      data: makeTriageFixture({
        sample_size: 0,
        summary: {
          total_verdicts: 0,
          triaged_prs: 0,
          unblocked_count: 0,
          blocked_count: 0,
          needs_review_count: 0,
          conflict_count: 0,
          reused_count: 0,
          reuse_rate: 0,
          total_ai_cost_usd: null,
          overturn_rate: {
            tracked: false,
            label: 'Not tracked yet',
            description: 'Requires post-merge rerun attribution.',
          },
        },
        conflicts: [],
        weekly_counts: [],
        confidence_distribution: { below_70: 0, mid_70_85: 0, above_85: 0, unscored: 0 },
        unblock_reasons: [],
        block_reasons: [],
        page: {
          items: [],
          total_count: 0,
          has_next: false,
          next_cursor: null,
          prev_cursor: null,
        },
      }),
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });

    const { unmount } = await renderFullAppAt('/kpi/triage?repo=mattermost%2Fdesktop');

    // D7 & V4: Accurate untracked card instead of "No data yet" or empty dashboard widgets
    expect(await screen.findByTestId('data-freshness')).toHaveTextContent(
      'AI triage is not tracked for Desktop',
    );
    expect(screen.queryByText(/No data yet/i)).not.toBeInTheDocument();
    expect(screen.queryByText('Verdicts per week')).not.toBeInTheDocument();
    expect(screen.queryByText('All verdicts')).not.toBeInTheDocument();
    expect(screen.queryByRole('table', { name: 'AI triage verdicts' })).not.toBeInTheDocument();
    expect(screen.getByRole('link', { name: /View Web & Server triage/i })).toBeInTheDocument();

    unmount();
  });

  it('renders — instead of 0% for a tracked repo with 0 verdicts in the window (E6)', async () => {
    useKpiTriageMock.mockReturnValue({
      data: makeTriageFixture({
        sample_size: 0,
        summary: {
          total_verdicts: 0,
          triaged_prs: 0,
          unblocked_count: 0,
          blocked_count: 0,
          needs_review_count: 0,
          conflict_count: 0,
          reused_count: 0,
          reuse_rate: 0,
          total_ai_cost_usd: null,
          overturn_rate: {
            tracked: false,
            label: 'Not tracked yet',
            description: 'Requires post-merge rerun attribution.',
          },
        },
        conflicts: [],
        weekly_counts: [],
        confidence_distribution: { below_70: 0, mid_70_85: 0, above_85: 0, unscored: 0 },
        unblock_reasons: [],
        block_reasons: [],
        page: {
          items: [],
          total_count: 0,
          has_next: false,
          next_cursor: null,
          prev_cursor: null,
        },
      }),
      isLoading: false,
      error: null,
      refetch: vi.fn(),
    });

    const { unmount } = await renderFullAppAt('/kpi/triage?repo=mattermost%2Fmattermost');
    expect(await screen.findByRole('heading', { name: 'All verdicts' })).toBeInTheDocument();
    expect(screen.queryByText('0%')).not.toBeInTheDocument();
    expect(screen.queryByText('(0%)')).not.toBeInTheDocument();
    expect(screen.getAllByText('—').length).toBeGreaterThanOrEqual(3);
    unmount();
  });

  it('fixes R1, F5, R4, E2, E7, F2 on /kpi/triage/$id', async () => {
    const { unmount } = await renderFullAppAt('/kpi/triage/rg-1');

    expect(
      await screen.findByRole('heading', { name: 'upgrade-from-release-12.0' }),
    ).toBeInTheDocument();

    // R1 & F5: Breadcrumb has no "KPIs" and does not repeat "AI triage"
    const breadcrumb = screen.getByRole('navigation', { name: 'Breadcrumb' });
    expect(breadcrumb).not.toHaveTextContent('KPIs');
    expect(breadcrumb).not.toHaveTextContent('AI triage');
    expect(breadcrumb).toHaveTextContent('All verdicts');

    // E2: Exact sub-cent AI cost formatting matches summary ($0.0062, not $0.01)
    expect(screen.getByText(/\$0\.0062 AI cost/)).toBeInTheDocument();
    expect(screen.queryByText(/\$0\.01 AI cost/)).not.toBeInTheDocument();

    // E7: Header "Recorded <age>" matches verdict row timestamp age (both from 2026-11-28, not 2026-11-20)
    const table = screen.getByRole('table', { name: 'Recorded verdicts for this triage group' });
    const dataRow = within(table).getAllByRole('row')[1];
    expect(dataRow).toBeDefined();
    if (!dataRow) throw new Error('Expected verdict detail row');
    const rowAgeText = within(dataRow).getAllByRole('cell')[3]?.textContent?.trim() ?? '';
    expect(rowAgeText).not.toBe('');
    expect(screen.getByText(`Recorded ${rowAgeText}`)).toBeInTheDocument();

    // R4 & F2: Single status badge ("Needs review"), human-readable source, replay boilerplate suppressed
    expect(within(dataRow).getByText('Needs review')).toBeInTheDocument();
    expect(within(dataRow).queryByText('Blocked')).not.toBeInTheDocument();
    expect(
      within(dataRow).getByText(/Blocked · flaky_test · Rule R-04 \+ AI · 92% confidence/),
    ).toBeInTheDocument();
    expect(
      screen.queryByText(/Real prod failure signature triaged during replay verification/i),
    ).not.toBeInTheDocument();

    unmount();
  });
});
