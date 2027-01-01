import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { AuthProvider } from '@/contexts/auth_context';
import { LoginButton } from '@/components/login_button';
import { API_URL } from '@/services/api';

vi.mock('@/services/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/services/api')>();
  return {
    ...actual,
    useClientConfig: () => ({ data: { github_oauth_enabled: true } }),
  };
});

const USER = { id: 'u1', username: 'octo', display_name: 'Octo Cat', avatar_url: '' };
const ALERT = /sign out failed/i;

function stubFetch(handler: (url: string, init?: RequestInit) => Promise<Response>) {
  const fetchMock = vi.fn(handler);
  vi.stubGlobal('fetch', fetchMock);
  return fetchMock;
}

function stubLogout(logout: () => Promise<Response>) {
  stubFetch((url) => {
    if (url.endsWith('/auth/logout')) return logout();
    return Promise.resolve(new Response(JSON.stringify({ user: USER }), { status: 200 }));
  });
}

function renderApp() {
  render(
    <AuthProvider>
      <LoginButton />
    </AuthProvider>,
  );
}

async function renderSignedIn() {
  renderApp();
  const button = await screen.findByRole('button', { name: 'Sign out' });
  fireEvent.click(button);
  return button;
}

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe('logout failure handling', () => {
  it('keeps the user signed in and alerts when the server returns 500', async () => {
    stubLogout(() => Promise.resolve(new Response('', { status: 500 })));
    await renderSignedIn();
    expect(await screen.findByRole('alert')).toHaveTextContent(ALERT);
    expect(screen.getByText('Octo Cat')).toBeTruthy();
    expect(screen.queryByRole('button', { name: /sign in/i })).toBeNull();
  });

  it('keeps the user signed in and alerts on a network error', async () => {
    stubLogout(() => Promise.reject(new TypeError('network down')));
    await renderSignedIn();
    expect(await screen.findByRole('alert')).toHaveTextContent(ALERT);
    expect(screen.getByText('Octo Cat')).toBeTruthy();
  });

  it('clears the alert when a retry succeeds', async () => {
    let fail = true;
    stubLogout(() =>
      Promise.resolve(
        fail ? new Response('', { status: 500 }) : new Response(null, { status: 204 }),
      ),
    );
    const button = await renderSignedIn();
    await screen.findByText(ALERT);
    fail = false;
    fireEvent.click(button);
    await waitFor(() => expect(screen.queryByText('Octo Cat')).toBeNull());
    expect(screen.queryByText(ALERT)).toBeNull();
  });

  it('signs the user out on 204', async () => {
    stubLogout(() => Promise.resolve(new Response(null, { status: 204 })));
    await renderSignedIn();
    expect(await screen.findByRole('button', { name: /sign in/i })).toBeTruthy();
    expect(screen.queryByText('Octo Cat')).toBeNull();
    expect(screen.queryByText(ALERT)).toBeNull();
  });
});

describe('overlapping logouts', () => {
  const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200 });

  async function startOverlap() {
    let resolveMe!: (response: Response) => void;
    let resolveSecondLogout!: (response: Response) => void;
    const reconcile = new Promise<Response>((resolve) => (resolveMe = resolve));
    const secondLogout = new Promise<Response>((resolve) => (resolveSecondLogout = resolve));
    let meCalls = 0;
    let logoutCalls = 0;
    stubFetch((url) => {
      if (url.endsWith('/auth/logout')) {
        logoutCalls += 1;
        return logoutCalls === 1
          ? Promise.resolve(new Response('', { status: 500 }))
          : secondLogout;
      }
      meCalls += 1;
      return meCalls === 1 ? Promise.resolve(json({ user: USER })) : reconcile;
    });
    const button = await renderSignedIn();
    await waitFor(() => expect(meCalls).toBe(2));
    fireEvent.click(button);
    return {
      resolveReconcile: (user: typeof USER | null) => act(async () => resolveMe(json({ user }))),
      resolveLogout: () =>
        act(async () => resolveSecondLogout(new Response(null, { status: 204 }))),
    };
  }

  it.each([
    ['a user', USER],
    ['no user', null],
  ])('ignores a late reconciliation returning %s', async (_name, lateUser) => {
    const { resolveReconcile, resolveLogout } = await startOverlap();
    await resolveLogout();
    await resolveReconcile(lateUser);
    expect(screen.queryByText('Octo Cat')).toBeNull();
    expect(screen.queryByRole('alert')).toBeNull();
    expect(screen.getByRole('button', { name: 'Sign in' })).toBeInTheDocument();
  });

  it('clears an earlier failure when the overlapping logout succeeds', async () => {
    const { resolveReconcile, resolveLogout } = await startOverlap();
    await resolveReconcile(USER);
    expect(screen.getByRole('alert')).toHaveTextContent(ALERT);
    await resolveLogout();
    expect(screen.queryByText('Octo Cat')).toBeNull();
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it.each([
    {
      name: 'stays signed out',
      newest: () => json({ user: null }),
      older: USER,
      shown: 0,
      alert: /sign out incomplete/i,
    },
    {
      name: 'keeps the current user when the newest fails',
      newest: () => new Response('', { status: 500 }),
      older: null,
      shown: 1,
      alert: ALERT,
    },
  ])('ignores an older reconciliation: $name', async ({ newest, older, shown, alert }) => {
    const reconciles: ((response: Response) => void)[] = [];
    let meCalls = 0;
    stubFetch((url) => {
      if (url.endsWith('/auth/logout')) return Promise.resolve(new Response('', { status: 500 }));
      meCalls += 1;
      if (meCalls === 1) return Promise.resolve(json({ user: USER }));
      return new Promise<Response>((resolve) => reconciles.push(resolve));
    });
    const button = await renderSignedIn();
    await waitFor(() => expect(reconciles).toHaveLength(1));
    fireEvent.click(button);
    await waitFor(() => expect(reconciles).toHaveLength(2));

    await act(async () => reconciles[1]!(newest()));
    expect(screen.queryAllByText('Octo Cat')).toHaveLength(shown);
    await act(async () => reconciles[0]!(json({ user: older })));
    expect(screen.queryAllByText('Octo Cat')).toHaveLength(shown);
    expect(screen.getByRole('alert')).toHaveTextContent(alert);
  });
});

describe('refresh racing another tab', () => {
  it.each([
    { name: 'polls after 409 until a user appears', status: 409, userOnCall: 3, meCalls: 3 },
    { name: 'gives up after bounded 409 attempts', status: 409, userOnCall: 0, meCalls: 5 },
    { name: 'does not poll after a successful refresh', status: 204, userOnCall: 0, meCalls: 2 },
    { name: 'does not poll after a rejected refresh', status: 401, userOnCall: 0, meCalls: 1 },
  ])('$name', async ({ status, userOnCall, meCalls }) => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    let me = 0;
    let refreshes = 0;
    stubFetch((url) => {
      if (url.endsWith('/auth/refresh')) {
        refreshes += 1;
        return Promise.resolve(new Response(null, { status }));
      }
      me += 1;
      const user = me === userOnCall ? USER : null;
      return Promise.resolve(
        new Response(JSON.stringify({ user, can_refresh: !user }), { status: 200 }),
      );
    });
    renderApp();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(5000);
    });
    expect(me).toBe(meCalls);
    expect(refreshes).toBe(1);
    expect(screen.queryAllByText('Octo Cat')).toHaveLength(userOnCall ? 1 : 0);
    expect(screen.queryAllByRole('button', { name: 'Sign in' })).toHaveLength(userOnCall ? 0 : 1);
  });

  it('stays signed in when refresh returns 409 and the retried /auth/me succeeds', async () => {
    let meCalls = 0;
    const calls: string[] = [];
    stubFetch((url, init) => {
      calls.push(`${init?.method ?? 'GET'} ${url}`);
      if (url.endsWith('/auth/refresh')) {
        return Promise.resolve(new Response('{"code":"CONFLICT"}', { status: 409 }));
      }
      meCalls += 1;
      // First call: session cookie stale, refresh cookie present (server sets can_refresh).
      const body =
        meCalls === 1 ? { user: null, can_refresh: true } : { user: USER, can_refresh: false };
      return Promise.resolve(new Response(JSON.stringify(body), { status: 200 }));
    });
    renderApp();
    expect(await screen.findByText('Octo Cat')).toBeTruthy();
    expect(calls).toEqual([
      `GET ${API_URL}/auth/me`,
      `POST ${API_URL}/auth/refresh`,
      `GET ${API_URL}/auth/me`,
    ]);
  });

  it('skips /auth/refresh when /auth/me reports can_refresh: false', async () => {
    const fetchMock = stubFetch(() =>
      Promise.resolve(
        new Response(JSON.stringify({ user: null, can_refresh: false }), { status: 200 }),
      ),
    );
    renderApp();
    expect(await screen.findByText(/Sign in/i)).toBeTruthy();
    expect(fetchMock.mock.calls.some(([u]) => u.endsWith('/auth/refresh'))).toBe(false);
  });

  it('reconciles local user state without calling /auth/refresh when /auth/logout partially fails', async () => {
    const calls: string[] = [];
    let logoutAttempt = 0;
    stubFetch((url, init) => {
      calls.push(`${init?.method ?? 'GET'} ${url}`);
      if (url.endsWith('/auth/me')) {
        // Initial mount returns signed-in user; post-logout reconciliation shows session cookie cleared.
        const isInitial = calls.filter((c) => c.endsWith('/auth/me')).length === 1;
        const body = isInitial
          ? { user: USER, can_refresh: false }
          : { user: null, can_refresh: true };
        return Promise.resolve(new Response(JSON.stringify(body), { status: 200 }));
      }
      if (url.endsWith('/auth/logout')) {
        logoutAttempt += 1;
        if (logoutAttempt === 1) {
          return Promise.resolve(new Response('server error', { status: 500 }));
        }
        return Promise.resolve(new Response(null, { status: 204 }));
      }
      return Promise.resolve(new Response(null, { status: 500 }));
    });

    renderApp();

    const signOutBtn = await screen.findByLabelText('Sign out');
    fireEvent.click(signOutBtn);

    const retryBtn = await screen.findByRole('button', { name: 'Retry sign out' });
    expect(screen.getByText(/Sign in/i)).toBeTruthy();
    expect(calls.some((c) => c.endsWith('/auth/refresh'))).toBe(false);

    fireEvent.click(retryBtn);
    await waitFor(() => {
      expect(screen.queryByRole('button', { name: 'Retry sign out' })).toBeNull();
    });
    expect(calls).toEqual([
      `GET ${API_URL}/auth/me`,
      `POST ${API_URL}/auth/logout`,
      `GET ${API_URL}/auth/me`,
      `POST ${API_URL}/auth/logout`,
    ]);
  });
});
