import { render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { AuthProvider } from '@/contexts/auth_context';
import { LoginButton } from '@/components/login_button';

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
    vi.stubGlobal(
      'fetch',
      vi.fn((url: string) => {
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
});
