import {
  createRootRoute,
  createRoute,
  createRouter,
  lazyRouteComponent,
  Link,
  Outlet,
  redirect,
  useParams,
  useRouterState,
  type RouterHistory,
} from '@tanstack/react-router';
import { HomePage } from '@/pages/home_page';
import { ReportPathRouter } from '@/pages/report_path_router';
import { FilteredReportsPage } from '@/pages/filtered_reports_page';
import { CommitReportsPage } from '@/pages/commit_reports_page';
import { ReportDetailPage } from '@/pages/report_detail_page';
import { KpiLayout } from '@/pages/kpi/kpi_layout';
import { ThemeProvider } from '@/contexts/theme_context';
import { HtmlViewEnabledContext, useHtmlViewEnabled } from '@/contexts/html_view_context';
import { useClientConfig } from '@/services/api';
import { ThemeToggle } from '@/components/theme_toggle';
import { ConnectionStatus } from '@/components/connection_status';
import { LoginButton } from '@/components/login_button';
import { Footer } from '@/components/footer';
import { CommandMenu } from '@/components/kpi/command_menu';
import { Toaster } from '@/components/ui/sonner';
import {
  failuresSearchSchema,
  falseRedSearchSchema,
  flakySearchSchema,
  kpiBaseSearchSchema,
  overviewSearchSchema,
  parsePlainSearch,
  parseSearchWithNotices,
  pickPersistentKpiFilters,
  reportsSearchSchema,
  stringifyPlainSearch,
  triageSearchSchema,
} from '@/schemas/search_params';
import { cn } from '@/lib/utils';

const SHA_RE = /^[0-9a-f]{7,40}$/i;

function RepoOrShaResolver() {
  const { param } = useParams({ strict: false }) as { param?: string };
  if (param && SHA_RE.test(param)) {
    return <CommitReportsPage sha={param} />;
  }
  return <FilteredReportsPage repo={param} />;
}

export function PrimaryNav() {
  const htmlViewEnabled = useHtmlViewEnabled();
  const pathname = useRouterState({
    select: (state) => state.location.pathname,
  });
  const isKpiActive = pathname === '/kpi' || pathname.startsWith('/kpi/');
  const isReportsActive = !isKpiActive;

  return (
    <nav className="flex items-center gap-1" aria-label="Primary">
      <Link
        to="/reports"
        aria-current={isReportsActive ? 'page' : undefined}
        className={cn(
          'inline-flex min-h-8 items-center rounded-md px-2.5 py-1 text-sm font-medium transition-colors',
          isReportsActive
            ? 'bg-[var(--kpi-nav-active-bg)] text-[var(--kpi-nav-active-fg)] font-semibold'
            : 'text-[var(--kpi-text-muted)] hover:bg-[var(--kpi-bg-subtle)] hover:text-[var(--kpi-text-primary)]',
        )}
      >
        Reports
      </Link>
      {htmlViewEnabled && (
        <Link
          to="/kpi"
          aria-current={isKpiActive ? 'page' : undefined}
          className={cn(
            'inline-flex min-h-8 items-center rounded-md px-2.5 py-1 text-sm font-medium transition-colors',
            isKpiActive
              ? 'bg-[var(--kpi-nav-active-bg)] text-[var(--kpi-nav-active-fg)] font-semibold'
              : 'text-[var(--kpi-text-muted)] hover:bg-[var(--kpi-bg-subtle)] hover:text-[var(--kpi-text-primary)]',
          )}
        >
          KPIs
        </Link>
      )}
    </nav>
  );
}

function AppShell() {
  const { data: clientConfig } = useClientConfig();
  const htmlViewEnabled = clientConfig?.html_view_enabled === true;

  return (
    <HtmlViewEnabledContext.Provider value={htmlViewEnabled}>
      <ThemeProvider>
        <div className="flex min-h-screen flex-col bg-[var(--kpi-bg-page)] text-[var(--kpi-text-primary)]">
          <a
            href="#main-content"
            className="visually-hidden fixed left-3 top-3 z-50 rounded-md bg-[var(--kpi-repo-active-bg)] px-3 py-2 text-sm font-medium text-[var(--kpi-repo-active-fg)] shadow-lg"
          >
            Skip to main content
          </a>
          <header className="border-b border-[var(--kpi-border)] bg-[var(--kpi-bg-card)]">
            <div className="mx-auto max-w-7xl px-4 sm:px-6 lg:px-8">
              <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 py-3 sm:py-4">
                <span className="min-w-0 flex-1 text-lg font-semibold text-[var(--kpi-text-primary)] sm:flex-initial sm:text-xl">
                  <Link to="/" className="block truncate hover:opacity-80">
                    Mattermost Test System IO
                  </Link>
                </span>
                <div className="order-3 w-full sm:order-none sm:mr-auto sm:w-auto">
                  <PrimaryNav />
                </div>
                <div className="flex shrink-0 items-center gap-2 sm:gap-3">
                  <CommandMenu />
                  <ConnectionStatus />
                  <LoginButton />
                  <ThemeToggle />
                </div>
              </div>
            </div>
          </header>
          <main
            id="main-content"
            tabIndex={-1}
            className="mx-auto w-full max-w-7xl flex-1 px-4 py-6 sm:px-6 lg:px-8"
          >
            <Outlet />
          </main>
          <Footer />
        </div>
        <Toaster />
      </ThemeProvider>
    </HtmlViewEnabledContext.Provider>
  );
}

function NotFoundView() {
  return (
    <div className="rounded-xl border border-[var(--kpi-border)] bg-[var(--kpi-bg-card)] p-8 text-center">
      <h1 className="text-lg font-semibold text-[var(--kpi-text-primary)]">Page not found</h1>
      <p className="mt-1 text-sm text-[var(--kpi-text-muted)]">
        The requested report or KPI route does not exist.
      </p>
      <Link
        to="/reports"
        className="mt-4 inline-block text-sm font-medium text-[var(--kpi-link)] hover:underline"
      >
        Back to reports
      </Link>
    </div>
  );
}

const rootRoute = createRootRoute({
  component: AppShell,
  notFoundComponent: NotFoundView,
});

const indexRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/',
  validateSearch: (raw) => parseSearchWithNotices(raw, reportsSearchSchema).search,
  component: HomePage,
});

const reportsIndexRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/reports',
  validateSearch: (raw) => parseSearchWithNotices(raw, reportsSearchSchema).search,
  component: HomePage,
});

const reportByIdRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/reports/r/$id',
  component: ReportDetailPage,
});

const reportByGroupIdRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/reports/g/$id',
  component: ReportDetailPage,
});

const commitReportsRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/reports/c/$sha',
  component: CommitReportsPage,
});

const reportSplatRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/reports/$repo/$',
  component: ReportPathRouter,
});

const reportParamRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/reports/$param',
  component: RepoOrShaResolver,
});

const kpiLayoutRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/kpi',
  validateSearch: (raw) => parseSearchWithNotices(raw, kpiBaseSearchSchema).search,
  component: KpiLayout,
});

const kpiOverviewRoute = createRoute({
  getParentRoute: () => kpiLayoutRoute,
  path: '/',
  validateSearch: (raw) => parseSearchWithNotices(raw, overviewSearchSchema).search,
  component: lazyRouteComponent(() => import('@/pages/kpi/kpi_overview_page')),
});

const kpiMainPassRoute = createRoute({
  getParentRoute: () => kpiLayoutRoute,
  path: '/main-pass',
  component: lazyRouteComponent(
    () => import('@/pages/kpi/kpi_metric_detail_page'),
    'KpiMainPassPage',
  ),
});

const kpiFirstTryRoute = createRoute({
  getParentRoute: () => kpiLayoutRoute,
  path: '/first-try',
  component: lazyRouteComponent(
    () => import('@/pages/kpi/kpi_metric_detail_page'),
    'KpiFirstTryPage',
  ),
});

const kpiRunTimeRoute = createRoute({
  getParentRoute: () => kpiLayoutRoute,
  path: '/run-time',
  component: lazyRouteComponent(
    () => import('@/pages/kpi/kpi_metric_detail_page'),
    'KpiRunTimePage',
  ),
});

const kpiFalseRedRoute = createRoute({
  getParentRoute: () => kpiLayoutRoute,
  path: '/false-red',
  validateSearch: (raw) => parseSearchWithNotices(raw, falseRedSearchSchema).search,
  component: lazyRouteComponent(() => import('@/pages/kpi/kpi_false_red_page')),
});

const kpiFlakyRoute = createRoute({
  getParentRoute: () => kpiLayoutRoute,
  path: '/flaky',
  validateSearch: (raw) => parseSearchWithNotices(raw, flakySearchSchema).search,
  component: lazyRouteComponent(() => import('@/pages/kpi/kpi_flaky_page')),
});

const kpiTestDetailRoute = createRoute({
  getParentRoute: () => kpiLayoutRoute,
  path: '/tests/$id',
  component: lazyRouteComponent(() => import('@/pages/kpi/kpi_test_detail_page')),
});

const kpiTriageRoute = createRoute({
  getParentRoute: () => kpiLayoutRoute,
  path: '/triage',
  validateSearch: (raw) => parseSearchWithNotices(raw, triageSearchSchema).search,
  component: lazyRouteComponent(() => import('@/pages/kpi/kpi_triage_page')),
});

const kpiTriageDetailRoute = createRoute({
  getParentRoute: () => kpiLayoutRoute,
  path: '/triage/$id',
  component: lazyRouteComponent(() => import('@/pages/kpi/kpi_triage_detail_page')),
});

const kpiFailuresRoute = createRoute({
  getParentRoute: () => kpiLayoutRoute,
  path: '/failures',
  validateSearch: (raw) => parseSearchWithNotices(raw, failuresSearchSchema).search,
  component: lazyRouteComponent(() => import('@/pages/kpi/kpi_failures_page')),
});

const kpiFailureDetailRoute = createRoute({
  getParentRoute: () => kpiLayoutRoute,
  path: '/failures/$id',
  component: lazyRouteComponent(() => import('@/pages/kpi/kpi_failure_detail_page')),
});

const kpiPrsRedirectRoute = createRoute({
  getParentRoute: () => kpiLayoutRoute,
  path: '/prs',
  beforeLoad: ({ search }) => {
    const persistent = pickPersistentKpiFilters(search);
    throw redirect({
      to: '/kpi/false-red',
      search: { ...persistent, from: 'prs' },
      replace: true,
    });
  },
});

export const routeTree = rootRoute.addChildren([
  indexRoute,
  reportsIndexRoute,
  reportByIdRoute,
  reportByGroupIdRoute,
  commitReportsRoute,
  reportSplatRoute,
  reportParamRoute,
  kpiLayoutRoute.addChildren([
    kpiOverviewRoute,
    kpiMainPassRoute,
    kpiFirstTryRoute,
    kpiRunTimeRoute,
    kpiFalseRedRoute,
    kpiFlakyRoute,
    kpiTestDetailRoute,
    kpiTriageRoute,
    kpiTriageDetailRoute,
    kpiFailuresRoute,
    kpiFailureDetailRoute,
    kpiPrsRedirectRoute,
  ]),
]);

export function createAppRouter(history?: RouterHistory) {
  return createRouter({
    routeTree,
    history,
    scrollRestoration: true,
    parseSearch: parsePlainSearch,
    stringifySearch: stringifyPlainSearch,
    defaultNotFoundComponent: NotFoundView,
  });
}

declare module '@tanstack/react-router' {
  interface Register {
    router: ReturnType<typeof createAppRouter>;
  }
}
