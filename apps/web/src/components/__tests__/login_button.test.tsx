import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { LoginButton } from '../login_button';
import { AuthProvider, useAuth } from '@/contexts/auth_context';
import { API_URL } from '@/services/api';
import type { ClientConfig } from '@/types';

let config: Partial<ClientConfig> = {};

vi.mock('@/services/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/services/api')>();
  return { ...actual, useClientConfig: () => ({ data: config }) };
});

function renderButton() {
  return render(
    <AuthProvider>
      <LoginButton />
      <LoadingProbe />
    </AuthProvider>,
  );
}

function LoadingProbe() {
  const { loading } = useAuth();
  return loading ? null : <span data-testid="loaded" />;
}

function LoginTrigger() {
  const { login } = useAuth();
  return (
    <button type="button" onClick={login}>
      go
    </button>
  );
}

describe('LoginButton', () => {
  const originalLocation = window.location;

  beforeEach(() => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: false, status: 401 }));
    Object.defineProperty(window, 'location', {
      configurable: true,
      value: { href: '' },
    });
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    Object.defineProperty(window, 'location', { configurable: true, value: originalLocation });
  });

  it.each([
    ['entra only', { entra_enabled: true, github_oauth_enabled: false }, true],
    ['github only', { entra_enabled: false, github_oauth_enabled: true }, true],
    ['neither', { entra_enabled: false, github_oauth_enabled: false }, false],
  ])('%s', async (_name, cfg, shown) => {
    config = cfg;
    renderButton();
    await screen.findByTestId('loaded');
    if (shown) {
      expect(await screen.findByRole('button', { name: 'Sign in' })).toBeInTheDocument();
    } else {
      expect(screen.queryByRole('button')).toBeNull();
    }
  });

  it('keeps Sign out when sign-in is disabled', async () => {
    config = { entra_enabled: false, github_oauth_enabled: false };
    vi.stubGlobal(
      'fetch',
      vi
        .fn()
        .mockImplementation(async () =>
          Response.json({ user: { id: 'u1', username: 'alice', display_name: 'Alice' } }),
        ),
    );
    renderButton();
    await screen.findByTestId('loaded');
    expect(await screen.findByRole('button', { name: 'Sign out' })).toBeInTheDocument();
  });

  it('shows a failed sign out and its retry when sign-in is disabled', async () => {
    config = { entra_enabled: false, github_oauth_enabled: false };
    let meCalls = 0;
    let logoutStatus = 500;
    vi.stubGlobal(
      'fetch',
      vi.fn().mockImplementation(async (url: string) => {
        if (url.endsWith('/auth/logout')) return new Response(null, { status: logoutStatus });
        meCalls += 1;
        return Response.json({
          user: meCalls === 1 ? { id: 'u1', username: 'alice', display_name: 'Alice' } : null,
        });
      }),
    );
    renderButton();
    fireEvent.click(await screen.findByRole('button', { name: 'Sign out' }));
    await waitFor(() => expect(screen.queryByText('Alice')).toBeNull());

    expect(screen.getByRole('alert')).toHaveTextContent(/sign out incomplete/i);
    expect(screen.queryByRole('button', { name: 'Sign in' })).toBeNull();

    logoutStatus = 204;
    fireEvent.click(screen.getByRole('button', { name: 'Retry sign out' }));
    await waitFor(() => expect(screen.queryByRole('alert')).toBeNull());
    expect(screen.queryByRole('button')).toBeNull();
  });

  it('login navigates to /auth/login', async () => {
    config = { entra_enabled: true };
    render(
      <AuthProvider>
        <LoginTrigger />
        <LoadingProbe />
      </AuthProvider>,
    );
    await screen.findByTestId('loaded');
    fireEvent.click(screen.getByRole('button', { name: 'go' }));
    expect(window.location.href).toBe(`${API_URL}/auth/login`);
  });
});
