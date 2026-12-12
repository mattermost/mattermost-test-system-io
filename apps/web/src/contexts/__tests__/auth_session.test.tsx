import { fireEvent, render, screen, waitFor } from '@testing-library/react';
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

describe('refresh racing another tab', () => {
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
