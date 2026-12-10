export interface KpiPanelError {
  code: string;
  message: string;
  timed_out: boolean;
}

export interface KpiPanelResult<T> {
  data: T | null;
  error: KpiPanelError | null;
}

export interface KpiFilters {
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

export interface KpiFilterOptions {
  apps: string[];
  repos: string[];
  stages: string[];
  lanes: string[];
  platforms: string[];
}

export interface KpiLaneCoverage {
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

export interface KpiTargetSpec {
  metric: string;
  repository: string;
  direction: 'gte' | 'lte';
  threshold: number;
  unit: 'percent' | 'ms';
  min_sample_size: number;
  label: string;
  effective_from: string;
}

export interface KpiGradeResult {
  status: 'on_track' | 'at_risk' | 'off_track' | 'not_applicable';
  label: string;
  gap_text: string;
  value: number | null;
  target: number;
  direction: string;
}

export interface KpiWeeklyTrendPoint {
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

export interface KpiRepoWeeklyTrendSeries {
  repository: string;
  display_name: string;
  series: KpiWeeklyTrendPoint[];
}

export interface KpiOverviewWeeklyTrendsPanel {
  overall: KpiWeeklyTrendPoint[];
  by_repo: KpiRepoWeeklyTrendSeries[];
}

export interface KpiOverviewCard {
  metric: string;
  slug: string;
  title: string;
  value: number | null;
  prior_value: number | null;
  display_value: string;
  comparison_text: string;
  direction_label: string;
  target: KpiTargetSpec;
  target_label: string;
  grade: KpiGradeResult;
  sample_size: number;
  sample_label: string;
  sparkline: Array<number | null>;
  href: string;
  subtext?: string;
}

export interface KpiOverviewHealthRollup {
  on_track: number;
  at_risk: number;
  off_track: number;
  not_applicable: number;
  period_label: string;
  summary_text: string;
}

export interface KpiOverviewCardsPanel {
  cards: KpiOverviewCard[];
  health_rollup: KpiOverviewHealthRollup;
}

export interface KpiOverviewMoMCell {
  metric: string;
  value: number | null;
  display_value: string;
  sample_size: number;
  grade: KpiGradeResult;
}

export interface KpiOverviewMoMRow {
  month_key: string;
  month_label: string;
  is_current: boolean;
  is_partial: boolean;
  metrics: KpiOverviewMoMCell[];
}

export interface KpiOverviewMoMPanel {
  months: KpiOverviewMoMRow[];
}

export interface KpiOverviewScorecardRow {
  repository: string;
  display_name: string;
  is_orchestrated: boolean;
  runs_count: number;
  main_pass_rate: KpiGradeResult;
  first_try_test_rate: KpiGradeResult;
  pr_false_red_rate: KpiGradeResult;
  flaky_test_rate: KpiGradeResult;
  pr_run_time_p50_ms: KpiGradeResult;
  href: string;
}

export interface KpiOverviewScorecardPanel {
  repos: KpiOverviewScorecardRow[];
}

export interface KpiOverviewTopFailureItem {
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

export interface KpiOverviewTopFailuresPanel {
  items: KpiOverviewTopFailureItem[];
  total_count: number;
  href: string;
}

export interface KpiOverviewTopFlakyItem {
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

export interface KpiOverviewTopFlakyPanel {
  items: KpiOverviewTopFlakyItem[];
  total_count: number;
  href: string;
}

export interface KpiTriageReasonCount {
  reason: string;
  count: number;
}

export interface KpiOverviewTriagePanel {
  total_verdicts: number;
  triaged_prs: number;
  unblocked_count: number;
  blocked_count: number;
  needs_review_count: number;
  conflict_count: number;
  reuse_rate: number | null;
  reasons?: KpiTriageReasonCount[];
  unblock_reasons: KpiTriageReasonCount[];
  block_reasons: KpiTriageReasonCount[];
  href: string;
}

export interface KpiRepoPlatformRow {
  platform: string;
  runs_count: number;
  main_pass_rate: KpiGradeResult;
  first_try_test_rate: KpiGradeResult;
  pr_false_red_rate: KpiGradeResult;
  flaky_test_rate: KpiGradeResult;
}

export interface KpiOverviewResponse {
  computed_at: string;
  filters: KpiFilters;
  highlighted_metric: string;
  sample_size: number;
  filter_options: KpiFilterOptions;
  notices: string[];
  degraded: boolean;
  cards: KpiPanelResult<KpiOverviewCardsPanel>;
  weekly_trends: KpiPanelResult<KpiOverviewWeeklyTrendsPanel>;
  mom_table: KpiPanelResult<KpiOverviewMoMPanel>;
  scorecard: KpiPanelResult<KpiOverviewScorecardPanel>;
  top_failures: KpiPanelResult<KpiOverviewTopFailuresPanel>;
  top_flaky: KpiPanelResult<KpiOverviewTopFlakyPanel>;
  triage_summary: KpiPanelResult<KpiOverviewTriagePanel>;
  platform_comparison?: KpiPanelResult<KpiRepoPlatformRow[]>;
}

export interface KpiMetricDetailHero {
  metric: string;
  slug: string;
  title: string;
  definition: string;
  value: number | null;
  prior_value: number | null;
  display_value: string;
  comparison_text: string;
  direction_label: string;
  target: KpiTargetSpec;
  target_label: string;
  grade: KpiGradeResult;
  sample_size: number;
  sample_label: string;
}

export interface KpiMetricRepoShareRow {
  repository: string;
  display_name: string;
  count: number;
  total: number;
  share_percent: number;
}

export interface KpiMetricLaneRow {
  repository: string;
  display_name: string;
  lane: string;
  stage: string;
  runs_count: number;
  passed_count: number;
  failed_count: number;
  total_count?: number;
  value: number | null;
  display_value: string;
  grade: KpiGradeResult;
  first_try_value?: number | null;
  first_try_display_value?: string;
  first_try_passed?: number;
  first_try_total?: number;
  first_try_grade?: KpiGradeResult | null;
  false_red_value?: number | null;
  false_red_display_value?: string;
  false_red_count?: number;
  false_red_settled_count?: number;
  false_red_grade?: KpiGradeResult | null;
  is_perfect: boolean;
  is_low_sample: boolean;
  is_orchestrated: boolean;
}

export interface KpiMetricLanesPanel {
  items: KpiMetricLaneRow[];
  perfect_lanes_count: number;
  total_lanes_count: number;
  unorchestrated_repos?: string[];
}

export interface KpiMetricReasonRow {
  signature_id: string;
  category: string;
  category_class: string;
  short_summary: string;
  occurrence_count: number;
  group_count: number;
  href: string;
}

export interface KpiMetricFailedRunRow {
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

export interface KpiMetricDetailResponse {
  computed_at: string;
  metric: string;
  slug: string;
  filters: KpiFilters;
  filter_options?: KpiFilterOptions;
  sample_size: number;
  notices: string[];
  degraded: boolean;
  hero: KpiPanelResult<KpiMetricDetailHero>;
  weekly_trend: KpiPanelResult<KpiOverviewWeeklyTrendsPanel>;
  failure_share_by_repo: KpiPanelResult<KpiMetricRepoShareRow[]>;
  lanes: KpiPanelResult<KpiMetricLanesPanel>;
  top_reasons: KpiPanelResult<KpiMetricReasonRow[]>;
  failed_runs: KpiPanelResult<KpiMetricFailedRunRow[]>;
}

export interface KpiAppFlakyCount {
  app: string;
  count: number;
  prior_count: number | null;
  delta: number | null;
}

export interface KpiFlakyTestRow {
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
  state?: string;
  runs_after_last_flaky?: number;
  last_flaky_at: string;
  last_commit_sha: string;
  last_run_url?: string;
  lanes: string[];
}

export interface KpiFlakyIndexSummary {
  flaky_rate: KpiGradeResult;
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
  state_window_days?: number;
}

export interface KpiFlakyCursorPage {
  items: KpiFlakyTestRow[];
  next_cursor: string | null;
  prev_cursor: string | null;
  has_next: boolean;
  total_count: number;
}

export interface KpiFlakyIndexResponse {
  computed_at: string;
  filters: KpiFilters;
  filter_options?: KpiFilterOptions;
  state_filter: string;
  search_query?: string;
  window_days: number;
  min_flaky_commits: number;
  sample_size: number;
  notices: string[];
  summary: KpiFlakyIndexSummary;
  by_app: KpiAppFlakyCount[];
  lane_coverage: KpiLaneCoverage;
  weekly_series: KpiWeeklyTrendPoint[];
  page: KpiFlakyCursorPage;
}

export interface KpiTestDetailSummary {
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

export interface KpiTestDetailRunPoint {
  report_group_id: string;
  outcome: string;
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

export interface KpiTestDetailFailureGroup {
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

export interface KpiTestDetailLaneRow {
  lane: string;
  stage: string;
  platform?: string;
  runs_count: number;
  flaky_count: number;
  fail_count: number;
  flake_rate: number | null;
}

export interface KpiTestDetailResponse {
  computed_at: string;
  filters: KpiFilters;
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
  summary: KpiTestDetailSummary;
  run_history: KpiTestDetailRunPoint[];
  how_it_fails: KpiTestDetailFailureGroup[];
  where_it_flakes: KpiTestDetailLaneRow[];
  recent_runs: KpiTestDetailRunPoint[];
}

export interface KpiPrTriageVerdictRow {
  id: string;
  report_group_id: string;
  has_workflow_summary: boolean;
  ai_cost_usd?: number | null;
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
  outcome: string;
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

export interface KpiOverturnRatePlaceholder {
  tracked: boolean;
  label: string;
  description: string;
}

export interface KpiTriageIndexSummary {
  total_verdicts: number;
  triaged_prs: number;
  unblocked_count: number;
  blocked_count: number;
  needs_review_count: number;
  conflict_count: number;
  conflict_verdict_count?: number;
  low_confidence_count?: number;
  reused_count: number;
  reuse_rate: number | null;
  total_ai_cost_usd?: number | null;
  ai_calls_count?: number;
  overturn_rate: KpiOverturnRatePlaceholder;
}

export interface KpiTriageConflict {
  repository: string;
  gh_pr_number: number;
  signature_id: string;
  signature_summary: string;
  unblocked: KpiPrTriageVerdictRow[];
  blocked: KpiPrTriageVerdictRow[];
}

export interface KpiTriageWeeklyCount {
  week_start: string;
  is_partial: boolean;
  bucket_label?: string;
  unblocked: number;
  blocked: number;
  other: number;
  total: number;
}

export interface KpiTriageConfidenceDist {
  below_70: number;
  mid_70_85: number;
  above_85: number;
  unscored: number;
}

export interface KpiTriageCursorPage {
  items: KpiPrTriageVerdictRow[];
  next_cursor: string | null;
  prev_cursor: string | null;
  has_next: boolean;
  total_count: number;
}

export interface KpiTriageIndexResponse {
  computed_at: string;
  filters: KpiFilters;
  filter_options?: KpiFilterOptions;
  verdict_filter: string;
  sample_size: number;
  notices: string[];
  summary: KpiTriageIndexSummary;
  conflicts: KpiTriageConflict[];
  weekly_counts: KpiTriageWeeklyCount[];
  confidence_distribution: KpiTriageConfidenceDist;
  unblock_reasons: KpiTriageReasonCount[];
  block_reasons: KpiTriageReasonCount[];
  page: KpiTriageCursorPage;
}

export interface KpiTriageGroupDetail {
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
  ai_cost_usd?: number | null;
  ai_calls_count?: number;
  created_at: string;
  run_created_at?: string;
  verdicts: KpiPrTriageVerdictRow[];
  computed_at: string;
}

export interface KpiFalseRedTestRef {
  test_id: string;
  full_title: string;
  file: string;
}

export interface KpiRedPrLaneRow {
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
  flaky_tests?: KpiFalseRedTestRef[];
}

export interface KpiFalseRedHero {
  grade: KpiGradeResult;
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

export interface KpiFalseRedRepoRow {
  repository: string;
  display_name: string;
  false_red_rate: number | null;
  grade: KpiGradeResult;
  settled_red_lanes: number;
  settled_false_red_lanes: number;
  unsettled_red_lanes: number;
  went_green_on_rerun: number;
  failing_elsewhere: number;
  other: number;
  reports_href: string;
}

export interface KpiFalseRedAttributionCard {
  cause: string;
  reason: string;
  label: string;
  description: string;
  count: number;
  share: number;
  reports_href: string;
}

export interface KpiPrFalseRedReasonMix {
  went_green_on_rerun: number;
  failing_elsewhere: number;
  other: number;
  total: number;
}

export interface KpiFalseRedTestSummary {
  test_id: string;
  full_title: string;
  file: string;
  repository: string;
  false_reds: number;
  runs_count: number;
}

export interface KpiFalseRedCursorPage {
  items: KpiRedPrLaneRow[];
  next_cursor: string | null;
  prev_cursor: string | null;
  has_next: boolean;
  total_count: number;
}

export interface KpiFalseRedResponse {
  computed_at: string;
  filters: KpiFilters;
  filter_options?: KpiFilterOptions;
  cause_filter: string;
  window_days: number;
  settled_after_hours: number;
  is_lower_bound: boolean;
  rate_qualifier: string;
  sample_size: number;
  notices: string[];
  hero: KpiFalseRedHero;
  by_repo: KpiFalseRedRepoRow[];
  attribution: KpiFalseRedAttributionCard[];
  reason_mix: KpiPrFalseRedReasonMix;
  false_reds: KpiFalseRedCursorPage;
  tests_behind_false_reds: KpiFalseRedTestSummary[];
  unsettled_red_lanes: number;
  lane_coverage: KpiLaneCoverage;
}

export interface KpiFailuresIndexSummary {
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

export interface KpiSharedRootCauseGroup {
  token: string;
  label: string;
  signature_count: number;
  distinct_test_count?: number;
  total_occurrences: number;
  signature_ids: string[];
  sample_summary: string;
  member_signatures?: string[];
}

export interface KpiErrorTypeChip {
  category: string;
  category_class: string;
  count: number;
}

export interface KpiRecurringFailureRow {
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
  trend_direction?: string;
  first_seen_at: string;
  last_seen_at: string;
  repositories: string[];
  apps: string[];
  lanes: string[];
  pr_numbers: number[];
  latest_verdict_label: string | null;
}

export interface KpiFailuresCursorPage {
  items: KpiRecurringFailureRow[];
  next_cursor: string | null;
  prev_cursor: string | null;
  has_next: boolean;
  total_count: number;
}

export interface KpiFailuresIndexResponse {
  computed_at: string;
  filters: KpiFilters;
  filter_options?: KpiFilterOptions;
  state_filter: string;
  error_type_filter?: string;
  token_filter?: string;
  search_query?: string;
  window_days: number;
  sample_size: number;
  notices: string[];
  summary: KpiFailuresIndexSummary;
  shared_root_causes: KpiSharedRootCauseGroup[];
  error_type_chips: KpiErrorTypeChip[];
  lane_coverage: KpiLaneCoverage;
  page: KpiFailuresCursorPage;
}

export interface KpiFailureFirstSeen {
  first_seen_at: string;
  report_group_id: string | null;
  repository: string | null;
  lane: string | null;
  branch: string | null;
  commit_sha: string | null;
  gh_pr_number: number | null;
  run_url?: string;
}

export interface KpiFailureVerdict {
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

export interface KpiFailureDailyPoint {
  date: string;
  occurrence_count: number;
  raw_attempt_count: number;
  group_count: number;
  affected_test_runs: number;
  rate_per_1k: number | null;
}

export interface KpiFailureAffectedTest {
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

export interface KpiFailureAffectedRepo {
  repository: string;
  app: string;
  occurrence_count: number;
  group_count: number;
  affected_runs: number;
  rate_per_1k: number | null;
  affected_run_pct?: number | null;
  lanes: string[];
}

export interface KpiFailureDetailResponse {
  computed_at?: string;
  notices?: string[];
  filters: KpiFilters;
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
  first_seen: KpiFailureFirstSeen;
  latest_run_url?: string;
  latest_verdict: KpiFailureVerdict | null;
  daily_series: KpiFailureDailyPoint[];
  affected_tests: KpiFailureAffectedTest[];
  affected_tests_truncated: boolean;
  affected_tests_limit: number;
  affected_repos: KpiFailureAffectedRepo[];
  pr_numbers: number[];
}
