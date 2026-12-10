import * as React from 'react';
import {
  flexRender,
  getCoreRowModel,
  getSortedRowModel,
  useReactTable,
  type ColumnDef,
  type SortingState,
} from '@tanstack/react-table';
import { ArrowDown, ArrowUp, ArrowUpDown } from 'lucide-react';
import { cn } from '@/lib/utils';

// Empty state height for paginated list tables: switching a tab or filter from an empty
// result to a full page then grows below the fold instead of shoving the pagination bar
// and footer down inside the viewport (CLS).
export const LIST_EMPTY_RESERVED_HEIGHT = 'flex min-h-96 items-center justify-center';

export interface KpiDataTableProps<TData> {
  data: ReadonlyArray<TData>;
  columns: ColumnDef<TData, unknown>[];
  caption: string;
  initialSorting?: SortingState;
  emptyMessage?: string;
  emptyClassName?: string;
  className?: string;
  getRowClassName?: (row: TData) => string | undefined;
  rowTestId?: string;
}

export function KpiDataTable<TData>({
  data,
  columns,
  caption,
  initialSorting = [],
  emptyMessage = 'No rows in this window.',
  emptyClassName,
  className,
  getRowClassName,
  rowTestId,
}: KpiDataTableProps<TData>) {
  const captionId = React.useId();
  const [sorting, setSorting] = React.useState<SortingState>(initialSorting);
  const stableData = React.useMemo(() => [...data], [data]);

  const table = useReactTable({
    data: stableData,
    columns,
    state: { sorting },
    onSortingChange: setSorting,
    getCoreRowModel: getCoreRowModel(),
    getSortedRowModel: getSortedRowModel(),
  });

  const hasSortableColumns = table.getAllLeafColumns().some((col) => col.getCanSort());

  const activeSort = sorting[0];
  const sortAnnouncement = React.useMemo(() => {
    if (!hasSortableColumns || !activeSort) return '';
    const col = table.getColumn(activeSort.id);
    const headerDef = col?.columnDef.header;
    const headerLabel = typeof headerDef === 'string' ? headerDef : activeSort.id;
    return `Sorted by ${headerLabel}, ${activeSort.desc ? 'descending' : 'ascending'}.`;
  }, [activeSort, hasSortableColumns, table]);

  if (stableData.length === 0) {
    return (
      <div
        className={cn(
          'rounded-lg border border-dashed border-[var(--kpi-border)] px-4 py-6 text-center text-sm text-[var(--kpi-text-muted)]',
          emptyClassName,
        )}
      >
        {emptyMessage}
      </div>
    );
  }

  return (
    <div className={cn('relative space-y-1.5', className)}>
      {hasSortableColumns && (
        <div role="status" aria-live="polite" className="visually-hidden">
          {sortAnnouncement}
        </div>
      )}
      <div
        tabIndex={0}
        role="region"
        aria-labelledby={captionId}
        className="kpi-scroll-shadow-x relative overflow-x-auto rounded-lg"
      >
        <table className="kpi-tabular w-full border-collapse text-left text-sm">
          <caption id={captionId} className="visually-hidden">
            {caption}
          </caption>
          <thead>
            {table.getHeaderGroups().map((headerGroup) => (
              <tr
                key={headerGroup.id}
                className="border-b border-[var(--kpi-border)] text-[11px] font-semibold tracking-wider text-[var(--kpi-text-muted)] uppercase"
              >
                {headerGroup.headers.map((header) => {
                  const canSort = header.column.getCanSort();
                  const sortDir = header.column.getIsSorted();
                  const ariaSort =
                    sortDir === 'asc' ? 'ascending' : sortDir === 'desc' ? 'descending' : undefined;

                  return (
                    <th
                      key={header.id}
                      scope="col"
                      aria-sort={ariaSort}
                      className="px-3 py-2.5 whitespace-nowrap"
                    >
                      {header.isPlaceholder ? null : canSort ? (
                        <button
                          type="button"
                          onClick={header.column.getToggleSortingHandler()}
                          className="inline-flex cursor-pointer items-center gap-1 font-semibold text-inherit uppercase hover:text-[var(--kpi-text-primary)]"
                        >
                          <span>
                            {flexRender(header.column.columnDef.header, header.getContext())}
                          </span>
                          {sortDir === 'asc' ? (
                            <ArrowUp className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
                          ) : sortDir === 'desc' ? (
                            <ArrowDown className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
                          ) : (
                            <ArrowUpDown
                              className="h-3.5 w-3.5 shrink-0 opacity-60"
                              aria-hidden="true"
                            />
                          )}
                        </button>
                      ) : (
                        flexRender(header.column.columnDef.header, header.getContext())
                      )}
                    </th>
                  );
                })}
              </tr>
            ))}
          </thead>
          <tbody>
            {table.getRowModel().rows.map((row) => (
              <tr
                key={row.id}
                data-testid={rowTestId}
                className={cn(
                  'border-b border-[var(--kpi-divider)] align-top last:border-0 hover:bg-[var(--kpi-bg-hover)]/40',
                  getRowClassName?.(row.original),
                )}
              >
                {row.getVisibleCells().map((cell) => (
                  <td key={cell.id} className="px-3 py-3 text-[var(--kpi-text-primary)]">
                    {flexRender(cell.column.columnDef.cell, cell.getContext())}
                  </td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}
