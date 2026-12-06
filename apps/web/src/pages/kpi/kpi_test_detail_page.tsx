import * as React from 'react';
import { Link, useParams } from '@tanstack/react-router';
import type { ColumnDef } from '@tanstack/react-table';
import { ArrowLeft, ArrowRight, Check, Copy, ExternalLink, Ticket } from 'lucide-react';
import type { components } from '@/types/kpi.generated';
import { pickPersistentKpiFilters } from '@/schemas/search_params';
import { ApiError } from '@/services/api';
import { useKpiTestDetail } from '@/services/kpi';
import { DataFreshness } from '@/components/kpi/data_freshness';
import { GradePill } from '@/components/kpi/grade_pill';
import { KpiDataTable } from '@/components/kpi/kpi_data_table';
import { NoticeBanner } from '@/components/kpi/notice_banner';
import { PanelBoundary } from '@/components/kpi/panel_boundary';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Skeleton } from '@/components/ui/skeleton';
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import {
  buildJiraCreateUrl,
  buildJiraIssueSummary,
  buildJiraTemplateText,
  buildRunHistoryStripItems,
  classifyRunOutcomeView,
  formatAttemptsSummary,
  formatGradeDisplayValue,
  formatRelativeAge,
  formatShortMonthDay,
  formatTestStateBadge,
  formatTriageOutcomeBadge,
  formatWindowLabel,
  isSafeHttpUrl,
  shortFrameLocation,
  shouldShowDistinctApp,
} from '@/lib/kpi_bar';
import { formatRepoDisplayName, splitPathAndSearch } from '@/lib/report_urls';
import { useKpiFilterNavigation, useKpiListBackSearch } from '@/pages/kpi/kpi_layout';
import { cn } from '@/lib/utils';

type TestDetailLaneRow = components['schemas']['KPITestDetailLaneRow'];
type TestDetailRunPoint = components['schemas']['KPITestDetailRunPoint'];

const TEST_HERO_SKELETON = (
  <Card>
    <CardContent className="min-h-[188px] space-y-4 p-6">
      <div className="flex items-center gap-2">
        <Skeleton className="h-5 w-20 rounded-full" />
        <Skeleton className="h-4 w-36" />
      </div>
      <div className="space-y-2">
        <Skeleton className="h-7 w-3/4" />
        <Skeleton className="h-4 w-1/2" />
      </div>
      <div className="flex gap-2">
        <Skeleton className="h-8 w-28" />
        <Skeleton className="h-8 w-36" />
        <Skeleton className="h-8 w-36" />
      </div>
    </CardContent>
  </Card>
);

const TEST_SUMMARY_SKELETON = (
  <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4">
    {[0, 1, 2, 3].map((idx) => (
      <Card key={idx}>
        <CardContent className="min-h-[124px] space-y-2.5 p-5">
          <Skeleton className="h-4 w-24" />
          <Skeleton className="h-9 w-20" />
          <Skeleton className="h-3.5 w-36" />
        </CardContent>
      </Card>
    ))}
  </div>
);

const TEST_STRIP_SKELETON = (
  <Card>
    <CardContent className="min-h-[164px] space-y-3 p-6">
      <Skeleton className="h-5 w-48" />
      <Skeleton className="h-4 w-64" />
      <Skeleton className="h-10 w-full" />
    </CardContent>
  </Card>
);

const TEST_SECTION_SKELETON = (
  <Card className="h-full">
    <CardContent className="min-h-[260px] space-y-3 p-6">
      <Skeleton className="h-5 w-40" />
      <Skeleton className="h-4 w-56" />
      <Skeleton className="h-40 w-full" />
    </CardContent>
  </Card>
);

export default function KpiTestDetailPage() {
  const { id } = useParams({ strict: false }) as { id?: string };
  const testId = id ?? '';
  const { search } = useKpiFilterNavigation();
  const activeWindow = search.window ?? '30d';
  const persistentFilters = pickPersistentKpiFilters(search);
  const listBackSearch = useKpiListBackSearch('/kpi/flaky', persistentFilters);

  const [jiraDialogOpen, setJiraDialogOpen] = React.useState(false);
  const [copiedJira, setCopiedJira] = React.useState(false);
  const [copyStatusText, setCopyStatusText] = React.useState('');
  const [copyFailed, setCopyFailed] = React.useState(false);
  const copyTimerRef = React.useRef<number | undefined>(undefined);
  const jiraSummaryId = React.useId();
  const jiraBodyId = React.useId();

  React.useEffect(() => {
    return () => {
      if (copyTimerRef.current !== undefined) {
        window.clearTimeout(copyTimerRef.current);
      }
    };
  }, []);

  const { data, isLoading, error, refetch } = useKpiTestDetail(testId, {
    ...search,
    window: activeWindow,
  });

  const isNotFoundOrBadId =
    !testId || (error instanceof ApiError && (error.status === 404 || error.status === 400));

  const recentRuns = data?.recent_runs ?? [];
  const latestRun = recentRuns[0];
  const latestRunTarget = latestRun ? splitPathAndSearch(latestRun.report_url) : null;

  const stripItems = React.useMemo(
    () => buildRunHistoryStripItems(data?.run_history ?? []),
    [data?.run_history],
  );
  const hasSkippedInHistory = stripItems.some((item) => item.view.outcome === 'skipped');

  const whereColumns = React.useMemo<ColumnDef<TestDetailLaneRow, unknown>[]>(
    () => [
      {
        id: 'lane',
        header: 'Lane',
        enableSorting: false,
        cell: ({ row }) => {
          const item = row.original;
          return (
            <div className="space-y-0.5">
              <div className="font-medium text-[var(--kpi-text-primary)]">{item.lane}</div>
              <div className="text-xs text-[var(--kpi-text-muted)]">
                {item.stage}
                {item.platform ? ` · ${item.platform}` : ''}
              </div>
            </div>
          );
        },
      },
      {
        id: 'runs_count',
        header: 'CI runs',
        enableSorting: false,
        cell: ({ row }) => (
          <span className="kpi-tabular">{row.original.runs_count.toLocaleString('en-US')}</span>
        ),
      },
      {
        id: 'flaky_count',
        header: 'Flaky runs',
        enableSorting: false,
        cell: ({ row }) => {
          const item = row.original;
          return (
            <span
              className={cn(
                'kpi-tabular font-semibold',
                item.flaky_count > 0 ? 'text-[var(--kpi-rk-fg)]' : 'text-[var(--kpi-text-muted)]',
              )}
            >
              {item.flaky_count.toLocaleString('en-US')}
            </span>
          );
        },
      },
      {
        id: 'flake_rate',
        header: 'Flaky run rate',
        enableSorting: false,
        cell: ({ row }) => (
          <span className="kpi-tabular text-xs text-[var(--kpi-text-secondary)]">
            {formatGradeDisplayValue({ value: row.original.flake_rate }, 'percent')}
          </span>
        ),
      },
    ],
    [],
  );

  const recentRunsColumns = React.useMemo<ColumnDef<TestDetailRunPoint, unknown>[]>(
    () => [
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
        id: 'lane',
        header: 'Lane',
        enableSorting: false,
        cell: ({ row }) => (
          <div className="space-y-0.5">
            <div className="font-medium text-[var(--kpi-text-primary)]">{row.original.lane}</div>
            {row.original.platform && (
              <div className="text-xs text-[var(--kpi-text-muted)]">{row.original.platform}</div>
            )}
          </div>
        ),
      },
      {
        id: 'pr_commit',
        header: 'PR and commit',
        enableSorting: false,
        cell: ({ row }) => {
          const item = row.original;
          return (
            <div className="kpi-tabular flex flex-wrap items-center gap-1.5 text-xs">
              {item.gh_pr_number !== null ? (
                isSafeHttpUrl(item.github_pr_url) ? (
                  <a
                    href={item.github_pr_url}
                    target="_blank"
                    rel="noopener noreferrer"
                    className="font-medium text-[var(--kpi-link)] hover:underline"
                  >
                    #{item.gh_pr_number}
                  </a>
                ) : (
                  <span className="font-medium text-[var(--kpi-text-primary)]">
                    #{item.gh_pr_number}
                  </span>
                )
              ) : (
                <span className="text-[var(--kpi-text-secondary)]">{item.branch}</span>
              )}
              <span className="text-[var(--kpi-text-muted)]">· {item.short_sha}</span>
            </div>
          );
        },
      },
      {
        id: 'result',
        header: 'Result',
        enableSorting: false,
        cell: ({ row }) => {
          const view = classifyRunOutcomeView(row.original.outcome);
          return <GradePill status={view.gradeStatus} label={view.shortLabel} />;
        },
      },
      {
        id: 'attempts',
        header: 'Attempts',
        enableSorting: false,
        cell: ({ row }) => (
          <span className="text-xs text-[var(--kpi-text-secondary)]">
            {formatAttemptsSummary(row.original.attempts_summary)}
          </span>
        ),
      },
      {
        id: 'report',
        header: '',
        enableSorting: false,
        cell: ({ row }) => {
          const target = splitPathAndSearch(row.original.report_url);
          return (
            <Link
              to={target.pathname}
              search={target.search}
              className="inline-flex items-center gap-1 whitespace-nowrap text-xs font-medium text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
            >
              <span>Report</span>
              <ArrowRight className="h-3.5 w-3.5" aria-hidden="true" />
            </Link>
          );
        },
      },
    ],
    [],
  );

  if (isNotFoundOrBadId) {
    const isBadRequest = error instanceof ApiError && error.status === 400;
    return (
      <div className="space-y-6">
        <h1 className="text-2xl font-bold tracking-tight text-[var(--kpi-text-primary)]">
          {isBadRequest ? 'Invalid test ID' : 'Test not found'}
        </h1>
        <Card>
          <CardHeader>
            <CardTitle>
              {isBadRequest ? 'Malformed test identifier' : 'No matching test record'}
            </CardTitle>
            <CardDescription>
              {isBadRequest
                ? `The test identifier "${testId}" is not a valid UUID.`
                : `No test matching "${testId}" was found in KPI records.`}
            </CardDescription>
          </CardHeader>
          <CardContent>
            <Link
              to="/kpi/flaky"
              search={listBackSearch}
              className="inline-flex items-center gap-1.5 text-sm font-medium text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
            >
              <span>Back to flaky tests</span>
              <ArrowRight className="h-4 w-4" aria-hidden="true" />
            </Link>
          </CardContent>
        </Card>
      </div>
    );
  }

  const notices = data?.notices ?? [];
  const stateBadge = data ? formatTestStateBadge(data.state, data.is_flaky) : null;
  const summary = data?.summary;
  const howItFails = data?.how_it_fails ?? [];
  const whereItFlakes = data?.where_it_flakes ?? [];

  const jiraSummary = data ? buildJiraIssueSummary(data) : '';
  const jiraBody = data ? buildJiraTemplateText(data, howItFails, latestRun?.report_url) : '';
  const jiraUrl = data ? buildJiraCreateUrl(data, howItFails, latestRun?.report_url) : '';

  const scheduleCopyReset = (clearStatus: boolean) => {
    if (copyTimerRef.current !== undefined) {
      window.clearTimeout(copyTimerRef.current);
    }
    copyTimerRef.current = window.setTimeout(() => {
      setCopiedJira(false);
      if (clearStatus) {
        setCopyStatusText('');
      }
    }, 2000);
  };

  const handleCopyJira = () => {
    const fullText = `${jiraSummary}\n\n${jiraBody}`;
    if (typeof navigator === 'undefined' || !navigator.clipboard?.writeText) {
      setCopiedJira(false);
      setCopyFailed(true);
      setCopyStatusText('Clipboard unavailable — copy from the fields above.');
      return;
    }
    void navigator.clipboard
      .writeText(fullText)
      .then(() => {
        setCopyFailed(false);
        setCopiedJira(true);
        setCopyStatusText('Copied Jira summary and description.');
        scheduleCopyReset(true);
      })
      .catch(() => {
        setCopiedJira(false);
        setCopyFailed(true);
        setCopyStatusText('Clipboard permission denied — copy from the fields above.');
      });
  };

  const runHistoryTitle =
    stripItems.length === 1
      ? 'Run history · 1 run in window'
      : stripItems.length > 1 && stripItems.length < 30
        ? `Run history · all ${stripItems.length} runs in window`
        : 'Run history · last 30 runs';

  return (
    <div className="space-y-6">
      <div className="flex min-h-8 min-w-0 flex-col gap-2 sm:flex-row sm:items-end sm:justify-between">
        <Link
          to="/kpi/flaky"
          search={listBackSearch}
          className="inline-flex min-h-8 items-center gap-1.5 text-sm font-medium text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
        >
          <ArrowLeft className="h-3.5 w-3.5" aria-hidden="true" />
          <span>Back to flaky tests</span>
        </Link>
        <DataFreshness
          computedAt={data?.computed_at}
          sampleSize={data?.sample_size}
          sampleUnit="runs"
          windowValue={activeWindow}
        />
      </div>

      {notices.length > 0 && <NoticeBanner notices={notices} />}

      {/* Header + Actions */}
      <PanelBoundary
        title="Test metadata"
        isLoading={isLoading}
        error={error}
        skeleton={TEST_HERO_SKELETON}
        onRetry={() => void refetch()}
      >
        {data && (
          <Card>
            <CardContent className="space-y-4 p-6">
              <div className="flex flex-wrap items-center gap-2">
                {stateBadge && <GradePill status={stateBadge.status} label={stateBadge.label} />}
                <span className="text-xs text-[var(--kpi-text-muted)]">
                  {formatRepoDisplayName(data.repository)} · {data.framework}
                  {shouldShowDistinctApp(data.repository, data.app) ? ` · ${data.app}` : ''}
                </span>
                {data.latest_verdict_label && (
                  <Badge variant="outline">
                    {formatTriageOutcomeBadge(data.latest_verdict_label).label}
                  </Badge>
                )}
              </div>

              <div className="min-w-0 space-y-1">
                <h1 className="min-w-0 break-words [overflow-wrap:anywhere] text-xl font-bold tracking-tight text-[var(--kpi-text-primary)] sm:text-2xl">
                  {data.full_title}
                </h1>
                <p className="break-words text-xs text-[var(--kpi-text-muted)]">
                  {data.file} · {data.repository}
                  {data.zephyr_key ? ` · ${data.zephyr_key}` : ''}
                </p>
              </div>

              <div className="flex flex-wrap items-center gap-2">
                {latestRunTarget ? (
                  <Link
                    to={latestRunTarget.pathname}
                    search={latestRunTarget.search}
                    className="inline-flex min-h-8 items-center gap-1.5 rounded-md border border-[var(--kpi-control-border)] bg-[var(--kpi-bg-card)] px-3 py-1 text-xs font-medium text-[var(--kpi-text-primary)] transition-colors hover:bg-[var(--kpi-bg-subtle)]"
                  >
                    <span>Latest report</span>
                    <ArrowRight className="h-3.5 w-3.5" aria-hidden="true" />
                  </Link>
                ) : (
                  <Button variant="outline" size="sm" disabled>
                    Latest report
                  </Button>
                )}

                {isSafeHttpUrl(data.github_file_url) && (
                  <a
                    href={data.github_file_url}
                    target="_blank"
                    rel="noopener noreferrer"
                    className="inline-flex min-h-8 items-center gap-1.5 rounded-md border border-[var(--kpi-control-border)] bg-[var(--kpi-bg-card)] px-3 py-1 text-xs font-medium text-[var(--kpi-text-primary)] transition-colors hover:bg-[var(--kpi-bg-subtle)]"
                  >
                    <span>Open file in GitHub</span>
                    <ExternalLink className="h-3.5 w-3.5" aria-hidden="true" />
                  </a>
                )}

                <Button
                  variant="outline"
                  size="sm"
                  onClick={() => {
                    setCopiedJira(false);
                    setJiraDialogOpen(true);
                  }}
                >
                  <Ticket className="h-3.5 w-3.5" aria-hidden="true" />
                  <span>Create Jira ticket</span>
                </Button>
              </div>
            </CardContent>
          </Card>
        )}
      </PanelBoundary>

      {/* 4 Summary Tiles */}
      <PanelBoundary
        title="Test summary metrics"
        isLoading={isLoading}
        error={error}
        skeleton={TEST_SUMMARY_SKELETON}
        onRetry={() => void refetch()}
      >
        {summary && (
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4">
            <Card>
              <CardHeader className="pb-2">
                <CardTitle>Flaky commit rate</CardTitle>
              </CardHeader>
              <CardContent className="space-y-1">
                <div className="kpi-tabular text-3xl font-bold text-[var(--kpi-text-primary)]">
                  {formatGradeDisplayValue({ value: summary.flake_rate }, 'percent')}
                </div>
                <p className="kpi-tabular text-xs text-[var(--kpi-text-muted)]">
                  {summary.flaky_commits.toLocaleString('en-US')} of{' '}
                  {summary.total_commits.toLocaleString('en-US')}{' '}
                  {summary.total_commits === 1 ? 'commit' : 'commits'} flaky
                </p>
              </CardContent>
            </Card>

            <Card>
              <CardHeader className="pb-2">
                <CardTitle>CI runs affected</CardTitle>
              </CardHeader>
              <CardContent className="space-y-1">
                <div className="kpi-tabular text-3xl font-bold text-[var(--kpi-text-primary)]">
                  {summary.runs_affected.toLocaleString('en-US')}
                </div>
                <p className="kpi-tabular text-xs text-[var(--kpi-text-muted)]">
                  {summary.total_runs.toLocaleString('en-US')} total{' '}
                  {summary.total_runs === 1 ? 'run' : 'runs'} · {formatWindowLabel(activeWindow)}
                </p>
              </CardContent>
            </Card>

            <Card>
              <CardHeader className="pb-2">
                <CardTitle>First flaky</CardTitle>
              </CardHeader>
              <CardContent className="space-y-1">
                <div className="kpi-tabular text-3xl font-bold text-[var(--kpi-text-primary)]">
                  {summary.first_flaky_at ? formatShortMonthDay(summary.first_flaky_at) : 'None'}
                </div>
                <p className="break-words text-xs text-[var(--kpi-text-muted)]">
                  {summary.first_flaky_at ? 'First flaky in window' : 'No flaky commits in window'}
                </p>
              </CardContent>
            </Card>

            <Card>
              <CardHeader className="pb-2">
                <CardTitle>Last flaky</CardTitle>
              </CardHeader>
              <CardContent className="space-y-1">
                <div className="kpi-tabular text-3xl font-bold text-[var(--kpi-text-primary)]">
                  {summary.last_flaky_at ? formatRelativeAge(summary.last_flaky_at) : 'None'}
                </div>
                <p className="kpi-tabular text-xs text-[var(--kpi-text-muted)]">
                  {summary.last_flaky_at
                    ? `${summary.flaky_count.toLocaleString('en-US')} flaky · ${summary.fail_count.toLocaleString('en-US')} failed`
                    : 'No flaky commits in window'}
                </p>
              </CardContent>
            </Card>
          </div>
        )}
      </PanelBoundary>

      {/* Run history strip */}
      <PanelBoundary
        title={runHistoryTitle}
        isLoading={isLoading}
        error={error}
        skeleton={TEST_STRIP_SKELETON}
        onRetry={() => void refetch()}
      >
        <Card>
          <CardHeader>
            <div className="flex flex-wrap items-baseline justify-between gap-2">
              <CardTitle>{runHistoryTitle}</CardTitle>
              <CardDescription>Each square opens that run&apos;s report.</CardDescription>
            </div>
          </CardHeader>
          <CardContent className="space-y-3">
            <ul className="flex flex-wrap items-center gap-3 text-xs text-[var(--kpi-text-secondary)]">
              <li className="inline-flex items-center gap-1.5">
                <span className="inline-flex h-5 w-5 items-center justify-center rounded border border-[var(--kpi-ok-bar)]/40 bg-[var(--kpi-ok-bg)] text-xs font-bold text-[var(--kpi-ok-fg)]">
                  ✓
                </span>
                <span>Passed</span>
              </li>
              <li className="inline-flex items-center gap-1.5">
                <span className="inline-flex h-5 w-5 items-center justify-center rounded border border-[var(--kpi-rk-bar)]/40 bg-[var(--kpi-rk-bg)] text-xs font-bold text-[var(--kpi-rk-fg)]">
                  ↻
                </span>
                <span>Flaky (failed, then passed on retry)</span>
              </li>
              <li className="inline-flex items-center gap-1.5">
                <span className="inline-flex h-5 w-5 items-center justify-center rounded border border-[var(--kpi-of-bar)]/40 bg-[var(--kpi-of-bg)] text-xs font-bold text-[var(--kpi-of-fg)]">
                  ✕
                </span>
                <span>Failed</span>
              </li>
              {hasSkippedInHistory && (
                <li className="inline-flex items-center gap-1.5">
                  <span className="inline-flex h-5 w-5 items-center justify-center rounded border border-[var(--kpi-border)] bg-[var(--kpi-na-bg)] text-xs font-bold text-[var(--kpi-na-fg)]">
                    –
                  </span>
                  <span>Skipped</span>
                </li>
              )}
            </ul>

            {stripItems.length === 0 ? (
              <p className="text-sm text-[var(--kpi-text-muted)]">
                No runs recorded for this test in this window.
              </p>
            ) : (
              <div className="space-y-2">
                <div className="flex flex-wrap gap-1.5">
                  {stripItems.map((item) => {
                    const target = splitPathAndSearch(item.reportUrl);
                    return (
                      <Link
                        key={item.key}
                        to={target.pathname}
                        search={target.search}
                        aria-label={item.ariaLabel}
                        title={item.title}
                        className={cn(
                          'inline-flex h-8 w-8 items-center justify-center rounded-md text-sm font-bold transition-transform hover:scale-105',
                          item.view.squareClass,
                        )}
                      >
                        {item.view.symbol}
                      </Link>
                    );
                  })}
                </div>
                <div className="flex items-center justify-between text-xs text-[var(--kpi-text-muted)]">
                  <span>Oldest</span>
                  <span>Newest</span>
                </div>
              </div>
            )}
          </CardContent>
        </Card>
      </PanelBoundary>

      {/* How it fails + Where it flakes */}
      <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
        <div className="min-w-0">
          <PanelBoundary
            title="How it fails"
            isLoading={isLoading}
            error={error}
            skeleton={TEST_SECTION_SKELETON}
            onRetry={() => void refetch()}
          >
            <Card className="h-full">
              <CardHeader>
                <CardTitle>How it fails</CardTitle>
                <CardDescription>Error signatures for this test, grouped</CardDescription>
              </CardHeader>
              <CardContent>
                {howItFails.length === 0 ? (
                  <p className="text-sm text-[var(--kpi-text-muted)]">
                    No failure signatures recorded in this window.
                  </p>
                ) : (
                  <ul className="divide-y divide-[var(--kpi-divider)]">
                    {howItFails.map((sig) => (
                      <li key={sig.signature_id} className="space-y-1.5 py-3 first:pt-0 last:pb-0">
                        <div className="flex flex-wrap items-center gap-2 text-xs">
                          <Badge variant="secondary">{sig.category || 'Failure'}</Badge>
                          <span className="kpi-tabular font-semibold text-[var(--kpi-text-primary)]">
                            {sig.occurrence_count.toLocaleString('en-US')}{' '}
                            {sig.occurrence_count === 1 ? 'hit' : 'hits'}
                          </span>
                          {sig.latest_verdict_label && (
                            <Badge variant="outline">
                              {formatTriageOutcomeBadge(sig.latest_verdict_label).label}
                            </Badge>
                          )}
                        </div>
                        <Link
                          to="/kpi/failures/$id"
                          params={{ id: sig.signature_id }}
                          search={persistentFilters}
                          className="block text-sm font-medium text-[var(--kpi-link)] hover:text-[var(--kpi-link-hover)] hover:underline"
                        >
                          {sig.short_summary || sig.normalized_message}
                        </Link>
                        {(sig.top_frame || sig.error_class) && (
                          <p className="truncate font-mono text-xs text-[var(--kpi-text-muted)]">
                            {shortFrameLocation(sig.top_frame) || sig.error_class}
                          </p>
                        )}
                      </li>
                    ))}
                  </ul>
                )}
              </CardContent>
            </Card>
          </PanelBoundary>
        </div>

        <div className="min-w-0">
          <PanelBoundary
            title="Where it flakes"
            isLoading={isLoading}
            error={error}
            skeleton={TEST_SECTION_SKELETON}
            onRetry={() => void refetch()}
          >
            <Card className="h-full">
              <CardHeader>
                <CardTitle>Where it flakes</CardTitle>
                <CardDescription>Breakdown across CI lanes and platforms</CardDescription>
              </CardHeader>
              <CardContent>
                <KpiDataTable
                  data={whereItFlakes}
                  columns={whereColumns}
                  caption="Lanes where this test runs and flakes"
                  emptyMessage="No lane breakdown recorded in this window."
                />
              </CardContent>
            </Card>
          </PanelBoundary>
        </div>
      </div>

      {/* Recent runs */}
      <PanelBoundary
        title="Recent runs"
        isLoading={isLoading}
        error={error}
        skeleton={TEST_SECTION_SKELETON}
        onRetry={() => void refetch()}
      >
        <Card>
          <CardHeader>
            <CardTitle>Recent runs</CardTitle>
            <CardDescription>Newest first · each row links to the run report</CardDescription>
          </CardHeader>
          <CardContent>
            <KpiDataTable
              data={recentRuns}
              columns={recentRunsColumns}
              caption="Recent CI runs for this test"
              emptyMessage="No recent runs recorded in this window."
            />
          </CardContent>
        </Card>
      </PanelBoundary>

      {/* Jira Ticket Dialog */}
      <Dialog
        open={jiraDialogOpen}
        onOpenChange={(open) => {
          setJiraDialogOpen(open);
          if (!open) {
            setCopiedJira(false);
            setCopyFailed(false);
            setCopyStatusText('');
          }
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Create Jira ticket</DialogTitle>
            <DialogDescription>
              Copy the prefilled test summary or open Jira with these details pre-populated.
            </DialogDescription>
          </DialogHeader>

          <div className="space-y-3">
            <div className="space-y-1">
              <label
                htmlFor={jiraSummaryId}
                className="text-xs font-medium text-[var(--kpi-text-secondary)]"
              >
                Summary
              </label>
              <input
                id={jiraSummaryId}
                type="text"
                readOnly
                value={jiraSummary}
                className="w-full rounded-md border border-[var(--kpi-control-border)] bg-[var(--kpi-bg-inset)] px-3 py-1.5 text-xs text-[var(--kpi-text-primary)]"
              />
            </div>

            <div className="space-y-1">
              <label
                htmlFor={jiraBodyId}
                className="text-xs font-medium text-[var(--kpi-text-secondary)]"
              >
                Description
              </label>
              <textarea
                id={jiraBodyId}
                readOnly
                rows={8}
                value={jiraBody}
                className="w-full rounded-md border border-[var(--kpi-control-border)] bg-[var(--kpi-bg-inset)] p-3 font-mono text-xs text-[var(--kpi-text-primary)]"
              />
            </div>
          </div>

          <DialogFooter className="flex-wrap items-center gap-2">
            <span
              role="status"
              aria-live="polite"
              className={cn(
                'mr-auto text-xs',
                copyFailed ? 'text-[var(--kpi-of-fg)]' : 'text-[var(--kpi-ok-fg)]',
                copyStatusText ? 'opacity-100' : 'opacity-0',
              )}
            >
              {copyStatusText}
            </span>
            <Button variant="outline" size="sm" onClick={handleCopyJira}>
              {copiedJira ? (
                <>
                  <Check className="h-3.5 w-3.5" aria-hidden="true" />
                  <span>Copied</span>
                </>
              ) : (
                <>
                  <Copy className="h-3.5 w-3.5" aria-hidden="true" />
                  <span>Copy details</span>
                </>
              )}
            </Button>

            {isSafeHttpUrl(jiraUrl) && (
              <a
                href={jiraUrl}
                target="_blank"
                rel="noopener noreferrer"
                className="inline-flex min-h-8 items-center justify-center gap-1.5 rounded-md bg-[var(--kpi-repo-active-bg)] px-3 py-1 text-xs font-medium text-[var(--kpi-repo-active-fg)] transition-opacity hover:opacity-90"
              >
                <span>Open in Jira</span>
                <ExternalLink className="h-3.5 w-3.5" aria-hidden="true" />
              </a>
            )}

            <DialogClose
              render={
                <Button variant="ghost" size="sm">
                  Close
                </Button>
              }
            />
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
