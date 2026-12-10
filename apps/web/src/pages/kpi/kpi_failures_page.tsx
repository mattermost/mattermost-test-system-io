import * as React from 'react';
import { Link, useRouterState } from '@tanstack/react-router';
import type { ColumnDef } from '@tanstack/react-table';
import { Search, X } from 'lucide-react';
import type { components } from '@/types/kpi.generated';
import {
  pickPersistentKpiFilters,
  type FailuresSearch,
  type KpiFailureState,
} from '@/schemas/search_params';
import { useKpiFailures, useKpiOverview } from '@/services/kpi';
import { CursorPaginationBar, useCursorPagination } from '@/components/kpi/cursor_pagination_bar';
import { DataFreshness } from '@/components/kpi/data_freshness';
import {
  DEFAULT_KPI_REPOS,
  DEFAULT_KPI_WINDOWS,
  FilterToolbar,
} from '@/components/kpi/filter_toolbar';
import { GradePill } from '@/components/kpi/grade_pill';
import { KpiDataTable, LIST_EMPTY_RESERVED_HEIGHT } from '@/components/kpi/kpi_data_table';
import { NoticeBanner } from '@/components/kpi/notice_banner';
import { PanelBoundary } from '@/components/kpi/panel_boundary';
import { Badge } from '@/components/ui/badge';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Skeleton } from '@/components/ui/skeleton';
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs';
import {
  buildFailureSparklineModel,
  formatAffectedRunPct,
  formatFailureStateBadge,
  formatFailureTrendBadge,
  formatRelativeAge,
  formatTriageOutcomeBadge,
  matchesRepoSlug,
  mergeKpiRepoOptions,
  mergeUniqueFilterStrings,
  shortFrameLocation,
  stripLastLogLines,
  sumFailureActiveCount,
} from '@/lib/kpi_bar';
import { formatRepoDisplayName } from '@/lib/report_urls';
import { kpiListOrigin, useKpiFilterNavigation } from '@/pages/kpi/kpi_layout';
import { cn } from '@/lib/utils';

type RecurringFailureRow = components['schemas']['KPIRecurringFailureRow'];

const FAILURES_SORT_OPTIONS: ReadonlyArray<{
  value: NonNullable<FailuresSearch['sort']>;
  label: string;
}> = [
  { value: 'occurrences_desc', label: 'Most hits' },
  { value: 'rate_desc', label: 'Highest failure rate' },
  { value: 'trend_desc', label: 'Fastest rising (14d)' },
  { value: 'last_seen_desc', label: 'Most recently seen' },
  { value: 'name_asc', label: 'Signature A–Z' },
];

function formatFailureSpread(testsCount: number, ciRunsCount: number): string {
  const safeTests = Number.isFinite(testsCount) ? Math.max(0, Math.trunc(testsCount)) : 0;
  const safeRuns = Number.isFinite(ciRunsCount) ? Math.max(0, Math.trunc(ciRunsCount)) : 0;
  return `${safeTests.toLocaleString('en-US')} ${safeTests === 1 ? 'test' : 'tests'} · ${safeRuns.toLocaleString('en-US')} CI ${safeRuns === 1 ? 'run' : 'runs'}`;
}

const TREND_TEXT_CLASSES: Record<'new' | 'rising' | 'ok' | 'muted', string> = {
  new: 'text-[var(--kpi-nw-fg)] font-semibold',
  rising: 'text-[var(--kpi-rk-fg)] font-semibold',
  ok: 'text-[var(--kpi-ok-fg)]',
  muted: 'text-[var(--kpi-text-muted)]',
};

const FAILURES_SUMMARY_SKELETON = (
  <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4">
    {[0, 1, 2, 3].map((idx) => (
      <Card key={idx}>
        <CardContent className="min-h-[124px] space-y-2.5 p-5">
          <Skeleton className="h-4 w-28" />
          <Skeleton className="h-9 w-20" />
          <Skeleton className="h-3.5 w-36" />
        </CardContent>
      </Card>
    ))}
  </div>
);

const FAILURES_ROOT_CAUSES_SKELETON = (
  <Card>
    <CardContent className="min-h-[212px] space-y-3 p-6">
      <Skeleton className="h-5 w-48" />
      <Skeleton className="h-4 w-72" />
      <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
        {[0, 1, 2].map((idx) => (
          <Skeleton key={idx} className="h-[116px] w-full rounded-lg" />
        ))}
      </div>
    </CardContent>
  </Card>
);

const FAILURES_TABLE_SKELETON = (
  <Card>
    <CardContent className="min-h-[520px] space-y-4 p-6">
      <Skeleton className="h-9 w-full" />
      <Skeleton className="h-8 w-3/4" />
      <Skeleton className="h-80 w-full" />
    </CardContent>
  </Card>
);

export default function KpiFailuresPage() {
  const { search, updateFilters, setCursor } = useKpiFilterNavigation();
  const failuresSearch = search as FailuresSearch;

  const activeWindow = failuresSearch.window ?? '30d';
  const activeRepo = failuresSearch.repo ?? '';
  const activeState: KpiFailureState = failuresSearch.state ?? 'active';
  const activeSort = failuresSearch.sort ?? 'occurrences_desc';
  const selectSortValue = activeSort === 'count_desc' ? 'occurrences_desc' : activeSort;
  const activeLimit = failuresSearch.limit ?? 25;
  const activeQuery = failuresSearch.q ?? '';
  const activeToken = failuresSearch.token ?? '';
  const activeErrorType = failuresSearch.error_type ?? '';
  const persistentFilters = pickPersistentKpiFilters(failuresSearch);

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

  const { data, isLoading, error, refetch } = useKpiFailures({
    ...failuresSearch,
    window: activeWindow,
    state: activeState,
    sort: activeSort,
    limit: activeLimit,
  });

  const { data: overviewData } = useKpiOverview({
    window: activeWindow,
    repo: activeRepo || undefined,
    platform: failuresSearch.platform || undefined,
  });

  const cursorResetKey = React.useMemo(
    () =>
      JSON.stringify({
        app: failuresSearch.app ?? '',
        repo: activeRepo,
        stage: failuresSearch.stage ?? '',
        window: activeWindow,
        platform: failuresSearch.platform ?? '',
        lane: failuresSearch.lane ?? '',
        state: activeState,
        error_type: activeErrorType,
        token: activeToken,
        sort: activeSort,
        q: activeQuery,
        limit: activeLimit,
      }),
    [
      activeErrorType,
      activeLimit,
      activeQuery,
      activeRepo,
      activeSort,
      activeState,
      activeToken,
      activeWindow,
      failuresSearch.app,
      failuresSearch.lane,
      failuresSearch.platform,
      failuresSearch.stage,
    ],
  );

  const pagination = useCursorPagination(
    cursorResetKey,
    failuresSearch.cursor,
    setCursor,
    data?.page.prev_cursor,
  );

  const scopedFilterOptions = data?.filter_options;

  const repoOptions = React.useMemo(() => {
    const pageRepos = (data?.page.items ?? []).flatMap((item) => item.repositories);
    return mergeKpiRepoOptions(
      scopedFilterOptions?.repos ?? overviewData?.filter_options.repos,
      pageRepos,
      failuresSearch.repo,
      DEFAULT_KPI_REPOS,
    );
  }, [
    data?.page.items,
    failuresSearch.repo,
    overviewData?.filter_options.repos,
    scopedFilterOptions?.repos,
  ]);

  const isMultiPlatformScope =
    matchesRepoSlug(activeRepo, 'mattermost/mattermost-mobile') || Boolean(failuresSearch.platform);

  const platformOptions = React.useMemo(
    () =>
      isMultiPlatformScope
        ? mergeUniqueFilterStrings(
            scopedFilterOptions?.platforms ?? overviewData?.filter_options.platforms,
            data?.filters.platform,
            failuresSearch.platform,
          )
        : [],
    [
      data?.filters.platform,
      failuresSearch.platform,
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
        failuresSearch.lane,
      ),
    [
      data?.filters.lane,
      failuresSearch.lane,
      overviewData?.filter_options.lanes,
      scopedFilterOptions?.lanes,
    ],
  );

  const columns = React.useMemo<ColumnDef<RecurringFailureRow, unknown>[]>(
    () => [
      {
        id: 'pattern',
        header: 'Failure',
        enableSorting: false,
        cell: ({ row }) => {
          const item = row.original;
          const stateBadge = formatFailureStateBadge(item.state, item.quiet_days);
          const frame = shortFrameLocation(item.top_frame);
          const repoNames = item.repositories.map(formatRepoDisplayName).join(', ');
          return (
            <div className="max-w-md space-y-1">
              <div className="flex flex-wrap items-center gap-1.5">
                {item.category && <Badge variant="outline">{item.category}</Badge>}
                <GradePill status={stateBadge.status} label={stateBadge.label} />
              </div>
              <Link
                to="/kpi/failures/$id"
                params={{ id: item.signature_id }}
                search={persistentFilters}
                state={kpiListOrigin('/kpi/failures', failuresSearch)}
                className="block font-medium text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
              >
                {stripLastLogLines(item.short_summary || item.normalized_message)}
              </Link>
              <div className="truncate text-xs text-[var(--kpi-text-muted)]">
                {[repoNames, frame || item.error_class].filter(Boolean).join(' · ') || '—'}
              </div>
            </div>
          );
        },
      },
      {
        id: 'hits',
        header: 'Hits',
        enableSorting: false,
        cell: ({ row }) => {
          const item = row.original;
          return (
            <div className="space-y-0.5 whitespace-nowrap">
              <div className="kpi-tabular text-base font-bold text-[var(--kpi-text-primary)]">
                {item.occurrence_count.toLocaleString('en-US')}
              </div>
              <div className="kpi-tabular text-xs text-[var(--kpi-text-muted)]">
                {formatAffectedRunPct(item.affected_run_pct, item.rate_per_1k, 'test runs')}
              </div>
            </div>
          );
        },
      },
      {
        id: 'spread',
        header: 'Spread',
        enableSorting: false,
        cell: ({ row }) => (
          <span className="kpi-tabular whitespace-nowrap text-xs text-[var(--kpi-text-secondary)]">
            {formatFailureSpread(row.original.affected_test_count, row.original.group_count)}
          </span>
        ),
      },
      {
        id: 'trend_14d',
        header: 'Last 14 days',
        enableSorting: false,
        cell: ({ row }) => {
          const item = row.original;
          const spark = buildFailureSparklineModel(item.trend_14d);
          const trendBadge = formatFailureTrendBadge(item.trend_direction);
          const strokeColor = trendBadge.isHighlighted
            ? 'var(--kpi-rk-bar)'
            : 'var(--kpi-text-muted)';
          return (
            <div className="flex items-center gap-2 whitespace-nowrap">
              {spark.hasData ? (
                <svg
                  width="100"
                  height="28"
                  viewBox="0 0 100 28"
                  aria-hidden="true"
                  className="shrink-0"
                >
                  {spark.segments.map((seg, idx) => (
                    <polyline
                      key={idx}
                      fill="none"
                      stroke={strokeColor}
                      strokeWidth="2"
                      strokeLinecap="round"
                      strokeLinejoin="round"
                      points={seg.map((pt) => `${pt.x},${pt.y}`).join(' ')}
                    />
                  ))}
                </svg>
              ) : (
                <span className="text-xs text-[var(--kpi-text-muted)]">—</span>
              )}
              <div className="text-xs">
                <div className={TREND_TEXT_CLASSES[trendBadge.tone]}>{trendBadge.label}</div>
                <div className="kpi-tabular text-[var(--kpi-text-muted)]">
                  {item.occurrences_14d.toLocaleString('en-US')}{' '}
                  {item.occurrences_14d === 1 ? 'hit' : 'hits'}
                </div>
              </div>
            </div>
          );
        },
      },
      {
        id: 'ai_triage',
        header: 'AI triage',
        enableSorting: false,
        cell: ({ row }) =>
          row.original.latest_verdict_label ? (
            <Badge variant="outline">
              {formatTriageOutcomeBadge(row.original.latest_verdict_label).label}
            </Badge>
          ) : (
            <span className="text-xs text-[var(--kpi-text-muted)]">Not triaged</span>
          ),
      },
      {
        id: 'last_seen',
        header: 'Last seen',
        enableSorting: false,
        cell: ({ row }) => (
          <span className="kpi-tabular whitespace-nowrap text-xs text-[var(--kpi-text-secondary)]">
            {formatRelativeAge(row.original.last_seen_at)}
          </span>
        ),
      },
    ],
    [failuresSearch, persistentFilters],
  );

  const summary = data?.summary;
  const activePatternCount = summary
    ? sumFailureActiveCount(summary.active_count, summary.resurfaced_count)
    : 0;

  // Without an explicit `state` in the URL, land on the first non-empty tab instead of an
  // empty Active tab. Writing it to the URL (replace) keeps the URL the source of truth.
  // Also fall back to `active` if `state=new` was bookmarked/shared while history is too short.
  const hasExplicitState = failuresSearch.state !== undefined;
  // Only while this list is the current route: during navigation to a detail page the
  // search briefly lacks `state`, and a replace there would drop the new entry's state.
  const isOnListRoute = useRouterState({ select: (s) => s.location.pathname === '/kpi/failures' });
  React.useEffect(() => {
    if (!isOnListRoute || !summary) return;
    if (summary.history_too_short && activeState === 'new') {
      updateFilters({ state: 'active' });
      return;
    }
    if (hasExplicitState || activePatternCount > 0) return;
    const firstNonEmpty = (
      [
        ['new', summary.history_too_short ? 0 : summary.new_count],
        ['rising', summary.rising_count],
        ['dormant', summary.dormant_count],
      ] as const
    ).find(([, count]) => count > 0)?.[0];
    if (firstNonEmpty) updateFilters({ state: firstNonEmpty });
  }, [activePatternCount, activeState, hasExplicitState, isOnListRoute, summary, updateFilters]);
  const selectedTabState: KpiFailureState =
    summary?.history_too_short && activeState === 'new' ? 'active' : activeState;
  const sharedRootCauses = data?.shared_root_causes ?? [];
  const errorTypeChips = data?.error_type_chips ?? [];
  const rows = data?.page.items ?? [];
  const totalCount = data?.page.total_count ?? 0;
  const hasNext = data?.page.has_next ?? false;
  const nextCursor = data?.page.next_cursor ?? null;
  const canGoNext =
    hasNext &&
    Boolean(nextCursor) &&
    (totalCount === 0 || (pagination.pageIndex ?? 0) * activeLimit + rows.length < totalCount);
  const notices = data?.notices ?? [];

  return (
    <div className="space-y-6">
      <div className="flex flex-col gap-2 sm:flex-row sm:items-end sm:justify-between">
        <div className="space-y-1">
          <h1 className="text-2xl font-bold tracking-tight text-[var(--kpi-text-primary)]">
            Failure patterns
          </h1>
          <p className="text-sm text-[var(--kpi-text-muted)]">
            Test failures grouped by error signature so one root cause shows up as one row.
          </p>
        </div>
        <DataFreshness
          computedAt={data?.computed_at}
          sampleSize={data?.summary.total_signatures ?? data?.sample_size}
          sampleUnit="patterns"
          windowValue={activeWindow}
        />
      </div>

      <FilterToolbar
        repo={activeRepo}
        window={activeWindow}
        windows={DEFAULT_KPI_WINDOWS}
        platform={failuresSearch.platform}
        lane={failuresSearch.lane}
        repos={repoOptions}
        platforms={platformOptions}
        lanes={laneOptions}
        showProposedTargetBadge={false}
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
                className="pointer-events-none absolute top-1/2 left-2 h-3.5 w-3.5 -translate-y-1/2 text-[var(--kpi-text-muted)]"
                aria-hidden="true"
              />
              <input
                id={searchInputId}
                type="search"
                value={searchDraft}
                onChange={(e) => setSearchDraft(e.target.value)}
                placeholder="Error text, file or test"
                className="min-h-8 w-52 rounded-md border border-[var(--kpi-control-border)] bg-[var(--kpi-bg-card)] py-1 pr-2.5 pl-7 text-xs text-[var(--kpi-text-primary)] placeholder:text-[var(--kpi-text-muted)] sm:w-64"
              />
            </div>
          </form>
        }
      />

      {notices.length > 0 && <NoticeBanner notices={notices} />}

      {/* 4 Summary Tiles */}
      <PanelBoundary
        title="Failure patterns summary"
        isLoading={isLoading}
        error={error}
        skeleton={FAILURES_SUMMARY_SKELETON}
        onRetry={() => void refetch()}
      >
        {summary && (
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4">
            <Card>
              <CardHeader className="pb-2">
                <CardTitle>Active patterns</CardTitle>
              </CardHeader>
              <CardContent className="space-y-1">
                <div className="kpi-tabular text-3xl font-bold text-[var(--kpi-text-primary)]">
                  {activePatternCount.toLocaleString('en-US')}
                </div>
                <p className="kpi-tabular text-xs text-[var(--kpi-text-muted)]">
                  Seen recently
                  {summary.resurfaced_count > 0
                    ? ` · ${summary.resurfaced_count.toLocaleString('en-US')} resurfaced`
                    : ''}
                </p>
              </CardContent>
            </Card>

            <Card>
              <CardHeader className="pb-2">
                <CardTitle>Dormant</CardTitle>
              </CardHeader>
              <CardContent className="space-y-1">
                <div className="kpi-tabular text-3xl font-bold text-[var(--kpi-ok-fg)]">
                  {summary.dormant_count.toLocaleString('en-US')}
                </div>
                <p className="kpi-tabular text-xs text-[var(--kpi-text-muted)]">
                  Quiet or low-run · {summary.total_signatures.toLocaleString('en-US')} total
                </p>
              </CardContent>
            </Card>

            <Card>
              <CardHeader className="pb-2">
                <CardTitle>New this period</CardTitle>
              </CardHeader>
              <CardContent className="space-y-1">
                {summary.history_too_short ? (
                  <>
                    <div className="text-lg font-semibold text-[var(--kpi-text-muted)]">
                      History too short
                    </div>
                    <p className="text-xs text-[var(--kpi-text-muted)]">
                      Requires at least 28 days of baseline history
                    </p>
                  </>
                ) : (
                  <>
                    <div className="kpi-tabular text-3xl font-bold text-[var(--kpi-nw-fg)]">
                      {summary.new_count.toLocaleString('en-US')}
                    </div>
                    <p className="text-xs text-[var(--kpi-text-muted)]">
                      Active patterns first seen in the last 14 days
                    </p>
                  </>
                )}
              </CardContent>
            </Card>

            <Card>
              <CardHeader className="pb-2">
                <CardTitle>Rising</CardTitle>
              </CardHeader>
              <CardContent className="space-y-1">
                <div className="kpi-tabular text-3xl font-bold text-[var(--kpi-rk-fg)]">
                  {summary.rising_count.toLocaleString('en-US')}
                </div>
                <p className="text-xs text-[var(--kpi-text-muted)]">
                  More hits than the 14 days before
                </p>
              </CardContent>
            </Card>
          </div>
        )}
      </PanelBoundary>

      {/* Likely Shared Root Causes */}
      {(isLoading || error || sharedRootCauses.length > 0) && (
        <PanelBoundary
          title="Likely shared root causes"
          isLoading={isLoading}
          error={error}
          skeleton={FAILURES_ROOT_CAUSES_SKELETON}
          onRetry={() => void refetch()}
        >
          <Card>
            <CardHeader>
              <CardTitle>Likely shared root causes</CardTitle>
              <CardDescription>
                Patterns that name the same screen, API, or error token. Click to filter rows.
              </CardDescription>
            </CardHeader>
            <CardContent>
              <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
                {sharedRootCauses.map((grp) => {
                  const isActive = activeToken === grp.token;
                  return (
                    <button
                      key={grp.token}
                      type="button"
                      aria-pressed={isActive}
                      onClick={() => updateFilters({ token: isActive ? undefined : grp.token })}
                      className={cn(
                        'flex min-w-0 cursor-pointer flex-col items-start gap-2 rounded-lg border p-3.5 text-left transition-colors',
                        isActive
                          ? 'border-[var(--kpi-link)] bg-[var(--kpi-nav-active-bg)]/40'
                          : 'border-[var(--kpi-border)] bg-[var(--kpi-bg-inset)] hover:bg-[var(--kpi-bg-hover)]/40',
                      )}
                    >
                      <div className="flex w-full min-w-0 items-center justify-between gap-2">
                        <span className="min-w-0 break-words font-mono text-xs font-semibold text-[var(--kpi-text-primary)]">
                          {grp.label || grp.token}
                        </span>
                        <Badge variant="outline" className="kpi-tabular shrink-0">
                          {grp.total_occurrences.toLocaleString('en-US')}{' '}
                          {grp.total_occurrences === 1 ? 'hit' : 'hits'}
                        </Badge>
                      </div>
                      <div className="kpi-tabular text-xs text-[var(--kpi-text-muted)]">
                        {grp.signature_count.toLocaleString('en-US')}{' '}
                        {grp.signature_count === 1 ? 'pattern' : 'patterns'}
                        {typeof grp.distinct_test_count === 'number' && grp.distinct_test_count > 0
                          ? ` · ${grp.distinct_test_count.toLocaleString('en-US')} ${grp.distinct_test_count === 1 ? 'test' : 'tests'}`
                          : ''}
                      </div>
                      {grp.member_signatures && grp.member_signatures.length > 0 ? (
                        <ul className="w-full min-w-0 space-y-0.5 text-xs text-[var(--kpi-text-secondary)]">
                          {grp.member_signatures.slice(0, 3).map((sig, idx) => (
                            <li key={idx} className="truncate">
                              • {sig}
                            </li>
                          ))}
                        </ul>
                      ) : (
                        <p className="line-clamp-2 text-xs text-[var(--kpi-text-secondary)]">
                          {grp.sample_summary}
                        </p>
                      )}
                    </button>
                  );
                })}
              </div>
            </CardContent>
          </Card>
        </PanelBoundary>
      )}

      {/* State Tabs + Error Type Chips + Sort + Failure Patterns Table */}
      <PanelBoundary
        title="Failure patterns table"
        isLoading={isLoading}
        error={error}
        skeleton={FAILURES_TABLE_SKELETON}
        onRetry={() => void refetch()}
      >
        <Card>
          <CardHeader className="space-y-3">
            <div className="flex flex-col gap-3 lg:flex-row lg:items-center lg:justify-between">
              <Tabs
                value={selectedTabState}
                onValueChange={(next) => {
                  if (next === selectedTabState) return;
                  // Active stays explicit so the empty-Active redirect above doesn't undo it.
                  updateFilters({ state: next });
                }}
                className="w-full min-w-0 lg:w-auto lg:max-w-full"
              >
                <TabsList ariaLabel="Pattern activity state">
                  <TabsTrigger value="active">
                    <span>Active</span>
                    {summary && (
                      <>
                        {' '}
                        <Badge variant="outline" className="kpi-tabular">
                          {activePatternCount.toLocaleString('en-US')}
                        </Badge>
                      </>
                    )}
                  </TabsTrigger>
                  {!summary?.history_too_short && (
                    <TabsTrigger value="new">
                      <span>New</span>
                      {summary && (
                        <>
                          {' '}
                          <Badge variant="outline" className="kpi-tabular">
                            {summary.new_count.toLocaleString('en-US')}
                          </Badge>
                        </>
                      )}
                    </TabsTrigger>
                  )}
                  <TabsTrigger value="rising">
                    <span>Rising</span>
                    {summary && (
                      <>
                        {' '}
                        <Badge variant="outline" className="kpi-tabular">
                          {summary.rising_count.toLocaleString('en-US')}
                        </Badge>
                      </>
                    )}
                  </TabsTrigger>
                  <TabsTrigger value="dormant">
                    <span>Dormant</span>
                    {summary && (
                      <>
                        {' '}
                        <Badge variant="outline" className="kpi-tabular">
                          {summary.dormant_count.toLocaleString('en-US')}
                        </Badge>
                      </>
                    )}
                  </TabsTrigger>
                  <TabsTrigger value="all">
                    <span>All</span>
                    {summary && (
                      <>
                        {' '}
                        <Badge variant="outline" className="kpi-tabular">
                          {summary.total_signatures.toLocaleString('en-US')}
                        </Badge>
                      </>
                    )}
                  </TabsTrigger>
                </TabsList>
              </Tabs>

              <div className="flex shrink-0 items-center gap-2">
                <label
                  htmlFor={sortSelectId}
                  className="text-xs font-medium text-[var(--kpi-text-muted)]"
                >
                  Sort
                </label>
                <select
                  id={sortSelectId}
                  aria-label="Sort"
                  value={selectSortValue}
                  onChange={(e) => {
                    if (e.target.value === selectSortValue) return;
                    updateFilters({ sort: e.target.value });
                  }}
                  className="min-h-8 cursor-pointer rounded-md border border-[var(--kpi-control-border)] bg-[var(--kpi-bg-card)] px-2.5 py-1 text-xs text-[var(--kpi-text-primary)]"
                >
                  {FAILURES_SORT_OPTIONS.map((opt) => (
                    <option key={opt.value} value={opt.value}>
                      {opt.label}
                    </option>
                  ))}
                </select>
              </div>
            </div>

            {(activeToken || activeErrorType) && (
              <div className="flex flex-wrap items-center gap-2 text-xs">
                <span className="text-[var(--kpi-text-muted)]">Active filters:</span>
                {activeToken && (
                  <button
                    type="button"
                    onClick={() => updateFilters({ token: undefined })}
                    className="inline-flex min-h-7 cursor-pointer items-center gap-1 rounded-full border border-[var(--kpi-control-border)] bg-[var(--kpi-bg-card)] px-2.5 py-0.5 font-medium text-[var(--kpi-text-primary)] hover:bg-[var(--kpi-bg-subtle)]"
                  >
                    <span>Token: {activeToken}</span>
                    <X className="h-3 w-3" aria-hidden="true" />
                  </button>
                )}
                {activeErrorType && (
                  <button
                    type="button"
                    onClick={() => updateFilters({ error_type: undefined })}
                    className="inline-flex min-h-7 cursor-pointer items-center gap-1 rounded-full border border-[var(--kpi-control-border)] bg-[var(--kpi-bg-card)] px-2.5 py-0.5 font-medium text-[var(--kpi-text-primary)] hover:bg-[var(--kpi-bg-subtle)]"
                  >
                    <span>Type: {activeErrorType}</span>
                    <X className="h-3 w-3" aria-hidden="true" />
                  </button>
                )}
              </div>
            )}

            {errorTypeChips.length > 0 && (
              <div
                role="group"
                aria-label="Filter by error type"
                className="flex flex-wrap items-center gap-1.5"
              >
                <button
                  type="button"
                  aria-pressed={!activeErrorType}
                  onClick={() => {
                    if (!activeErrorType) return;
                    updateFilters({ error_type: undefined });
                  }}
                  className={cn(
                    'min-h-7 cursor-pointer rounded-full border px-2.5 py-0.5 text-xs font-medium transition-colors',
                    !activeErrorType
                      ? 'border-[var(--kpi-repo-active-bg)] bg-[var(--kpi-repo-active-bg)] text-[var(--kpi-repo-active-fg)]'
                      : 'border-[var(--kpi-border)] bg-[var(--kpi-bg-inset)] text-[var(--kpi-text-secondary)] hover:text-[var(--kpi-text-primary)]',
                  )}
                >
                  All types
                </button>
                {errorTypeChips.map((chip) => {
                  const isPressed = activeErrorType === chip.category;
                  return (
                    <button
                      key={chip.category}
                      type="button"
                      aria-pressed={isPressed}
                      onClick={() =>
                        updateFilters({ error_type: isPressed ? undefined : chip.category })
                      }
                      className={cn(
                        'kpi-tabular inline-flex min-h-7 cursor-pointer items-center gap-1.5 rounded-full border px-2.5 py-0.5 text-xs font-medium transition-colors',
                        isPressed
                          ? 'border-[var(--kpi-repo-active-bg)] bg-[var(--kpi-repo-active-bg)] text-[var(--kpi-repo-active-fg)]'
                          : 'border-[var(--kpi-border)] bg-[var(--kpi-bg-inset)] text-[var(--kpi-text-secondary)] hover:text-[var(--kpi-text-primary)]',
                      )}
                    >
                      <span>{chip.category}</span>{' '}
                      <span className="opacity-80">{chip.count.toLocaleString('en-US')}</span>
                    </button>
                  );
                })}
              </div>
            )}
          </CardHeader>

          <CardContent className="space-y-4">
            <KpiDataTable
              data={rows}
              columns={columns}
              caption="Recurring failure patterns"
              rowTestId="failure-pattern-row"
              emptyMessage="No recurring failure patterns match these filters."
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
              onPageSizeChange={(nextSize) => updateFilters({ limit: nextSize })}
              helperText="Each signature opens its pattern page"
            />
          </CardContent>
        </Card>
      </PanelBoundary>
    </div>
  );
}
