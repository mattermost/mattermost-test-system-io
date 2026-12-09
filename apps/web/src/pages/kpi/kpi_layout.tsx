import * as React from 'react';
import { Link, Outlet, useNavigate, useRouterState } from '@tanstack/react-router';
import {
  getKpiSearchSchemaForPath,
  parseSearchWithNotices,
  pickPersistentKpiFilters,
  searchStrToRecord,
  type KpiBaseSearch,
  type KpiWindow,
  type OverviewSearch,
} from '@/schemas/search_params';
import { useUrlFallbackNotices } from '@/hooks/use_url_fallback_notices';
import { NoticeBanner } from '@/components/kpi/notice_banner';
import { Skeleton } from '@/components/ui/skeleton';
import { cn } from '@/lib/utils';

export const KpiLayoutContext = React.createContext(false);

const LAYOUT_DEFAULT_WINDOWS: ReadonlyArray<KpiWindow> = ['7d', '30d', '90d', '6m'];
const ENTITY_DETAIL_PATH_RE = /^\/kpi\/(?:tests|failures|triage)\/[^/]+/;

function isEntityDetailPath(pathname: string): boolean {
  return ENTITY_DETAIL_PATH_RE.test(pathname);
}

function useSanitizedKpiSearch() {
  const location = useRouterState({
    select: (s) => ({ pathname: s.location.pathname, searchStr: s.location.searchStr }),
  });
  const activeSearchSchema = getKpiSearchSchemaForPath(location.pathname);
  const sanitizedSearch = React.useMemo(
    () =>
      parseSearchWithNotices(searchStrToRecord(location.searchStr), activeSearchSchema)
        .search as KpiBaseSearch,
    [activeSearchSchema, location.searchStr],
  );
  return { location, activeSearchSchema, sanitizedSearch };
}

const KPI_SUBNAV_ITEMS = [
  { label: 'Overview', to: '/kpi', matchExact: true },
  { label: 'Flaky tests', to: '/kpi/flaky', matchPrefix: '/kpi/tests' },
  { label: 'Failure patterns', to: '/kpi/failures', matchPrefix: '/kpi/failures' },
  { label: 'AI triage', to: '/kpi/triage', matchPrefix: '/kpi/triage' },
] as const;

export function KpiPageSkeleton() {
  return (
    <div className="space-y-4" aria-busy="true" aria-label="Loading KPI page">
      <Skeleton className="h-6 w-56" />
      <Skeleton className="h-12 w-full" />
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3">
        <Skeleton className="h-44 w-full" />
        <Skeleton className="h-44 w-full" />
        <Skeleton className="h-44 w-full" />
      </div>
    </div>
  );
}

export function KpiLayout() {
  const { location, activeSearchSchema, sanitizedSearch } = useSanitizedKpiSearch();
  const { updateFilters } = useKpiFilterNavigation();
  const pathname = location.pathname;
  const fallbackNotices = useUrlFallbackNotices(activeSearchSchema);
  const persistentFilters = pickPersistentKpiFilters(sanitizedSearch);
  const showTimeWindow = !isEntityDetailPath(pathname);
  const activeWindow: KpiWindow = sanitizedSearch.window ?? '30d';
  const windowsList: ReadonlyArray<KpiWindow> =
    activeWindow === '14d' ? ['7d', '14d', '30d', '90d', '6m'] : LAYOUT_DEFAULT_WINDOWS;

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--kpi-border)] pb-2.5">
        <nav
          aria-label="KPI sections"
          className="kpi-scroll-fade-x flex min-w-0 items-center gap-1 overflow-x-auto"
        >
          {KPI_SUBNAV_ITEMS.map((item) => {
            const isOverview = item.to === '/kpi';
            const isActive = isOverview
              ? pathname === '/kpi' ||
                pathname === '/kpi/' ||
                pathname === '/kpi/main-pass' ||
                pathname === '/kpi/first-try' ||
                pathname === '/kpi/run-time' ||
                pathname === '/kpi/false-red'
              : pathname === item.to ||
                ('matchPrefix' in item && pathname.startsWith(item.matchPrefix));

            return (
              <Link
                key={item.to}
                to={item.to}
                search={persistentFilters}
                aria-current={isActive ? 'page' : undefined}
                className={cn(
                  'inline-flex min-h-8 shrink-0 items-center rounded-md px-3 py-1.5 text-sm font-medium transition-colors',
                  isActive
                    ? 'bg-[var(--kpi-nav-active-bg)] text-[var(--kpi-nav-active-fg)] font-semibold'
                    : 'text-[var(--kpi-text-muted)] hover:bg-[var(--kpi-bg-subtle)] hover:text-[var(--kpi-text-primary)]',
                )}
              >
                {item.label}
              </Link>
            );
          })}
        </nav>

        {showTimeWindow && (
          <div
            role="group"
            aria-label="Time window"
            className="inline-flex shrink-0 items-center gap-1 rounded-lg bg-[var(--kpi-bg-subtle)] p-1"
          >
            {windowsList.map((w) => {
              const isSelected = activeWindow === w;
              return (
                <button
                  key={w}
                  type="button"
                  aria-pressed={isSelected}
                  onClick={() => updateFilters({ window: w })}
                  className={cn(
                    'kpi-tabular min-h-8 cursor-pointer rounded-md px-2.5 py-1 text-xs font-medium transition-colors',
                    isSelected
                      ? 'bg-[var(--kpi-seg-active-bg)] text-[var(--kpi-seg-active-fg)] font-semibold shadow-xs'
                      : 'text-[var(--kpi-text-muted)] hover:text-[var(--kpi-text-primary)]',
                  )}
                >
                  {w}
                </button>
              );
            })}
          </div>
        )}
      </div>

      {fallbackNotices.length > 0 && <NoticeBanner notices={fallbackNotices} variant="warning" />}

      <KpiLayoutContext.Provider value={true}>
        <React.Suspense fallback={<KpiPageSkeleton />}>
          <Outlet />
        </React.Suspense>
      </KpiLayoutContext.Provider>
    </div>
  );
}

export type KpiListPath = '/kpi/flaky' | '/kpi/failures' | '/kpi/triage';
type KpiListSearch = Record<string, string | number | undefined>;

declare module '@tanstack/history' {
  interface HistoryState {
    kpiListFrom?: { pathname: KpiListPath; search: KpiListSearch };
  }
}

/**
 * History state for a list -> detail link. It records the list's full search (tab,
 * sort, query, page) so the detail page's back links return to that exact view.
 * History state survives a reload; a shared detail URL has none and falls back.
 */
export function kpiListOrigin(pathname: KpiListPath, search: KpiListSearch) {
  return { kpiListFrom: { pathname, search } };
}

/** Search for a detail page's link back to `listPath`: the originating list view, if any. */
export function useKpiListBackSearch(
  listPath: KpiListPath,
  fallback: KpiBaseSearch,
): KpiListSearch {
  const from = useRouterState({ select: (s) => s.location.state.kpiListFrom });
  return from?.pathname === listPath ? from.search : fallback;
}

export type KpiFilterPatch = Partial<Omit<OverviewSearch, 'sort'>> &
  Record<string, string | number | undefined>;

export function useKpiFilterNavigation() {
  const navigate = useNavigate();
  const { location, sanitizedSearch } = useSanitizedKpiSearch();

  const updateFilters = React.useCallback(
    (patch: KpiFilterPatch) => {
      const schema = getKpiSearchSchemaForPath(location.pathname);
      void navigate({
        to: '.',
        search: ((prev: Record<string, unknown>) => {
          const sanitizedPrev = parseSearchWithNotices(prev, schema).search;
          const merged: Record<string, unknown> = {
            ...sanitizedPrev,
            ...patch,
            cursor: undefined,
          };
          return parseSearchWithNotices(merged, schema).search;
        }) as never,
        replace: true,
        resetScroll: false,
      });
    },
    [location.pathname, navigate],
  );

  const setCursor = React.useCallback(
    (nextCursor: string | undefined) => {
      const schema = getKpiSearchSchemaForPath(location.pathname);
      void navigate({
        to: '.',
        search: ((prev: Record<string, unknown>) => {
          const sanitizedPrev = parseSearchWithNotices(prev, schema).search;
          const merged: Record<string, unknown> = {
            ...sanitizedPrev,
            cursor: nextCursor,
          };
          return parseSearchWithNotices(merged, schema).search;
        }) as never,
        replace: false,
        resetScroll: false,
      });
    },
    [location.pathname, navigate],
  );

  return { search: sanitizedSearch, updateFilters, setCursor };
}
