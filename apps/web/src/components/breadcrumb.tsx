import { ChevronRight } from 'lucide-react';
import { Link } from '@tanstack/react-router';
import { splitPathAndSearch } from '@/lib/report_urls';

export interface BreadcrumbItem {
  label: string;
  to?: string;
}

export function Breadcrumb({ items }: { items: BreadcrumbItem[] }) {
  return (
    <nav
      aria-label="Breadcrumb"
      className="flex flex-wrap items-center gap-1 text-sm text-gray-500 dark:text-gray-400"
    >
      {items.map((item, i) => {
        const isLast = i === items.length - 1;
        const parsed = item.to ? splitPathAndSearch(item.to) : null;
        return (
          <span key={i} className="flex items-center gap-1">
            {i > 0 && <ChevronRight className="h-3 w-3" aria-hidden="true" />}
            {parsed ? (
              <Link
                to={parsed.pathname}
                search={parsed.search}
                className="text-blue-600 hover:underline dark:text-blue-400"
              >
                {item.label}
              </Link>
            ) : (
              <span
                aria-current={isLast ? 'page' : undefined}
                className="font-medium text-gray-700 dark:text-gray-300"
              >
                {item.label}
              </span>
            )}
          </span>
        );
      })}
    </nav>
  );
}
