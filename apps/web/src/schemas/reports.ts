import { z } from 'zod';
import type { components } from '@/types/kpi.generated';

const runContextSchema = z.object({
  stage: z.enum(['', 'pr', 'main', 'release', 'nightly', 'manual', 'other']).nullable().optional(),
  event_name: z.string().nullable().optional(),
  base_ref: z.string().nullable().optional(),
  head_ref: z.string().nullable().optional(),
  platform: z.string().nullable().optional(),
  server_version: z.string().nullable().optional(),
  app_version: z.string().nullable().optional(),
  edition: z.string().nullable().optional(),
});

const testStatsSchema = z.object({
  total: z.number(),
  passed: z.number(),
  failed: z.number(),
  skipped: z.number(),
  flaky: z.number(),
  duration_ms: z.number().optional(),
  wall_clock_ms: z.number().optional(),
  retest_wall_clock_ms: z.number().optional(),
});

const orchestrationDurationsSchema = z.object({
  first_pass_ms: z.number().optional(),
  retest_ms: z.number().optional(),
  retest_unit_count: z.number(),
  begin_at: z.string(),
  first_test_at: z.string().optional(),
  first_retest_at: z.string().optional(),
  last_test_at: z.string().optional(),
});

const orchestrationSummarySchema = z.object({
  status: z.enum(['in_progress', 'completed', 'timed_out']),
  total_units: z.number(),
  counts: z.object({
    pending: z.number(),
    leased: z.number(),
    completed_pass: z.number(),
    completed_fail: z.number(),
    completed_skipped: z.number(),
    abandoned: z.number(),
    retest_eligible: z.number(),
  }),
  tests: z
    .object({
      passed: z.number(),
      failed: z.number(),
      flaky: z.number(),
      skipped: z.number(),
      total: z.number(),
    })
    .optional(),
  durations: orchestrationDurationsSchema.optional(),
});

const runEntrySchema = runContextSchema.extend({
  report_id: z.string(),
  framework: z.string(),
  name: z.string(),
  status: z.string(),
  branch: z.string(),
  commit: z.string(),
  short_sha: z.string(),
  run_number: z.string().optional(),
  gh_run_attempt: z.string(),
  gh_run_id: z.string().optional(),
  gh_pr_number: z.number().optional(),
  test_stats: testStatsSchema.optional(),
  orchestration: orchestrationSummarySchema.optional(),
  created_at: z.string(),
  last_upload_at: z.string().optional(),
  total_reports_expected: z.number().optional(),
  reports_count: z.number().optional(),
  url_path: z.string(),
});

const repositoryGroupSchema = z.object({
  repository: z.string(),
  repository_name: z.string(),
  latest_run_at: z.string(),
  runs: z.array(runEntrySchema),
});

export const groupedReportsResponseSchema = z.object({
  total: z.number(),
  limit: z.number(),
  offset: z.number(),
  notices: z.array(z.string()).default([]),
  groups: z.array(repositoryGroupSchema),
}) satisfies z.ZodType<components['schemas']['GroupedReportsResponse']>;

export type GroupedReportsApiPayload = z.infer<typeof groupedReportsResponseSchema>;
