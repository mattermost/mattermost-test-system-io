import { fireEvent, screen, waitFor } from '@testing-library/react';
import { beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { CommandMenu } from '@/components/kpi/command_menu';
import { renderWithTestRouter } from '@/test_utils/router';

const useKpiSearchMock = vi.fn();

vi.mock('@/services/kpi', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/services/kpi')>();
  return {
    ...actual,
    useKpiSearch: (...args: unknown[]) => useKpiSearchMock(...args),
  };
});

describe('CommandMenu', () => {
  // CommandMenu loads the dialog with React.lazy. A cold first import (module transform)
  // can take seconds under a loaded `make ci`, which the findBy timeout below would then
  // measure instead of the dialog render. Load the chunk up front; React.lazy's own
  // import() then resolves from the module cache.
  beforeAll(async () => {
    await import('@/components/kpi/command_menu_dialog');
  });

  beforeEach(() => {
    useKpiSearchMock.mockReset();
    useKpiSearchMock.mockReturnValue({ data: undefined, isFetching: false, isError: false });
  });

  it('opens on Cmd+K, queries /api/v1/kpi/search, and navigates on item select', async () => {
    useKpiSearchMock.mockReturnValue({
      isFetching: false,
      isError: false,
      data: {
        computed_at: '2026-12-01T10:00:00Z',
        query: 'login',
        limit: 5,
        notices: [],
        pages: [{ title: 'Flaky tests', description: 'Track flaky specs', href: '/kpi/flaky' }],
        repos: [
          {
            repository: 'mattermost/mattermost',
            display_name: 'mattermost',
            href: '/kpi?repo=mattermost',
          },
        ],
        lanes: [],
        tests: [
          {
            test_id: '11111111-1111-1111-1111-111111111111',
            full_title: 'Auth login works',
            file: 'e2e/login.spec.ts',
            repository: 'mattermost/mattermost',
            zephyr_key: null,
            href: '/kpi/tests/11111111-1111-1111-1111-111111111111',
          },
        ],
        failure_signatures: [],
      },
    });

    const { router } = await renderWithTestRouter(<CommandMenu />, {
      initialEntry: '/',
      routePath: '/',
    });
    const navigateSpy = vi.spyOn(router, 'navigate');

    fireEvent.keyDown(window, { key: 'k', metaKey: true });

    const input = await screen.findByPlaceholderText(/Search KPIs, repos, lanes/i, undefined, {
      timeout: 3000,
    });
    fireEvent.change(input, { target: { value: 'login' } });

    await waitFor(() => {
      expect(screen.getByText('Auth login works')).toBeInTheDocument();
    });

    fireEvent.click(screen.getByText('Auth login works'));
    expect(navigateSpy).toHaveBeenCalledWith(
      expect.objectContaining({
        to: '/kpi/tests/11111111-1111-1111-1111-111111111111',
      }),
    );
  });

  it('M2: a KPI result keeps the window; only section pages keep the repo scope', async () => {
    useKpiSearchMock.mockReturnValue({
      isFetching: false,
      isError: false,
      data: {
        computed_at: '2026-12-01T10:00:00Z',
        query: 'login',
        limit: 5,
        notices: [],
        pages: [],
        repos: [],
        lanes: [],
        tests: [
          {
            test_id: '11111111-1111-1111-1111-111111111111',
            full_title: 'Auth login works',
            file: 'e2e/login.spec.ts',
            // Search is global: this test is outside the repo the user is scoped to.
            repository: 'mattermost/mattermost-mobile',
            zephyr_key: null,
            href: '/kpi/tests/11111111-1111-1111-1111-111111111111',
          },
        ],
        failure_signatures: [],
      },
    });
    const { router } = await renderWithTestRouter(<CommandMenu />, {
      initialEntry: '/kpi?window=90d&repo=mattermost',
      routePath: '/kpi',
    });
    const navigateSpy = vi.spyOn(router, 'navigate').mockResolvedValue(undefined);
    const openMenu = () => {
      fireEvent.keyDown(window, { key: 'k', metaKey: true });
      return screen.findByPlaceholderText(/Search KPIs, repos, lanes/i, undefined, {
        timeout: 3000,
      });
    };
    fireEvent.change(await openMenu(), { target: { value: 'login' } });
    await waitFor(() => expect(screen.getByText('Auth login works')).toBeInTheDocument());
    fireEvent.click(screen.getByText('Auth login works'));
    expect(navigateSpy).toHaveBeenLastCalledWith(
      expect.objectContaining({
        to: '/kpi/tests/11111111-1111-1111-1111-111111111111',
        search: { window: '90d' },
      }),
    );

    await openMenu();
    fireEvent.click(await screen.findByText('Flaky tests'));
    expect(navigateSpy).toHaveBeenLastCalledWith(
      expect.objectContaining({ to: '/kpi/flaky', search: { window: '90d', repo: 'mattermost' } }),
    );
  });
});
