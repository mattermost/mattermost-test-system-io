import { formatUtcHhMm, formatWindowLabel } from '@/lib/kpi_bar';
import { cn } from '@/lib/utils';

export type DataFreshnessUnit =
  | 'runs'
  | 'tests'
  | 'test results'
  | 'verdicts'
  | 'patterns'
  | 'occurrences';

const SINGULAR_UNIT: Record<DataFreshnessUnit, string> = {
  runs: 'run',
  tests: 'test',
  'test results': 'test result',
  verdicts: 'verdict',
  patterns: 'pattern',
  occurrences: 'occurrence',
};

export interface DataFreshnessProps {
  computedAt: string | null | undefined;
  sampleSize?: number;
  sampleUnit?: DataFreshnessUnit;
  windowValue?: string;
  emptyLabel?: string;
  extraText?: string;
  className?: string;
}

export function DataFreshness({
  computedAt,
  sampleSize,
  sampleUnit = 'runs',
  windowValue = '30d',
  emptyLabel,
  extraText,
  className,
}: DataFreshnessProps) {
  const timeLabel = formatUtcHhMm(computedAt);
  const windowLabel = formatWindowLabel(windowValue);

  if (!timeLabel || sampleSize === 0) {
    // Once computed, an empty sample means nothing in this window, not "no data at all".
    const emptyText =
      emptyLabel ?? (timeLabel ? `No ${sampleUnit} in the ${windowLabel}` : 'No data yet');
    const showWindowSuffix = emptyLabel !== undefined || !timeLabel;
    return (
      <p
        data-testid="data-freshness"
        className={cn('kpi-tabular min-h-4 text-xs text-[var(--kpi-text-muted)]', className)}
      >
        {timeLabel ? `Data as of ${timeLabel} · ` : ''}
        {emptyText}
        {showWindowSuffix ? ` · ${windowLabel}` : ''}
      </p>
    );
  }

  const unitLabel = sampleSize === 1 ? SINGULAR_UNIT[sampleUnit] : sampleUnit;
  const parts: string[] = [`Data as of ${timeLabel}`];
  if (typeof sampleSize === 'number') {
    parts.push(`${sampleSize.toLocaleString('en-US')} ${unitLabel}`);
  }
  if (windowLabel) {
    parts.push(windowLabel);
  }
  if (extraText) {
    parts.push(extraText);
  }

  return (
    <p
      data-testid="data-freshness"
      className={cn('kpi-tabular min-h-4 text-xs text-[var(--kpi-text-muted)]', className)}
    >
      {parts.join(' · ')}
    </p>
  );
}
