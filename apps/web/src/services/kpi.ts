import { keepPreviousData, useQuery } from '@tanstack/react-query';
import type { z } from 'zod';
import { API_URL, ApiError } from '@/services/api';
import {
  kpiFailureDetailResponseSchema,
  kpiFailuresIndexResponseSchema,
  kpiFalseRedResponseSchema,
  kpiFlakyIndexResponseSchema,
  kpiMetricDetailResponseSchema,
  kpiOverviewResponseSchema,
  kpiRepoDetailResponseSchema,
  kpiSearchResponseSchema,
  kpiTestDetailResponseSchema,
  kpiTriageGroupDetailSchema,
  kpiTriageIndexResponseSchema,
  parseApiResponse,
} from '@/schemas/kpi';
import type {
  FailuresSearch,
  FalseRedSearch,
  FlakySearch,
  KpiBaseSearch,
  OverviewSearch,
  TriageSearch,
} from '@/schemas/search_params';

function appendIfPresent(params: URLSearchParams, key: string, value: string | number | undefined) {
  if (value === undefined) return;
  const str = String(value).trim();
  if (str.length > 0) {
    params.set(key, str);
  }
}

function buildKpiQueryString(filters: Record<string, string | number | undefined>): string {
  const params = new URLSearchParams();
  for (const key of Object.keys(filters).sort()) {
    appendIfPresent(params, key, filters[key]);
  }
  const qs = params.toString();
  return qs ? `?${qs}` : '';
}

export async function fetchKpiJson<T>(path: string, schema: z.ZodType<T>): Promise<T> {
  const response = await fetch(`${API_URL}${path}`, { cache: 'no-cache' });
  if (!response.ok) {
    const errorData = (await response.json().catch(() => ({
      error: 'UNKNOWN_ERROR',
      message: response.statusText,
    }))) as { error?: string; message?: string };
    throw new ApiError(
      response.status,
      errorData.error || 'UNKNOWN_ERROR',
      errorData.message || response.statusText,
    );
  }
  const raw: unknown = await response.json();
  return parseApiResponse(schema, raw, path);
}

export function useKpiOverview(filters: OverviewSearch = {}, options: { enabled?: boolean } = {}) {
  const qs = buildKpiQueryString({
    app: filters.app,
    repo: filters.repo,
    stage: filters.stage,
    lane: filters.lane,
    platform: filters.platform,
    window: filters.window,
    metric: filters.metric,
    sort: filters.sort,
  });
  return useQuery({
    queryKey: ['kpi', 'overview', qs],
    queryFn: () => fetchKpiJson(`/kpi/overview${qs}`, kpiOverviewResponseSchema),
    placeholderData: keepPreviousData,
    enabled: options.enabled ?? true,
  });
}

export function useKpiMetricDetail(
  metric: string,
  filters: KpiBaseSearch = {},
  options: { enabled?: boolean } = {},
) {
  const qs = buildKpiQueryString({
    app: filters.app,
    repo: filters.repo,
    stage: filters.stage,
    lane: filters.lane,
    platform: filters.platform,
    window: filters.window,
  });
  return useQuery({
    queryKey: ['kpi', 'metric-detail', metric, qs],
    queryFn: () =>
      fetchKpiJson(
        `/kpi/metrics/${encodeURIComponent(metric)}${qs}`,
        kpiMetricDetailResponseSchema,
      ),
    placeholderData: (prev, prevQuery) => (prevQuery?.queryKey[2] === metric ? prev : undefined),
    enabled: (options.enabled ?? true) && metric.trim().length > 0,
  });
}

export function useKpiRepoDetail(
  repo: string,
  filters: KpiBaseSearch = {},
  options: { enabled?: boolean } = {},
) {
  const qs = buildKpiQueryString({
    app: filters.app,
    stage: filters.stage,
    lane: filters.lane,
    platform: filters.platform,
    window: filters.window,
  });
  return useQuery({
    queryKey: ['kpi', 'repo-detail', repo, qs],
    queryFn: () =>
      fetchKpiJson(`/kpi/repos/${encodeURIComponent(repo)}${qs}`, kpiRepoDetailResponseSchema),
    placeholderData: keepPreviousData,
    enabled: (options.enabled ?? true) && repo.trim().length > 0,
  });
}

export function useKpiFlaky(filters: FlakySearch = {}, options: { enabled?: boolean } = {}) {
  const qs = buildKpiQueryString({
    app: filters.app,
    repo: filters.repo,
    stage: filters.stage,
    lane: filters.lane,
    platform: filters.platform,
    window: filters.window,
    sort: filters.sort,
    state: filters.state,
    q: filters.q,
    cursor: filters.cursor,
    limit: filters.limit,
  });
  return useQuery({
    queryKey: ['kpi', 'flaky', qs],
    queryFn: () => fetchKpiJson(`/kpi/flaky${qs}`, kpiFlakyIndexResponseSchema),
    placeholderData: keepPreviousData,
    enabled: options.enabled ?? true,
  });
}

export function useKpiTestDetail(
  testId: string,
  filters: KpiBaseSearch = {},
  options: { enabled?: boolean } = {},
) {
  const qs = buildKpiQueryString({
    app: filters.app,
    repo: filters.repo,
    stage: filters.stage,
    lane: filters.lane,
    platform: filters.platform,
    window: filters.window,
  });
  return useQuery({
    queryKey: ['kpi', 'test-detail', testId, qs],
    queryFn: () =>
      fetchKpiJson(`/kpi/tests/${encodeURIComponent(testId)}${qs}`, kpiTestDetailResponseSchema),
    placeholderData: (prev, prevQuery) => (prevQuery?.queryKey[2] === testId ? prev : undefined),
    enabled: (options.enabled ?? true) && testId.trim().length > 0,
  });
}

export function useKpiTriage(filters: TriageSearch = {}, options: { enabled?: boolean } = {}) {
  const qs = buildKpiQueryString({
    app: filters.app,
    repo: filters.repo,
    lane: filters.lane,
    platform: filters.platform,
    window: filters.window,
    verdict: filters.verdict,
    cursor: filters.cursor,
    limit: filters.limit,
  });
  return useQuery({
    queryKey: ['kpi', 'triage', qs],
    queryFn: () => fetchKpiJson(`/kpi/triage${qs}`, kpiTriageIndexResponseSchema),
    placeholderData: keepPreviousData,
    enabled: options.enabled ?? true,
  });
}

export function useKpiTriageDetail(groupId: string, options: { enabled?: boolean } = {}) {
  return useQuery({
    queryKey: ['kpi', 'triage-detail', groupId],
    queryFn: () =>
      fetchKpiJson(`/kpi/triage/${encodeURIComponent(groupId)}`, kpiTriageGroupDetailSchema),
    enabled: (options.enabled ?? true) && groupId.trim().length > 0,
  });
}

export function useKpiFalseRed(filters: FalseRedSearch = {}, options: { enabled?: boolean } = {}) {
  const qs = buildKpiQueryString({
    app: filters.app,
    repo: filters.repo,
    stage: filters.stage,
    lane: filters.lane,
    platform: filters.platform,
    window: filters.window,
    cause: filters.cause,
    cursor: filters.cursor,
    limit: filters.limit,
  });
  return useQuery({
    queryKey: ['kpi', 'false-red', qs],
    queryFn: () => fetchKpiJson(`/kpi/false-red${qs}`, kpiFalseRedResponseSchema),
    placeholderData: keepPreviousData,
    enabled: options.enabled ?? true,
  });
}

export function useKpiFailures(filters: FailuresSearch = {}, options: { enabled?: boolean } = {}) {
  const qs = buildKpiQueryString({
    app: filters.app,
    repo: filters.repo,
    stage: filters.stage,
    lane: filters.lane,
    platform: filters.platform,
    window: filters.window,
    sort: filters.sort,
    state: filters.state,
    error_type: filters.error_type,
    token: filters.token,
    q: filters.q,
    cursor: filters.cursor,
    limit: filters.limit,
  });
  return useQuery({
    queryKey: ['kpi', 'failures', qs],
    queryFn: () => fetchKpiJson(`/kpi/failures${qs}`, kpiFailuresIndexResponseSchema),
    placeholderData: keepPreviousData,
    enabled: options.enabled ?? true,
  });
}

export function useKpiFailureDetail(
  signatureId: string,
  filters: KpiBaseSearch = {},
  options: { enabled?: boolean } = {},
) {
  const qs = buildKpiQueryString({
    app: filters.app,
    repo: filters.repo,
    stage: filters.stage,
    lane: filters.lane,
    platform: filters.platform,
    window: filters.window,
  });
  return useQuery({
    queryKey: ['kpi', 'failure-detail', signatureId, qs],
    queryFn: () =>
      fetchKpiJson(
        `/kpi/failures/${encodeURIComponent(signatureId)}${qs}`,
        kpiFailureDetailResponseSchema,
      ),
    placeholderData: (prev, prevQuery) =>
      prevQuery?.queryKey[2] === signatureId ? prev : undefined,
    enabled: (options.enabled ?? true) && signatureId.trim().length > 0,
  });
}

export function useKpiSearch(query: string, limit = 5, options: { enabled?: boolean } = {}) {
  const trimmed = query.trim();
  const qs = buildKpiQueryString({ q: trimmed, limit });
  return useQuery({
    queryKey: ['kpi', 'search', trimmed, limit],
    queryFn: () => fetchKpiJson(`/kpi/search${qs}`, kpiSearchResponseSchema),
    enabled: (options.enabled ?? true) && trimmed.length >= 1,
    staleTime: 30_000,
  });
}
