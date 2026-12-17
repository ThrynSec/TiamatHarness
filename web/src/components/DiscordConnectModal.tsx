import React, { useEffect, useState } from 'react';
import {
  CheckCircle2,
  ExternalLink,
  KeyRound,
  Loader2,
  MessageCircle,
  PauseCircle,
  PlayCircle,
  Shield,
  Unplug,
  X,
} from 'lucide-react';
import { api } from '../api';
import type { BotDiscordStatus, BotSnapshot } from '../types';
import { ProceduralAvatar } from './ProceduralAvatar';

interface DiscordConnectModalProps {
  bot: BotSnapshot | null;
  onClose: () => void;
  onChanged: () => void;
}

export const DiscordConnectModal: React.FC<DiscordConnectModalProps> = ({
  bot,
  onClose,
  onChanged,
}) => {
  const [status, setStatus] = useState<BotDiscordStatus | null>(null);
  const [token, setToken] = useState('');
  const [admins, setAdmins] = useState('');
  const [channels, setChannels] = useState('');
  const [debounceMs, setDebounceMs] = useState(2500);
  const [busy, setBusy] = useState(false);
  const [feedback, setFeedback] = useState<{ kind: 'ok' | 'err'; text: string } | null>(null);

  useEffect(() => {
    if (!bot) return;
    setFeedback(null);
    setToken('');
    api
      .getBotDiscord(bot.id)
      .then((st) => {
        setStatus(st);
        setAdmins((st.admin_user_ids ?? []).join(', '));
        setChannels((st.channel_ids ?? []).join(', '));
        setDebounceMs(st.debounce_ms || 2500);
      })
      .catch(() => {});
  }, [bot?.id]);

  if (!bot) return null;

  const parseCSV = (raw: string) =>
    raw
      .split(',')
      .map((s) => s.trim())
      .filter(Boolean);

  const handleConnect = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setFeedback(null);
    try {
      const updated = await api.updateBotDiscord(bot.id, {
        enabled: true,
        token: token.trim() || undefined,
        admin_user_ids: parseCSV(admins),
        channel_ids: parseCSV(channels),
        debounce_ms: Number(debounceMs) || 2500,
      });
      setStatus(updated);
      setToken('');
      setFeedback({ kind: 'ok', text: `${bot.config.name} is now live on Discord!` });
      onChanged();
    } catch (err) {
      setFeedback({
        kind: 'err',
        text: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setBusy(false);
    }
  };

  const handleDisconnect = async () => {
    setBusy(true);
    setFeedback(null);
    try {
      const updated = await api.updateBotDiscord(bot.id, {
        enabled: false,
        clear_token: false,
      });
      setStatus(updated);
      setFeedback({ kind: 'ok', text: 'Disconnected from Discord.' });
      onChanged();
    } catch (err) {
      setFeedback({
        kind: 'err',
        text: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setBusy(false);
    }
  };

  const handleToggleMute = async () => {
    if (!status) return;
    setBusy(true);
    try {
      const updated = await api.muteBotDiscord(bot.id, !status.muted);
      setStatus(updated);
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/40 backdrop-blur-[2px] p-4">
      <div className="flex max-h-[86vh] w-full max-w-2xl flex-col overflow-hidden rounded-2xl border border-[var(--border)] bg-[var(--bg)] shadow-2xl">
        {/* Header */}
        <div className="flex items-center justify-between border-b border-[var(--border)] px-6 py-4">
          <div className="flex items-center gap-3">
            <ProceduralAvatar
              botId={bot.id}
              palette={bot.config.avatar?.palette}
              head={bot.config.avatar?.head}
              eyes={bot.config.avatar?.eyes}
              size={36}
            />
            <div>
              <div className="flex items-center gap-2">
                <h2 className="font-serif text-2xl leading-tight">Discord Bot Integration</h2>
                {status?.connected && (
                  <span className="inline-flex items-center gap-1 rounded-full bg-emerald-500/15 px-2 py-0.5 text-[11px] font-medium text-emerald-700 dark:text-emerald-300">
                    <CheckCircle2 className="h-3 w-3" /> Online
                  </span>
                )}
              </div>
              <p className="text-xs text-[var(--ink-muted)]">
                Connect <span className="font-medium text-[var(--ink)]">{bot.config.name}</span> to your Discord server
              </p>
            </div>
          </div>
          <button
            type="button"
            onClick={onClose}
            className="rounded-lg p-2 text-[var(--ink-muted)] hover:bg-[var(--surface-subtle)] hover:text-[var(--ink)] cursor-pointer"
          >
            <X className="h-5 w-5" />
          </button>
        </div>

        {/* Body */}
        <div className="flex-1 overflow-y-auto p-6 space-y-6">
          {/* Mini How-To Guide */}
          <div className="rounded-xl border border-[var(--border)] bg-[var(--surface)] p-4 space-y-2.5 text-xs">
            <div className="flex items-center justify-between">
              <span className="font-semibold text-[var(--ink)] flex items-center gap-1.5">
                <MessageCircle className="h-3.5 w-3.5 text-indigo-500" />
                Quick 4-Step Setup Guide
              </span>
              <a
                href="https://discord.com/developers/applications"
                target="_blank"
                rel="noreferrer"
                className="inline-flex items-center gap-1 text-[11px] font-medium text-indigo-600 dark:text-indigo-400 hover:underline"
              >
                Discord Developer Portal <ExternalLink className="h-3 w-3" />
              </a>
            </div>
            <ol className="list-decimal list-inside space-y-1.5 text-[var(--ink-muted)] leading-relaxed">
              <li>
                Open the <strong className="text-[var(--ink)]">Discord Developer Portal</strong> →{' '}
                <strong className="text-[var(--ink)]">New Application</strong> → go to the{' '}
                <strong className="text-[var(--ink)]">Bot</strong> tab and click{' '}
                <strong className="text-[var(--ink)]">Reset Token</strong> to copy your Bot Token.
              </li>
              <li>
                On the same <strong className="text-[var(--ink)]">Bot</strong> tab, scroll to{' '}
                <strong className="text-[var(--ink)]">Privileged Gateway Intents</strong> and enable{' '}
                <code className="font-mono text-[11px] bg-[var(--surface-subtle)] px-1 py-0.5 rounded">
                  Message Content Intent
                </code>.
              </li>
              <li>
                Go to <strong className="text-[var(--ink)]">OAuth2 → URL Generator</strong>, check{' '}
                <code className="font-mono text-[11px] bg-[var(--surface-subtle)] px-1 py-0.5 rounded">bot</code>,
                select <em>Send Messages</em>, <em>Read Message History</em>, <em>Add Reactions</em>, and{' '}
                <em>Create Public Threads</em>, then open the generated link to invite the bot to your server.
              </li>
              <li>
                Paste your <strong className="text-[var(--ink)]">Bot Token</strong> below and click{' '}
                <strong className="text-[var(--ink)]">Save &amp; Connect</strong>. Mention{' '}
                <code className="font-mono text-[11px] bg-[var(--surface-subtle)] px-1 py-0.5 rounded">@{bot.config.name}</code>{' '}
                or DM it to start chatting!
              </li>
            </ol>
          </div>

          {/* Connection Form */}
          <form onSubmit={handleConnect} className="space-y-4">
            <div className="space-y-1.5">
              <label className="text-xs font-medium text-[var(--ink-muted)] flex items-center gap-1.5">
                <KeyRound className="h-3.5 w-3.5" />
                Discord Bot Token{' '}
                {status?.has_token && (
                  <span className="text-emerald-600 dark:text-emerald-400">(saved in bot.yaml)</span>
                )}
              </label>
              <input
                type="password"
                value={token}
                onChange={(e) => setToken(e.target.value)}
                placeholder={
                  status?.has_token
                    ? '•••••••••••••••• (leave blank to keep saved token)'
                    : 'Paste your Discord Bot Token…'
                }
                className="w-full rounded-xl border border-[var(--border)] bg-[var(--surface)] px-3.5 py-2.5 font-mono text-xs text-[var(--ink)] focus:outline-none focus:border-[var(--ink)]"
              />
            </div>

            <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
              <div className="space-y-1.5">
                <label className="text-xs font-medium text-[var(--ink-muted)] flex items-center gap-1.5">
                  <Shield className="h-3.5 w-3.5" />
                  Admin Discord User IDs (optional)
                </label>
                <input
                  type="text"
                  value={admins}
                  onChange={(e) => setAdmins(e.target.value)}
                  placeholder="123456789012345678"
                  className="w-full rounded-xl border border-[var(--border)] bg-[var(--surface)] px-3 py-2 font-mono text-xs text-[var(--ink)] focus:outline-none"
                />
                <p className="text-[10px] text-[var(--ink-muted)]">
                  Only listed admins can trigger privileged local MCP tools from Discord.
                </p>
              </div>

              <div className="space-y-1.5">
                <label className="text-xs font-medium text-[var(--ink-muted)]">
                  Message Debounce (ms)
                </label>
                <input
                  type="number"
                  min={200}
                  max={10000}
                  value={debounceMs}
                  onChange={(e) => setDebounceMs(Number(e.target.value))}
                  className="w-full rounded-xl border border-[var(--border)] bg-[var(--surface)] px-3 py-2 font-mono text-xs text-[var(--ink)] focus:outline-none"
                />
                <p className="text-[10px] text-[var(--ink-muted)]">
                  Coalesces rapid multi-message bursts before replying.
                </p>
              </div>
            </div>

            <div className="flex flex-wrap items-center gap-2 pt-2">
              <button
                type="submit"
                disabled={busy || (!status?.has_token && !token.trim())}
                className="inline-flex items-center gap-1.5 rounded-xl bg-indigo-600 px-4 py-2 text-xs font-medium text-white hover:bg-indigo-700 disabled:opacity-40 cursor-pointer"
              >
                {busy ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <MessageCircle className="h-3.5 w-3.5" />}
                {status?.connected ? 'Update & Reconnect' : 'Save & Connect to Discord'}
              </button>

              {status?.connected && (
                <>
                  <button
                    type="button"
                    disabled={busy}
                    onClick={handleToggleMute}
                    className="inline-flex items-center gap-1.5 rounded-xl border border-[var(--border)] bg-[var(--surface)] px-3.5 py-2 text-xs font-medium hover:bg-[var(--surface-subtle)] cursor-pointer"
                  >
                    {status.muted ? (
                      <>
                        <PlayCircle className="h-3.5 w-3.5" /> Unmute
                      </>
                    ) : (
                      <>
                        <PauseCircle className="h-3.5 w-3.5" /> Mute
                      </>
                    )}
                  </button>
                  <button
                    type="button"
                    disabled={busy}
                    onClick={handleDisconnect}
                    className="inline-flex items-center gap-1.5 rounded-xl border border-rose-500/30 px-3.5 py-2 text-xs font-medium text-rose-600 dark:text-rose-400 hover:bg-rose-500/10 cursor-pointer"
                  >
                    <Unplug className="h-3.5 w-3.5" /> Disconnect
                  </button>
                </>
              )}
            </div>

            {(feedback || status?.last_error) && (
              <div
                className={`rounded-xl border px-3.5 py-2.5 text-xs ${
                  feedback?.kind === 'ok'
                    ? 'border-emerald-500/40 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300'
                    : 'border-rose-500/40 bg-rose-500/10 text-rose-700 dark:text-rose-300'
                }`}
              >
                {feedback ? feedback.text : status?.last_error}
              </div>
            )}
          </form>
        </div>
      </div>
    </div>
  );
};
