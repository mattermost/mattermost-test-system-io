import { fireEvent, screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { FilteredReportsPage } from '@/pages/filtered_reports_page';
import { HomePage } from '@/pages/home_page';
import { reportsSearchSchema, parseSearchWithNotices } from '@/schemas/search_params';
import { renderWithTestRouter } from '@/test_utils/router';

const useGroupedReportsMock = vi.fn();
const useIndividualReportsMock = vi.fn();
const useReportRepositoriesMock = vi.fn();
const useBranchFiltersMock = vi.fn();

vi.mock('@/services/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/services/api')>();
  return {
    ...actual,
    useGroupedReports: (...args: unknown[]) => useGroupedReportsMock(...args),
    useIndividualReports: (...args: unknown[]) => useIndividualReportsMock(...args),
    useReportRepositories: (...args: unknown[]) => useReportRepositoriesMock(...args),
    useBranchFilters: (...args: unknown[]) => useBranchFiltersMock(...args),
  };
});

describe('HomePage /reports event, status, and cause filters', () => {
  beforeEach(() => {
    useGroupedReportsMock.mockReset();
    useIndividualReportsMock.mockReset();
    useReportRepositoriesMock.mockReset();
    useBranchFiltersMock.mockReset();

    useReportRepositoriesMock.mockReturnValue({ data: { repositories: [] } });
    useBranchFiltersMock.mockReturnValue({ data: { options: [] } });
    useIndividualReportsMock.mockReturnValue({ data: undefined, isLoading: false, error: null });
    useGroupedReportsMock.mockReturnValue({
      data: {
        total: 0,
        limit: 50,
        offset: 0,
        notices: ['Cause filter applies to PR runs'],
        groups: [],
      },
      isLoading: false,
      error: null,
    });
  });

  it('forwards event, status, and cause filters from URL and renders server notices', async () => {
    await renderWithTestRouter(<HomePage />, {
      initialEntry: '/?event=pr&status=failed&cause=flaky_rerun',
      routePath: '/',
      validateSearch: (raw) => parseSearchWithNotices(raw, reportsSearchSchema).search,
    });

    expect(useGroupedReportsMock).toHaveBeenCalledWith(1, 50, {
      enabled: true,
      repository: '',
      branchFilter: '',
      event: 'pr',
      status: 'failed',
      cause: 'flaky_rerun',
    });
    expect(screen.getByText('Cause filter applies to PR runs')).toBeInTheDocument();

    fireEvent.change(screen.getByLabelText('Filter by status'), { target: { value: 'passed' } });
    await waitFor(() => {
      expect(useGroupedReportsMock).toHaveBeenCalledWith(1, 50, {
        enabled: true,
        repository: '',
        branchFilter: '',
        event: 'pr',
        status: 'passed',
        cause: 'flaky_rerun',
      });
      expect(useGroupedReportsMock).toHaveBeenLastCalledWith(1, 50, {
        enabled: false,
        repository: '',
        branchFilter: '',
        event: 'pr',
        status: 'passed',
        cause: 'flaky_rerun',
      });
    });

    fireEvent.click(screen.getByRole('button', { name: 'Clear filters' }));
    await waitFor(() => {
      expect(useGroupedReportsMock).toHaveBeenCalledWith(1, 50, {
        enabled: true,
        repository: '',
        branchFilter: '',
        event: '',
        status: '',
        cause: '',
      });
      expect(useGroupedReportsMock).toHaveBeenLastCalledWith(1, 50, {
        enabled: false,
        repository: '',
        branchFilter: '',
        event: '',
        status: '',
        cause: '',
      });
    });
  });

  it('shows inline fallback notice when URL carries invalid filter values', async () => {
    await renderWithTestRouter(<HomePage />, {
      initialEntry: '/?event=bogus&page=-5',
      routePath: '/',
      validateSearch: (raw) => parseSearchWithNotices(raw, reportsSearchSchema).search,
    });

    expect(screen.getByText(/Invalid URL parameter "event=bogus"/)).toBeInTheDocument();
    expect(screen.getByText(/Invalid URL parameter "page=-5"/)).toBeInTheDocument();
  });

  it('forwards lane filter from URL, displays clearable chip, and clears it', async () => {
    await renderWithTestRouter(<HomePage />, {
      initialEntry: '/?repository=mattermost%2Fmattermost&event=main&lane=desktop-main',
      routePath: '/',
      validateSearch: (raw) => parseSearchWithNotices(raw, reportsSearchSchema).search,
    });

    expect(useGroupedReportsMock).toHaveBeenCalledWith(1, 50, {
      enabled: true,
      repository: 'mattermost/mattermost',
      branchFilter: '',
      event: 'main',
      status: '',
      cause: '',
      lane: 'desktop-main',
    });

    const clearLaneBtn = screen.getByRole('button', {
      name: /Clear lane filter desktop-main/i,
    });
    expect(clearLaneBtn).toBeInTheDocument();
    fireEvent.click(clearLaneBtn);

    await waitFor(() => {
      expect(useGroupedReportsMock).toHaveBeenCalledWith(1, 50, {
        enabled: true,
        repository: 'mattermost/mattermost',
        branchFilter: '',
        event: 'main',
        status: '',
        cause: '',
      });
      expect(useGroupedReportsMock).toHaveBeenLastCalledWith(1, 50, {
        enabled: false,
        repository: 'mattermost/mattermost',
        branchFilter: '',
        event: 'main',
        status: '',
        cause: '',
      });
    });
  });

  it('ignores overlong lane even without route validateSearch, rendering notice without chip or API lane', async () => {
    const longLane = 'a'.repeat(257);
    await renderWithTestRouter(<HomePage />, {
      initialEntry: `/?repository=mattermost%2Fmattermost&event=main&lane=${longLane}`,
      routePath: '/',
    });

    expect(screen.getByText(/Invalid URL parameter "lane=/)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /Clear lane filter/i })).not.toBeInTheDocument();
    expect(useGroupedReportsMock).toHaveBeenCalledWith(1, 50, {
      enabled: true,
      repository: 'mattermost/mattermost',
      branchFilter: '',
      event: 'main',
      status: '',
      cause: '',
    });
  });

  it('ignores NUL-byte lane even without route validateSearch, rendering notice without chip or API lane', async () => {
    await renderWithTestRouter(<HomePage />, {
      initialEntry: '/?repository=mattermost%2Fmattermost&event=main&lane=foo%00bar',
      routePath: '/',
    });

    expect(screen.getByText(/Invalid URL parameter "lane=/)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /Clear lane filter/i })).not.toBeInTheDocument();
    expect(useGroupedReportsMock).toHaveBeenCalledWith(1, 50, {
      enabled: true,
      repository: 'mattermost/mattermost',
      branchFilter: '',
      event: 'main',
      status: '',
      cause: '',
    });
  });

  it('clears lane when switching repository', async () => {
    useReportRepositoriesMock.mockReturnValue({
      data: {
        repositories: [
          { repository: 'mattermost/mattermost', repository_name: 'mattermost' },
          { repository: 'mattermost/desktop', repository_name: 'desktop' },
        ],
      },
    });
    await renderWithTestRouter(<HomePage />, {
      initialEntry: '/?repository=mattermost%2Fdesktop&event=main&lane=desktop-main',
      routePath: '/',
      validateSearch: (raw) => parseSearchWithNotices(raw, reportsSearchSchema).search,
    });

    fireEvent.change(screen.getByLabelText('Filter by repository'), {
      target: { value: 'mattermost/mattermost' },
    });

    await waitFor(() => {
      expect(screen.queryByRole('button', { name: /Clear lane filter/i })).not.toBeInTheDocument();
      expect(useGroupedReportsMock).toHaveBeenCalledWith(1, 50, {
        enabled: true,
        repository: 'mattermost/mattermost',
        branchFilter: '',
        event: 'main',
        status: '',
        cause: '',
      });
    });
  });

  it('gates FilteredReportsPage live query on page > 1 and renders GroupedRunsList with PaginationBar', async () => {
    const sampleRun = {
      report_id: 'r-1',
      name: 'desktop-main',
      branch: 'main',
      commit: 'abc1234567890',
      short_sha: 'abc1234',
      status: 'in_progress',
      created_at: new Date().toISOString(),
      last_upload_at: new Date().toISOString(),
      url_path: '/reports/desktop/main/abc1234/desktop-main',
    };
    const completedRun = {
      ...sampleRun,
      report_id: 'r-2',
      status: 'complete',
      created_at: '2026-01-01T00:00:00Z',
      last_upload_at: '2026-01-01T00:05:00Z',
    };

    useGroupedReportsMock.mockImplementation((page: number) => ({
      data: {
        total: 120,
        limit: 50,
        offset: (page - 1) * 50,
        groups: [
          {
            repository: 'mattermost/desktop',
            repository_name: 'desktop',
            latest_run_at: sampleRun.created_at,
            runs: page === 1 ? [sampleRun, completedRun] : [completedRun],
          },
        ],
      },
      isLoading: false,
      error: null,
    }));

    const first = await renderWithTestRouter(<FilteredReportsPage repo="desktop" />, {
      initialEntry: '/reports/desktop',
      routePath: '/reports/$repo',
    });

    expect(useGroupedReportsMock).toHaveBeenCalledWith(1, 50, {
      repository: 'desktop',
      branchFilter: '',
    });
    expect(useGroupedReportsMock).toHaveBeenLastCalledWith(1, 50, {
      enabled: false,
      repository: 'desktop',
      branchFilter: '',
    });
    expect(screen.getByText('In progress')).toBeInTheDocument();
    expect(screen.getByText('Showing 1 to 50 of 120 report groups')).toBeInTheDocument();
    first.unmount();

    useGroupedReportsMock.mockClear();

    await renderWithTestRouter(<FilteredReportsPage repo="desktop" />, {
      initialEntry: '/reports/desktop?page=2',
      routePath: '/reports/$repo',
    });

    expect(useGroupedReportsMock).toHaveBeenCalledWith(2, 50, {
      repository: 'desktop',
      branchFilter: '',
    });
    expect(useGroupedReportsMock).toHaveBeenLastCalledWith(1, 50, {
      enabled: true,
      repository: 'desktop',
      branchFilter: '',
    });
    expect(screen.getByText('Showing 51 to 100 of 120 report groups')).toBeInTheDocument();
  });

  it('forwards window and settled params from KPI false-red links to useGroupedReports', async () => {
    await renderWithTestRouter(<HomePage />, {
      initialEntry: '/?event=pr&status=failed&repository=mattermost%2Fdesktop&window=30d&settled=1',
      routePath: '/',
      validateSearch: (raw) => parseSearchWithNotices(raw, reportsSearchSchema).search,
    });

    expect(useGroupedReportsMock).toHaveBeenCalledWith(1, 50, {
      enabled: true,
      repository: 'mattermost/desktop',
      branchFilter: '',
      event: 'pr',
      status: 'failed',
      cause: '',
      window: '30d',
      settled: '1',
    });
  });

  it('keeps the empty All branches option when event=pr disables sole-branch auto-selection', async () => {
    useReportRepositoriesMock.mockReturnValue({
      data: {
        repositories: [{ repository: 'mattermost/desktop', repository_name: 'desktop' }],
      },
    });
    useBranchFiltersMock.mockReturnValue({
      data: { options: [{ value: 'main', label: 'main' }] },
    });

    await renderWithTestRouter(<HomePage />, {
      initialEntry: '/?repository=mattermost%2Fdesktop&event=pr',
      routePath: '/',
      validateSearch: (raw) => parseSearchWithNotices(raw, reportsSearchSchema).search,
    });

    const branchSelect = screen.getByLabelText('Filter by branch or pull request');
    expect(branchSelect).toHaveValue('');
    expect(screen.getByRole('option', { name: 'All branches' })).toBeInTheDocument();
  });

  it('hides grouped-only filters (event, status, cause, lane chip) in individual view', async () => {
    await renderWithTestRouter(<HomePage />, {
      initialEntry:
        '/?individual=1&view=individual&event=pr&status=failed&cause=flaky_rerun&lane=desktop-main',
      routePath: '/',
      validateSearch: (raw) => parseSearchWithNotices(raw, reportsSearchSchema).search,
    });

    expect(screen.getByLabelText('Filter by repository')).toBeInTheDocument();
    expect(screen.getByLabelText('Filter by branch or pull request')).toBeInTheDocument();
    expect(screen.queryByLabelText('Filter by event')).not.toBeInTheDocument();
    expect(screen.queryByLabelText('Filter by status')).not.toBeInTheDocument();
    expect(screen.queryByLabelText('Filter by cause')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /Clear lane filter/i })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Clear filters' })).not.toBeInTheDocument();
  });
});
