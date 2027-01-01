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
  /** Redirect to the server login entry */
  login: () => void;
  /** Logout; resolves true only when the server confirmed revocation, here or in an overlapping call (user is then cleared) */
  logout: () => Promise<boolean>;
}

const AuthContext = createContext<AuthContextValue | null>(null);

// 409 means another tab rotated the cookie; its Set-Cookie may land late and fires no event, so poll /auth/me briefly.
const CONFLICT_RETRY_DELAYS_MS = [0, 100, 200, 300];

/** Try to refresh the access token using the refresh token cookie. */
async function tryRefresh(): Promise<Response | null> {
  try {
    return await fetch(`${API_URL}/auth/refresh`, {
      method: 'POST',
      credentials: 'include',
    });
  } catch {
    return null;
  }
}

/** Fetch user info, auto-refreshing if the access token is expired and a refresh token is present. */
async function fetchUserWithRefresh(): Promise<AuthUser | null> {
  try {
    let response = await fetch(`${API_URL}/auth/me`, {
      credentials: 'include',
    });
    if (!response.ok) return null;

    const data = await response.json();
    if (data.user) return data.user;
    if (!data.can_refresh) return null;

    // Access token expired but a refresh token exists — rotate session and retry /auth/me.
    const refreshed = await tryRefresh();
    const conflict = refreshed?.status === 409;
    if (!refreshed?.ok && !conflict) return null;

    for (const delay of conflict ? CONFLICT_RETRY_DELAYS_MS : [0]) {
      if (delay) await new Promise((resolve) => setTimeout(resolve, delay));
      response = await fetch(`${API_URL}/auth/me`, {
        credentials: 'include',
      });
      if (response.ok) {
        const retryData = await response.json();
        if (retryData.user) return retryData.user;
      }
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
  const logoutSuccessesRef = useRef(0);
  const reconcileSeqRef = useRef(0);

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
    window.location.href = `${API_URL}/auth/login`;
  }, []);

  const reconcileAfterFailedLogout = useCallback(async (logoutSuccesses: number) => {
    const seq = ++reconcileSeqRef.current;
    try {
      // Reconcile local UI state directly without calling /auth/refresh.
      const meResp = await fetch(`${API_URL}/auth/me`, {
        credentials: 'include',
      });
      if (!meResp.ok) return;
      const meData = await meResp.json();
      if (logoutSuccessesRef.current !== logoutSuccesses) return;
      if (reconcileSeqRef.current !== seq) return;
      setUser(meData.user || null);
    } catch {
      // Keep current user state if reconciliation fails.
    }
  }, []);

  const logout = useCallback(async () => {
    const logoutSuccesses = logoutSuccessesRef.current;
    try {
      const response = await fetch(`${API_URL}/auth/logout`, {
        method: 'POST',
        credentials: 'include',
      });
      if (!response.ok) {
        await reconcileAfterFailedLogout(logoutSuccesses);
        return logoutSuccessesRef.current !== logoutSuccesses;
      }
    } catch {
      await reconcileAfterFailedLogout(logoutSuccesses);
      return logoutSuccessesRef.current !== logoutSuccesses;
    }
    logoutSuccessesRef.current += 1;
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
