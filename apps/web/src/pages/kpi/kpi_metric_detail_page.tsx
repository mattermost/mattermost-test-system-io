import * as React from 'react';
import { Link } from '@tanstack/react-router';
import { ArrowRight } from 'lucide-react';
import { pickPersistentKpiFilters } from '@/schemas/search_params';
import { useKpiMetricDetail } from '@/services/kpi';
import { DataFreshness } from '@/components/kpi/data_freshness';
import { GradePill } from '@/components/kpi/grade_pill';
import { WorstFirstLanesCard } from '@/components/kpi/kpi_action_panels';
import { LazyTrendChart } from '@/components/kpi/lazy_trend_chart';
import { NoticeBanner } from '@/components/kpi/notice_banner';
import { PanelBoundary } from '@/components/kpi/panel_boundary';
import { Badge } from '@/components/ui/badge';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Skeleton } from '@/components/ui/skeleton';
import {
  buildKpiScopeParts,
  buildWeeklyChartModel,
  computeKpiBarLayout,
  formatDurationPrecise,
  formatGapText,
  formatRelativeAge,
  formatShareLabel,
  formatTargetThresholdText,
  formatTileSampleCount,
  formatWindowLabel,
  getDirectionTone,
  isDisplayableDirection,
  KPI_DIRECTION_TEXT_CLASSES,
  KPI_METRIC_META,
  KPI_STATUS_BAR_COLORS,
  matchesRepoSlug,
  normalizeDisplayValue,
  resolveCanonicalMetricKey,
  sumShareCounts,
} from '@/lib/kpi_bar';
import { splitPathAndSearch } from '@/lib/report_urls';
import { useKpiFilterNavigation } from '@/pages/kpi/kpi_layout';
import { cn } from '@/lib/utils';

export type KpiMetricSlug = 'main-pass' | 'first-try' | 'run-time';

const METRIC_TITLES: Record<KpiMetricSlug, string> = {
  'main-pass': 'Main pass rate',
  'first-try': 'First-try test pass rate',
  'run-time': 'PR run time (median)',
};

const LANES_TITLES: Record<KpiMetricSlug, string> = {
  'main-pass': 'Main lanes, worst first',
  'first-try': 'Main lanes by first-try rate, worst first',
  'run-time': 'PR lanes, slowest first',
};

function sanitizeHeroDefinition(text: string | null | undefined): string {
  if (!text) return '';
  return text.replace(/\battempt[- ]1\b/gi, 'first attempt');
}

function formatMetricSampleLabel(
  metricSlug: KpiMetricSlug,
  sampleLabel: string | null | undefined,
): string {
  const base = formatTileSampleCount(sampleLabel);
  if (!base) return '';
  const withCommas = base.replace(/\b\d{4,}\b/g, (m) => Number(m).toLocaleString('en-US'));
  if (metricSlug === 'first-try') {
    return withCommas.replace(/\btests?\b(?!\s+results?\b)/gi, (m) =>
      m.toLowerCase() === 'tests' ? 'test results' : 'test result',
    );
  }
  return withCommas;
}

export function KpiMetricDetailPage({ metricSlug }: { metricSlug: KpiMetricSlug }) {
  const { search, updateFilters } = useKpiFilterNavigation();
  const activeWindow = search.window ?? '30d';
  const activeRepo = search.repo ?? '';
  const persistentFilters = pickPersistentKpiFilters(search);

  const { data, isLoading, error, refetch } = useKpiMetricDetail(metricSlug, {
    ...search,
    window: activeWindow,
  });

  const hero = data?.hero.data ?? null;
  const pageTitle = hero?.title || METRIC_TITLES[metricSlug];

  const scopeParts = React.useMemo(
    () => buildKpiScopeParts(activeRepo, search.platform, search.lane),
    [activeRepo, search.lane, search.platform],
  );

  const chartModel = React.useMemo(
    () =>
      buildWeeklyChartModel(data?.weekly_trend.data, metricSlug, {
        singleRepoSlug: activeRepo,
      }),
    [activeRepo, data?.weekly_trend.data, metricSlug],
  );

  const shareRows = React.useMemo(
    () => data?.failure_share_by_repo.data ?? [],
    [data?.failure_share_by_repo.data],
  );
  const totalShareCount = React.useMemo(() => sumShareCounts(shareRows), [shareRows]);

  const shareHeading =
    metricSlug === 'run-time'
      ? 'Orchestrated PR run share by repo'
      : metricSlug === 'first-try'
        ? totalShareCount > 0
          ? `Where the ${totalShareCount.toLocaleString('en-US')} retried or failed tests come from`
          : 'Where retried or failed tests come from'
        : totalShareCount > 0
          ? `Where the ${totalShareCount.toLocaleString('en-US')} failed runs come from`
          : 'Where failed runs come from';

  const shareSubtitle =
    metricSlug === 'run-time'
      ? 'Only orchestrated repositories measure PR run time'
      : 'Fix these repos first to move the overall number';

  const topReasons = data?.top_reasons.data ?? [];
  const failedRuns = React.useMemo(() => {
    const raw = data?.failed_runs.data ?? [];
    if (metricSlug === 'run-time') {
      return raw.filter((r) => r.duration_ms !== null && r.duration_ms > 0);
    }
    return raw;
  }, [data?.failed_runs.data, metricSlug]);
  const retriedTests = data?.retried_tests?.data ?? [];
  const stageLabel = metricSlug === 'run-time' ? 'PR' : 'main';
  const reportsEvent = metricSlug === 'run-time' ? 'pr' : 'main';

  const heroBar = hero
    ? computeKpiBarLayout(hero.value, { ...hero.target, metric: hero.metric })
    : null;
  const heroDisplayValue = hero ? normalizeDisplayValue(hero.display_value, hero.value) : '—';
  const heroTargetText = hero ? formatTargetThresholdText(hero.target) : '';
  const heroDirectionTone = hero ? getDirectionTone(hero.direction_label) : 'muted';
  const chartTarget =
    hero?.target ?? KPI_METRIC_META[resolveCanonicalMetricKey(metricSlug)].defaultTarget;

  const isInapplicablePlatform =
    Boolean(search.platform) &&
    activeRepo !== '' &&
    !matchesRepoSlug(activeRepo, 'mattermost/mattermost-mobile');
  const dataFreshnessEmptyLabel = isInapplicablePlatform
    ? 'Not applicable'
    : hero?.grade.status === 'not_applicable'
      ? metricSlug === 'run-time' && activeRepo
        ? 'Not tracked for this repo'
        : 'Not applicable'
      : undefined;
  const heroSampleText = hero ? formatMetricSampleLabel(metricSlug, hero.sample_label) : '';

  return (
    <div className="space-y-6">
      <div className="flex flex-col gap-2 sm:flex-row sm:items-end sm:justify-between">
        <div className="space-y-1">
          <h1 className="text-2xl font-bold tracking-tight text-[var(--kpi-text-primary)]">
            {pageTitle}
          </h1>
        </div>
        <DataFreshness
          computedAt={data?.computed_at}
          sampleSize={data?.sample_size}
          sampleUnit={metricSlug === 'first-try' ? 'test results' : 'runs'}
          windowValue={activeWindow}
          emptyLabel={dataFreshnessEmptyLabel}
        />
      </div>

      {scopeParts.length > 0 && (
        <div className="flex flex-wrap items-center gap-2 text-xs text-[var(--kpi-text-muted)]">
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
        </div>
      )}

      {data && data.notices.length > 0 && <NoticeBanner notices={data.notices} />}

      {/* 2-Column Hero + "How this is measured" */}
      <PanelBoundary
        title={pageTitle}
        isLoading={isLoading}
        error={error ?? data?.hero.error ?? null}
        onRetry={() => void refetch()}
        skeleton={
          <Card className="min-h-60">
            <CardContent className="space-y-3 p-6">
              <Skeleton className="h-5 w-24" />
              <Skeleton className="h-11 w-48" />
              <Skeleton className="h-4 w-64" />
              <Skeleton className="h-2.5 w-full max-w-lg" />
            </CardContent>
          </Card>
        }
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
                    {heroDisplayValue}
                  </span>
                  {heroSampleText && (
                    <span className="text-sm text-[var(--kpi-text-secondary)]">
                      {heroSampleText}
                    </span>
                  )}
                </div>

                <p className="kpi-tabular text-sm text-[var(--kpi-text-secondary)]">
                  Target {heroTargetText}
                  {formatGapText(hero.grade.gap_text)
                    ? ` · ${formatGapText(hero.grade.gap_text)}`
                    : ''}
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
                  How this is measured
                </h2>
                <p className="text-xs leading-relaxed text-[var(--kpi-text-muted)]">
                  {sanitizeHeroDefinition(hero.definition)}
                </p>
              </aside>
            </CardContent>
          </Card>
        )}
      </PanelBoundary>

      {/* Weekly trend by repo */}
      <PanelBoundary
        title="Weekly Trend"
        isLoading={isLoading}
        error={error ?? data?.weekly_trend.error ?? null}
        onRetry={() => void refetch()}
        skeleton={
          <Card className="min-h-[410px]">
            <CardContent className="space-y-4 p-6">
              <Skeleton className="h-5 w-44" />
              <Skeleton className="h-60 w-full" />
              <Skeleton className="h-8 w-32" />
            </CardContent>
          </Card>
        }
      >
        <LazyTrendChart
          title={activeRepo ? `${pageTitle} weekly trend` : 'Weekly trend by repo'}
          subtitle="UTC Monday-start weeks. Empty weeks appear as gaps."
          ariaLabel={`${pageTitle} weekly trend chart`}
          series={chartModel.series}
          data={chartModel.data}
          targetValue={chartTarget.threshold}
          targetLabel={`Target ${formatTargetThresholdText(chartTarget)}`}
          valueUnit={chartModel.valueUnit}
          formatValue={metricSlug === 'run-time' ? formatDurationPrecise : undefined}
          tableCaption={`${pageTitle} weekly values by repository`}
        />
      </PanelBoundary>

      {/* Failure share by repo (omitted for run-time where only orchestrated repos participate) */}
      {metricSlug !== 'run-time' && (
        <PanelBoundary
          title="Repository Breakdown"
          isLoading={isLoading}
          error={error ?? data?.failure_share_by_repo.error ?? null}
          onRetry={() => void refetch()}
        >
          <Card>
            <CardHeader>
              <CardTitle>{shareHeading}</CardTitle>
              <CardDescription>{shareSubtitle}</CardDescription>
            </CardHeader>
            <CardContent>
              {shareRows.length === 0 ? (
                <p className="text-sm text-[var(--kpi-text-muted)]">
                  No repository breakdown available in this window.
                </p>
              ) : (
                <ul className="space-y-4">
                  {shareRows.map((row) => {
                    const shareDisplay = formatShareLabel(metricSlug, row, totalShareCount);
                    return (
                      <li
                        key={row.repository}
                        className="grid grid-cols-1 gap-2 sm:grid-cols-[minmax(0,180px)_minmax(0,1fr)_minmax(0,220px)] sm:items-center sm:gap-4"
                      >
                        <Link
                          to="/kpi"
                          search={{
                            ...persistentFilters,
                            repo: row.repository,
                            platform: undefined,
                            lane: undefined,
                          }}
                          className="truncate text-sm font-medium text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
                        >
                          {row.display_name}
                        </Link>

                        <div
                          aria-hidden="true"
                          className="h-3.5 w-full overflow-hidden rounded bg-[var(--kpi-border)]"
                        >
                          <div
                            className={cn(
                              'h-full rounded transition-all',
                              shareDisplay.tone === 'good'
                                ? 'bg-[var(--kpi-ok-bar)]'
                                : 'bg-[var(--kpi-of-bar)]',
                            )}
                            style={{ width: `${shareDisplay.barWidth}%` }}
                          />
                        </div>

                        <div className="kpi-tabular text-xs text-[var(--kpi-text-secondary)]">
                          <span>{shareDisplay.summaryText} · </span>
                          <span
                            className={
                              shareDisplay.tone === 'good'
                                ? 'text-[var(--kpi-ok-fg)]'
                                : 'text-[var(--kpi-of-fg)]'
                            }
                          >
                            {shareDisplay.detailText}
                          </span>
                        </div>
                      </li>
                    );
                  })}
                </ul>
              )}
            </CardContent>
          </Card>
        </PanelBoundary>
      )}

      {/* Lanes table, worst first */}
      <WorstFirstLanesCard
        panel={data?.lanes}
        isLoading={isLoading}
        error={error}
        onRetry={() => void refetch()}
        title={LANES_TITLES[metricSlug]}
        subtitle={
          metricSlug === 'run-time'
            ? 'Sorted by median duration descending · orchestrated lanes only'
            : "Lanes with fewer than 5 runs show values but aren't graded"
        }
        mode="metric"
        metricSlug={metricSlug}
        persistentSearch={persistentFilters}
        collapsiblePerfectLanes={metricSlug !== 'run-time'}
      />

      {metricSlug === 'first-try' && (retriedTests.length > 0 || data?.retried_tests?.error) && (
        <PanelBoundary
          title="Tests that needed a retry most"
          isLoading={isLoading}
          error={data?.retried_tests?.error ?? null}
          onRetry={() => void refetch()}
        >
          <Card>
            <CardHeader>
              <CardTitle>Tests that needed a retry most</CardTitle>
              <CardDescription>
                Main-branch tests that failed on the first attempt and passed on retry
              </CardDescription>
            </CardHeader>
            <CardContent>
              {retriedTests.length === 0 ? (
                <p className="text-sm text-[var(--kpi-text-muted)]">
                  No retried main-branch tests recorded in this window.
                </p>
              ) : (
                <ul className="divide-y divide-[var(--kpi-divider)]">
                  {retriedTests.map((t) => (
                    <li
                      key={t.test_id}
                      className="flex flex-wrap items-center justify-between gap-3 py-2.5 first:pt-0 last:pb-0"
                    >
                      <div className="min-w-0 space-y-0.5">
                        <Link
                          to="/kpi/tests/$id"
                          params={{ id: t.test_id }}
                          search={persistentFilters}
                          className="block truncate text-sm font-medium text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
                        >
                          {t.full_title}
                        </Link>
                        <p className="text-xs text-[var(--kpi-text-muted)]">
                          {t.display_name}
                          {t.lanes.length > 0 ? ` · ${t.lanes.slice(0, 2).join(', ')}` : ''}
                        </p>
                      </div>
                      <span className="kpi-tabular shrink-0 text-xs font-medium text-[var(--kpi-text-secondary)]">
                        {t.retry_count.toLocaleString('en-US')}{' '}
                        {t.retry_count === 1 ? 'retry' : 'retries'} across{' '}
                        {t.runs_count.toLocaleString('en-US')} {t.runs_count === 1 ? 'run' : 'runs'}
                      </span>
                    </li>
                  ))}
                </ul>
              )}
            </CardContent>
          </Card>
        </PanelBoundary>
      )}

      {/* Bottom evidence cards */}
      <div className={cn('grid grid-cols-1 gap-4', metricSlug !== 'run-time' && 'lg:grid-cols-2')}>
        {metricSlug !== 'run-time' && (
          <div className="min-w-0">
            <PanelBoundary
              title="Top failure reasons"
              isLoading={isLoading}
              error={error ?? data?.top_reasons.error ?? null}
              onRetry={() => void refetch()}
            >
              <Card className="flex h-full flex-col justify-between">
                <div>
                  <CardHeader>
                    <CardTitle className="text-base">
                      Top reasons {stageLabel} runs failed
                    </CardTitle>
                    <CardDescription>
                      Failure patterns on {stageLabel}, {formatWindowLabel(activeWindow)}
                    </CardDescription>
                  </CardHeader>
                  <CardContent>
                    {topReasons.length === 0 ? (
                      <p className="text-sm text-[var(--kpi-text-muted)]">
                        No recurring failure reasons recorded in this window.
                      </p>
                    ) : (
                      <ul className="space-y-4">
                        {topReasons.map((reason) => (
                          <li key={reason.signature_id} className="space-y-1">
                            <div className="flex flex-wrap items-center gap-2 text-xs">
                              <Badge variant="secondary">{reason.category || 'Failure'}</Badge>
                              <span className="kpi-tabular text-[var(--kpi-text-muted)]">
                                {reason.group_count.toLocaleString('en-US')}{' '}
                                {reason.group_count === 1 ? 'run' : 'runs'} ·{' '}
                                {reason.occurrence_count.toLocaleString('en-US')}{' '}
                                {reason.occurrence_count === 1 ? 'hit' : 'hits'}
                              </span>
                            </div>
                            <Link
                              to="/kpi/failures/$id"
                              params={{ id: reason.signature_id }}
                              search={persistentFilters}
                              className="block text-sm font-medium text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
                            >
                              {reason.short_summary}
                            </Link>
                          </li>
                        ))}
                      </ul>
                    )}
                  </CardContent>
                </div>
                <div className="px-6 pb-5 pt-2">
                  <Link
                    to="/kpi/failures"
                    search={persistentFilters}
                    className="inline-flex items-center gap-1 text-xs font-medium text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
                  >
                    <span>All patterns</span>
                    <ArrowRight className="h-3.5 w-3.5" aria-hidden="true" />
                  </Link>
                </div>
              </Card>
            </PanelBoundary>
          </div>
        )}

        <div className="min-w-0">
          <PanelBoundary
            title={metricSlug === 'run-time' ? 'Slowest orchestrated PR runs' : 'Failed main runs'}
            isLoading={isLoading}
            error={error ?? data?.failed_runs.error ?? null}
            onRetry={() => void refetch()}
          >
            <Card className="flex h-full flex-col justify-between">
              <div>
                <CardHeader>
                  <CardTitle className="text-base">
                    {metricSlug === 'run-time'
                      ? 'Slowest orchestrated PR runs'
                      : 'Failed main runs'}
                  </CardTitle>
                  <CardDescription>
                    The evidence behind the number. Each row opens its report.
                  </CardDescription>
                </CardHeader>
                <CardContent>
                  {failedRuns.length === 0 ? (
                    <p className="text-sm text-[var(--kpi-text-muted)]">
                      {metricSlug === 'run-time'
                        ? 'No orchestrated PR runs with recorded duration in this window.'
                        : 'No failed runs recorded in this window.'}
                    </p>
                  ) : (
                    <ul className="divide-y divide-[var(--kpi-divider)]">
                      {failedRuns.map((run) => {
                        const runTarget = splitPathAndSearch(run.run_url);
                        return (
                          <li
                            key={run.report_group_id}
                            className="flex flex-wrap items-center justify-between gap-3 py-3 first:pt-0 last:pb-0"
                          >
                            <div className="min-w-0 space-y-0.5">
                              <Link
                                to={runTarget.pathname}
                                search={runTarget.search}
                                className="block truncate text-sm font-medium text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
                              >
                                {run.lane} · {run.short_sha}
                              </Link>
                              <p className="kpi-tabular text-xs text-[var(--kpi-text-muted)]">
                                {metricSlug === 'run-time' && run.duration_ms !== null
                                  ? `${formatDurationPrecise(run.duration_ms)} · `
                                  : `${run.tests_failed.toLocaleString('en-US')} of ${run.tests_total.toLocaleString('en-US')} tests failed · `}
                                {formatRelativeAge(run.created_at)}
                                {run.gh_pr_number !== null ? ` · PR #${run.gh_pr_number}` : ''}
                              </p>
                            </div>
                            <Link
                              to={runTarget.pathname}
                              search={runTarget.search}
                              className="shrink-0 whitespace-nowrap text-xs font-medium text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
                            >
                              Open report →
                            </Link>
                          </li>
                        );
                      })}
                    </ul>
                  )}
                </CardContent>
              </div>
              <div className="px-6 pb-5 pt-2">
                <Link
                  to="/reports"
                  search={{
                    event: reportsEvent,
                    ...(metricSlug === 'run-time' ? {} : { status: 'failed' }),
                    ...(activeRepo ? { repository: activeRepo } : {}),
                    ...(activeWindow ? { window: activeWindow } : {}),
                  }}
                  className="inline-flex items-center gap-1 text-xs font-medium text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
                >
                  <span>
                    {metricSlug === 'run-time'
                      ? 'All PR runs in Reports'
                      : `All failed ${stageLabel} runs in Reports`}
                  </span>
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

export function KpiMainPassPage() {
  return <KpiMetricDetailPage metricSlug="main-pass" />;
}

export function KpiFirstTryPage() {
  return <KpiMetricDetailPage metricSlug="first-try" />;
}

export function KpiRunTimePage() {
  return <KpiMetricDetailPage metricSlug="run-time" />;
}
