import * as React from 'react';
import { Link } from '@tanstack/react-router';
import type { ColumnDef } from '@tanstack/react-table';
import { ArrowRight, ExternalLink } from 'lucide-react';
import type { components } from '@/types/kpi.generated';
import {
  pickPersistentKpiFilters,
  type KpiTriageVerdict,
  type TriageSearch,
} from '@/schemas/search_params';
import { useKpiTriage } from '@/services/kpi';
import { CursorPaginationBar, useCursorPagination } from '@/components/kpi/cursor_pagination_bar';
import { DataFreshness } from '@/components/kpi/data_freshness';
import { GradePill } from '@/components/kpi/grade_pill';
import { KpiDataTable } from '@/components/kpi/kpi_data_table';
import { LazyBarChart } from '@/components/kpi/lazy_bar_chart';
import { NoticeBanner } from '@/components/kpi/notice_banner';
import { PanelBoundary } from '@/components/kpi/panel_boundary';
import { Badge } from '@/components/ui/badge';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Skeleton } from '@/components/ui/skeleton';
import {
  buildKpiScopeParts,
  buildTriageConfidenceModel,
  buildTriageWeeklyBarChartModel,
  formatAiCostUsd,
  formatReadableTriageSource,
  formatRelativeAge,
  formatSharePercent,
  formatTriageOutcomeBadge,
  formatTriageReasonLabel,
  isSafeHttpUrl,
  matchesRepoSlug,
  TRIAGE_BOILERPLATE_RE,
} from '@/lib/kpi_bar';
import { formatRepoDisplayName, shortSHA, splitPathAndSearch } from '@/lib/report_urls';
import { kpiListOrigin, useKpiFilterNavigation } from '@/pages/kpi/kpi_layout';
import { cn } from '@/lib/utils';

type TriageVerdictRow = components['schemas']['KPIPRTriageVerdictRow'];

const UNTRACKED_TRIAGE_REPOS = ['mattermost/desktop', 'mattermost/mattermost-mobile'] as const;

function isUntrackedTriageRepo(repo: string): boolean {
  return UNTRACKED_TRIAGE_REPOS.some((r) => matchesRepoSlug(repo, r));
}

function formatTriagePercent(part: number, total: number): string {
  if (!Number.isFinite(total) || total <= 0) return '—';
  return formatSharePercent(part, total);
}

const VERDICT_FILTER_OPTIONS: ReadonlyArray<{ value: KpiTriageVerdict; label: string }> = [
  { value: 'all', label: 'All verdicts' },
  { value: 'unblocked', label: 'Unblocked' },
  { value: 'blocked', label: 'Blocked' },
  { value: 'needs_review', label: 'Needs review' },
];

export default function KpiTriagePage() {
  const { search, updateFilters, setCursor } = useKpiFilterNavigation();
  const triageSearch = search as TriageSearch;

  const activeWindow = triageSearch.window ?? '30d';
  const activeRepo = triageSearch.repo ?? '';
  const activeVerdict: KpiTriageVerdict = triageSearch.verdict ?? 'all';
  const activeLimit = triageSearch.limit ?? 25;
  const persistentFilters = pickPersistentKpiFilters(triageSearch);

  const { data, isLoading, error, refetch } = useKpiTriage({
    ...triageSearch,
    window: activeWindow,
    verdict: activeVerdict,
    limit: activeLimit,
  });

  const cursorResetKey = React.useMemo(
    () =>
      JSON.stringify({
        app: triageSearch.app ?? '',
        repo: activeRepo,
        window: activeWindow,
        platform: triageSearch.platform ?? '',
        lane: triageSearch.lane ?? '',
        verdict: activeVerdict,
        limit: activeLimit,
      }),
    [
      activeLimit,
      activeRepo,
      activeVerdict,
      activeWindow,
      triageSearch.app,
      triageSearch.lane,
      triageSearch.platform,
    ],
  );

  const pagination = useCursorPagination(
    cursorResetKey,
    triageSearch.cursor,
    setCursor,
    data?.page.prev_cursor,
  );

  const weeklyChartModel = React.useMemo(
    () => buildTriageWeeklyBarChartModel(data?.weekly_counts),
    [data?.weekly_counts],
  );

  const confidenceModel = React.useMemo(
    () =>
      buildTriageConfidenceModel(
        data?.confidence_distribution ?? { below_70: 0, mid_70_85: 0, above_85: 0, unscored: 0 },
      ),
    [data?.confidence_distribution],
  );

  const columns = React.useMemo<ColumnDef<TriageVerdictRow, unknown>[]>(
    () => [
      {
        id: 'verdict',
        header: 'Verdict',
        enableSorting: false,
        cell: ({ row }) => {
          const item = row.original;
          const badge = formatTriageOutcomeBadge(item.outcome);
          const sourceLabel = formatReadableTriageSource(
            item.rule,
            item.decided_by,
            item.confidence,
          );
          return (
            <div className="space-y-1">
              <div className="flex flex-wrap items-center gap-1.5">
                {item.needs_review ? (
                  <GradePill status="at_risk" label="Needs review" />
                ) : (
                  <GradePill status={badge.status} label={badge.label} />
                )}
                {item.reused && <Badge variant="outline">Reused</Badge>}
              </div>
              <div className="kpi-tabular text-xs text-[var(--kpi-text-muted)]">
                {item.needs_review ? `${badge.label} · ${sourceLabel}` : sourceLabel}
              </div>
            </div>
          );
        },
      },
      {
        id: 'pr_lane',
        header: 'PR & lane',
        enableSorting: false,
        cell: ({ row }) => {
          const item = row.original;
          const runTarget =
            item.run_url && item.run_url !== '/' ? splitPathAndSearch(item.run_url) : null;
          return (
            <div className="space-y-0.5 text-xs">
              <div className="kpi-tabular flex flex-wrap items-center gap-1.5 font-medium text-[var(--kpi-text-primary)]">
                {runTarget ? (
                  <Link
                    to={runTarget.pathname}
                    search={runTarget.search}
                    className="text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
                  >
                    PR #{item.pr_number}
                  </Link>
                ) : (
                  <span>PR #{item.pr_number}</span>
                )}
                {item.commit_sha ? (
                  <span className="text-[var(--kpi-text-muted)]">
                    · {shortSHA(item.commit_sha)}
                  </span>
                ) : null}
              </div>
              <div className="font-mono text-[11px] text-[var(--kpi-text-secondary)]">
                {item.lane}
              </div>
              <div className="text-[var(--kpi-text-muted)]">
                {formatRepoDisplayName(item.repository)}
              </div>
            </div>
          );
        },
      },
      {
        id: 'test_signature',
        header: 'Test & signature',
        enableSorting: false,
        cell: ({ row }) => {
          const item = row.original;
          const sigText = item.error_message || item.error_class || 'View failure pattern';
          return (
            <div className="max-w-sm space-y-1 text-xs">
              <div className="font-medium text-[var(--kpi-text-primary)]">
                {item.test_title || '—'}
              </div>
              {item.signature_id ? (
                <Link
                  to="/kpi/failures/$id"
                  params={{ id: item.signature_id }}
                  search={persistentFilters}
                  className="block truncate text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
                >
                  {sigText}
                </Link>
              ) : (
                <div className="truncate text-[var(--kpi-text-muted)]">
                  {item.error_message || '—'}
                </div>
              )}
              {item.summary && !TRIAGE_BOILERPLATE_RE.test(item.summary.trim()) && (
                <div className="line-clamp-2 text-[var(--kpi-text-secondary)]">{item.summary}</div>
              )}
            </div>
          );
        },
      },
      {
        id: 'when',
        header: 'When',
        enableSorting: false,
        cell: ({ row }) => (
          <span className="kpi-tabular whitespace-nowrap text-xs text-[var(--kpi-text-secondary)]">
            {formatRelativeAge(row.original.created_at)}
          </span>
        ),
      },
      {
        id: 'actions',
        header: 'Actions',
        enableSorting: false,
        cell: ({ row }) => {
          const item = row.original;
          const hasSafeTriageUrl = isSafeHttpUrl(item.triage_url);
          return (
            <div className="flex flex-col items-start gap-1 whitespace-nowrap text-xs">
              <Link
                to="/kpi/triage/$id"
                params={{ id: item.report_group_id }}
                search={persistentFilters}
                state={kpiListOrigin('/kpi/triage', triageSearch)}
                className="inline-flex items-center gap-1 font-medium text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
              >
                <span>View verdict</span>
                <ArrowRight className="h-3 w-3" aria-hidden="true" />
              </Link>
              {hasSafeTriageUrl && (
                <a
                  href={item.triage_url}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="inline-flex items-center gap-1 text-[var(--kpi-text-secondary)] hover:text-[var(--kpi-text-primary)] hover:underline"
                >
                  <span>GitHub run</span>
                  <ExternalLink className="h-3 w-3" aria-hidden="true" />
                </a>
              )}
            </div>
          );
        },
      },
    ],
    [persistentFilters, triageSearch],
  );

  const summary = data?.summary;
  const conflicts = data?.conflicts ?? [];
  const unblockReasons = data?.unblock_reasons ?? [];
  const blockReasons = data?.block_reasons ?? [];
  const rows = data?.page.items ?? [];
  const totalCount = data?.page.total_count ?? 0;
  const hasNext = data?.page.has_next ?? false;
  const nextCursor = data?.page.next_cursor ?? null;
  const hasMorePages =
    hasNext &&
    Boolean(nextCursor) &&
    (totalCount <= 0 || (pagination.pageIndex ?? 0) * activeLimit + rows.length < totalCount);
  const notices = data?.notices ?? [];

  const isUntrackedRepo =
    Boolean(activeRepo) &&
    isUntrackedTriageRepo(activeRepo) &&
    (summary?.total_verdicts ?? 0) === 0;
  const untrackedRepoLabel = isUntrackedRepo
    ? `AI triage is not tracked for ${formatRepoDisplayName(activeRepo)}`
    : null;
  const totalAiCostLabel = formatAiCostUsd(summary?.total_ai_cost_usd);
  const above85Count = data?.confidence_distribution.above_85 ?? 0;

  const scopeParts = buildKpiScopeParts(activeRepo, triageSearch.platform, triageSearch.lane);

  return (
    <div className="space-y-6">
      <div className="flex flex-col gap-2 sm:flex-row sm:items-end sm:justify-between">
        <div className="space-y-1">
          <h1 className="text-2xl font-bold tracking-tight text-[var(--kpi-text-primary)]">
            AI triage
          </h1>
          <p className="text-xs text-[var(--kpi-text-muted)]">
            How often AI unblocks or blocks red PR runs, and where verdicts need review.
          </p>
        </div>
        {untrackedRepoLabel ? (
          <p
            data-testid="data-freshness"
            className="kpi-tabular text-xs text-[var(--kpi-text-muted)]"
          >
            {untrackedRepoLabel}
          </p>
        ) : (
          <DataFreshness
            computedAt={data?.computed_at}
            sampleSize={data?.sample_size}
            sampleUnit="verdicts"
            windowValue={activeWindow}
          />
        )}
      </div>

      {!isUntrackedRepo && (
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div
            role="group"
            aria-label="Verdict filter"
            className="inline-flex flex-wrap items-center gap-1 rounded-lg bg-[var(--kpi-bg-subtle)] p-1"
          >
            {VERDICT_FILTER_OPTIONS.map((opt) => {
              const isSelected = activeVerdict === opt.value;
              return (
                <button
                  key={opt.value}
                  type="button"
                  aria-pressed={isSelected}
                  onClick={() =>
                    updateFilters({ verdict: opt.value === 'all' ? undefined : opt.value })
                  }
                  className={cn(
                    'min-h-8 cursor-pointer rounded-md px-2.5 py-1 text-xs font-medium transition-colors',
                    isSelected
                      ? 'bg-[var(--kpi-seg-active-bg)] text-[var(--kpi-seg-active-fg)] font-semibold shadow-xs'
                      : 'text-[var(--kpi-text-muted)] hover:text-[var(--kpi-text-primary)]',
                  )}
                >
                  {opt.label}
                </button>
              );
            })}
          </div>

          {scopeParts.length > 0 && (
            <div className="flex flex-wrap items-center gap-2 text-xs text-[var(--kpi-text-muted)]">
              <span>Scoped to: {scopeParts.join(' · ')}</span>
              <button
                type="button"
                onClick={() =>
                  updateFilters({ repo: undefined, platform: undefined, lane: undefined })
                }
                className="cursor-pointer font-medium text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
              >
                Clear scope
              </button>
            </div>
          )}
        </div>
      )}

      {notices.length > 0 && <NoticeBanner notices={notices} />}

      {isLoading && !data ? (
        isUntrackedTriageRepo(activeRepo) ? (
          <Card className="min-h-[168px]" aria-busy="true" aria-label="Loading AI triage">
            <CardContent className="space-y-3 p-6">
              <Skeleton className="h-5 w-56" />
              <Skeleton className="h-4 w-80" />
              <Skeleton className="h-8 w-44" />
            </CardContent>
          </Card>
        ) : (
          <div className="space-y-6" aria-busy="true" aria-label="Loading AI triage">
            <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-5">
              {Array.from({ length: 5 }).map((_, idx) => (
                <Card key={idx} className="min-h-[124px]">
                  <CardContent className="space-y-2.5 p-5">
                    <Skeleton className="h-4 w-24" />
                    <Skeleton className="h-8 w-20" />
                    <Skeleton className="h-3.5 w-32" />
                  </CardContent>
                </Card>
              ))}
            </div>
            <div className="grid grid-cols-1 gap-4 lg:grid-cols-12">
              <Card className="min-h-[340px] lg:col-span-7">
                <CardContent className="space-y-3 p-5">
                  <Skeleton className="h-5 w-40" />
                  <Skeleton className="h-60 w-full" />
                </CardContent>
              </Card>
              <Card className="min-h-[340px] lg:col-span-5">
                <CardContent className="space-y-3 p-5">
                  <Skeleton className="h-5 w-32" />
                  <Skeleton className="h-60 w-full" />
                </CardContent>
              </Card>
            </div>
            <Card className="min-h-[320px]">
              <CardContent className="space-y-3 p-5">
                <Skeleton className="h-5 w-32" />
                <Skeleton className="h-56 w-full" />
              </CardContent>
            </Card>
          </div>
        )
      ) : isUntrackedRepo && !error ? (
        <Card className="min-h-[168px]">
          <CardHeader>
            <CardTitle>{untrackedRepoLabel}</CardTitle>
            <CardDescription>
              AI triage currently evaluates Web &amp; Server upgrade lanes.{' '}
              {formatRepoDisplayName(activeRepo)} runs do not generate triage verdicts.
            </CardDescription>
          </CardHeader>
          <CardContent className="flex flex-wrap items-center gap-3">
            <Link
              to="/kpi/triage"
              search={{
                ...(activeWindow !== '30d' ? { window: activeWindow } : {}),
                repo: 'mattermost/mattermost',
              }}
              className="inline-flex min-h-8 items-center gap-1 rounded-md border border-[var(--kpi-control-border)] bg-[var(--kpi-bg-card)] px-3 py-1.5 text-xs font-medium text-[var(--kpi-link)] hover:bg-[var(--kpi-bg-subtle)] hover:text-[var(--kpi-link-hover)]"
            >
              <span>View Web &amp; Server triage</span>
              <ArrowRight className="h-3.5 w-3.5" aria-hidden="true" />
            </Link>
            <button
              type="button"
              onClick={() =>
                updateFilters({ repo: undefined, platform: undefined, lane: undefined })
              }
              className="inline-flex min-h-8 cursor-pointer items-center rounded-md px-2.5 py-1 text-xs font-medium text-[var(--kpi-text-secondary)] hover:bg-[var(--kpi-bg-subtle)] hover:text-[var(--kpi-text-primary)]"
            >
              Clear scope
            </button>
          </CardContent>
        </Card>
      ) : (
        <>
          {/* 5 Summary Tiles */}
          <PanelBoundary
            title="AI triage summary"
            isLoading={false}
            error={error}
            onRetry={() => void refetch()}
          >
            {summary && (
              <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-5">
                <Card className="min-h-[124px]">
                  <CardHeader className="pb-2">
                    <CardTitle>Verdicts</CardTitle>
                  </CardHeader>
                  <CardContent className="space-y-1">
                    <div className="kpi-tabular text-3xl font-bold text-[var(--kpi-text-primary)]">
                      {summary.total_verdicts.toLocaleString('en-US')}
                    </div>
                    <p className="kpi-tabular text-xs text-[var(--kpi-text-muted)]">
                      on {summary.triaged_prs.toLocaleString('en-US')}{' '}
                      {summary.triaged_prs === 1 ? 'PR' : 'PRs'}
                      {totalAiCostLabel ? ` · ${totalAiCostLabel} AI cost` : ''}
                    </p>
                  </CardContent>
                </Card>

                <Card className="min-h-[124px]">
                  <CardHeader className="pb-2">
                    <CardTitle className="flex items-center gap-2 text-[var(--kpi-ok-fg)]">
                      <span
                        aria-hidden="true"
                        className="inline-block h-2.5 w-2.5 rounded-full bg-[var(--kpi-ok-bar)]"
                      />
                      <span>Unblocked</span>
                    </CardTitle>
                  </CardHeader>
                  <CardContent className="space-y-1">
                    <div className="flex items-baseline gap-2">
                      <span className="kpi-tabular text-3xl font-bold text-[var(--kpi-text-primary)]">
                        {summary.unblocked_count.toLocaleString('en-US')}
                      </span>
                      <span className="kpi-tabular text-xs font-medium text-[var(--kpi-text-muted)]">
                        {formatTriagePercent(summary.unblocked_count, summary.total_verdicts)}
                      </span>
                    </div>
                    <p className="text-xs text-[var(--kpi-text-muted)]">
                      {unblockReasons.length > 0
                        ? unblockReasons
                            .slice(0, 2)
                            .map((r) => `${formatTriageReasonLabel(r.reason)} (${r.count})`)
                            .join(' · ')
                        : 'No unblock reasons recorded'}
                    </p>
                  </CardContent>
                </Card>

                <Card className="min-h-[124px]">
                  <CardHeader className="pb-2">
                    <CardTitle className="flex items-center gap-2 text-[var(--kpi-of-fg)]">
                      <span
                        aria-hidden="true"
                        className="inline-block h-2.5 w-2.5 rounded-full bg-[var(--kpi-of-bar)]"
                      />
                      <span>Blocked</span>
                    </CardTitle>
                  </CardHeader>
                  <CardContent className="space-y-1">
                    <div className="flex items-baseline gap-2">
                      <span className="kpi-tabular text-3xl font-bold text-[var(--kpi-text-primary)]">
                        {summary.blocked_count.toLocaleString('en-US')}
                      </span>
                      <span className="kpi-tabular text-xs font-medium text-[var(--kpi-text-muted)]">
                        {formatTriagePercent(summary.blocked_count, summary.total_verdicts)}
                      </span>
                    </div>
                    <p className="text-xs text-[var(--kpi-text-muted)]">
                      {blockReasons.length > 0
                        ? blockReasons
                            .slice(0, 2)
                            .map((r) => `${formatTriageReasonLabel(r.reason)} (${r.count})`)
                            .join(' · ')
                        : 'No block reasons recorded'}
                    </p>
                  </CardContent>
                </Card>

                <Card className="min-h-[124px]">
                  <CardHeader className="pb-2">
                    <CardTitle>High confidence (≥ 85%)</CardTitle>
                  </CardHeader>
                  <CardContent className="space-y-1">
                    <div className="flex items-baseline gap-2">
                      <span className="kpi-tabular text-3xl font-bold text-[var(--kpi-text-primary)]">
                        {formatTriagePercent(above85Count, summary.total_verdicts)}
                      </span>
                      <span className="kpi-tabular text-xs text-[var(--kpi-text-muted)]">
                        {above85Count.toLocaleString('en-US')}{' '}
                        {above85Count === 1 ? 'verdict' : 'verdicts'}
                      </span>
                    </div>
                    <p className="kpi-tabular text-xs text-[var(--kpi-text-muted)]">
                      {summary.total_verdicts === 0 ? (
                        'No verdicts in window'
                      ) : (
                        <>
                          {summary.needs_review_count.toLocaleString('en-US')}{' '}
                          {summary.needs_review_count === 1 ? 'needs' : 'need'} review
                          {summary.reused_count > 0
                            ? ` · ${summary.reused_count.toLocaleString('en-US')} reused (${formatTriagePercent(
                                summary.reused_count,
                                summary.total_verdicts,
                              )})`
                            : ''}
                        </>
                      )}
                    </p>
                  </CardContent>
                </Card>

                <Card className="min-h-[124px] border-dashed">
                  <CardHeader className="pb-2">
                    <CardTitle>Overturn rate</CardTitle>
                  </CardHeader>
                  <CardContent className="space-y-1">
                    <div className="kpi-tabular text-3xl font-bold text-[var(--kpi-text-muted)]">
                      —
                    </div>
                    <p className="text-xs font-medium text-[var(--kpi-text-secondary)]">
                      {summary.overturn_rate.label}
                    </p>
                    <p className="text-xs text-[var(--kpi-text-muted)]">
                      Unblocks that later failed for real ({summary.overturn_rate.description})
                    </p>
                  </CardContent>
                </Card>
              </div>
            )}
          </PanelBoundary>

          {/* Conflict Alert Callout */}
          {conflicts.length > 0 && (
            <PanelBoundary
              title="Verdict conflicts"
              isLoading={false}
              error={error}
              onRetry={() => void refetch()}
            >
              <Card className="border-[var(--kpi-callout-warn-border)] bg-[var(--kpi-callout-warn-bg)]">
                <CardHeader>
                  <div className="flex flex-wrap items-center gap-2">
                    <GradePill status="at_risk" label="Needs review" />
                    <CardTitle className="text-[var(--kpi-callout-warn-fg)]">
                      Same failure, opposite verdicts
                    </CardTitle>
                  </div>
                  <CardDescription className="text-[var(--kpi-callout-warn-fg)]/90">
                    The same failure signature produced conflicting unblocked and blocked verdicts
                    on different lanes of the same PR.
                  </CardDescription>
                </CardHeader>
                <CardContent className="space-y-4">
                  {conflicts.map((conflict, idx) => (
                    <div
                      key={`${conflict.repository}-${conflict.gh_pr_number}-${conflict.signature_id}-${idx}`}
                      className="space-y-3 rounded-lg border border-[var(--kpi-callout-warn-border)]/60 bg-[var(--kpi-bg-card)] p-4"
                    >
                      <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
                        <div className="font-semibold text-[var(--kpi-text-primary)]">
                          PR #{conflict.gh_pr_number} · {formatRepoDisplayName(conflict.repository)}
                        </div>
                        {conflict.signature_id ? (
                          <Link
                            to="/kpi/failures/$id"
                            params={{ id: conflict.signature_id }}
                            search={persistentFilters}
                            className="font-medium text-[var(--kpi-link)] hover:underline"
                          >
                            {conflict.signature_summary || 'Inspect shared failure pattern'}
                          </Link>
                        ) : (
                          <span className="text-[var(--kpi-text-secondary)]">
                            {conflict.signature_summary}
                          </span>
                        )}
                      </div>

                      <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
                        <div className="min-w-0 space-y-2 rounded-md border border-[var(--kpi-border)] bg-[var(--kpi-bg-inset)] p-3">
                          <div className="text-xs font-semibold text-[var(--kpi-ok-fg)]">
                            Unblocked ({conflict.unblocked.length})
                          </div>
                          {conflict.unblocked.map((row) => (
                            <div
                              key={row.id}
                              className="flex flex-wrap items-center justify-between gap-2 text-xs"
                            >
                              <div className="space-y-0.5">
                                <div className="font-mono text-[var(--kpi-text-primary)]">
                                  {row.lane}
                                </div>
                                <div className="text-[var(--kpi-text-muted)]">
                                  {formatReadableTriageSource(
                                    row.rule,
                                    row.decided_by,
                                    row.confidence,
                                  )}
                                </div>
                              </div>
                              <Link
                                to="/kpi/triage/$id"
                                params={{ id: row.report_group_id }}
                                search={persistentFilters}
                                state={kpiListOrigin('/kpi/triage', triageSearch)}
                                className="font-medium text-[var(--kpi-link)] hover:underline"
                              >
                                View verdict →
                              </Link>
                            </div>
                          ))}
                        </div>

                        <div className="min-w-0 space-y-2 rounded-md border border-[var(--kpi-border)] bg-[var(--kpi-bg-inset)] p-3">
                          <div className="text-xs font-semibold text-[var(--kpi-of-fg)]">
                            Blocked ({conflict.blocked.length})
                          </div>
                          {conflict.blocked.map((row) => (
                            <div
                              key={row.id}
                              className="flex flex-wrap items-center justify-between gap-2 text-xs"
                            >
                              <div className="space-y-0.5">
                                <div className="font-mono text-[var(--kpi-text-primary)]">
                                  {row.lane}
                                </div>
                                <div className="text-[var(--kpi-text-muted)]">
                                  {formatReadableTriageSource(
                                    row.rule,
                                    row.decided_by,
                                    row.confidence,
                                  )}
                                </div>
                              </div>
                              <Link
                                to="/kpi/triage/$id"
                                params={{ id: row.report_group_id }}
                                search={persistentFilters}
                                state={kpiListOrigin('/kpi/triage', triageSearch)}
                                className="font-medium text-[var(--kpi-link)] hover:underline"
                              >
                                View verdict →
                              </Link>
                            </div>
                          ))}
                        </div>
                      </div>
                    </div>
                  ))}
                </CardContent>
              </Card>
            </PanelBoundary>
          )}

          {/* Charts Row: Verdicts per week + Confidence distribution */}
          <div className="grid grid-cols-1 gap-4 lg:grid-cols-12">
            <div className="min-w-0 lg:col-span-7">
              <PanelBoundary
                title="Verdicts per week"
                isLoading={false}
                error={error}
                onRetry={() => void refetch()}
              >
                <LazyBarChart
                  title="Verdicts per week"
                  subtitle="UTC Monday-start weeks"
                  ariaLabel={weeklyChartModel.ariaLabel}
                  series={weeklyChartModel.series}
                  data={weeklyChartModel.data}
                  stacked={true}
                  tableCaption="Weekly AI triage verdict counts"
                  emptyMessage="No AI triage verdicts recorded in this window."
                  footnote={
                    summary?.triaged_prs === 1
                      ? 'All verdicts so far come from one PR, so the history is short.'
                      : undefined
                  }
                />
              </PanelBoundary>
            </div>

            <div className="min-w-0 lg:col-span-5">
              <PanelBoundary
                title="Confidence distribution"
                isLoading={false}
                error={error}
                onRetry={() => void refetch()}
              >
                <Card className="h-full min-h-[340px]">
                  <CardHeader>
                    <CardTitle>Confidence</CardTitle>
                    <CardDescription>
                      Verdicts below 70% confidence or with conflicting outcomes are flagged for
                      human review
                    </CardDescription>
                  </CardHeader>
                  <CardContent className="space-y-4">
                    <div className="space-y-3">
                      {confidenceModel.rows.map((bucket) => {
                        const bucketLabel =
                          bucket.key === 'below_70' ? 'Low confidence (< 70%)' : bucket.label;
                        const shareDisplay = confidenceModel.total > 0 ? bucket.shareText : '—';
                        return (
                          <div key={bucket.key} className="space-y-1">
                            <div className="flex items-center justify-between text-xs">
                              <span className="font-medium text-[var(--kpi-text-primary)]">
                                {bucketLabel}
                              </span>
                              <span className="kpi-tabular text-[var(--kpi-text-muted)]">
                                {bucket.count.toLocaleString('en-US')} ({shareDisplay})
                              </span>
                            </div>
                            <div
                              aria-hidden="true"
                              className="h-2.5 w-full overflow-hidden rounded-full bg-[var(--kpi-bg-subtle)]"
                            >
                              <div
                                className={cn(
                                  'h-full rounded-full transition-all',
                                  bucket.barClass,
                                )}
                                style={{ width: `${bucket.widthPercent}%` }}
                              />
                            </div>
                          </div>
                        );
                      })}
                    </div>

                    <p className="border-t border-[var(--kpi-divider)] pt-3 text-xs text-[var(--kpi-text-muted)]">
                      {totalAiCostLabel
                        ? `Total AI call cost: ${totalAiCostLabel} across ${(
                            summary?.total_verdicts ?? 0
                          ).toLocaleString('en-US')} ${
                            (summary?.total_verdicts ?? 0) === 1 ? 'verdict' : 'verdicts'
                          }.`
                        : 'AI call cost is not recorded in this dataset.'}
                    </p>
                  </CardContent>
                </Card>
              </PanelBoundary>
            </div>
          </div>

          {/* All Verdicts Table */}
          <PanelBoundary
            title="All verdicts"
            isLoading={false}
            error={error}
            onRetry={() => void refetch()}
          >
            <Card>
              <CardHeader>
                <CardTitle>All verdicts</CardTitle>
                <CardDescription>
                  Most recent AI triage decisions · each row opens its run verdict summary
                </CardDescription>
              </CardHeader>
              <CardContent className="space-y-4">
                <KpiDataTable
                  data={rows}
                  columns={columns}
                  caption="AI triage verdicts"
                  emptyMessage="No triage verdicts match these filters."
                />
                <CursorPaginationBar
                  itemCount={rows.length}
                  totalCount={totalCount}
                  pageIndex={pagination.pageIndex}
                  pageSize={activeLimit}
                  hasPrevious={pagination.hasPrevious}
                  hasNext={hasMorePages}
                  onPrevious={pagination.goPrevious}
                  onNext={() => pagination.goNext(nextCursor)}
                  onPageSizeChange={(nextSize) => updateFilters({ limit: nextSize })}
                  helperText="View verdict opens the run summary with a breadcrumb back here"
                />
              </CardContent>
            </Card>
          </PanelBoundary>
        </>
      )}
    </div>
  );
}
