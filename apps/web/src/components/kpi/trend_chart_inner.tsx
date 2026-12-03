import {
  CartesianGrid,
  Line,
  LineChart,
  ReferenceLine,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from 'recharts';
import { formatTrendValue } from '@/lib/kpi_bar';

export interface TrendChartSeries {
  key: string;
  label: string;
  color: string;
  strokeDasharray?: string;
}

export interface TrendChartDatum {
  label: string;
  isPartial?: boolean;
  values: Record<string, number | null>;
}

export interface TrendChartInnerProps {
  ariaLabel: string;
  series: ReadonlyArray<TrendChartSeries>;
  data: ReadonlyArray<TrendChartDatum>;
  targetValue?: number;
  targetLabel?: string;
  valueUnit?: 'percent' | 'ms' | 'count';
  height?: number;
  formatValue?: (val: number) => string;
}

const NICE_PERCENT_STEPS = [0.5, 1, 2, 5, 10, 20, 25] as const;

export function computeNicePercentAxis(
  values: ReadonlyArray<number>,
): { domain: [number, number]; ticks: number[] } | undefined {
  let rawMax = 0;
  for (const v of values) {
    if (Number.isFinite(v) && v > rawMax) rawMax = v;
  }
  if (rawMax <= 0) return undefined;

  // Target ~4–5 evenly spaced intervals above 0.
  const minStep = rawMax / 5;
  const step = NICE_PERCENT_STEPS.find((s) => s >= minStep) ?? 25;
  const maxTick = Math.min(100, Math.ceil(rawMax / step) * step);
  const ticks: number[] = [];
  for (let t = 0; t <= maxTick + 1e-9; t += step) {
    ticks.push(Math.round(t * 100) / 100);
  }
  const top = ticks[ticks.length - 1] ?? maxTick;
  return { domain: [0, top], ticks };
}

export default function TrendChartInner({
  ariaLabel,
  series,
  data,
  targetValue,
  targetLabel,
  valueUnit = 'percent',
  height = 240,
  formatValue,
}: TrendChartInnerProps) {
  const formatter = formatValue ?? ((v: number) => formatTrendValue(v, valueUnit));

  const numericValues: number[] = [];
  const chartRows = data.map((d) => {
    const row: Record<string, string | number | null> = {
      label: d.label,
    };
    for (const s of series) {
      const val = d.values[s.key] ?? null;
      row[s.key] = val;
      if (typeof val === 'number') numericValues.push(val);
    }
    return row;
  });
  if (typeof targetValue === 'number' && Number.isFinite(targetValue) && targetValue > 0) {
    numericValues.push(targetValue);
  }
  const percentAxis = valueUnit === 'percent' ? computeNicePercentAxis(numericValues) : undefined;

  return (
    <div style={{ width: '100%', height }}>
      <ResponsiveContainer width="100%" height="100%">
        <LineChart
          data={chartRows}
          accessibilityLayer
          aria-label={ariaLabel}
          margin={{ top: 10, right: 16, left: 0, bottom: 4 }}
        >
          <CartesianGrid stroke="var(--kpi-chart-grid)" strokeDasharray="3 3" vertical={false} />
          <XAxis
            dataKey="label"
            stroke="var(--kpi-chart-axis)"
            tick={{ fill: 'var(--kpi-chart-axis)', fontSize: 12 }}
            tickLine={false}
          />
          <YAxis
            stroke="var(--kpi-chart-axis)"
            tick={{ fill: 'var(--kpi-chart-axis)', fontSize: 12 }}
            tickLine={false}
            domain={percentAxis?.domain}
            ticks={percentAxis?.ticks}
            tickFormatter={(v: number) => formatter(v)}
            width={48}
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
              const seriesName = typeof name === 'string' ? name : '';
              if (typeof value === 'number') return [formatter(value), seriesName];
              return ['—', seriesName];
            }}
          />
          {typeof targetValue === 'number' && (
            <ReferenceLine
              y={targetValue}
              stroke="var(--kpi-chart-target)"
              strokeDasharray="6 6"
              strokeWidth={2}
              label={
                targetLabel
                  ? {
                      value: targetLabel,
                      position: 'insideTopRight',
                      fill: 'var(--kpi-chart-target)',
                      fontSize: 11,
                    }
                  : undefined
              }
            />
          )}
          {series.map((s) => (
            <Line
              key={s.key}
              type="monotone"
              dataKey={s.key}
              name={s.label}
              stroke={s.color}
              strokeWidth={2.5}
              strokeDasharray={s.strokeDasharray}
              connectNulls={false}
              isAnimationActive={false}
              dot={{ r: 3 }}
              activeDot={{ r: 5 }}
            />
          ))}
        </LineChart>
      </ResponsiveContainer>
    </div>
  );
}
