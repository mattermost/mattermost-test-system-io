import * as React from 'react';
import { Link } from '@tanstack/react-router';
import type { ColumnDef } from '@tanstack/react-table';
import { ArrowRight, Search } from 'lucide-react';
import type { components } from '@/types/kpi.generated';
import {
  pickPersistentKpiFilters,
  type FlakySearch,
  type KpiWindow,
} from '@/schemas/search_params';
import { useKpiFlaky, useKpiOverview } from '@/services/kpi';
import { CursorPaginationBar, useCursorPagination } from '@/components/kpi/cursor_pagination_bar';
import { DataFreshness } from '@/components/kpi/data_freshness';
import {
  DEFAULT_KPI_REPOS,
  DEFAULT_KPI_WINDOWS,
  FilterToolbar,
} from '@/components/kpi/filter_toolbar';
import { GradePill } from '@/components/kpi/grade_pill';
import { KpiDataTable, LIST_EMPTY_RESERVED_HEIGHT } from '@/components/kpi/kpi_data_table';
import { LaneList } from '@/components/kpi/lane_list';
import { LazyTrendChart } from '@/components/kpi/lazy_trend_chart';
import { NoticeBanner } from '@/components/kpi/notice_banner';
import { PanelBoundary } from '@/components/kpi/panel_boundary';
import { Badge } from '@/components/ui/badge';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Skeleton } from '@/components/ui/skeleton';
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs';
import {
  buildFlakyWeeklyChartModel,
  formatFlakeRateBar,
  formatFlakyRowStateBadge,
  formatGradeDisplayValue,
  formatRelativeAge,
  formatTargetThresholdText,
  formatWindowLabel,
  getDirectionTone,
  KPI_DIRECTION_TEXT_CLASSES,
  matchesRepoSlug,
  mergeKpiRepoOptions,
  mergeUniqueFilterStrings,
} from '@/lib/kpi_bar';
import { formatRepoDisplayName, shortSHA, splitPathAndSearch } from '@/lib/report_urls';
import { kpiListOrigin, useKpiFilterNavigation } from '@/pages/kpi/kpi_layout';
import { cn } from '@/lib/utils';

type FlakyTestRow = components['schemas']['KPIFlakyTestRow'];

const FLAKY_SORT_OPTIONS: ReadonlyArray<{
  value: NonNullable<FlakySearch['sort']>;
  label: string;
}> = [
  { value: 'impact_desc', label: 'Impact (most CI time wasted)' },
  { value: 'flake_rate_desc', label: 'Flake rate' },
  { value: 'last_flaky_desc', label: 'Most recently flaky' },
  { value: 'name_asc', label: 'Test A–Z' },
  { value: 'flaky_commits_desc', label: 'Flaky commits' },
  { value: 'total_runs_desc', label: 'CI runs' },
];

const FLAKY_SUMMARY_SKELETON = (
  <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4">
    {[0, 1, 2, 3].map((idx) => (
      <Card key={idx}>
        <CardContent className="min-h-[136px] space-y-2.5 p-5">
          <Skeleton className="h-4 w-28" />
          <Skeleton className="h-9 w-20" />
          <Skeleton className="h-3.5 w-40" />
        </CardContent>
      </Card>
    ))}
  </div>
);

const FLAKY_CHART_SKELETON = (
  <Card>
    <CardContent className="min-h-[340px] space-y-3 p-6">
      <Skeleton className="h-5 w-52" />
      <Skeleton className="h-4 w-72" />
      <Skeleton className="h-60 w-full" />
    </CardContent>
  </Card>
);

const FLAKY_TABLE_SKELETON = (
  <Card>
    <CardContent className="min-h-[520px] space-y-4 p-6">
      <Skeleton className="h-5 w-44" />
      <Skeleton className="h-9 w-full" />
      <Skeleton className="h-80 w-full" />
    </CardContent>
  </Card>
);

export default function KpiFlakyPage() {
  const { search, updateFilters, setCursor } = useKpiFilterNavigation();
  const flakySearch = search as FlakySearch;

  const activeWindow = flakySearch.window ?? '30d';
  const activeRepo = flakySearch.repo ?? '';
  const activeState = flakySearch.state ?? 'all';
  const activeSort = flakySearch.sort ?? 'impact_desc';
  const activeLimit = flakySearch.limit ?? 25;
  const activeQuery = flakySearch.q ?? '';
  const persistentFilters = pickPersistentKpiFilters(flakySearch);

  const searchInputId = React.useId();
  const sortSelectId = React.useId();
  const [searchDraft, setSearchDraft] = React.useState(activeQuery);
  const lastPushedQueryRef = React.useRef(activeQuery);

  React.useEffect(() => {
    if (activeQuery !== lastPushedQueryRef.current) {
      lastPushedQueryRef.current = activeQuery;
      setSearchDraft(activeQuery);
    }
  }, [activeQuery]);

  React.useEffect(() => {
    const trimmed = searchDraft.trim();
    if (trimmed === activeQuery) return;
    const handle = window.setTimeout(() => {
      lastPushedQueryRef.current = trimmed;
      updateFilters({ q: trimmed || undefined });
    }, 250);
    return () => window.clearTimeout(handle);
  }, [activeQuery, searchDraft, updateFilters]);

  const { data, isLoading, error, refetch } = useKpiFlaky({
    ...flakySearch,
    window: activeWindow,
    state: activeState,
    sort: activeSort,
    limit: activeLimit,
  });

  const { data: overviewData } = useKpiOverview({
    window: activeWindow,
    repo: activeRepo || undefined,
    platform: flakySearch.platform || undefined,
  });

  const cursorResetKey = React.useMemo(
    () =>
      JSON.stringify({
        app: flakySearch.app ?? '',
        repo: activeRepo,
        stage: flakySearch.stage ?? '',
        window: activeWindow,
        platform: flakySearch.platform ?? '',
        lane: flakySearch.lane ?? '',
        state: activeState,
        sort: activeSort,
        q: activeQuery,
        limit: activeLimit,
      }),
    [
      activeLimit,
      activeQuery,
      activeRepo,
      activeSort,
      activeState,
      activeWindow,
      flakySearch.app,
      flakySearch.lane,
      flakySearch.platform,
      flakySearch.stage,
    ],
  );

  const pagination = useCursorPagination(
    cursorResetKey,
    flakySearch.cursor,
    setCursor,
    data?.page.prev_cursor,
  );

  const scopedFilterOptions = data?.filter_options;

  const repoOptions = React.useMemo(() => {
    const pageRepos = (data?.page.items ?? []).map((item) => item.repository);
    return mergeKpiRepoOptions(
      scopedFilterOptions?.repos ?? overviewData?.filter_options.repos,
      pageRepos,
      flakySearch.repo,
      DEFAULT_KPI_REPOS,
    );
  }, [
    data?.page.items,
    flakySearch.repo,
    overviewData?.filter_options.repos,
    scopedFilterOptions?.repos,
  ]);

  const isMultiPlatformScope =
    matchesRepoSlug(activeRepo, 'mattermost/mattermost-mobile') || Boolean(flakySearch.platform);

  const platformOptions = React.useMemo(
    () =>
      isMultiPlatformScope
        ? mergeUniqueFilterStrings(
            scopedFilterOptions?.platforms ?? overviewData?.filter_options.platforms,
            data?.filters.platform,
            flakySearch.platform,
          )
        : [],
    [
      data?.filters.platform,
      flakySearch.platform,
      isMultiPlatformScope,
      overviewData?.filter_options.platforms,
      scopedFilterOptions?.platforms,
    ],
  );

  const laneOptions = React.useMemo(
    () =>
      mergeUniqueFilterStrings(
        scopedFilterOptions?.lanes ?? overviewData?.filter_options.lanes,
        data?.filters.lane,
        flakySearch.lane,
      ),
    [
      data?.filters.lane,
      flakySearch.lane,
      overviewData?.filter_options.lanes,
      scopedFilterOptions?.lanes,
    ],
  );

  const windowsList = React.useMemo<ReadonlyArray<KpiWindow>>(
    () => (activeWindow === '14d' ? ['7d', '14d', '30d', '90d', '6m'] : DEFAULT_KPI_WINDOWS),
    [activeWindow],
  );

  const scopeLabel = activeRepo ? formatRepoDisplayName(activeRepo) : 'All Repos';
  const chartModel = React.useMemo(
    () => buildFlakyWeeklyChartModel(data?.weekly_series, scopeLabel),
    [data?.weekly_series, scopeLabel],
  );

  const summary = data?.summary;
  const targetValue = summary?.flaky_rate.target ?? 1.5;
  const targetText = formatTargetThresholdText({
    direction: 'lte',
    threshold: targetValue,
    unit: 'percent',
  });
  const directionTone = summary ? getDirectionTone(summary.direction_label) : 'muted';

  const columns = React.useMemo<ColumnDef<FlakyTestRow, unknown>[]>(
    () => [
      {
        id: 'test',
        header: 'Test',
        enableSorting: false,
        cell: ({ row }) => {
          const item = row.original;
          return (
            // Fixed-height cell (2-line title + 1-line meta, full text in the DOM and
            // title attrs) so paging between rows of different lengths doesn't shift rows.
            <div className="min-h-15 min-w-0 space-y-1">
              <Link
                to="/kpi/tests/$id"
                params={{ id: item.test_id }}
                search={persistentFilters}
                state={kpiListOrigin('/kpi/flaky', flakySearch)}
                className="line-clamp-2 font-medium text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
                title={item.full_title}
              >
                {item.full_title}
              </Link>
              <div
                className="line-clamp-1 text-xs text-[var(--kpi-text-muted)]"
                title={[item.file, item.framework, item.platform, item.zephyr_key]
                  .filter(Boolean)
                  .join(' · ')}
              >
                {item.file} · {item.framework}
                {item.platform ? ` · ${item.platform}` : ''}
                {item.zephyr_key ? ` · ${item.zephyr_key}` : ''}
              </div>
            </div>
          );
        },
      },
      {
        id: 'lanes',
        header: 'Lanes',
        enableSorting: false,
        cell: ({ row }) => {
          const item = row.original;
          return (
            <div className="space-y-0.5 text-xs">
              <div className="font-medium text-[var(--kpi-text-primary)]">
                {formatRepoDisplayName(item.repository)}
              </div>
              <LaneList lanes={item.lanes} className="text-[var(--kpi-text-muted)]" />
            </div>
          );
        },
      },
      {
        id: 'flake_rate',
        header: 'Flake rate',
        enableSorting: false,
        cell: ({ row }) => {
          const rate = formatFlakeRateBar(row.original.flake_rate);
          return (
            <div className="flex items-center gap-2 whitespace-nowrap">
              <div
                aria-hidden="true"
                className="h-2 w-16 overflow-hidden rounded-full bg-[var(--kpi-bg-subtle)]"
              >
                <div
                  className={cn('h-full rounded-full', rate.barClass)}
                  style={{ width: `${rate.widthPercent}%` }}
                />
              </div>
              <span className="kpi-tabular text-xs font-semibold text-[var(--kpi-text-primary)]">
                {rate.label}
              </span>
            </div>
          );
        },
      },
      {
        id: 'flaky_commits',
        header: 'Flaky commits',
        enableSorting: false,
        cell: ({ row }) => (
          <span className="kpi-tabular whitespace-nowrap text-xs text-[var(--kpi-text-secondary)]">
            {row.original.flaky_commit_count.toLocaleString('en-US')} of{' '}
            {row.original.total_commit_count.toLocaleString('en-US')}
          </span>
        ),
      },
      {
        id: 'impact',
        header: 'Impact',
        enableSorting: false,
        cell: ({ row }) => (
          <span className="kpi-tabular font-semibold text-[var(--kpi-text-primary)]">
            {row.original.impact_score !== undefined
              ? row.original.impact_score.toLocaleString('en-US')
              : '—'}
          </span>
        ),
      },
      {
        id: 'last_flaky',
        header: 'Last flaky',
        enableSorting: false,
        cell: ({ row }) => {
          const item = row.original;
          const runTarget = item.last_run_url ? splitPathAndSearch(item.last_run_url) : null;
          return (
            <div className="space-y-0.5 whitespace-nowrap text-xs">
              <div className="kpi-tabular text-[var(--kpi-text-secondary)]">
                {formatRelativeAge(item.last_flaky_at)}
              </div>
              <div className="flex items-center gap-1.5 text-[var(--kpi-text-muted)]">
                <span className="kpi-tabular">{shortSHA(item.last_commit_sha)}</span>
                {runTarget && (
                  <Link
                    to={runTarget.pathname}
                    search={runTarget.search}
                    className="inline-flex items-center gap-0.5 font-medium text-[var(--kpi-link)] hover:underline"
                  >
                    <span>Run</span>
                    <ArrowRight className="h-3 w-3" aria-hidden="true" />
                  </Link>
                )}
              </div>
            </div>
          );
        },
      },
      {
        id: 'state',
        header: 'State',
        enableSorting: false,
        cell: ({ row }) => {
          const spec = formatFlakyRowStateBadge(row.original.state);
          return <GradePill status={spec.status} label={spec.label} />;
        },
      },
    ],
    [flakySearch, persistentFilters],
  );

  const notices = data?.notices ?? [];
  const rows = data?.page.items ?? [];
  const totalCount = data?.page.total_count ?? 0;
  const hasNext = data?.page.has_next ?? false;
  const nextCursor = data?.page.next_cursor ?? null;
  const canGoNext =
    hasNext &&
    Boolean(nextCursor) &&
    (totalCount === 0 || (pagination.pageIndex ?? 0) * activeLimit + rows.length < totalCount);
  const stateWindowDays = summary?.state_window_days ?? (activeWindow === '7d' ? 7 : 14);

  return (
    <div className="space-y-6">
      <div className="flex flex-col gap-2 sm:flex-row sm:items-end sm:justify-between">
        <div className="space-y-1">
          <h1 className="text-2xl font-bold tracking-tight text-[var(--kpi-text-primary)]">
            Flaky tests
          </h1>
          <p className="text-sm text-[var(--kpi-text-muted)]">
            Tests that failed and passed on retry within the same commit.
          </p>
        </div>
        <DataFreshness
          computedAt={data?.computed_at}
          sampleSize={data?.sample_size}
          sampleUnit="tests"
          windowValue={activeWindow}
        />
      </div>

      <FilterToolbar
        repo={activeRepo}
        window={activeWindow}
        windows={windowsList}
        platform={flakySearch.platform}
        lane={flakySearch.lane}
        repos={repoOptions}
        platforms={platformOptions}
        lanes={laneOptions}
        onRepoChange={(repo) =>
          updateFilters({ repo: repo || undefined, platform: undefined, lane: undefined })
        }
        onWindowChange={(w) => updateFilters({ window: w })}
        onPlatformChange={(platform) =>
          updateFilters({ platform: platform || undefined, lane: undefined })
        }
        onLaneChange={(lane) => updateFilters({ lane: lane || undefined })}
        extraControls={
          <form
            role="search"
            onSubmit={(e) => {
              e.preventDefault();
              const trimmed = searchDraft.trim();
              lastPushedQueryRef.current = trimmed;
              updateFilters({ q: trimmed || undefined });
            }}
            className="flex items-center gap-1.5"
          >
            <label
              htmlFor={searchInputId}
              className="text-xs font-medium text-[var(--kpi-text-muted)]"
            >
              Search
            </label>
            <div className="relative">
              <Search
                className="pointer-events-none absolute left-2 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-[var(--kpi-text-muted)]"
                aria-hidden="true"
              />
              <input
                id={searchInputId}
                type="search"
                value={searchDraft}
                onChange={(e) => setSearchDraft(e.target.value)}
                placeholder="Test name, file or MM-T id"
                className="min-h-8 w-52 rounded-md border border-[var(--kpi-control-border)] bg-[var(--kpi-bg-card)] py-1 pr-2.5 pl-7 text-xs text-[var(--kpi-text-primary)] placeholder:text-[var(--kpi-text-muted)] sm:w-64"
              />
            </div>
          </form>
        }
      />

      {notices.length > 0 && <NoticeBanner notices={notices} />}

      {/* 4 Summary Tiles */}
      <PanelBoundary
        title="Flaky tests summary"
        isLoading={isLoading}
        error={error}
        skeleton={FLAKY_SUMMARY_SKELETON}
        onRetry={() => void refetch()}
      >
        {summary && (
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4">
            <Card>
              <CardHeader className="pb-2">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <CardTitle>Flaky test rate</CardTitle>
                  <GradePill grade={summary.flaky_rate} />
                </div>
              </CardHeader>
              <CardContent className="space-y-1.5">
                <div className="kpi-tabular text-3xl font-bold text-[var(--kpi-text-primary)]">
                  {formatGradeDisplayValue({ value: summary.flaky_rate.value }, 'percent')}
                </div>
                <p className="kpi-tabular text-xs text-[var(--kpi-text-muted)]">
                  {summary.total_tested === 0
                    ? `No tests ran in the ${formatWindowLabel(activeWindow)}`
                    : `${summary.flaky_count.toLocaleString('en-US')} of ${summary.total_tested.toLocaleString('en-US')} distinct ${summary.total_tested === 1 ? 'test' : 'tests'} in the ${formatWindowLabel(activeWindow)}`}{' '}
                  · Target {targetText}
                </p>
                {summary.total_tested > 0 &&
                  (summary.comparison_text || summary.direction_label) && (
                    <p className="kpi-tabular text-xs text-[var(--kpi-text-secondary)]">
                      {summary.comparison_text}
                      {summary.comparison_text && summary.direction_label ? ' · ' : ''}
                      {summary.direction_label && (
                        <span className={KPI_DIRECTION_TEXT_CLASSES[directionTone]}>
                          {summary.direction_label}
                        </span>
                      )}
                    </p>
                  )}
              </CardContent>
            </Card>

            <Card>
              <CardHeader className="pb-2">
                <CardTitle>New</CardTitle>
              </CardHeader>
              <CardContent className="space-y-1.5">
                <div className="kpi-tabular text-3xl font-bold text-[var(--kpi-text-primary)]">
                  {summary.new_count.toLocaleString('en-US')}
                </div>
                <p className="text-xs text-[var(--kpi-text-muted)]">
                  First flaky in the last {stateWindowDays} days
                </p>
              </CardContent>
            </Card>

            <Card>
              <CardHeader className="pb-2">
                <CardTitle>Fixed</CardTitle>
              </CardHeader>
              <CardContent className="space-y-1.5">
                <div className="kpi-tabular text-3xl font-bold text-[var(--kpi-ok-fg)]">
                  {summary.fixed_count.toLocaleString('en-US')}
                </div>
                <p className="text-xs text-[var(--kpi-text-muted)]">
                  No flaky result in the last {stateWindowDays} days, 5+ runs since
                </p>
              </CardContent>
            </Card>

            <Card>
              <CardHeader className="pb-2">
                <CardTitle>Still flaky</CardTitle>
              </CardHeader>
              <CardContent className="space-y-1.5">
                <div className="kpi-tabular text-3xl font-bold text-[var(--kpi-text-primary)]">
                  {summary.ongoing_count.toLocaleString('en-US')}
                </div>
                <p className="text-xs text-[var(--kpi-text-muted)]">
                  Flaky before the last {stateWindowDays} days and still flaking
                </p>
              </CardContent>
            </Card>
          </div>
        )}
      </PanelBoundary>

      {/* Weekly Flaky Rate Chart */}
      <PanelBoundary
        title="Weekly flaky test rate"
        isLoading={isLoading}
        error={error}
        skeleton={FLAKY_CHART_SKELETON}
        onRetry={() => void refetch()}
      >
        <LazyTrendChart
          title={`Flaky test rate · ${scopeLabel} · weekly`}
          subtitle="UTC Monday-start weeks. Empty weeks appear as gaps."
          ariaLabel={`Weekly flaky test rate chart for ${scopeLabel}`}
          series={chartModel.series}
          data={chartModel.data}
          targetValue={targetValue}
          targetLabel={`Target ${targetValue}%`}
          valueUnit="percent"
          tableCaption={`Weekly flaky test rate for ${scopeLabel}`}
        />
      </PanelBoundary>

      {/* State Tabs + Sort + Keyset Table */}
      <PanelBoundary
        title="Flaky tests table"
        isLoading={isLoading}
        error={error}
        skeleton={FLAKY_TABLE_SKELETON}
        onRetry={() => void refetch()}
      >
        <Card>
          <CardHeader>
            <div className="flex flex-col gap-3 lg:flex-row lg:items-center lg:justify-between">
              <div className="space-y-1">
                <CardTitle>Tracked flaky tests</CardTitle>
                <CardDescription>
                  Ranked by CI impact by default; click a test to inspect run history and error
                  signatures. State counts use {stateWindowDays}-day windows.
                </CardDescription>
              </div>
              {data && data.by_app.length > 0 && (
                <div className="flex flex-wrap items-center gap-1.5">
                  {data.by_app.map((appItem) => (
                    <Badge key={appItem.app} variant="secondary" className="kpi-tabular">
                      {formatRepoDisplayName(appItem.app)}: {appItem.count.toLocaleString('en-US')}
                    </Badge>
                  ))}
                </div>
              )}
            </div>
          </CardHeader>
          <CardContent className="space-y-4">
            <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
              <Tabs
                value={activeState}
                onValueChange={(nextState) => {
                  if (nextState === activeState) return;
                  updateFilters({
                    state:
                      nextState === 'all'
                        ? undefined
                        : (nextState as NonNullable<FlakySearch['state']>),
                  });
                }}
                className="w-full min-w-0 sm:w-auto sm:max-w-full"
              >
                <TabsList ariaLabel="Filter flaky tests by state">
                  <TabsTrigger value="all">
                    <span>
                      {summary && summary.fixed_count > 0
                        ? `All tracked (${summary.all_count.toLocaleString('en-US')}, incl. ${summary.fixed_count.toLocaleString('en-US')} fixed)`
                        : 'All'}
                    </span>
                    {(!summary || summary.fixed_count === 0) && (
                      <span className="kpi-tabular text-xs text-[var(--kpi-text-muted)]">
                        {(summary?.all_count ?? 0).toLocaleString('en-US')}
                      </span>
                    )}
                  </TabsTrigger>
                  <TabsTrigger value="new">
                    <span>New</span>
                    <span className="kpi-tabular text-xs text-[var(--kpi-text-muted)]">
                      {(summary?.new_count ?? 0).toLocaleString('en-US')}
                    </span>
                  </TabsTrigger>
                  <TabsTrigger value="ongoing">
                    <span>Still flaky</span>
                    <span className="kpi-tabular text-xs text-[var(--kpi-text-muted)]">
                      {(summary?.ongoing_count ?? 0).toLocaleString('en-US')}
                    </span>
                  </TabsTrigger>
                  <TabsTrigger value="fixed">
                    <span>Fixed</span>
                    <span className="kpi-tabular text-xs text-[var(--kpi-text-muted)]">
                      {(summary?.fixed_count ?? 0).toLocaleString('en-US')}
                    </span>
                  </TabsTrigger>
                </TabsList>
              </Tabs>

              <div className="flex items-center gap-2">
                <label
                  htmlFor={sortSelectId}
                  className="text-xs font-medium text-[var(--kpi-text-muted)]"
                >
                  Sort
                </label>
                <select
                  id={sortSelectId}
                  aria-label="Sort"
                  value={activeSort}
                  onChange={(e) => {
                    const nextSort = e.target.value as NonNullable<FlakySearch['sort']>;
                    if (nextSort === activeSort) return;
                    updateFilters({ sort: nextSort });
                  }}
                  className="min-h-8 cursor-pointer rounded-md border border-[var(--kpi-control-border)] bg-[var(--kpi-bg-card)] px-2.5 py-1 text-xs text-[var(--kpi-text-primary)]"
                >
                  {FLAKY_SORT_OPTIONS.map((opt) => (
                    <option key={opt.value} value={opt.value}>
                      {opt.label}
                    </option>
                  ))}
                </select>
              </div>
            </div>

            <KpiDataTable
              data={rows}
              columns={columns}
              caption="Flaky tests matching current filters"
              emptyMessage={
                activeQuery
                  ? `No flaky tests matched "${activeQuery}".`
                  : 'No flaky tests recorded in this window.'
              }
              emptyClassName={LIST_EMPTY_RESERVED_HEIGHT}
            />

            <CursorPaginationBar
              itemCount={rows.length}
              totalCount={totalCount}
              pageIndex={pagination.pageIndex}
              pageSize={activeLimit}
              hasPrevious={pagination.hasPrevious}
              hasNext={canGoNext}
              onPrevious={pagination.goPrevious}
              onNext={() => pagination.goNext(nextCursor)}
              onPageSizeChange={(limit) => updateFilters({ limit })}
              helperText="Impact = flaky commits × runs affected"
            />
          </CardContent>
        </Card>
      </PanelBoundary>
    </div>
  );
}
