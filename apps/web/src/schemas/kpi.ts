import { z } from 'zod';
import type { components } from '@/types/kpi.generated';
export { SchemaValidationError, parseApiResponse } from '@/schemas/parse';

const kpiPanelErrorSchema = z.object({
  code: z.string(),
  message: z.string(),
  timed_out: z.boolean(),
}) satisfies z.ZodType<components['schemas']['KPIPanelError']>;

function panelResultSchema<T extends z.ZodTypeAny>(dataSchema: T) {
  return z.object({
    data: dataSchema.nullable(),
    error: kpiPanelErrorSchema.nullable(),
  });
}

const kpiFiltersSchema = z.object({
  app: z.string(),
  repo: z.string(),
  stage: z.string(),
  lane: z.string(),
  platform: z.string(),
  window: z.string(),
  sort: z.string(),
  page: z.number().optional(),
  limit: z.number().optional(),
  window_days: z.number(),
  from: z.string(),
  to: z.string(),
}) satisfies z.ZodType<components['schemas']['KPIFilters']>;

const kpiFilterOptionsSchema = z.object({
  apps: z.array(z.string()),
  repos: z.array(z.string()),
  stages: z.array(z.string()),
  lanes: z.array(z.string()),
  platforms: z.array(z.string()),
}) satisfies z.ZodType<components['schemas']['KPIFilterOptions']>;

const kpiLaneCoverageSchema = z.object({
  total_lanes: z.number(),
  orchestrated_lanes: z.number(),
  upload_only_lanes: z.number(),
  strict_supported_lanes: z.number(),
  total_runs: z.number(),
  orchestrated_runs: z.number(),
  upload_only_runs: z.number(),
  covered_lanes: z.array(z.string()),
  upload_only_lane_names: z.array(z.string()),
  notes: z.array(z.string()),
}) satisfies z.ZodType<components['schemas']['KPILaneCoverage']>;

const kpiTargetSpecSchema = z.object({
  metric: z.string(),
  repository: z.string(),
  direction: z.enum(['gte', 'lte']),
  threshold: z.number(),
  unit: z.enum(['percent', 'ms']),
  min_sample_size: z.number(),
  label: z.string(),
  effective_from: z.string(),
}) satisfies z.ZodType<components['schemas']['KPITargetSpec']>;

const kpiGradeResultSchema = z.object({
  status: z.enum(['on_track', 'at_risk', 'off_track', 'not_applicable']),
  label: z.string(),
  gap_text: z.string(),
  value: z.number().nullable(),
  target: z.number(),
  direction: z.string(),
}) satisfies z.ZodType<components['schemas']['KPIGradeResult']>;

const kpiWeeklyTrendPointSchema = z.object({
  week_start: z.string(),
  is_partial: z.boolean(),
  bucket_label: z.string().optional(),
  has_activity: z.boolean(),
  main_pass_rate: z.number().nullable(),
  main_lane_pass_rate: z.number().nullable(),
  main_strict_lane_pass_rate: z.number().nullable(),
  main_tests_total: z.number().nullable(),
  main_lanes_total: z.number().nullable(),
  first_try_test_rate: z.number().nullable(),
  first_try_passed: z.number().nullable(),
  first_try_total: z.number().nullable(),
  pr_false_red_rate: z.number().nullable(),
  pr_false_red_count: z.number().nullable(),
  pr_settled_red_count: z.number().nullable(),
  flaky_test_rate: z.number().nullable(),
  flaky_test_count: z.number().nullable(),
  flaky_tests_total: z.number().nullable(),
  e2e_p50_ms: z.number().nullable(),
  e2e_p90_ms: z.number().nullable(),
  e2e_sample_count: z.number().nullable(),
  recurring_failures_count: z.number().nullable(),
  triage_coverage_rate: z.number().nullable(),
}) satisfies z.ZodType<components['schemas']['KPIWeeklyTrendPoint']>;

const kpiRepoWeeklyTrendSeriesSchema = z.object({
  repository: z.string(),
  display_name: z.string(),
  series: z.array(kpiWeeklyTrendPointSchema),
}) satisfies z.ZodType<components['schemas']['KPIRepoWeeklyTrendSeries']>;

const kpiOverviewWeeklyTrendsPanelSchema = z.object({
  overall: z.array(kpiWeeklyTrendPointSchema),
  by_repo: z.array(kpiRepoWeeklyTrendSeriesSchema),
}) satisfies z.ZodType<components['schemas']['KPIOverviewWeeklyTrendsPanel']>;

const kpiOverviewKpiCardSchema = z.object({
  metric: z.string(),
  slug: z.string(),
  title: z.string(),
  value: z.number().nullable(),
  prior_value: z.number().nullable(),
  display_value: z.string(),
  comparison_text: z.string(),
  direction_label: z.string(),
  target: kpiTargetSpecSchema,
  target_label: z.string(),
  grade: kpiGradeResultSchema,
  sample_size: z.number(),
  sample_label: z.string(),
  sparkline: z.array(z.number().nullable()),
  href: z.string(),
  subtext: z.string().optional(),
}) satisfies z.ZodType<components['schemas']['KPIOverviewKpiCard']>;

const kpiOverviewHealthRollupSchema = z.object({
  on_track: z.number(),
  at_risk: z.number(),
  off_track: z.number(),
  not_applicable: z.number(),
  period_label: z.string(),
  summary_text: z.string(),
}) satisfies z.ZodType<components['schemas']['KPIOverviewHealthRollup']>;

const kpiOverviewCardsPanelSchema = z.object({
  cards: z.array(kpiOverviewKpiCardSchema),
  health_rollup: kpiOverviewHealthRollupSchema,
}) satisfies z.ZodType<components['schemas']['KPIOverviewCardsPanel']>;

const kpiOverviewMoMCellSchema = z.object({
  metric: z.string(),
  value: z.number().nullable(),
  display_value: z.string(),
  sample_size: z.number(),
  grade: kpiGradeResultSchema,
}) satisfies z.ZodType<components['schemas']['KPIOverviewMoMCell']>;

const kpiOverviewMoMRowSchema = z.object({
  month_key: z.string(),
  month_label: z.string(),
  is_current: z.boolean(),
  is_partial: z.boolean(),
  metrics: z.array(kpiOverviewMoMCellSchema),
}) satisfies z.ZodType<components['schemas']['KPIOverviewMoMRow']>;

const kpiOverviewMoMPanelSchema = z.object({
  months: z.array(kpiOverviewMoMRowSchema),
}) satisfies z.ZodType<components['schemas']['KPIOverviewMoMPanel']>;

const kpiOverviewScorecardRowSchema = z.object({
  repository: z.string(),
  display_name: z.string(),
  is_orchestrated: z.boolean(),
  runs_count: z.number(),
  main_pass_rate: kpiGradeResultSchema,
  first_try_test_rate: kpiGradeResultSchema,
  pr_false_red_rate: kpiGradeResultSchema,
  flaky_test_rate: kpiGradeResultSchema,
  pr_run_time_p50_ms: kpiGradeResultSchema,
  href: z.string(),
}) satisfies z.ZodType<components['schemas']['KPIOverviewScorecardRow']>;

const kpiOverviewScorecardPanelSchema = z.object({
  repos: z.array(kpiOverviewScorecardRowSchema),
}) satisfies z.ZodType<components['schemas']['KPIOverviewScorecardPanel']>;

const kpiOverviewTopFailureItemSchema = z.object({
  signature_id: z.string(),
  category: z.string(),
  category_class: z.string(),
  short_summary: z.string(),
  state: z.string(),
  occurrence_count: z.number(),
  rate_per_1k: z.number().nullable(),
  affected_run_pct: z.number().nullable().optional(),
  trend_direction: z.string(),
  href: z.string(),
}) satisfies z.ZodType<components['schemas']['KPIOverviewTopFailureItem']>;

const kpiOverviewTopFailuresPanelSchema = z.object({
  items: z.array(kpiOverviewTopFailureItemSchema),
  total_count: z.number(),
  href: z.string(),
}) satisfies z.ZodType<components['schemas']['KPIOverviewTopFailuresPanel']>;

const kpiOverviewTopFlakyItemSchema = z.object({
  test_id: z.string(),
  full_title: z.string(),
  repository: z.string(),
  flaky_commit_count: z.number(),
  total_commit_count: z.number(),
  total_runs: z.number(),
  flake_rate: z.number(),
  impact_score: z.number(),
  last_run_url: z.string().optional(),
  href: z.string(),
}) satisfies z.ZodType<components['schemas']['KPIOverviewTopFlakyItem']>;

const kpiOverviewTopFlakyPanelSchema = z.object({
  items: z.array(kpiOverviewTopFlakyItemSchema),
  total_count: z.number(),
  href: z.string(),
}) satisfies z.ZodType<components['schemas']['KPIOverviewTopFlakyPanel']>;

const kpiTriageReasonCountSchema = z.object({
  reason: z.string(),
  count: z.number(),
}) satisfies z.ZodType<components['schemas']['KPITriageReasonCount']>;

const kpiOverviewTriagePanelSchema = z.object({
  total_verdicts: z.number(),
  triaged_prs: z.number(),
  unblocked_count: z.number(),
  blocked_count: z.number(),
  needs_review_count: z.number(),
  conflict_count: z.number(),
  reuse_rate: z.number().nullable(),
  reasons: z.array(kpiTriageReasonCountSchema).optional(),
  unblock_reasons: z.array(kpiTriageReasonCountSchema),
  block_reasons: z.array(kpiTriageReasonCountSchema),
  href: z.string(),
}) satisfies z.ZodType<components['schemas']['KPIOverviewTriagePanel']>;

export const kpiOverviewResponseSchema = z.object({
  computed_at: z.string(),
  filters: kpiFiltersSchema,
  highlighted_metric: z.string(),
  sample_size: z.number(),
  filter_options: kpiFilterOptionsSchema,
  notices: z.array(z.string()),
  degraded: z.boolean(),
  cards: panelResultSchema(kpiOverviewCardsPanelSchema),
  weekly_trends: panelResultSchema(kpiOverviewWeeklyTrendsPanelSchema),
  mom_table: panelResultSchema(kpiOverviewMoMPanelSchema),
  scorecard: panelResultSchema(kpiOverviewScorecardPanelSchema),
  top_failures: panelResultSchema(kpiOverviewTopFailuresPanelSchema),
  top_flaky: panelResultSchema(kpiOverviewTopFlakyPanelSchema),
  triage_summary: panelResultSchema(kpiOverviewTriagePanelSchema),
}) satisfies z.ZodType<components['schemas']['KPIOverviewResponse']>;

const kpiMetricDetailHeroSchema = z.object({
  metric: z.string(),
  slug: z.string(),
  title: z.string(),
  definition: z.string(),
  value: z.number().nullable(),
  prior_value: z.number().nullable(),
  display_value: z.string(),
  comparison_text: z.string(),
  direction_label: z.string(),
  target: kpiTargetSpecSchema,
  target_label: z.string(),
  grade: kpiGradeResultSchema,
  sample_size: z.number(),
  sample_label: z.string(),
}) satisfies z.ZodType<components['schemas']['KPIMetricDetailHero']>;

const kpiMetricRepoShareRowSchema = z.object({
  repository: z.string(),
  display_name: z.string(),
  count: z.number(),
  total: z.number(),
  share_percent: z.number(),
}) satisfies z.ZodType<components['schemas']['KPIMetricRepoShareRow']>;

const kpiMetricLaneRowSchema = z.object({
  repository: z.string(),
  display_name: z.string(),
  lane: z.string(),
  stage: z.string(),
  runs_count: z.number(),
  passed_count: z.number(),
  failed_count: z.number(),
  total_count: z.number().optional(),
  value: z.number().nullable(),
  display_value: z.string(),
  grade: kpiGradeResultSchema,
  first_try_value: z.number().nullable().optional(),
  first_try_display_value: z.string().optional(),
  first_try_passed: z.number().optional(),
  first_try_total: z.number().optional(),
  first_try_grade: kpiGradeResultSchema.nullable().optional(),
  false_red_value: z.number().nullable().optional(),
  false_red_display_value: z.string().optional(),
  false_red_count: z.number().optional(),
  false_red_settled_count: z.number().optional(),
  false_red_grade: kpiGradeResultSchema.nullable().optional(),
  is_perfect: z.boolean(),
  is_low_sample: z.boolean(),
  is_orchestrated: z.boolean(),
}) satisfies z.ZodType<components['schemas']['KPIMetricLaneRow']>;

const kpiMetricLanesPanelSchema = z.object({
  items: z.array(kpiMetricLaneRowSchema),
  perfect_lanes_count: z.number(),
  total_lanes_count: z.number(),
  unorchestrated_repos: z.array(z.string()).optional(),
}) satisfies z.ZodType<components['schemas']['KPIMetricLanesPanel']>;

const kpiMetricRetriedTestRowSchema = z.object({
  test_id: z.string(),
  full_title: z.string(),
  repository: z.string(),
  display_name: z.string(),
  retry_count: z.number(),
  runs_count: z.number(),
  lanes: z.array(z.string()),
  href: z.string(),
}) satisfies z.ZodType<components['schemas']['KPIMetricRetriedTestRow']>;

const kpiMetricReasonRowSchema = z.object({
  signature_id: z.string(),
  category: z.string(),
  category_class: z.string(),
  short_summary: z.string(),
  occurrence_count: z.number(),
  group_count: z.number(),
  href: z.string(),
}) satisfies z.ZodType<components['schemas']['KPIMetricReasonRow']>;

const kpiMetricFailedRunRowSchema = z.object({
  report_group_id: z.string(),
  repository: z.string(),
  display_name: z.string(),
  lane: z.string(),
  stage: z.string(),
  branch: z.string(),
  commit_sha: z.string(),
  short_sha: z.string(),
  gh_pr_number: z.number().nullable(),
  created_at: z.string(),
  run_url: z.string(),
  tests_failed: z.number(),
  tests_total: z.number(),
  duration_ms: z.number().nullable(),
}) satisfies z.ZodType<components['schemas']['KPIMetricFailedRunRow']>;

export const kpiMetricDetailResponseSchema = z.object({
  computed_at: z.string(),
  metric: z.string(),
  slug: z.string(),
  filters: kpiFiltersSchema,
  filter_options: kpiFilterOptionsSchema.optional(),
  sample_size: z.number(),
  notices: z.array(z.string()),
  degraded: z.boolean(),
  hero: panelResultSchema(kpiMetricDetailHeroSchema),
  weekly_trend: panelResultSchema(kpiOverviewWeeklyTrendsPanelSchema),
  failure_share_by_repo: panelResultSchema(z.array(kpiMetricRepoShareRowSchema)),
  lanes: panelResultSchema(kpiMetricLanesPanelSchema),
  top_reasons: panelResultSchema(z.array(kpiMetricReasonRowSchema)),
  failed_runs: panelResultSchema(z.array(kpiMetricFailedRunRowSchema)),
  retried_tests: panelResultSchema(z.array(kpiMetricRetriedTestRowSchema)).optional(),
}) satisfies z.ZodType<
  components['schemas']['KPIMetricDetailResponse'] & {
    filter_options?: components['schemas']['KPIFilterOptions'];
  }
>;

const kpiRepoDetailHeaderSchema = z.object({
  repository: z.string(),
  display_name: z.string(),
  tracking_mode: z.string(),
  is_orchestrated: z.boolean(),
  available_platforms: z.array(z.string()),
  main_runs_count: z.number(),
  pr_runs_count: z.number(),
  total_runs_count: z.number(),
}) satisfies z.ZodType<components['schemas']['KPIRepoDetailHeader']>;

const kpiRepoPlatformRowSchema = z.object({
  platform: z.string(),
  runs_count: z.number(),
  main_pass_rate: kpiGradeResultSchema,
  first_try_test_rate: kpiGradeResultSchema,
  pr_false_red_rate: kpiGradeResultSchema,
  flaky_test_rate: kpiGradeResultSchema,
}) satisfies z.ZodType<components['schemas']['KPIRepoPlatformRow']>;

export const kpiRepoDetailResponseSchema = z.object({
  computed_at: z.string(),
  repository: z.string(),
  filters: kpiFiltersSchema,
  sample_size: z.number(),
  notices: z.array(z.string()),
  degraded: z.boolean(),
  header: panelResultSchema(kpiRepoDetailHeaderSchema),
  tiles: panelResultSchema(z.array(kpiOverviewKpiCardSchema)),
  weekly_trends: panelResultSchema(kpiOverviewWeeklyTrendsPanelSchema),
  platform_comparison: panelResultSchema(z.array(kpiRepoPlatformRowSchema)),
  lanes: panelResultSchema(kpiMetricLanesPanelSchema),
  top_failures: panelResultSchema(kpiOverviewTopFailuresPanelSchema),
  top_flaky: panelResultSchema(kpiOverviewTopFlakyPanelSchema),
}) satisfies z.ZodType<components['schemas']['KPIRepoDetailResponse']>;

const kpiAppFlakyCountSchema = z.object({
  app: z.string(),
  count: z.number(),
  prior_count: z.number().nullable(),
  delta: z.number().nullable(),
}) satisfies z.ZodType<components['schemas']['KPIAppFlakyCount']>;

const kpiFlakyTestRowSchema = z.object({
  test_id: z.string(),
  test_key: z.string(),
  zephyr_key: z.string().nullable(),
  file: z.string(),
  full_title: z.string(),
  repository: z.string(),
  app: z.string().nullable(),
  framework: z.string(),
  project: z.string().nullable(),
  platform: z.string().nullable(),
  flaky_commit_count: z.number(),
  total_commit_count: z.number(),
  total_runs: z.number(),
  flake_rate: z.number(),
  impact_score: z.number().optional(),
  state: z.string().optional(),
  runs_after_last_flaky: z.number().optional(),
  last_flaky_at: z.string(),
  last_commit_sha: z.string(),
  last_run_url: z.string().optional(),
  lanes: z.array(z.string()),
}) satisfies z.ZodType<components['schemas']['KPIFlakyTestRow']>;

const kpiFlakyIndexSummarySchema = z.object({
  flaky_rate: kpiGradeResultSchema,
  flaky_count: z.number(),
  total_tested: z.number(),
  prior_flaky_rate: z.number().nullable(),
  comparison_text: z.string(),
  direction_label: z.string(),
  target_label: z.string(),
  new_count: z.number(),
  ongoing_count: z.number(),
  fixed_count: z.number(),
  all_count: z.number(),
  state_window_days: z.number().optional(),
}) satisfies z.ZodType<
  components['schemas']['KPIFlakyIndexSummary'] & { state_window_days?: number }
>;

const kpiFlakyCursorPageSchema = z.object({
  items: z.array(kpiFlakyTestRowSchema),
  next_cursor: z.string().nullable(),
  prev_cursor: z.string().nullable(),
  has_next: z.boolean(),
  total_count: z.number(),
}) satisfies z.ZodType<components['schemas']['KPIFlakyCursorPage']>;

export const kpiFlakyIndexResponseSchema = z.object({
  computed_at: z.string(),
  filters: kpiFiltersSchema,
  filter_options: kpiFilterOptionsSchema.optional(),
  state_filter: z.string(),
  search_query: z.string().optional(),
  window_days: z.number(),
  min_flaky_commits: z.number(),
  sample_size: z.number(),
  notices: z.array(z.string()),
  summary: kpiFlakyIndexSummarySchema,
  by_app: z.array(kpiAppFlakyCountSchema),
  lane_coverage: kpiLaneCoverageSchema,
  weekly_series: z.array(kpiWeeklyTrendPointSchema),
  page: kpiFlakyCursorPageSchema,
}) satisfies z.ZodType<
  components['schemas']['KPIFlakyIndexResponse'] & {
    filter_options?: components['schemas']['KPIFilterOptions'];
  }
>;

const kpiTestDetailSummarySchema = z.object({
  flake_rate: z.number().nullable(),
  flaky_commits: z.number(),
  total_commits: z.number(),
  runs_affected: z.number(),
  total_runs: z.number(),
  pass_count: z.number(),
  fail_count: z.number(),
  flaky_count: z.number(),
  first_flaky_at: z.string().nullable(),
  last_flaky_at: z.string().nullable(),
}) satisfies z.ZodType<components['schemas']['KPITestDetailSummary']>;

const kpiTestDetailRunPointSchema = z.object({
  report_group_id: z.string(),
  outcome: z.string(),
  stage: z.string(),
  lane: z.string(),
  platform: z.string().optional(),
  commit_sha: z.string(),
  short_sha: z.string(),
  branch: z.string(),
  gh_pr_number: z.number().nullable(),
  created_at: z.string(),
  report_url: z.string(),
  github_pr_url: z.string().optional(),
  attempts_summary: z.string(),
  signature_ids: z.array(z.string()),
}) satisfies z.ZodType<components['schemas']['KPITestDetailRunPoint']>;

const kpiTestDetailFailureGroupSchema = z.object({
  signature_id: z.string(),
  category: z.string(),
  category_class: z.string(),
  short_summary: z.string(),
  error_class: z.string().nullable(),
  normalized_message: z.string(),
  top_frame: z.string().nullable(),
  occurrence_count: z.number(),
  latest_verdict_label: z.string().nullable(),
}) satisfies z.ZodType<components['schemas']['KPITestDetailFailureGroup']>;

const kpiTestDetailLaneRowSchema = z.object({
  lane: z.string(),
  stage: z.string(),
  platform: z.string().optional(),
  runs_count: z.number(),
  flaky_count: z.number(),
  fail_count: z.number(),
  flake_rate: z.number().nullable(),
}) satisfies z.ZodType<components['schemas']['KPITestDetailLaneRow']>;

export const kpiTestDetailResponseSchema = z.object({
  computed_at: z.string(),
  filters: kpiFiltersSchema,
  notices: z.array(z.string()),
  sample_size: z.number(),
  test_id: z.string(),
  test_key: z.string(),
  zephyr_key: z.string().nullable(),
  file: z.string(),
  full_title: z.string(),
  repository: z.string(),
  app: z.string(),
  framework: z.string(),
  github_file_url: z.string().optional(),
  state: z.string(),
  is_flaky: z.boolean(),
  first_seen_at: z.string(),
  last_seen_at: z.string(),
  latest_verdict_label: z.string().nullable(),
  summary: kpiTestDetailSummarySchema,
  run_history: z.array(kpiTestDetailRunPointSchema),
  how_it_fails: z.array(kpiTestDetailFailureGroupSchema),
  where_it_flakes: z.array(kpiTestDetailLaneRowSchema),
  recent_runs: z.array(kpiTestDetailRunPointSchema),
}) satisfies z.ZodType<components['schemas']['KPITestDetailResponse']>;

const kpiPrTriageVerdictRowSchema = z.object({
  id: z.string(),
  report_group_id: z.string(),
  has_workflow_summary: z.boolean(),
  ai_cost_usd: z.number().nullable().optional(),
  repository: z.string(),
  pr_number: z.number(),
  lane: z.string(),
  commit_sha: z.string(),
  run_url: z.string(),
  test_title: z.string(),
  signature_id: z.string(),
  error_class: z.string(),
  error_message: z.string(),
  label: z.string(),
  outcome: z.string(),
  decided_by: z.string(),
  rule: z.string(),
  confidence: z.number().nullable(),
  model: z.string(),
  summary: z.string(),
  triage_url: z.string(),
  reused: z.boolean(),
  is_conflict: z.boolean(),
  needs_review: z.boolean(),
  created_at: z.string(),
}) satisfies z.ZodType<components['schemas']['KPIPRTriageVerdictRow']>;

const kpiOverturnRatePlaceholderSchema = z.object({
  tracked: z.boolean(),
  label: z.string(),
  description: z.string(),
}) satisfies z.ZodType<components['schemas']['KPIOverturnRatePlaceholder']>;

const kpiTriageIndexSummarySchema = z.object({
  total_verdicts: z.number(),
  triaged_prs: z.number(),
  unblocked_count: z.number(),
  blocked_count: z.number(),
  needs_review_count: z.number(),
  conflict_count: z.number(),
  conflict_verdict_count: z.number().optional(),
  low_confidence_count: z.number().optional(),
  reused_count: z.number(),
  reuse_rate: z.number().nullable(),
  total_ai_cost_usd: z.number().nullable().optional(),
  ai_calls_count: z.number().optional(),
  overturn_rate: kpiOverturnRatePlaceholderSchema,
}) satisfies z.ZodType<
  components['schemas']['KPITriageIndexSummary'] & {
    conflict_verdict_count?: number;
    low_confidence_count?: number;
  }
>;

const kpiTriageConflictSchema = z.object({
  repository: z.string(),
  gh_pr_number: z.number(),
  signature_id: z.string(),
  signature_summary: z.string(),
  unblocked: z.array(kpiPrTriageVerdictRowSchema),
  blocked: z.array(kpiPrTriageVerdictRowSchema),
}) satisfies z.ZodType<components['schemas']['KPITriageConflict']>;

const kpiTriageWeeklyCountSchema = z.object({
  week_start: z.string(),
  is_partial: z.boolean(),
  bucket_label: z.string().optional(),
  unblocked: z.number(),
  blocked: z.number(),
  other: z.number(),
  total: z.number(),
}) satisfies z.ZodType<components['schemas']['KPITriageWeeklyCount']>;

const kpiTriageConfidenceDistSchema = z.object({
  below_70: z.number(),
  mid_70_85: z.number(),
  above_85: z.number(),
  unscored: z.number(),
}) satisfies z.ZodType<components['schemas']['KPITriageConfidenceDist']>;

const kpiTriageCursorPageSchema = z.object({
  items: z.array(kpiPrTriageVerdictRowSchema),
  next_cursor: z.string().nullable(),
  prev_cursor: z.string().nullable(),
  has_next: z.boolean(),
  total_count: z.number(),
}) satisfies z.ZodType<components['schemas']['KPITriageCursorPage']>;

export const kpiTriageIndexResponseSchema = z.object({
  computed_at: z.string(),
  filters: kpiFiltersSchema,
  filter_options: kpiFilterOptionsSchema.optional(),
  verdict_filter: z.string(),
  sample_size: z.number(),
  notices: z.array(z.string()),
  summary: kpiTriageIndexSummarySchema,
  conflicts: z.array(kpiTriageConflictSchema),
  weekly_counts: z.array(kpiTriageWeeklyCountSchema),
  confidence_distribution: kpiTriageConfidenceDistSchema,
  unblock_reasons: z.array(kpiTriageReasonCountSchema),
  block_reasons: z.array(kpiTriageReasonCountSchema),
  page: kpiTriageCursorPageSchema,
}) satisfies z.ZodType<
  components['schemas']['KPITriageIndexResponse'] & {
    filter_options?: components['schemas']['KPIFilterOptions'];
  }
>;

export const kpiTriageGroupDetailSchema = z.object({
  report_group_id: z.string(),
  repository: z.string(),
  branch: z.string(),
  commit_sha: z.string(),
  lane: z.string(),
  framework: z.string(),
  stage: z.string(),
  status: z.string(),
  gh_run_id: z.string(),
  gh_run_attempt: z.string(),
  pr_number: z.number().nullable(),
  run_url: z.string(),
  triage_url: z.string(),
  triage_summary: z.string(),
  ai_cost_usd: z.number().nullable().optional(),
  ai_calls_count: z.number().optional(),
  created_at: z.string(),
  run_created_at: z.string().optional(),
  verdicts: z.array(kpiPrTriageVerdictRowSchema),
  computed_at: z.string(),
}) satisfies z.ZodType<components['schemas']['KPITriageGroupDetail'] & { run_created_at?: string }>;

const kpiFalseRedTestRefSchema = z.object({
  test_id: z.string(),
  full_title: z.string(),
  file: z.string(),
}) satisfies z.ZodType<components['schemas']['KPIFalseRedTestRef']>;

const kpiRedPrLaneRowSchema = z.object({
  report_group_id: z.string(),
  repository: z.string(),
  app: z.string(),
  lane: z.string(),
  branch: z.string(),
  gh_pr_number: z.number(),
  commit_sha: z.string(),
  gh_run_id: z.string(),
  gh_run_attempt: z.string(),
  platform: z.string().nullable(),
  framework: z.string(),
  has_orchestration: z.boolean(),
  orch_status: z.string().nullable(),
  created_at: z.string(),
  age_seconds: z.number(),
  settled: z.boolean(),
  still_red: z.boolean(),
  went_green_on_rerun: z.boolean(),
  failing_on_main: z.boolean(),
  other_prs_count: z.number(),
  all_signatures_failing_elsewhere: z.boolean(),
  failed_signature_count: z.number(),
  tests_failed: z.number(),
  reason: z.enum(['went_green_on_rerun', 'failing_elsewhere', 'other']),
  cause: z.string().optional(),
  run_url: z.string(),
  flaky_tests: z.array(kpiFalseRedTestRefSchema).optional(),
}) satisfies z.ZodType<components['schemas']['KPIRedPRLaneRow']>;

const kpiFalseRedHeroSchema = z.object({
  grade: kpiGradeResultSchema,
  false_red_rate: z.number().nullable(),
  prior_false_red_rate: z.number().nullable(),
  comparison_text: z.string(),
  direction_label: z.string(),
  target_label: z.string(),
  settled_red_lanes: z.number(),
  settled_false_red_lanes: z.number(),
  unsettled_red_lanes: z.number(),
  still_red_lanes: z.number(),
  definition: z.string(),
}) satisfies z.ZodType<components['schemas']['KPIFalseRedHero']>;

const kpiFalseRedRepoRowSchema = z.object({
  repository: z.string(),
  display_name: z.string(),
  false_red_rate: z.number().nullable(),
  grade: kpiGradeResultSchema,
  settled_red_lanes: z.number(),
  settled_false_red_lanes: z.number(),
  unsettled_red_lanes: z.number(),
  went_green_on_rerun: z.number(),
  failing_elsewhere: z.number(),
  other: z.number(),
  reports_href: z.string(),
}) satisfies z.ZodType<components['schemas']['KPIFalseRedRepoRow']>;

const kpiFalseRedAttributionCardSchema = z.object({
  cause: z.string(),
  reason: z.string(),
  label: z.string(),
  description: z.string(),
  count: z.number(),
  share: z.number(),
  reports_href: z.string(),
}) satisfies z.ZodType<components['schemas']['KPIFalseRedAttributionCard']>;

const kpiPrFalseRedReasonMixSchema = z.object({
  went_green_on_rerun: z.number(),
  failing_elsewhere: z.number(),
  other: z.number(),
  total: z.number(),
}) satisfies z.ZodType<components['schemas']['KPIPRFalseRedReasonMix']>;

const kpiFalseRedTestSummarySchema = z.object({
  test_id: z.string(),
  full_title: z.string(),
  file: z.string(),
  repository: z.string(),
  false_reds: z.number(),
  runs_count: z.number(),
}) satisfies z.ZodType<components['schemas']['KPIFalseRedTestSummary']>;

const kpiFalseRedCursorPageSchema = z.object({
  items: z.array(kpiRedPrLaneRowSchema),
  next_cursor: z.string().nullable(),
  prev_cursor: z.string().nullable(),
  has_next: z.boolean(),
  total_count: z.number(),
}) satisfies z.ZodType<components['schemas']['KPIFalseRedCursorPage']>;

export const kpiFalseRedResponseSchema = z.object({
  computed_at: z.string(),
  filters: kpiFiltersSchema,
  filter_options: kpiFilterOptionsSchema.optional(),
  cause_filter: z.string(),
  window_days: z.number(),
  settled_after_hours: z.number(),
  is_lower_bound: z.boolean(),
  rate_qualifier: z.string(),
  sample_size: z.number(),
  notices: z.array(z.string()),
  hero: kpiFalseRedHeroSchema,
  by_repo: z.array(kpiFalseRedRepoRowSchema),
  attribution: z.array(kpiFalseRedAttributionCardSchema),
  reason_mix: kpiPrFalseRedReasonMixSchema,
  false_reds: kpiFalseRedCursorPageSchema,
  tests_behind_false_reds: z.array(kpiFalseRedTestSummarySchema),
  unsettled_red_lanes: z.number(),
  lane_coverage: kpiLaneCoverageSchema,
}) satisfies z.ZodType<
  components['schemas']['KPIFalseRedResponse'] & {
    filter_options?: components['schemas']['KPIFilterOptions'];
  }
>;

const kpiFailuresIndexSummarySchema = z.object({
  total_signatures: z.number(),
  active_count: z.number(),
  resurfaced_count: z.number(),
  quiet_count: z.number(),
  not_enough_runs_count: z.number(),
  dormant_count: z.number(),
  new_count: z.number(),
  rising_count: z.number(),
  history_too_short: z.boolean(),
  total_occurrences: z.number(),
  triaged_count: z.number(),
}) satisfies z.ZodType<components['schemas']['KPIFailuresIndexSummary']>;

const kpiSharedRootCauseGroupSchema = z.object({
  token: z.string(),
  label: z.string(),
  signature_count: z.number(),
  distinct_test_count: z.number().optional(),
  total_occurrences: z.number(),
  signature_ids: z.array(z.string()),
  sample_summary: z.string(),
  member_signatures: z.array(z.string()).optional(),
}) satisfies z.ZodType<components['schemas']['KPISharedRootCauseGroup']>;

const kpiErrorTypeChipSchema = z.object({
  category: z.string(),
  category_class: z.string(),
  count: z.number(),
}) satisfies z.ZodType<components['schemas']['KPIErrorTypeChip']>;

const kpiRecurringFailureRowSchema = z.object({
  signature_id: z.string(),
  fingerprint: z.string(),
  algo_version: z.number(),
  error_class: z.string().nullable(),
  normalized_message: z.string(),
  top_frame: z.string().nullable(),
  category: z.string().optional(),
  category_class: z.string().optional(),
  short_summary: z.string().optional(),
  merged_signature_ids: z.array(z.string()),
  state: z.enum(['Active', 'Quiet', 'Not enough runs', 'Resurfaced']),
  quiet_days: z.number().nullable(),
  occurrence_count: z.number(),
  raw_attempt_count: z.number(),
  group_count: z.number(),
  affected_test_count: z.number(),
  affected_test_runs: z.number(),
  rate_per_1k: z.number().nullable(),
  affected_run_pct: z.number().nullable().optional(),
  occurrences_14d: z.number(),
  affected_runs_14d: z.number(),
  rate_per_1k_14d: z.number().nullable(),
  prior_occurrences_14d: z.number(),
  prior_affected_runs_14d: z.number(),
  prior_rate_per_1k_14d: z.number().nullable(),
  delta_rate_per_1k: z.number().nullable(),
  occurrences_7d: z.number(),
  affected_runs_7d: z.number(),
  trend_14d: z.array(z.number()).optional(),
  trend_direction: z.string().optional(),
  first_seen_at: z.string(),
  last_seen_at: z.string(),
  repositories: z.array(z.string()),
  apps: z.array(z.string()),
  lanes: z.array(z.string()),
  pr_numbers: z.array(z.number()),
  latest_verdict_label: z.string().nullable(),
}) satisfies z.ZodType<components['schemas']['KPIRecurringFailureRow']>;

const kpiFailuresCursorPageSchema = z.object({
  items: z.array(kpiRecurringFailureRowSchema),
  next_cursor: z.string().nullable(),
  prev_cursor: z.string().nullable(),
  has_next: z.boolean(),
  total_count: z.number(),
}) satisfies z.ZodType<components['schemas']['KPIFailuresCursorPage']>;

export const kpiFailuresIndexResponseSchema = z.object({
  computed_at: z.string(),
  filters: kpiFiltersSchema,
  filter_options: kpiFilterOptionsSchema.optional(),
  state_filter: z.string(),
  error_type_filter: z.string().optional(),
  token_filter: z.string().optional(),
  search_query: z.string().optional(),
  window_days: z.number(),
  sample_size: z.number(),
  notices: z.array(z.string()),
  summary: kpiFailuresIndexSummarySchema,
  shared_root_causes: z.array(kpiSharedRootCauseGroupSchema),
  error_type_chips: z.array(kpiErrorTypeChipSchema),
  lane_coverage: kpiLaneCoverageSchema,
  page: kpiFailuresCursorPageSchema,
}) satisfies z.ZodType<
  components['schemas']['KPIFailuresIndexResponse'] & {
    filter_options?: components['schemas']['KPIFilterOptions'];
  }
>;

const kpiFailureFirstSeenSchema = z.object({
  first_seen_at: z.string(),
  report_group_id: z.string().nullable(),
  repository: z.string().nullable(),
  lane: z.string().nullable(),
  branch: z.string().nullable(),
  commit_sha: z.string().nullable(),
  gh_pr_number: z.number().nullable(),
  run_url: z.string().optional(),
}) satisfies z.ZodType<components['schemas']['KPIFailureFirstSeen']>;

const kpiFailureVerdictSchema = z.object({
  id: z.string(),
  label: z.string(),
  decided_by: z.string().nullable(),
  rule: z.string().nullable(),
  confidence: z.number().nullable(),
  summary: z.string().nullable(),
  model: z.string().nullable(),
  triage_url: z.string().nullable(),
  created_at: z.string(),
}) satisfies z.ZodType<components['schemas']['KPIFailureVerdict']>;

const kpiFailureDailyPointSchema = z.object({
  date: z.string(),
  occurrence_count: z.number(),
  raw_attempt_count: z.number(),
  group_count: z.number(),
  affected_test_runs: z.number(),
  rate_per_1k: z.number().nullable(),
}) satisfies z.ZodType<components['schemas']['KPIFailureDailyPoint']>;

const kpiFailureAffectedTestSchema = z.object({
  test_id: z.string(),
  test_key: z.string(),
  zephyr_key: z.string().nullable(),
  file: z.string(),
  full_title: z.string(),
  repository: z.string(),
  framework: z.string(),
  group_count: z.number(),
  run_count: z.number(),
  fail_count: z.number(),
  last_seen_at: z.string(),
}) satisfies z.ZodType<components['schemas']['KPIFailureAffectedTest']>;

const kpiFailureAffectedRepoSchema = z.object({
  repository: z.string(),
  app: z.string(),
  occurrence_count: z.number(),
  group_count: z.number(),
  affected_runs: z.number(),
  rate_per_1k: z.number().nullable(),
  affected_run_pct: z.number().nullable().optional(),
  lanes: z.array(z.string()),
}) satisfies z.ZodType<components['schemas']['KPIFailureAffectedRepo']>;

// openapi.yaml uses $ref + sibling nullable: true for latest_verdict, which openapi-typescript
// flattens to non-nullable, whereas Go FailureDetailResponse.LatestVerdict serializes null when untriaged.
type KpiFailureDetailWireShape = Omit<
  components['schemas']['KPIFailureDetailResponse'],
  'latest_verdict'
> & {
  latest_verdict: components['schemas']['KPIFailureVerdict'] | null;
};

export const kpiFailureDetailResponseSchema = z.object({
  computed_at: z.string().optional(),
  notices: z.array(z.string()).optional(),
  filters: kpiFiltersSchema,
  requested_signature_id: z.string(),
  canonical_signature_id: z.string(),
  merged_into_id: z.string().nullable(),
  merged_signature_ids: z.array(z.string()),
  fingerprint: z.string(),
  algo_version: z.number(),
  error_class: z.string().nullable(),
  normalized_message: z.string(),
  top_frame: z.string().nullable(),
  category: z.string().optional(),
  category_class: z.string().optional(),
  short_summary: z.string().optional(),
  sample_message: z.string().nullable(),
  state: z.enum(['Active', 'Quiet', 'Not enough runs', 'Resurfaced']),
  quiet_days: z.number().nullable(),
  occurrence_count: z.number(),
  raw_attempt_count: z.number(),
  group_count: z.number(),
  group_count_7d: z.number(),
  affected_test_count: z.number(),
  affected_test_runs: z.number(),
  rate_per_1k: z.number().nullable(),
  affected_run_pct: z.number().nullable().optional(),
  occurrences_14d: z.number(),
  affected_runs_14d: z.number(),
  rate_per_1k_14d: z.number().nullable(),
  prior_occurrences_14d: z.number(),
  prior_affected_runs_14d: z.number(),
  prior_rate_per_1k_14d: z.number().nullable(),
  delta_rate_per_1k: z.number().nullable(),
  occurrences_7d: z.number(),
  affected_runs_7d: z.number(),
  last_seen_at: z.string().nullable(),
  first_seen: kpiFailureFirstSeenSchema,
  latest_run_url: z.string().optional(),
  latest_verdict: kpiFailureVerdictSchema.nullable(),
  daily_series: z.array(kpiFailureDailyPointSchema),
  affected_tests: z.array(kpiFailureAffectedTestSchema),
  affected_tests_truncated: z.boolean(),
  affected_tests_limit: z.number(),
  affected_repos: z.array(kpiFailureAffectedRepoSchema),
  pr_numbers: z.array(z.number()),
}) satisfies z.ZodType<KpiFailureDetailWireShape>;

const kpiSearchPageMatchSchema = z.object({
  title: z.string(),
  description: z.string(),
  href: z.string(),
}) satisfies z.ZodType<components['schemas']['KPISearchPageMatch']>;

const kpiSearchRepoMatchSchema = z.object({
  repository: z.string(),
  display_name: z.string(),
  href: z.string(),
}) satisfies z.ZodType<components['schemas']['KPISearchRepoMatch']>;

const kpiSearchLaneMatchSchema = z.object({
  repository: z.string(),
  display_name: z.string(),
  lane: z.string(),
  href: z.string(),
}) satisfies z.ZodType<components['schemas']['KPISearchLaneMatch']>;

const kpiSearchTestMatchSchema = z.object({
  test_id: z.string(),
  full_title: z.string(),
  file: z.string(),
  repository: z.string(),
  zephyr_key: z.string().nullable(),
  href: z.string(),
}) satisfies z.ZodType<components['schemas']['KPISearchTestMatch']>;

const kpiSearchSignatureMatchSchema = z.object({
  signature_id: z.string(),
  category: z.string(),
  short_summary: z.string(),
  href: z.string(),
}) satisfies z.ZodType<components['schemas']['KPISearchSignatureMatch']>;

export const kpiSearchResponseSchema = z.object({
  computed_at: z.string(),
  query: z.string(),
  limit: z.number(),
  notices: z.array(z.string()),
  pages: z.array(kpiSearchPageMatchSchema),
  repos: z.array(kpiSearchRepoMatchSchema),
  lanes: z.array(kpiSearchLaneMatchSchema),
  tests: z.array(kpiSearchTestMatchSchema),
  failure_signatures: z.array(kpiSearchSignatureMatchSchema),
}) satisfies z.ZodType<components['schemas']['KPISearchResponse']>;

export type KpiOverviewResponse = z.infer<typeof kpiOverviewResponseSchema>;
export type KpiMetricDetailResponse = z.infer<typeof kpiMetricDetailResponseSchema>;
export type KpiRepoDetailResponse = z.infer<typeof kpiRepoDetailResponseSchema>;
export type KpiFlakyIndexResponse = z.infer<typeof kpiFlakyIndexResponseSchema>;
export type KpiTestDetailResponse = z.infer<typeof kpiTestDetailResponseSchema>;
export type KpiTriageIndexResponse = z.infer<typeof kpiTriageIndexResponseSchema>;
export type KpiTriageGroupDetail = z.infer<typeof kpiTriageGroupDetailSchema>;
export type KpiFalseRedResponse = z.infer<typeof kpiFalseRedResponseSchema>;
export type KpiFailuresIndexResponse = z.infer<typeof kpiFailuresIndexResponseSchema>;
export type KpiFailureDetailResponse = z.infer<typeof kpiFailureDetailResponseSchema>;
export type KpiSearchResponse = z.infer<typeof kpiSearchResponseSchema>;
export type KpiGradeResult = z.infer<typeof kpiGradeResultSchema>;
export type KpiOverviewCard = z.infer<typeof kpiOverviewKpiCardSchema>;
export type KpiPanelError = z.infer<typeof kpiPanelErrorSchema>;
export type KpiWeeklyTrendPoint = z.infer<typeof kpiWeeklyTrendPointSchema>;
