import * as React from 'react';
import { Link, useParams } from '@tanstack/react-router';
import type { ColumnDef } from '@tanstack/react-table';
import { ArrowLeft, ArrowRight, ExternalLink } from 'lucide-react';
import type { components } from '@/types/kpi.generated';
import { pickPersistentKpiFilters } from '@/schemas/search_params';
import { ApiError } from '@/services/api';
import { useKpiFailureDetail } from '@/services/kpi';
import { DataFreshness } from '@/components/kpi/data_freshness';
import { GradePill } from '@/components/kpi/grade_pill';
import { KpiDataTable } from '@/components/kpi/kpi_data_table';
import { LaneList } from '@/components/kpi/lane_list';
import { LazyTrendChart } from '@/components/kpi/lazy_trend_chart';
import { NoticeBanner } from '@/components/kpi/notice_banner';
import { PanelBoundary } from '@/components/kpi/panel_boundary';
import { Badge } from '@/components/ui/badge';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Skeleton } from '@/components/ui/skeleton';
import {
  buildFailureDailyTrendChartModel,
  formatAffectedRunPct,
  formatConfidencePercent,
  formatFailureStateBadge,
  formatRelativeAge,
  formatTriageOutcomeBadge,
  isSafeHttpUrl,
  shortFrameLocation,
  shouldShowDistinctApp,
  stripLastLogLines,
} from '@/lib/kpi_bar';
import { formatRepoDisplayName, shortSHA, splitPathAndSearch } from '@/lib/report_urls';
import { useKpiFilterNavigation, useKpiListBackSearch } from '@/pages/kpi/kpi_layout';

type AffectedTestRow = components['schemas']['KPIFailureAffectedTest'];
type AffectedRepoRow = components['schemas']['KPIFailureAffectedRepo'];

const FAILURE_HERO_SKELETON = (
  <Card>
    <CardContent className="min-h-[260px] space-y-4 p-6">
      <div className="flex items-center gap-2">
        <Skeleton className="h-5 w-16 rounded-full" />
        <Skeleton className="h-5 w-24 rounded-full" />
        <Skeleton className="h-4 w-28" />
      </div>
      <div className="space-y-2">
        <Skeleton className="h-7 w-3/4" />
        <Skeleton className="h-4 w-2/3" />
      </div>
      <Skeleton className="h-20 w-full rounded-lg" />
      <div className="flex gap-2">
        <Skeleton className="h-8 w-32" />
        <Skeleton className="h-8 w-32" />
      </div>
    </CardContent>
  </Card>
);

const FAILURE_CONTEXT_SKELETON = (
  <div className="grid grid-cols-1 gap-4 lg:grid-cols-3">
    {[0, 1, 2].map((idx) => (
      <Card key={idx}>
        <CardContent className="min-h-[168px] space-y-2.5 p-5">
          <Skeleton className="h-4 w-28" />
          <Skeleton className="h-8 w-24" />
          <Skeleton className="h-4 w-44" />
          <Skeleton className="h-3.5 w-36" />
        </CardContent>
      </Card>
    ))}
  </div>
);

const FAILURE_CHART_SKELETON = (
  <Card>
    <CardContent className="min-h-[340px] space-y-3 p-6">
      <Skeleton className="h-5 w-44" />
      <Skeleton className="h-4 w-64" />
      <Skeleton className="h-60 w-full" />
    </CardContent>
  </Card>
);

const FAILURE_TABLE_SKELETON = (
  <Card className="h-full">
    <CardContent className="min-h-[300px] space-y-3 p-6">
      <Skeleton className="h-5 w-40" />
      <Skeleton className="h-4 w-60" />
      <Skeleton className="h-48 w-full" />
    </CardContent>
  </Card>
);

export default function KpiFailureDetailPage() {
  const { id } = useParams({ strict: false }) as { id?: string };
  const sigId = id ?? '';
  const { search } = useKpiFilterNavigation();
  const activeWindow = search.window ?? '30d';
  const persistentFilters = pickPersistentKpiFilters(search);
  const listBackSearch = useKpiListBackSearch('/kpi/failures', persistentFilters);

  const { data, isLoading, error, refetch } = useKpiFailureDetail(sigId, {
    ...search,
    window: activeWindow,
  });

  const isNotFoundOrBadId =
    !sigId || (error instanceof ApiError && (error.status === 404 || error.status === 400));

  const dailyChartModel = React.useMemo(
    () => buildFailureDailyTrendChartModel(data?.daily_series),
    [data?.daily_series],
  );

  const affectedTestsColumns = React.useMemo<ColumnDef<AffectedTestRow, unknown>[]>(
    () => [
      {
        id: 'test',
        header: 'Test',
        enableSorting: false,
        cell: ({ row }) => {
          const item = row.original;
          return (
            <div className="max-w-md space-y-1">
              <Link
                to="/kpi/tests/$id"
                params={{ id: item.test_id }}
                search={persistentFilters}
                className="font-medium text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
              >
                {item.full_title}
              </Link>
              <div className="truncate text-xs text-[var(--kpi-text-muted)]">
                {item.file}
                {item.zephyr_key ? ` · ${item.zephyr_key}` : ''}
              </div>
            </div>
          );
        },
      },
      {
        id: 'repo',
        header: 'Repository',
        enableSorting: false,
        cell: ({ row }) => (
          <span className="whitespace-nowrap text-xs text-[var(--kpi-text-secondary)]">
            {formatRepoDisplayName(row.original.repository)} · {row.original.framework}
          </span>
        ),
      },
      {
        id: 'fails',
        header: 'Fails',
        enableSorting: false,
        cell: ({ row }) => (
          <span className="kpi-tabular font-semibold text-[var(--kpi-text-primary)]">
            {row.original.fail_count.toLocaleString('en-US')}
          </span>
        ),
      },
      {
        id: 'runs',
        header: 'Runs',
        enableSorting: false,
        cell: ({ row }) => (
          <span className="kpi-tabular text-xs text-[var(--kpi-text-secondary)]">
            {row.original.run_count.toLocaleString('en-US')}
          </span>
        ),
      },
      {
        id: 'last_seen',
        header: 'Last seen',
        enableSorting: false,
        cell: ({ row }) => (
          <span className="kpi-tabular whitespace-nowrap text-xs text-[var(--kpi-text-muted)]">
            {formatRelativeAge(row.original.last_seen_at)}
          </span>
        ),
      },
    ],
    [persistentFilters],
  );

  const affectedReposColumns = React.useMemo<ColumnDef<AffectedRepoRow, unknown>[]>(
    () => [
      {
        id: 'repository',
        header: 'Repository',
        enableSorting: false,
        cell: ({ row }) => (
          <div className="space-y-0.5 text-xs">
            <div className="font-medium text-[var(--kpi-text-primary)]">
              {formatRepoDisplayName(row.original.repository)}
            </div>
            {shouldShowDistinctApp(row.original.repository, row.original.app) && (
              <div className="text-[var(--kpi-text-muted)]">{row.original.app}</div>
            )}
          </div>
        ),
      },
      {
        id: 'lanes',
        header: 'Lanes',
        enableSorting: false,
        cell: ({ row }) => (
          <LaneList
            lanes={row.original.lanes}
            className="font-mono text-xs text-[var(--kpi-text-secondary)]"
          />
        ),
      },
      {
        id: 'occurrences',
        header: 'Hits',
        enableSorting: false,
        cell: ({ row }) => (
          <span className="kpi-tabular font-semibold text-[var(--kpi-text-primary)]">
            {row.original.occurrence_count.toLocaleString('en-US')}
          </span>
        ),
      },
      {
        id: 'group_count',
        header: 'CI runs',
        enableSorting: false,
        cell: ({ row }) => (
          <span className="kpi-tabular text-xs text-[var(--kpi-text-secondary)]">
            {row.original.group_count.toLocaleString('en-US')}
          </span>
        ),
      },
      {
        id: 'affected_runs',
        header: 'Test runs',
        enableSorting: false,
        cell: ({ row }) => (
          <span className="kpi-tabular text-xs text-[var(--kpi-text-secondary)]">
            {row.original.affected_runs.toLocaleString('en-US')}
          </span>
        ),
      },
      {
        id: 'rate',
        header: 'Rate',
        enableSorting: false,
        cell: ({ row }) => (
          <span className="kpi-tabular whitespace-nowrap text-xs text-[var(--kpi-text-secondary)]">
            {formatAffectedRunPct(
              row.original.affected_run_pct,
              row.original.rate_per_1k,
              'test runs',
            )}
          </span>
        ),
      },
    ],
    [],
  );

  if (isNotFoundOrBadId) {
    const isBadRequest = error instanceof ApiError && error.status === 400;
    return (
      <div className="space-y-6">
        <h1 className="text-2xl font-bold tracking-tight text-[var(--kpi-text-primary)]">
          {isBadRequest ? 'Invalid signature ID' : 'Failure pattern not found'}
        </h1>
        <Card>
          <CardHeader>
            <CardTitle>
              {isBadRequest ? 'Malformed signature identifier' : 'No matching failure pattern'}
            </CardTitle>
            <CardDescription>
              {isBadRequest
                ? `The signature identifier "${sigId}" is not a valid UUID.`
                : `No failure pattern matching "${sigId}" was found in KPI records.`}
            </CardDescription>
          </CardHeader>
          <CardContent>
            <Link
              to="/kpi/failures"
              search={listBackSearch}
              className="inline-flex items-center gap-1.5 text-sm font-medium text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
            >
              <ArrowLeft className="h-4 w-4" aria-hidden="true" />
              <span>Back to failure patterns</span>
            </Link>
          </CardContent>
        </Card>
      </div>
    );
  }

  const stateBadge = data ? formatFailureStateBadge(data.state, data.quiet_days) : null;
  const breadcrumbTitle =
    data?.short_summary || data?.error_class || sigId || 'Failure pattern detail';
  const latestRunTarget =
    data?.latest_run_url && data.latest_run_url !== '/'
      ? splitPathAndSearch(data.latest_run_url)
      : null;
  const firstSeenRunTarget =
    data?.first_seen.run_url && data.first_seen.run_url !== '/'
      ? splitPathAndSearch(data.first_seen.run_url)
      : null;

  const notices = [
    ...(data?.notices ?? []),
    ...(data && data.merged_signature_ids.length > 1
      ? [
          `This pattern combines ${data.merged_signature_ids.length} merged error signatures into one canonical group.`,
        ]
      : []),
  ];

  return (
    <div className="space-y-6">
      <div className="flex min-h-8 min-w-0 flex-col gap-2 sm:flex-row sm:items-end sm:justify-between">
        <Link
          to="/kpi/failures"
          search={listBackSearch}
          className="inline-flex min-h-8 items-center gap-1.5 text-sm font-medium text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
        >
          <ArrowLeft className="h-3.5 w-3.5" aria-hidden="true" />
          <span>Back to failure patterns</span>
        </Link>
        <DataFreshness
          computedAt={data?.computed_at}
          sampleSize={data?.occurrence_count}
          sampleUnit="occurrences"
          windowValue={activeWindow}
        />
      </div>

      {notices.length > 0 && <NoticeBanner notices={notices} />}

      {/* Hero Metadata */}
      <PanelBoundary
        title="Failure pattern metadata"
        isLoading={isLoading}
        error={error}
        skeleton={FAILURE_HERO_SKELETON}
        onRetry={() => void refetch()}
      >
        {data && (
          <Card>
            <CardContent className="space-y-4 p-6">
              <div className="flex flex-wrap items-center gap-2">
                {stateBadge && <GradePill status={stateBadge.status} label={stateBadge.label} />}
                {data.category && <Badge variant="outline">{data.category}</Badge>}
                <span className="kpi-tabular text-xs text-[var(--kpi-text-muted)]">
                  Last seen {formatRelativeAge(data.last_seen_at ?? '')}
                </span>
              </div>

              <div className="min-w-0 space-y-1.5">
                <h1 className="min-w-0 break-words [overflow-wrap:anywhere] text-xl font-bold tracking-tight text-[var(--kpi-text-primary)] sm:text-2xl">
                  {stripLastLogLines(data.short_summary || data.normalized_message)}
                </h1>
                <p className="break-words text-xs text-[var(--kpi-text-secondary)]">
                  {stripLastLogLines(data.normalized_message)}
                </p>
                {(data.error_class || data.top_frame) && (
                  <p className="break-words font-mono text-xs text-[var(--kpi-text-muted)]">
                    {[data.error_class, shortFrameLocation(data.top_frame)]
                      .filter(Boolean)
                      .join(' · ')}
                  </p>
                )}
              </div>

              {data.sample_message && (
                <pre
                  tabIndex={0}
                  role="region"
                  aria-label="Sample failure message"
                  className="overflow-x-auto rounded-lg border border-[var(--kpi-divider)] bg-[var(--kpi-bg-inset)] p-3 font-mono text-xs text-[var(--kpi-text-primary)]"
                >
                  <code>{stripLastLogLines(data.sample_message) || data.sample_message}</code>
                </pre>
              )}

              <div className="flex flex-wrap items-center gap-2">
                {latestRunTarget && (
                  <Link
                    to={latestRunTarget.pathname}
                    search={latestRunTarget.search}
                    className="inline-flex min-h-8 items-center gap-1.5 rounded-md border border-[var(--kpi-control-border)] bg-[var(--kpi-bg-card)] px-3 py-1 text-xs font-medium text-[var(--kpi-text-primary)] transition-colors hover:bg-[var(--kpi-bg-subtle)]"
                  >
                    <span>View latest run</span>
                    <ArrowRight className="h-3.5 w-3.5" aria-hidden="true" />
                  </Link>
                )}
                <Link
                  to="/kpi/failures"
                  search={listBackSearch}
                  className="inline-flex min-h-8 items-center gap-1.5 px-2 py-1 text-xs font-medium text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
                >
                  <ArrowLeft className="h-3.5 w-3.5" aria-hidden="true" />
                  <span>All failure patterns</span>
                </Link>
              </div>
            </CardContent>
          </Card>
        )}
      </PanelBoundary>

      {/* 3 Context Cards: Impact, First seen, Latest AI verdict */}
      <PanelBoundary
        title="Pattern context"
        isLoading={isLoading}
        error={error}
        skeleton={FAILURE_CONTEXT_SKELETON}
        onRetry={() => void refetch()}
      >
        {data && (
          <div className="grid grid-cols-1 gap-4 lg:grid-cols-3">
            <Card>
              <CardHeader className="pb-2">
                <CardTitle>Impact</CardTitle>
              </CardHeader>
              <CardContent className="space-y-1.5 text-xs">
                <div className="kpi-tabular text-3xl font-bold text-[var(--kpi-text-primary)]">
                  {data.occurrence_count.toLocaleString('en-US')}{' '}
                  {data.occurrence_count === 1 ? 'hit' : 'hits'}
                </div>
                <p className="kpi-tabular text-[var(--kpi-text-secondary)]">
                  {data.group_count.toLocaleString('en-US')} CI{' '}
                  {data.group_count === 1 ? 'run' : 'runs'} ·{' '}
                  {data.affected_test_count.toLocaleString('en-US')}{' '}
                  {data.affected_test_count === 1 ? 'test' : 'tests'} ·{' '}
                  {formatAffectedRunPct(data.affected_run_pct, data.rate_per_1k, 'test runs')}
                </p>
                <p className="kpi-tabular text-[var(--kpi-text-muted)]">
                  Last 7 days: {data.occurrences_7d.toLocaleString('en-US')}{' '}
                  {data.occurrences_7d === 1 ? 'hit' : 'hits'} across{' '}
                  {(data.group_count_7d ?? 0).toLocaleString('en-US')} CI{' '}
                  {(data.group_count_7d ?? 0) === 1 ? 'run' : 'runs'} (
                  {data.affected_runs_7d.toLocaleString('en-US')} test{' '}
                  {data.affected_runs_7d === 1 ? 'run' : 'runs'})
                </p>
              </CardContent>
            </Card>

            <Card>
              <CardHeader className="pb-2">
                <CardTitle>First seen</CardTitle>
              </CardHeader>
              <CardContent className="space-y-2 text-xs">
                <div className="kpi-tabular text-lg font-semibold text-[var(--kpi-text-primary)]">
                  {formatRelativeAge(data.first_seen.first_seen_at)}
                </div>
                <div className="flex flex-wrap items-center gap-1.5 text-[var(--kpi-text-muted)]">
                  {data.first_seen.repository && (
                    <span>{formatRepoDisplayName(data.first_seen.repository)}</span>
                  )}
                  {data.first_seen.lane && (
                    <span className="font-mono">· {data.first_seen.lane}</span>
                  )}
                  {data.first_seen.branch && <span>· {data.first_seen.branch}</span>}
                  {data.first_seen.commit_sha && (
                    <span className="kpi-tabular">· {shortSHA(data.first_seen.commit_sha)}</span>
                  )}
                  {data.first_seen.gh_pr_number !== null && (
                    <span className="kpi-tabular">· PR #{data.first_seen.gh_pr_number}</span>
                  )}
                </div>
                {data.pr_numbers.length > 0 && (
                  <div className="flex flex-wrap items-center gap-1">
                    {data.pr_numbers.slice(0, 6).map((pr) => (
                      <Badge key={pr} variant="outline" className="kpi-tabular">
                        PR #{pr}
                      </Badge>
                    ))}
                  </div>
                )}
                {firstSeenRunTarget && (
                  <Link
                    to={firstSeenRunTarget.pathname}
                    search={firstSeenRunTarget.search}
                    className="inline-flex items-center gap-1 font-medium text-[var(--kpi-link)] hover:underline"
                  >
                    <span>View first run</span>
                    <ArrowRight className="h-3 w-3" aria-hidden="true" />
                  </Link>
                )}
              </CardContent>
            </Card>

            <Card>
              <CardHeader className="pb-2">
                <CardTitle>Latest AI verdict</CardTitle>
              </CardHeader>
              <CardContent className="space-y-2 text-xs">
                {data.latest_verdict ? (
                  <>
                    <div className="flex flex-wrap items-center gap-2">
                      <Badge variant="outline">
                        {formatTriageOutcomeBadge(data.latest_verdict.label).label}
                      </Badge>
                      <span className="kpi-tabular text-[var(--kpi-text-muted)]">
                        {formatConfidencePercent(data.latest_verdict.confidence)} ·{' '}
                        {formatRelativeAge(data.latest_verdict.created_at)}
                      </span>
                    </div>
                    {data.latest_verdict.summary && (
                      <p className="text-[var(--kpi-text-secondary)]">
                        {data.latest_verdict.summary}
                      </p>
                    )}
                    <div className="text-[var(--kpi-text-muted)]">
                      {[
                        data.latest_verdict.rule,
                        data.latest_verdict.decided_by,
                        data.latest_verdict.model,
                      ]
                        .filter(Boolean)
                        .join(' · ')}
                    </div>
                    {isSafeHttpUrl(data.latest_verdict.triage_url) && (
                      <a
                        href={data.latest_verdict.triage_url ?? undefined}
                        target="_blank"
                        rel="noopener noreferrer"
                        className="inline-flex items-center gap-1 font-medium text-[var(--kpi-link)] hover:underline"
                      >
                        <span>GitHub run</span>
                        <ExternalLink className="h-3 w-3" aria-hidden="true" />
                      </a>
                    )}
                  </>
                ) : (
                  <div className="space-y-1">
                    <Badge variant="outline">Not triaged</Badge>
                    <p className="text-[var(--kpi-text-muted)]">
                      No AI triage verdict recorded for this signature yet.
                    </p>
                  </div>
                )}
              </CardContent>
            </Card>
          </div>
        )}
      </PanelBoundary>

      {/* Daily Activity Chart (LazyTrendChart) */}
      <PanelBoundary
        title="Daily failure activity"
        isLoading={isLoading}
        error={error}
        skeleton={FAILURE_CHART_SKELETON}
        onRetry={() => void refetch()}
      >
        <LazyTrendChart
          title="Daily failure activity"
          subtitle="Daily failure occurrences in this window"
          ariaLabel={`Daily failure occurrences for ${breadcrumbTitle}`}
          series={dailyChartModel.series}
          data={dailyChartModel.data}
          valueUnit="count"
          tableCaption="Daily failure activity counts"
        />
      </PanelBoundary>

      {/* Affected Tests & Affected Repositories */}
      <div className="space-y-4">
        <div className="min-w-0">
          <PanelBoundary
            title="Affected tests"
            isLoading={isLoading}
            error={error}
            skeleton={FAILURE_TABLE_SKELETON}
            onRetry={() => void refetch()}
          >
            <Card className="h-full">
              <CardHeader>
                <CardTitle>Affected tests</CardTitle>
                <CardDescription>
                  Tests that hit this failure signature in the selected window
                </CardDescription>
              </CardHeader>
              <CardContent className="space-y-3">
                {data?.affected_tests_truncated && (
                  <NoticeBanner
                    notices={[
                      `Showing top ${data.affected_tests_limit.toLocaleString('en-US')} of ${data.affected_test_count.toLocaleString('en-US')} affected ${data.affected_test_count === 1 ? 'test' : 'tests'} in this window.`,
                    ]}
                  />
                )}
                <KpiDataTable
                  data={data?.affected_tests ?? []}
                  columns={affectedTestsColumns}
                  caption="Tests affected by this failure signature"
                  emptyMessage="No affected tests recorded in this window."
                />
              </CardContent>
            </Card>
          </PanelBoundary>
        </div>

        <div className="min-w-0">
          <PanelBoundary
            title="Affected repositories"
            isLoading={isLoading}
            error={error}
            skeleton={FAILURE_TABLE_SKELETON}
            onRetry={() => void refetch()}
          >
            <Card className="h-full">
              <CardHeader>
                <CardTitle>Affected repositories</CardTitle>
                <CardDescription>Breakdown across repositories and CI lanes</CardDescription>
              </CardHeader>
              <CardContent>
                <KpiDataTable
                  data={data?.affected_repos ?? []}
                  columns={affectedReposColumns}
                  caption="Repositories affected by this failure signature"
                  emptyMessage="No affected repositories recorded in this window."
                />
              </CardContent>
            </Card>
          </PanelBoundary>
        </div>
      </div>
    </div>
  );
}
