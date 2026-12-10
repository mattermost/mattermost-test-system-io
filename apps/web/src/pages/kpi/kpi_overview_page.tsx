import * as React from 'react';
import { Link } from '@tanstack/react-router';
import type { ColumnDef } from '@tanstack/react-table';
import type {
  KpiGradeResult as GradeResult,
  KpiOverviewScorecardRow as ScorecardRow,
  KpiRepoPlatformRow,
} from '@/schemas/kpi';
import { pickPersistentKpiFilters, type OverviewSearch } from '@/schemas/search_params';
import { useKpiOverview } from '@/services/kpi';
import { DataFreshness } from '@/components/kpi/data_freshness';
import { DEFAULT_KPI_REPOS, FilterToolbar } from '@/components/kpi/filter_toolbar';
import { GradePill } from '@/components/kpi/grade_pill';
import {
  TopFailuresCard,
  TopFlakyCard,
  TriageSummaryCard,
} from '@/components/kpi/kpi_action_panels';
import { KpiCard, KpiCardGridSkeleton } from '@/components/kpi/kpi_card';
import { KpiDataTable } from '@/components/kpi/kpi_data_table';
import { LazyTrendChart } from '@/components/kpi/lazy_trend_chart';
import { NoticeBanner } from '@/components/kpi/notice_banner';
import { PanelBoundary } from '@/components/kpi/panel_boundary';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs';
import {
  buildMoMKpiRows,
  buildWeeklyChartModel,
  formatDurationPrecise,
  formatGapText,
  formatGradeDisplayValue,
  formatPlatformLabel,
  formatTargetThresholdText,
  formatWindowLabel,
  KPI_DIRECTION_TEXT_CLASSES,
  KPI_METRIC_META,
  KPI_METRIC_ORDER,
  normalizeKpiRepoOptions,
  resolveCanonicalMetricKey,
  type MoMKpiRowView,
} from '@/lib/kpi_bar';
import { useKpiFilterNavigation } from '@/pages/kpi/kpi_layout';
import { cn } from '@/lib/utils';

function ScorecardGradeCell({ grade, unit }: { grade: GradeResult; unit: 'percent' | 'ms' }) {
  const display = formatGradeDisplayValue(grade, unit);
  const gapText = formatGapText(grade.gap_text);
  if (grade.status === 'not_applicable') {
    return (
      <div className="space-y-1">
        <div className="kpi-tabular font-medium text-[var(--kpi-text-primary)]">{display}</div>
        <div className="text-xs text-[var(--kpi-text-muted)]">{gapText || grade.label}</div>
      </div>
    );
  }
  return (
    <div className="space-y-1">
      <GradePill grade={{ status: grade.status, label: display }} />
      {gapText && <div className="text-xs text-[var(--kpi-text-muted)]">{gapText}</div>}
    </div>
  );
}

export default function KpiOverviewPage() {
  const { search, updateFilters } = useKpiFilterNavigation();
  const overviewSearch = search as OverviewSearch;
  const activeWindow = overviewSearch.window ?? '30d';
  const activeRepo = overviewSearch.repo ?? '';
  const activePlatform = overviewSearch.platform ?? '';
  const persistentFilters = pickPersistentKpiFilters(overviewSearch);

  const { data, isLoading, error, refetch } = useKpiOverview({
    ...overviewSearch,
    window: activeWindow,
  });

  const repoOptions = React.useMemo(
    () => normalizeKpiRepoOptions(data?.filter_options.repos, DEFAULT_KPI_REPOS),
    [data?.filter_options.repos],
  );

  const cards = React.useMemo(() => data?.cards.data?.cards ?? [], [data?.cards.data?.cards]);
  const healthRollup = data?.cards.data?.health_rollup ?? null;
  const hasAnyRollupCounts =
    healthRollup !== null &&
    (healthRollup.on_track > 0 ||
      healthRollup.at_risk > 0 ||
      healthRollup.off_track > 0 ||
      healthRollup.not_applicable > 0);

  const selectedMetric = resolveCanonicalMetricKey(
    overviewSearch.metric ?? data?.highlighted_metric,
  );
  const selectedMeta = KPI_METRIC_META[selectedMetric];
  const matchedCard = cards.find((c) => c.metric === selectedMetric);
  const chartTarget = matchedCard?.target ?? selectedMeta.defaultTarget;
  const chartModel = React.useMemo(
    () =>
      buildWeeklyChartModel(data?.weekly_trends.data, selectedMetric, {
        singleRepoSlug: activeRepo,
      }),
    [activeRepo, data?.weekly_trends.data, selectedMetric],
  );

  const momModel = React.useMemo(
    () => buildMoMKpiRows(data?.mom_table.data?.months ?? [], cards),
    [cards, data?.mom_table.data?.months],
  );

  const momColumns = React.useMemo<ColumnDef<MoMKpiRowView, unknown>[]>(() => {
    const kpiCol: ColumnDef<MoMKpiRowView, unknown> = {
      id: 'kpi',
      header: 'KPI',
      enableSorting: false,
      cell: ({ row }) => (
        <div>
          <div className="font-medium text-[var(--kpi-text-primary)]">{row.original.title}</div>
          {row.original.subtext && (
            <div className="text-xs text-[var(--kpi-text-muted)]">{row.original.subtext}</div>
          )}
        </div>
      ),
    };

    const targetCol: ColumnDef<MoMKpiRowView, unknown> = {
      id: 'target',
      header: 'Target',
      enableSorting: false,
      cell: ({ row }) => (
        <span className="text-xs text-[var(--kpi-text-muted)]">{row.original.targetText}</span>
      ),
    };

    const monthCols: ColumnDef<MoMKpiRowView, unknown>[] = momModel.monthHeaders.map(
      (header, idx) => ({
        id: `month-${header.monthKey}`,
        header: () => (
          <span className={header.isPartial ? 'text-[var(--kpi-text-muted)]' : undefined}>
            {header.monthLabel}
            {header.isPartial ? ' (partial)' : ''}
          </span>
        ),
        enableSorting: false,
        cell: ({ row }) => {
          const cell = row.original.cells[idx];
          if (!cell) return <span className="text-[var(--kpi-text-muted)]">—</span>;
          return (
            <div
              className={
                cell.isPartial
                  ? 'rounded bg-[var(--kpi-bg-inset)] px-1.5 py-0.5 text-[var(--kpi-text-muted)]'
                  : cell.isCurrent
                    ? 'font-bold'
                    : undefined
              }
            >
              <span className="kpi-tabular">{cell.displayValue}</span>
              {cell.sampleSize > 0 && (
                <div className="kpi-tabular text-xs font-normal text-[var(--kpi-text-muted)]">
                  {cell.sampleSize.toLocaleString('en-US')} samples
                </div>
              )}
            </div>
          );
        },
      }),
    );

    const changeCol: ColumnDef<MoMKpiRowView, unknown> = {
      id: 'change',
      header: momModel.comparisonHeader,
      enableSorting: false,
      cell: ({ row }) => (
        <span
          className={cn(
            row.original.directionTone !== 'muted' && 'font-medium',
            KPI_DIRECTION_TEXT_CLASSES[row.original.directionTone],
          )}
        >
          {row.original.directionLabel}
        </span>
      ),
    };

    const statusCol: ColumnDef<MoMKpiRowView, unknown> = {
      id: 'status',
      header: 'Status',
      enableSorting: false,
      cell: ({ row }) => <GradePill grade={row.original.latestGrade} />,
    };

    return [kpiCol, targetCol, ...monthCols, changeCol, statusCol];
  }, [momModel.comparisonHeader, momModel.monthHeaders]);

  const platformRows = data?.platform_comparison?.data ?? [];

  const platformColumns = React.useMemo<ColumnDef<KpiRepoPlatformRow, unknown>[]>(
    () => [
      {
        accessorKey: 'platform',
        header: 'Platform',
        cell: ({ row }) => {
          const p = row.original.platform;
          const isSelected = activePlatform === p;
          return (
            <button
              type="button"
              aria-pressed={isSelected}
              onClick={() => updateFilters({ platform: isSelected ? undefined : p })}
              className={cn(
                'inline-flex items-center gap-1.5 rounded px-1.5 py-0.5 text-left font-medium transition-colors',
                isSelected
                  ? 'bg-[var(--kpi-bg-inset)] text-[var(--kpi-link-hover)] underline'
                  : 'text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline',
              )}
            >
              <span>{formatPlatformLabel(p)}</span>
            </button>
          );
        },
      },
      {
        accessorKey: 'runs_count',
        header: 'Runs',
        cell: ({ row }) => (
          <span className="kpi-tabular">{row.original.runs_count.toLocaleString('en-US')}</span>
        ),
      },
      {
        id: 'main_pass_rate',
        header: 'Main pass rate',
        enableSorting: false,
        cell: ({ row }) => (
          <ScorecardGradeCell grade={row.original.main_pass_rate} unit="percent" />
        ),
      },
      {
        id: 'first_try_test_rate',
        header: 'First-try tests',
        enableSorting: false,
        cell: ({ row }) => (
          <ScorecardGradeCell grade={row.original.first_try_test_rate} unit="percent" />
        ),
      },
      {
        id: 'pr_false_red_rate',
        header: 'PR false-red',
        enableSorting: false,
        cell: ({ row }) => (
          <ScorecardGradeCell grade={row.original.pr_false_red_rate} unit="percent" />
        ),
      },
      {
        id: 'flaky_test_rate',
        header: 'Flaky test rate',
        enableSorting: false,
        cell: ({ row }) => (
          <ScorecardGradeCell grade={row.original.flaky_test_rate} unit="percent" />
        ),
      },
    ],
    [activePlatform, updateFilters],
  );

  const scorecardRows = data?.scorecard.data?.repos ?? [];

  const scorecardColumns = React.useMemo<ColumnDef<ScorecardRow, unknown>[]>(
    () => [
      {
        accessorKey: 'display_name',
        header: 'Repository',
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
                {item.display_name}
              </Link>
              <div className="text-xs text-[var(--kpi-text-muted)]">
                {item.repository} · {item.is_orchestrated ? 'orchestrated' : 'results upload'} ·{' '}
                {item.runs_count.toLocaleString('en-US')} {item.runs_count === 1 ? 'run' : 'runs'}
              </div>
            </div>
          );
        },
      },
      {
        id: 'main_pass_rate',
        header: 'Main pass rate',
        enableSorting: false,
        cell: ({ row }) => (
          <ScorecardGradeCell grade={row.original.main_pass_rate} unit="percent" />
        ),
      },
      {
        id: 'first_try_test_rate',
        header: 'First-try tests',
        enableSorting: false,
        cell: ({ row }) => (
          <ScorecardGradeCell grade={row.original.first_try_test_rate} unit="percent" />
        ),
      },
      {
        id: 'pr_false_red_rate',
        header: 'PR false-red',
        enableSorting: false,
        cell: ({ row }) => (
          <ScorecardGradeCell grade={row.original.pr_false_red_rate} unit="percent" />
        ),
      },
      {
        id: 'flaky_test_rate',
        header: 'Flaky test rate',
        enableSorting: false,
        cell: ({ row }) => (
          <ScorecardGradeCell grade={row.original.flaky_test_rate} unit="percent" />
        ),
      },
      {
        id: 'pr_run_time_p50_ms',
        header: 'PR run time',
        enableSorting: false,
        cell: ({ row }) => {
          const item = row.original;
          if (!item.is_orchestrated && item.pr_run_time_p50_ms.status === 'not_applicable') {
            return (
              <span className="text-xs text-[var(--kpi-text-muted)]">Not orchestrated yet</span>
            );
          }
          return <ScorecardGradeCell grade={item.pr_run_time_p50_ms} unit="ms" />;
        },
      },
      {
        id: 'drill_down',
        header: '',
        enableSorting: false,
        cell: ({ row }) => (
          <Link
            to="/kpi"
            search={{
              ...persistentFilters,
              repo: row.original.repository,
              platform: undefined,
              lane: undefined,
            }}
            className="whitespace-nowrap text-xs font-medium text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
          >
            Drill down →
          </Link>
        ),
      },
    ],
    [persistentFilters],
  );

  return (
    <div className="space-y-6">
      <div className="flex flex-col gap-2 sm:flex-row sm:items-end sm:justify-between">
        <div className="space-y-1">
          <h1 className="text-2xl font-bold tracking-tight text-[var(--kpi-text-primary)]">
            Test Health KPIs
          </h1>
          <p className="text-sm text-[var(--kpi-text-muted)]">
            Five KPIs, each graded against a target. Click any tile for the detail behind it.
          </p>
        </div>
        <DataFreshness
          computedAt={data?.computed_at}
          sampleSize={data?.sample_size}
          sampleUnit="runs"
          windowValue={activeWindow}
        />
      </div>

      <FilterToolbar
        repo={activeRepo}
        window={activeWindow}
        repos={repoOptions}
        onRepoChange={(repo) =>
          updateFilters({
            repo: repo || undefined,
            platform: undefined,
            lane: undefined,
          })
        }
        onWindowChange={(w) => updateFilters({ window: w })}
      />

      {data?.notices && data.notices.length > 0 ? <NoticeBanner notices={data.notices} /> : null}

      <PanelBoundary
        title="KPI Summary Cards"
        isLoading={isLoading}
        error={error ?? data?.cards.error ?? null}
        onRetry={() => void refetch()}
        skeleton={<KpiCardGridSkeleton withRollup />}
      >
        <div className="space-y-4">
          {healthRollup && (
            <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-[var(--kpi-border)] bg-[var(--kpi-bg-card)] px-5 py-3.5">
              <div className="flex flex-wrap items-center gap-2.5">
                <span className="text-sm font-bold text-[var(--kpi-text-primary)]">
                  {healthRollup.period_label || formatWindowLabel(activeWindow)}
                </span>
                {hasAnyRollupCounts ? (
                  <>
                    <GradePill status="on_track" label={`${healthRollup.on_track} on track`} />
                    <GradePill status="at_risk" label={`${healthRollup.at_risk} at risk`} />
                    <GradePill status="off_track" label={`${healthRollup.off_track} off track`} />
                    {healthRollup.not_applicable > 0 && (
                      <GradePill
                        status="not_applicable"
                        label={`${healthRollup.not_applicable} not tracked`}
                      />
                    )}
                  </>
                ) : (
                  <GradePill status="not_applicable" label="No data yet" />
                )}
              </div>
              {!hasAnyRollupCounts && (
                <p className="text-xs text-[var(--kpi-text-muted)]">
                  No KPI data recorded in this window yet.
                </p>
              )}
            </div>
          )}

          {cards.length === 0 ? (
            <Card>
              <CardContent className="py-8 text-center text-sm text-[var(--kpi-text-muted)]">
                No KPI summary data recorded in this window yet.
              </CardContent>
            </Card>
          ) : (
            <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-5">
              {cards.map((card) => (
                <KpiCard
                  key={card.metric}
                  card={{
                    ...card,
                    grade: { ...card.grade, gap_text: formatGapText(card.grade.gap_text) },
                  }}
                  persistentSearch={persistentFilters}
                />
              ))}
            </div>
          )}
        </div>
      </PanelBoundary>

      {/* Grade legend strip */}
      <div aria-label="KPI grade legend" className="grid grid-cols-1 gap-3 md:grid-cols-3">
        <div className="flex items-start gap-2.5 rounded-xl border border-[var(--kpi-border)] bg-[var(--kpi-bg-card)] px-3.5 py-3">
          <GradePill status="on_track" label="On track" />
          <span className="text-xs text-[var(--kpi-text-muted)]">Meets its target</span>
        </div>
        <div className="flex items-start gap-2.5 rounded-xl border border-[var(--kpi-border)] bg-[var(--kpi-bg-card)] px-3.5 py-3">
          <GradePill status="at_risk" label="At risk" />
          <span className="text-xs text-[var(--kpi-text-muted)]">
            Close to target (e.g. 86% or better when the target is 95%)
          </span>
        </div>
        <div className="flex items-start gap-2.5 rounded-xl border border-[var(--kpi-border)] bg-[var(--kpi-bg-card)] px-3.5 py-3">
          <GradePill status="off_track" label="Off track" />
          <span className="text-xs text-[var(--kpi-text-muted)]">
            Further from target than that
          </span>
        </div>
      </div>

      {/* Multi-repo weekly trend chart with 5 metric tabs */}
      <PanelBoundary
        title="Weekly KPI Trends"
        isLoading={isLoading}
        error={error ?? data?.weekly_trends.error ?? null}
        onRetry={() => void refetch()}
      >
        <div className="space-y-3">
          <Tabs
            value={selectedMetric}
            onValueChange={(nextMetric) =>
              updateFilters({ metric: resolveCanonicalMetricKey(nextMetric) })
            }
          >
            <TabsList ariaLabel="Select weekly trend metric">
              {KPI_METRIC_ORDER.map((metricKey) => (
                <TabsTrigger key={metricKey} value={metricKey}>
                  {KPI_METRIC_META[metricKey].shortLabel}
                </TabsTrigger>
              ))}
            </TabsList>
          </Tabs>

          <LazyTrendChart
            title={`${selectedMeta.title} · ${formatWindowLabel(activeWindow)}`}
            subtitle={selectedMeta.definition}
            ariaLabel={`${selectedMeta.title} weekly trend across repositories`}
            series={chartModel.series}
            data={chartModel.data}
            targetValue={chartTarget.threshold}
            targetLabel={`Target ${formatTargetThresholdText(chartTarget)}`}
            valueUnit={chartModel.valueUnit}
            formatValue={
              selectedMetric === 'pr_run_time_p50_ms' ? formatDurationPrecise : undefined
            }
            tableCaption={`${selectedMeta.title} weekly values by repository`}
          />
        </div>
      </PanelBoundary>

      {/* Month-over-Month 3-month comparison table */}
      <PanelBoundary
        title="Month over month"
        isLoading={isLoading}
        error={error ?? data?.mom_table.error ?? null}
        onRetry={() => void refetch()}
      >
        <Card>
          <CardHeader>
            <div className="flex flex-wrap items-baseline justify-between gap-2">
              <CardTitle>Month over month · all repos</CardTitle>
              <CardDescription>Real values only, no point deltas</CardDescription>
            </div>
          </CardHeader>
          <CardContent>
            <KpiDataTable
              data={momModel.rows}
              columns={momColumns}
              caption="Month over month KPI comparison across all repositories"
              emptyMessage="No monthly history recorded yet."
            />
          </CardContent>
        </Card>
      </PanelBoundary>

      {/* Repository scorecard table */}
      <PanelBoundary
        title="Repository scorecard"
        isLoading={isLoading}
        error={error ?? data?.scorecard.error ?? null}
        onRetry={() => void refetch()}
      >
        <Card>
          <CardHeader>
            <div className="flex flex-wrap items-baseline justify-between gap-2">
              <CardTitle>Repository scorecard · {formatWindowLabel(activeWindow)}</CardTitle>
              <CardDescription>
                Same targets, graded per repo, each within its own runner
              </CardDescription>
            </div>
          </CardHeader>
          <CardContent>
            <KpiDataTable
              data={scorecardRows}
              columns={scorecardColumns}
              caption={`Repository KPI scorecard for ${formatWindowLabel(activeWindow)}`}
              emptyMessage="No repository runs recorded in this window."
            />
          </CardContent>
        </Card>
      </PanelBoundary>

      {/* Platform comparison table (single-repo scope with >= 2 platforms) */}
      {activeRepo !== '' &&
        (Boolean(data?.platform_comparison?.error) || platformRows.length >= 2) && (
          <PanelBoundary
            title="Platform comparison"
            isLoading={isLoading}
            error={error ?? data?.platform_comparison?.error ?? null}
            onRetry={() => void refetch()}
          >
            <Card>
              <CardHeader>
                <div className="flex flex-wrap items-baseline justify-between gap-2">
                  <CardTitle>Platform comparison · {formatWindowLabel(activeWindow)}</CardTitle>
                  <CardDescription>Click a platform to filter this overview</CardDescription>
                </div>
              </CardHeader>
              <CardContent>
                <KpiDataTable
                  data={platformRows}
                  columns={platformColumns}
                  caption={`Platform comparison for ${activeRepo}`}
                  emptyMessage="No platform data recorded in this window."
                />
              </CardContent>
            </Card>
          </PanelBoundary>
        )}

      {/* Bottom 3 action cards, each in its own PanelBoundary */}
      <div className="grid grid-cols-1 gap-4 lg:grid-cols-3">
        <div className="min-w-0">
          <TopFailuresCard
            panel={data?.top_failures}
            isLoading={isLoading}
            error={error}
            onRetry={() => void refetch()}
            persistentSearch={persistentFilters}
          />
        </div>

        <div className="min-w-0">
          <TopFlakyCard
            panel={data?.top_flaky}
            isLoading={isLoading}
            error={error}
            onRetry={() => void refetch()}
            persistentSearch={persistentFilters}
            subtitle={`All repos, ${formatWindowLabel(activeWindow)}, by impact`}
          />
        </div>

        <div className="min-w-0">
          <TriageSummaryCard
            panel={data?.triage_summary}
            isLoading={isLoading}
            error={error}
            onRetry={() => void refetch()}
            persistentSearch={persistentFilters}
          />
        </div>
      </div>
    </div>
  );
}
