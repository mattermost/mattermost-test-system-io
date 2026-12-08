export type FixtureProfile =
  | 'empty-db'
  | 'single-run'
  | 'seeded-90d'
  | 'panel-timeout'
  | 'bad-params';

export const FIXTURE_PROFILES: readonly FixtureProfile[] = [
  'empty-db',
  'single-run',
  'seeded-90d',
  'panel-timeout',
  'bad-params',
] as const;

export const NOW_ISO = '2026-11-30T09:42:00Z';

export const ROUTES = {
  REPORTS: '/reports',
  KPI_OVERVIEW: '/kpi',
  KPI_MAIN_PASS: '/kpi/main-pass',
  KPI_FIRST_TRY: '/kpi/first-try',
  KPI_RUN_TIME: '/kpi/run-time',
  KPI_FALSE_RED: '/kpi/false-red',
  KPI_PRS_LEGACY: '/kpi/prs',
  KPI_FLAKY: '/kpi/flaky',
  KPI_TESTS: '/kpi/tests',
  KPI_TRIAGE: '/kpi/triage',
  KPI_FAILURES: '/kpi/failures',
} as const;

export const REPOS = {
  DESKTOP: 'mattermost/desktop',
  WEB_SERVER: 'mattermost/mattermost',
  MOBILE: 'mattermost/mattermost-mobile',
} as const;

export const REPO_LABELS: Record<string, string> = {
  [REPOS.DESKTOP]: 'Desktop',
  [REPOS.WEB_SERVER]: 'Web & Server',
  [REPOS.MOBILE]: 'Mobile',
};

export interface TargetConfigEntry {
  metric: string;
  repository: string;
  direction: 'gte' | 'lte';
  threshold: number;
  unit: 'percent' | 'ms';
  min_sample_size: number;
  label: string;
  effective_from: string;
}

export const TARGET_DISPLAY_TEXT: Record<string, string> = {
  main_pass_rate: 'Target 95% or more',
  first_try_test_rate: 'Target 99% or more',
  pr_false_red_rate: 'Target 5% or less',
  flaky_test_rate: 'Target 1.5% or less',
  pr_run_time_p50_ms: 'Target 15 min or less',
};

export const PROPOSED_TARGETS: Record<string, TargetConfigEntry> = {
  main_pass_rate: {
    metric: 'main_pass_rate',
    repository: '',
    direction: 'gte',
    threshold: 95,
    unit: 'percent',
    min_sample_size: 5,
    label: 'Proposed target',
    effective_from: '2026-01-01',
  },
  first_try_test_rate: {
    metric: 'first_try_test_rate',
    repository: '',
    direction: 'gte',
    threshold: 99,
    unit: 'percent',
    min_sample_size: 20,
    label: 'Proposed target',
    effective_from: '2026-01-01',
  },
  pr_false_red_rate: {
    metric: 'pr_false_red_rate',
    repository: '',
    direction: 'lte',
    threshold: 5,
    unit: 'percent',
    min_sample_size: 5,
    label: 'Proposed target',
    effective_from: '2026-01-01',
  },
  flaky_test_rate: {
    metric: 'flaky_test_rate',
    repository: '',
    direction: 'lte',
    threshold: 1.5,
    unit: 'percent',
    min_sample_size: 20,
    label: 'Proposed target',
    effective_from: '2026-01-01',
  },
  pr_run_time_p50_ms: {
    metric: 'pr_run_time_p50_ms',
    repository: '',
    direction: 'lte',
    threshold: 900_000,
    unit: 'ms',
    min_sample_size: 5,
    label: 'Proposed target',
    effective_from: '2026-01-01',
  },
} as const;

export const VIEWPORTS = {
  desktop: { width: 1440, height: 900 },
  tablet: { width: 1024, height: 768 },
  medium: { width: 768, height: 1024 },
  mobile: { width: 390, height: 844 },
} as const;

export const ALLOWED_WINDOWS = ['7d', '14d', '30d', '90d', '6m'] as const;
export const ALLOWED_PLATFORMS = [
  'android',
  'ios',
  'web',
  'linux',
  'macos',
  'windows',
  'arm64',
] as const;
export const ALLOWED_FLAKY_STATES = ['all', 'new', 'ongoing', 'fixed'] as const;
export const ALLOWED_FLAKY_SORTS = [
  'impact_desc',
  'flake_rate_desc',
  'last_flaky_desc',
  'name_asc',
  'flaky_commits_desc',
  'total_runs_desc',
] as const;
export const ALLOWED_FAILURE_STATES = ['active', 'new', 'rising', 'dormant', 'all'] as const;
export const ALLOWED_FAILURE_SORTS = [
  'occurrences_desc',
  'count_desc',
  'rate_desc',
  'trend_desc',
  'last_seen_desc',
  'name_asc',
] as const;
export const ALLOWED_TRIAGE_VERDICTS = ['all', 'unblocked', 'blocked', 'needs_review'] as const;

export function makeSeedUuid(prefix: string, index: number): string {
  const hex = index.toString(16).padStart(12, '0');
  return `${prefix}-0000-4000-8000-${hex}`;
}

export const SEEDED_IDS = {
  TESTS: {
    SINGLE_RUN_FAIL: makeSeedUuid('10000000', 1),
    FLAKY_NEW: makeSeedUuid('10000000', 2),
    FLAKY_ONGOING: makeSeedUuid('10000000', 3),
    FLAKY_FIXED: makeSeedUuid('10000000', 4),
    MOBILE_PLATFORM_SPLIT: makeSeedUuid('10000000', 5),
    FALSE_RED_CAUSE: makeSeedUuid('10000000', 6),
  },
  SIGNATURES: {
    SINGLE_RUN_SIG: makeSeedUuid('20000000', 1),
    INTERACTIVE_DIALOG_1: makeSeedUuid('20000000', 2),
    INTERACTIVE_DIALOG_2: makeSeedUuid('20000000', 3),
    CHANNEL_ATTR_API: makeSeedUuid('20000000', 4),
    UPSTREAM_REFUSED: makeSeedUuid('20000000', 5),
    RESURFACED: makeSeedUuid('20000000', 6),
    DORMANT: makeSeedUuid('20000000', 7),
    RISING: makeSeedUuid('20000000', 8),
  },
  TRIAGE_IDS: {
    CONFLICT_UNBLOCKED: makeSeedUuid('30000000', 1),
    CONFLICT_BLOCKED: makeSeedUuid('30000000', 2),
    LOW_CONFIDENCE: makeSeedUuid('30000000', 3),
    HIGH_CONFIDENCE_BLOCKED: makeSeedUuid('30000000', 4),
  },
  REPORT_GROUPS: {
    SINGLE_RUN: makeSeedUuid('40000000', 1),
    PR_FALSE_RED_RERUN: makeSeedUuid('40000000', 2),
    PR_FALSE_RED_MAIN: makeSeedUuid('40000000', 3),
    PR_FALSE_RED_SPECIFIC: makeSeedUuid('40000000', 4),
    PR_UNSETTLED: makeSeedUuid('40000000', 5),
    CONFLICT_PR_40217_A: makeSeedUuid('40000000', 6),
    CONFLICT_PR_40217_B: makeSeedUuid('40000000', 7),
    PR_DIALOG_2: makeSeedUuid('40000000', 15),
  },
  PR_NUMBERS: {
    FALSE_RED_RERUN: 10394,
    FALSE_RED_SHARED: 10398,
    FALSE_RED_SPECIFIC: 10402,
    UNSETTLED_RED: 10415,
    CONFLICT_PR: 40217,
  },
} as const;
