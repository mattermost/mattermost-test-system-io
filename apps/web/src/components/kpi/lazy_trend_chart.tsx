import * as React from 'react';
import type { TrendChartDatum, TrendChartSeries } from '@/components/kpi/trend_chart_inner';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Skeleton } from '@/components/ui/skeleton';
import { formatTrendValue } from '@/lib/kpi_bar';
import { cn } from '@/lib/utils';

const TrendChartInner = React.lazy(() => import('./trend_chart_inner'));

export interface LazyTrendChartProps {
  title: string;
  subtitle?: string;
  ariaLabel: string;
  series: ReadonlyArray<TrendChartSeries>;
  data: ReadonlyArray<TrendChartDatum>;
  targetValue?: number;
  targetLabel?: string;
  valueUnit?: 'percent' | 'ms' | 'count';
  height?: number;
  tableCaption: string;
  formatValue?: (val: number) => string;
  className?: string;
}

export function LazyTrendChart({
  title,
  subtitle,
  ariaLabel,
  series,
  data,
  targetValue,
  targetLabel,
  valueUnit = 'percent',
  height = 240,
  tableCaption,
  formatValue,
  className,
}: LazyTrendChartProps) {
  const hasPartial = data.some((d) => d.isPartial);

  return (
    <Card className={cn('overflow-hidden', className)}>
      <CardHeader>
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div>
            <CardTitle>{title}</CardTitle>
            {subtitle && <CardDescription>{subtitle}</CardDescription>}
          </div>

          {/* Non-color legend: color + line style (solid/dashed/dotted) */}
          <ul className="flex flex-wrap items-center gap-3 text-xs text-[var(--kpi-text-secondary)]">
            {series.map((s) => (
              <li key={s.key} className="inline-flex items-center gap-1.5">
                <svg width="22" height="6" viewBox="0 0 22 6" aria-hidden="true">
                  <line
                    x1="0"
                    y1="3"
                    x2="22"
                    y2="3"
                    stroke={s.color}
                    strokeWidth="2.5"
                    strokeDasharray={s.strokeDasharray}
                  />
                </svg>
                <span>{s.label}</span>
              </li>
            ))}
            {typeof targetValue === 'number' && (
              <li className="inline-flex items-center gap-1.5">
                <svg width="22" height="6" viewBox="0 0 22 6" aria-hidden="true">
                  <line
                    x1="0"
                    y1="3"
                    x2="22"
                    y2="3"
                    stroke="var(--kpi-chart-target)"
                    strokeWidth="2"
                    strokeDasharray="4 4"
                  />
                </svg>
                <span>{targetLabel ?? 'Target'}</span>
              </li>
            )}
          </ul>
        </div>
      </CardHeader>

      <CardContent className="space-y-3">
        {data.length === 0 ? (
          <div
            style={{ height }}
            className="flex items-center justify-center rounded-lg border border-dashed border-[var(--kpi-border)] text-sm text-[var(--kpi-text-muted)]"
          >
            No weekly trend data in this window.
          </div>
        ) : (
          <figure aria-label={ariaLabel} style={{ minHeight: height }}>
            <figcaption className="visually-hidden">{ariaLabel}</figcaption>
            <React.Suspense fallback={<Skeleton className="w-full" style={{ height }} />}>
              <TrendChartInner
                ariaLabel={ariaLabel}
                series={series}
                data={data}
                targetValue={targetValue}
                targetLabel={targetLabel}
                valueUnit={valueUnit}
                height={height}
                formatValue={formatValue}
              />
            </React.Suspense>
          </figure>
        )}

        {hasPartial && (
          <p className="text-xs text-[var(--kpi-text-muted)]">
            {valueUnit === 'percent'
              ? 'Empty weeks appear as gaps rather than 0%.'
              : 'Empty weeks appear as gaps.'}
          </p>
        )}

        {data.length > 0 && (
          <details className="rounded-lg border border-[var(--kpi-divider)] bg-[var(--kpi-bg-inset)] px-3 py-2 text-xs">
            <summary className="cursor-pointer font-medium text-[var(--kpi-link)] select-none">
              View as table
            </summary>
            <div
              tabIndex={0}
              role="region"
              aria-label={tableCaption}
              className="mt-2 overflow-x-auto"
            >
              <table className="kpi-tabular w-full border-collapse text-left text-xs">
                <caption className="visually-hidden">{tableCaption}</caption>
                <thead>
                  <tr className="border-b border-[var(--kpi-divider)] text-[var(--kpi-text-muted)]">
                    <th scope="col" className="py-1.5 pr-4 font-semibold">
                      Period
                    </th>
                    {series.map((s) => (
                      <th key={s.key} scope="col" className="py-1.5 pr-4 font-semibold">
                        {s.label}
                      </th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {data.map((row, idx) => (
                    <tr
                      key={`${row.label}-${idx}`}
                      className="border-b border-[var(--kpi-divider)] last:border-0"
                    >
                      <th
                        scope="row"
                        className="py-1.5 pr-4 font-medium text-[var(--kpi-text-primary)] whitespace-nowrap"
                      >
                        {row.label}
                      </th>
                      {series.map((s) => {
                        const raw = row.values[s.key];
                        const formatted =
                          raw !== null && raw !== undefined && formatValue
                            ? formatValue(raw)
                            : formatTrendValue(raw, valueUnit);
                        return (
                          <td key={s.key} className="py-1.5 pr-4 text-[var(--kpi-text-secondary)]">
                            {formatted}
                          </td>
                        );
                      })}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </details>
        )}
      </CardContent>
    </Card>
  );
}
