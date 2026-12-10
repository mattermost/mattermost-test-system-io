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
import { useGroupedReports } from '@/services/api';
import { createTestQueryClient } from '@/test_utils/router';

describe('URL search param validation', () => {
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

describe('API response hooks', () => {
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
});
