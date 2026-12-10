/**
 * Authentication context for GitHub OAuth.
 *
 * Provides current user state and login/logout actions.
 * Automatically refreshes the access token when it expires.
 */

import { createContext, useContext, useEffect, useState, useCallback, useRef } from 'react';
import type { ReactNode } from 'react';
import type { AuthUser } from '@/types';
import { API_URL } from '@/services/api';

interface AuthContextValue {
  /** Current authenticated user (null if not logged in) */
  user: AuthUser | null;
  /** Whether the auth state is still loading */
  loading: boolean;
  /** Redirect to GitHub OAuth login */
  login: () => void;
  /** Logout; resolves true only when the server confirmed revocation (user is then cleared) */
  logout: () => Promise<boolean>;
}

const AuthContext = createContext<AuthContextValue | null>(null);

/** Try to refresh the access token using the refresh token cookie. */
async function tryRefresh(): Promise<boolean> {
  try {
    const response = await fetch(`${API_URL}/auth/refresh`, {
      method: 'POST',
      credentials: 'include',
    });
    // 409: another tab rotated the shared cookie moments ago; the browser now holds the new one.
    return response.ok || response.status === 409;
  } catch {
    return false;
  }
}

/** Fetch user info, auto-refreshing only when a refresh cookie is present. */
async function fetchUserWithRefresh(): Promise<AuthUser | null> {
  try {
    let response = await fetch(`${API_URL}/auth/me`, {
      credentials: 'include',
    });
    if (!response.ok) return null;

    const data = (await response.json()) as { user?: AuthUser | null; can_refresh?: boolean };
    if (data.user) return data.user;
    if (data.can_refresh !== true) return null;

    // Access token expired but a refresh token exists — rotate session and retry /auth/me.
    const refreshed = await tryRefresh();
    if (!refreshed) return null;

    response = await fetch(`${API_URL}/auth/me`, {
      credentials: 'include',
    });
    if (response.ok) {
      const retryData = (await response.json()) as { user?: AuthUser | null };
      return retryData.user || null;
    }

    return null;
  } catch {
    return null;
  }
}

export function AuthProvider({ children }: { children: ReactNode }) {
  const [user, setUser] = useState<AuthUser | null>(null);
  const [loading, setLoading] = useState(true);
  const refreshTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  // Fetch current user on mount (with auto-refresh)
  useEffect(() => {
    async function init() {
      const fetchedUser = await fetchUserWithRefresh();
      setUser(fetchedUser);
      setLoading(false);
    }
    init();

    return () => {
      if (refreshTimerRef.current) clearTimeout(refreshTimerRef.current);
    };
  }, []);

  const login = useCallback(() => {
    window.location.href = `${API_URL}/auth/github`;
  }, []);

  const reconcileAfterFailedLogout = useCallback(async () => {
    try {
      // Reconcile local UI state directly without calling /auth/refresh.
      const meResp = await fetch(`${API_URL}/auth/me`, {
        credentials: 'include',
      });
      if (!meResp.ok) return;
      const meData = await meResp.json();
      setUser(meData.user || null);
    } catch {
      // Keep current user state if reconciliation fails.
    }
  }, []);

  const logout = useCallback(async () => {
    try {
      const response = await fetch(`${API_URL}/auth/logout`, {
        method: 'POST',
        credentials: 'include',
      });
      if (!response.ok) {
        await reconcileAfterFailedLogout();
        return false;
      }
    } catch {
      await reconcileAfterFailedLogout();
      return false;
    }
    setUser(null);
    if (refreshTimerRef.current) clearTimeout(refreshTimerRef.current);
    return true;
  }, [reconcileAfterFailedLogout]);

  return (
    <AuthContext.Provider value={{ user, loading, login, logout }}>{children}</AuthContext.Provider>
  );
}

export function useAuth(): AuthContextValue {
  const context = useContext(AuthContext);
  if (!context) {
    throw new Error('useAuth must be used within an AuthProvider');
  }
  return context;
}
