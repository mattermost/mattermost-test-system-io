import { cn } from '@/lib/utils';

export interface LaneListProps {
  lanes: ReadonlyArray<string>;
  max?: number;
  className?: string;
}

/**
 * Bounded lane list for table cells: at most `max` lines, one lane per line; overflow
 * sits behind a native <details> disclosure so the full list stays reachable by
 * keyboard and screen readers without stretching the row.
 */
export function LaneList({ lanes, max = 2, className }: LaneListProps) {
  if (lanes.length === 0) {
    return <span className={className}>—</span>;
  }
  // Never more than `max` lines: when lanes overflow, the last line is the disclosure.
  const shownCount = lanes.length > max ? Math.max(0, max - 1) : lanes.length;
  const shown = lanes.slice(0, shownCount);
  const hidden = lanes.slice(shownCount);
  return (
    <div className={cn('space-y-0.5', className)}>
      <ul className="space-y-0.5">
        {shown.map((lane) => (
          <li key={lane} className="whitespace-nowrap">
            {lane}
          </li>
        ))}
      </ul>
      {hidden.length > 0 && (
        <details>
          <summary className="cursor-pointer whitespace-nowrap text-[var(--kpi-link)] hover:underline">
            +{hidden.length} more<span className="visually-hidden"> lanes</span>
          </summary>
          <ul className="mt-0.5 space-y-0.5">
            {hidden.map((lane) => (
              <li key={lane} className="whitespace-nowrap">
                {lane}
              </li>
            ))}
          </ul>
        </details>
      )}
    </div>
  );
}
