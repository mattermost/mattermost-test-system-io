export type KpiWindow = '7d' | '14d' | '30d' | '90d' | '6m';
export type KpiStage = 'pr' | 'main' | 'release' | 'nightly' | 'manual' | 'other';
export type KpiFlakyState = 'all' | 'new' | 'ongoing' | 'fixed';
export type KpiTriageVerdict = 'all' | 'unblocked' | 'blocked' | 'needs_review';
export type KpiFalseRedCause = 'flaky_rerun' | 'shared_or_main' | 'pr_specific';
export type KpiFailureState = 'active' | 'dormant' | 'new' | 'rising' | 'all';
export type ReportsEventFilter = '' | KpiStage;
export type ReportsStatusFilter = '' | 'failed' | 'passed' | 'flaky' | 'in_progress';
export type ReportsCauseFilter = '' | KpiFalseRedCause;

// Must equal the server's maxCursorLen (apps/server/internal/kpi/pagination.go): a lower
// cap makes Next a no-op on cursors the server legitimately issues.
export const MAX_CURSOR_LEN = 4096;

// The only page sizes the "Per page" select offers. Any other `limit` is reported as an
// invalid URL parameter and falls back to the default, so the select always shows the
// limit the page actually uses.
export const KPI_PAGE_SIZES: ReadonlyArray<number> = [25, 50, 100];

type FieldParser<V> = (raw: string) => V | undefined;

export interface SearchSchema<T extends object> {
  readonly fields: { [K in keyof T]-?: FieldParser<Exclude<T[K], undefined>> };
}

function enumParser<const T extends readonly string[]>(values: T): FieldParser<T[number]> {
  const allowed = new Set<string>(values);
  return (raw) => (allowed.has(raw) ? (raw as T[number]) : undefined);
}

function hasNoControlChars(s: string): boolean {
  for (let i = 0; i < s.length; i++) {
    const code = s.charCodeAt(i);
    if (code <= 0x1f || code === 0x7f) {
      return false;
    }
  }
  return true;
}

function trimmedStringParser(maxLen: number): FieldParser<string> {
  return (raw) => {
    const s = raw.trim();
    if (!hasNoControlChars(s) || [...s].length > maxLen) {
      return undefined;
    }
    return s;
  };
}

function kpiPageLimitParser(raw: string): number | undefined {
  const n = Number(raw);
  return Number.isInteger(n) && KPI_PAGE_SIZES.includes(n) ? n : undefined;
}

function reportsPageParser(raw: string): number | undefined {
  const n = Number(raw);
  return Number.isInteger(n) && n >= 1 && n <= 10_000 ? n : undefined;
}

const parseWindow = enumParser(['7d', '14d', '30d', '90d', '6m']);
const parseStage = enumParser(['pr', 'main', 'release', 'nightly', 'manual', 'other']);

export type KpiBaseSearch = {
  repo?: string;
  window?: KpiWindow;
  platform?: string;
  lane?: string;
  stage?: KpiStage;
  app?: string;
  from?: 'prs';
};

const baseFields: SearchSchema<KpiBaseSearch>['fields'] = {
  repo: trimmedStringParser(256),
  window: parseWindow,
  platform: trimmedStringParser(64),
  lane: trimmedStringParser(256),
  stage: parseStage,
  app: trimmedStringParser(64),
  from: enumParser(['prs']),
};

export const kpiBaseSearchSchema: SearchSchema<KpiBaseSearch> = {
  fields: baseFields,
};

export type KpiOverviewMetric =
  | 'main_pass_rate'
  | 'first_try_test_rate'
  | 'pr_false_red_rate'
  | 'flaky_test_rate'
  | 'pr_run_time_p50_ms'
  | 'main-pass'
  | 'first-try'
  | 'run-time'
  | 'false-red'
  | 'flaky';

export type KpiOverviewSort =
  | 'lane_asc'
  | 'pass_rate_asc'
  | 'pass_rate_desc'
  | 'duration_desc'
  | 'duration_asc';

export type KpiFlakySort =
  | 'impact_desc'
  | 'flaky_commits_desc'
  | 'flake_rate_desc'
  | 'total_runs_desc'
  | 'last_flaky_desc'
  | 'name_asc';

export type KpiFailuresSort =
  | 'occurrences_desc'
  | 'count_desc'
  | 'rate_desc'
  | 'trend_desc'
  | 'last_seen_desc'
  | 'name_asc';

export type OverviewSearch = KpiBaseSearch & {
  metric?: KpiOverviewMetric;
  sort?: KpiOverviewSort;
};

export const overviewSearchSchema: SearchSchema<OverviewSearch> = {
  fields: {
    ...baseFields,
    metric: enumParser([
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
    ]),
    sort: enumParser([
      'lane_asc',
      'pass_rate_asc',
      'pass_rate_desc',
      'duration_desc',
      'duration_asc',
    ]),
  },
};

export type FlakySearch = KpiBaseSearch & {
  state?: KpiFlakyState;
  sort?: KpiFlakySort;
  q?: string;
  cursor?: string;
  limit?: number;
};

export const flakySearchSchema: SearchSchema<FlakySearch> = {
  fields: {
    ...baseFields,
    state: enumParser(['all', 'new', 'ongoing', 'fixed']),
    sort: enumParser([
      'impact_desc',
      'flaky_commits_desc',
      'flake_rate_desc',
      'total_runs_desc',
      'last_flaky_desc',
      'name_asc',
    ]),
    q: trimmedStringParser(128),
    cursor: trimmedStringParser(MAX_CURSOR_LEN),
    limit: kpiPageLimitParser,
  },
};

export type TriageSearch = KpiBaseSearch & {
  verdict?: KpiTriageVerdict;
  cursor?: string;
  limit?: number;
};

export const triageSearchSchema: SearchSchema<TriageSearch> = {
  fields: {
    ...baseFields,
    verdict: enumParser(['all', 'unblocked', 'blocked', 'needs_review']),
    cursor: trimmedStringParser(MAX_CURSOR_LEN),
    limit: kpiPageLimitParser,
  },
};

export type FalseRedSearch = KpiBaseSearch & {
  cause?: KpiFalseRedCause;
  cursor?: string;
  limit?: number;
};

export const falseRedSearchSchema: SearchSchema<FalseRedSearch> = {
  fields: {
    ...baseFields,
    cause: enumParser(['flaky_rerun', 'shared_or_main', 'pr_specific']),
    cursor: trimmedStringParser(MAX_CURSOR_LEN),
    limit: kpiPageLimitParser,
  },
};

export type FailuresSearch = KpiBaseSearch & {
  state?: KpiFailureState;
  error_type?: string;
  token?: string;
  sort?: KpiFailuresSort;
  q?: string;
  cursor?: string;
  limit?: number;
};

export const failuresSearchSchema: SearchSchema<FailuresSearch> = {
  fields: {
    ...baseFields,
    state: enumParser(['active', 'dormant', 'new', 'rising', 'all']),
    error_type: trimmedStringParser(64),
    token: trimmedStringParser(128),
    sort: enumParser([
      'occurrences_desc',
      'count_desc',
      'rate_desc',
      'trend_desc',
      'last_seen_desc',
      'name_asc',
    ]),
    q: trimmedStringParser(128),
    cursor: trimmedStringParser(MAX_CURSOR_LEN),
    limit: kpiPageLimitParser,
  },
};

export type ReportsSearch = {
  individual?: '1';
  view?: 'grouped' | 'individual';
  repository?: string;
  branch_filter?: string;
  event?: ReportsEventFilter;
  status?: ReportsStatusFilter;
  cause?: ReportsCauseFilter;
  lane?: string;
  window?: KpiWindow;
  settled?: '' | '0' | '1' | 'true' | 'false';
  page?: number;
};

export const reportsSearchSchema: SearchSchema<ReportsSearch> = {
  fields: {
    individual: enumParser(['1']),
    view: enumParser(['grouped', 'individual']),
    repository: trimmedStringParser(256),
    branch_filter: trimmedStringParser(256),
    event: enumParser(['', 'pr', 'main', 'release', 'nightly', 'manual', 'other']),
    status: enumParser(['', 'failed', 'passed', 'flaky', 'in_progress']),
    cause: enumParser(['', 'flaky_rerun', 'shared_or_main', 'pr_specific']),
    lane: trimmedStringParser(256),
    window: parseWindow,
    settled: enumParser(['', '0', '1', 'true', 'false']),
    page: reportsPageParser,
  },
};

export interface SearchValidationResult<T> {
  search: T;
  notices: string[];
}

function coercePrimitiveValue(rawVal: unknown): string | undefined {
  if (rawVal === undefined || rawVal === null || rawVal === '') {
    return undefined;
  }
  if (typeof rawVal === 'string' || typeof rawVal === 'number' || typeof rawVal === 'boolean') {
    return String(rawVal);
  }
  return undefined;
}

/**
 * Validate URL search parameters key-by-key against a SearchSchema.
 * Invalid values fall back to safe defaults (undefined or defaultValue) and
 * produce human-readable fallback notices instead of throwing/500ing.
 */
const DEFAULT_EMPTY_DEFAULTS = {};

export function parseSearchWithNotices<T extends object>(
  raw: Record<string, unknown>,
  schema: SearchSchema<T>,
  defaults?: Partial<T>,
): SearchValidationResult<T> {
  const resolvedDefaults = (defaults ?? DEFAULT_EMPTY_DEFAULTS) as Partial<T>;
  const notices: string[] = [];
  const parsedOutput: Record<string, unknown> = {};

  for (const key of Object.keys(schema.fields) as Array<keyof T & string>) {
    const parseField = schema.fields[key];
    const hasRaw = raw[key] !== undefined && raw[key] !== null && raw[key] !== '';
    const rawVal = coercePrimitiveValue(raw[key]);
    if (rawVal === undefined) {
      if (hasRaw) {
        const fallback = resolvedDefaults[key];
        if (fallback !== undefined) {
          parsedOutput[key] = fallback;
          notices.push(
            `Invalid URL parameter "${key}=${String(raw[key])}" was reset to "${String(fallback)}".`,
          );
        } else {
          notices.push(`Invalid URL parameter "${key}=${String(raw[key])}" was ignored.`);
        }
      } else if (resolvedDefaults[key] !== undefined) {
        parsedOutput[key] = resolvedDefaults[key];
      }
      continue;
    }

    const parsed = parseField(rawVal);
    if (parsed !== undefined) {
      if (parsed !== '') {
        parsedOutput[key] = parsed;
      } else if (resolvedDefaults[key] !== undefined) {
        parsedOutput[key] = resolvedDefaults[key];
      }
    } else {
      const fallback = resolvedDefaults[key];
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
    search: parsedOutput as T,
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
 * Resolve the route-specific search schema for a `/kpi/*` pathname.
 */
export function getKpiSearchSchemaForPath(pathname: string): SearchSchema<KpiBaseSearch> {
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
