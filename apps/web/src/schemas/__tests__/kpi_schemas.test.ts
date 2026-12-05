import { renderHook, waitFor } from '@testing-library/react';
import { QueryClientProvider } from '@tanstack/react-query';
import * as React from 'react';
import { describe, expect, it, vi } from 'vitest';
import {
  MAX_CURSOR_LEN,
  kpiBaseSearchSchema,
  reportsSearchSchema,
  flakySearchSchema,
  failuresSearchSchema,
  triageSearchSchema,
  falseRedSearchSchema,
  overviewSearchSchema,
  parsePlainSearch,
  parseSearchWithNotices,
  searchStrToRecord,
  stringifyPlainSearch,
} from '@/schemas/search_params';
import {
  kpiFailureDetailResponseSchema,
  kpiFailuresIndexResponseSchema,
  kpiOverviewResponseSchema,
  kpiSearchResponseSchema,
  kpiTriageGroupDetailSchema,
  kpiTriageIndexResponseSchema,
  parseApiResponse,
  SchemaValidationError,
} from '@/schemas/kpi';
import { groupedReportsResponseSchema } from '@/schemas/reports';
import { useGroupedReports } from '@/services/api';
import { createTestQueryClient } from '@/test_utils/router';

describe('URL search param Zod validation', () => {
  it('accepts valid KPI and reports search params cleanly', () => {
    const kpiRes = parseSearchWithNotices(
      { repo: 'mattermost', window: '90d', platform: 'ios', lane: 'e2e' },
      kpiBaseSearchSchema,
    );
    expect(kpiRes.notices).toEqual([]);
    expect(kpiRes.search).toEqual({
      repo: 'mattermost',
      window: '90d',
      platform: 'ios',
      lane: 'e2e',
    });

    const reportsRes = parseSearchWithNotices(
      searchStrToRecord('?event=pr&status=failed&cause=flaky_rerun&page=2&individual=1'),
      reportsSearchSchema,
    );
    expect(reportsRes.notices).toEqual([]);
    expect(reportsRes.search).toEqual({
      event: 'pr',
      status: 'failed',
      cause: 'flaky_rerun',
      page: 2,
      individual: '1',
    });
  });

  it('falls back invalid params to defaults and surfaces notices without throwing', () => {
    const kpiRes = parseSearchWithNotices(
      { window: '999d', stage: 'invalid_stage', repo: 'mattermost' },
      kpiBaseSearchSchema,
      { window: '30d' },
    );
    expect(kpiRes.search.window).toBe('30d');
    expect(kpiRes.search.stage).toBeUndefined();
    expect(kpiRes.search.repo).toBe('mattermost');
    expect(kpiRes.notices).toHaveLength(2);

    const flakyRes = parseSearchWithNotices({ state: 'bogus', limit: '500' }, flakySearchSchema, {
      state: 'all',
      limit: 25,
    });
    expect(flakyRes.search.state).toBe('all');
    expect(flakyRes.search.limit).toBe(25);
    expect(flakyRes.notices).toHaveLength(2);

    const failuresRes = parseSearchWithNotices({ state: 'unknown' }, failuresSearchSchema, {
      state: 'active',
    });
    expect(failuresRes.search.state).toBe('active');
    expect(failuresRes.notices).toHaveLength(1);

    const overviewRes = parseSearchWithNotices(
      { metric: 'bogus', sort: 'invalid_sort' },
      overviewSearchSchema,
    );
    expect(overviewRes.search.metric).toBeUndefined();
    expect(overviewRes.search.sort).toBeUndefined();
    expect(overviewRes.notices).toHaveLength(2);
  });

  it('accepts cursors up to the server cap and falls back with a notice beyond MAX_CURSOR_LEN', () => {
    // Server maxCursorLen is 4096; a 500-rune CJK name-sort cursor is ~2.2k chars.
    expect(MAX_CURSOR_LEN).toBe(4096);
    const cursor715 = 'c'.repeat(715);
    const cursorMax = 'c'.repeat(MAX_CURSOR_LEN);
    const cursorOverMax = 'c'.repeat(MAX_CURSOR_LEN + 1);

    const checkCursorLimits = (
      run: (raw: Record<string, unknown>) => { search: { cursor?: string }; notices: string[] },
    ) => {
      const ok715 = run({ cursor: cursor715 });
      expect(ok715.notices).toEqual([]);
      expect(ok715.search.cursor).toBe(cursor715);

      const okMax = run({ cursor: cursorMax });
      expect(okMax.notices).toEqual([]);
      expect(okMax.search.cursor).toBe(cursorMax);

      const badOverMax = run({ cursor: cursorOverMax });
      expect(badOverMax.search.cursor).toBeUndefined();
      expect(badOverMax.notices).toHaveLength(1);
    };

    checkCursorLimits((raw) => parseSearchWithNotices(raw, flakySearchSchema));
    checkCursorLimits((raw) => parseSearchWithNotices(raw, triageSearchSchema));
    checkCursorLimits((raw) => parseSearchWithNotices(raw, falseRedSearchSchema));
    checkCursorLimits((raw) => parseSearchWithNotices(raw, failuresSearchSchema));
  });

  it('parses and stringifies plain search params without JSON-quoting numeric strings', () => {
    expect(parsePlainSearch('?gh_run_id=555&gh_run_attempt=2')).toEqual({
      gh_run_id: '555',
      gh_run_attempt: '2',
    });
    expect(stringifyPlainSearch({ gh_run_id: '555', gh_run_attempt: '2' })).toBe(
      '?gh_run_id=555&gh_run_attempt=2',
    );
    expect(stringifyPlainSearch({ gh_run_id: undefined, empty: '' })).toBe('');
  });

  it('rejects lane exceeding 256 codepoints or containing ASCII control chars', () => {
    const ok256 = parseSearchWithNotices({ lane: 'a'.repeat(256) }, reportsSearchSchema);
    expect(ok256.notices).toEqual([]);
    expect(ok256.search.lane).toBe('a'.repeat(256));

    const tooLong = parseSearchWithNotices({ lane: 'a'.repeat(257) }, reportsSearchSchema);
    expect(tooLong.search.lane).toBeUndefined();
    expect(tooLong.notices).toHaveLength(1);
    expect(tooLong.notices[0]).toMatch(/Invalid URL parameter "lane=/);

    const nulLane = parseSearchWithNotices(
      searchStrToRecord('?lane=foo%00bar'),
      reportsSearchSchema,
    );
    expect(nulLane.search.lane).toBeUndefined();
    expect(nulLane.notices).toHaveLength(1);
    expect(nulLane.notices[0]).toMatch(/Invalid URL parameter "lane=/);

    const kpiNulLane = parseSearchWithNotices(
      { lane: 'bad\x07lane', repo: 'mattermost/mattermost' },
      kpiBaseSearchSchema,
    );
    expect(kpiNulLane.search.lane).toBeUndefined();
    expect(kpiNulLane.search.repo).toBe('mattermost/mattermost');
    expect(kpiNulLane.notices).toHaveLength(1);
  });
});

describe('API response Zod schemas', () => {
  it('parses KPIOverviewResponse including isolated panel errors', () => {
    const payload = {
      computed_at: '2026-12-01T10:00:00Z',
      filters: {
        app: '',
        repo: '',
        stage: '',
        lane: '',
        platform: '',
        window: '30d',
        sort: '',
        window_days: 30,
        from: '2026-11-01T00:00:00Z',
        to: '2026-12-01T10:00:00Z',
      },
      highlighted_metric: 'main_pass_rate',
      sample_size: 42,
      filter_options: {
        apps: ['mattermost'],
        repos: ['mattermost/mattermost'],
        stages: ['main', 'pr'],
        lanes: ['playwright-e2e'],
        platforms: [],
      },
      notices: ['Showing proposed targets'],
      degraded: true,
      cards: {
        data: {
          cards: [
            {
              metric: 'main_pass_rate',
              slug: 'main-pass',
              title: 'Main pass rate',
              value: 92.4,
              prior_value: 89.1,
              display_value: '92.4%',
              comparison_text: 'Oct 89% → Nov 92%',
              direction_label: 'Improving',
              target: {
                metric: 'main_pass_rate',
                repository: '*',
                direction: 'gte',
                threshold: 95,
                unit: 'percent',
                min_sample_size: 10,
                label: 'Proposed target',
                effective_from: '2026-01-01T00:00:00Z',
              },
              target_label: '≥ 95%',
              grade: {
                status: 'at_risk',
                label: 'At risk',
                gap_text: '2.6 pp below target',
                value: 92.4,
                target: 95,
                direction: 'gte',
              },
              sample_size: 42,
              sample_label: '42 main runs',
              sparkline: [88, 90, null, 92.4],
              href: '/kpi/main-pass',
            },
          ],
          health_rollup: {
            on_track: 2,
            at_risk: 1,
            off_track: 0,
            not_applicable: 2,
            period_label: 'Last 30 days',
            summary_text: '2 on track, 1 at risk',
          },
        },
        error: null,
      },
      weekly_trends: {
        data: null,
        error: { code: 'QUERY_TIMEOUT', message: 'Section timed out after 3s', timed_out: true },
      },
      mom_table: { data: null, error: null },
      scorecard: { data: null, error: null },
      top_failures: { data: null, error: null },
      top_flaky: { data: null, error: null },
      triage_summary: { data: null, error: null },
    };

    const parsed = parseApiResponse(kpiOverviewResponseSchema, payload, '/api/v1/kpi/overview');
    expect(parsed.degraded).toBe(true);
    expect(parsed.weekly_trends.error?.timed_out).toBe(true);
    expect(parsed.cards.data?.cards[0]?.display_value).toBe('92.4%');
  });

  it('throws SchemaValidationError when API payload breaks contract', () => {
    expect(() =>
      parseApiResponse(kpiSearchResponseSchema, { invalid: true }, '/api/v1/kpi/search'),
    ).toThrow(SchemaValidationError);
  });

  it('parses GroupedReportsResponse via useGroupedReports preserving runtime fields and notices', async () => {
    const payload = {
      total: 1,
      limit: 50,
      offset: 0,
      notices: ['Unknown event filter ignored'],
      groups: [
        {
          repository: 'mattermost/mattermost',
          repository_name: 'mattermost',
          latest_run_at: '2026-12-01T10:00:00Z',
          runs: [
            {
              report_id: 'rep-1',
              framework: 'playwright',
              name: 'playwright-e2e',
              status: 'in_progress',
              branch: 'main',
              commit: 'abcdef1234567890',
              short_sha: 'abcdef1',
              gh_run_attempt: '1',
              gh_run_id: '555',
              created_at: '2026-12-01T09:50:00Z',
              last_upload_at: '2026-12-01T09:59:00Z',
              total_reports_expected: 8,
              reports_count: 4,
              url_path: '/reports/mattermost/main/abcdef1/playwright-e2e?gh_run_id=555',
              orchestration: {
                status: 'in_progress',
                total_units: 10,
                counts: {
                  pending: 2,
                  leased: 1,
                  completed_pass: 6,
                  completed_fail: 1,
                  completed_skipped: 0,
                  abandoned: 0,
                  retest_eligible: 0,
                },
                durations: {
                  first_pass_ms: 420_000,
                  retest_ms: 60_000,
                  retest_unit_count: 1,
                  begin_at: '2026-12-01T09:40:00Z',
                  first_test_at: '2026-12-01T09:41:00Z',
                  first_retest_at: '2026-12-01T09:48:00Z',
                  last_test_at: '2026-12-01T09:55:00Z',
                },
              },
            },
          ],
        },
      ],
    };

    const parsed = parseApiResponse(
      groupedReportsResponseSchema,
      payload,
      '/api/v1/reports/grouped',
    );
    expect(parsed.notices).toEqual(['Unknown event filter ignored']);
    expect(parsed.groups[0]?.runs[0]?.last_upload_at).toBe('2026-12-01T09:59:00Z');
    expect(parsed.groups[0]?.runs[0]?.total_reports_expected).toBe(8);
    expect(parsed.groups[0]?.runs[0]?.reports_count).toBe(4);
    expect(parsed.groups[0]?.runs[0]?.orchestration?.durations?.first_pass_ms).toBe(420_000);

    const fetchSpy = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValue(new Response(JSON.stringify(payload), { status: 200 }));
    const queryClient = createTestQueryClient();
    const wrapper = ({ children }: { children: React.ReactNode }) =>
      React.createElement(QueryClientProvider, { client: queryClient }, children);

    const { result } = renderHook(() => useGroupedReports(), { wrapper });
    await waitFor(() => expect(result.current.isSuccess).toBe(true));

    const run = result.current.data?.groups[0]?.runs[0];
    expect(run?.last_upload_at).toBe('2026-12-01T09:59:00Z');
    expect(run?.total_reports_expected).toBe(8);
    expect(run?.reports_count).toBe(4);
    expect(run?.orchestration?.durations?.retest_ms).toBe(60_000);
    expect(result.current.data?.notices).toEqual(['Unknown event filter ignored']);

    fetchSpy.mockRestore();
    queryClient.clear();
  });

  it('parses M4b failure detail with null latest_verdict and populated latest_verdict', () => {
    const baseDetail = {
      computed_at: '2026-12-01T10:00:00Z',
      notices: [],
      filters: {
        app: '',
        repo: '',
        stage: '',
        lane: '',
        platform: '',
        window: '30d',
        sort: '',
        window_days: 30,
        from: '2026-11-01T00:00:00Z',
        to: '2026-12-01T10:00:00Z',
      },
      requested_signature_id: 'sig-1',
      canonical_signature_id: 'sig-1',
      merged_into_id: null,
      merged_signature_ids: ['sig-1'],
      fingerprint: 'fp-1',
      algo_version: 1,
      error_class: 'TimeoutError',
      normalized_message: 'Timed out waiting for dialog',
      top_frame: 'e2e/dialog.spec.ts:42',
      category: 'UI Timeout',
      category_class: 'timeout',
      short_summary: 'Timed out waiting for dialog',
      sample_message: 'TimeoutError: waiting for selector [role="dialog"]',
      state: 'Active',
      quiet_days: null,
      occurrence_count: 12,
      raw_attempt_count: 15,
      group_count: 8,
      group_count_7d: 4,
      affected_test_count: 3,
      affected_test_runs: 10,
      rate_per_1k: 4.5,
      occurrences_14d: 8,
      affected_runs_14d: 6,
      rate_per_1k_14d: 4.2,
      prior_occurrences_14d: 4,
      prior_affected_runs_14d: 4,
      prior_rate_per_1k_14d: 2.1,
      delta_rate_per_1k: 2.1,
      occurrences_7d: 5,
      affected_runs_7d: 4,
      last_seen_at: '2026-12-01T09:00:00Z',
      first_seen: {
        first_seen_at: '2026-11-05T08:00:00Z',
        report_group_id: 'rg-0',
        repository: 'mattermost/mattermost',
        lane: 'playwright-pr',
        branch: 'pr-40217',
        commit_sha: 'abcdef1234',
        gh_pr_number: 40217,
        run_url: '/reports/mattermost/pr-40217/abcdef1/playwright-pr',
      },
      latest_run_url: '/reports/mattermost/pr-40217/abcdef1/playwright-pr',
      latest_verdict: null,
      daily_series: [
        {
          date: '2026-11-30',
          occurrence_count: 3,
          raw_attempt_count: 4,
          group_count: 2,
          affected_test_runs: 2,
          rate_per_1k: 3.1,
        },
      ],
      affected_tests: [],
      affected_tests_truncated: false,
      affected_tests_limit: 100,
      affected_repos: [],
      pr_numbers: [40217],
    };

    const untriaged = parseApiResponse(
      kpiFailureDetailResponseSchema,
      baseDetail,
      '/api/v1/kpi/failures/sig-1',
    );
    expect(untriaged.latest_verdict).toBeNull();

    const triaged = parseApiResponse(
      kpiFailureDetailResponseSchema,
      {
        ...baseDetail,
        latest_verdict: {
          id: 'v-1',
          label: 'Unblocked',
          decided_by: 'ai',
          rule: 'R-04',
          confidence: 0.91,
          summary: 'Known transient timeout',
          model: 'claude-sonnet',
          triage_url: 'https://github.com/mattermost/mattermost/actions/runs/123',
          created_at: '2026-12-01T09:30:00Z',
        },
      },
      '/api/v1/kpi/failures/sig-1',
    );
    expect(triaged.latest_verdict?.label).toBe('Unblocked');

    expect(
      parseApiResponse(
        kpiTriageIndexResponseSchema,
        {
          computed_at: '2026-12-01T10:00:00Z',
          filters: baseDetail.filters,
          verdict_filter: 'all',
          sample_size: 0,
          notices: [],
          summary: {
            total_verdicts: 0,
            triaged_prs: 0,
            unblocked_count: 0,
            blocked_count: 0,
            needs_review_count: 0,
            conflict_count: 0,
            reused_count: 0,
            reuse_rate: null,
            overturn_rate: {
              tracked: false,
              label: 'Not tracked yet',
              description: 'Override tracking planned',
            },
          },
          conflicts: [],
          weekly_counts: [],
          confidence_distribution: { below_70: 0, mid_70_85: 0, above_85: 0, unscored: 0 },
          unblock_reasons: [],
          block_reasons: [],
          page: {
            items: [],
            next_cursor: null,
            prev_cursor: null,
            has_next: false,
            total_count: 0,
          },
        },
        '/api/v1/kpi/triage',
      ).summary.overturn_rate.tracked,
    ).toBe(false);

    expect(
      parseApiResponse(
        kpiTriageGroupDetailSchema,
        {
          report_group_id: 'rg-1',
          repository: 'mattermost/mattermost',
          branch: 'pr-40217',
          commit_sha: 'abcdef1234',
          lane: 'playwright-pr',
          framework: 'playwright',
          stage: 'pr',
          status: 'failed',
          gh_run_id: '123',
          gh_run_attempt: '1',
          pr_number: 40217,
          run_url: '/reports/mattermost/pr-40217/abcdef1/playwright-pr',
          triage_url: 'https://github.com/mattermost/mattermost/actions/runs/123',
          triage_summary: '## Summary\n\nAll good.',
          created_at: '2026-12-01T09:00:00Z',
          verdicts: [],
          computed_at: '2026-12-01T10:00:00Z',
        },
        '/api/v1/kpi/triage/rg-1',
      ).report_group_id,
    ).toBe('rg-1');

    expect(
      parseApiResponse(
        kpiFailuresIndexResponseSchema,
        {
          computed_at: '2026-12-01T10:00:00Z',
          filters: baseDetail.filters,
          state_filter: 'active',
          window_days: 30,
          sample_size: 0,
          notices: [],
          summary: {
            total_signatures: 0,
            active_count: 0,
            resurfaced_count: 0,
            quiet_count: 0,
            not_enough_runs_count: 0,
            dormant_count: 0,
            new_count: 0,
            rising_count: 0,
            history_too_short: false,
            total_occurrences: 0,
            triaged_count: 0,
          },
          shared_root_causes: [],
          error_type_chips: [],
          lane_coverage: {
            total_lanes: 0,
            orchestrated_lanes: 0,
            upload_only_lanes: 0,
            strict_supported_lanes: 0,
            total_runs: 0,
            orchestrated_runs: 0,
            upload_only_runs: 0,
            covered_lanes: [],
            upload_only_lane_names: [],
            notes: [],
          },
          page: {
            items: [],
            next_cursor: null,
            prev_cursor: null,
            has_next: false,
            total_count: 0,
          },
        },
        '/api/v1/kpi/failures',
      ).state_filter,
    ).toBe('active');
  });
});
