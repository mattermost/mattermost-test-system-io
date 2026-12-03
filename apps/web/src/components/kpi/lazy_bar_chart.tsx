import * as React from 'react';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Skeleton } from '@/components/ui/skeleton';
import type { StackedBarDatumSpec, StackedBarSeriesSpec } from '@/lib/kpi_bar';
import { cn } from '@/lib/utils';

const BarChartInner = React.lazy(() => import('./bar_chart_inner'));

export interface LazyBarChartProps {
  title: string;
  subtitle?: string;
  ariaLabel: string;
  series: ReadonlyArray<StackedBarSeriesSpec>;
  data: ReadonlyArray<StackedBarDatumSpec>;
  stacked?: boolean;
  height?: number;
  tableCaption: string;
  emptyMessage?: string;
  footnote?: string;
  className?: string;
}

export function LazyBarChart({
  title,
  subtitle,
  ariaLabel,
  series,
  data,
  stacked = true,
  height = 240,
  tableCaption,
  emptyMessage = 'No data in this window.',
  footnote,
  className,
}: LazyBarChartProps) {
  const legendId = React.useId().replace(/[^a-zA-Z0-9_-]/g, '');

  return (
    <Card className={cn('overflow-hidden', className)}>
      <CardHeader>
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div>
            <CardTitle>{title}</CardTitle>
            {subtitle && <CardDescription>{subtitle}</CardDescription>}
          </div>

          {/* Non-color legend: color + distinct pattern swatch (solid vs diagonal stripes) */}
          <ul className="flex flex-wrap items-center gap-3 text-xs text-[var(--kpi-text-secondary)]">
            {series.map((s) => {
              const patternId = `${legendId}-legend-${s.key}`;
              return (
                <li key={s.key} className="inline-flex items-center gap-1.5">
                  <svg width="14" height="14" viewBox="0 0 14 14" aria-hidden="true">
                    {s.pattern === 'diagonal-stripe' ? (
                      <>
                        <defs>
                          <pattern
                            id={patternId}
                            width="5"
                            height="5"
                            patternTransform="rotate(45 0 0)"
                            patternUnits="userSpaceOnUse"
                          >
                            <rect width="5" height="5" fill={s.color} />
                            <line
                              x1="0"
                              y1="0"
                              x2="0"
                              y2="5"
                              stroke="rgba(17, 24, 39, 0.45)"
                              strokeWidth="2"
                            />
                          </pattern>
                        </defs>
                        <rect width="14" height="14" rx="3" fill={`url(#${patternId})`} />
                      </>
                    ) : (
                      <rect width="14" height="14" rx="3" fill={s.color} />
                    )}
                  </svg>
                  <span>{s.label}</span>
                </li>
              );
            })}
          </ul>
        </div>
      </CardHeader>

      <CardContent className="space-y-3">
        {data.length === 0 ? (
          <div
            style={{ height }}
            className="flex items-center justify-center rounded-lg border border-dashed border-[var(--kpi-border)] text-sm text-[var(--kpi-text-muted)]"
          >
            {emptyMessage}
          </div>
        ) : (
          <figure aria-label={ariaLabel} style={{ minHeight: height }}>
            <figcaption className="visually-hidden">{ariaLabel}</figcaption>
            <React.Suspense fallback={<Skeleton className="w-full" style={{ height }} />}>
              <BarChartInner
                ariaLabel={ariaLabel}
                series={series}
                data={data}
                stacked={stacked}
                height={height}
              />
            </React.Suspense>
          </figure>
        )}

        {footnote && <p className="text-xs text-[var(--kpi-text-muted)]">{footnote}</p>}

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
                        className="py-1.5 pr-4 font-medium whitespace-nowrap text-[var(--kpi-text-primary)]"
                      >
                        {row.label}
                      </th>
                      {series.map((s) => (
                        <td key={s.key} className="py-1.5 pr-4 text-[var(--kpi-text-secondary)]">
                          {row.values[s.key] ?? 0}
                        </td>
                      ))}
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
