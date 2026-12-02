import type * as React from 'react';
import { render } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  Outlet,
  RouterProvider,
} from '@tanstack/react-router';
import { createAppRouter } from '@/router';
import { parsePlainSearch, stringifyPlainSearch } from '@/schemas/search_params';

export function createTestQueryClient() {
  return new QueryClient({
    defaultOptions: {
      queries: {
        retry: false,
      },
    },
  });
}

export interface RenderWithTestRouterOptions {
  initialEntry?: string;
  routePath?: string;
  queryClient?: QueryClient;
  validateSearch?: (raw: Record<string, unknown>) => Record<string, unknown>;
}

/**
 * Render an isolated UI snippet or page inside a single-route TanStack MemoryRouter.
 * Awaits `router.load()` so initial matched route UI is synchronously present after mount.
 */
export async function renderWithTestRouter(
  element: React.ReactNode,
  options: RenderWithTestRouterOptions = {},
) {
  const {
    initialEntry = '/',
    routePath = '/',
    queryClient = createTestQueryClient(),
    validateSearch,
  } = options;

  const rootRoute = createRootRoute({
    component: () => <Outlet />,
  });

  const targetRoute = createRoute({
    getParentRoute: () => rootRoute,
    path: routePath,
    validateSearch,
    component: () => <>{element}</>,
  });

  const routeTree = rootRoute.addChildren([targetRoute]);
  const history = createMemoryHistory({ initialEntries: [initialEntry] });
  const router = createRouter({
    routeTree,
    history,
    parseSearch: parsePlainSearch,
    stringifySearch: stringifyPlainSearch,
  });

  await router.load();

  const result = render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router as never} />
    </QueryClientProvider>,
  );

  return { ...result, router, queryClient };
}

/**
 * Render the full production routeTree at a given initial URL using memory history.
 */
export async function renderFullAppAt(
  initialEntry: string,
  queryClient: QueryClient = createTestQueryClient(),
) {
  const history = createMemoryHistory({ initialEntries: [initialEntry] });
  const router = createAppRouter(history);
  await router.load();

  const result = render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );

  return { ...result, router, queryClient };
}
