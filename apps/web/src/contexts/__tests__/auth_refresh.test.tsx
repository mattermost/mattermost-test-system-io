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

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('refresh racing another tab', () => {
  it('stays signed in when refresh returns 409 and the retried /auth/me succeeds', async () => {
    let meCalls = 0;
    const calls: string[] = [];
    vi.stubGlobal(
      'fetch',
      vi.fn((url: string, init?: RequestInit) => {
        calls.push(`${init?.method ?? 'GET'} ${url}`);
        if (url.endsWith('/auth/refresh')) {
          return Promise.resolve(new Response('{"code":"CONFLICT"}', { status: 409 }));
        }
        meCalls += 1;
        // First call: session cookie stale, refresh cookie present (server sets can_refresh).
        const body =
          meCalls === 1 ? { user: null, can_refresh: true } : { user: USER, can_refresh: false };
        return Promise.resolve(new Response(JSON.stringify(body), { status: 200 }));
      }),
    );
    render(
      <AuthProvider>
        <LoginButton />
      </AuthProvider>,
    );
    expect(await screen.findByText('Octo Cat')).toBeTruthy();
    expect(calls).toEqual([
      `GET ${API_URL}/auth/me`,
      `POST ${API_URL}/auth/refresh`,
      `GET ${API_URL}/auth/me`,
    ]);
  });

  it('skips /auth/refresh when /auth/me reports can_refresh: false', async () => {
    const fetchMock = vi.fn((_url: string) =>
      Promise.resolve(
        new Response(JSON.stringify({ user: null, can_refresh: false }), { status: 200 }),
      ),
    );
    vi.stubGlobal('fetch', fetchMock);
    render(
      <AuthProvider>
        <LoginButton />
      </AuthProvider>,
    );
    expect(await screen.findByText(/Sign in/i)).toBeTruthy();
    expect(fetchMock.mock.calls.some(([u]) => u.endsWith('/auth/refresh'))).toBe(false);
  });

  it('reconciles local user state without calling /auth/refresh when /auth/logout partially fails', async () => {
    const calls: string[] = [];
    let logoutAttempt = 0;
    vi.stubGlobal(
      'fetch',
      vi.fn((url: string, init?: RequestInit) => {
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
      }),
    );

    render(
      <AuthProvider>
        <LoginButton />
      </AuthProvider>,
    );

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
