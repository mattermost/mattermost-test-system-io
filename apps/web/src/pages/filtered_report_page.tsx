import { useEffect, useMemo } from 'react';
import { useParams, useNavigate, useSearch } from '@tanstack/react-router';
import { useQueries } from '@tanstack/react-query';
import {
  useConsolidatedResults,
  useReportDetail,
  useOrchestrationRun,
  useOrchestrationRuns,
  fetchReportDetail,
  fetchReportSuites,
} from '@/services/api';
import { Breadcrumb } from '@/components/breadcrumb';
import { TestSuitesView } from '@/components/test_suites_view';
import { RunAttemptSelector } from '@/components/run_attempt_selector';
import { Loader2, Inbox, AlertTriangle, Layers, ListTree, GitMerge } from 'lucide-react';
import { ContributingReportsList } from '@/components/contributing_reports_list';
import { ReportSummary, resolveEffectiveReportStatus } from '@/components/report_summary';
import { isRetestName } from '@/components/report_card_parts';
import { Tabs, TabsList, TabsTrigger, TabsContent } from '@/components/ui/tabs';
import { OrchestrationTab } from '@/components/orchestration/orchestration_tab';
import type { CompositeIdentity } from '@/types/orchestration';
import { encodeBranchPathSegment } from '@/lib/report_urls';
import { onGlobalOrchestrationEvent } from '@/services/websocket';

function formatDate(dateString: string): string {
  return new Date(dateString).toLocaleString(undefined, {
    year: 'numeric',
    month: 'short',
    day: 'numeric',
    hour: 'numeric',
    minute: '2-digit',
  });
}

export type FilteredReportPageProps = {
  repo?: string;
  branch?: string;
  commit?: string;
  name?: string;
};

export function FilteredReportPage(props: FilteredReportPageProps = {}) {
  const params = useParams({ strict: false }) as {
    repo?: string;
    branch?: string;
    commit?: string;
    name?: string;
  };

  const repo = props.repo ?? params.repo;
  const branch = props.branch ?? params.branch;
  const commit = props.commit ?? params.commit;
  const name = props.name ?? params.name;

  const navigate = useNavigate();
  const search = useSearch({ strict: false }) as Record<string, unknown>;
  const getSearchStr = (key: string): string | undefined => {
    const val = search[key];
    if (typeof val === 'string' && val.length > 0) return val;
    if (typeof val === 'number' && Number.isFinite(val)) return String(val);
    return undefined;
  };

  const run_attempt_raw = getSearchStr('run_attempt') ?? getSearchStr('gh_run_attempt');
  const parsed_attempt = run_attempt_raw ? parseInt(run_attempt_raw, 10) : NaN;
  const run_attempt =
    Number.isFinite(parsed_attempt) && parsed_attempt > 0 ? parsed_attempt : undefined;
  const gid = getSearchStr('gid');
  const gh_run_id_param = getSearchStr('gh_run_id');
  const gh_run_attempt_param = getSearchStr('gh_run_attempt');

  // Step 1: consolidated results to find contributing report IDs.
  const { data, isLoading, error } = useConsolidatedResults(
    repo || '',
    branch || '',
    commit || '',
    name || '',
    run_attempt,
    gid,
    gh_run_id_param,
  );

  // Step 2: Fetch all contributing reports details
  const contributingIds = data?.contributing_reports ?? [];
  const allReportQueries = useQueries({
    queries: contributingIds.map((id) => ({
      queryKey: ['report-detail', id],
      queryFn: () => fetchReportDetail(id),
      enabled: !!id,
    })),
  });

  // Find the latest contributing report (most recent created_at) for header metadata
  const latestReportId = useMemo(() => {
    let latestId = '';
    let latestTime = '';
    for (const q of allReportQueries) {
      if (!q.data) continue;
      if (!latestTime || q.data.created_at > latestTime) {
        latestTime = q.data.created_at;
        latestId = q.data.id;
      }
    }
    return latestId || (data?.contributing_reports?.[0] ?? '');
  }, [allReportQueries, data]);

  const { data: report } = useReportDetail(latestReportId);

  const allSuitesQueries = useQueries({
    queries: contributingIds.map((id) => ({
      queryKey: ['report', id, 'suites'],
      queryFn: () => fetchReportSuites(id),
      enabled: !!id,
    })),
  });

  const mergedSuites = useMemo(() => {
    const suites: import('@/types').TestSuite[] = [];
    const reports: import('@/types').ReportEntryInfo[] = [];
    for (const q of allSuitesQueries) {
      if (!q.data) continue;
      if (q.data.suites) suites.push(...q.data.suites);
      if (q.data.reports) reports.push(...q.data.reports);
    }
    return { suites, reports };
  }, [allSuitesQueries]);

  const isLoadingSuites = allSuitesQueries.some((q) => q.isLoading);
  const suitesQueryError = allSuitesQueries.find((q) => q.isError)?.error;
  const hasPartialSuiteData =
    allSuitesQueries.some((q) => q.isError) && mergedSuites.suites.length > 0;

  // Check for orchestration runs only when no contributing reports have been
  // uploaded yet (e.g. a live orchestration run before shards upload). When
  // reports already exist, `report.orchestration` from `/api/v1/reports/{id}`
  // indicates whether an orchestration run exists so we never fire 404
  // `/orchestration/status` calls on non-orchestrated runs.
  const hasContributingReports = contributingIds.length > 0;
  const reportHasOrchestration =
    Boolean(report?.orchestration) || allReportQueries.some((q) => Boolean(q.data?.orchestration));
  const shouldCheckOrchestrationRuns =
    !isLoading && !hasContributingReports && !reportHasOrchestration;
  const { data: candidate_runs, refetch: refetchCandidateRuns } = useOrchestrationRuns(
    {
      repository: repo || '',
      commit_sha: commit || '',
      name: name || '',
      branch: branch || undefined,
    },
    shouldCheckOrchestrationRuns,
  );

  const need_resolve = shouldCheckOrchestrationRuns && !gh_run_id_param && !report?.gh_run_id;
  const auto_resolved_run = useMemo(() => {
    if (!need_resolve || !candidate_runs || candidate_runs.length === 0) return undefined;
    const inProgress = candidate_runs.filter((r) => r.status === 'in_progress');
    const pool = inProgress.length > 0 ? inProgress : candidate_runs;
    return [...pool].sort((a, b) =>
      a.started_at < b.started_at ? 1 : a.started_at > b.started_at ? -1 : 0,
    )[0];
  }, [need_resolve, candidate_runs]);

  useEffect(() => {
    if (!auto_resolved_run) return;
    void navigate({
      search: ((prev: Record<string, unknown>) => {
        const next: Record<string, unknown> = {
          ...prev,
          gh_run_id: auto_resolved_run.gh_run_id,
        };
        if (auto_resolved_run.gh_run_attempt && !gh_run_attempt_param) {
          next.gh_run_attempt = auto_resolved_run.gh_run_attempt;
        }
        return next;
      }) as never,
      replace: true,
      resetScroll: false,
    });
  }, [auto_resolved_run, navigate, gh_run_attempt_param]);

  // Composite identity for the orchestration query. `gh_run_id` may arrive
  // from the URL search param (preferred, set by direct links), the latest
  // contributing report's metadata once the report fetch resolves, or the
  // single auto-resolved candidate from /orchestration/runs (stamped into the
  // URL by the effect above on its next render). Only when orchestration is
  // confirmed (via `report.orchestration` or `/orchestration/runs`) do we
  // query `/orchestration/status`.
  const auto_resolved_run_id = auto_resolved_run?.gh_run_id;
  const orchestrationIdentity = useMemo<CompositeIdentity>(
    () => ({
      repository: repo || '',
      commit_sha: commit || '',
      gh_run_id: gh_run_id_param || report?.gh_run_id || auto_resolved_run_id || '',
      name: name || '',
      // Follow the attempt shown in the results: a picked #N, else the URL's
      // gh_run_attempt, else the latest attempt the results resolved to.
      gh_run_attempt: run_attempt
        ? String(run_attempt)
        : (gh_run_attempt_param ?? String(data?.latest_run_attempt ?? 1)),
      branch: branch || undefined,
    }),
    [
      repo,
      commit,
      gh_run_id_param,
      report?.gh_run_id,
      auto_resolved_run_id,
      name,
      run_attempt,
      gh_run_attempt_param,
      data?.latest_run_attempt,
      branch,
    ],
  );

  const hasMatchingCandidateRun = Boolean(
    candidate_runs &&
    (gh_run_id_param
      ? candidate_runs.some((r) => r.gh_run_id === gh_run_id_param)
      : candidate_runs.length > 0),
  );
  const shouldFetchOrchestration =
    reportHasOrchestration || (!isLoading && !hasContributingReports && hasMatchingCandidateRun);

  // When opened for a live run before /orchestration/begin or report uploads
  // land, /orchestration/runs initially returns empty. Refresh via matching
  // orchestration WS events and bounded 5s polling (12 attempts, matching
  // useOrchestrationRun's budget) so explicit gh_run_id links recover cleanly.
  const shouldWaitForCandidateRun = shouldCheckOrchestrationRuns && !hasMatchingCandidateRun;
  const shouldPollCandidateRuns =
    shouldWaitForCandidateRun && Boolean(gh_run_id_param) && candidate_runs !== undefined;

  useEffect(() => {
    if (!shouldWaitForCandidateRun || !refetchCandidateRuns) return;
    return onGlobalOrchestrationEvent((event) => {
      const id = event.identity;
      if (id.name !== (name || '')) return;
      if (gh_run_id_param && id.gh_run_id !== gh_run_id_param) return;
      const targetRepo = (repo || '').toLowerCase();
      const eventRepo = id.repository.toLowerCase();
      if (
        targetRepo &&
        eventRepo !== targetRepo &&
        !eventRepo.endsWith(`/${targetRepo}`) &&
        !targetRepo.endsWith(`/${eventRepo}`)
      ) {
        return;
      }
      const targetCommit = (commit || '').toLowerCase();
      const eventCommit = id.commit_sha.toLowerCase();
      if (
        targetCommit &&
        !eventCommit.startsWith(targetCommit) &&
        !targetCommit.startsWith(eventCommit)
      ) {
        return;
      }
      void refetchCandidateRuns();
    });
  }, [shouldWaitForCandidateRun, repo, commit, name, gh_run_id_param, refetchCandidateRuns]);

  useEffect(() => {
    if (!shouldPollCandidateRuns || !refetchCandidateRuns) return;
    let pollCount = 0;
    const maxPolls = 12;
    const timer = window.setInterval(() => {
      if (typeof document !== 'undefined' && document.visibilityState === 'hidden') {
        return;
      }
      pollCount += 1;
      void refetchCandidateRuns();
      if (pollCount >= maxPolls) {
        window.clearInterval(timer);
      }
    }, 5000);
    return () => window.clearInterval(timer);
  }, [shouldPollCandidateRuns, repo, commit, name, branch, gh_run_id_param, refetchCandidateRuns]);

  const { data: orchestrationRun } = useOrchestrationRun(orchestrationIdentity, {
    enabled: shouldFetchOrchestration,
  });

  // Sum report entries across every contributing group, split by retest vs
  // numbered shard so the summary can render the "4+1 reports" form.
  const reportCountSplit = useMemo(() => {
    let numbered = 0;
    let retest = 0;
    for (const q of allReportQueries) {
      if (!q.data?.reports) continue;
      for (const e of q.data.reports) {
        if (isRetestName(e.gh_job_name) || isRetestName(e.display_name)) {
          retest++;
        } else {
          numbered++;
        }
      }
    }
    return { numbered, retest };
  }, [allReportQueries]);

  // Map each per-shard report_id → display_name by flattening every contributing
  // group's reports[] entries. Used to enrich consolidated spec history with
  // the shard the attempt came from.
  const shardNamesByReportId = useMemo(() => {
    const map = new Map<string, string>();
    for (const q of allReportQueries) {
      if (!q.data?.reports) continue;
      for (const entry of q.data.reports) {
        map.set(entry.id, entry.display_name);
      }
    }
    return map;
  }, [allReportQueries]);

  // crossShardHistory[full_title] = list of per-shard attempts for that spec,
  // joined to the shard display_name. TestSuitesView renders a per-spec
  // "Across shards" section when the list has more than one entry (or any
  // failed entry for a currently-passing spec).
  const crossShardHistory = useMemo(() => {
    const map = new Map<string, import('@/types').CrossShardAttempt[]>();
    if (!data?.specs) return map;
    for (const spec of data.specs) {
      if (!spec.history || spec.history.length === 0) continue;
      const attempts = spec.history.map((h) => ({
        report_id: h.report_id,
        display_name: shardNamesByReportId.get(h.report_id) || '',
        status: h.status,
        duration_ms: h.duration_ms,
        error_message: h.error_message,
        error_stack: h.error_stack,
        errors_json: h.errors_json,
        created_at: h.created_at,
        run_attempt: h.run_attempt,
        screenshots: h.screenshots,
      }));
      map.set(spec.full_title, attempts);
    }
    return map;
  }, [data?.specs, shardNamesByReportId]);

  // Build per-report test result status from suites across ALL contributing reports
  const reportTestStatus = useMemo(() => {
    const map = new Map<string, 'passed' | 'failed' | 'flaky'>();
    for (const q of allSuitesQueries) {
      if (!q.data?.suites) continue;
      for (const suite of q.data.suites) {
        if (!suite.report_id) continue;
        const current = map.get(suite.report_id) || 'passed';
        if (suite.failed_count > 0) {
          map.set(suite.report_id, 'failed');
        } else if ((suite.flaky_count ?? 0) > 0 && current !== 'failed') {
          map.set(suite.report_id, 'flaky');
        } else if (!map.has(suite.report_id)) {
          map.set(suite.report_id, 'passed');
        }
      }
    }
    return map;
  }, [allSuitesQueries]);

  // Group reports by run ID, then by run attempt within each run
  const reportsByRun = (() => {
    type ReportChipEntry = { id: string; reportId: string; display_name: string; status: string };
    type AttemptGroup = { attempt: string; reports: ReportChipEntry[] };
    type RunGroup = { runId: string; createdAt: string; attempts: AttemptGroup[] };

    const runMap = new Map<
      string,
      { createdAt: string; attemptMap: Map<string, ReportChipEntry[]> }
    >();

    for (const q of allReportQueries) {
      if (!q.data) continue;
      const runId = q.data.gh_run_id || 'unknown';
      const attempt = q.data.gh_run_attempt || '1';

      if (!runMap.has(runId)) {
        runMap.set(runId, { createdAt: q.data.created_at, attemptMap: new Map() });
      }
      const run = runMap.get(runId)!;
      if (!run.attemptMap.has(attempt)) run.attemptMap.set(attempt, []);
      for (const entry of q.data.reports) {
        run.attemptMap.get(attempt)!.push({
          id: entry.id,
          reportId: q.data.id,
          display_name: entry.display_name,
          status: entry.status,
        });
      }
    }

    // Build sorted run groups: runs sorted by createdAt descending, attempts ascending
    const groups: RunGroup[] = [];
    for (const [runId, { createdAt, attemptMap }] of runMap) {
      const attempts: AttemptGroup[] = [...attemptMap.keys()]
        .sort((a, b) => parseInt(a) - parseInt(b))
        .map((attempt) => ({ attempt, reports: attemptMap.get(attempt)! }));
      groups.push({ runId, createdAt, attempts });
    }
    groups.sort((a, b) => new Date(b.createdAt).getTime() - new Date(a.createdAt).getTime());
    return groups;
  })();

  // Tab control. The default is "combine" — it routes to the dispatch
  // view when orchestration data exists and falls back to reports when
  // only the framework's report group is available, so the user lands
  // on whichever single source of truth applies.
  const reportGroupHasData = !!data && data.total_specs > 0;
  const orchestrationHasData = !!orchestrationRun;
  const orchestrationHasUnits =
    !!orchestrationRun &&
    (orchestrationRun.status === 'in_progress' ||
      (orchestrationRun.units !== undefined
        ? orchestrationRun.units.length > 0
        : orchestrationRun.total_units > 0));
  const tabFromUrl = getSearchStr('tab');
  const isValidTab =
    tabFromUrl === 'combine' || tabFromUrl === 'dispatch' || tabFromUrl === 'reports';
  const activeTab = isValidTab ? tabFromUrl : 'combine';

  // Tabs are hidden by default — the page renders only the Combine view,
  // which is the merged single-source-of-truth picture. They're revealed
  // when the user opts into comparison via `?compare=1`, or implicitly
  // when an explicit `?tab=...` deep-link is followed (so existing links
  // still land on the requested tab without also passing `compare=1`).
  const showTabs = getSearchStr('compare') === '1' || isValidTab;

  const handleTabChange = (next: string) => {
    void navigate({
      search: ((prev: Record<string, unknown>) => ({
        ...prev,
        tab: next,
      })) as never,
      replace: true,
      resetScroll: false,
    });
  };

  const bothMissing =
    !isLoading && !error && data && data.total_specs === 0 && !orchestrationHasData;

  const orchestrationIdentityIsResolvable = !!orchestrationIdentity.gh_run_id;

  const contributingReportsNode = (
    <ContributingReportsList
      reportsByRun={reportsByRun}
      reportTestStatus={reportTestStatus}
      repository={report?.repository}
      formatDate={formatDate}
    />
  );

  // Reports tab body, hoisted into a closure so the Combine tab can fall
  // back to it verbatim when no orchestration data is available. Closes
  // over the page-scoped data/loading flags rather than receiving props.
  const renderReportsBody = () => (
    <div className="space-y-6">
      {/* Header with report metadata */}
      {report && (
        <ReportSummary
          // Overall verdict is one of: Passed, Failed, Timed Out, or
          // nothing (run hasn't started or is still in flight). Flaky
          // lives at the test-case level, not the run level — a run with
          // any flaky-but-eventually-passed test still rolls up as
          // Passed. When an active orchestration is present its
          // lifecycle wins over the consolidated report aggregate.
          testStatus={(() => {
            if (orchestrationRun) {
              if (orchestrationRun.status === 'in_progress') return undefined;
              if (orchestrationRun.status === 'timed_out') return 'timed_out';
              // Terminal 'completed' with dispatched units uses orchestration counts;
              // zero-unit runs fall back to the uploaded consolidated verdict below.
              if (orchestrationHasUnits) {
                return (orchestrationRun.counts.completed_fail ?? 0) > 0 ? 'failed' : 'passed';
              }
            }
            if (data?.overall_status === 'failed') return 'failed';
            // A consolidated rollup with no recorded specs has nothing
            // to verdict on yet — the in-flight reports row exists but
            // no test_cases have been ingested. Skip the badge so the
            // header doesn't claim "Passed" with 0 / 0.
            if (
              (data?.total_specs ?? 0) > 0 &&
              (data?.overall_status === 'passed' || data?.overall_status === 'flaky')
            ) {
              return 'passed';
            }
            return undefined;
          })()}
          name={name}
          passed={data?.passed ?? 0}
          failed={data?.failed ?? 0}
          flaky={data?.flaky ?? 0}
          skipped={data?.skipped ?? 0}
          total={data?.total_specs ?? 0}
          uniqueTitleCounts
          durationMs={data?.wall_clock_ms ?? data?.duration_ms ?? null}
          retestDurationMs={data?.retest_wall_clock_ms}
          beginAt={report.orchestration?.durations?.begin_at}
          firstTestAt={report.orchestration?.durations?.first_test_at}
          firstRetestAt={report.orchestration?.durations?.first_retest_at}
          lastTestAt={report.orchestration?.durations?.last_test_at}
          createdAt={report.created_at}
          framework={report.framework}
          reportCount={reportCountSplit.numbered}
          retestReportCount={reportCountSplit.retest}
          totalReportsExpected={report.total_reports_expected}
          // Suppress the standalone Completed/Incomplete badge here —
          // the report-count chip itself carries the shard-completeness
          // signal (warning + `M/N reports` when a dispatch matrix
          // wider than the queue leaves some workers with zero leases,
          // otherwise check + `N reports`). The higher-level summary
          // (icon, pass-rate) continues to defer to orchestration.
          hideProgressBadge
          progressStatus={resolveEffectiveReportStatus(report.status, report.last_upload_at, null)}
          repository={report.repository}
          branch={report.branch}
          commit={report.commit}
          ghPrNumber={report.gh_pr_number}
          ghRunId={report.gh_run_id}
        />
      )}

      {/* Test suites view */}
      {isLoadingSuites ? (
        <div className="flex items-center justify-center py-12">
          <Loader2 className="h-8 w-8 animate-spin text-blue-600 dark:text-blue-400" />
        </div>
      ) : (
        latestReportId && (
          <>
            {suitesQueryError && (
              <div
                className={`rounded-lg border p-4 mb-4 ${
                  hasPartialSuiteData
                    ? 'border-amber-200 bg-amber-50 dark:border-amber-800 dark:bg-amber-950/30'
                    : 'border-red-200 bg-red-50 dark:border-red-800 dark:bg-red-950/30'
                }`}
              >
                <div
                  className={`flex items-center gap-2 text-sm ${
                    hasPartialSuiteData
                      ? 'text-amber-700 dark:text-amber-400'
                      : 'text-red-700 dark:text-red-400'
                  }`}
                >
                  <AlertTriangle className="h-4 w-4 shrink-0" />
                  {hasPartialSuiteData
                    ? `Some report suites failed to load; showing partial results. ${
                        suitesQueryError instanceof Error
                          ? suitesQueryError.message
                          : 'Unknown error'
                      }`
                    : `Failed to load test suites: ${
                        suitesQueryError instanceof Error
                          ? suitesQueryError.message
                          : 'Unknown error'
                      }`}
                </div>
              </div>
            )}
            {!suitesQueryError || hasPartialSuiteData ? (
              <TestSuitesView
                reportId={latestReportId}
                searchReportIds={contributingIds}
                suites={mergedSuites.suites}
                title={`${name} — ${branch}/${commit}`}
                reports={mergedSuites.reports}
                crossShardHistory={crossShardHistory}
                orchestrationUnits={orchestrationRun?.units}
              />
            ) : null}
          </>
        )
      )}

      {contributingReportsNode}
    </div>
  );

  // Combine view body. Picks the dispatch view when orchestration data
  // exists, falls back to the reports body when only reports exist, and
  // an empty state when neither does. Hoisted so it can be rendered
  // either standalone (default, no tabs) or inside the Combine tab.
  const showOrchestrationCombine =
    orchestrationIdentityIsResolvable &&
    (orchestrationHasUnits || (!reportGroupHasData && orchestrationHasData));

  const renderCombineBody = () =>
    showOrchestrationCombine ? (
      <div className="space-y-6">
        <OrchestrationTab identity={orchestrationIdentity} />
        {contributingReportsNode}
      </div>
    ) : reportGroupHasData ? (
      renderReportsBody()
    ) : (
      <div className="flex flex-col items-center justify-center py-12 text-gray-400 dark:text-gray-500">
        <Inbox className="h-12 w-12 mb-3" />
        <p className="text-sm">Nothing to combine yet</p>
        <p className="text-xs mt-1">Awaiting orchestration or report uploads for this run.</p>
      </div>
    );

  return (
    <div className="space-y-6">
      <h1 className="visually-hidden">Filtered Report</h1>
      {/* Breadcrumb */}
      <div className="mb-4">
        <Breadcrumb
          items={[
            { label: 'Reports', to: '/reports' },
            { label: repo || '', to: `/reports/${encodeURIComponent(repo || '')}` },
            {
              label: branch || '',
              to: `/reports/${encodeURIComponent(repo || '')}/${encodeURIComponent(encodeBranchPathSegment(branch || ''))}`,
            },
            {
              label: commit || '',
              to: `/reports/${encodeURIComponent(repo || '')}/${encodeURIComponent(encodeBranchPathSegment(branch || ''))}/${encodeURIComponent(commit || '')}`,
            },
            { label: name || '' },
          ]}
        />
      </div>

      {/* Run attempt selector */}
      {data && data.available_run_attempts.length > 1 && (
        <div className="mb-4">
          <RunAttemptSelector
            available_attempts={data.available_run_attempts}
            current_attempt={run_attempt}
          />
        </div>
      )}

      {/* Loading state */}
      {isLoading && (
        <div className="flex items-center justify-center py-12">
          <Loader2 className="h-8 w-8 animate-spin text-gray-400" />
        </div>
      )}

      {/* Error state */}
      {error && (
        <div className="rounded-lg border border-red-200 bg-red-50 p-4 dark:border-red-800 dark:bg-red-950/30">
          <div className="flex items-center gap-2 text-sm text-red-700 dark:text-red-400">
            <AlertTriangle className="h-4 w-4" />
            {error instanceof Error && error.message.includes('ambiguous')
              ? 'The short SHA is ambiguous — please use the full 40-character SHA.'
              : `Failed to load results: ${error instanceof Error ? error.message : 'Unknown error'}`}
          </div>
        </div>
      )}

      {/* Empty state — only when BOTH sources are empty (no reports AND no orchestration run) */}
      {bothMissing && (
        <div className="flex flex-col items-center justify-center py-12 text-gray-400 dark:text-gray-500">
          <Inbox className="h-12 w-12 mb-3" />
          <p className="text-sm">No matching reports</p>
          <p className="text-xs mt-1">
            No test results or orchestration run found for {repo}/{branch}/{commit}/{name}
          </p>
        </div>
      )}

      {/* Default view: just the Combine body, no tab bar. */}
      {!isLoading && !error && !bothMissing && !showTabs && renderCombineBody()}

      {/* Tabbed view: Combine + Dispatch + Reports — opt-in via ?compare=1
          (or implicit via an explicit ?tab= deep-link). */}
      {!isLoading && !error && !bothMissing && showTabs && (
        <Tabs value={activeTab} onValueChange={handleTabChange}>
          <TabsList>
            <TabsTrigger value="combine">
              <GitMerge className="h-3.5 w-3.5" />
              Combine
            </TabsTrigger>
            <TabsTrigger value="dispatch">
              <Layers className="h-3.5 w-3.5" />
              Dispatch
            </TabsTrigger>
            <TabsTrigger value="reports">
              <ListTree className="h-3.5 w-3.5" />
              Reports
            </TabsTrigger>
          </TabsList>

          <TabsContent value="combine">{renderCombineBody()}</TabsContent>

          <TabsContent value="dispatch">
            {orchestrationIdentityIsResolvable ? (
              <div className="space-y-6">
                <OrchestrationTab identity={orchestrationIdentity} />
                {contributingReportsNode}
              </div>
            ) : (
              <div className="flex flex-col items-center justify-center py-12 text-gray-400 dark:text-gray-500">
                <Inbox className="h-12 w-12 mb-3" />
                <p className="text-sm">Dispatch not applicable</p>
                <p className="text-xs mt-1">
                  No <code className="font-mono">gh_run_id</code> available for this view.
                </p>
              </div>
            )}
          </TabsContent>

          <TabsContent value="reports">
            {data && data.total_specs > 0 ? (
              renderReportsBody()
            ) : (
              <div className="flex flex-col items-center justify-center py-12 text-gray-400 dark:text-gray-500">
                <Inbox className="h-12 w-12 mb-3" />
                <p className="text-sm">No reports uploaded</p>
                <p className="text-xs mt-1">
                  {orchestrationHasData
                    ? 'Awaiting test report uploads for this run.'
                    : `No test results found for ${repo}/${branch}/${commit}/${name}`}
                </p>
              </div>
            )}
          </TabsContent>
        </Tabs>
      )}
    </div>
  );
}
