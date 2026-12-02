import * as React from 'react';
import { Bar, BarChart, CartesianGrid, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts';
import type { StackedBarDatumSpec, StackedBarSeriesSpec } from '@/lib/kpi_bar';

export interface BarChartInnerProps {
  ariaLabel: string;
  series: ReadonlyArray<StackedBarSeriesSpec>;
  data: ReadonlyArray<StackedBarDatumSpec>;
  stacked?: boolean;
  height?: number;
  valueLabel?: string;
}

export default function BarChartInner({
  ariaLabel,
  series,
  data,
  stacked = true,
  height = 240,
  valueLabel = '',
}: BarChartInnerProps) {
  const rawId = React.useId();
  const safeIdPrefix = rawId.replace(/[^a-zA-Z0-9_-]/g, '');

  const chartRows = data.map((d) => {
    const row: Record<string, string | number> = {
      label: d.label,
    };
    for (const s of series) {
      row[s.key] = d.values[s.key] ?? 0;
    }
    return row;
  });

  return (
    <div style={{ width: '100%', height }}>
      <ResponsiveContainer width="100%" height="100%">
        <BarChart
          data={chartRows}
          accessibilityLayer
          aria-label={ariaLabel}
          margin={{ top: 10, right: 16, left: 0, bottom: 4 }}
        >
          <defs>
            {series.map((s) => {
              if (s.pattern !== 'diagonal-stripe') return null;
              const patternId = `${safeIdPrefix}-stripe-${s.key}`;
              return (
                <pattern
                  key={patternId}
                  id={patternId}
                  width="6"
                  height="6"
                  patternTransform="rotate(45 0 0)"
                  patternUnits="userSpaceOnUse"
                >
                  <rect width="6" height="6" fill={s.color} />
                  <line
                    x1="0"
                    y1="0"
                    x2="0"
                    y2="6"
                    stroke="rgba(17, 24, 39, 0.45)"
                    strokeWidth="2.5"
                  />
                </pattern>
              );
            })}
          </defs>
          <CartesianGrid stroke="var(--kpi-chart-grid)" strokeDasharray="3 3" vertical={false} />
          <XAxis
            dataKey="label"
            stroke="var(--kpi-chart-axis)"
            tick={{ fill: 'var(--kpi-chart-axis)', fontSize: 12 }}
            tickLine={false}
          />
          <YAxis
            allowDecimals={false}
            stroke="var(--kpi-chart-axis)"
            tick={{ fill: 'var(--kpi-chart-axis)', fontSize: 12 }}
            tickLine={false}
            width={40}
          />
          <Tooltip
            contentStyle={{
              backgroundColor: 'var(--kpi-bg-card)',
              borderColor: 'var(--kpi-border)',
              color: 'var(--kpi-text-primary)',
              borderRadius: '8px',
              fontSize: '12px',
            }}
            formatter={(value, name) => {
              const label = typeof name === 'string' ? name : '';
              if (typeof value === 'number') {
                return [valueLabel ? `${value} ${valueLabel}` : String(value), label];
              }
              return ['—', label];
            }}
          />
          {series.map((s) => {
            const fill =
              s.pattern === 'diagonal-stripe' ? `url(#${safeIdPrefix}-stripe-${s.key})` : s.color;
            return (
              <Bar
                key={s.key}
                dataKey={s.key}
                name={s.label}
                stackId={stacked ? 'stack' : undefined}
                fill={fill}
                radius={stacked ? undefined : [4, 4, 0, 0]}
              />
            );
          })}
        </BarChart>
      </ResponsiveContainer>
    </div>
  );
}
