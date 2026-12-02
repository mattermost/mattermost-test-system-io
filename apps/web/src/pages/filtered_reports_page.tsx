import { useEffect, useMemo } from 'react';
import { useParams, Link, useNavigate, useSearch } from '@tanstack/react-router';
import { Loader2, Inbox } from 'lucide-react';
import { useGroupedReports, useBranchFilters } from '@/services/api';
import { GroupedRunsList, RepoGroupCard } from '@/components/repo_group_card';
import { Breadcrumb } from '@/components/breadcrumb';
import { isLiveHomeRun } from '@/components/report_summary';
import type { RepositoryGroup } from '@/types';
import { stripRefPrefix, encodeBranchPathSegment } from '@/lib/report_urls';

function short_branch(branch: string): string {
  return stripRefPrefix(branch);
}

function filterGroups(
  groups: RepositoryGroup[],
  repo?: string,
  branch?: string,
  commit?: string,
): RepositoryGroup[] {
  return groups
    .filter((group) => {
      if (repo && group.repository_name !== repo) return false;
      return true;
    })
    .map((group) => {
      const filtered_runs = group.runs.filter((entry) => {
        if (branch && short_branch(entry.branch) !== branch) return false;
        if (commit && !entry.commit.toLowerCase().startsWith(commit.toLowerCase())) return false;
        return true;
      });
      return { ...group, runs: filtered_runs };
    })
    .filter((group) => group.runs.length > 0);
}

export type FilteredReportsPageProps = {
  repo?: string;
  branch?: string;
  commit?: string;
};

export function FilteredReportsPage(props: FilteredReportsPageProps = {}) {
  const params = useParams({ strict: false }) as {
    repo?: string;
    branch?: string;
    commit?: string;
    param?: string;
  };
  const repoName = props.repo ?? params.repo ?? params.param;
  const branch = props.branch ?? params.branch;
  const commit = props.commit ?? params.commit;
  const isRepoScoped = !!repoName && !branch && !commit;
  // Repo or branch list pages use server-side filters + live/static split + paging.
  // Commit lists still client-filter (no commit query on /reports/grouped yet).
  const isBranchScoped = !!repoName && !!branch && !commit;
  const isPagedList = isRepoScoped || isBranchScoped;

  const navigate = useNavigate();
  const search = useSearch({ strict: false }) as {
    branch_filter?: string;
    page?: number | string;
  };
  const selectedBranchFilter = typeof search.branch_filter === 'string' ? search.branch_filter : '';
  const pageParam =
    typeof search.page === 'number' ? search.page : parseInt(String(search.page || '1'), 10);
  const page = Number.isNaN(pageParam) || pageParam < 1 ? 1 : pageParam;
  const limit = 50;

  const setBranchFilter = (branchFilter: string) => {
    void navigate({
      search: ((prev: Record<string, unknown>) => {
        const next = { ...prev };
        if (branchFilter) {
          next.branch_filter = branchFilter;
        } else {
          delete next.branch_filter;
        }
        delete next.page;
        return next;
      }) as never,
      replace: true,
      resetScroll: false,
    });
  };

  const setPage = (p: number) => {
    void navigate({
      search: ((prev: Record<string, unknown>) => {
        const next = { ...prev };
        if (p <= 1) {
          delete next.page;
        } else {
          next.page = p;
        }
        return next;
      }) as never,
      replace: true,
      resetScroll: false,
    });
  };

  const { data: branchFiltersData } = useBranchFilters(repoName || '', {
    enabled: isRepoScoped,
  });
  const branchOptions = branchFiltersData?.options ?? [];
  const soleBranchOption = branchOptions.length === 1 ? branchOptions[0] : null;
  const effectiveBranchFilter =
    selectedBranchFilter || (soleBranchOption ? soleBranchOption.value : '');

  useEffect(() => {
    if (isRepoScoped && soleBranchOption && !selectedBranchFilter) {
      setBranchFilter(soleBranchOption.value);
    }
  }, [isRepoScoped, soleBranchOption, selectedBranchFilter]);

  const pathBranchFilter = branch ? `branch:${short_branch(branch)}` : '';
  const groupedOptions = {
    repository: isPagedList ? repoName : undefined,
    branchFilter: isRepoScoped
      ? effectiveBranchFilter
      : isBranchScoped
        ? pathBranchFilter
        : undefined,
  };

  const { data: groupedData, isLoading, error } = useGroupedReports(page, limit, groupedOptions);

  const { data: liveSourceData } = useGroupedReports(1, limit, {
    enabled: isPagedList && page > 1,
    ...groupedOptions,
  });

  const filteredGroups = useMemo(() => {
    if (!groupedData) return [];
    if (isPagedList) return groupedData.groups;
    return filterGroups(groupedData.groups, repoName, branch, commit);
  }, [groupedData, isPagedList, repoName, branch, commit]);

  const effectiveLiveSource = page === 1 ? groupedData : liveSourceData;
  const liveRuns = useMemo(() => {
    if (!isPagedList || !effectiveLiveSource) return [];
    return effectiveLiveSource.groups
      .flatMap((g) => g.runs)
      .filter(isLiveHomeRun)
      .sort((a, b) => (a.created_at < b.created_at ? 1 : a.created_at > b.created_at ? -1 : 0));
  }, [isPagedList, effectiveLiveSource]);

  const breadcrumbItems: { label: string; to?: string }[] = [{ label: 'Reports', to: '/reports' }];
  if (repoName) {
    if (branch || commit) {
      breadcrumbItems.push({ label: repoName, to: `/reports/${repoName}` });
    } else {
      breadcrumbItems.push({ label: repoName });
    }
  }
  if (branch) {
    if (commit) {
      breadcrumbItems.push({
        label: branch,
        to: `/reports/${repoName}/${encodeURIComponent(encodeBranchPathSegment(branch))}`,
      });
    } else {
      breadcrumbItems.push({ label: branch });
    }
  }
  if (commit) {
    breadcrumbItems.push({ label: commit });
  }

  const repoRuns = filteredGroups.flatMap((g) => g.runs);
  const staticRuns = isPagedList
    ? repoRuns
        .filter((r) => !isLiveHomeRun(r))
        .sort((a, b) => (a.created_at < b.created_at ? 1 : a.created_at > b.created_at ? -1 : 0))
    : [];
  const total = isPagedList ? (groupedData?.total ?? repoRuns.length) : 0;

  return (
    <div>
      <h1 className="visually-hidden">Reports</h1>
      <div className={isPagedList ? undefined : 'mb-6'}>
        <Breadcrumb items={breadcrumbItems} />
      </div>

      {isRepoScoped && (
        <section className="mb-6 mt-6" aria-label="Report filters">
          <div className="flex flex-wrap items-center gap-3">
            <select
              aria-label="Filter by branch or pull request"
              value={effectiveBranchFilter}
              onChange={(e) => setBranchFilter(e.target.value)}
              className="w-64 max-w-full cursor-pointer px-3 py-1.5 text-sm border border-gray-200 rounded-md bg-white dark:bg-gray-800 dark:border-gray-700 dark:text-gray-200 focus:outline-none focus:ring-1 focus:ring-blue-500"
            >
              {branchOptions.length !== 1 && <option value="">All branches</option>}
              {branchOptions.map((opt) => (
                <option key={opt.value} value={opt.value}>
                  {opt.label}
                </option>
              ))}
            </select>
          </div>
        </section>
      )}

      {isLoading && (
        <div className="flex items-center justify-center py-12">
          <Loader2 className="h-8 w-8 animate-spin text-gray-400" />
        </div>
      )}

      {error && (
        <div className="rounded-lg border border-red-200 bg-red-50 p-4 text-sm text-red-700 dark:border-red-800 dark:bg-red-950/30 dark:text-red-400">
          Failed to load reports: {error instanceof Error ? error.message : 'Unknown error'}
        </div>
      )}

      {isPagedList && !isLoading && !error && liveRuns.length === 0 && staticRuns.length === 0 && (
        <div className="flex flex-col items-center justify-center py-12 text-gray-400 dark:text-gray-500">
          <Inbox className="h-12 w-12 mb-3" />
          <p className="text-sm">No matching reports</p>
          <p className="text-xs mt-1">
            No reports match the current filters.{' '}
            <Link to="/reports" className="text-blue-600 hover:underline dark:text-blue-400">
              View all reports
            </Link>
          </p>
        </div>
      )}

      {isPagedList && !isLoading && !error && (liveRuns.length > 0 || staticRuns.length > 0) && (
        <GroupedRunsList
          liveRuns={liveRuns}
          staticRuns={staticRuns}
          page={page}
          limit={limit}
          total={total}
          onPageChange={setPage}
          className={isBranchScoped ? 'mt-6' : undefined}
        />
      )}

      {!isPagedList && groupedData && filteredGroups.length === 0 && !isLoading && (
        <div className="flex flex-col items-center justify-center py-12 text-gray-400 dark:text-gray-500">
          <Inbox className="h-12 w-12 mb-3" />
          <p className="text-sm">No matching reports</p>
          <p className="text-xs mt-1">
            No reports match the current filters.{' '}
            <Link to="/reports" className="text-blue-600 hover:underline dark:text-blue-400">
              View all reports
            </Link>
          </p>
        </div>
      )}

      {!isPagedList && filteredGroups.length > 0 && (
        <div className="space-y-4">
          {filteredGroups.map((group) => (
            <RepoGroupCard key={group.repository_name} group={group} />
          ))}
        </div>
      )}
    </div>
  );
}
