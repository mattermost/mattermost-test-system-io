import { fireEvent, render, screen, waitFor } from '@testing-library/react';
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
const ALERT = /sign out failed/i;

function stubFetch(logout: () => Promise<Response>) {
  vi.stubGlobal(
    'fetch',
    vi.fn((url: string) => {
      if (url.endsWith('/auth/logout')) return logout();
      return Promise.resolve(new Response(JSON.stringify({ user: USER }), { status: 200 }));
    }),
  );
}

async function renderSignedIn() {
  render(
    <AuthProvider>
      <LoginButton />
    </AuthProvider>,
  );
  const button = await screen.findByRole('button', { name: 'Sign out' });
  fireEvent.click(button);
  return button;
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe('logout failure handling', () => {
  it('keeps the user signed in and alerts when the server returns 500', async () => {
    stubFetch(() => Promise.resolve(new Response('', { status: 500 })));
    await renderSignedIn();
    expect(await screen.findByRole('alert')).toHaveTextContent(ALERT);
    expect(screen.getByText('Octo Cat')).toBeTruthy();
    expect(screen.queryByRole('button', { name: /sign in/i })).toBeNull();
  });

  it('keeps the user signed in and alerts on a network error', async () => {
    stubFetch(() => Promise.reject(new TypeError('network down')));
    await renderSignedIn();
    expect(await screen.findByRole('alert')).toHaveTextContent(ALERT);
    expect(screen.getByText('Octo Cat')).toBeTruthy();
  });

  it('clears the alert when a retry succeeds', async () => {
    let fail = true;
    stubFetch(() =>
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
    stubFetch(() => Promise.resolve(new Response(null, { status: 204 })));
    await renderSignedIn();
    expect(await screen.findByRole('button', { name: /sign in/i })).toBeTruthy();
    expect(screen.queryByText('Octo Cat')).toBeNull();
    expect(screen.queryByText(ALERT)).toBeNull();
  });
});
