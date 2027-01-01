/**
 * Login/logout button for GitHub OAuth.
 *
 * Shows "Sign in" when unauthenticated and user avatar + logout when authenticated.
 */

import { useState } from 'react';
import { LogIn, LogOut } from 'lucide-react';
import { useAuth } from '@/contexts/auth_context';
import { useClientConfig } from '@/services/api';

export function LoginButton() {
  const { user, loading, login, logout } = useAuth();
  const { data: config } = useClientConfig();
  const [logoutFailed, setLogoutFailed] = useState(false);

  async function handleLogout() {
    setLogoutFailed(false);
    setLogoutFailed(!(await logout()));
  }

  if (loading) {
    return null;
  }

  if (user) {
    return (
      <div className="flex items-center gap-2">
        {user.avatar_url && (
          <img src={user.avatar_url} alt={user.username} className="h-6 w-6 rounded-full" />
        )}
        <span className="hidden text-sm text-gray-700 dark:text-gray-300 sm:inline">
          {user.display_name || user.username}
        </span>
        <button
          type="button"
          onClick={handleLogout}
          className="rounded-md p-1.5 text-gray-500 transition-colors hover:bg-gray-100 hover:text-gray-700 dark:text-gray-400 dark:hover:bg-gray-800 dark:hover:text-gray-200"
          title="Sign out"
          aria-label="Sign out"
        >
          <LogOut className="h-4 w-4" />
        </button>
        <span role="alert" className="text-xs text-red-600 dark:text-red-400">
          {logoutFailed && "Sign out failed — you're still signed in. Try again."}
        </span>
      </div>
    );
  }

  // Don't show login button if OAuth is not enabled on the server
  const signInEnabled = config?.github_oauth_enabled || config?.entra_enabled;
  if (!signInEnabled && !logoutFailed) {
    return null;
  }

  return (
    <div className="flex items-center gap-2">
      {signInEnabled && (
        <button
          type="button"
          onClick={login}
          className="flex items-center gap-1.5 rounded-md px-3 py-1.5 text-sm text-gray-700 transition-colors hover:bg-gray-100 dark:text-gray-300 dark:hover:bg-gray-800"
          title="Sign in"
          aria-label="Sign in"
        >
          <LogIn className="h-4 w-4" />
          <span className="hidden sm:inline">Sign in</span>
        </button>
      )}
      {logoutFailed && (
        <span
          role="alert"
          className="flex items-center gap-1.5 text-xs text-red-600 dark:text-red-400"
        >
          <span>Sign out incomplete — server session may still be active.</span>
          <button type="button" onClick={handleLogout} className="underline hover:no-underline">
            Retry sign out
          </button>
        </span>
      )}
    </div>
  );
}
