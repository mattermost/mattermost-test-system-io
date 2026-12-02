import type { TargetConfigEntry } from './constants.ts';

export type GradeStatus = 'on_track' | 'at_risk' | 'off_track' | 'not_applicable';

export interface PanelError {
  code: string;
  message: string;
  timed_out: boolean;
}

export interface PanelResult<T> {
  data: T | null;
  error: PanelError | null;
}

export interface KPIFilters {
  app: string;
  repo: string;
  stage: string;
  lane: string;
  platform: string;
  window: string;
  sort: string;
  page?: number;
  limit?: number;
  window_days: number;
  from: string;
  to: string;
}

export interface KPIFilterOptions {
  apps: string[];
  repos: string[];
  stages: string[];
  lanes: string[];
  platforms: string[];
}

export interface KPILaneCoverage {
  total_lanes: number;
  orchestrated_lanes: number;
  upload_only_lanes: number;
  strict_supported_lanes: number;
  total_runs: number;
  orchestrated_runs: number;
  upload_only_runs: number;
  covered_lanes: string[];
  upload_only_lane_names: string[];
  notes: string[];
}

export interface KPIGradeResult {
  status: GradeStatus;
  label: string;
  gap_text: string;
  value: number | null;
  target: number;
  direction: string;
}

export interface KeysetPage<T> {
  items: T[];
  next_cursor: string | null;
  prev_cursor: string | null;
  has_next: boolean;
  total_count: number;
}

export interface KPIWeeklyTrendPoint {
  week_start: string;
  is_partial: boolean;
  bucket_label?: string;
  has_activity: boolean;
  main_pass_rate: number | null;
  main_lane_pass_rate: number | null;
  main_strict_lane_pass_rate: number | null;
  main_tests_total: number | null;
  main_lanes_total: number | null;
  first_try_test_rate: number | null;
  first_try_passed: number | null;
  first_try_total: number | null;
  pr_false_red_rate: number | null;
  pr_false_red_count: number | null;
  pr_settled_red_count: number | null;
  flaky_test_rate: number | null;
  flaky_test_count: number | null;
  flaky_tests_total: number | null;
  e2e_p50_ms: number | null;
  e2e_p90_ms: number | null;
  e2e_sample_count: number | null;
  recurring_failures_count: number | null;
  triage_coverage_rate: number | null;
}

export interface KPIRepoWeeklyTrendSeries {
  repository: string;
  display_name: string;
  series: KPIWeeklyTrendPoint[];
}

export interface KPIOverviewWeeklyTrendsPanel {
  overall: KPIWeeklyTrendPoint[];
  by_repo: KPIRepoWeeklyTrendSeries[];
}

export interface KPIOverviewKpiCard {
  metric: string;
  slug: string;
  title: string;
  value: number | null;
  prior_value: number | null;
  display_value: string;
  comparison_text: string;
  direction_label: string;
  target: TargetConfigEntry;
  target_label: string;
  grade: KPIGradeResult;
  sample_size: number;
  sample_label: string;
  sparkline: Array<number | null>;
  href: string;
  subtext?: string;
}

export interface KPIOverviewHealthRollup {
  on_track: number;
  at_risk: number;
  off_track: number;
  not_applicable: number;
  period_label: string;
  summary_text: string;
}

export interface KPIOverviewCardsPanel {
  cards: KPIOverviewKpiCard[];
  health_rollup: KPIOverviewHealthRollup;
}

export interface KPIOverviewMoMCell {
  metric: string;
  value: number | null;
  display_value: string;
  sample_size: number;
  grade: KPIGradeResult;
}

export interface KPIOverviewMoMRow {
  month_key: string;
  month_label: string;
  is_current: boolean;
  is_partial: boolean;
  metrics: KPIOverviewMoMCell[];
}

export interface KPIOverviewMoMPanel {
  months: KPIOverviewMoMRow[];
}

export interface KPIOverviewScorecardRow {
  repository: string;
  display_name: string;
  is_orchestrated: boolean;
  runs_count: number;
  main_pass_rate: KPIGradeResult;
  first_try_test_rate: KPIGradeResult;
  pr_false_red_rate: KPIGradeResult;
  flaky_test_rate: KPIGradeResult;
  pr_run_time_p50_ms: KPIGradeResult;
  href: string;
}

export interface KPIOverviewScorecardPanel {
  repos: KPIOverviewScorecardRow[];
}

export interface KPIOverviewTopFailureItem {
  signature_id: string;
  category: string;
  category_class: string;
  short_summary: string;
  state: string;
  occurrence_count: number;
  rate_per_1k: number | null;
  affected_run_pct?: number | null;
  trend_direction: string;
  href: string;
}

export interface KPIOverviewTopFailuresPanel {
  items: KPIOverviewTopFailureItem[];
  total_count: number;
  href: string;
}

export interface KPIOverviewTopFlakyItem {
  test_id: string;
  full_title: string;
  repository: string;
  flaky_commit_count: number;
  total_commit_count: number;
  total_runs: number;
  flake_rate: number;
  impact_score: number;
  last_run_url?: string;
  href: string;
}

export interface KPIOverviewTopFlakyPanel {
  items: KPIOverviewTopFlakyItem[];
  total_count: number;
  href: string;
}

export interface KPITriageReasonCount {
  reason: string;
  count: number;
}

export interface KPIOverviewTriagePanel {
  total_verdicts: number;
  triaged_prs: number;
  unblocked_count: number;
  blocked_count: number;
  needs_review_count: number;
  conflict_count: number;
  reuse_rate: number | null;
  reasons?: KPITriageReasonCount[];
  unblock_reasons: KPITriageReasonCount[];
  block_reasons: KPITriageReasonCount[];
  total_ai_cost_usd?: number | null;
  href: string;
}

export interface OverviewResponse {
  computed_at: string;
  filters: KPIFilters;
  highlighted_metric: string;
  sample_size: number;
  filter_options: KPIFilterOptions;
  notices: string[];
  degraded: boolean;
  cards: PanelResult<KPIOverviewCardsPanel>;
  weekly_trends: PanelResult<KPIOverviewWeeklyTrendsPanel>;
  mom_table: PanelResult<KPIOverviewMoMPanel>;
  scorecard: PanelResult<KPIOverviewScorecardPanel>;
  top_failures: PanelResult<KPIOverviewTopFailuresPanel>;
  top_flaky: PanelResult<KPIOverviewTopFlakyPanel>;
  triage_summary: PanelResult<KPIOverviewTriagePanel>;
}

export interface KPIMetricDetailHero {
  metric: string;
  slug: string;
  title: string;
  definition: string;
  value: number | null;
  prior_value: number | null;
  display_value: string;
  comparison_text: string;
  direction_label: string;
  target: TargetConfigEntry;
  target_label: string;
  grade: KPIGradeResult;
  sample_size: number;
  sample_label: string;
}

export interface KPIMetricRepoShareRow {
  repository: string;
  display_name: string;
  count: number;
  total: number;
  share_percent: number;
}

export interface KPIMetricLaneRow {
  repository: string;
  display_name: string;
  lane: string;
  stage: string;
  runs_count: number;
  passed_count: number;
  failed_count: number;
  value: number | null;
  display_value: string;
  grade: KPIGradeResult;
  is_perfect: boolean;
  is_low_sample: boolean;
  is_orchestrated: boolean;
}

export interface KPIMetricLanesPanel {
  items: KPIMetricLaneRow[];
  perfect_lanes_count: number;
  total_lanes_count: number;
}

export interface KPIMetricReasonRow {
  signature_id: string;
  category: string;
  category_class: string;
  short_summary: string;
  occurrence_count: number;
  group_count: number;
  href: string;
}

export interface KPIMetricFailedRunRow {
  report_group_id: string;
  repository: string;
  display_name: string;
  lane: string;
  stage: string;
  branch: string;
  commit_sha: string;
  short_sha: string;
  gh_pr_number: number | null;
  created_at: string;
  run_url: string;
  tests_failed: number;
  tests_total: number;
  duration_ms: number | null;
}

export interface MetricDetailResponse {
  computed_at: string;
  metric: string;
  slug: string;
  filters: KPIFilters;
  sample_size: number;
  notices: string[];
  degraded: boolean;
  hero: PanelResult<KPIMetricDetailHero>;
  weekly_trend: PanelResult<KPIOverviewWeeklyTrendsPanel>;
  failure_share_by_repo: PanelResult<KPIMetricRepoShareRow[]>;
  lanes: PanelResult<KPIMetricLanesPanel>;
  top_reasons: PanelResult<KPIMetricReasonRow[]>;
  failed_runs: PanelResult<KPIMetricFailedRunRow[]>;
}

export interface KPIRepoDetailHeader {
  repository: string;
  display_name: string;
  tracking_mode: string;
  is_orchestrated: boolean;
  available_platforms: string[];
  main_runs_count: number;
  pr_runs_count: number;
  total_runs_count: number;
}

export interface KPIRepoPlatformRow {
  platform: string;
  runs_count: number;
  main_pass_rate: KPIGradeResult;
  first_try_test_rate: KPIGradeResult;
  pr_false_red_rate: KPIGradeResult;
  flaky_test_rate: KPIGradeResult;
}

export interface RepoDrilldownResponse {
  computed_at: string;
  repository: string;
  filters: KPIFilters;
  sample_size: number;
  notices: string[];
  degraded: boolean;
  header: PanelResult<KPIRepoDetailHeader>;
  tiles: PanelResult<KPIOverviewKpiCard[]>;
  weekly_trends: PanelResult<KPIOverviewWeeklyTrendsPanel>;
  platform_comparison: PanelResult<KPIRepoPlatformRow[]>;
  lanes: PanelResult<KPIMetricLanesPanel>;
  top_failures: PanelResult<KPIOverviewTopFailuresPanel>;
  top_flaky: PanelResult<KPIOverviewTopFlakyPanel>;
}

export interface KPIFalseRedTestRef {
  test_id: string;
  full_title: string;
  file: string;
}

export interface KPIRedPRLaneRow {
  report_group_id: string;
  repository: string;
  app: string;
  lane: string;
  branch: string;
  gh_pr_number: number;
  commit_sha: string;
  gh_run_id: string;
  gh_run_attempt: string;
  platform: string | null;
  framework: string;
  has_orchestration: boolean;
  orch_status: string | null;
  created_at: string;
  age_seconds: number;
  settled: boolean;
  still_red: boolean;
  went_green_on_rerun: boolean;
  failing_on_main: boolean;
  other_prs_count: number;
  all_signatures_failing_elsewhere: boolean;
  failed_signature_count: number;
  tests_failed: number;
  reason: 'went_green_on_rerun' | 'failing_elsewhere' | 'other';
  cause?: string;
  run_url: string;
  flaky_tests?: KPIFalseRedTestRef[];
}

export interface KPIFalseRedHero {
  grade: KPIGradeResult;
  false_red_rate: number | null;
  prior_false_red_rate: number | null;
  comparison_text: string;
  direction_label: string;
  target_label: string;
  settled_red_lanes: number;
  settled_false_red_lanes: number;
  unsettled_red_lanes: number;
  still_red_lanes: number;
  definition: string;
}

export interface KPIFalseRedRepoRow {
  repository: string;
  display_name: string;
  false_red_rate: number | null;
  grade: KPIGradeResult;
  settled_red_lanes: number;
  settled_false_red_lanes: number;
  unsettled_red_lanes: number;
  went_green_on_rerun: number;
  failing_elsewhere: number;
  other: number;
  reports_href: string;
}

export interface KPIFalseRedAttributionCard {
  cause: string;
  reason: string;
  label: string;
  description: string;
  count: number;
  share: number;
  reports_href: string;
}

export interface KPIPRFalseRedReasonMix {
  went_green_on_rerun: number;
  failing_elsewhere: number;
  other: number;
  total: number;
}

export interface KPIFalseRedTestSummary {
  test_id: string;
  full_title: string;
  file: string;
  repository: string;
  false_reds: number;
  runs_count: number;
}

export interface FalseRedResponse {
  computed_at: string;
  filters: KPIFilters;
  cause_filter: string;
  window_days: number;
  settled_after_hours: number;
  is_lower_bound: boolean;
  rate_qualifier: string;
  sample_size: number;
  notices: string[];
  hero: KPIFalseRedHero;
  by_repo: KPIFalseRedRepoRow[];
  attribution: KPIFalseRedAttributionCard[];
  reason_mix: KPIPRFalseRedReasonMix;
  false_reds: KeysetPage<KPIRedPRLaneRow>;
  tests_behind_false_reds: KPIFalseRedTestSummary[];
  unsettled_red_lanes: number;
  lane_coverage: KPILaneCoverage;
}

export interface KPIAppFlakyCount {
  app: string;
  count: number;
  prior_count: number | null;
  delta: number | null;
}

export interface KPIFlakyTestRow {
  test_id: string;
  test_key: string;
  zephyr_key: string | null;
  file: string;
  full_title: string;
  repository: string;
  app: string | null;
  framework: string;
  project: string | null;
  platform: string | null;
  flaky_commit_count: number;
  total_commit_count: number;
  total_runs: number;
  flake_rate: number;
  impact_score?: number;
  state?: 'new' | 'ongoing' | 'fixed' | string;
  runs_after_last_flaky?: number;
  last_flaky_at: string;
  last_commit_sha: string;
  last_run_url?: string;
  lanes: string[];
}

export interface KPIFlakyIndexSummary {
  flaky_rate: KPIGradeResult;
  flaky_count: number;
  total_tested: number;
  prior_flaky_rate: number | null;
  comparison_text: string;
  direction_label: string;
  target_label: string;
  new_count: number;
  ongoing_count: number;
  fixed_count: number;
  all_count: number;
}

export interface FlakyIndexResponse {
  computed_at: string;
  filters: KPIFilters;
  state_filter: string;
  search_query?: string;
  window_days: number;
  min_flaky_commits: number;
  sample_size: number;
  notices: string[];
  summary: KPIFlakyIndexSummary;
  by_app: KPIAppFlakyCount[];
  lane_coverage: KPILaneCoverage;
  weekly_series: KPIWeeklyTrendPoint[];
  page: KeysetPage<KPIFlakyTestRow>;
}

export interface KPITestDetailSummary {
  flake_rate: number | null;
  flaky_commits: number;
  total_commits: number;
  runs_affected: number;
  total_runs: number;
  pass_count: number;
  fail_count: number;
  flaky_count: number;
  first_flaky_at: string | null;
  last_flaky_at: string | null;
}

export interface KPITestDetailRunPoint {
  report_group_id: string;
  outcome: 'passed' | 'flaky' | 'failed' | 'skipped' | string;
  stage: string;
  lane: string;
  platform?: string;
  commit_sha: string;
  short_sha: string;
  branch: string;
  gh_pr_number: number | null;
  created_at: string;
  report_url: string;
  github_pr_url?: string;
  attempts_summary: string;
  signature_ids: string[];
}

export interface KPITestDetailFailureGroup {
  signature_id: string;
  category: string;
  category_class: string;
  short_summary: string;
  error_class: string | null;
  normalized_message: string;
  top_frame: string | null;
  occurrence_count: number;
  latest_verdict_label: string | null;
}

export interface KPITestDetailLaneRow {
  lane: string;
  stage: string;
  platform?: string;
  runs_count: number;
  flaky_count: number;
  fail_count: number;
  flake_rate: number | null;
}

export interface TestDetailResponse {
  computed_at: string;
  filters: KPIFilters;
  notices: string[];
  sample_size: number;
  test_id: string;
  test_key: string;
  zephyr_key: string | null;
  file: string;
  full_title: string;
  repository: string;
  app: string;
  framework: string;
  github_file_url?: string;
  state: string;
  is_flaky: boolean;
  first_seen_at: string;
  last_seen_at: string;
  latest_verdict_label: string | null;
  summary: KPITestDetailSummary;
  run_history: KPITestDetailRunPoint[];
  how_it_fails: KPITestDetailFailureGroup[];
  where_it_flakes: KPITestDetailLaneRow[];
  recent_runs: KPITestDetailRunPoint[];
}

export interface KPIPRTriageVerdictRow {
  id: string;
  report_group_id: string;
  has_workflow_summary: boolean;
  repository: string;
  pr_number: number;
  lane: string;
  commit_sha: string;
  run_url: string;
  test_title: string;
  signature_id: string;
  error_class: string;
  error_message: string;
  label: string;
  outcome: 'unblocked' | 'blocked' | 'other' | string;
  decided_by: string;
  rule: string;
  confidence: number | null;
  model: string;
  summary: string;
  triage_url: string;
  reused: boolean;
  is_conflict: boolean;
  needs_review: boolean;
  created_at: string;
}

export interface KPIOverturnRatePlaceholder {
  tracked: boolean;
  label: string;
  description: string;
}

export interface KPITriageIndexSummary {
  total_verdicts: number;
  triaged_prs: number;
  unblocked_count: number;
  blocked_count: number;
  needs_review_count: number;
  conflict_count: number;
  reused_count: number;
  reuse_rate: number | null;
  overturn_rate: KPIOverturnRatePlaceholder;
}

export interface KPITriageConflict {
  repository: string;
  gh_pr_number: number;
  signature_id: string;
  signature_summary: string;
  unblocked: KPIPRTriageVerdictRow[];
  blocked: KPIPRTriageVerdictRow[];
}

export interface KPITriageWeeklyCount {
  week_start: string;
  is_partial: boolean;
  bucket_label?: string;
  unblocked: number;
  blocked: number;
  other: number;
  total: number;
}

export interface KPITriageConfidenceDist {
  below_70: number;
  mid_70_85: number;
  above_85: number;
  unscored: number;
}

export interface TriageIndexResponse {
  computed_at: string;
  filters: KPIFilters;
  verdict_filter: string;
  sample_size: number;
  notices: string[];
  summary: KPITriageIndexSummary;
  conflicts: KPITriageConflict[];
  weekly_counts: KPITriageWeeklyCount[];
  confidence_distribution: KPITriageConfidenceDist;
  unblock_reasons: KPITriageReasonCount[];
  block_reasons: KPITriageReasonCount[];
  page: KeysetPage<KPIPRTriageVerdictRow>;
}

export interface TriageGroupDetailResponse {
  report_group_id: string;
  repository: string;
  branch: string;
  commit_sha: string;
  lane: string;
  framework: string;
  stage: string;
  status: string;
  gh_run_id: string;
  gh_run_attempt: string;
  pr_number: number | null;
  run_url: string;
  triage_url: string;
  triage_summary: string;
  created_at: string;
  verdicts: KPIPRTriageVerdictRow[];
  computed_at: string;
}

export interface KPIFailuresIndexSummary {
  total_signatures: number;
  active_count: number;
  resurfaced_count: number;
  quiet_count: number;
  not_enough_runs_count: number;
  dormant_count: number;
  new_count: number;
  rising_count: number;
  history_too_short: boolean;
  total_occurrences: number;
  triaged_count: number;
}

export interface KPISharedRootCauseGroup {
  token: string;
  label: string;
  signature_count: number;
  total_occurrences: number;
  signature_ids: string[];
  sample_summary: string;
}

export interface KPIErrorTypeChip {
  category: string;
  category_class: string;
  count: number;
}

export interface KPIRecurringFailureRow {
  signature_id: string;
  fingerprint: string;
  algo_version: number;
  error_class: string | null;
  normalized_message: string;
  top_frame: string | null;
  category?: string;
  category_class?: string;
  short_summary?: string;
  merged_signature_ids: string[];
  state: 'Active' | 'Quiet' | 'Not enough runs' | 'Resurfaced';
  quiet_days: number | null;
  occurrence_count: number;
  raw_attempt_count: number;
  group_count: number;
  affected_test_count: number;
  affected_test_runs: number;
  rate_per_1k: number | null;
  affected_run_pct?: number | null;
  occurrences_14d: number;
  affected_runs_14d: number;
  rate_per_1k_14d: number | null;
  prior_occurrences_14d: number;
  prior_affected_runs_14d: number;
  prior_rate_per_1k_14d: number | null;
  delta_rate_per_1k: number | null;
  occurrences_7d: number;
  affected_runs_7d: number;
  trend_14d?: number[];
  trend_direction?: 'New' | 'Rising' | 'Falling' | 'Steady' | string;
  first_seen_at: string;
  last_seen_at: string;
  repositories: string[];
  apps: string[];
  lanes: string[];
  pr_numbers: number[];
  latest_verdict_label: string | null;
}

export interface FailuresIndexResponse {
  computed_at: string;
  filters: KPIFilters;
  state_filter: string;
  error_type_filter?: string;
  token_filter?: string;
  search_query?: string;
  window_days: number;
  sample_size: number;
  notices: string[];
  summary: KPIFailuresIndexSummary;
  shared_root_causes: KPISharedRootCauseGroup[];
  error_type_chips: KPIErrorTypeChip[];
  lane_coverage: KPILaneCoverage;
  page: KeysetPage<KPIRecurringFailureRow>;
}

export interface KPIFailureFirstSeen {
  first_seen_at: string;
  report_group_id: string | null;
  repository: string | null;
  lane: string | null;
  branch: string | null;
  commit_sha: string | null;
  gh_pr_number: number | null;
  run_url?: string;
}

export interface KPIFailureVerdict {
  id: string;
  label: string;
  decided_by: string | null;
  rule: string | null;
  confidence: number | null;
  summary: string | null;
  model: string | null;
  triage_url: string | null;
  created_at: string;
}

export interface KPIFailureDailyPoint {
  date: string;
  occurrence_count: number;
  raw_attempt_count: number;
  group_count: number;
  affected_test_runs: number;
  rate_per_1k: number | null;
}

export interface KPIFailureAffectedTest {
  test_id: string;
  test_key: string;
  zephyr_key: string | null;
  file: string;
  full_title: string;
  repository: string;
  framework: string;
  group_count: number;
  run_count: number;
  fail_count: number;
  last_seen_at: string;
}

export interface KPIFailureAffectedRepo {
  repository: string;
  app: string;
  occurrence_count: number;
  group_count: number;
  affected_runs: number;
  rate_per_1k: number | null;
  lanes: string[];
}

export interface FailureDetailResponse {
  computed_at?: string;
  notices?: string[];
  filters: KPIFilters;
  requested_signature_id: string;
  canonical_signature_id: string;
  merged_into_id: string | null;
  merged_signature_ids: string[];
  fingerprint: string;
  algo_version: number;
  error_class: string | null;
  normalized_message: string;
  top_frame: string | null;
  category?: string;
  category_class?: string;
  short_summary?: string;
  sample_message: string | null;
  state: 'Active' | 'Quiet' | 'Not enough runs' | 'Resurfaced';
  quiet_days: number | null;
  occurrence_count: number;
  raw_attempt_count: number;
  group_count: number;
  group_count_7d: number;
  affected_test_count: number;
  affected_test_runs: number;
  rate_per_1k: number | null;
  affected_run_pct?: number | null;
  occurrences_14d: number;
  affected_runs_14d: number;
  rate_per_1k_14d: number | null;
  prior_occurrences_14d: number;
  prior_affected_runs_14d: number;
  prior_rate_per_1k_14d: number | null;
  delta_rate_per_1k: number | null;
  occurrences_7d: number;
  affected_runs_7d: number;
  last_seen_at: string | null;
  first_seen: KPIFailureFirstSeen;
  latest_run_url?: string;
  latest_verdict: KPIFailureVerdict | null;
  daily_series: KPIFailureDailyPoint[];
  affected_tests: KPIFailureAffectedTest[];
  affected_tests_truncated: boolean;
  affected_tests_limit: number;
  affected_repos: KPIFailureAffectedRepo[];
  pr_numbers: number[];
}

export interface KPISearchPageMatch {
  title: string;
  description: string;
  href: string;
}

export interface KPISearchRepoMatch {
  repository: string;
  display_name: string;
  href: string;
}

export interface KPISearchLaneMatch {
  repository: string;
  display_name: string;
  lane: string;
  href: string;
}

export interface KPISearchTestMatch {
  test_id: string;
  full_title: string;
  file: string;
  repository: string;
  zephyr_key: string | null;
  href: string;
}

export interface KPISearchSignatureMatch {
  signature_id: string;
  category: string;
  short_summary: string;
  href: string;
}

export interface SearchResponse {
  computed_at: string;
  query: string;
  limit: number;
  notices: string[];
  pages: KPISearchPageMatch[];
  repos: KPISearchRepoMatch[];
  lanes: KPISearchLaneMatch[];
  tests: KPISearchTestMatch[];
  failure_signatures: KPISearchSignatureMatch[];
}

export interface GroupedRunEntry {
  report_id: string;
  framework: string;
  name: string;
  status: string;
  branch: string;
  commit: string;
  short_sha: string;
  gh_run_attempt: string;
  gh_run_id?: string;
  gh_pr_number?: number;
  stage?: '' | 'pr' | 'main' | 'release' | 'nightly' | 'manual' | 'other' | null;
  platform?: string | null;
  test_stats?: {
    total: number;
    passed: number;
    failed: number;
    skipped: number;
    flaky: number;
    duration_ms?: number;
  };
  created_at: string;
  url_path: string;
}

export interface GroupedRepositoryGroup {
  repository: string;
  repository_name: string;
  latest_run_at: string;
  runs: GroupedRunEntry[];
}

export interface ReportsGroupedResponse {
  total: number;
  limit: number;
  offset: number;
  notices: string[];
  groups: GroupedRepositoryGroup[];
}
