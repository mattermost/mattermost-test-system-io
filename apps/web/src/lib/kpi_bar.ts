import type { components } from '@/types/kpi.generated';
import { formatRepoDisplayName } from '@/lib/report_urls';

type TargetSpec = components['schemas']['KPITargetSpec'];
type GradeResult = components['schemas']['KPIGradeResult'];
type OverviewCard = components['schemas']['KPIOverviewKpiCard'];
type WeeklyTrendsPanel = components['schemas']['KPIOverviewWeeklyTrendsPanel'];
type WeeklyTrendPoint = components['schemas']['KPIWeeklyTrendPoint'];
type MoMRow = components['schemas']['KPIOverviewMoMRow'];
type MoMCell = components['schemas']['KPIOverviewMoMCell'];
type MetricRepoShareRow = components['schemas']['KPIMetricRepoShareRow'];
type FalseRedReasonMix = components['schemas']['KPIPRFalseRedReasonMix'];
type FalseRedAttributionCard = components['schemas']['KPIFalseRedAttributionCard'];
type TestDetailFailureGroup = components['schemas']['KPITestDetailFailureGroup'];
type TestDetailResponse = components['schemas']['KPITestDetailResponse'];
type TestDetailRunPoint = components['schemas']['KPITestDetailRunPoint'];
type TriageWeeklyCount = components['schemas']['KPITriageWeeklyCount'];
type TriageConfidenceDist = components['schemas']['KPITriageConfidenceDist'];
type FailureDailyPoint = components['schemas']['KPIFailureDailyPoint'];

export interface KpiBarLayout {
  fillPercent: number;
  targetPercent: number;
  targetLeftCss: string;
}

export function clampBarPercent(v: number): number {
  if (!Number.isFinite(v)) return 0;
  if (v <= 0) return 0;
  if (v >= 100) return 100;
  const rounded = Math.round(v * 10) / 10;
  return rounded === 0 ? 0 : rounded;
}

/**
 * Compute clamped CSS bar fill and target-marker positions (0..100%)
 * outside React components so JSX remains arithmetic-free.
 */
export function computeKpiBarLayout(
  value: number | null,
  target: Pick<TargetSpec, 'threshold' | 'unit' | 'direction'> & { metric?: string },
): KpiBarLayout {
  if (target.unit === 'percent') {
    const metricKey = target.metric ? resolveCanonicalMetricKey(target.metric) : null;
    let scaleMax = 100;
    if (metricKey === 'pr_false_red_rate') {
      scaleMax = Math.max(20, target.threshold);
    } else if (metricKey === 'flaky_test_rate') {
      scaleMax = Math.max(8, target.threshold);
    }
    const fillPercent = value === null ? 0 : clampBarPercent((value / scaleMax) * 100);
    const targetPercent = clampBarPercent((target.threshold / scaleMax) * 100);
    return {
      fillPercent,
      targetPercent,
      targetLeftCss: `calc(${targetPercent}% - 1px)`,
    };
  }

  // Duration metrics (ms): 0..20 min (1,200,000ms) prototype scale so 15 min sits at 75%.
  const threshold = target.threshold > 0 ? target.threshold : 1;
  const scaleMax = Math.max(1_200_000, threshold);
  const targetPercent = clampBarPercent((threshold / scaleMax) * 100);
  const fillPercent = value === null ? 0 : clampBarPercent((value / scaleMax) * 100);
  return {
    fillPercent,
    targetPercent,
    targetLeftCss: `calc(${targetPercent}% - 1px)`,
  };
}

/**
 * Format an ISO timestamp as `HH:MM UTC` for DataFreshness banners.
 */
export function formatUtcHhMm(isoTimestamp: string | null | undefined): string | null {
  if (!isoTimestamp) return null;
  const date = new Date(isoTimestamp);
  if (Number.isNaN(date.getTime())) return null;
  const parts = new Intl.DateTimeFormat('en-GB', {
    timeZone: 'UTC',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  }).formatToParts(date);
  const hour = parts.find((p) => p.type === 'hour')?.value;
  const minute = parts.find((p) => p.type === 'minute')?.value;
  if (!hour || !minute) return null;
  return `${hour}:${minute} UTC`;
}

export function formatWindowLabel(windowValue: string): string {
  switch (windowValue) {
    case '7d':
      return 'last 7 days';
    case '14d':
      return 'last 14 days';
    case '30d':
      return 'last 30 days';
    case '90d':
      return 'last 90 days';
    case '6m':
      return 'last 6 months';
    default:
      return windowValue ? `last ${windowValue}` : 'last 30 days';
  }
}

export interface SparklinePoint {
  x: number;
  y: number;
}

export function formatDurationMinutes(ms: number): string {
  if (!Number.isFinite(ms)) return '—';
  if (ms > 0 && ms < 60_000) {
    return `${Math.round(ms / 1000)}s`;
  }
  return `${Math.round(ms / 60_000)}m`;
}

/**
 * Precise duration formatting matching Go's formatDurationShort (`12m 24s`, `15m`, `1h 5m`, `25s`).
 */
export function formatDurationPrecise(ms: number | null | undefined): string {
  if (ms === null || ms === undefined || !Number.isFinite(ms)) return '—';
  const absMs = Math.abs(ms);
  if (Math.round(absMs) === 0) {
    return '0s';
  }
  if (absMs < 1000) {
    return `${Math.round(absMs)}ms`;
  }
  const totalSec = Math.round(absMs / 1000);
  const hours = Math.floor(totalSec / 3600);
  const mins = Math.floor((totalSec % 3600) / 60);
  const secs = totalSec % 60;
  if (hours > 0 && mins > 0) return `${hours}h ${mins}m`;
  if (hours > 0) return `${hours}h`;
  if (mins > 0 && secs > 0) return `${mins}m ${secs}s`;
  if (mins > 0) return `${mins}m`;
  return `${secs}s`;
}

/**
 * Single canonical numeric formatter capped at 1 decimal place so UI never renders
 * unrounded floats matching /\d\.\d{3,}/.
 */
export function formatTileSampleCount(sampleLabel: string | null | undefined): string {
  const trimmed = sampleLabel?.trim() ?? '';
  if (!trimmed) return '';
  const match = /^\d+(?:\.\d+)?%\s*\((.+)\)$/.exec(trimmed);
  const inner = match?.[1] ? match[1].trim() : trimmed;
  return inner.replace(
    /(?<!#)\b(\d{4,})\b(?=\s+(?:of|runs?|tests?|test results?|verdicts?|patterns?|commits?|settled|orchestrated|failures?)\b)/gi,
    (digits) => Number(digits).toLocaleString('en-US'),
  );
}

export function formatNumber1dp(val: number): string {
  if (!Number.isFinite(val)) return '—';
  const rounded = Math.round(val * 10) / 10;
  const normalized = rounded === 0 ? 0 : rounded;
  return Number.isInteger(normalized) ? String(normalized) : normalized.toFixed(1);
}

export function formatTrendValue(
  val: number | null | undefined,
  unit: 'percent' | 'ms' | 'count',
): string {
  if (val === null || val === undefined || !Number.isFinite(val)) return '—';
  if (unit === 'percent') return `${formatNumber1dp(val)}%`;
  if (unit === 'ms') return formatDurationMinutes(val);
  return Math.round(val).toLocaleString('en-US');
}

/**
 * Normalize backend display values so null / 'N/A' always render as '—'
 * and percentages never render >1 decimal place.
 */
export function normalizeDisplayValue(
  displayValue: string | null | undefined,
  value?: number | null,
): string {
  if (value === null) return '—';
  if (value !== undefined && !Number.isFinite(value)) return '—';
  if (!displayValue) return '—';
  const trimmed = displayValue.trim();
  if (!trimmed || trimmed.toUpperCase() === 'N/A') return '—';
  if (typeof value === 'number' && Number.isFinite(value) && trimmed.endsWith('%')) {
    return `${formatNumber1dp(value)}%`;
  }
  return trimmed;
}

export function formatGradeDisplayValue(
  grade: Pick<GradeResult, 'value'>,
  unit: 'percent' | 'ms',
): string {
  if (grade.value === null || !Number.isFinite(grade.value)) return '—';
  if (unit === 'ms') {
    return formatDurationPrecise(grade.value);
  }
  return `${formatNumber1dp(grade.value)}%`;
}

/**
 * Format threshold copy directly from TargetSpec (e.g. "95% or more", "15 min or less"),
 * instead of raw `target_label` which the backend sets to "Proposed target".
 */
export function formatTargetThresholdText(
  target: Pick<TargetSpec, 'direction' | 'threshold' | 'unit'>,
): string {
  if (!Number.isFinite(target.threshold)) {
    return '—';
  }
  if (target.unit === 'ms') {
    const isWholeMinutes = target.threshold >= 60_000 && target.threshold % 60_000 === 0;
    const thresholdText = isWholeMinutes
      ? `${Math.round(target.threshold / 60_000)} min`
      : formatDurationPrecise(target.threshold);
    return target.direction === 'gte' ? `${thresholdText} or more` : `${thresholdText} or less`;
  }
  return target.direction === 'gte'
    ? `${target.threshold}% or more`
    : `${target.threshold}% or less`;
}

export function computePeriodDirectionLabel(
  metric: string,
  cur: number | null | undefined,
  prior: number | null | undefined,
): string {
  if (
    cur === null ||
    cur === undefined ||
    prior === null ||
    prior === undefined ||
    !Number.isFinite(cur) ||
    !Number.isFinite(prior)
  ) {
    return 'No prior period';
  }
  if (Math.abs(cur - prior) <= 1e-6) {
    return 'Steady';
  }
  if (metric === 'pr_run_time_p50_ms' || metric === 'run-time' || metric === 'e2e_p50_ms') {
    return cur < prior ? 'Faster' : 'Slower';
  }
  if (
    metric === 'pr_false_red_rate' ||
    metric === 'flaky_test_rate' ||
    metric === 'false-red' ||
    metric === 'flaky'
  ) {
    return cur < prior ? 'Improving' : 'Worsening';
  }
  return cur > prior ? 'Improving' : 'Worsening';
}

export function getDirectionTone(directionLabel: string): 'ok' | 'of' | 'muted' {
  const normalized = directionLabel.trim().toLowerCase();
  if (normalized === 'improving' || normalized === 'faster') return 'ok';
  if (normalized === 'worsening' || normalized === 'slower') return 'of';
  return 'muted';
}

export type CanonicalKpiMetricKey =
  | 'main_pass_rate'
  | 'first_try_test_rate'
  | 'pr_false_red_rate'
  | 'flaky_test_rate'
  | 'pr_run_time_p50_ms';

export interface KpiMetricMeta {
  key: CanonicalKpiMetricKey;
  slug: string;
  shortLabel: string;
  title: string;
  subtext?: string;
  unit: 'percent' | 'ms';
  definition: string;
  defaultTarget: Pick<TargetSpec, 'direction' | 'threshold' | 'unit' | 'label'>;
}

export const KPI_METRIC_ORDER: ReadonlyArray<CanonicalKpiMetricKey> = [
  'main_pass_rate',
  'first_try_test_rate',
  'pr_false_red_rate',
  'flaky_test_rate',
  'pr_run_time_p50_ms',
];

export const KPI_METRIC_META: Record<CanonicalKpiMetricKey, KpiMetricMeta> = {
  main_pass_rate: {
    key: 'main_pass_rate',
    slug: 'main-pass',
    shortLabel: 'Main pass',
    title: 'Main pass rate',
    unit: 'percent',
    definition: 'Share of main-branch E2E runs where every test passed. Target 95% or more.',
    defaultTarget: {
      direction: 'gte',
      threshold: 95,
      unit: 'percent',
      label: 'Proposed target',
    },
  },
  first_try_test_rate: {
    key: 'first_try_test_rate',
    slug: 'first-try',
    shortLabel: 'First-try',
    title: 'First-try test pass rate',
    unit: 'percent',
    definition: 'Share of tests that passed without a retry. Target 99% or more.',
    defaultTarget: {
      direction: 'gte',
      threshold: 99,
      unit: 'percent',
      label: 'Proposed target',
    },
  },
  pr_false_red_rate: {
    key: 'pr_false_red_rate',
    slug: 'false-red',
    shortLabel: 'False-red',
    title: 'PR false-red rate',
    unit: 'percent',
    definition: 'Settled red PR runs caused by flakiness or shared failures. Target 5% or less.',
    defaultTarget: {
      direction: 'lte',
      threshold: 5,
      unit: 'percent',
      label: 'Proposed target',
    },
  },
  flaky_test_rate: {
    key: 'flaky_test_rate',
    slug: 'flaky',
    shortLabel: 'Flaky rate',
    title: 'Flaky test rate',
    subtext: 'share of tests',
    unit: 'percent',
    definition:
      'Share of tests with mixed pass/fail across at least 2 commits. Target 1.5% or less.',
    defaultTarget: {
      direction: 'lte',
      threshold: 1.5,
      unit: 'percent',
      label: 'Proposed target',
    },
  },
  pr_run_time_p50_ms: {
    key: 'pr_run_time_p50_ms',
    slug: 'run-time',
    shortLabel: 'Run time',
    title: 'PR run time (median)',
    unit: 'ms',
    definition: 'Median PR run duration across orchestrated repositories. Target 15 min or less.',
    defaultTarget: {
      direction: 'lte',
      threshold: 900_000,
      unit: 'ms',
      label: 'Proposed target',
    },
  },
};

export function resolveCanonicalMetricKey(raw: string | null | undefined): CanonicalKpiMetricKey {
  switch (raw) {
    case 'first_try_test_rate':
    case 'first-try':
      return 'first_try_test_rate';
    case 'pr_false_red_rate':
    case 'false-red':
      return 'pr_false_red_rate';
    case 'flaky_test_rate':
    case 'flaky':
      return 'flaky_test_rate';
    case 'pr_run_time_p50_ms':
    case 'run-time':
      return 'pr_run_time_p50_ms';
    case 'main_pass_rate':
    case 'main-pass':
    default:
      return 'main_pass_rate';
  }
}

export interface MoMKpiCellView {
  displayValue: string;
  sampleSize: number;
  isCurrent: boolean;
  isPartial: boolean;
}

export interface MoMKpiRowView {
  metric: CanonicalKpiMetricKey;
  title: string;
  subtext?: string;
  targetText: string;
  cells: ReadonlyArray<MoMKpiCellView>;
  directionLabel: string;
  directionTone: 'ok' | 'of' | 'muted';
  latestGrade: GradeResult;
}

export interface MoMTableViewModel {
  monthHeaders: ReadonlyArray<{
    monthKey: string;
    monthLabel: string;
    isCurrent: boolean;
    isPartial: boolean;
  }>;
  comparisonHeader: string;
  rows: ReadonlyArray<MoMKpiRowView>;
}

const DEFAULT_NA_GRADE: GradeResult = {
  status: 'not_applicable',
  label: 'No data',
  gap_text: '',
  value: null,
  target: 0,
  direction: 'gte',
};

const MIN_KPI_SAMPLE_SIZE = 5;

/**
 * Transpose chronological Month-over-Month server array into KPI-major table rows.
 * Always compares the last two COMPLETE months (`!is_partial`), keeping any partial
 * current month as a greyed trailing column excluded from comparison and status grading.
 */
export function buildMoMKpiRows(
  months: ReadonlyArray<MoMRow>,
  cards?: ReadonlyArray<OverviewCard>,
): MoMTableViewModel {
  if (months.length === 0) {
    return { monthHeaders: [], comparisonHeader: 'Change', rows: [] };
  }

  const sortedMonths = [...months].sort((a, b) => a.month_key.localeCompare(b.month_key));

  const monthHeaders = sortedMonths.map((m) => ({
    monthKey: m.month_key,
    monthLabel: m.month_label,
    isCurrent: m.is_current,
    isPartial: m.is_partial,
  }));

  const completeIndices: number[] = [];
  sortedMonths.forEach((m, idx) => {
    if (!m.is_partial) completeIndices.push(idx);
  });

  const latestCompleteIdx =
    completeIndices.length >= 1 ? completeIndices[completeIndices.length - 1] : undefined;
  const prevCompleteIdx =
    completeIndices.length >= 2 ? completeIndices[completeIndices.length - 2] : undefined;

  const prevMonth = prevCompleteIdx !== undefined ? sortedMonths[prevCompleteIdx] : undefined;
  const curMonth = latestCompleteIdx !== undefined ? sortedMonths[latestCompleteIdx] : undefined;
  const comparisonHeader =
    prevMonth && curMonth ? `${prevMonth.month_label} → ${curMonth.month_label}` : 'Change';

  const rows: MoMKpiRowView[] = KPI_METRIC_ORDER.map((metricKey) => {
    const meta = KPI_METRIC_META[metricKey];
    const matchedCard = cards?.find((c) => c.metric === metricKey);
    const targetSpec = matchedCard?.target ?? meta.defaultTarget;

    const matchedCells: Array<MoMCell | undefined> = sortedMonths.map((m) =>
      m.metrics.find((cell) => cell.metric === metricKey),
    );

    const cells: MoMKpiCellView[] = sortedMonths.map((m, idx) => {
      const cell = matchedCells[idx];
      return {
        displayValue: normalizeDisplayValue(cell?.display_value, cell?.value ?? null),
        sampleSize: cell?.sample_size ?? 0,
        isCurrent: m.is_current,
        isPartial: m.is_partial,
      };
    });

    const latestCell =
      latestCompleteIdx !== undefined ? matchedCells[latestCompleteIdx] : undefined;
    const priorCell = prevCompleteIdx !== undefined ? matchedCells[prevCompleteIdx] : undefined;
    let directionLabel: string;
    if (!priorCell || priorCell.sample_size <= 0 || priorCell.value === null) {
      directionLabel = 'No prior period';
    } else if (
      !latestCell ||
      latestCell.sample_size < MIN_KPI_SAMPLE_SIZE ||
      priorCell.sample_size < MIN_KPI_SAMPLE_SIZE
    ) {
      directionLabel = 'Too few samples';
    } else {
      directionLabel = computePeriodDirectionLabel(metricKey, latestCell.value, priorCell.value);
    }

    return {
      metric: metricKey,
      title: matchedCard?.title ?? meta.title,
      subtext: meta.subtext,
      targetText: formatTargetThresholdText(targetSpec),
      cells,
      directionLabel,
      directionTone: getDirectionTone(directionLabel),
      latestGrade: latestCell?.grade ?? DEFAULT_NA_GRADE,
    };
  });

  return { monthHeaders, comparisonHeader, rows };
}

export interface ChartSeriesSpec {
  key: string;
  label: string;
  color: string;
  strokeDasharray?: string;
}

export interface ChartDatumPoint {
  label: string;
  isPartial?: boolean;
  values: Record<string, number | null>;
}

export interface WeeklyChartModel {
  series: ReadonlyArray<ChartSeriesSpec>;
  data: ReadonlyArray<ChartDatumPoint>;
  valueUnit: 'percent' | 'ms';
}

const FALLBACK_SERIES_STYLES: ReadonlyArray<{ color: string; strokeDasharray?: string }> = [
  { color: 'var(--kpi-chart-desktop)' },
  { color: 'var(--kpi-chart-web)', strokeDasharray: '9 5' },
  { color: 'var(--kpi-chart-mobile)', strokeDasharray: '2 5' },
  { color: 'var(--kpi-link)', strokeDasharray: '6 3 2 3' },
];

export function getRepoSeriesStyle(
  repository: string,
  index: number,
): { color: string; strokeDasharray?: string } {
  if (matchesRepoSlug(repository, 'mattermost-desktop')) {
    return { color: 'var(--kpi-chart-desktop)' };
  }
  if (matchesRepoSlug(repository, 'mattermost')) {
    return { color: 'var(--kpi-chart-web)', strokeDasharray: '9 5' };
  }
  if (matchesRepoSlug(repository, 'mattermost-mobile')) {
    return { color: 'var(--kpi-chart-mobile)', strokeDasharray: '2 5' };
  }
  const style = FALLBACK_SERIES_STYLES[index % FALLBACK_SERIES_STYLES.length];
  return style ?? { color: 'var(--kpi-chart-desktop)' };
}

function getWeeklyPointMetricValue(
  pt: WeeklyTrendPoint,
  metricKey: CanonicalKpiMetricKey,
): number | null {
  switch (metricKey) {
    case 'main_pass_rate':
      return pt.main_pass_rate;
    case 'first_try_test_rate':
      return pt.first_try_test_rate;
    case 'pr_false_red_rate':
      return pt.pr_false_red_rate;
    case 'flaky_test_rate':
      return pt.flaky_test_rate;
    case 'pr_run_time_p50_ms':
      return pt.e2e_p50_ms;
  }
}

export function formatWeeklyBucketLabel(weekStart: string, bucketLabel?: string): string {
  const trimmed = bucketLabel?.trim() ?? '';
  if (
    trimmed &&
    !trimmed.toLowerCase().includes('partial') &&
    !/^\d{4}-\d{2}-\d{2}/.test(trimmed)
  ) {
    return trimmed;
  }
  const shortDate = formatShortMonthDay(weekStart);
  if (shortDate && shortDate !== '—') {
    return shortDate;
  }
  return trimmed && !trimmed.toLowerCase().includes('partial') ? trimmed : weekStart;
}

export function buildWeeklyChartModel(
  weeklyPanel: WeeklyTrendsPanel | null | undefined,
  metricInput: string,
  options?: { singleRepoSlug?: string; singleRepoLabel?: string },
): WeeklyChartModel {
  const metricKey = resolveCanonicalMetricKey(metricInput);
  const meta = KPI_METRIC_META[metricKey];
  const valueUnit = meta.unit;

  if (!weeklyPanel) {
    return { series: [], data: [], valueUnit };
  }

  const singleRepoSlug = options?.singleRepoSlug?.trim() ?? '';

  // Single-repo filter active, or no per-repo series available: plot matching repo (or overall).
  if (singleRepoSlug.length > 0 || weeklyPanel.by_repo.length === 0) {
    const matchedRepoSeries = singleRepoSlug
      ? weeklyPanel.by_repo.find((r) => matchesRepoSlug(r.repository, singleRepoSlug))
      : undefined;
    const points = matchedRepoSeries ? matchedRepoSeries.series : weeklyPanel.overall;
    const hasNonNull = points.some((pt) => getWeeklyPointMetricValue(pt, metricKey) !== null);
    if (!hasNonNull) {
      return { series: [], data: [], valueUnit };
    }
    const style = singleRepoSlug
      ? getRepoSeriesStyle(singleRepoSlug, 0)
      : { color: 'var(--kpi-chart-desktop)' };
    const seriesLabel = options?.singleRepoLabel || matchedRepoSeries?.display_name || meta.title;

    const data: ChartDatumPoint[] = points.map((pt) => ({
      label: formatWeeklyBucketLabel(pt.week_start, pt.bucket_label),
      isPartial: pt.is_partial,
      values: {
        [metricKey]: getWeeklyPointMetricValue(pt, metricKey),
      },
    }));

    return {
      series: [
        {
          key: metricKey,
          label: seriesLabel,
          color: style.color,
          strokeDasharray: style.strokeDasharray,
        },
      ],
      data,
      valueUnit,
    };
  }

  // Multi-repo: include only repos that have at least 1 non-null value for this metric.
  const activeRepos = weeklyPanel.by_repo.filter((repoSeries) =>
    repoSeries.series.some((pt) => getWeeklyPointMetricValue(pt, metricKey) !== null),
  );

  if (activeRepos.length === 0) {
    // Fall back to overall if overall has points; otherwise empty state.
    const overallHasPoints = weeklyPanel.overall.some(
      (pt) => getWeeklyPointMetricValue(pt, metricKey) !== null,
    );
    if (!overallHasPoints) {
      return { series: [], data: [], valueUnit };
    }
    return {
      series: [{ key: metricKey, label: meta.title, color: 'var(--kpi-chart-desktop)' }],
      data: weeklyPanel.overall.map((pt) => ({
        label: formatWeeklyBucketLabel(pt.week_start, pt.bucket_label),
        isPartial: pt.is_partial,
        values: { [metricKey]: getWeeklyPointMetricValue(pt, metricKey) },
      })),
      valueUnit,
    };
  }

  const series: ChartSeriesSpec[] = activeRepos.map((repoSeries, idx) => {
    const style = getRepoSeriesStyle(repoSeries.repository, idx);
    return {
      key: repoSeries.repository,
      label:
        repoSeries.display_name || repoSeries.repository.split('/').pop() || repoSeries.repository,
      color: style.color,
      strokeDasharray: style.strokeDasharray,
    };
  });

  // Index each repo's points by week_start; use overall (or first repo) as canonical week axis.
  const axisSource =
    weeklyPanel.overall.length > 0 ? weeklyPanel.overall : (activeRepos[0]?.series ?? []);
  const weekOrder = new Map<string, { label: string; isPartial: boolean }>();
  for (const pt of axisSource) {
    weekOrder.set(pt.week_start, {
      label: formatWeeklyBucketLabel(pt.week_start, pt.bucket_label),
      isPartial: pt.is_partial,
    });
  }
  for (const repoSeries of activeRepos) {
    for (const pt of repoSeries.series) {
      if (!weekOrder.has(pt.week_start)) {
        weekOrder.set(pt.week_start, {
          label: formatWeeklyBucketLabel(pt.week_start, pt.bucket_label),
          isPartial: pt.is_partial,
        });
      }
    }
  }

  const sortedWeeks = [...weekOrder.entries()].sort(([a], [b]) => a.localeCompare(b));
  const repoPointLookups = new Map<string, Map<string, number | null>>();
  for (const repoSeries of activeRepos) {
    const map = new Map<string, number | null>();
    for (const pt of repoSeries.series) {
      map.set(pt.week_start, getWeeklyPointMetricValue(pt, metricKey));
    }
    repoPointLookups.set(repoSeries.repository, map);
  }

  const data: ChartDatumPoint[] = sortedWeeks.map(([weekStart, info]) => {
    const values: Record<string, number | null> = {};
    for (const repoSeries of activeRepos) {
      const lookup = repoPointLookups.get(repoSeries.repository);
      values[repoSeries.repository] = lookup?.get(weekStart) ?? null;
    }
    return {
      label: info.label,
      isPartial: info.isPartial,
      values,
    };
  });

  return { series, data, valueUnit };
}

export interface PreviewSplitResult<T> {
  preview: T[];
  hiddenCount: number;
  totalCount: number;
  canCollapse: boolean;
}

/**
 * Split items so collapsible rows (e.g. 100%-passing lanes) hide behind a toggle
 * only when there are also non-collapsible rows to show first.
 */
export function splitPreviewRows<T>(
  items: ReadonlyArray<T>,
  shouldCollapse: (item: T) => boolean,
): PreviewSplitResult<T> {
  const primary: T[] = [];
  const secondary: T[] = [];
  for (const item of items) {
    if (shouldCollapse(item)) {
      secondary.push(item);
    } else {
      primary.push(item);
    }
  }
  if (primary.length > 0 && secondary.length > 0) {
    return {
      preview: primary,
      hiddenCount: secondary.length,
      totalCount: items.length,
      canCollapse: true,
    };
  }
  return {
    preview: [...items],
    hiddenCount: 0,
    totalCount: items.length,
    canCollapse: false,
  };
}

export function formatRelativeAge(isoTimestamp: string, nowMs: number = Date.now()): string {
  const ts = new Date(isoTimestamp).getTime();
  if (Number.isNaN(ts)) return '—';
  const diffMs = Math.max(0, nowMs - ts);
  const mins = Math.floor(diffMs / 60_000);
  if (mins < 1) return 'just now';
  if (mins < 60) return `${mins}m ago`;
  const hrs = Math.floor(mins / 60);
  if (hrs < 24) return `${hrs}h ago`;
  const days = Math.floor(hrs / 24);
  if (days < 30) return `${days}d ago`;
  return new Date(isoTimestamp).toLocaleDateString('en-US', {
    month: 'short',
    day: 'numeric',
    timeZone: 'UTC',
  });
}

export type ValidReportEvent = 'pr' | 'main' | 'release' | 'nightly' | 'manual' | 'other';
export type ValidKpiWindow = '7d' | '14d' | '30d' | '90d' | '6m';

function parseValidReportEvent(stage: string): ValidReportEvent | undefined {
  switch (stage.trim().toLowerCase()) {
    case 'pr':
      return 'pr';
    case 'main':
      return 'main';
    case 'release':
      return 'release';
    case 'nightly':
      return 'nightly';
    case 'manual':
      return 'manual';
    case 'other':
      return 'other';
    default:
      return undefined;
  }
}

function parseValidKpiWindow(window?: string): ValidKpiWindow | undefined {
  switch (window?.trim().toLowerCase()) {
    case '7d':
      return '7d';
    case '14d':
      return '14d';
    case '30d':
      return '30d';
    case '90d':
      return '90d';
    case '6m':
      return '6m';
    default:
      return undefined;
  }
}

/**
 * Build `/reports` search params for a lane link (preserving optional `lane` and `window` filters).
 */
export function buildReportsLinkSearchForLane(
  repository: string,
  stage: string,
  lane?: string,
  window?: string,
): { repository: string; event?: ValidReportEvent; lane?: string; window?: ValidKpiWindow } {
  const event = parseValidReportEvent(stage);
  const trimmedLane = lane?.trim();
  const validWindow = parseValidKpiWindow(window);
  return {
    repository,
    ...(event ? { event } : {}),
    ...(trimmedLane ? { lane: trimmedLane } : {}),
    ...(validWindow ? { window: validWindow } : {}),
  };
}

export function sumShareCounts(rows: ReadonlyArray<Pick<MetricRepoShareRow, 'count'>>): number {
  let total = 0;
  for (const row of rows) {
    total += row.count;
  }
  return total;
}

export interface ShareRowDisplay {
  barWidth: number;
  summaryText: string;
  detailText: string;
  tone: 'bad' | 'good';
}

export function formatShareLabel(
  metricSlug: 'main-pass' | 'first-try' | 'run-time',
  row: MetricRepoShareRow,
  totalAcrossRepos: number,
): ShareRowDisplay {
  const barWidth = clampBarPercent(row.share_percent);
  if (metricSlug === 'run-time') {
    const shareRounded = Math.round(row.share_percent);
    return {
      barWidth,
      summaryText: `${row.count.toLocaleString('en-US')} of ${totalAcrossRepos.toLocaleString('en-US')} runs`,
      detailText: `${shareRounded}% of orchestrated runs`,
      tone: 'good',
    };
  }

  const passedCount = Math.max(0, row.total - row.count);
  const passPercent = row.total > 0 ? Math.round((passedCount / row.total) * 1000) / 10 : 0;
  if (metricSlug === 'first-try') {
    return {
      barWidth,
      summaryText: `${row.count.toLocaleString('en-US')} of ${totalAcrossRepos.toLocaleString('en-US')} failures`,
      detailText: `${passPercent}% first-try (${passedCount.toLocaleString('en-US')} of ${row.total.toLocaleString('en-US')})`,
      tone: row.count === 0 ? 'good' : 'bad',
    };
  }

  return {
    barWidth,
    summaryText: `${row.count.toLocaleString('en-US')} of ${totalAcrossRepos.toLocaleString('en-US')} failures`,
    detailText: `${passPercent}% pass (${passedCount.toLocaleString('en-US')} of ${row.total.toLocaleString('en-US')})`,
    tone: row.count === 0 ? 'good' : 'bad',
  };
}

/**
 * Canonicalize known Mattermost repository slug aliases (e.g., backend `mattermost/desktop`
 * or `desktop` vs frontend default `mattermost-desktop`).
 */
export function resolveCanonicalRepoAlias(slug: string): string {
  const norm = slug.trim().toLowerCase();
  switch (norm) {
    case 'mattermost/desktop':
    case 'desktop':
    case 'mattermost-desktop':
    case 'mattermost/mattermost-desktop':
      return 'mattermost/desktop';
    case 'mattermost/mattermost-mobile':
    case 'mattermost-mobile':
    case 'mobile':
      return 'mattermost/mattermost-mobile';
    default:
      return norm;
  }
}

/**
 * Match repository filter values across canonical (`owner/repo`), short (`repo`),
 * and known Mattermost repository aliases on an exact or `/` path boundary.
 */
export function matchesRepoSlug(a: string, b: string): boolean {
  const leftRaw = a.trim().toLowerCase();
  const rightRaw = b.trim().toLowerCase();
  if (!leftRaw || !rightRaw) {
    return leftRaw === rightRaw;
  }
  const left = resolveCanonicalRepoAlias(leftRaw);
  const right = resolveCanonicalRepoAlias(rightRaw);
  return left === right || left.endsWith(`/${right}`) || right.endsWith(`/${left}`);
}

export interface KpiRepoOption {
  value: string;
  label: string;
}

export function normalizeKpiRepoOptions(
  serverRepos: ReadonlyArray<string> | undefined,
  defaults: ReadonlyArray<KpiRepoOption>,
): ReadonlyArray<KpiRepoOption> {
  if (!serverRepos || serverRepos.length === 0) {
    return defaults;
  }
  const base: KpiRepoOption[] = [{ value: '', label: 'All Repos' }];
  const dynamic = serverRepos.map((r) => {
    const matched = defaults.find((d) => d.value.length > 0 && matchesRepoSlug(r, d.value));
    return { value: r, label: matched ? matched.label : r.split('/').pop() || r };
  });
  return [...base, ...dynamic];
}

export function mergeKpiRepoOptions(
  primaryRepos: ReadonlyArray<string> | undefined,
  secondaryRepos: ReadonlyArray<string> | undefined,
  activeRepo: string | undefined,
  defaults: ReadonlyArray<KpiRepoOption>,
): ReadonlyArray<KpiRepoOption> {
  const merged: string[] = [];
  const hasPrimary = Boolean(primaryRepos?.some((r) => r.trim().length > 0));

  const pushUnique = (repo: string | undefined, upgradeCanonical = false) => {
    const trimmed = repo?.trim();
    if (!trimmed) return;
    const existingIdx = merged.findIndex((existing) => matchesRepoSlug(existing, trimmed));
    if (existingIdx === -1) {
      merged.push(trimmed);
      return;
    }
    const existing = merged[existingIdx];
    if (upgradeCanonical && existing && !existing.includes('/') && trimmed.includes('/')) {
      merged[existingIdx] = trimmed;
    }
  };

  if (hasPrimary) {
    for (const r of primaryRepos ?? []) pushUnique(r);
    for (const r of secondaryRepos ?? []) pushUnique(r);
    pushUnique(activeRepo);
  } else {
    for (const d of defaults) {
      if (d.value.trim().length > 0) {
        pushUnique(d.value);
      }
    }
    for (const r of secondaryRepos ?? []) pushUnique(r, true);
    pushUnique(activeRepo, true);
  }

  return normalizeKpiRepoOptions(merged, defaults);
}

export function mergeUniqueFilterStrings(
  ...lists: ReadonlyArray<ReadonlyArray<string> | string | undefined>
): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const entry of lists) {
    if (!entry) continue;
    const items = typeof entry === 'string' ? [entry] : entry;
    for (const raw of items) {
      const trimmed = raw.trim();
      if (trimmed && !seen.has(trimmed)) {
        seen.add(trimmed);
        out.push(trimmed);
      }
    }
  }
  return out;
}

/**
 * Convert sparkline numeric series (possibly containing nulls) into SVG polyline segments
 * within a 100x24 viewBox. Null gaps break the polyline rather than interpolating zeros.
 */
export function buildSparklineSegments(
  values: ReadonlyArray<number | null>,
  width = 100,
  height = 24,
  padding = 2,
): SparklinePoint[][] {
  const numericValues = values.filter(
    (v): v is number => typeof v === 'number' && Number.isFinite(v),
  );
  if (numericValues.length === 0 || values.length === 0) return [];

  const min = Math.min(...numericValues);
  const max = Math.max(...numericValues);
  const span = max - min;
  const innerW = Math.max(1, width - padding * 2);
  const innerH = Math.max(1, height - padding * 2);
  const denom = Math.max(1, values.length - 1);

  const segments: SparklinePoint[][] = [];
  let current: SparklinePoint[] = [];

  for (let i = 0; i < values.length; i++) {
    const val = values[i];
    if (typeof val !== 'number' || !Number.isFinite(val)) {
      if (current.length > 0) {
        segments.push(current);
        current = [];
      }
      continue;
    }
    const x = values.length === 1 ? width / 2 : padding + (i / denom) * innerW;
    const normalized = span === 0 ? 0.5 : (val - min) / span;
    const y = padding + (1 - normalized) * innerH;
    current.push({ x: Math.round(x * 100) / 100, y: Math.round(y * 100) / 100 });
  }
  if (current.length > 0) {
    segments.push(current);
  }
  return segments;
}

/**
 * Format an ISO timestamp as UTC `Mon D` (e.g. `Nov 26`) or `—` when null/invalid.
 */
export function formatShortMonthDay(isoTimestamp: string | null | undefined): string {
  if (!isoTimestamp) return '—';
  const date = new Date(isoTimestamp);
  if (Number.isNaN(date.getTime())) return '—';
  return date.toLocaleDateString('en-US', {
    month: 'short',
    day: 'numeric',
    timeZone: 'UTC',
  });
}

/**
 * Translate backend `attempts_summary` (e.g. `a1:failed, a2:passed`) into plain English.
 */
export function formatAttemptsSummary(raw: string | null | undefined): string {
  const trimmed = raw?.trim() ?? '';
  if (!trimmed) return '—';

  const parts = trimmed
    .split(',')
    .map((p) => p.trim().toLowerCase())
    .filter(Boolean);

  if (parts.length === 0) return '—';

  const statuses = parts.map((part) => {
    const colonIdx = part.indexOf(':');
    return colonIdx >= 0 ? part.slice(colonIdx + 1).trim() : part;
  });

  if (statuses.length === 1) {
    const only = statuses[0];
    if (only === 'passed') return 'Passed first try';
    if (only === 'failed') return 'Failed (1 attempt)';
    if (only === 'skipped') return 'Skipped';
  }

  const last = statuses[statuses.length - 1];
  const hadFailure = statuses.slice(0, -1).some((s) => s === 'failed');
  if (hadFailure && last === 'passed') {
    return 'Failed, then passed';
  }
  if (statuses.every((s) => s === 'failed')) {
    return statuses.length === 2 ? 'Failed twice' : `Failed all ${statuses.length} attempts`;
  }
  if (statuses.every((s) => s === 'passed')) {
    return 'Passed';
  }
  return statuses.map((s, idx) => `Attempt ${idx + 1}: ${s}`).join(', ');
}

export interface RunOutcomeView {
  outcome: 'passed' | 'flaky' | 'failed' | 'skipped';
  symbol: '✓' | '↻' | '✕' | '–';
  shortLabel: string;
  legendLabel: string;
  squareClass: string;
  pillClass: string;
  gradeStatus: 'on_track' | 'at_risk' | 'off_track' | 'not_applicable';
}

export function classifyRunOutcomeView(outcome: string): RunOutcomeView {
  switch (outcome.trim().toLowerCase()) {
    case 'passed':
      return {
        outcome: 'passed',
        symbol: '✓',
        shortLabel: 'Passed',
        legendLabel: 'Passed',
        squareClass:
          'border border-[var(--kpi-ok-bar)]/40 bg-[var(--kpi-ok-bg)] text-[var(--kpi-ok-fg)]',
        pillClass: 'bg-[var(--kpi-ok-bg)] text-[var(--kpi-ok-fg)]',
        gradeStatus: 'on_track',
      };
    case 'flaky':
      return {
        outcome: 'flaky',
        symbol: '↻',
        shortLabel: 'Flaky',
        legendLabel: 'Flaky (failed, then passed on retry)',
        squareClass:
          'border border-[var(--kpi-rk-bar)]/40 bg-[var(--kpi-rk-bg)] text-[var(--kpi-rk-fg)]',
        pillClass: 'bg-[var(--kpi-rk-bg)] text-[var(--kpi-rk-fg)]',
        gradeStatus: 'at_risk',
      };
    case 'failed':
      return {
        outcome: 'failed',
        symbol: '✕',
        shortLabel: 'Failed',
        legendLabel: 'Failed',
        squareClass:
          'border border-[var(--kpi-of-bar)]/40 bg-[var(--kpi-of-bg)] text-[var(--kpi-of-fg)]',
        pillClass: 'bg-[var(--kpi-of-bg)] text-[var(--kpi-of-fg)]',
        gradeStatus: 'off_track',
      };
    default:
      return {
        outcome: 'skipped',
        symbol: '–',
        shortLabel: 'Skipped',
        legendLabel: 'Skipped',
        squareClass:
          'border border-[var(--kpi-border)] bg-[var(--kpi-na-bg)] text-[var(--kpi-na-fg)]',
        pillClass: 'bg-[var(--kpi-na-bg)] text-[var(--kpi-na-fg)]',
        gradeStatus: 'not_applicable',
      };
  }
}

export interface StateBadgeSpec {
  status: 'on_track' | 'at_risk' | 'off_track' | 'not_applicable' | 'new';
  label: string;
}

export function formatFlakyRowStateBadge(state?: string): StateBadgeSpec {
  switch (state?.trim().toLowerCase()) {
    case 'new':
      return { status: 'new', label: 'New' };
    case 'fixed':
      return { status: 'on_track', label: 'Fixed' };
    case 'ongoing':
    default:
      return { status: 'at_risk', label: 'Still flaky' };
  }
}

export function formatTestStateBadge(state: string, isFlaky?: boolean): StateBadgeSpec {
  switch (state.trim().toLowerCase()) {
    case 'new':
      return { status: 'new', label: isFlaky === false ? 'New' : 'New flaky' };
    case 'fixed':
      return { status: 'on_track', label: 'Fixed' };
    case 'flaky':
    case 'ongoing':
      return { status: 'at_risk', label: 'Flaky' };
    case 'known':
      return { status: 'not_applicable', label: isFlaky ? 'Known flaky' : 'Known' };
    default:
      return isFlaky
        ? { status: 'at_risk', label: 'Flaky' }
        : { status: 'not_applicable', label: state || 'Tracked' };
  }
}

export function buildFlakyWeeklyChartModel(
  weeklySeries: ReadonlyArray<WeeklyTrendPoint> | null | undefined,
  scopeLabel?: string,
): WeeklyChartModel {
  if (!weeklySeries || weeklySeries.length === 0) {
    return { series: [], data: [], valueUnit: 'percent' };
  }
  const hasNonNull = weeklySeries.some(
    (pt) => pt.flaky_test_rate !== null && Number.isFinite(pt.flaky_test_rate),
  );
  if (!hasNonNull) {
    return { series: [], data: [], valueUnit: 'percent' };
  }

  return {
    series: [
      {
        key: 'flaky_test_rate',
        label: scopeLabel || 'Flaky test rate',
        color: 'var(--kpi-chart-desktop)',
      },
    ],
    data: weeklySeries.map((pt) => ({
      label: formatWeeklyBucketLabel(pt.week_start, pt.bucket_label),
      isPartial: pt.is_partial,
      values: { flaky_test_rate: pt.flaky_test_rate },
    })),
    valueUnit: 'percent',
  };
}

export interface FalseRedMixSegment {
  cause: 'flaky_rerun' | 'shared_or_main' | 'pr_specific';
  label: string;
  description: string;
  count: number;
  sharePercent: number;
  widthPercent: number;
  countShareLabel: string;
  reportsHref: string;
  isFalseRedBucket: boolean;
  swatchClass: string;
  barClass: string;
}

export interface FalseRedMixModel {
  total: number;
  ariaLabel: string;
  segments: ReadonlyArray<FalseRedMixSegment>;
}

const DEFAULT_FALSE_RED_CAUSE_META: Record<
  'flaky_rerun' | 'shared_or_main' | 'pr_specific',
  {
    label: string;
    description: string;
    defaultHref: string;
    swatchClass: string;
    barClass: string;
    isFalseRedBucket: boolean;
  }
> = {
  flaky_rerun: {
    label: 'Flaky rerun',
    description: 'Passed on rerun with the same commit',
    defaultHref: '/reports?event=pr&status=failed&cause=flaky_rerun',
    swatchClass: 'bg-[var(--kpi-rk-bar)]',
    barClass: 'bg-[var(--kpi-rk-bar)]',
    isFalseRedBucket: true,
  },
  shared_or_main: {
    label: 'Shared or main issue',
    description: 'Same failure also on main or other PRs',
    defaultHref: '/reports?event=pr&status=failed&cause=shared_or_main',
    swatchClass: 'kpi-bar-striped',
    barClass: 'kpi-bar-striped',
    isFalseRedBucket: false,
  },
  pr_specific: {
    label: 'PR-specific',
    description: 'Only this PR fails: likely a real regression',
    defaultHref: '/reports?event=pr&status=failed&cause=pr_specific',
    swatchClass: 'bg-[var(--kpi-link)]',
    barClass: 'bg-[var(--kpi-link)]',
    isFalseRedBucket: false,
  },
};

export function buildFalseRedMixSegments(
  mix: FalseRedReasonMix,
  attribution: ReadonlyArray<FalseRedAttributionCard>,
): FalseRedMixModel {
  const orderedCauses: ReadonlyArray<'flaky_rerun' | 'shared_or_main' | 'pr_specific'> = [
    'flaky_rerun',
    'shared_or_main',
    'pr_specific',
  ];
  const mixCounts: Record<'flaky_rerun' | 'shared_or_main' | 'pr_specific', number> = {
    flaky_rerun: mix.went_green_on_rerun,
    shared_or_main: mix.failing_elsewhere,
    pr_specific: mix.other,
  };
  const rawTotal = Number.isFinite(mix.total)
    ? mix.total
    : mix.went_green_on_rerun + mix.failing_elsewhere + mix.other;
  const total = Math.max(0, rawTotal);

  const segments: FalseRedMixSegment[] = orderedCauses.map((cause) => {
    const meta = DEFAULT_FALSE_RED_CAUSE_META[cause];
    const card = attribution.find((a) => a.cause === cause);
    const count = card?.count ?? mixCounts[cause];
    const rawShare =
      total <= 0
        ? 0
        : typeof card?.share === 'number' && Number.isFinite(card.share)
          ? card.share
          : Math.round((count / total) * 1000) / 10;
    const widthPercent = total > 0 ? clampBarPercent((count / total) * 100) : 0;

    return {
      cause,
      label: card?.label || meta.label,
      description: card?.description || meta.description,
      count,
      sharePercent: clampBarPercent(rawShare),
      widthPercent,
      countShareLabel: `${count} of ${total} · ${clampBarPercent(rawShare)}%`,
      reportsHref: card?.reports_href || meta.defaultHref,
      isFalseRedBucket: meta.isFalseRedBucket,
      swatchClass: meta.swatchClass,
      barClass: meta.barClass,
    };
  });

  const flakySeg = segments[0];
  const sharedSeg = segments[1];
  const prSeg = segments[2];
  const ariaLabel = `Of ${total} red PR runs: ${flakySeg?.count ?? 0} flaky rerun, ${sharedSeg?.count ?? 0} shared or main issue, ${prSeg?.count ?? 0} PR-specific`;

  return { total, ariaLabel, segments };
}

export interface FlakeRateBarView {
  widthPercent: number;
  barClass: string;
  label: string;
}

export function formatFlakeRateBar(flakeRate: number): FlakeRateBarView {
  const safe = Number.isFinite(flakeRate) ? Math.max(0, flakeRate) : 0;
  const widthPercent = clampBarPercent(safe);
  const barClass = safe >= 25 ? 'bg-[var(--kpi-of-bar)]' : 'bg-[var(--kpi-rk-bar)]';
  const rounded = Math.round(safe);
  const label = Math.abs(safe - rounded) < 0.05 ? `${rounded}%` : `${safe.toFixed(1)}%`;
  return { widthPercent, barClass, label };
}

export interface PaginationRangeView {
  start: number | null;
  end: number | null;
  label: string;
}

/**
 * Row range for a keyset page. Cursors carry no offset, so the start row is only
 * known when the page index is known (navigated from page 1 in this session) or the
 * page is the last one (it ends at `totalCount`). Otherwise show the count without a
 * made-up start.
 */
export function computePaginationRange(
  pageIndex: number | null,
  pageSize: number,
  itemCount: number,
  totalCount: number,
  isLastPage = false,
): PaginationRangeView {
  const safeItems = Number.isFinite(itemCount) ? Math.trunc(itemCount) : 0;
  const safeTotal = Number.isFinite(totalCount) ? Math.trunc(totalCount) : 0;
  if (safeItems <= 0 || safeTotal <= 0) {
    return { start: 0, end: 0, label: 'Showing 0 of 0' };
  }
  const totalLabel = safeTotal.toLocaleString('en-US');
  let rawStart: number;
  if (pageIndex !== null) {
    const safePage = Number.isFinite(pageIndex) ? Math.max(0, Math.trunc(pageIndex)) : 0;
    const safeSize = Number.isFinite(pageSize) ? Math.max(1, Math.trunc(pageSize)) : 25;
    rawStart = safePage * safeSize + 1;
  } else if (isLastPage) {
    rawStart = Math.max(1, safeTotal - safeItems + 1);
  } else {
    return {
      start: null,
      end: null,
      label: `Showing ${safeItems.toLocaleString('en-US')} of ${totalLabel}`,
    };
  }
  const start = Math.min(safeTotal, rawStart);
  const end = Math.max(start, Math.min(safeTotal, start + safeItems - 1));
  return {
    start,
    end,
    label: `Showing ${start.toLocaleString('en-US')}–${end.toLocaleString('en-US')} of ${totalLabel}`,
  };
}

export function formatFalseRedReasonLabel(reason: string): string {
  switch (reason.trim().toLowerCase()) {
    case 'went_green_on_rerun':
    case 'flaky_rerun':
      return 'Flaky rerun';
    case 'failing_elsewhere':
    case 'shared_or_main':
      return 'Shared or main issue';
    case 'other':
    case 'pr_specific':
      return 'PR-specific';
    default:
      return reason || 'Other';
  }
}

export function isSafeHttpUrl(url: string | null | undefined): boolean {
  if (!url) return false;
  try {
    const parsed = new URL(url);
    return parsed.protocol === 'https:' || parsed.protocol === 'http:';
  } catch {
    return false;
  }
}

export function buildJiraIssueSummary(
  test: Pick<TestDetailResponse, 'zephyr_key' | 'full_title'>,
): string {
  const prefix = test.zephyr_key ? `${test.zephyr_key}: ` : '';
  return `[Flaky E2E] ${prefix}${test.full_title}`;
}

function toAbsoluteReportUrl(reportUrl: string): string {
  const trimmed = reportUrl.trim();
  if (!trimmed) return '';
  if (/^https?:\/\//i.test(trimmed)) return trimmed;
  if (
    trimmed.startsWith('/') &&
    typeof window !== 'undefined' &&
    typeof window.location?.origin === 'string' &&
    window.location.origin !== 'null'
  ) {
    return `${window.location.origin}${trimmed}`;
  }
  return trimmed;
}

export function buildJiraTemplateText(
  test: Pick<
    TestDetailResponse,
    'test_id' | 'full_title' | 'file' | 'repository' | 'framework' | 'zephyr_key' | 'summary'
  >,
  howItFails: ReadonlyArray<
    Pick<TestDetailFailureGroup, 'category' | 'short_summary' | 'occurrence_count'>
  >,
  latestReportUrl?: string,
): string {
  const rateText =
    test.summary.flake_rate !== null ? `${formatNumber1dp(test.summary.flake_rate)}%` : 'N/A';
  const runsAffectedLabel = test.summary.runs_affected === 1 ? 'run' : 'runs';
  const commitsLabel = test.summary.total_commits === 1 ? 'commit' : 'commits';
  const lines = [
    `Test: ${test.full_title}`,
    ...(test.zephyr_key ? [`Zephyr: ${test.zephyr_key}`] : []),
    `Repository: ${formatRepoDisplayName(test.repository)} (${test.repository})`,
    `File: ${test.file}`,
    `Framework: ${test.framework}`,
    `Flake rate: ${rateText} (${test.summary.flaky_commits.toLocaleString('en-US')} of ${test.summary.total_commits.toLocaleString('en-US')} ${commitsLabel}, ${test.summary.runs_affected.toLocaleString('en-US')} ${runsAffectedLabel} affected)`,
  ];

  if (howItFails.length > 0) {
    lines.push('', 'Top failure signatures:');
    for (const sig of howItFails.slice(0, 3)) {
      const sigRunsLabel = sig.occurrence_count === 1 ? 'run' : 'runs';
      lines.push(
        `- [${sig.category || 'Failure'}] ${sig.short_summary} (${sig.occurrence_count.toLocaleString('en-US')} ${sigRunsLabel})`,
      );
    }
  }

  const absoluteReportUrl = latestReportUrl ? toAbsoluteReportUrl(latestReportUrl) : '';
  if (absoluteReportUrl) {
    lines.push('', `Latest report: ${absoluteReportUrl}`);
  }
  lines.push(`TSIO Test ID: ${test.test_id}`);
  return lines.join('\n');
}

export function buildJiraCreateUrl(
  test: Pick<
    TestDetailResponse,
    'test_id' | 'full_title' | 'file' | 'repository' | 'framework' | 'zephyr_key' | 'summary'
  >,
  howItFails: ReadonlyArray<
    Pick<TestDetailFailureGroup, 'category' | 'short_summary' | 'occurrence_count'>
  >,
  latestReportUrl?: string,
): string {
  const params = new URLSearchParams();
  params.set('issuetype', '1');
  params.set('summary', buildJiraIssueSummary(test));
  params.set('description', buildJiraTemplateText(test, howItFails, latestReportUrl));
  return `https://mattermost.atlassian.net/secure/CreateIssueDetails!init.jspa?${params.toString()}`;
}

export interface RunHistoryStripItem {
  key: string;
  ariaLabel: string;
  title: string;
  reportUrl: string;
  view: RunOutcomeView;
}

export function buildRunHistoryStripItems(
  runHistory: ReadonlyArray<TestDetailRunPoint>,
): ReadonlyArray<RunHistoryStripItem> {
  const total = runHistory.length;
  return runHistory.map((pt, idx) => {
    const view = classifyRunOutcomeView(pt.outcome);
    const ordinal = idx + 1;
    const prText = pt.gh_pr_number !== null ? ` · PR #${pt.gh_pr_number}` : '';
    const detail = `${view.shortLabel} · ${pt.lane} · ${pt.short_sha}${prText}`;
    return {
      key: `${pt.report_group_id}-${idx}`,
      ariaLabel: `Run ${ordinal} of ${total}: ${detail}`,
      title: `${detail} (${formatShortMonthDay(pt.created_at)})`,
      reportUrl: pt.report_url,
      view,
    };
  });
}

export function formatSharePercent(part: number, total: number): string {
  if (!Number.isFinite(part) || !Number.isFinite(total) || total <= 0 || part <= 0) {
    return '0%';
  }
  const pct = Math.min(100, Math.max(0, Math.round((part / total) * 100)));
  return `${pct}%`;
}

export function formatConfidencePercent(confidence: number | null | undefined): string {
  if (confidence === null || confidence === undefined || !Number.isFinite(confidence)) {
    return 'Unscored';
  }
  const rawPct =
    confidence >= 0 && confidence <= 1 ? Math.round(confidence * 100) : Math.round(confidence);
  const clamped = Math.min(100, Math.max(0, rawPct));
  return `${clamped}%`;
}

/** One display mapping for AI triage verdicts; raw `cleared`/`kept_red` labels included. */
export function formatTriageOutcomeBadge(outcome: string): StateBadgeSpec {
  switch (outcome.trim().toLowerCase()) {
    case 'unblocked':
    case 'cleared':
      return { status: 'on_track', label: 'Unblocked' };
    case 'blocked':
    case 'kept_red':
      return { status: 'off_track', label: 'Blocked' };
    default:
      return { status: 'at_risk', label: outcome.trim() || 'Other' };
  }
}

export const TRIAGE_BOILERPLATE_RE =
  /^real prod failure signature triaged during replay verification\.?$/i;

export function formatAiCostUsd(cost: number | null | undefined): string | null {
  if (typeof cost !== 'number' || !Number.isFinite(cost) || cost < 0) return null;
  if (cost === 0) return '$0.00';
  if (cost < 1) {
    const fixed4 = cost.toFixed(4).replace(/0+$/, '');
    const [whole, frac = ''] = fixed4.split('.');
    return `$${whole}.${frac.padEnd(2, '0')}`;
  }
  return `$${cost.toFixed(2)}`;
}

export function formatTriageReasonLabel(reason: string): string {
  const trimmed = reason.trim();
  if (!trimmed) return 'AI';
  const lower = trimmed.toLowerCase();
  if (lower === 'ai') return 'AI';
  if (lower === 'rules') return 'Rules';
  if (lower === 'rules+ai' || lower === 'rules + ai') return 'Rules + AI';
  if (/^R-\d+$/i.test(trimmed)) return `Rule ${trimmed.toUpperCase()}`;
  return trimmed;
}

export function formatReadableTriageSource(
  rule: string | null | undefined,
  decidedBy: string | null | undefined,
  confidence: number | null | undefined,
): string {
  const trimmedRule = rule?.trim() ?? '';
  const trimmedDecider = decidedBy?.trim() ?? '';
  const deciderLower = trimmedDecider.toLowerCase();
  const parts: string[] = [];
  const formattedRule = trimmedRule
    ? /^R-\d+$/i.test(trimmedRule)
      ? `Rule ${trimmedRule.toUpperCase()}`
      : trimmedRule
    : '';

  if (formattedRule && deciderLower.includes('ai')) {
    parts.push(`${formattedRule} + AI`);
  } else if (formattedRule) {
    parts.push(formattedRule);
  } else if (trimmedDecider) {
    parts.push(formatTriageReasonLabel(trimmedDecider));
  }

  if (typeof confidence === 'number' && Number.isFinite(confidence)) {
    const rawPct =
      confidence >= 0 && confidence <= 1 ? Math.round(confidence * 100) : Math.round(confidence);
    const clamped = Math.min(100, Math.max(0, rawPct));
    parts.push(`${clamped}% confidence`);
  } else {
    parts.push('Unscored');
  }
  return parts.join(' · ');
}

export interface TriageGroupVerdictSummary {
  unblockedCount: number;
  blockedCount: number;
  otherCount: number;
  needsReviewCount: number;
}

export function summarizeTriageGroupVerdicts(
  verdicts: ReadonlyArray<{ outcome: string; needs_review?: boolean }>,
): TriageGroupVerdictSummary {
  let unblockedCount = 0;
  let blockedCount = 0;
  let otherCount = 0;
  let needsReviewCount = 0;

  for (const v of verdicts) {
    const norm = v.outcome.trim().toLowerCase();
    if (norm === 'unblocked') {
      unblockedCount += 1;
    } else if (norm === 'blocked') {
      blockedCount += 1;
    } else {
      otherCount += 1;
    }
    if (v.needs_review) {
      needsReviewCount += 1;
    }
  }

  return { unblockedCount, blockedCount, otherCount, needsReviewCount };
}

export interface TriageConfidenceBucketRow {
  key: 'below_70' | 'mid_70_85' | 'above_85' | 'unscored';
  label: string;
  count: number;
  widthPercent: number;
  shareText: string;
  barClass: string;
}

export interface TriageConfidenceModel {
  total: number;
  rows: ReadonlyArray<TriageConfidenceBucketRow>;
}

export function buildTriageConfidenceModel(dist: TriageConfidenceDist): TriageConfidenceModel {
  const below = Number.isFinite(dist.below_70) ? Math.max(0, dist.below_70) : 0;
  const mid = Number.isFinite(dist.mid_70_85) ? Math.max(0, dist.mid_70_85) : 0;
  const above = Number.isFinite(dist.above_85) ? Math.max(0, dist.above_85) : 0;
  const unscored = Number.isFinite(dist.unscored) ? Math.max(0, dist.unscored) : 0;
  const total = below + mid + above + unscored;

  const pct = (count: number) => (total > 0 ? clampBarPercent((count / total) * 100) : 0);

  const rows: TriageConfidenceBucketRow[] = [
    {
      key: 'below_70',
      label: 'Below 70% (low confidence)',
      count: below,
      widthPercent: pct(below),
      shareText: formatSharePercent(below, total),
      barClass: 'bg-[var(--kpi-rk-bar)]',
    },
    {
      key: 'mid_70_85',
      label: '70–85%',
      count: mid,
      widthPercent: pct(mid),
      shareText: formatSharePercent(mid, total),
      barClass: 'bg-[var(--kpi-link)]',
    },
    {
      key: 'above_85',
      label: '85% and above',
      count: above,
      widthPercent: pct(above),
      shareText: formatSharePercent(above, total),
      barClass: 'bg-[var(--kpi-ok-bar)]',
    },
  ];

  if (unscored > 0) {
    rows.push({
      key: 'unscored',
      label: 'Unscored',
      count: unscored,
      widthPercent: pct(unscored),
      shareText: formatSharePercent(unscored, total),
      barClass: 'bg-[var(--kpi-na-fg)]',
    });
  }

  return { total, rows };
}

export interface StackedBarSeriesSpec {
  key: string;
  label: string;
  color: string;
  pattern?: 'solid' | 'diagonal-stripe';
}

export interface StackedBarDatumSpec {
  label: string;
  isPartial?: boolean;
  values: Record<string, number>;
}

export interface TriageWeeklyBarChartModel {
  series: ReadonlyArray<StackedBarSeriesSpec>;
  data: ReadonlyArray<StackedBarDatumSpec>;
  totalUnblocked: number;
  totalBlocked: number;
  totalOther: number;
  hasOther: boolean;
  hasAnyCounts: boolean;
  ariaLabel: string;
}

export function buildTriageWeeklyBarChartModel(
  weeklyCounts: ReadonlyArray<TriageWeeklyCount> | null | undefined,
): TriageWeeklyBarChartModel {
  const rows = weeklyCounts ?? [];
  let totalUnblocked = 0;
  let totalBlocked = 0;
  let totalOther = 0;

  for (const w of rows) {
    totalUnblocked += Number.isFinite(w.unblocked) ? Math.max(0, w.unblocked) : 0;
    totalBlocked += Number.isFinite(w.blocked) ? Math.max(0, w.blocked) : 0;
    totalOther += Number.isFinite(w.other) ? Math.max(0, w.other) : 0;
  }

  const hasOther = totalOther > 0;
  const hasAnyCounts = totalUnblocked + totalBlocked + totalOther > 0;

  const series: StackedBarSeriesSpec[] = [
    { key: 'unblocked', label: 'Unblocked', color: 'var(--kpi-ok-bar)', pattern: 'solid' },
    {
      key: 'blocked',
      label: 'Blocked',
      color: 'var(--kpi-of-bar)',
      pattern: 'diagonal-stripe',
    },
  ];
  if (hasOther) {
    series.push({ key: 'other', label: 'Other', color: 'var(--kpi-na-fg)', pattern: 'solid' });
  }

  const data: StackedBarDatumSpec[] = rows.map((w) => ({
    label: formatWeeklyBucketLabel(w.week_start, w.bucket_label),
    isPartial: w.is_partial,
    values: {
      unblocked: Number.isFinite(w.unblocked) ? Math.max(0, w.unblocked) : 0,
      blocked: Number.isFinite(w.blocked) ? Math.max(0, w.blocked) : 0,
      ...(hasOther ? { other: Number.isFinite(w.other) ? Math.max(0, w.other) : 0 } : {}),
    },
  }));

  const ariaLabel = hasAnyCounts
    ? `Weekly AI triage verdicts across ${rows.length} weeks: ${totalUnblocked} unblocked, ${totalBlocked} blocked${hasOther ? `, ${totalOther} other` : ''}.`
    : 'No AI triage verdicts recorded in this window.';

  return {
    series,
    data,
    totalUnblocked,
    totalBlocked,
    totalOther,
    hasOther,
    hasAnyCounts,
    ariaLabel,
  };
}

export function sumFailureActiveCount(activeCount: number, resurfacedCount: number): number {
  const safeActive = Number.isFinite(activeCount) ? Math.max(0, activeCount) : 0;
  const safeResurfaced = Number.isFinite(resurfacedCount) ? Math.max(0, resurfacedCount) : 0;
  return safeActive + safeResurfaced;
}

export function formatFailureStateBadge(
  state: 'Active' | 'Quiet' | 'Not enough runs' | 'Resurfaced',
  quietDays?: number | null,
): StateBadgeSpec {
  switch (state) {
    case 'Active':
      return { status: 'off_track', label: 'Active' };
    case 'Resurfaced':
      return { status: 'at_risk', label: 'Resurfaced' };
    case 'Quiet':
      return {
        status: 'on_track',
        label:
          quietDays !== null && quietDays !== undefined && Number.isFinite(quietDays)
            ? `Quiet (${Math.max(0, Math.trunc(quietDays))}d)`
            : 'Quiet',
      };
    case 'Not enough runs':
      return { status: 'not_applicable', label: 'Not enough runs' };
  }
}

export interface FailureTrendBadgeSpec {
  label: string;
  tone: 'new' | 'rising' | 'ok' | 'muted';
  isHighlighted: boolean;
}

export function formatFailureTrendBadge(direction?: string): FailureTrendBadgeSpec {
  switch (direction?.trim().toLowerCase()) {
    case 'new':
      return { label: 'New', tone: 'new', isHighlighted: true };
    case 'rising':
      return { label: 'Rising', tone: 'rising', isHighlighted: true };
    case 'falling':
      return { label: 'Falling', tone: 'ok', isHighlighted: false };
    default:
      return { label: direction?.trim() || 'Steady', tone: 'muted', isHighlighted: false };
  }
}

export function formatAffectedRunPct(
  affectedRunPct: number | null | undefined,
  ratePer1kFallback?: number | null,
  noun = 'runs',
): string {
  if (affectedRunPct !== null && affectedRunPct !== undefined && Number.isFinite(affectedRunPct)) {
    return `${formatNumber1dp(affectedRunPct)}% of ${noun}`;
  }
  if (
    ratePer1kFallback !== null &&
    ratePer1kFallback !== undefined &&
    Number.isFinite(ratePer1kFallback)
  ) {
    return `${formatNumber1dp(ratePer1kFallback / 10)}% of ${noun}`;
  }
  return '—';
}

export interface FailureSparklineModel {
  segments: SparklinePoint[][];
  totalHits: number;
  hasData: boolean;
}

export function buildFailureSparklineModel(
  trend14d?: ReadonlyArray<number>,
): FailureSparklineModel {
  const values = trend14d ?? [];
  if (values.length === 0) {
    return { segments: [], totalHits: 0, hasData: false };
  }
  let totalHits = 0;
  for (const v of values) {
    if (Number.isFinite(v) && v > 0) {
      totalHits += v;
    }
  }
  return {
    segments: buildSparklineSegments(values, 100, 28, 3),
    totalHits,
    hasData: true,
  };
}

export interface FailureDailyTrendChartModel {
  series: ReadonlyArray<ChartSeriesSpec>;
  data: ReadonlyArray<ChartDatumPoint>;
  valueUnit: 'count';
}

export function buildFailureDailyTrendChartModel(
  series: ReadonlyArray<FailureDailyPoint> | null | undefined,
): FailureDailyTrendChartModel {
  const rows = series ?? [];
  if (rows.length === 0) {
    return { series: [], data: [], valueUnit: 'count' };
  }
  return {
    series: [
      {
        key: 'occurrence_count',
        label: 'Occurrences',
        color: 'var(--kpi-chart-web)',
      },
    ],
    data: rows.map((pt) => ({
      label: formatShortMonthDay(pt.date) || pt.date,
      values: {
        occurrence_count: Number.isFinite(pt.occurrence_count) ? pt.occurrence_count : null,
      },
    })),
    valueUnit: 'count',
  };
}

export function shortFrameLocation(topFrame: string | null | undefined): string {
  let s = topFrame?.trim() ?? '';
  if (!s) return '';
  const openIdx = s.lastIndexOf('(');
  const closeIdx = s.lastIndexOf(')');
  if (openIdx >= 0 && closeIdx > openIdx) {
    s = s.slice(openIdx + 1, closeIdx).trim();
  }
  s = s
    .replace(/^at\s+/, '')
    .replace(/\)+$/, '')
    .trim();
  const parts = s.split(/[\\/]/).filter(Boolean);
  if (parts.length <= 2) return s;
  return parts.slice(-2).join('/');
}

export function stripLastLogLines(value: string | null | undefined): string {
  if (!value) {
    return '';
  }
  return value
    .replace(/\s*(?:last\s+log\s+lines\s*:[\s\S]*$)/i, '')
    .trim()
    .replace(/[.;:-]+$/, '')
    .trim();
}

export const KPI_STATUS_BAR_COLORS: Record<GradeResult['status'], string> = {
  on_track: 'bg-[var(--kpi-ok-bar)]',
  at_risk: 'bg-[var(--kpi-rk-bar)]',
  off_track: 'bg-[var(--kpi-of-bar)]',
  not_applicable: 'bg-[var(--kpi-na-fg)]',
};

export const KPI_DIRECTION_TEXT_CLASSES: Record<'ok' | 'of' | 'muted', string> = {
  ok: 'text-[var(--kpi-ok-fg)]',
  of: 'text-[var(--kpi-of-fg)]',
  muted: 'text-[var(--kpi-text-muted)]',
};

export function isDisplayableDirection(label: string | null | undefined): boolean {
  const normalized = label?.trim().toLowerCase() ?? '';
  return normalized.length > 0 && normalized !== 'unknown' && normalized !== 'no data';
}

export function formatGapText(text: string | null | undefined): string {
  if (!text) return '';
  return text.replace(/\b0 tests below limit\b/i, 'at limit');
}

export function shouldShowDistinctApp(repository: string, app?: string | null): boolean {
  const trimmedApp = app?.trim().toLowerCase();
  if (!trimmedApp) return false;
  const repoDisplay = formatRepoDisplayName(repository).trim().toLowerCase();
  const repoName = repository.split('/').pop()?.trim().toLowerCase() ?? '';
  if (trimmedApp === repoDisplay || trimmedApp === repoName) return false;
  if (repoName.includes(trimmedApp) || repoDisplay.includes(trimmedApp)) return false;
  return true;
}

export function formatPlatformLabel(platform: string): string {
  const trimmed = platform.trim();
  switch (trimmed.toLowerCase()) {
    case 'ios':
      return 'iOS';
    case 'android':
      return 'Android';
    case 'macos':
      return 'macOS';
    case 'web':
      return 'Web';
    case 'desktop':
      return 'Desktop';
    case 'linux':
      return 'Linux';
    case 'windows':
      return 'Windows';
    default:
      return trimmed.length > 0 && trimmed === trimmed.toLowerCase()
        ? `${trimmed[0]?.toUpperCase() ?? ''}${trimmed.slice(1)}`
        : trimmed;
  }
}

export function buildKpiScopeParts(
  repo?: string | null,
  platform?: string | null,
  lane?: string | null,
): string[] {
  const parts: string[] = [];
  if (repo) parts.push(formatRepoDisplayName(repo));
  if (platform) {
    const low = platform.toLowerCase();
    parts.push(low === 'ios' ? 'iOS' : low === 'android' ? 'Android' : platform);
  }
  if (lane) parts.push(lane);
  return parts;
}
