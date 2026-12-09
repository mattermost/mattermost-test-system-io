import * as React from 'react';
import { Link } from '@tanstack/react-router';
import type { ColumnDef } from '@tanstack/react-table';
import { ArrowRight, Info, X } from 'lucide-react';
import type { components } from '@/types/kpi.generated';
import { pickPersistentKpiFilters, type FalseRedSearch } from '@/schemas/search_params';
import { useKpiFalseRed } from '@/services/kpi';
import { CursorPaginationBar, useCursorPagination } from '@/components/kpi/cursor_pagination_bar';
import { DataFreshness } from '@/components/kpi/data_freshness';
import { GradePill } from '@/components/kpi/grade_pill';
import { KpiDataTable } from '@/components/kpi/kpi_data_table';
import { NoticeBanner } from '@/components/kpi/notice_banner';
import { PanelBoundary } from '@/components/kpi/panel_boundary';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import {
  buildFalseRedMixSegments,
  buildKpiScopeParts,
  computeKpiBarLayout,
  formatFalseRedReasonLabel,
  formatGradeDisplayValue,
  formatRelativeAge,
  getDirectionTone,
  isDisplayableDirection,
  KPI_DIRECTION_TEXT_CLASSES,
  KPI_STATUS_BAR_COLORS,
  matchesRepoSlug,
} from '@/lib/kpi_bar';
import { formatRepoDisplayName, shortSHA, splitPathAndSearch } from '@/lib/report_urls';
import { useKpiFilterNavigation } from '@/pages/kpi/kpi_layout';
import { cn } from '@/lib/utils';

type FalseRedRepoRow = components['schemas']['KPIFalseRedRepoRow'];
type RedPRLaneRow = components['schemas']['KPIRedPRLaneRow'];

const FROM_PRS_COOKIE_NAME = 'tsio_kpi_from';

function hasFromPrsCookie(): boolean {
  if (typeof document === 'undefined') return false;
  return document.cookie.split(';').some((c) => c.trim() === `${FROM_PRS_COOKIE_NAME}=prs`);
}

function clearFromPrsCookie(): void {
  if (typeof document === 'undefined') return;
  const secureAttr =
    typeof window !== 'undefined' && window.location?.protocol === 'https:' ? '; Secure' : '';
  document.cookie = `${FROM_PRS_COOKIE_NAME}=; Path=/; Max-Age=0; SameSite=Lax${secureAttr}`;
}

function sanitizeFalseRedDefinition(text: string | null | undefined): string {
  if (!text) return '';
  return text.replace(/\(\s*lower bound\s*\)/gi, '(minimum estimate)');
}

export default function KpiFalseRedPage() {
  const { search, updateFilters, setCursor } = useKpiFilterNavigation();
  const falseRedSearch = search as FalseRedSearch;

  const activeWindow = falseRedSearch.window ?? '30d';
  const activeRepo = falseRedSearch.repo ?? '';
  const activeLimit = falseRedSearch.limit ?? 25;
  const activeCause = falseRedSearch.cause;
  const persistentFilters = pickPersistentKpiFilters(falseRedSearch);
  const [fromPrsCookie, setFromPrsCookie] = React.useState<boolean>(() => hasFromPrsCookie());
  const fromPrs = falseRedSearch.from === 'prs' || fromPrsCookie;
  const [bannerDismissed, setBannerDismissed] = React.useState(false);

  React.useEffect(() => {
    if (fromPrsCookie) {
      clearFromPrsCookie();
    }
  }, [fromPrsCookie]);

  React.useEffect(() => {
    if (falseRedSearch.from === 'prs') {
      setBannerDismissed(false);
    }
  }, [falseRedSearch.from]);

  const { data, isLoading, error, refetch } = useKpiFalseRed({
    ...falseRedSearch,
    window: activeWindow,
    limit: activeLimit,
  });

  const cursorResetKey = React.useMemo(
    () =>
      JSON.stringify({
        app: falseRedSearch.app ?? '',
        repo: activeRepo,
        stage: falseRedSearch.stage ?? '',
        window: activeWindow,
        platform: falseRedSearch.platform ?? '',
        lane: falseRedSearch.lane ?? '',
        cause: activeCause ?? '',
        limit: activeLimit,
      }),
    [
      activeCause,
      activeLimit,
      activeRepo,
      activeWindow,
      falseRedSearch.app,
      falseRedSearch.lane,
      falseRedSearch.platform,
      falseRedSearch.stage,
    ],
  );

  const pagination = useCursorPagination(
    cursorResetKey,
    falseRedSearch.cursor,
    setCursor,
    data?.false_reds.prev_cursor,
  );

  const scopeParts = React.useMemo(
    () => buildKpiScopeParts(activeRepo, falseRedSearch.platform, falseRedSearch.lane),
    [activeRepo, falseRedSearch.lane, falseRedSearch.platform],
  );

  const hero = data?.hero;
  const heroBar = hero
    ? computeKpiBarLayout(hero.false_red_rate, {
        metric: 'pr_false_red_rate',
        threshold: hero.grade.target || 5,
        unit: 'percent',
        direction: 'lte',
      })
    : null;
  const heroDirectionTone = hero ? getDirectionTone(hero.direction_label) : 'muted';
  const targetThreshold = hero?.grade.target || 5;

  const unsettledCount = data?.unsettled_red_lanes ?? 0;
  const settledHours = data?.settled_after_hours ?? 24;
  const combinedNotices = React.useMemo(() => {
    const list: string[] = [...(data?.notices ?? [])];
    if (unsettledCount > 0) {
      const noun = unsettledCount === 1 ? 'run is' : 'runs are';
      list.push(
        `${unsettledCount.toLocaleString('en-US')} red PR ${noun} under ${settledHours}h old (still settling) and excluded from the minimum false-red rate.`,
      );
    }
    return list;
  }, [data?.notices, settledHours, unsettledCount]);

  const byRepoRows = data?.by_repo ?? [];
  const byRepoColumns = React.useMemo<ColumnDef<FalseRedRepoRow, unknown>[]>(
    () => [
      {
        id: 'repository',
        header: 'Repository',
        enableSorting: false,
        cell: ({ row }) => {
          const item = row.original;
          return (
            <div>
              <Link
                to="/kpi"
                search={{
                  ...persistentFilters,
                  repo: item.repository,
                  platform: undefined,
                  lane: undefined,
                }}
                className="font-semibold text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
              >
                {item.display_name || formatRepoDisplayName(item.repository)}
              </Link>
              <div className="text-xs text-[var(--kpi-text-muted)]">{item.repository}</div>
            </div>
          );
        },
      },
      {
        id: 'false_red_rate',
        header: 'False-red rate',
        enableSorting: false,
        cell: ({ row }) => {
          const item = row.original;
          const isOff = item.grade.status === 'off_track';
          return (
            <span
              className={cn(
                'kpi-tabular font-semibold',
                isOff ? 'text-[var(--kpi-of-fg)]' : 'text-[var(--kpi-text-primary)]',
              )}
            >
              {formatGradeDisplayValue({ value: item.false_red_rate }, 'percent')}
            </span>
          );
        },
      },
      {
        id: 'settled_false_red_lanes',
        header: 'False reds',
        enableSorting: false,
        cell: ({ row }) => (
          <span className="kpi-tabular">
            {row.original.settled_false_red_lanes.toLocaleString('en-US')}
          </span>
        ),
      },
      {
        id: 'settled_red_lanes',
        header: 'Red PR runs',
        enableSorting: false,
        cell: ({ row }) => {
          const item = row.original;
          return (
            <div className="kpi-tabular">
              <span>{item.settled_red_lanes.toLocaleString('en-US')}</span>
              {item.unsettled_red_lanes > 0 && (
                <div className="text-xs text-[var(--kpi-text-muted)]">
                  +{item.unsettled_red_lanes.toLocaleString('en-US')} unsettled
                </div>
              )}
            </div>
          );
        },
      },
      {
        id: 'status',
        header: 'Status',
        enableSorting: false,
        cell: ({ row }) => <GradePill grade={row.original.grade} />,
      },
      {
        id: 'reports_href',
        header: '',
        enableSorting: false,
        cell: ({ row }) => {
          const target = splitPathAndSearch(row.original.reports_href);
          return (
            <Link
              to={target.pathname}
              search={target.search}
              className="inline-flex items-center gap-1 whitespace-nowrap text-xs font-medium text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
            >
              <span>Red runs in Reports</span>
              <ArrowRight className="h-3.5 w-3.5" aria-hidden="true" />
            </Link>
          );
        },
      },
    ],
    [persistentFilters],
  );

  const mixModel = React.useMemo(
    () =>
      buildFalseRedMixSegments(
        data?.reason_mix ?? {
          went_green_on_rerun: 0,
          failing_elsewhere: 0,
          other: 0,
          total: 0,
        },
        data?.attribution ?? [],
      ),
    [data?.attribution, data?.reason_mix],
  );

  const falseRedRows = data?.false_reds.items ?? [];
  const falseRedPageColumns = React.useMemo<ColumnDef<RedPRLaneRow, unknown>[]>(
    () => [
      {
        id: 'pr_commit',
        header: 'PR and commit',
        enableSorting: false,
        cell: ({ row }) => {
          const item = row.original;
          const runTarget = splitPathAndSearch(item.run_url);
          const prLabel = item.gh_pr_number > 0 ? `#${item.gh_pr_number}` : item.branch;
          return (
            <div className="space-y-0.5">
              <Link
                to={runTarget.pathname}
                search={runTarget.search}
                className="font-medium text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
              >
                {prLabel}
              </Link>
              <div className="kpi-tabular text-xs text-[var(--kpi-text-muted)]">
                {shortSHA(item.commit_sha)}
              </div>
            </div>
          );
        },
      },
      {
        id: 'lane',
        header: 'Lane',
        enableSorting: false,
        cell: ({ row }) => {
          const item = row.original;
          return (
            <div className="space-y-0.5">
              <div className="whitespace-nowrap font-medium text-[var(--kpi-text-primary)]">
                {item.lane}
              </div>
              <div className="text-xs text-[var(--kpi-text-muted)]">
                {formatRepoDisplayName(item.repository)}
                {item.platform ? ` · ${item.platform}` : ''}
              </div>
            </div>
          );
        },
      },
      {
        id: 'flaky_tests',
        header: 'Reason & flaky tests',
        enableSorting: false,
        cell: ({ row }) => {
          const item = row.original;
          const tests = item.flaky_tests ?? [];
          const isFlakyReason =
            item.cause === 'flaky_rerun' || item.reason === 'went_green_on_rerun';
          return (
            <div className="space-y-1">
              <Badge variant={isFlakyReason ? 'rk' : 'secondary'}>
                {formatFalseRedReasonLabel(item.cause || item.reason)}
              </Badge>
              {tests.length > 0 && (
                <div className="flex flex-wrap gap-x-2 gap-y-0.5 text-xs">
                  {tests.map((test) => (
                    <Link
                      key={test.test_id}
                      to="/kpi/tests/$id"
                      params={{ id: test.test_id }}
                      search={persistentFilters}
                      className="text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
                    >
                      {test.full_title}
                    </Link>
                  ))}
                </div>
              )}
            </div>
          );
        },
      },
      {
        id: 'when',
        header: 'When',
        enableSorting: false,
        cell: ({ row }) => {
          const item = row.original;
          return (
            <div className="space-y-1 whitespace-nowrap">
              <div className="kpi-tabular text-xs text-[var(--kpi-text-secondary)]">
                {formatRelativeAge(item.created_at)}
              </div>
              {!item.settled && <Badge variant="outline">Pending (&lt;24h)</Badge>}
            </div>
          );
        },
      },
    ],
    [persistentFilters],
  );

  const testsBehind = data?.tests_behind_false_reds ?? [];
  const falseRedsTotalCount = data?.false_reds.total_count ?? 0;
  const falseRedsHasNext = data?.false_reds.has_next ?? false;
  const falseRedsNextCursor = data?.false_reds.next_cursor ?? null;

  const isInapplicablePlatform =
    Boolean(falseRedSearch.platform) &&
    activeRepo !== '' &&
    !matchesRepoSlug(activeRepo, 'mattermost/mattermost-mobile');
  const dataFreshnessEmptyLabel = isInapplicablePlatform
    ? 'Not applicable'
    : hero?.grade.status === 'not_applicable'
      ? 'Not applicable'
      : undefined;

  return (
    <div className="space-y-6">
      <div className="flex flex-col gap-2 sm:flex-row sm:items-end sm:justify-between">
        <div className="space-y-1">
          <h1 className="text-2xl font-bold tracking-tight text-[var(--kpi-text-primary)]">
            PR false-red rate
          </h1>
        </div>
        <DataFreshness
          computedAt={data?.computed_at}
          sampleSize={data?.sample_size}
          sampleUnit="runs"
          windowValue={activeWindow}
          emptyLabel={dataFreshnessEmptyLabel}
        />
      </div>

      {fromPrs && !bannerDismissed && (
        <div
          role="status"
          aria-live="polite"
          className="kpi-banner flex items-start justify-between gap-3 rounded-lg border border-[var(--kpi-banner-info-border)] bg-[var(--kpi-banner-info-bg)] px-4 py-3 text-sm text-[var(--kpi-banner-info-fg)]"
        >
          <div className="flex items-start gap-2.5">
            <Info className="mt-0.5 h-4 w-4 shrink-0" aria-hidden="true" />
            <p>
              Looking for PR E2E? It is now split three ways: this page,{' '}
              <Link
                to="/kpi/triage"
                search={persistentFilters}
                className="font-semibold underline hover:opacity-80"
              >
                AI triage
              </Link>
              , and the red PR runs list in{' '}
              <Link
                to="/reports"
                search={{ event: 'pr', status: 'failed' }}
                className="font-semibold underline hover:opacity-80"
              >
                Reports
              </Link>
              .
            </p>
          </div>
          <button
            type="button"
            onClick={() => {
              setBannerDismissed(true);
              setFromPrsCookie(false);
              clearFromPrsCookie();
              if (falseRedSearch.from !== undefined) {
                updateFilters({ from: undefined });
              }
            }}
            aria-label="Dismiss notice"
            className="inline-flex min-h-7 min-w-7 shrink-0 cursor-pointer items-center justify-center rounded p-1 transition-opacity hover:opacity-80"
          >
            <X className="h-4 w-4" aria-hidden="true" />
          </button>
        </div>
      )}

      {(scopeParts.length > 0 || activeCause) && (
        <div className="flex flex-wrap items-center gap-2.5 text-xs text-[var(--kpi-text-muted)]">
          {scopeParts.length > 0 && (
            <>
              <span>Scoped to {scopeParts.join(' · ')}</span>
              <button
                type="button"
                onClick={() =>
                  updateFilters({
                    repo: undefined,
                    platform: undefined,
                    lane: undefined,
                  })
                }
                className="cursor-pointer font-medium text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
              >
                Clear scope
              </button>
            </>
          )}
          {activeCause && (
            <Button variant="outline" size="sm" onClick={() => updateFilters({ cause: undefined })}>
              <span>Cause: {formatFalseRedReasonLabel(activeCause)}</span>
              <X className="h-3.5 w-3.5" aria-hidden="true" />
            </Button>
          )}
        </div>
      )}

      {combinedNotices.length > 0 && <NoticeBanner notices={combinedNotices} />}

      {/* Hero Card + "What's a false red?" */}
      <PanelBoundary
        title="PR false-red rate"
        isLoading={isLoading}
        error={error}
        onRetry={() => void refetch()}
      >
        {hero && (
          <Card>
            <CardContent className="flex flex-col gap-6 p-6 lg:flex-row lg:items-start lg:justify-between">
              <div className="min-w-0 flex-1 space-y-3">
                <div className="flex flex-wrap items-center gap-2.5">
                  <GradePill grade={hero.grade} />
                </div>

                <div className="flex flex-wrap items-baseline gap-3">
                  <span className="kpi-tabular text-4xl font-bold tracking-tight text-[var(--kpi-text-primary)] sm:text-5xl">
                    {formatGradeDisplayValue({ value: hero.false_red_rate }, 'percent')}
                  </span>
                  <span className="kpi-tabular text-sm text-[var(--kpi-text-secondary)]">
                    {hero.settled_false_red_lanes} false{' '}
                    {hero.settled_false_red_lanes === 1 ? 'red' : 'reds'} across{' '}
                    {hero.settled_red_lanes} settled red PR{' '}
                    {hero.settled_red_lanes === 1 ? 'run' : 'runs'}
                  </span>
                </div>

                <p className="kpi-tabular text-sm text-[var(--kpi-text-secondary)]">
                  Target {targetThreshold}% or less
                  {hero.grade.gap_text ? ` · ${hero.grade.gap_text}` : ''}
                </p>

                {heroBar && (
                  <div
                    aria-hidden="true"
                    className="relative h-2.5 w-full max-w-lg rounded bg-[var(--kpi-border)]"
                  >
                    <div
                      className={cn(
                        'h-full rounded transition-all',
                        KPI_STATUS_BAR_COLORS[hero.grade.status],
                      )}
                      style={{ width: `${heroBar.fillPercent}%` }}
                    />
                    <span
                      className="absolute -top-1 h-4.5 w-[3px] rounded-xs bg-[var(--kpi-target-marker)]"
                      style={{ left: heroBar.targetLeftCss }}
                    />
                  </div>
                )}

                {(hero.comparison_text || isDisplayableDirection(hero.direction_label)) && (
                  <p className="kpi-tabular text-sm text-[var(--kpi-text-primary)]">
                    {hero.comparison_text}
                    {hero.comparison_text && isDisplayableDirection(hero.direction_label)
                      ? ' · '
                      : ''}
                    {isDisplayableDirection(hero.direction_label) && (
                      <span className={KPI_DIRECTION_TEXT_CLASSES[heroDirectionTone]}>
                        {hero.direction_label}
                      </span>
                    )}
                  </p>
                )}
              </div>

              <aside className="w-full shrink-0 space-y-2.5 rounded-xl border border-[var(--kpi-border)] bg-[var(--kpi-bg-inset)] p-4 lg:w-[360px]">
                <h2 className="text-xs font-bold tracking-wide text-[var(--kpi-text-primary)] uppercase">
                  What&apos;s a false red?
                </h2>
                <p className="text-xs leading-relaxed text-[var(--kpi-text-secondary)]">
                  A PR run that went E2E red, then passed on rerun with no code change. The test
                  failed the run, not the PR change. Lower is better.
                </p>
                {hero.definition && (
                  <p className="text-xs leading-relaxed text-[var(--kpi-text-muted)]">
                    {sanitizeFalseRedDefinition(hero.definition)}
                  </p>
                )}
                <p className="kpi-tabular text-xs text-[var(--kpi-text-muted)]">
                  {hero.still_red_lanes.toLocaleString('en-US')} still red ·{' '}
                  {data?.is_lower_bound
                    ? 'Minimum estimate (some red PRs have not been rerun yet)'
                    : 'All red PRs settled'}
                </p>
              </aside>
            </CardContent>
          </Card>
        )}
      </PanelBoundary>

      {/* By repo */}
      <PanelBoundary
        title="By repo"
        isLoading={isLoading}
        error={error}
        onRetry={() => void refetch()}
      >
        <Card>
          <CardHeader>
            <CardTitle>By repo</CardTitle>
            <CardDescription>Settled false-red rate per repository in this window</CardDescription>
          </CardHeader>
          <CardContent>
            <KpiDataTable
              data={byRepoRows}
              columns={byRepoColumns}
              caption="PR false-red rate by repository"
              emptyMessage="No repository breakdown recorded in this window."
            />
          </CardContent>
        </Card>
      </PanelBoundary>

      {/* 3-Way Attribution Breakdown */}
      <PanelBoundary
        title="Red PR run attribution"
        isLoading={isLoading}
        error={error}
        onRetry={() => void refetch()}
      >
        <Card>
          <CardHeader>
            <div className="flex flex-wrap items-baseline justify-between gap-2">
              <CardTitle>
                Why the {mixModel.total.toLocaleString('en-US')} red PR runs failed
              </CardTitle>
              <CardDescription className="kpi-tabular">
                {(hero?.still_red_lanes ?? 0).toLocaleString('en-US')} still red · each card opens
                the matching runs in Reports
              </CardDescription>
            </div>
          </CardHeader>
          <CardContent className="space-y-4">
            {mixModel.total === 0 ? (
              <p className="text-sm text-[var(--kpi-text-muted)]">
                No red PR runs recorded in this window.
              </p>
            ) : (
              <>
                <div
                  role="img"
                  aria-label={mixModel.ariaLabel}
                  className="flex h-4 w-full overflow-hidden rounded-md bg-[var(--kpi-bg-subtle)]"
                >
                  {mixModel.segments.map((seg) =>
                    seg.count > 0 ? (
                      <div
                        key={seg.cause}
                        className={cn('h-full transition-all', seg.barClass)}
                        style={{ width: `${seg.widthPercent}%` }}
                      />
                    ) : null,
                  )}
                </div>

                <details className="rounded-lg border border-[var(--kpi-divider)] bg-[var(--kpi-bg-inset)] px-3 py-2 text-xs">
                  <summary className="cursor-pointer font-medium text-[var(--kpi-link)] select-none">
                    View as table
                  </summary>
                  <div
                    tabIndex={0}
                    role="region"
                    aria-label="Red PR run failure breakdown"
                    className="mt-2 overflow-x-auto"
                  >
                    <table className="kpi-tabular w-full border-collapse text-left text-xs">
                      <caption className="visually-hidden">
                        Red PR run failure attribution breakdown
                      </caption>
                      <thead>
                        <tr className="border-b border-[var(--kpi-divider)] text-[var(--kpi-text-muted)]">
                          <th scope="col" className="py-1.5 pr-4 font-semibold">
                            Cause
                          </th>
                          <th scope="col" className="py-1.5 pr-4 font-semibold">
                            Runs
                          </th>
                          <th scope="col" className="py-1.5 pr-4 font-semibold">
                            Share
                          </th>
                          <th scope="col" className="py-1.5 font-semibold">
                            Description
                          </th>
                        </tr>
                      </thead>
                      <tbody>
                        {mixModel.segments.map((seg) => (
                          <tr
                            key={seg.cause}
                            className="border-b border-[var(--kpi-divider)] last:border-0"
                          >
                            <th
                              scope="row"
                              className="py-1.5 pr-4 font-medium text-[var(--kpi-text-primary)] whitespace-nowrap"
                            >
                              {seg.label}
                            </th>
                            <td className="py-1.5 pr-4 text-[var(--kpi-text-secondary)]">
                              {seg.count.toLocaleString('en-US')}
                            </td>
                            <td className="py-1.5 pr-4 text-[var(--kpi-text-secondary)]">
                              {seg.sharePercent}%
                            </td>
                            <td className="py-1.5 text-[var(--kpi-text-muted)]">
                              {seg.description}
                            </td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </div>
                </details>
              </>
            )}

            <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
              {mixModel.segments.map((seg) => {
                const reportsTarget = splitPathAndSearch(seg.reportsHref);
                const isFiltered = activeCause === seg.cause;
                return (
                  <div
                    key={seg.cause}
                    className={cn(
                      'flex flex-col justify-between gap-3 rounded-xl border p-4 transition-colors',
                      isFiltered
                        ? 'border-[var(--kpi-link)] bg-[var(--kpi-bg-inset)]'
                        : 'border-[var(--kpi-border)] bg-[var(--kpi-bg-card)]',
                    )}
                  >
                    <Link
                      to={reportsTarget.pathname}
                      search={reportsTarget.search}
                      className="group block space-y-2 rounded focus-visible:outline-offset-4"
                    >
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <span className="inline-flex items-center gap-2 text-xs font-semibold text-[var(--kpi-text-primary)]">
                          <span
                            aria-hidden="true"
                            className={cn(
                              'inline-block h-2.5 w-2.5 shrink-0 rounded-xs',
                              seg.swatchClass,
                            )}
                          />
                          <span className="group-hover:text-[var(--kpi-link)] group-hover:underline">
                            {seg.label}
                          </span>
                        </span>
                        {seg.isFalseRedBucket && <Badge variant="rk">Counts as false red</Badge>}
                      </div>

                      <p className="kpi-tabular text-2xl font-bold text-[var(--kpi-text-primary)]">
                        {seg.countShareLabel}
                      </p>

                      <p className="text-xs text-[var(--kpi-text-muted)]">{seg.description}</p>
                    </Link>

                    <div className="flex flex-wrap items-center justify-between gap-2 border-t border-[var(--kpi-divider)] pt-2">
                      <button
                        type="button"
                        aria-pressed={isFiltered}
                        onClick={() => updateFilters({ cause: isFiltered ? undefined : seg.cause })}
                        className={cn(
                          'min-h-7 cursor-pointer rounded-md px-2 py-0.5 text-xs font-medium transition-colors',
                          isFiltered
                            ? 'bg-[var(--kpi-nav-active-bg)] text-[var(--kpi-nav-active-fg)] font-semibold'
                            : 'text-[var(--kpi-text-secondary)] hover:bg-[var(--kpi-bg-subtle)] hover:text-[var(--kpi-text-primary)]',
                        )}
                      >
                        {isFiltered ? 'Filtering table ✓' : 'Filter table'}
                      </button>

                      <Link
                        to={reportsTarget.pathname}
                        search={reportsTarget.search}
                        className="inline-flex items-center gap-1 text-xs font-medium text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
                      >
                        <span>Reports</span>
                        <ArrowRight className="h-3 w-3" aria-hidden="true" />
                      </Link>
                    </div>
                  </div>
                );
              })}
            </div>
          </CardContent>
        </Card>
      </PanelBoundary>

      {/* Bottom 2-column row: False reds this period + Tests behind false reds */}
      <div className="grid grid-cols-1 gap-4 xl:grid-cols-12">
        <div className="min-w-0 xl:col-span-7">
          <PanelBoundary
            title="Red PR runs this period"
            isLoading={isLoading}
            error={error}
            onRetry={() => void refetch()}
          >
            <Card className="flex h-full flex-col justify-between">
              <CardHeader>
                <div className="flex flex-wrap items-baseline justify-between gap-2">
                  <CardTitle>Red PR runs this period</CardTitle>
                  <CardDescription>
                    {activeCause
                      ? `Filtered by ${formatFalseRedReasonLabel(activeCause)}`
                      : 'Red PR runs recorded in this window'}
                  </CardDescription>
                </div>
              </CardHeader>
              <CardContent className="space-y-4">
                <KpiDataTable
                  data={falseRedRows}
                  columns={falseRedPageColumns}
                  caption="Red PR runs and false reds this period"
                  emptyMessage="No matching red PR runs in this window."
                />

                <CursorPaginationBar
                  itemCount={falseRedRows.length}
                  totalCount={falseRedsTotalCount}
                  pageIndex={pagination.pageIndex}
                  pageSize={activeLimit}
                  hasPrevious={pagination.hasPrevious}
                  hasNext={
                    falseRedsHasNext &&
                    Boolean(falseRedsNextCursor) &&
                    (falseRedsTotalCount === 0 ||
                      (pagination.pageIndex ?? 0) * activeLimit + falseRedRows.length <
                        falseRedsTotalCount)
                  }
                  onPrevious={pagination.goPrevious}
                  onNext={() => pagination.goNext(falseRedsNextCursor)}
                  onPageSizeChange={(limit) => updateFilters({ limit })}
                />
              </CardContent>
            </Card>
          </PanelBoundary>
        </div>

        <div className="min-w-0 xl:col-span-5">
          <PanelBoundary
            title="Tests behind false reds"
            isLoading={isLoading}
            error={error}
            onRetry={() => void refetch()}
          >
            <Card className="flex h-full flex-col justify-between">
              <div>
                <CardHeader>
                  <CardTitle>Tests behind false reds</CardTitle>
                  <CardDescription>Fixing these removes false reds at the source</CardDescription>
                </CardHeader>
                <CardContent>
                  {testsBehind.length === 0 ? (
                    <p className="text-sm text-[var(--kpi-text-muted)]">
                      No flaky tests linked to false reds in this window.
                    </p>
                  ) : (
                    <ul className="divide-y divide-[var(--kpi-divider)]">
                      {testsBehind.map((item) => (
                        <li key={item.test_id} className="space-y-1 py-3 first:pt-0 last:pb-0">
                          <Link
                            to="/kpi/tests/$id"
                            params={{ id: item.test_id }}
                            search={persistentFilters}
                            className="block text-sm font-medium text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
                          >
                            {item.full_title}
                          </Link>
                          <p className="kpi-tabular break-words text-xs text-[var(--kpi-text-muted)]">
                            {item.file} · {formatRepoDisplayName(item.repository)} ·{' '}
                            {item.false_reds.toLocaleString('en-US')} false{' '}
                            {item.false_reds === 1 ? 'red' : 'reds'} ·{' '}
                            {item.runs_count.toLocaleString('en-US')}{' '}
                            {item.runs_count === 1 ? 'run' : 'runs'}
                          </p>
                        </li>
                      ))}
                    </ul>
                  )}
                </CardContent>
              </div>

              <div className="px-6 pb-5 pt-2">
                <Link
                  to="/kpi/flaky"
                  search={persistentFilters}
                  className="inline-flex items-center gap-1 text-xs font-medium text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
                >
                  <span>All flaky tests</span>
                  <ArrowRight className="h-3.5 w-3.5" aria-hidden="true" />
                </Link>
              </div>
            </Card>
          </PanelBoundary>
        </div>
      </div>
    </div>
  );
}
