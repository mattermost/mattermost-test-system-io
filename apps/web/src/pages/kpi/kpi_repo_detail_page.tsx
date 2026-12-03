import * as React from 'react';
import type { ColumnDef } from '@tanstack/react-table';
import type { components } from '@/types/kpi.generated';
import { pickPersistentKpiFilters } from '@/schemas/search_params';
import { useKpiOverview, useKpiRepoDetail } from '@/services/kpi';
import { DataFreshness } from '@/components/kpi/data_freshness';
import { DEFAULT_KPI_REPOS, FilterToolbar } from '@/components/kpi/filter_toolbar';
import { GradePill } from '@/components/kpi/grade_pill';
import {
  TopFailuresCard,
  TopFlakyCard,
  WorstFirstLanesCard,
} from '@/components/kpi/kpi_action_panels';
import { KpiCard } from '@/components/kpi/kpi_card';
import { KpiDataTable } from '@/components/kpi/kpi_data_table';
import { NoticeBanner } from '@/components/kpi/notice_banner';
import { PanelBoundary, PanelErrorState } from '@/components/kpi/panel_boundary';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Skeleton } from '@/components/ui/skeleton';
import {
  formatGapText,
  formatGradeDisplayValue,
  formatPlatformLabel,
  formatWindowLabel,
  mergeKpiRepoOptions,
} from '@/lib/kpi_bar';
import { formatRepoDisplayName } from '@/lib/report_urls';
import { KpiPageSkeleton, useKpiFilterNavigation } from '@/pages/kpi/kpi_layout';

type PlatformRow = components['schemas']['KPIRepoPlatformRow'];

function PlatformMetricCell({ grade }: { grade: PlatformRow['main_pass_rate'] }) {
  const display = formatGradeDisplayValue(grade, 'percent');
  const gapText = formatGapText(grade.gap_text);
  if (grade.status === 'not_applicable') {
    return (
      <div className="space-y-0.5">
        <span className="kpi-tabular text-sm font-medium text-[var(--kpi-text-primary)]">
          {display}
        </span>
        {grade.label && <div className="text-xs text-[var(--kpi-text-muted)]">{grade.label}</div>}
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

export interface KpiRepoDetailPageProps {
  repo: string;
  onUnknownRepoFallback?: (notices: string[]) => void;
}

export default function KpiRepoDetailPage({ repo, onUnknownRepoFallback }: KpiRepoDetailPageProps) {
  const { search, updateFilters } = useKpiFilterNavigation();
  const activeWindow = search.window ?? '30d';
  const persistentFilters = pickPersistentKpiFilters(search);

  const { data, isLoading, error, refetch } = useKpiRepoDetail(repo, {
    ...search,
    window: activeWindow,
  });

  // Reuse cached overview filter_options so the repo switcher shows all known repositories.
  const { data: overviewData } = useKpiOverview({ window: activeWindow });

  const headerData = data?.header.data ?? null;
  const isUnknownRepoFallback = Boolean(
    data && data.filters.repo === '' && !headerData?.repository,
  );

  React.useEffect(() => {
    if (!isUnknownRepoFallback || !data) return;
    onUnknownRepoFallback?.(data.notices);
    updateFilters({ repo: undefined, platform: undefined, lane: undefined });
  }, [data, isUnknownRepoFallback, onUnknownRepoFallback, updateFilters]);

  const displayName = isUnknownRepoFallback
    ? headerData?.display_name || 'All repositories'
    : headerData?.display_name || formatRepoDisplayName(repo);
  const canonicalRepo = isUnknownRepoFallback ? '' : headerData?.repository || repo;

  const repoOptions = React.useMemo(
    () =>
      mergeKpiRepoOptions(
        overviewData?.filter_options.repos,
        canonicalRepo ? [canonicalRepo] : [],
        isUnknownRepoFallback ? '' : repo,
        DEFAULT_KPI_REPOS,
      ),
    [canonicalRepo, isUnknownRepoFallback, overviewData?.filter_options.repos, repo],
  );

  const tiles = data?.tiles.data ?? [];
  const platformRows = data?.platform_comparison.data ?? [];
  const showPlatformComparison =
    Boolean(data?.platform_comparison.error) ||
    platformRows.length >= 2 ||
    (isLoading && !data && canonicalRepo === 'mattermost/mattermost-mobile' && !search.platform);
  const platformTitle =
    platformRows.length === 2 && platformRows[0] && platformRows[1]
      ? `${formatPlatformLabel(platformRows[0].platform)} vs ${formatPlatformLabel(platformRows[1].platform)}`
      : 'Platform comparison';

  const platformColumns = React.useMemo<ColumnDef<PlatformRow, unknown>[]>(
    () => [
      {
        accessorKey: 'platform',
        header: 'Platform',
        cell: ({ row }) => {
          const p = row.original.platform;
          const isSelected = search.platform === p;
          return (
            <button
              type="button"
              aria-pressed={isSelected}
              onClick={() => updateFilters({ platform: isSelected ? undefined : p })}
              className="cursor-pointer font-medium text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
            >
              {formatPlatformLabel(p)}
              {isSelected ? ' ✓' : ''}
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
        cell: ({ row }) => <PlatformMetricCell grade={row.original.main_pass_rate} />,
      },
      {
        id: 'first_try_test_rate',
        header: 'First-try tests',
        enableSorting: false,
        cell: ({ row }) => <PlatformMetricCell grade={row.original.first_try_test_rate} />,
      },
      {
        id: 'pr_false_red_rate',
        header: 'PR false-red',
        enableSorting: false,
        cell: ({ row }) => <PlatformMetricCell grade={row.original.pr_false_red_rate} />,
      },
      {
        id: 'flaky_test_rate',
        header: 'Flaky test rate',
        enableSorting: false,
        cell: ({ row }) => <PlatformMetricCell grade={row.original.flaky_test_rate} />,
      },
    ],
    [search.platform, updateFilters],
  );

  const trackingModeLabel = headerData
    ? headerData.is_orchestrated
      ? 'Orchestrated by TSIO'
      : 'Results upload (not orchestrated yet)'
    : undefined;
  const runsBreakdown = headerData
    ? `${headerData.main_runs_count.toLocaleString('en-US')} main ${headerData.main_runs_count === 1 ? 'run' : 'runs'}, ${headerData.pr_runs_count.toLocaleString('en-US')} PR ${headerData.pr_runs_count === 1 ? 'run' : 'runs'}`
    : undefined;

  const isInapplicablePlatform =
    Boolean(search.platform) &&
    canonicalRepo !== '' &&
    canonicalRepo !== 'mattermost/mattermost-mobile';

  if (isUnknownRepoFallback) {
    return <KpiPageSkeleton />;
  }

  return (
    <div className="space-y-6">
      <div className="flex flex-col gap-2 sm:flex-row sm:items-end sm:justify-between">
        <div className="space-y-1">
          <h1 className="text-2xl font-bold tracking-tight text-[var(--kpi-text-primary)]">
            {displayName}
          </h1>
          <p className="text-sm text-[var(--kpi-text-muted)]">
            {canonicalRepo}
            {trackingModeLabel ? ` · ${trackingModeLabel}` : ''}
          </p>
        </div>
        <DataFreshness
          computedAt={data?.computed_at}
          sampleSize={data?.sample_size}
          sampleUnit="runs"
          windowValue={activeWindow}
          emptyLabel={isInapplicablePlatform ? 'Not applicable' : undefined}
          extraText={runsBreakdown}
        />
      </div>

      <FilterToolbar
        repo={repo}
        window={activeWindow}
        repos={repoOptions}
        onRepoChange={(nextRepo) =>
          updateFilters({
            repo: nextRepo || undefined,
            platform: undefined,
            lane: undefined,
          })
        }
        onWindowChange={(w) => updateFilters({ window: w })}
      />

      {data?.header.error && (
        <PanelErrorState
          title="Repository Header"
          error={data.header.error}
          onRetry={() => void refetch()}
        />
      )}

      {data && data.notices.length > 0 && <NoticeBanner notices={data.notices} />}

      <PanelBoundary
        title="Repository KPIs"
        isLoading={isLoading}
        error={error ?? data?.tiles.error ?? null}
        onRetry={() => void refetch()}
        skeleton={
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-5">
            {Array.from({ length: 5 }, (_, idx) => (
              <Skeleton key={idx} className="h-[260px] w-full rounded-xl" />
            ))}
          </div>
        }
      >
        {tiles.length === 0 ? (
          <Card>
            <CardContent className="py-8 text-center text-sm text-[var(--kpi-text-muted)]">
              No KPI metrics recorded for {displayName} in this window.
            </CardContent>
          </Card>
        ) : (
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-5">
            {tiles.map((card) => (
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
      </PanelBoundary>

      {showPlatformComparison && (
        <PanelBoundary
          title="Platform Comparison"
          isLoading={isLoading}
          error={error ?? data?.platform_comparison.error ?? null}
          onRetry={() => void refetch()}
          skeleton={<Skeleton className="h-[220px] w-full rounded-xl" />}
        >
          <Card>
            <CardHeader>
              <div className="flex flex-wrap items-baseline justify-between gap-2">
                <CardTitle>{platformTitle}</CardTitle>
                <CardDescription>Where the problem is concentrated</CardDescription>
              </div>
            </CardHeader>
            <CardContent>
              <KpiDataTable
                data={platformRows}
                columns={platformColumns}
                caption={platformTitle}
                emptyMessage="No platform breakdown available in this window."
              />
            </CardContent>
          </Card>
        </PanelBoundary>
      )}

      <div className={isLoading && !data ? 'min-h-[300px]' : undefined}>
        <WorstFirstLanesCard
          panel={data?.lanes}
          isLoading={isLoading}
          error={error}
          onRetry={() => void refetch()}
          title="Lanes"
          subtitle="Sorted worst first · lanes with fewer than 5 runs show values but aren't graded"
          mode="repo"
          persistentSearch={persistentFilters}
          footerNote="Each lane name opens its runs in Reports."
        />
      </div>

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
        <div className="min-w-0">
          <TopFailuresCard
            panel={data?.top_failures}
            isLoading={isLoading}
            error={error}
            onRetry={() => void refetch()}
            persistentSearch={persistentFilters}
            title="Top failure patterns"
            subtitle={`${displayName}, ${formatWindowLabel(activeWindow)}, by occurrences`}
            variant="table"
            allLinkLabel={`All ${(data?.top_failures.data?.total_count ?? 0).toLocaleString('en-US')} ${displayName} failure patterns`}
          />
        </div>

        <div className="min-w-0">
          <TopFlakyCard
            panel={data?.top_flaky}
            isLoading={isLoading}
            error={error}
            onRetry={() => void refetch()}
            persistentSearch={persistentFilters}
            title="Top flaky tests"
            subtitle="By impact"
            allLinkLabel={`All ${(data?.top_flaky.data?.total_count ?? 0).toLocaleString('en-US')} ${displayName} flaky tests`}
          />
        </div>
      </div>
    </div>
  );
}
