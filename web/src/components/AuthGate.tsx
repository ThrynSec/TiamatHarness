import React, { useState } from 'react';
import { Lock, LogIn, UserPlus } from 'lucide-react';
import { api } from '../api';
import type { User } from '../types';

interface AuthGateProps {
  hasWebUsers: boolean;
  onLoggedIn: (user: User) => void;
}

export const AuthGate: React.FC<AuthGateProps> = ({ hasWebUsers, onLoggedIn }) => {
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError('');
    try {
      const res = await api.login(username.trim(), password);
      onLoggedIn(res.user);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Login failed');
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="flex h-full w-full items-center justify-center bg-[var(--bg)] text-[var(--ink)] p-6">
      <div className="w-full max-w-md rounded-3xl border border-[var(--border)] bg-[var(--surface)] p-8 shadow-xl space-y-6">
        <div className="flex flex-col items-center text-center space-y-3">
          <img src="/logo.png" alt="Tiamat Harness" className="h-16 w-16 object-contain" />
          <h1 className="font-serif text-3xl tracking-tight">Tiamat Harness</h1>
        </div>

        {!hasWebUsers ? (
          <div className="rounded-2xl border border-[var(--border)] bg-[var(--surface-subtle)]/70 p-5 text-center space-y-2.5">
            <UserPlus className="h-6 w-6 mx-auto text-[var(--ink-muted)]" />
            <p className="text-sm font-medium text-[var(--ink)]">
              You need to create a user first
            </p>
            <p className="text-xs leading-relaxed text-[var(--ink-muted)]">
              No user account other than <code className="font-mono">superadmin</code> exists yet.
              Open the Tiamat Harness desktop application (or launch{' '}
              <code className="font-mono">tiamat_console.exe</code>) and create a user in{' '}
              <strong>Settings → Users</strong> before signing in from the web interface.
            </p>
          </div>
        ) : (
          <form onSubmit={handleSubmit} className="space-y-4">
            <div className="space-y-1.5">
              <label className="text-xs font-medium text-[var(--ink-muted)]">Username</label>
              <input
                required
                autoFocus
                value={username}
                onChange={(e) => setUsername(e.target.value)}
                placeholder="admin"
                className="w-full rounded-xl border border-[var(--border)] bg-[var(--bg)] px-3.5 py-2.5 text-sm focus:outline-none focus:border-[var(--ink)]"
              />
            </div>
            <div className="space-y-1.5">
              <label className="text-xs font-medium text-[var(--ink-muted)] flex items-center gap-1.5">
                <Lock className="h-3.5 w-3.5" /> Password
              </label>
              <input
                required
                type="password"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                placeholder="••••••••"
                className="w-full rounded-xl border border-[var(--border)] bg-[var(--bg)] px-3.5 py-2.5 text-sm focus:outline-none focus:border-[var(--ink)]"
              />
            </div>

            {error && (
              <div className="rounded-xl border border-rose-500/40 bg-rose-500/10 px-3.5 py-2 text-xs text-rose-600 dark:text-rose-300">
                {error}
              </div>
            )}

            <button
              type="submit"
              disabled={busy}
              className="flex w-full items-center justify-center gap-2 rounded-xl bg-[var(--ink)] py-2.5 text-xs font-semibold text-[var(--bg)] hover:opacity-90 disabled:opacity-50 cursor-pointer"
            >
              <LogIn className="h-4 w-4" />
              {busy ? 'Signing in…' : 'Sign In'}
            </button>
          </form>
        )}
      </div>
    </div>
  );
};
