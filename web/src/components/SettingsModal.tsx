import React, { useEffect, useMemo, useState } from 'react';
import { CheckCircle2, KeyRound, Loader2, RefreshCw, Trash2, X } from 'lucide-react';
import { api } from '../api';
import type { ProviderConfig } from '../types';

interface SettingsModalProps {
  open: boolean;
  providers: ProviderConfig[];
  defaults: { provider: string; model: string; theme: string };
  onClose: () => void;
  onChanged: () => void;
}

export const SettingsModal: React.FC<SettingsModalProps> = ({
  open,
  providers,
  defaults,
  onClose,
  onChanged,
}) => {
  const [selectedName, setSelectedName] = useState<string>('openai');
  const [apiKeyDraft, setApiKeyDraft] = useState('');
  const [baseUrlDraft, setBaseUrlDraft] = useState('');
  const [busy, setBusy] = useState(false);
  const [statusMsg, setStatusMsg] = useState<{ kind: 'ok' | 'err'; text: string } | null>(null);

  const selected = useMemo(
    () => providers.find((p) => p.name === selectedName) ?? providers[0],
    [providers, selectedName]
  );

  useEffect(() => {
    if (!selected) return;
    setBaseUrlDraft(selected.base_url);
    setApiKeyDraft('');
    setStatusMsg(null);
  }, [selected?.name, open]);

  const configuredModels = useMemo(() => {
    const out: { provider: string; providerLabel: string; model: string; label: string }[] = [];
    for (const p of providers) {
      if (!p.configured) continue;
      for (const m of p.models) {
        out.push({
          provider: p.name,
          providerLabel: p.display_name || p.name,
          model: m.id,
          label: `${p.display_name || p.name} — ${m.name || m.id}`,
        });
      }
    }
    return out;
  }, [providers]);

  if (!open) return null;

  const handleSaveAndDetect = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!selected) return;
    setBusy(true);
    setStatusMsg(null);
    try {
      const res = await api.updateProvider(selected.name, {
        api_key: apiKeyDraft.trim() || undefined,
        base_url: baseUrlDraft.trim() || selected.base_url,
        enabled: true,
      });
      setApiKeyDraft('');
      setStatusMsg({
        kind: 'ok',
        text: `Connected! Auto-detected ${res.provider.models.length} model(s).`,
      });
      onChanged();
    } catch (err) {
      setStatusMsg({
        kind: 'err',
        text: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setBusy(false);
    }
  };

  const handleRefreshModels = async () => {
    if (!selected) return;
    setBusy(true);
    setStatusMsg(null);
    try {
      const res = await api.detectProviderModels(selected.name);
      setStatusMsg({
        kind: 'ok',
        text: `Refreshed: ${res.provider.models.length} model(s) detected.`,
      });
      onChanged();
    } catch (err) {
      setStatusMsg({
        kind: 'err',
        text: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setBusy(false);
    }
  };

  const handleDisconnect = async () => {
    if (!selected) return;
    setBusy(true);
    setStatusMsg(null);
    try {
      await api.updateProvider(selected.name, { clear_key: true });
      setApiKeyDraft('');
      setStatusMsg({ kind: 'ok', text: 'Provider disconnected and cleared.' });
      onChanged();
    } catch (err) {
      setStatusMsg({
        kind: 'err',
        text: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setBusy(false);
    }
  };

  const handleDefaultModelChange = async (value: string) => {
    if (!value) return;
    const [prov, mod] = value.split('::');
    try {
      await api.updateDefaults({ provider: prov, model: mod });
      onChanged();
    } catch (err) {
      setStatusMsg({
        kind: 'err',
        text: err instanceof Error ? err.message : String(err),
      });
    }
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/35 backdrop-blur-[2px] p-4">
      <div className="flex h-[82vh] max-h-[720px] w-full max-w-4xl flex-col overflow-hidden rounded-2xl border border-[var(--border)] bg-[var(--bg)] shadow-2xl">
        {/* Header */}
        <div className="flex items-center justify-between border-b border-[var(--border)] px-6 py-4">
          <div>
            <h2 className="font-serif text-2xl leading-tight">Settings &amp; API Providers</h2>
            <p className="text-xs text-[var(--ink-muted)]">
              Add an API key (or configure Local) to auto-detect models. Only verified models can be used.
            </p>
          </div>
          <button
            type="button"
            onClick={onClose}
            className="rounded-lg p-2 text-[var(--ink-muted)] hover:bg-[var(--surface-subtle)] hover:text-[var(--ink)] cursor-pointer"
          >
            <X className="h-5 w-5" />
          </button>
        </div>

        {/* Default Model Bar */}
        <div className="flex flex-wrap items-center justify-between gap-3 border-b border-[var(--border)] bg-[var(--surface)]/60 px-6 py-3">
          <div className="text-xs font-medium text-[var(--ink-muted)]">Default Model</div>
          {configuredModels.length > 0 ? (
            <select
              value={defaults.provider && defaults.model ? `${defaults.provider}::${defaults.model}` : ''}
              onChange={(e) => handleDefaultModelChange(e.target.value)}
              className="min-w-[260px] rounded-xl border border-[var(--border)] bg-[var(--surface)] px-3 py-1.5 text-xs font-medium text-[var(--ink)] focus:outline-none"
            >
              {!defaults.provider && <option value="">Select a default model…</option>}
              {configuredModels.map((m) => (
                <option key={`${m.provider}::${m.model}`} value={`${m.provider}::${m.model}`}>
                  {m.label}
                </option>
              ))}
            </select>
          ) : (
            <span className="text-xs text-[var(--ink-muted)]">
              No models detected yet — configure a provider below.
            </span>
          )}
        </div>

        {/* Split Body */}
        <div className="flex flex-1 min-h-0">
          {/* Provider List */}
          <div className="w-64 shrink-0 overflow-y-auto border-r border-[var(--border)] bg-[var(--surface)]/40 p-3 space-y-1">
            {providers.map((p) => {
              const active = selected?.name === p.name;
              return (
                <button
                  key={p.name}
                  type="button"
                  onClick={() => setSelectedName(p.name)}
                  className={`flex w-full items-center justify-between gap-2 rounded-xl px-3 py-2.5 text-left transition-colors cursor-pointer ${
                    active
                      ? 'bg-[var(--surface-subtle)] text-[var(--ink)] font-medium'
                      : 'text-[var(--ink-muted)] hover:bg-[var(--surface-subtle)]/50 hover:text-[var(--ink)]'
                  }`}
                >
                  <div className="min-w-0">
                    <div className="truncate text-xs">{p.display_name || p.name}</div>
                    <div className="truncate font-mono text-[10px] opacity-70">
                      {p.configured ? `${p.models.length} models` : 'Not configured'}
                    </div>
                  </div>
                  {p.configured && (
                    <CheckCircle2 className="h-4 w-4 shrink-0 text-emerald-600 dark:text-emerald-400" />
                  )}
                </button>
              );
            })}
          </div>

          {/* Provider Config Form */}
          {selected && (
            <div className="flex-1 overflow-y-auto p-6">
              <form onSubmit={handleSaveAndDetect} className="space-y-5 max-w-xl">
                <div className="flex items-center justify-between">
                  <div>
                    <h3 className="font-serif text-2xl">{selected.display_name || selected.name}</h3>
                    <p className="font-mono text-[11px] text-[var(--ink-muted)]">
                      protocol: {selected.protocol}
                      {selected.api_key_env ? ` · env: ${selected.api_key_env}` : ''}
                    </p>
                  </div>
                  {selected.configured && (
                    <span className="inline-flex items-center gap-1 rounded-full bg-emerald-500/15 px-2.5 py-1 text-[11px] font-medium text-emerald-700 dark:text-emerald-300">
                      <CheckCircle2 className="h-3.5 w-3.5" /> Connected
                    </span>
                  )}
                </div>

                {selected.needs_api_key && (
                  <div className="space-y-1.5">
                    <label className="text-xs font-medium text-[var(--ink-muted)] flex items-center gap-1.5">
                      <KeyRound className="h-3.5 w-3.5" />
                      API Key {selected.has_key && <span className="text-emerald-600 dark:text-emerald-400">(saved)</span>}
                    </label>
                    <input
                      type="password"
                      value={apiKeyDraft}
                      onChange={(e) => setApiKeyDraft(e.target.value)}
                      placeholder={selected.has_key ? '•••••••••••••••• (leave blank to keep existing)' : 'Paste your API key…'}
                      className="w-full rounded-xl border border-[var(--border)] bg-[var(--surface)] px-3.5 py-2.5 font-mono text-xs text-[var(--ink)] focus:outline-none focus:border-[var(--ink)]"
                    />
                  </div>
                )}

                <div className="space-y-1.5">
                  <label className="text-xs font-medium text-[var(--ink-muted)]">
                    API Base URL (customizable)
                  </label>
                  <input
                    type="text"
                    required
                    value={baseUrlDraft}
                    onChange={(e) => setBaseUrlDraft(e.target.value)}
                    className="w-full rounded-xl border border-[var(--border)] bg-[var(--surface)] px-3.5 py-2.5 font-mono text-xs text-[var(--ink)] focus:outline-none focus:border-[var(--ink)]"
                  />
                </div>

                <div className="flex flex-wrap items-center gap-2 pt-1">
                  <button
                    type="submit"
                    disabled={busy || (selected.needs_api_key && !selected.has_key && !apiKeyDraft.trim())}
                    className="inline-flex items-center gap-1.5 rounded-xl bg-[var(--ink)] px-4 py-2 text-xs font-medium text-[var(--bg)] hover:opacity-90 disabled:opacity-40 cursor-pointer"
                  >
                    {busy ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <CheckCircle2 className="h-3.5 w-3.5" />}
                    Save &amp; Auto-Detect Models
                  </button>

                  {selected.configured && (
                    <>
                      <button
                        type="button"
                        disabled={busy}
                        onClick={handleRefreshModels}
                        className="inline-flex items-center gap-1.5 rounded-xl border border-[var(--border)] bg-[var(--surface)] px-3.5 py-2 text-xs font-medium hover:bg-[var(--surface-subtle)] cursor-pointer"
                      >
                        <RefreshCw className="h-3.5 w-3.5" /> Refresh Models
                      </button>
                      <button
                        type="button"
                        disabled={busy}
                        onClick={handleDisconnect}
                        className="inline-flex items-center gap-1.5 rounded-xl border border-rose-500/30 px-3.5 py-2 text-xs font-medium text-rose-600 dark:text-rose-400 hover:bg-rose-500/10 cursor-pointer"
                      >
                        <Trash2 className="h-3.5 w-3.5" /> Disconnect
                      </button>
                    </>
                  )}
                </div>

                {statusMsg && (
                  <div
                    className={`rounded-xl border px-3.5 py-2.5 text-xs ${
                      statusMsg.kind === 'ok'
                        ? 'border-emerald-500/40 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300'
                        : 'border-rose-500/40 bg-rose-500/10 text-rose-700 dark:text-rose-300'
                    }`}
                  >
                    {statusMsg.text}
                  </div>
                )}

                {/* Detected Models Preview */}
                {selected.models.length > 0 && (
                  <div className="pt-2 space-y-2">
                    <div className="text-xs font-medium text-[var(--ink-muted)]">
                      Detected Models ({selected.models.length})
                    </div>
                    <div className="max-h-44 overflow-y-auto rounded-xl border border-[var(--border)] bg-[var(--surface)] p-2.5 flex flex-wrap gap-1.5">
                      {selected.models.map((m) => (
                        <span
                          key={m.id}
                          className="rounded-lg bg-[var(--surface-subtle)] px-2 py-1 font-mono text-[11px] text-[var(--ink)]"
                        >
                          {m.id}
                        </span>
                      ))}
                    </div>
                  </div>
                )}
              </form>
            </div>
          )}
        </div>
      </div>
    </div>
  );
};
