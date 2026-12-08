import * as React from 'react';
import { Link } from '@tanstack/react-router';
import type { ColumnDef } from '@tanstack/react-table';
import { ArrowRight } from 'lucide-react';
import type { components } from '@/types/kpi.generated';
import type { KpiPanelError } from '@/schemas/kpi';
import type { KpiBaseSearch } from '@/schemas/search_params';
import {
  buildReportsLinkSearchForLane,
  formatAffectedRunPct,
  formatGradeDisplayValue,
  formatTriageReasonLabel,
  normalizeDisplayValue,
  splitPreviewRows,
} from '@/lib/kpi_bar';
import { formatRepoDisplayName } from '@/lib/report_urls';
import { useKpiFailures } from '@/services/kpi';
import { GradePill } from '@/components/kpi/grade_pill';
import { KpiDataTable } from '@/components/kpi/kpi_data_table';
import { PanelBoundary } from '@/components/kpi/panel_boundary';
import { Badge } from '@/components/ui/badge';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';

type TopFailuresPanel = components['schemas']['KPIOverviewTopFailuresPanel'];
type TopFailureItem = components['schemas']['KPIOverviewTopFailureItem'];
type TopFlakyPanel = components['schemas']['KPIOverviewTopFlakyPanel'];
type TriagePanel = components['schemas']['KPIOverviewTriagePanel'];
type LanesPanel = components['schemas']['KPIMetricLanesPanel'];
type LaneRow = components['schemas']['KPIMetricLaneRow'];

export interface TopFailuresCardProps {
  panel: { data: TopFailuresPanel | null; error: KpiPanelError | null } | undefined;
  isLoading: boolean;
  error: Error | null;
  onRetry: () => void;
  persistentSearch: KpiBaseSearch;
  title?: string;
  subtitle?: string;
  allLinkLabel?: string;
  variant?: 'list' | 'table';
}

export function TopFailuresCard({
  panel,
  isLoading,
  error,
  onRetry,
  persistentSearch,
  title = 'Where to act: failure patterns',
  subtitle = 'Top by occurrences, classified by error type',
  allLinkLabel,
  variant = 'list',
}: TopFailuresCardProps) {
  const data = panel?.data ?? null;
  const items = data?.items ?? [];
  const totalCount = data?.total_count ?? 0;
  // The panel only lists active patterns (hit in the server's trailing 7-day state
  // window). When there are none, ask the failures index how many are dormant so the
  // empty state doesn't claim nothing was recorded. Same query key as the failures page's
  // Dormant tab, so following the link is a cache hit.
  const dormantQuery = useKpiFailures(
    {
      ...persistentSearch,
      window: persistentSearch.window ?? '30d',
      state: 'dormant',
      sort: 'occurrences_desc',
      limit: 25,
    },
    { enabled: Boolean(data) && totalCount === 0 },
  );
  const dormantCount =
    data && totalCount === 0 ? (dormantQuery.data?.summary.dormant_count ?? 0) : 0;

  const tableColumns = React.useMemo<ColumnDef<TopFailureItem, unknown>[]>(
    () => [
      {
        id: 'failure',
        header: 'Failure',
        enableSorting: false,
        cell: ({ row }) => {
          const item = row.original;
          return (
            <div className="space-y-1">
              <div className="flex flex-wrap items-center gap-1.5">
                <Badge variant="secondary">{item.category || 'Failure'}</Badge>
                {item.state && (
                  <span className="text-xs text-[var(--kpi-text-muted)]">{item.state}</span>
                )}
              </div>
              <div>
                <Link
                  to="/kpi/failures/$id"
                  params={{ id: item.signature_id }}
                  search={persistentSearch}
                  className="font-medium text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
                >
                  {item.short_summary}
                </Link>
              </div>
            </div>
          );
        },
      },
      {
        accessorKey: 'occurrence_count',
        header: 'Hits',
        cell: ({ row }) => (
          <span className="kpi-tabular font-semibold">
            {row.original.occurrence_count.toLocaleString('en-US')}
          </span>
        ),
      },
      {
        id: 'spread',
        header: 'Spread',
        enableSorting: false,
        cell: ({ row }) => {
          const item = row.original;
          return (
            <div className="kpi-tabular text-xs text-[var(--kpi-text-muted)]">
              {formatAffectedRunPct(item.affected_run_pct, item.rate_per_1k)}
              {item.trend_direction ? ` · ${item.trend_direction}` : ''}
            </div>
          );
        },
      },
    ],
    [persistentSearch],
  );

  return (
    <PanelBoundary
      title={title}
      isLoading={isLoading}
      error={error ?? panel?.error ?? null}
      onRetry={onRetry}
    >
      <Card className="flex h-full flex-col justify-between">
        <div>
          <CardHeader>
            <CardTitle className="text-base">{title}</CardTitle>
            <CardDescription>{subtitle}</CardDescription>
          </CardHeader>
          <CardContent className="space-y-3.5">
            {items.length === 0 ? (
              <p className="text-sm text-[var(--kpi-text-muted)]">
                {dormantCount > 0
                  ? 'No active patterns in the last 7 days.'
                  : 'No failure patterns recorded in this window.'}
              </p>
            ) : variant === 'table' ? (
              <KpiDataTable
                data={items}
                columns={tableColumns}
                caption={title}
                emptyMessage="No failure patterns recorded in this window."
              />
            ) : (
              <ul className="space-y-3.5">
                {items.map((item) => (
                  <li key={item.signature_id} className="space-y-1">
                    <div className="flex flex-wrap items-center gap-2 text-xs">
                      <Badge variant="secondary">{item.category || 'Failure'}</Badge>
                      <span className="kpi-tabular font-semibold text-[var(--kpi-text-primary)]">
                        {item.occurrence_count.toLocaleString('en-US')}
                      </span>
                      <span className="kpi-tabular text-[var(--kpi-text-muted)]">
                        {item.rate_per_1k !== null || item.affected_run_pct !== undefined
                          ? `${formatAffectedRunPct(item.affected_run_pct, item.rate_per_1k)} · `
                          : ''}
                        {item.state}
                        {item.trend_direction ? ` · ${item.trend_direction}` : ''}
                      </span>
                    </div>
                    <Link
                      to="/kpi/failures/$id"
                      params={{ id: item.signature_id }}
                      search={persistentSearch}
                      className="block text-sm font-medium text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
                    >
                      {item.short_summary}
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
            search={dormantCount > 0 ? { ...persistentSearch, state: 'dormant' } : persistentSearch}
            className="inline-flex items-center gap-1 text-xs font-medium text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
          >
            <span>
              {dormantCount > 0
                ? `${dormantCount.toLocaleString('en-US')} dormant ${dormantCount === 1 ? 'pattern' : 'patterns'}`
                : (allLinkLabel ??
                  `All ${totalCount.toLocaleString('en-US')} active ${totalCount === 1 ? 'pattern' : 'patterns'}`)}
            </span>
            <ArrowRight className="h-3.5 w-3.5" aria-hidden="true" />
          </Link>
        </div>
      </Card>
    </PanelBoundary>
  );
}

export interface TopFlakyCardProps {
  panel: { data: TopFlakyPanel | null; error: KpiPanelError | null } | undefined;
  isLoading: boolean;
  error: Error | null;
  onRetry: () => void;
  persistentSearch: KpiBaseSearch;
  title?: string;
  subtitle?: string;
  allLinkLabel?: string;
}

export function TopFlakyCard({
  panel,
  isLoading,
  error,
  onRetry,
  persistentSearch,
  title = 'Where to act: flaky tests',
  subtitle = 'By impact score',
  allLinkLabel,
}: TopFlakyCardProps) {
  const data = panel?.data ?? null;
  const items = data?.items ?? [];
  const totalCount = data?.total_count ?? 0;

  return (
    <PanelBoundary
      title={title}
      isLoading={isLoading}
      error={error ?? panel?.error ?? null}
      onRetry={onRetry}
    >
      <Card className="flex h-full flex-col justify-between">
        <div>
          <CardHeader>
            <CardTitle className="text-base">{title}</CardTitle>
            <CardDescription>{subtitle}</CardDescription>
          </CardHeader>
          <CardContent>
            {items.length === 0 ? (
              <p className="text-sm text-[var(--kpi-text-muted)]">
                No flaky tests detected in this window.
              </p>
            ) : (
              <ul className="space-y-3.5">
                {items.map((item) => (
                  <li key={item.test_id} data-testid="kpi-top-flaky-row" className="space-y-1">
                    <div className="flex flex-wrap items-center gap-2 text-xs">
                      <span className="kpi-tabular font-semibold text-[var(--kpi-text-primary)]">
                        {item.flaky_commit_count.toLocaleString('en-US')} of{' '}
                        {item.total_commit_count.toLocaleString('en-US')}{' '}
                        {item.total_commit_count === 1 ? 'commit' : 'commits'}
                      </span>
                      <span className="kpi-tabular text-[var(--kpi-text-muted)]">
                        {formatGradeDisplayValue({ value: item.flake_rate }, 'percent')} flake rate
                        · impact {item.impact_score.toLocaleString('en-US')}
                      </span>
                    </div>
                    <Link
                      to="/kpi/tests/$id"
                      params={{ id: item.test_id }}
                      search={persistentSearch}
                      className="block text-sm font-medium text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
                    >
                      {item.full_title}
                    </Link>
                    <p className="text-xs text-[var(--kpi-text-muted)]">
                      {formatRepoDisplayName(item.repository)}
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
            search={persistentSearch}
            className="inline-flex items-center gap-1 text-xs font-medium text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
          >
            <span>
              {allLinkLabel ??
                `All ${totalCount.toLocaleString('en-US')} flaky ${totalCount === 1 ? 'test' : 'tests'}`}
            </span>
            <ArrowRight className="h-3.5 w-3.5" aria-hidden="true" />
          </Link>
        </div>
      </Card>
    </PanelBoundary>
  );
}

export interface TriageSummaryCardProps {
  panel: { data: TriagePanel | null; error: KpiPanelError | null } | undefined;
  isLoading: boolean;
  error: Error | null;
  onRetry: () => void;
  persistentSearch: KpiBaseSearch;
}

export function TriageSummaryCard({
  panel,
  isLoading,
  error,
  onRetry,
  persistentSearch,
}: TriageSummaryCardProps) {
  const data = panel?.data ?? null;
  const prsLabel = data?.triaged_prs === 1 ? 'PR' : 'PRs';
  const verdictsLabel = data?.total_verdicts === 1 ? 'verdict' : 'verdicts';
  const combinedReasons = React.useMemo(() => {
    if (data?.reasons && data.reasons.length > 0) {
      return data.reasons.slice(0, 4);
    }
    const counts = new Map<string, number>();
    for (const r of [...(data?.unblock_reasons ?? []), ...(data?.block_reasons ?? [])]) {
      counts.set(r.reason, (counts.get(r.reason) ?? 0) + r.count);
    }
    return [...counts.entries()]
      .map(([reason, count]) => ({ reason, count }))
      .sort((a, b) => b.count - a.count || a.reason.localeCompare(b.reason))
      .slice(0, 4);
  }, [data?.block_reasons, data?.reasons, data?.unblock_reasons]);

  return (
    <PanelBoundary
      title="AI triage verdicts"
      isLoading={isLoading}
      error={error ?? panel?.error ?? null}
      onRetry={onRetry}
    >
      <Card className="flex h-full flex-col justify-between">
        <div>
          <CardHeader>
            <CardTitle className="text-base">AI triage verdicts</CardTitle>
            <CardDescription className="kpi-tabular">
              {data
                ? `${data.triaged_prs.toLocaleString('en-US')} ${prsLabel} triaged · ${data.total_verdicts.toLocaleString('en-US')} ${verdictsLabel}`
                : 'Automated PR failure verdicts'}
            </CardDescription>
          </CardHeader>
          <CardContent className="space-y-3.5">
            {!data || data.total_verdicts === 0 ? (
              <p className="text-sm text-[var(--kpi-text-muted)]">
                No AI triage verdicts recorded in this window.
              </p>
            ) : (
              <>
                <div className="grid grid-cols-2 gap-3">
                  <div className="rounded-lg border border-[var(--kpi-border)] bg-[var(--kpi-bg-inset)] p-3">
                    <GradePill status="on_track" label="Unblocked" />
                    <p className="kpi-tabular mt-2 text-2xl font-bold text-[var(--kpi-text-primary)]">
                      {data.unblocked_count.toLocaleString('en-US')}{' '}
                      {data.unblocked_count === 1 ? 'run' : 'runs'}
                    </p>
                  </div>
                  <div className="rounded-lg border border-[var(--kpi-border)] bg-[var(--kpi-bg-inset)] p-3">
                    <GradePill status="off_track" label="Blocked" />
                    <p className="kpi-tabular mt-2 text-2xl font-bold text-[var(--kpi-text-primary)]">
                      {data.blocked_count.toLocaleString('en-US')}{' '}
                      {data.blocked_count === 1 ? 'run' : 'runs'}
                    </p>
                  </div>
                </div>

                {(data.needs_review_count > 0 || data.conflict_count > 0) && (
                  <p className="kpi-tabular text-xs text-[var(--kpi-text-muted)]">
                    {data.needs_review_count > 0
                      ? `${data.needs_review_count.toLocaleString('en-US')} ${data.needs_review_count === 1 ? 'needs' : 'need'} review`
                      : ''}
                    {data.needs_review_count > 0 && data.conflict_count > 0 ? ' · ' : ''}
                    {data.conflict_count > 0
                      ? `${data.conflict_count.toLocaleString('en-US')} ${data.conflict_count === 1 ? 'conflict' : 'conflicts'}`
                      : ''}
                  </p>
                )}

                {combinedReasons.length > 0 && (
                  <p className="kpi-tabular text-xs text-[var(--kpi-text-muted)]">
                    Decided by{' '}
                    {combinedReasons
                      .map((r) => `${formatTriageReasonLabel(r.reason)} (${r.count})`)
                      .join(' · ')}
                  </p>
                )}
              </>
            )}
          </CardContent>
        </div>

        <div className="px-6 pb-5 pt-2">
          <Link
            to="/kpi/triage"
            search={persistentSearch}
            className="inline-flex items-center gap-1 text-xs font-medium text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
          >
            <span>View AI triage analysis</span>
            <ArrowRight className="h-3.5 w-3.5" aria-hidden="true" />
          </Link>
        </div>
      </Card>
    </PanelBoundary>
  );
}

export interface WorstFirstLanesCardProps {
  panel: { data: LanesPanel | null; error: KpiPanelError | null } | undefined;
  isLoading: boolean;
  error: Error | null;
  onRetry: () => void;
  title: string;
  subtitle: string;
  mode: 'repo' | 'metric';
  metricSlug?: 'main-pass' | 'first-try' | 'run-time';
  persistentSearch: KpiBaseSearch;
  collapsiblePerfectLanes?: boolean;
  footerNote?: string;
}

const LANE_VALUE_HEADERS: Record<'main-pass' | 'first-try' | 'run-time', string> = {
  'main-pass': 'Pass rate',
  'first-try': 'First-try rate',
  'run-time': 'Median time',
};

export function WorstFirstLanesCard({
  panel,
  isLoading,
  error,
  onRetry,
  title,
  subtitle,
  mode,
  metricSlug = 'main-pass',
  persistentSearch,
  collapsiblePerfectLanes = false,
  footerNote,
}: WorstFirstLanesCardProps) {
  const [showAllLanes, setShowAllLanes] = React.useState(false);
  const items = panel?.data?.items ?? [];
  const unorchRepos = panel?.data?.unorchestrated_repos ?? [];
  const autoUnorchNote =
    metricSlug === 'run-time' && unorchRepos.length > 0
      ? `${unorchRepos.join(' and ')} ${unorchRepos.length === 1 ? "isn't" : "aren't"} orchestrated yet.`
      : undefined;
  const resolvedFooterNote = footerNote ?? autoUnorchNote;

  const split = React.useMemo(() => {
    if (!collapsiblePerfectLanes) {
      return {
        preview: [...items],
        hiddenCount: 0,
        totalCount: items.length,
        canCollapse: false,
      };
    }
    return splitPreviewRows(items, (row) => row.is_perfect);
  }, [collapsiblePerfectLanes, items]);

  const visibleRows = showAllLanes ? items : split.preview;

  const columns = React.useMemo<ColumnDef<LaneRow, unknown>[]>(() => {
    const laneCol: ColumnDef<LaneRow, unknown> = {
      accessorKey: 'lane',
      header: 'Lane',
      cell: ({ row }) => {
        const laneRow = row.original;
        return (
          <Link
            to="/reports"
            search={buildReportsLinkSearchForLane(
              laneRow.repository,
              laneRow.stage,
              laneRow.lane,
              persistentSearch?.window,
            )}
            className="font-medium text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
          >
            {laneRow.lane}
          </Link>
        );
      },
    };

    const valueCol: ColumnDef<LaneRow, unknown> = {
      id: 'value',
      accessorFn: (row) =>
        typeof row.value === 'number' && Number.isFinite(row.value) ? row.value : undefined,
      header: mode === 'repo' ? 'Pass rate' : LANE_VALUE_HEADERS[metricSlug],
      sortUndefined: 'last',
      sortingFn: (rowA, rowB) => {
        const a = rowA.getValue<number | undefined>('value');
        const b = rowB.getValue<number | undefined>('value');
        return (a ?? 0) - (b ?? 0);
      },
      cell: ({ row }) => {
        const laneRow = row.original;
        const valText = normalizeDisplayValue(laneRow.display_value, laneRow.value);
        const isPRLane = mode === 'repo' && laneRow.stage === 'pr';
        const isWarn = !isPRLane && laneRow.grade.status === 'off_track';
        return (
          <span
            className={
              isWarn
                ? 'kpi-tabular font-semibold text-[var(--kpi-of-fg)]'
                : 'kpi-tabular font-medium text-[var(--kpi-text-primary)]'
            }
          >
            {valText}
          </span>
        );
      },
    };

    const statusCol: ColumnDef<LaneRow, unknown> = {
      id: 'status',
      header: mode === 'repo' ? 'KPI status' : 'Status',
      enableSorting: false,
      cell: ({ row }) => {
        const laneRow = row.original;
        const isPRLane = mode === 'repo' && laneRow.stage === 'pr';
        const activeGrade = isPRLane ? laneRow.false_red_grade : laneRow.grade;
        const sampleCount = isPRLane
          ? (laneRow.false_red_settled_count ?? laneRow.runs_count)
          : laneRow.runs_count;
        if (
          !activeGrade ||
          sampleCount < 5 ||
          laneRow.is_low_sample ||
          activeGrade.status === 'not_applicable'
        ) {
          return (
            <span className="text-xs text-[var(--kpi-text-muted)]">
              {activeGrade?.label || 'Too few runs'}
            </span>
          );
        }
        return <GradePill grade={activeGrade} />;
      },
    };

    if (mode === 'repo') {
      return [
        laneCol,
        {
          accessorKey: 'stage',
          header: 'Stage',
          cell: ({ row }) => (
            <span className="text-[var(--kpi-text-secondary)]">{row.original.stage || '—'}</span>
          ),
        },
        {
          accessorKey: 'runs_count',
          header: 'Runs',
          cell: ({ row }) => (
            <span className="kpi-tabular">{row.original.runs_count.toLocaleString('en-US')}</span>
          ),
        },
        valueCol,
        {
          id: 'runs_green',
          header: 'Detail',
          enableSorting: false,
          cell: ({ row }) => {
            const laneRow = row.original;
            if (laneRow.stage === 'pr') {
              const falseRedText = laneRow.false_red_display_value || '—';
              return (
                <span className="kpi-tabular text-[var(--kpi-text-secondary)]">
                  False-red {falseRedText} ({(laneRow.false_red_count ?? 0).toLocaleString('en-US')}{' '}
                  of {(laneRow.false_red_settled_count ?? 0).toLocaleString('en-US')})
                </span>
              );
            }
            return (
              <span className="kpi-tabular text-[var(--kpi-text-secondary)]">
                {laneRow.passed_count.toLocaleString('en-US')} of{' '}
                {laneRow.runs_count.toLocaleString('en-US')} green
              </span>
            );
          },
        },
        statusCol,
      ];
    }

    if (metricSlug === 'first-try') {
      return [
        laneCol,
        {
          accessorKey: 'display_name',
          header: 'Repo',
          cell: ({ row }) => {
            const laneRow = row.original;
            return (
              <Link
                to="/kpi"
                search={{
                  ...persistentSearch,
                  repo: laneRow.repository,
                  platform: undefined,
                  lane: undefined,
                }}
                className="text-[var(--kpi-text-secondary)] hover:text-[var(--kpi-link)] hover:underline"
              >
                {laneRow.display_name || formatRepoDisplayName(laneRow.repository)}
              </Link>
            );
          },
        },
        valueCol,
        {
          id: 'first_try_tests',
          header: 'First-try tests',
          enableSorting: false,
          cell: ({ row }) => {
            const laneRow = row.original;
            const totalTests = laneRow.total_count ?? laneRow.runs_count;
            return (
              <span className="kpi-tabular text-[var(--kpi-text-secondary)]">
                {laneRow.passed_count.toLocaleString('en-US')} of{' '}
                {totalTests.toLocaleString('en-US')}
              </span>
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
        statusCol,
      ];
    }

    return [
      laneCol,
      {
        accessorKey: 'display_name',
        header: 'Repo',
        cell: ({ row }) => {
          const laneRow = row.original;
          return (
            <Link
              to="/kpi"
              search={{
                ...persistentSearch,
                repo: laneRow.repository,
                platform: undefined,
                lane: undefined,
              }}
              className="text-[var(--kpi-text-secondary)] hover:text-[var(--kpi-link)] hover:underline"
            >
              {laneRow.display_name || formatRepoDisplayName(laneRow.repository)}
            </Link>
          );
        },
      },
      valueCol,
      {
        id: 'sample',
        header: metricSlug === 'run-time' ? 'Runs' : 'Runs green',
        enableSorting: false,
        cell: ({ row }) => {
          const laneRow = row.original;
          return (
            <span className="kpi-tabular text-[var(--kpi-text-secondary)]">
              {metricSlug === 'run-time'
                ? `${laneRow.runs_count.toLocaleString('en-US')} ${laneRow.runs_count === 1 ? 'run' : 'runs'}`
                : `${laneRow.passed_count.toLocaleString('en-US')} of ${laneRow.runs_count.toLocaleString('en-US')}`}
            </span>
          );
        },
      },
      statusCol,
    ];
  }, [metricSlug, mode, persistentSearch]);

  return (
    <PanelBoundary
      title={title}
      isLoading={isLoading}
      error={error ?? panel?.error ?? null}
      onRetry={onRetry}
    >
      <Card>
        <CardHeader>
          <div className="flex flex-wrap items-baseline justify-between gap-2">
            <CardTitle>{title}</CardTitle>
            <CardDescription>{subtitle}</CardDescription>
          </div>
        </CardHeader>
        <CardContent className="space-y-3">
          <KpiDataTable
            data={visibleRows}
            columns={columns}
            caption={title}
            emptyMessage="No lane data recorded in this window."
          />

          {split.canCollapse && (
            <div>
              <button
                type="button"
                onClick={() => setShowAllLanes((prev) => !prev)}
                className="cursor-pointer text-xs font-medium text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
              >
                {showAllLanes
                  ? 'Show fewer lanes'
                  : `+ ${split.hiddenCount} more lanes · Show all ${split.totalCount} lanes`}
              </button>
            </div>
          )}

          {resolvedFooterNote && (
            <p className="text-xs text-[var(--kpi-text-muted)]">{resolvedFooterNote}</p>
          )}
        </CardContent>
      </Card>
    </PanelBoundary>
  );
}
