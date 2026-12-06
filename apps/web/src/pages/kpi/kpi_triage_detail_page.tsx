import * as React from 'react';
import { Link, useParams } from '@tanstack/react-router';
import type { ColumnDef } from '@tanstack/react-table';
import { ArrowLeft, ArrowRight, ExternalLink } from 'lucide-react';
import type { components } from '@/types/kpi.generated';
import { pickPersistentKpiFilters } from '@/schemas/search_params';
import { ApiError } from '@/services/api';
import { useKpiTriageDetail } from '@/services/kpi';
import { Breadcrumbs } from '@/components/kpi/breadcrumbs';
import { DataFreshness } from '@/components/kpi/data_freshness';
import { GradePill } from '@/components/kpi/grade_pill';
import { KpiDataTable } from '@/components/kpi/kpi_data_table';
import { PanelBoundary } from '@/components/kpi/panel_boundary';
import { SafeTriageMarkdown } from '@/components/kpi/safe_triage_markdown';
import { Badge } from '@/components/ui/badge';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Skeleton } from '@/components/ui/skeleton';
import {
  formatAiCostUsd,
  formatReadableTriageSource,
  formatRelativeAge,
  formatTriageOutcomeBadge,
  isSafeHttpUrl,
  summarizeTriageGroupVerdicts,
  TRIAGE_BOILERPLATE_RE,
} from '@/lib/kpi_bar';
import { formatRepoDisplayName, shortSHA, splitPathAndSearch } from '@/lib/report_urls';
import { useKpiFilterNavigation, useKpiListBackSearch } from '@/pages/kpi/kpi_layout';

type TriageVerdictRow = components['schemas']['KPIPRTriageVerdictRow'];

export default function KpiTriageDetailPage() {
  const { id } = useParams({ strict: false }) as { id?: string };
  const groupId = id ?? '';
  const { search } = useKpiFilterNavigation();
  const activeWindow = search.window ?? '30d';
  const persistentFilters = pickPersistentKpiFilters(search);
  const listBackSearch = useKpiListBackSearch('/kpi/triage', persistentFilters);

  const { data, isLoading, error, refetch } = useKpiTriageDetail(groupId);

  const isNotFoundOrBadId =
    !groupId || (error instanceof ApiError && (error.status === 404 || error.status === 400));

  const columns = React.useMemo<ColumnDef<TriageVerdictRow, unknown>[]>(
    () => [
      {
        id: 'verdict',
        header: 'Verdict & Reason',
        enableSorting: false,
        cell: ({ row }) => {
          const item = row.original;
          const badge = formatTriageOutcomeBadge(item.outcome);
          const sourceLabel = formatReadableTriageSource(
            item.rule,
            item.decided_by,
            item.confidence,
          );
          const metaParts: string[] = [];
          if (item.needs_review) {
            metaParts.push(badge.label);
          }
          if (item.label && item.label.toLowerCase() !== badge.label.toLowerCase()) {
            metaParts.push(item.label);
          }
          metaParts.push(sourceLabel);
          if (item.model) {
            metaParts.push(item.model);
          }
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
                {metaParts.join(' · ')}
              </div>
            </div>
          );
        },
      },
      {
        id: 'test_signature',
        header: 'Test & Signature',
        enableSorting: false,
        cell: ({ row }) => {
          const item = row.original;
          const sigLabel = item.error_message || item.error_class || 'View failure pattern';
          return (
            <div className="max-w-md space-y-1 text-xs">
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
                  {sigLabel}
                </Link>
              ) : (
                <div className="truncate text-[var(--kpi-text-muted)]">
                  {item.error_message || '—'}
                </div>
              )}
            </div>
          );
        },
      },
      {
        id: 'ai_analysis',
        header: 'AI analysis',
        enableSorting: false,
        cell: ({ row }) => {
          const summary = row.original.summary?.trim() ?? '';
          const displaySummary = summary && !TRIAGE_BOILERPLATE_RE.test(summary) ? summary : '—';
          return (
            <div className="max-w-md text-xs leading-relaxed text-[var(--kpi-text-secondary)]">
              {displaySummary}
            </div>
          );
        },
      },
      {
        id: 'when',
        header: 'When',
        enableSorting: false,
        cell: ({ row }) => (
          <span className="kpi-tabular whitespace-nowrap text-xs text-[var(--kpi-text-muted)]">
            {formatRelativeAge(row.original.created_at)}
          </span>
        ),
      },
    ],
    [persistentFilters],
  );

  if (isNotFoundOrBadId) {
    const isBadRequest = error instanceof ApiError && error.status === 400;
    return (
      <div className="space-y-6">
        <Breadcrumbs
          items={[
            { label: 'All verdicts', to: '/kpi/triage', search: listBackSearch },
            { label: isBadRequest ? 'Invalid triage group ID' : 'Triage run not found' },
          ]}
        />
        <h1 className="text-2xl font-bold tracking-tight text-[var(--kpi-text-primary)]">
          {isBadRequest ? 'Invalid triage group ID' : 'Triage run not found'}
        </h1>
        <Card>
          <CardHeader>
            <CardTitle>
              {isBadRequest ? 'Malformed report group identifier' : 'No matching triage run'}
            </CardTitle>
            <CardDescription>
              {isBadRequest
                ? `The triage identifier "${groupId}" is not a valid UUID.`
                : `No AI triage run matching "${groupId}" was found.`}
            </CardDescription>
          </CardHeader>
          <CardContent>
            <Link
              to="/kpi/triage"
              search={listBackSearch}
              className="inline-flex items-center gap-1.5 text-sm font-medium text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
            >
              <ArrowLeft className="h-4 w-4" aria-hidden="true" />
              <span>Back to AI triage</span>
            </Link>
          </CardContent>
        </Card>
      </div>
    );
  }

  const verdicts = data?.verdicts ?? [];
  const verdictCounts = summarizeTriageGroupVerdicts(verdicts);
  const runTarget = data?.run_url && data.run_url !== '/' ? splitPathAndSearch(data.run_url) : null;
  const hasSafeTriageUrl = isSafeHttpUrl(data?.triage_url);
  const aiCostLabel = formatAiCostUsd(data?.ai_cost_usd);
  const recordedAt = verdicts[0]?.created_at ?? data?.created_at ?? '';

  const outcomeSummaryParts: string[] = [];
  if (verdictCounts.unblockedCount > 0) {
    outcomeSummaryParts.push(`${verdictCounts.unblockedCount} unblocked`);
  }
  if (verdictCounts.blockedCount > 0) {
    outcomeSummaryParts.push(`${verdictCounts.blockedCount} blocked`);
  }
  if (verdictCounts.otherCount > 0) {
    outcomeSummaryParts.push(`${verdictCounts.otherCount} other`);
  }

  return (
    <div className="space-y-6">
      <div className="flex min-w-0 flex-col gap-2 sm:flex-row sm:items-end sm:justify-between">
        <Breadcrumbs
          items={[
            { label: 'All verdicts', to: '/kpi/triage', search: listBackSearch },
            ...(data?.lane ? [{ label: data.lane }] : []),
          ]}
        />
        <DataFreshness
          computedAt={data?.computed_at}
          sampleSize={verdicts.length}
          sampleUnit="verdicts"
          windowValue={activeWindow}
        />
      </div>

      {isLoading && !data ? (
        <div className="space-y-6" aria-busy="true" aria-label="Loading triage run details">
          <Card className="min-h-[180px]">
            <CardContent className="space-y-3 p-6">
              <Skeleton className="h-5 w-40" />
              <Skeleton className="h-7 w-72" />
              <Skeleton className="h-4 w-96 max-w-full" />
              <Skeleton className="h-8 w-56" />
            </CardContent>
          </Card>
          <Card className="min-h-[220px]">
            <CardContent className="space-y-3 p-6">
              <Skeleton className="h-5 w-44" />
              <Skeleton className="h-28 w-full" />
            </CardContent>
          </Card>
          <Card className="min-h-[220px]">
            <CardContent className="space-y-3 p-6">
              <Skeleton className="h-5 w-44" />
              <Skeleton className="h-28 w-full" />
            </CardContent>
          </Card>
        </div>
      ) : (
        <>
          {/* Hero Metadata */}
          <PanelBoundary
            title="Triage run metadata"
            isLoading={false}
            error={error}
            onRetry={() => void refetch()}
          >
            {data && (
              <Card>
                <CardContent className="space-y-4 p-6">
                  <div className="flex flex-wrap items-center gap-2">
                    {verdictCounts.needsReviewCount > 0 ? (
                      <>
                        <GradePill
                          status="at_risk"
                          label={
                            verdictCounts.needsReviewCount === 1
                              ? 'Needs review'
                              : `${verdictCounts.needsReviewCount} Need review`
                          }
                        />
                        {outcomeSummaryParts.length > 0 && (
                          <span className="kpi-tabular text-xs text-[var(--kpi-text-secondary)]">
                            {outcomeSummaryParts.join(' · ')}
                          </span>
                        )}
                      </>
                    ) : (
                      <>
                        {verdictCounts.unblockedCount > 0 && (
                          <GradePill
                            status="on_track"
                            label={`${verdictCounts.unblockedCount} Unblocked`}
                          />
                        )}
                        {verdictCounts.blockedCount > 0 && (
                          <GradePill
                            status="off_track"
                            label={`${verdictCounts.blockedCount} Blocked`}
                          />
                        )}
                        {verdictCounts.otherCount > 0 && (
                          <GradePill status="at_risk" label={`${verdictCounts.otherCount} Other`} />
                        )}
                      </>
                    )}
                    {recordedAt && (
                      <span className="kpi-tabular text-xs text-[var(--kpi-text-muted)]">
                        Recorded {formatRelativeAge(recordedAt)}
                      </span>
                    )}
                  </div>

                  <div className="min-w-0 space-y-1">
                    <h1 className="min-w-0 break-words [overflow-wrap:anywhere] font-mono text-xl font-bold tracking-tight text-[var(--kpi-text-primary)] sm:text-2xl">
                      {data.lane || 'Triage group detail'}
                    </h1>
                    <div className="kpi-tabular flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-[var(--kpi-text-muted)]">
                      <span>{formatRepoDisplayName(data.repository)}</span>
                      {data.pr_number !== null && <span>· PR #{data.pr_number}</span>}
                      {data.branch && <span>· {data.branch}</span>}
                      {data.commit_sha && <span>· {shortSHA(data.commit_sha)}</span>}
                      {data.framework && <span>· {data.framework}</span>}
                      {data.stage && <span>· {data.stage}</span>}
                      {data.status && <span>· {data.status}</span>}
                      {aiCostLabel && <span>· {aiCostLabel} AI cost</span>}
                    </div>
                  </div>

                  <div className="flex flex-wrap items-center gap-2">
                    {runTarget && (
                      <Link
                        to={runTarget.pathname}
                        search={runTarget.search}
                        className="inline-flex min-h-8 items-center gap-1.5 rounded-md border border-[var(--kpi-control-border)] bg-[var(--kpi-bg-card)] px-3 py-1 text-xs font-medium text-[var(--kpi-text-primary)] transition-colors hover:bg-[var(--kpi-bg-subtle)]"
                      >
                        <span>Open test report</span>
                        <ArrowRight className="h-3.5 w-3.5" aria-hidden="true" />
                      </Link>
                    )}

                    {hasSafeTriageUrl && (
                      <a
                        href={data.triage_url}
                        target="_blank"
                        rel="noopener noreferrer"
                        className="inline-flex min-h-8 items-center gap-1.5 rounded-md border border-[var(--kpi-control-border)] bg-[var(--kpi-bg-card)] px-3 py-1 text-xs font-medium text-[var(--kpi-text-primary)] transition-colors hover:bg-[var(--kpi-bg-subtle)]"
                      >
                        <span>GitHub Actions run</span>
                        <ExternalLink className="h-3.5 w-3.5" aria-hidden="true" />
                      </a>
                    )}

                    <Link
                      to="/kpi/triage"
                      search={listBackSearch}
                      className="inline-flex min-h-8 items-center gap-1.5 px-2 py-1 text-xs font-medium text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
                    >
                      <ArrowLeft className="h-3.5 w-3.5" aria-hidden="true" />
                      <span>All AI verdicts</span>
                    </Link>
                  </div>
                </CardContent>
              </Card>
            )}
          </PanelBoundary>

          {/* Workflow Triage Summary (Safe Markdown) */}
          <PanelBoundary
            title="AI Triage Summary"
            isLoading={false}
            error={error}
            onRetry={() => void refetch()}
          >
            <Card>
              <CardHeader>
                <CardTitle>AI Triage Summary</CardTitle>
                <CardDescription>
                  Workflow step summary recorded for this report group
                </CardDescription>
              </CardHeader>
              <CardContent>
                {data?.triage_summary && data.triage_summary.trim() ? (
                  <SafeTriageMarkdown content={data.triage_summary} />
                ) : (
                  <p className="text-sm text-[var(--kpi-text-muted)]">
                    No Markdown workflow summary stored for this run. Individual recorded verdicts
                    are listed below.
                  </p>
                )}
              </CardContent>
            </Card>
          </PanelBoundary>

          {/* Recorded Verdicts Table */}
          <PanelBoundary
            title="Recorded Verdicts"
            isLoading={false}
            error={error}
            onRetry={() => void refetch()}
          >
            <Card>
              <CardHeader>
                <CardTitle>Recorded Verdicts</CardTitle>
                <CardDescription>
                  Per-test AI triage decisions attached to this PR run
                </CardDescription>
              </CardHeader>
              <CardContent>
                <KpiDataTable
                  data={verdicts}
                  columns={columns}
                  caption="Recorded verdicts for this triage group"
                  emptyMessage="No individual verdicts recorded for this run."
                />
              </CardContent>
            </Card>
          </PanelBoundary>
        </>
      )}
    </div>
  );
}
