import { z } from 'zod';

export const kpiWindowSchema = z.enum(['7d', '14d', '30d', '90d', '6m']);
export type KpiWindow = z.infer<typeof kpiWindowSchema>;

export const kpiStageSchema = z.enum(['pr', 'main', 'release', 'nightly', 'manual', 'other']);
export type KpiStage = z.infer<typeof kpiStageSchema>;

export const kpiFlakyStateSchema = z.enum(['all', 'new', 'ongoing', 'fixed']);
export type KpiFlakyState = z.infer<typeof kpiFlakyStateSchema>;

export const kpiTriageVerdictSchema = z.enum(['all', 'unblocked', 'blocked', 'needs_review']);
export type KpiTriageVerdict = z.infer<typeof kpiTriageVerdictSchema>;

export const kpiFalseRedCauseSchema = z.enum(['flaky_rerun', 'shared_or_main', 'pr_specific']);
export type KpiFalseRedCause = z.infer<typeof kpiFalseRedCauseSchema>;

export const kpiFailureStateSchema = z.enum(['active', 'dormant', 'new', 'rising', 'all']);
export type KpiFailureState = z.infer<typeof kpiFailureStateSchema>;

export const reportsEventSchema = z.enum([
  '',
  'pr',
  'main',
  'release',
  'nightly',
  'manual',
  'other',
]);
export type ReportsEventFilter = z.infer<typeof reportsEventSchema>;

export const reportsStatusSchema = z.enum(['', 'failed', 'passed', 'flaky', 'in_progress']);
export type ReportsStatusFilter = z.infer<typeof reportsStatusSchema>;

export const reportsCauseSchema = z.enum(['', 'flaky_rerun', 'shared_or_main', 'pr_specific']);
export type ReportsCauseFilter = z.infer<typeof reportsCauseSchema>;

// Must equal the server's maxCursorLen (apps/server/internal/kpi/pagination.go): a lower
// cap makes Next a no-op on cursors the server legitimately issues.
export const MAX_CURSOR_LEN = 4096;

// The only page sizes the "Per page" select offers. Any other `limit` is reported as an
// invalid URL parameter and falls back to the default, so the select always shows the
// limit the page actually uses.
export const KPI_PAGE_SIZES: ReadonlyArray<number> = [25, 50, 100];

const kpiPageLimitSchema = z.coerce
  .number()
  .int()
  .refine((n) => KPI_PAGE_SIZES.includes(n), { message: 'Must be 25, 50 or 100' })
  .optional();

function hasNoControlChars(s: string): boolean {
  for (let i = 0; i < s.length; i++) {
    const code = s.charCodeAt(i);
    if (code <= 0x1f || code === 0x7f) {
      return false;
    }
  }
  return true;
}

const optionalTrimmedString = (maxLen: number) =>
  z
    .string()
    .transform((s) => s.trim())
    .refine(hasNoControlChars, { message: 'Must not contain control characters' })
    .refine((s) => [...s].length <= maxLen, { message: `Must be <= ${maxLen} characters` })
    .optional();

export const kpiBaseSearchSchema = z.object({
  repo: optionalTrimmedString(256),
  window: kpiWindowSchema.optional(),
  platform: optionalTrimmedString(64),
  lane: optionalTrimmedString(256),
  stage: kpiStageSchema.optional(),
  app: optionalTrimmedString(64),
  from: z.enum(['prs']).optional(),
});

export type KpiBaseSearch = z.infer<typeof kpiBaseSearchSchema>;

export const kpiOverviewMetricSchema = z.enum([
  'main_pass_rate',
  'first_try_test_rate',
  'pr_false_red_rate',
  'flaky_test_rate',
  'pr_run_time_p50_ms',
  'main-pass',
  'first-try',
  'run-time',
  'false-red',
  'flaky',
]);

export const kpiOverviewSortSchema = z.enum([
  'lane_asc',
  'pass_rate_asc',
  'pass_rate_desc',
  'duration_desc',
  'duration_asc',
]);

export const kpiFlakySortSchema = z.enum([
  'impact_desc',
  'flaky_commits_desc',
  'flake_rate_desc',
  'total_runs_desc',
  'last_flaky_desc',
  'name_asc',
]);

export const kpiFailuresSortSchema = z.enum([
  'occurrences_desc',
  'count_desc',
  'rate_desc',
  'trend_desc',
  'last_seen_desc',
  'name_asc',
]);

export const overviewSearchSchema = kpiBaseSearchSchema.extend({
  metric: kpiOverviewMetricSchema.optional(),
  sort: kpiOverviewSortSchema.optional(),
});

export type OverviewSearch = z.infer<typeof overviewSearchSchema>;

export const flakySearchSchema = kpiBaseSearchSchema.extend({
  state: kpiFlakyStateSchema.optional(),
  sort: kpiFlakySortSchema.optional(),
  q: optionalTrimmedString(128),
  cursor: optionalTrimmedString(MAX_CURSOR_LEN),
  limit: kpiPageLimitSchema,
});

export type FlakySearch = z.infer<typeof flakySearchSchema>;

export const triageSearchSchema = kpiBaseSearchSchema.extend({
  verdict: kpiTriageVerdictSchema.optional(),
  cursor: optionalTrimmedString(MAX_CURSOR_LEN),
  limit: kpiPageLimitSchema,
});

export type TriageSearch = z.infer<typeof triageSearchSchema>;

export const falseRedSearchSchema = kpiBaseSearchSchema.extend({
  cause: kpiFalseRedCauseSchema.optional(),
  cursor: optionalTrimmedString(MAX_CURSOR_LEN),
  limit: kpiPageLimitSchema,
});

export type FalseRedSearch = z.infer<typeof falseRedSearchSchema>;

export const failuresSearchSchema = kpiBaseSearchSchema.extend({
  state: kpiFailureStateSchema.optional(),
  error_type: optionalTrimmedString(64),
  token: optionalTrimmedString(128),
  sort: kpiFailuresSortSchema.optional(),
  q: optionalTrimmedString(128),
  cursor: optionalTrimmedString(MAX_CURSOR_LEN),
  limit: kpiPageLimitSchema,
});

export type FailuresSearch = z.infer<typeof failuresSearchSchema>;

export const reportsSearchSchema = z.object({
  individual: z.enum(['1']).optional(),
  view: z.enum(['grouped', 'individual']).optional(),
  repository: optionalTrimmedString(256),
  branch_filter: optionalTrimmedString(256),
  event: reportsEventSchema.optional(),
  status: reportsStatusSchema.optional(),
  cause: reportsCauseSchema.optional(),
  lane: optionalTrimmedString(256),
  window: kpiWindowSchema.optional(),
  settled: z.enum(['', '0', '1', 'true', 'false']).optional(),
  page: z.coerce.number().int().min(1).max(10_000).optional(),
});

export type ReportsSearch = z.infer<typeof reportsSearchSchema>;

export interface SearchValidationResult<T> {
  search: T;
  notices: string[];
}

function coercePrimitiveValue(rawVal: unknown): unknown {
  if (rawVal === undefined || rawVal === null || rawVal === '') {
    return undefined;
  }
  return typeof rawVal === 'string' || typeof rawVal === 'number' || typeof rawVal === 'boolean'
    ? String(rawVal)
    : rawVal;
}

/**
 * Validate URL search parameters key-by-key against a Zod object schema.
 * Invalid values fall back to safe defaults (undefined or defaultValue) and
 * produce human-readable fallback notices instead of throwing/500ing.
 */
const DEFAULT_EMPTY_DEFAULTS = {};

export function parseSearchWithNotices<Shape extends z.ZodRawShape>(
  raw: Record<string, unknown>,
  schema: z.ZodObject<Shape>,
  defaults?: Partial<z.infer<z.ZodObject<Shape>>>,
): SearchValidationResult<z.infer<z.ZodObject<Shape>>> {
  const resolvedDefaults =
    defaults ?? (DEFAULT_EMPTY_DEFAULTS as Partial<z.infer<z.ZodObject<Shape>>>);
  const notices: string[] = [];
  const parsedOutput: Record<string, unknown> = {};
  const shape = schema.shape;

  for (const key of Object.keys(shape)) {
    const fieldSchema = shape[key];
    if (!fieldSchema) continue;
    const rawVal = coercePrimitiveValue(raw[key]);
    if (rawVal === undefined) {
      if (resolvedDefaults[key as keyof typeof resolvedDefaults] !== undefined) {
        parsedOutput[key] = resolvedDefaults[key as keyof typeof resolvedDefaults];
      }
      continue;
    }

    const result = z.safeParse(fieldSchema, rawVal);
    if (result.success) {
      if (result.data !== undefined && result.data !== '') {
        parsedOutput[key] = result.data;
      } else if (resolvedDefaults[key as keyof typeof resolvedDefaults] !== undefined) {
        parsedOutput[key] = resolvedDefaults[key as keyof typeof resolvedDefaults];
      }
    } else {
      const fallback = resolvedDefaults[key as keyof typeof resolvedDefaults];
      if (fallback !== undefined) {
        parsedOutput[key] = fallback;
        notices.push(
          `Invalid URL parameter "${key}=${String(rawVal)}" was reset to "${String(fallback)}".`,
        );
      } else {
        notices.push(`Invalid URL parameter "${key}=${String(rawVal)}" was ignored.`);
      }
    }
  }

  return {
    search: parsedOutput as z.infer<z.ZodObject<Shape>>,
    notices,
  };
}

/**
 * Parse a raw query string (e.g. `location.searchStr`) into a plain record.
 */
export function searchStrToRecord(searchStr: string): Record<string, string> {
  const clean = searchStr.startsWith('?') ? searchStr.slice(1) : searchStr;
  const out: Record<string, string> = {};
  if (!clean) return out;
  const params = new URLSearchParams(clean);
  params.forEach((value, key) => {
    out[key] = value;
  });
  return out;
}

/**
 * Plain-string search parser for TanStack Router so numeric-looking string params
 * (e.g. `gh_run_id=555`, `gh_run_attempt=2`) remain plain strings without JSON parsing.
 */
export function parsePlainSearch(searchStr: string): Record<string, string> {
  return searchStrToRecord(searchStr);
}

/**
 * Plain-string search serializer for TanStack Router using standard URLSearchParams
 * (never JSON-quoting numeric-looking strings into `%22555%22`).
 */
export function stringifyPlainSearch(search: Record<string, unknown>): string {
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(search)) {
    if (value === undefined || value === null || value === '') continue;
    if (typeof value === 'string' || typeof value === 'number' || typeof value === 'boolean') {
      params.set(key, String(value));
    } else {
      params.set(key, JSON.stringify(value));
    }
  }
  const qs = params.toString();
  return qs ? `?${qs}` : '';
}

/**
 * Resolve the route-specific Zod search schema for a `/kpi/*` pathname.
 */
export function getKpiSearchSchemaForPath(pathname: string) {
  const normalized = pathname.replace(/\/+$/, '') || '/';
  switch (normalized) {
    case '/kpi':
      return overviewSearchSchema;
    case '/kpi/false-red':
      return falseRedSearchSchema;
    case '/kpi/flaky':
      return flakySearchSchema;
    case '/kpi/triage':
      return triageSearchSchema;
    case '/kpi/failures':
      return failuresSearchSchema;
    default:
      return kpiBaseSearchSchema;
  }
}

/**
 * Extract persistent cross-KPI filter params (`repo`, `window`, `platform`, `lane`, `stage`, `app`).
 */
export function pickPersistentKpiFilters(search: KpiBaseSearch): KpiBaseSearch {
  const out: KpiBaseSearch = {};
  if (search.repo) out.repo = search.repo;
  if (search.window) out.window = search.window;
  if (search.platform) out.platform = search.platform;
  if (search.lane) out.lane = search.lane;
  if (search.stage) out.stage = search.stage;
  if (search.app) out.app = search.app;
  return out;
}
