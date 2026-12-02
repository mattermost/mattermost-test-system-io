import { Fragment } from 'react';
import { Link } from '@tanstack/react-router';
import { ChevronRight } from 'lucide-react';
import { cn } from '@/lib/utils';

export interface BreadcrumbSegment {
  label: string;
  to?: string;
  search?: Record<string, string | number | undefined>;
}

export interface BreadcrumbsProps {
  items: ReadonlyArray<BreadcrumbSegment>;
  className?: string;
}

export function Breadcrumbs({ items, className }: BreadcrumbsProps) {
  const visibleItems = items.filter((item) => item.label.trim().toLowerCase() !== 'kpis');
  if (visibleItems.length === 0) return null;

  return (
    <nav
      aria-label="Breadcrumb"
      className={cn('min-w-0 max-w-full text-sm text-[var(--kpi-text-muted)]', className)}
    >
      <ol className="flex min-w-0 max-w-full flex-wrap items-center gap-1.5">
        {visibleItems.map((item, idx) => {
          const isLast = idx === visibleItems.length - 1;
          return (
            <Fragment key={`${item.label}-${idx}`}>
              {idx > 0 && (
                <li aria-hidden="true" className="inline-flex shrink-0 items-center">
                  <ChevronRight className="h-3.5 w-3.5 text-[var(--kpi-text-muted)]" />
                </li>
              )}
              <li className="inline-flex min-w-0 max-w-full items-center">
                {item.to ? (
                  <Link
                    to={item.to}
                    search={item.search}
                    activeOptions={{ exact: true }}
                    className="min-w-0 max-w-full rounded px-0.5 font-medium text-[var(--kpi-link)] [overflow-wrap:anywhere] hover:underline"
                  >
                    {item.label}
                  </Link>
                ) : (
                  <span
                    aria-current={isLast ? 'page' : undefined}
                    className={cn(
                      'min-w-0 max-w-full [overflow-wrap:anywhere]',
                      isLast
                        ? 'font-semibold text-[var(--kpi-text-primary)]'
                        : 'text-[var(--kpi-text-secondary)]',
                    )}
                  >
                    {item.label}
                  </span>
                )}
              </li>
            </Fragment>
          );
        })}
      </ol>
    </nav>
  );
}
