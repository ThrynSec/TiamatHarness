import React, { useState } from 'react';
import { Bot, Plus, Sparkles, X } from 'lucide-react';
import { api } from '../api';
import type { BotSnapshot, Session } from '../types';
import { ProceduralAvatar } from './ProceduralAvatar';

interface NewSessionModalProps {
  open: boolean;
  bots: BotSnapshot[];
  workspaceDir?: string;
  onClose: () => void;
  onSessionCreated: (sess: Session, createdBotId?: string) => void;
}

type ChoiceTab = 'existing' | 'temporary' | 'create';

export const NewSessionModal: React.FC<NewSessionModalProps> = ({
  open,
  bots,
  workspaceDir,
  onClose,
  onSessionCreated,
}) => {
  const [tab, setTab] = useState<ChoiceTab>(bots.length > 0 ? 'existing' : 'temporary');
  const [tempTitle, setTempTitle] = useState('');
  const [newBotId, setNewBotId] = useState('');
  const [newBotName, setNewBotName] = useState('');
  const [newBotSoul, setNewBotSoul] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  if (!open) return null;

  const launchWithExisting = async (bot: BotSnapshot) => {
    setBusy(true);
    setError('');
    try {
      const sess = await api.createSession({
        bot_id: bot.id,
        kind: 'bot_chat',
        title: `New Chat with ${bot.config.name}`,
        workspace_dir: workspaceDir || undefined,
      });
      onSessionCreated(sess);
      onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  };

  const launchTemporary = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError('');
    try {
      const sess = await api.createSession({
        kind: 'bot_chat',
        title: tempTitle.trim() || 'Temporary Session',
        workspace_dir: workspaceDir || undefined,
      });
      setTempTitle('');
      onSessionCreated(sess);
      onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  };

  const createBotAndLaunch = async (e: React.FormEvent) => {
    e.preventDefault();
    const id = newBotId.trim().toLowerCase().replace(/[^a-z0-9-_]/g, '-');
    if (!id) {
      setError('Bot ID is required.');
      return;
    }
    setBusy(true);
    setError('');
    try {
      const created = await api.createBot({
        id,
        name: newBotName.trim() || id,
        soul: newBotSoul.trim() || undefined,
      });
      const sess = await api.createSession({
        bot_id: created.id,
        kind: 'bot_chat',
        title: `New Chat with ${created.config.name}`,
        workspace_dir: workspaceDir || undefined,
      });
      setNewBotId('');
      setNewBotName('');
      setNewBotSoul('');
      onSessionCreated(sess, created.id);
      onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/40 backdrop-blur-[2px] p-4">
      <div className="flex max-h-[84vh] w-full max-w-lg flex-col overflow-hidden rounded-2xl border border-[var(--border)] bg-[var(--bg)] shadow-2xl">
        {/* Header */}
        <div className="flex items-center justify-between border-b border-[var(--border)] px-6 py-4">
          <div>
            <h2 className="font-serif text-2xl leading-tight">New Session</h2>
            <p className="text-xs text-[var(--ink-muted)]">
              Choose an existing bot, launch a temporary bot, or create a new persistent bot.
            </p>
          </div>
          <button
            type="button"
            onClick={onClose}
            className="rounded-lg p-1.5 text-[var(--ink-muted)] hover:bg-[var(--surface-subtle)] hover:text-[var(--ink)] cursor-pointer"
          >
            <X className="h-5 w-5" />
          </button>
        </div>

        {/* 3-Way Mode Selector */}
        <div className="grid grid-cols-3 gap-1.5 border-b border-[var(--border)] bg-[var(--surface)]/50 p-3 text-xs">
          {(
            [
              { id: 'existing', label: 'Existing Bot', icon: Bot },
              { id: 'temporary', label: 'Temporary Bot', icon: Sparkles },
              { id: 'create', label: 'Create New Bot', icon: Plus },
            ] as const
          ).map(({ id, label, icon: Icon }) => (
            <button
              key={id}
              type="button"
              onClick={() => {
                setTab(id);
                setError('');
              }}
              className={`flex items-center justify-center gap-1.5 rounded-xl py-2 font-medium transition-colors cursor-pointer ${
                tab === id
                  ? 'bg-[var(--ink)] text-[var(--bg)]'
                  : 'bg-[var(--surface)] text-[var(--ink-muted)] border border-[var(--border)] hover:text-[var(--ink)]'
              }`}
            >
              <Icon className="h-3.5 w-3.5" />
              <span>{label}</span>
            </button>
          ))}
        </div>

        {/* Body */}
        <div className="flex-1 overflow-y-auto p-6">
          {tab === 'existing' && (
            <div className="space-y-2">
              {bots.length === 0 ? (
                <div className="rounded-xl border border-dashed border-[var(--border)] p-8 text-center text-xs text-[var(--ink-muted)] space-y-2">
                  <p>No persistent bots exist yet.</p>
                  <button
                    type="button"
                    onClick={() => setTab('create')}
                    className="inline-flex items-center gap-1 rounded-lg bg-[var(--ink)] px-3 py-1.5 text-xs font-medium text-[var(--bg)] cursor-pointer"
                  >
                    <Plus className="h-3.5 w-3.5" /> Create your first bot
                  </button>
                </div>
              ) : (
                bots.map((b) => (
                  <button
                    key={b.id}
                    type="button"
                    disabled={busy}
                    onClick={() => launchWithExisting(b)}
                    className="flex w-full items-center gap-3 rounded-xl border border-[var(--border)] bg-[var(--surface)] px-3.5 py-2.5 text-left hover:border-[var(--ink)]/50 hover:bg-[var(--surface-subtle)]/50 transition-colors cursor-pointer"
                  >
                    <ProceduralAvatar
                      botId={b.id}
                      palette={b.config.avatar?.palette}
                      head={b.config.avatar?.head}
                      eyes={b.config.avatar?.eyes}
                      size={34}
                    />
                    <div className="min-w-0 flex-1">
                      <div className="truncate text-sm font-medium">{b.config.name}</div>
                      <div className="truncate font-mono text-[11px] text-[var(--ink-muted)]">{b.id}</div>
                    </div>
                    <span className="text-[11px] text-[var(--ink-muted)]">Start →</span>
                  </button>
                ))
              )}
            </div>
          )}

          {tab === 'temporary' && (
            <form onSubmit={launchTemporary} className="space-y-4">
              <div className="rounded-xl border border-[var(--border)] bg-[var(--surface)] p-4 text-xs text-[var(--ink-muted)] leading-relaxed">
                A <strong className="text-[var(--ink)]">Temporary Bot</strong> starts a clean, one-off
                chat session without creating a permanent bot folder or modifying any bot&apos;s{' '}
                <code className="font-mono">MEMORY.md</code>.
              </div>
              <div className="space-y-1.5">
                <label className="text-xs font-medium text-[var(--ink-muted)]">
                  Session Title (optional)
                </label>
                <input
                  value={tempTitle}
                  onChange={(e) => setTempTitle(e.target.value)}
                  placeholder="Quick brainstorm…"
                  className="w-full rounded-xl border border-[var(--border)] bg-[var(--surface)] px-3.5 py-2 text-sm focus:outline-none focus:border-[var(--ink)]"
                />
              </div>
              <div className="flex justify-end gap-2 pt-2">
                <button
                  type="button"
                  onClick={onClose}
                  className="rounded-xl border border-[var(--border)] px-4 py-2 text-xs font-medium cursor-pointer"
                >
                  Cancel
                </button>
                <button
                  type="submit"
                  disabled={busy}
                  className="inline-flex items-center gap-1.5 rounded-xl bg-[var(--ink)] px-4 py-2 text-xs font-medium text-[var(--bg)] hover:opacity-90 disabled:opacity-40 cursor-pointer"
                >
                  <Sparkles className="h-3.5 w-3.5" />
                  {busy ? 'Starting…' : 'Start Temporary Session'}
                </button>
              </div>
            </form>
          )}

          {tab === 'create' && (
            <form onSubmit={createBotAndLaunch} className="space-y-4">
              <div className="space-y-1">
                <label className="text-xs font-medium text-[var(--ink-muted)]">Bot ID (folder name)</label>
                <input
                  required
                  value={newBotId}
                  onChange={(e) => setNewBotId(e.target.value)}
                  placeholder="architect-01"
                  className="w-full rounded-xl border border-[var(--border)] bg-[var(--surface)] px-3 py-2 font-mono text-sm focus:outline-none"
                />
              </div>
              <div className="space-y-1">
                <label className="text-xs font-medium text-[var(--ink-muted)]">Display Name</label>
                <input
                  value={newBotName}
                  onChange={(e) => setNewBotName(e.target.value)}
                  placeholder="Architect"
                  className="w-full rounded-xl border border-[var(--border)] bg-[var(--surface)] px-3 py-2 text-sm focus:outline-none"
                />
              </div>
              <div className="space-y-1">
                <label className="text-xs font-medium text-[var(--ink-muted)]">SOUL.md (optional)</label>
                <textarea
                  rows={3}
                  value={newBotSoul}
                  onChange={(e) => setNewBotSoul(e.target.value)}
                  placeholder="Pragmatic systems architect who writes clear specs."
                  className="w-full rounded-xl border border-[var(--border)] bg-[var(--surface)] px-3 py-2 text-sm focus:outline-none"
                />
              </div>
              <div className="flex justify-end gap-2 pt-2">
                <button
                  type="button"
                  onClick={onClose}
                  className="rounded-xl border border-[var(--border)] px-4 py-2 text-xs font-medium cursor-pointer"
                >
                  Cancel
                </button>
                <button
                  type="submit"
                  disabled={busy}
                  className="inline-flex items-center gap-1.5 rounded-xl bg-[var(--ink)] px-4 py-2 text-xs font-medium text-[var(--bg)] hover:opacity-90 disabled:opacity-40 cursor-pointer"
                >
                  <Plus className="h-3.5 w-3.5" />
                  {busy ? 'Creating…' : 'Create Bot & Start Session'}
                </button>
              </div>
            </form>
          )}

          {error && (
            <div className="mt-4 rounded-xl border border-rose-500/40 bg-rose-500/10 px-3.5 py-2 text-xs text-rose-600 dark:text-rose-300">
              {error}
            </div>
          )}
        </div>
      </div>
    </div>
  );
};
