import React, { useEffect, useMemo, useState } from 'react';
import { CheckCircle2, GitBranch, Globe, KeyRound, Loader2, Plug, RefreshCw, Shield, Trash2, UserPlus, Users, X } from 'lucide-react';
import { api } from '../api';
import type { AppDefaults, ExecutionMode, MCPServerStatus, ProviderConfig, RemoteServer, User } from '../types';
import { SwarmModelsChecklist } from './SwarmModelsChecklist';
import { ModelSelector } from './ModelSelector';

interface SettingsModalProps {
  open: boolean;
  providers: ProviderConfig[];
  defaults: AppDefaults;
  favoriteModels?: string[];
  onToggleFavoriteModel?: (key: string) => void;
  currentUser?: User | null;
  onClose: () => void;
  onChanged: () => void;
}

export const SettingsModal: React.FC<SettingsModalProps> = ({
  open,
  providers,
  defaults,
  favoriteModels = [],
  onToggleFavoriteModel,
  currentUser,
  onClose,
  onChanged,
}) => {
  const canManageUsers = currentUser?.role === 'superadmin' || currentUser?.role === 'admin';
  const [section, setSection] = useState<'providers' | 'mcp' | 'swarm' | 'remotes' | 'users'>('providers');
  const [selectedName, setSelectedName] = useState<string>('openai');
  const [apiKeyDraft, setApiKeyDraft] = useState('');
  const [baseUrlDraft, setBaseUrlDraft] = useState('');
  const [protocolDraft, setProtocolDraft] = useState<'openai' | 'anthropic'>('openai');
  const [busy, setBusy] = useState(false);
  const [pricingBusy, setPricingBusy] = useState(false);
  const [modelFilter, setModelFilter] = useState('');
  const [editingPriceModelId, setEditingPriceModelId] = useState<string | null>(null);
  const [priceInDraft, setPriceInDraft] = useState('');
  const [priceCachedDraft, setPriceCachedDraft] = useState('');
  const [priceOutDraft, setPriceOutDraft] = useState('');
  const [statusMsg, setStatusMsg] = useState<{ kind: 'ok' | 'err'; text: string } | null>(null);

  // Users management state
  const [users, setUsers] = useState<User[]>([]);
  const [userMcpPerms, setUserMcpPerms] = useState<Record<string, Record<string, boolean>>>({});
  const [mcpPermBusyKey, setMcpPermBusyKey] = useState<string | null>(null);
  const [newUsername, setNewUsername] = useState('');
  const [newPassword, setNewPassword] = useState('');
  const [newRole, setNewRole] = useState<'user' | 'admin'>('user');
  const [userMsg, setUserMsg] = useState<{ kind: 'ok' | 'err'; text: string } | null>(null);

  // Remote servers state
  const [remotes, setRemotes] = useState<RemoteServer[]>([]);
  const [remName, setRemName] = useState('');
  const [remUrl, setRemUrl] = useState('');
  const [remUser, setRemUser] = useState('');
  const [remPass, setRemPass] = useState('');
  const [remMsg, setRemMsg] = useState<{ kind: 'ok' | 'err'; text: string } | null>(null);
  const [reauthId, setReauthId] = useState<string | null>(null);
  const [reauthPass, setReauthPass] = useState('');

  // MCP servers state
  const [mcpServers, setMcpServers] = useState<MCPServerStatus[]>([]);
  const [mcpName, setMcpName] = useState('');
  const [mcpTransport, setMcpTransport] = useState<'stdio' | 'http' | 'sse'>('stdio');
  const [mcpCommand, setMcpCommand] = useState('');
  const [mcpArgs, setMcpArgs] = useState('');
  const [mcpEnv, setMcpEnv] = useState('');
  const [mcpUrl, setMcpUrl] = useState('');
  const [mcpHeaders, setMcpHeaders] = useState('');
  const [mcpApproval, setMcpApproval] = useState('');
  const [mcpMsg, setMcpMsg] = useState<{ kind: 'ok' | 'err'; text: string } | null>(null);

  const loadMCPServers = () => {
    api
      .listMCPServers()
      .then((res) => setMcpServers(res.servers ?? []))
      .catch(() => {});
  };

  const loadRemotes = () => {
    api
      .listRemotes()
      .then((res) => setRemotes(res.remotes ?? []))
      .catch(() => {});
  };

  const loadUsers = () => {
    if (!canManageUsers) return;
    api
      .listUsers()
      .then((res) => {
        setUsers(res.users ?? []);
        setUserMcpPerms(res.mcp_permissions ?? {});
      })
      .catch(() => {});
  };

  useEffect(() => {
    if (open && section === 'users') {
      loadUsers();
      loadMCPServers();
    }
    if (open && section === 'remotes') {
      loadRemotes();
    }
    if (open && section === 'mcp') {
      loadMCPServers();
    }
  }, [open, section]);

  const selected = useMemo(
    () => providers.find((p) => p.name === selectedName) ?? providers[0],
    [providers, selectedName]
  );

  useEffect(() => {
    if (!selected) return;
    setBaseUrlDraft(selected.base_url);
    setProtocolDraft(selected.protocol === 'anthropic' ? 'anthropic' : 'openai');
    setApiKeyDraft('');
    setEditingPriceModelId(null);
    setModelFilter('');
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
        protocol: selected.name === 'other' ? protocolDraft : undefined,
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
      <div className="flex h-[82vh] max-h-[720px] w-full max-w-5xl flex-col overflow-hidden rounded-2xl border border-[var(--border)] bg-[var(--bg)] shadow-2xl">
        {/* Header */}
        <div className="flex items-center justify-between gap-4 border-b border-[var(--border)] px-6 py-4">
          <div className="flex items-center gap-5 min-w-0">
            <div className="min-w-0">
              <h2 className="font-serif text-2xl leading-tight">Settings</h2>
              <p className="text-xs text-[var(--ink-muted)] truncate">
                Providers, MCP, Swarm, remotes &amp; users.
              </p>
            </div>
            {canManageUsers && (
              <div className="flex shrink-0 items-center gap-0.5 rounded-xl border border-[var(--border)] bg-[var(--surface)] p-1 text-xs">
                <button
                  type="button"
                  onClick={() => setSection('providers')}
                  className={`inline-flex items-center whitespace-nowrap rounded-lg px-2.5 py-1.5 font-medium transition-colors cursor-pointer ${
                    section === 'providers'
                      ? 'bg-[var(--ink)] text-[var(--bg)]'
                      : 'text-[var(--ink-muted)] hover:text-[var(--ink)]'
                  }`}
                >
                  API Providers
                </button>
                <button
                  type="button"
                  onClick={() => setSection('mcp')}
                  className={`inline-flex items-center gap-1.5 whitespace-nowrap rounded-lg px-2.5 py-1.5 font-medium transition-colors cursor-pointer ${
                    section === 'mcp'
                      ? 'bg-[var(--ink)] text-[var(--bg)]'
                      : 'text-[var(--ink-muted)] hover:text-[var(--ink)]'
                  }`}
                >
                  <Plug className="h-3.5 w-3.5 shrink-0" /> MCP
                </button>
                <button
                  type="button"
                  onClick={() => setSection('swarm')}
                  className={`inline-flex items-center gap-1.5 whitespace-nowrap rounded-lg px-2.5 py-1.5 font-medium transition-colors cursor-pointer ${
                    section === 'swarm'
                      ? 'bg-[var(--ink)] text-[var(--bg)]'
                      : 'text-[var(--ink-muted)] hover:text-[var(--ink)]'
                  }`}
                >
                  <GitBranch className="h-3.5 w-3.5 shrink-0" /> Swarm Models
                </button>
                <button
                  type="button"
                  onClick={() => setSection('remotes')}
                  className={`inline-flex items-center gap-1.5 whitespace-nowrap rounded-lg px-2.5 py-1.5 font-medium transition-colors cursor-pointer ${
                    section === 'remotes'
                      ? 'bg-[var(--ink)] text-[var(--bg)]'
                      : 'text-[var(--ink-muted)] hover:text-[var(--ink)]'
                  }`}
                >
                  <Globe className="h-3.5 w-3.5 shrink-0" /> Remote Servers
                </button>
                <button
                  type="button"
                  onClick={() => setSection('users')}
                  className={`inline-flex items-center gap-1.5 whitespace-nowrap rounded-lg px-2.5 py-1.5 font-medium transition-colors cursor-pointer ${
                    section === 'users'
                      ? 'bg-[var(--ink)] text-[var(--bg)]'
                      : 'text-[var(--ink-muted)] hover:text-[var(--ink)]'
                  }`}
                >
                  <Users className="h-3.5 w-3.5 shrink-0" /> Users
                </button>
              </div>
            )}
          </div>
          <button
            type="button"
            onClick={onClose}
            className="shrink-0 rounded-lg p-2 text-[var(--ink-muted)] hover:bg-[var(--surface-subtle)] hover:text-[var(--ink)] cursor-pointer"
          >
            <X className="h-5 w-5" />
          </button>
        </div>

        {section === 'mcp' && canManageUsers ? (
          <div className="flex-1 overflow-y-auto p-6 space-y-6">
            <form
              onSubmit={async (e) => {
                e.preventDefault();
                setBusy(true);
                setMcpMsg(null);
                try {
                  // Parse shell-like args (supports quoted tokens)
                  const parsedArgs: string[] = [];
                  const argRe = /"([^"]*)"|'([^']*)'|(\S+)/g;
                  let m: RegExpExecArray | null;
                  while ((m = argRe.exec(mcpArgs)) !== null) {
                    parsedArgs.push(m[1] ?? m[2] ?? m[3]);
                  }

                  const envMap: Record<string, string> = {};
                  for (const line of mcpEnv.split(/\r?\n/)) {
                    const idx = line.indexOf('=');
                    if (idx > 0) {
                      const k = line.slice(0, idx).trim();
                      const v = line.slice(idx + 1).trim();
                      if (k) envMap[k] = v;
                    }
                  }

                  const headersMap: Record<string, string> = {};
                  for (const line of mcpHeaders.split(/\r?\n/)) {
                    const idx = line.indexOf(':');
                    if (idx > 0) {
                      const k = line.slice(0, idx).trim();
                      const v = line.slice(idx + 1).trim();
                      if (k) headersMap[k] = v;
                    }
                  }

                  const reqApproval = mcpApproval
                    .split(',')
                    .map((s) => s.trim())
                    .filter(Boolean);

                  const res = await api.upsertMCPServer({
                    name: mcpName.trim(),
                    transport: mcpTransport,
                    command: mcpTransport === 'stdio' ? mcpCommand.trim() : undefined,
                    args: mcpTransport === 'stdio' && parsedArgs.length > 0 ? parsedArgs : undefined,
                    env: mcpTransport === 'stdio' && Object.keys(envMap).length > 0 ? envMap : undefined,
                    url: mcpTransport !== 'stdio' ? mcpUrl.trim() : undefined,
                    headers: mcpTransport !== 'stdio' && Object.keys(headersMap).length > 0 ? headersMap : undefined,
                    requires_approval: reqApproval.length > 0 ? reqApproval : undefined,
                  });
                  setMcpServers(res.servers ?? []);
                  if (res.warning) {
                    setMcpMsg({ kind: 'err', text: `Saved, but connection failed: ${res.warning}` });
                  } else {
                    setMcpName('');
                    setMcpCommand('');
                    setMcpArgs('');
                    setMcpEnv('');
                    setMcpUrl('');
                    setMcpHeaders('');
                    setMcpApproval('');
                    setMcpMsg({
                      kind: 'ok',
                      text: 'MCP server connected! Grant access to individual bots inside Bot Studio.',
                    });
                  }
                  onChanged();
                } catch (err) {
                  setMcpMsg({ kind: 'err', text: err instanceof Error ? err.message : String(err) });
                } finally {
                  setBusy(false);
                }
              }}
              className="rounded-2xl border border-[var(--border)] bg-[var(--surface)] p-5 space-y-4 max-w-2xl"
            >
              <div className="flex items-center gap-2 text-sm font-semibold">
                <Plug className="h-4 w-4" /> Connect MCP Server
              </div>
              <p className="text-xs text-[var(--ink-muted)]">
                Connect local (<code>stdio</code>) or remote (<code>http</code> / <code>sse</code>) MCP servers live — no restart required. Then enable each MCP per bot in <strong>Bot Studio</strong>.
              </p>

              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                <div>
                  <label className="block text-[11px] font-medium text-[var(--ink-muted)] mb-1">Server Name</label>
                  <input
                    required
                    value={mcpName}
                    onChange={(e) => setMcpName(e.target.value)}
                    placeholder="filesystem"
                    className="w-full rounded-xl border border-[var(--border)] bg-[var(--bg)] px-3 py-2 font-mono text-xs focus:outline-none"
                  />
                </div>
                <div>
                  <label className="block text-[11px] font-medium text-[var(--ink-muted)] mb-1">Transport</label>
                  <select
                    value={mcpTransport}
                    onChange={(e) => setMcpTransport(e.target.value as 'stdio' | 'http' | 'sse')}
                    className="w-full rounded-xl border border-[var(--border)] bg-[var(--bg)] px-3 py-2 text-xs focus:outline-none cursor-pointer"
                  >
                    <option value="stdio">Local Process (stdio)</option>
                    <option value="http">Remote Streamable HTTP</option>
                    <option value="sse">Remote SSE</option>
                  </select>
                </div>
              </div>

              {mcpTransport === 'stdio' ? (
                <div className="space-y-3">
                  <div className="grid grid-cols-1 sm:grid-cols-3 gap-3">
                    <div>
                      <label className="block text-[11px] font-medium text-[var(--ink-muted)] mb-1">Command</label>
                      <input
                        required
                        value={mcpCommand}
                        onChange={(e) => setMcpCommand(e.target.value)}
                        placeholder="npx"
                        className="w-full rounded-xl border border-[var(--border)] bg-[var(--bg)] px-3 py-2 font-mono text-xs focus:outline-none"
                      />
                    </div>
                    <div className="sm:col-span-2">
                      <label className="block text-[11px] font-medium text-[var(--ink-muted)] mb-1">Arguments</label>
                      <input
                        value={mcpArgs}
                        onChange={(e) => setMcpArgs(e.target.value)}
                        placeholder='-y @modelcontextprotocol/server-filesystem "C:/Projects"'
                        className="w-full rounded-xl border border-[var(--border)] bg-[var(--bg)] px-3 py-2 font-mono text-xs focus:outline-none"
                      />
                    </div>
                  </div>
                  <div>
                    <label className="block text-[11px] font-medium text-[var(--ink-muted)] mb-1">
                      Environment Variables (optional, one <code>KEY=VALUE</code> per line)
                    </label>
                    <textarea
                      rows={2}
                      value={mcpEnv}
                      onChange={(e) => setMcpEnv(e.target.value)}
                      placeholder="GITHUB_TOKEN=ghp_..."
                      className="w-full rounded-xl border border-[var(--border)] bg-[var(--bg)] px-3 py-2 font-mono text-xs focus:outline-none"
                    />
                  </div>
                </div>
              ) : (
                <div className="space-y-3">
                  <div>
                    <label className="block text-[11px] font-medium text-[var(--ink-muted)] mb-1">Endpoint URL</label>
                    <input
                      required
                      value={mcpUrl}
                      onChange={(e) => setMcpUrl(e.target.value)}
                      placeholder="https://mcp.example.com/mcp"
                      className="w-full rounded-xl border border-[var(--border)] bg-[var(--bg)] px-3 py-2 font-mono text-xs focus:outline-none"
                    />
                  </div>
                  <div>
                    <label className="block text-[11px] font-medium text-[var(--ink-muted)] mb-1">
                      HTTP Headers (optional, one <code>Key: Value</code> per line)
                    </label>
                    <textarea
                      rows={2}
                      value={mcpHeaders}
                      onChange={(e) => setMcpHeaders(e.target.value)}
                      placeholder="Authorization: Bearer ..."
                      className="w-full rounded-xl border border-[var(--border)] bg-[var(--bg)] px-3 py-2 font-mono text-xs focus:outline-none"
                    />
                  </div>
                </div>
              )}

              <div>
                <label className="block text-[11px] font-medium text-[var(--ink-muted)] mb-1">
                  Require Human Approval For Tools (optional, comma-separated or <code>*</code>)
                </label>
                <input
                  value={mcpApproval}
                  onChange={(e) => setMcpApproval(e.target.value)}
                  placeholder="write_file, delete_file"
                  className="w-full rounded-xl border border-[var(--border)] bg-[var(--bg)] px-3 py-2 font-mono text-xs focus:outline-none"
                />
              </div>

              {mcpMsg && (
                <p className={`text-xs ${mcpMsg.kind === 'ok' ? 'text-emerald-600 dark:text-emerald-400' : 'text-rose-500'}`}>
                  {mcpMsg.text}
                </p>
              )}

              <button
                type="submit"
                disabled={busy}
                className="inline-flex items-center gap-1.5 rounded-xl bg-[var(--ink)] px-4 py-2 text-xs font-medium text-[var(--bg)] hover:opacity-90 disabled:opacity-50 cursor-pointer"
              >
                {busy ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Plug className="h-3.5 w-3.5" />}
                {busy ? 'Connecting…' : 'Save & Connect MCP'}
              </button>
            </form>

            <div className="max-w-2xl space-y-2">
              <div className="text-xs font-semibold text-[var(--ink-muted)]">
                Configured MCP Servers ({mcpServers.length})
              </div>
              {mcpServers.length === 0 ? (
                <p className="text-xs text-[var(--ink-muted)]">No MCP servers configured yet.</p>
              ) : (
                mcpServers.map((s) => (
                  <div
                    key={s.name}
                    className="rounded-xl border border-[var(--border)] bg-[var(--surface)] p-3.5 space-y-2"
                  >
                    <div className="flex items-center justify-between gap-3">
                      <div className="min-w-0">
                        <div className="flex items-center gap-2">
                          <span className="font-mono text-sm font-medium truncate">{s.name}</span>
                          <span className="rounded bg-[var(--surface-subtle)] px-1.5 py-0.5 font-mono text-[10px] text-[var(--ink-muted)]">
                            {s.transport || 'stdio'}
                          </span>
                          <span
                            className={`rounded-full px-2 py-0.5 text-[10px] font-medium ${
                              s.status === 'connected'
                                ? 'bg-emerald-500/15 text-emerald-600 dark:text-emerald-400'
                                : s.status === 'connecting'
                                ? 'bg-amber-500/15 text-amber-600 dark:text-amber-400'
                                : 'bg-rose-500/15 text-rose-600 dark:text-rose-400'
                            }`}
                          >
                            {s.status === 'connected' ? `Connected · ${s.tool_count} tools` : s.status}
                          </span>
                        </div>
                        <div className="font-mono text-[11px] text-[var(--ink-muted)] truncate mt-0.5">
                          {s.url || [s.command, ...(s.args ?? [])].filter(Boolean).join(' ')}
                        </div>
                      </div>
                      <div className="flex items-center gap-1 shrink-0">
                        <button
                          type="button"
                          disabled={busy}
                          onClick={async () => {
                            setBusy(true);
                            setMcpMsg(null);
                            try {
                              const res = await api.reconnectMCPServer(s.name);
                              setMcpServers(res.servers ?? []);
                              if (res.warning) setMcpMsg({ kind: 'err', text: res.warning });
                              onChanged();
                            } finally {
                              setBusy(false);
                            }
                          }}
                          title="Reconnect & refresh tools"
                          className="rounded-lg p-1.5 text-[var(--ink-muted)] hover:bg-[var(--surface-subtle)] hover:text-[var(--ink)] cursor-pointer"
                        >
                          <RefreshCw className="h-3.5 w-3.5" />
                        </button>
                        <button
                          type="button"
                          disabled={busy}
                          onClick={async () => {
                            if (window.confirm(`Disconnect and remove MCP server "${s.name}"?`)) {
                              setBusy(true);
                              setMcpMsg(null);
                              try {
                                const res = await api.deleteMCPServer(s.name);
                                setMcpServers(res.servers ?? []);
                                onChanged();
                              } catch (err) {
                                setMcpMsg({
                                  kind: 'err',
                                  text: err instanceof Error ? err.message : String(err),
                                });
                              } finally {
                                setBusy(false);
                              }
                            }
                          }}
                          title="Remove MCP server"
                          className="rounded-lg p-1.5 text-[var(--ink-muted)] hover:bg-[var(--surface-subtle)] hover:text-rose-500 cursor-pointer"
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                        </button>
                      </div>
                    </div>
                    {s.last_error && (
                      <p className="text-[11px] text-rose-500 font-mono break-all">{s.last_error}</p>
                    )}
                    {s.tools && s.tools.length > 0 && (
                      <div className="flex flex-wrap gap-1 pt-0.5">
                        {s.tools.map((t) => (
                          <span
                            key={t}
                            className="rounded-md border border-[var(--border)] bg-[var(--bg)] px-1.5 py-0.5 font-mono text-[10px] text-[var(--ink-muted)]"
                          >
                            {t.replace(`${s.name}__`, '')}
                          </span>
                        ))}
                      </div>
                    )}
                  </div>
                ))
              )}
            </div>
          </div>
        ) : section === 'swarm' && canManageUsers ? (
          <div className="flex-1 overflow-y-auto p-6 space-y-4">
            <div className="max-w-3xl space-y-1">
              <h3 className="text-sm font-semibold">Default Allowed Swarm Models</h3>
              <p className="text-xs text-[var(--ink-muted)]">
                Check which models agents are allowed to spawn when using Swarm workers. Individual bots can override this list in Bot Studio.
              </p>
            </div>
            <div className="max-w-3xl">
              <SwarmModelsChecklist
                providers={providers}
                selected={defaults.swarm_allowed_models ?? []}
                onChange={async (next) => {
                  try {
                    await api.updateDefaults({ swarm_allowed_models: next });
                    onChanged();
                  } catch (err) {
                    setStatusMsg({
                      kind: 'err',
                      text: err instanceof Error ? err.message : String(err),
                    });
                  }
                }}
              />
            </div>
          </div>
        ) : section === 'remotes' && canManageUsers ? (
          <div className="flex-1 overflow-y-auto p-6 space-y-6">
            <form
              onSubmit={async (e) => {
                e.preventDefault();
                setBusy(true);
                setRemMsg(null);
                try {
                  await api.connectRemote({
                    name: remName.trim() || undefined,
                    base_url: remUrl.trim(),
                    username: remUser.trim(),
                    password: remPass,
                  });
                  setRemName('');
                  setRemUrl('');
                  setRemUser('');
                  setRemPass('');
                  setRemMsg({ kind: 'ok', text: 'Connected! Remote bots now appear in your sidebar.' });
                  loadRemotes();
                  onChanged();
                } catch (err) {
                  setRemMsg({ kind: 'err', text: err instanceof Error ? err.message : String(err) });
                } finally {
                  setBusy(false);
                }
              }}
              className="rounded-2xl border border-[var(--border)] bg-[var(--surface)] p-5 space-y-4 max-w-2xl"
            >
              <div className="flex items-center gap-2 text-sm font-semibold">
                <Globe className="h-4 w-4" /> Connect Remote Tiamat Server
              </div>
              <p className="text-xs text-[var(--ink-muted)]">
                Sign in with your account on a remote Tiamat webapp. Only the authenticated session token is saved locally — your password is never stored.
              </p>
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                <div>
                  <label className="block text-[11px] font-medium text-[var(--ink-muted)] mb-1">Server Label (optional)</label>
                  <input
                    value={remName}
                    onChange={(e) => setRemName(e.target.value)}
                    placeholder="Home Server"
                    className="w-full rounded-xl border border-[var(--border)] bg-[var(--bg)] px-3 py-2 text-xs focus:outline-none"
                  />
                </div>
                <div>
                  <label className="block text-[11px] font-medium text-[var(--ink-muted)] mb-1">Server URL</label>
                  <input
                    required
                    value={remUrl}
                    onChange={(e) => setRemUrl(e.target.value)}
                    placeholder="https://tiamat.example.com"
                    className="w-full rounded-xl border border-[var(--border)] bg-[var(--bg)] px-3 py-2 font-mono text-xs focus:outline-none"
                  />
                </div>
                <div>
                  <label className="block text-[11px] font-medium text-[var(--ink-muted)] mb-1">Username</label>
                  <input
                    required
                    value={remUser}
                    onChange={(e) => setRemUser(e.target.value)}
                    placeholder="your-username"
                    className="w-full rounded-xl border border-[var(--border)] bg-[var(--bg)] px-3 py-2 text-xs focus:outline-none"
                  />
                </div>
                <div>
                  <label className="block text-[11px] font-medium text-[var(--ink-muted)] mb-1">Password</label>
                  <input
                    required
                    type="password"
                    value={remPass}
                    onChange={(e) => setRemPass(e.target.value)}
                    placeholder="••••••••"
                    className="w-full rounded-xl border border-[var(--border)] bg-[var(--bg)] px-3 py-2 text-xs focus:outline-none"
                  />
                </div>
              </div>
              {remUrl.trim().startsWith('http://') && !remUrl.includes('localhost') && !remUrl.includes('127.0.0.1') && (
                <p className="text-[11px] text-amber-600 dark:text-amber-400">
                  Warning: Using plain HTTP over the internet sends credentials unencrypted. Prefer HTTPS.
                </p>
              )}
              {remMsg && (
                <p className={`text-xs ${remMsg.kind === 'ok' ? 'text-emerald-600 dark:text-emerald-400' : 'text-rose-500'}`}>
                  {remMsg.text}
                </p>
              )}
              <button
                type="submit"
                disabled={busy}
                className="rounded-xl bg-[var(--ink)] px-4 py-2 text-xs font-medium text-[var(--bg)] hover:opacity-90 disabled:opacity-50 cursor-pointer"
              >
                {busy ? 'Connecting…' : 'Connect & Sign In'}
              </button>
            </form>

            <div className="max-w-2xl space-y-2">
              <div className="text-xs font-semibold text-[var(--ink-muted)]">Connected Servers ({remotes.length})</div>
              {remotes.length === 0 ? (
                <p className="text-xs text-[var(--ink-muted)]">No remote Tiamat servers connected yet.</p>
              ) : (
                remotes.map((r) => (
                  <div
                    key={r.id}
                    className="rounded-xl border border-[var(--border)] bg-[var(--surface)] p-3.5 space-y-2"
                  >
                    <div className="flex items-center justify-between gap-3">
                      <div className="min-w-0">
                        <div className="flex items-center gap-2">
                          <span className="text-sm font-medium truncate">{r.name}</span>
                          <span
                            className={`rounded-full px-2 py-0.5 text-[10px] font-medium ${
                              r.status === 'connected'
                                ? 'bg-emerald-500/15 text-emerald-600 dark:text-emerald-400'
                                : r.status === 'auth_expired'
                                ? 'bg-amber-500/15 text-amber-600 dark:text-amber-400'
                                : 'bg-rose-500/15 text-rose-600 dark:text-rose-400'
                            }`}
                          >
                            {r.status === 'connected'
                              ? 'Connected'
                              : r.status === 'auth_expired'
                              ? 'Session Expired'
                              : 'Offline'}
                          </span>
                        </div>
                        <div className="font-mono text-[11px] text-[var(--ink-muted)] truncate">
                          {r.username} @ {r.base_url}
                        </div>
                      </div>
                      <div className="flex items-center gap-1.5 shrink-0">
                        <button
                          type="button"
                          onClick={() => {
                            setReauthId(reauthId === r.id ? null : r.id);
                            setReauthPass('');
                          }}
                          className="rounded-lg border border-[var(--border)] px-2.5 py-1 text-[11px] text-[var(--ink-muted)] hover:text-[var(--ink)] cursor-pointer"
                        >
                          Re-sign in
                        </button>
                        <button
                          type="button"
                          onClick={async () => {
                            if (window.confirm(`Disconnect from "${r.name}"?`)) {
                              await api.deleteRemote(r.id);
                              loadRemotes();
                              onChanged();
                            }
                          }}
                          title="Disconnect remote server"
                          className="rounded-lg p-1.5 text-[var(--ink-muted)] hover:bg-[var(--surface-subtle)] hover:text-rose-500 cursor-pointer"
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                        </button>
                      </div>
                    </div>
                    {reauthId === r.id && (
                      <form
                        onSubmit={async (e) => {
                          e.preventDefault();
                          setBusy(true);
                          setRemMsg(null);
                          try {
                            await api.reauthRemote(r.id, { username: r.username, password: reauthPass });
                            setReauthId(null);
                            setReauthPass('');
                            loadRemotes();
                            onChanged();
                          } catch (err) {
                            setRemMsg({ kind: 'err', text: err instanceof Error ? err.message : String(err) });
                          } finally {
                            setBusy(false);
                          }
                        }}
                        className="flex items-center gap-2 pt-1"
                      >
                        <input
                          required
                          type="password"
                          value={reauthPass}
                          onChange={(e) => setReauthPass(e.target.value)}
                          placeholder={`Password for ${r.username}`}
                          className="flex-1 rounded-lg border border-[var(--border)] bg-[var(--bg)] px-2.5 py-1.5 text-xs focus:outline-none"
                        />
                        <button
                          type="submit"
                          disabled={busy}
                          className="rounded-lg bg-[var(--ink)] px-3 py-1.5 text-xs font-medium text-[var(--bg)] cursor-pointer"
                        >
                          Sign In
                        </button>
                      </form>
                    )}
                  </div>
                ))
              )}
            </div>
          </div>
        ) : section === 'users' && canManageUsers ? (
          <div className="flex-1 overflow-y-auto p-6 space-y-6">
            {/* Opt-in Admin Privacy Override (OFF by default) */}
            <div className="rounded-2xl border border-[var(--border)] bg-[var(--surface)] p-4 max-w-2xl flex items-center justify-between gap-4">
              <div>
                <div className="text-xs font-semibold">Admin Cross-User Visibility (Opt-In)</div>
                <p className="text-[11px] text-[var(--ink-muted)] mt-0.5">
                  Deactivated by default. When enabled, admin accounts can view other users&apos; private bots, teams, and sessions.
                </p>
              </div>
              <label className="inline-flex items-center gap-2 text-xs font-medium shrink-0 cursor-pointer">
                <input
                  type="checkbox"
                  checked={Boolean(defaults.admin_see_all)}
                  onChange={async (e) => {
                    await api.updateDefaults({ admin_see_all: e.target.checked });
                    onChanged();
                  }}
                />
                <span>{defaults.admin_see_all ? 'Enabled' : 'Disabled'}</span>
              </label>
            </div>

            <form
              onSubmit={async (e) => {
                e.preventDefault();
                setBusy(true);
                setUserMsg(null);
                try {
                  await api.createUser({
                    username: newUsername.trim(),
                    password: newPassword,
                    role: newRole,
                  });
                  setNewUsername('');
                  setNewPassword('');
                  setNewRole('user');
                  setUserMsg({ kind: 'ok', text: 'User created successfully.' });
                  loadUsers();
                  onChanged();
                } catch (err) {
                  setUserMsg({ kind: 'err', text: err instanceof Error ? err.message : String(err) });
                } finally {
                  setBusy(false);
                }
              }}
              className="rounded-2xl border border-[var(--border)] bg-[var(--surface)] p-5 space-y-4 max-w-2xl"
            >
              <div className="flex items-center gap-2 text-sm font-semibold">
                <UserPlus className="h-4 w-4" /> Create Web User
              </div>
              <div className="grid grid-cols-1 sm:grid-cols-3 gap-3">
                <input
                  required
                  value={newUsername}
                  onChange={(e) => setNewUsername(e.target.value)}
                  placeholder="Username"
                  className="rounded-xl border border-[var(--border)] bg-[var(--bg)] px-3 py-2 text-xs focus:outline-none"
                />
                <input
                  required
                  type="password"
                  minLength={12}
                  value={newPassword}
                  onChange={(e) => setNewPassword(e.target.value)}
                  placeholder="Password (min 12 chars)"
                  className="rounded-xl border border-[var(--border)] bg-[var(--bg)] px-3 py-2 text-xs focus:outline-none"
                />
                <select
                  value={newRole}
                  onChange={(e) => setNewRole(e.target.value as 'user' | 'admin')}
                  className="rounded-xl border border-[var(--border)] bg-[var(--bg)] px-3 py-2 text-xs focus:outline-none"
                >
                  <option value="user">User</option>
                  <option value="admin">Admin</option>
                </select>
              </div>
              <div className="flex items-center justify-between gap-3">
                <span className="text-[11px] text-[var(--ink-muted)]">
                  Users can sign into the web interface and access public or shared bots.
                </span>
                <button
                  type="submit"
                  disabled={busy}
                  className="inline-flex items-center gap-1.5 rounded-xl bg-[var(--ink)] px-4 py-2 text-xs font-medium text-[var(--bg)] hover:opacity-90 disabled:opacity-40 cursor-pointer"
                >
                  <UserPlus className="h-3.5 w-3.5" /> Create User
                </button>
              </div>
              {userMsg && (
                <div
                  className={`rounded-xl border px-3 py-2 text-xs ${
                    userMsg.kind === 'ok'
                      ? 'border-emerald-500/40 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300'
                      : 'border-rose-500/40 bg-rose-500/10 text-rose-700 dark:text-rose-300'
                  }`}
                >
                  {userMsg.text}
                </div>
              )}
            </form>

            <div className="space-y-2 max-w-2xl">
              <div className="text-xs font-medium text-[var(--ink-muted)]">
                Existing Web Users ({users.length})
              </div>
              {users.length === 0 ? (
                <p className="rounded-xl border border-dashed border-[var(--border)] p-6 text-center text-xs text-[var(--ink-muted)]">
                  No web users created yet. Only the local desktop <code>superadmin</code> account is active.
                </p>
              ) : (
                <div className="space-y-2.5">
                  {users.map((u) => {
                    const perms = userMcpPerms[u.id] ?? {};
                    return (
                      <div
                        key={u.id}
                        className="rounded-xl border border-[var(--border)] bg-[var(--surface)] px-4 py-3 space-y-2.5"
                      >
                        <div className="flex items-center justify-between gap-2">
                          <div className="flex items-center gap-2.5">
                            <Shield className="h-4 w-4 text-[var(--ink-muted)]" />
                            <div>
                              <div className="text-xs font-medium">{u.username}</div>
                              <div className="font-mono text-[10px] text-[var(--ink-muted)]">{u.role}</div>
                            </div>
                          </div>
                          {u.id !== currentUser?.id && (
                            <button
                              type="button"
                              onClick={async () => {
                                if (window.confirm(`Delete user "${u.username}"?`)) {
                                  await api.deleteUser(u.id);
                                  loadUsers();
                                  onChanged();
                                }
                              }}
                              className="rounded-lg p-1.5 text-[var(--ink-muted)] hover:bg-rose-500/10 hover:text-rose-500 cursor-pointer"
                              title="Delete user"
                            >
                              <Trash2 className="h-3.5 w-3.5" />
                            </button>
                          )}
                        </div>

                        <div className="border-t border-[var(--border)]/70 pt-2 space-y-1.5">
                          <div className="flex items-center gap-1.5 text-[11px] font-medium text-[var(--ink-muted)]">
                            <Plug className="h-3 w-3" />
                            <span>MCP Server Access</span>
                          </div>
                          {mcpServers.length === 0 ? (
                            <p className="text-[11px] text-[var(--ink-muted)]">
                              No MCP servers configured yet. Add them in the MCP tab.
                            </p>
                          ) : (
                            <div className="flex flex-wrap gap-1.5">
                              {mcpServers.map((srv) => {
                                const allowed = perms[srv.name] ?? (u.role === 'admin' || u.role === 'superadmin');
                                const toggleKey = `${u.id}:${srv.name}`;
                                const isToggling = mcpPermBusyKey === toggleKey;
                                return (
                                  <button
                                    key={srv.name}
                                    type="button"
                                    disabled={isToggling}
                                    onClick={async () => {
                                      setMcpPermBusyKey(toggleKey);
                                      setUserMsg(null);
                                      try {
                                        const res = await api.updateUserMCPPermissions(u.id, {
                                          [srv.name]: !allowed,
                                        });
                                        setUserMcpPerms((prev) => ({
                                          ...prev,
                                          [u.id]: res.permissions ?? prev[u.id],
                                        }));
                                        onChanged();
                                      } catch (err) {
                                        setUserMsg({
                                          kind: 'err',
                                          text: err instanceof Error ? err.message : String(err),
                                        });
                                      } finally {
                                        setMcpPermBusyKey(null);
                                      }
                                    }}
                                    title={
                                      allowed
                                        ? `Allowed — click to forbid ${u.username} from using ${srv.name}`
                                        : `Forbidden — click to allow ${u.username} to use ${srv.name}`
                                    }
                                    className={`inline-flex items-center gap-1.5 rounded-lg border px-2.5 py-1 font-mono text-[11px] transition-colors cursor-pointer disabled:opacity-50 ${
                                      allowed
                                        ? 'border-emerald-500/40 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300'
                                        : 'border-rose-500/30 bg-rose-500/5 text-[var(--ink-muted)] line-through'
                                    }`}
                                  >
                                    <span
                                      className={`h-1.5 w-1.5 rounded-full ${
                                        allowed ? 'bg-emerald-500' : 'bg-rose-500/70'
                                      }`}
                                    />
                                    <span>{srv.name}</span>
                                    <span className="text-[9px] font-sans no-underline opacity-80">
                                      {allowed ? 'Allowed' : 'Forbidden'}
                                    </span>
                                  </button>
                                );
                              })}
                            </div>
                          )}
                        </div>
                      </div>
                    );
                  })}
                </div>
              )}
            </div>
          </div>
        ) : (
        <>

        {/* Default Model & Execution Mode Bar */}
        <div className="flex flex-wrap items-center justify-between gap-3 border-b border-[var(--border)] bg-[var(--surface)]/60 px-6 py-3">
          <div className="flex items-center gap-2">
            <span className="text-xs font-medium text-[var(--ink-muted)]">Default Model</span>
            {configuredModels.length > 0 ? (
              <ModelSelector
                options={configuredModels}
                value={defaults.provider && defaults.model ? `${defaults.provider}::${defaults.model}` : ''}
                favorites={favoriteModels}
                onChange={(prov, mod) => handleDefaultModelChange(`${prov}::${mod}`)}
                onToggleFavorite={(key) => onToggleFavoriteModel?.(key)}
                direction="down"
                placeholder="Select a default model…"
                buttonClassName="inline-flex min-w-[220px] max-w-[300px] items-center justify-between gap-1.5 rounded-xl border border-[var(--border)] bg-[var(--surface)] px-3 py-1.5 text-xs font-medium text-[var(--ink)] hover:border-[var(--ink)]/30 transition-colors cursor-pointer"
              />
            ) : (
              <span className="text-xs text-[var(--ink-muted)]">No models detected yet</span>
            )}
          </div>

          <div className="flex items-center gap-2">
            <span className="text-xs font-medium text-[var(--ink-muted)]">Execution Mode</span>
            <select
              value={defaults.execution_mode || 'external_only'}
              onChange={async (e) => {
                await api.updateDefaults({ execution_mode: e.target.value as ExecutionMode });
                onChanged();
              }}
              className="rounded-xl border border-[var(--border)] bg-[var(--surface)] px-3 py-1.5 text-xs font-medium text-[var(--ink)] focus:outline-none cursor-pointer"
            >
              <option value="prompt_each">Ask User on Every Tool / Python Call</option>
              <option value="external_only">Ask Only for External Resources</option>
              <option value="yolo">YOLO Mode (Fully Independent)</option>
              <option value="team_lead">Team Lead Authorization (In Teams)</option>
            </select>
          </div>

          <div className="flex items-center gap-2">
            <label
              className="inline-flex items-center gap-1.5 text-xs font-medium text-[var(--ink-muted)] cursor-pointer select-none"
              title="Limit maximum sequential tool rounds per turn (off by default)"
            >
              <input
                type="checkbox"
                checked={Boolean(defaults.tool_limit_enabled)}
                onChange={async (e) => {
                  await api.updateDefaults({ tool_limit_enabled: e.target.checked });
                  onChanged();
                }}
              />
              <span>Tool Limit</span>
            </label>
            {defaults.tool_limit_enabled ? (
              <input
                type="number"
                min={1}
                max={200}
                defaultValue={defaults.max_tool_iterations ?? 30}
                key={defaults.max_tool_iterations ?? 30}
                onBlur={async (e) => {
                  const v = Math.max(1, Math.min(200, Number(e.target.value) || 30));
                  if (v !== (defaults.max_tool_iterations ?? 30)) {
                    await api.updateDefaults({ max_tool_iterations: v });
                    onChanged();
                  }
                }}
                className="w-20 rounded-xl border border-[var(--border)] bg-[var(--surface)] px-2.5 py-1.5 font-mono text-xs text-[var(--ink)] focus:outline-none"
              />
            ) : (
              <span className="rounded-lg bg-[var(--surface-subtle)] px-2 py-1 text-[11px] text-[var(--ink-muted)]">
                Off
              </span>
            )}
          </div>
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

                {(selected.needs_api_key || selected.name === 'other') && (
                  <div className="space-y-1.5">
                    <label className="text-xs font-medium text-[var(--ink-muted)] flex items-center gap-1.5">
                      <KeyRound className="h-3.5 w-3.5" />
                      API Key{' '}
                      {!selected.needs_api_key && (
                        <span className="text-[var(--ink-muted)] font-normal">(optional)</span>
                      )}
                      {selected.has_key && <span className="text-emerald-600 dark:text-emerald-400">(saved)</span>}
                    </label>
                    <input
                      type="password"
                      value={apiKeyDraft}
                      onChange={(e) => setApiKeyDraft(e.target.value)}
                      placeholder={
                        selected.has_key
                          ? '•••••••••••••••• (leave blank to keep existing)'
                          : selected.needs_api_key
                          ? 'Paste your API key…'
                          : 'Optional API key (Bearer / x-api-key)…'
                      }
                      className="w-full rounded-xl border border-[var(--border)] bg-[var(--surface)] px-3.5 py-2.5 font-mono text-xs text-[var(--ink)] focus:outline-none focus:border-[var(--ink)]"
                    />
                  </div>
                )}

                {selected.name === 'other' && (
                  <div className="space-y-1.5">
                    <label className="text-xs font-medium text-[var(--ink-muted)]">
                      API Protocol
                    </label>
                    <select
                      value={protocolDraft}
                      onChange={(e) => setProtocolDraft(e.target.value as 'openai' | 'anthropic')}
                      className="w-full rounded-xl border border-[var(--border)] bg-[var(--surface)] px-3.5 py-2.5 text-xs text-[var(--ink)] focus:outline-none focus:border-[var(--ink)] cursor-pointer"
                    >
                      <option value="openai">OpenAI-compatible (/v1/models &amp; /chat/completions)</option>
                      <option value="anthropic">Anthropic-compatible (/v1/models &amp; /messages)</option>
                    </select>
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
                    placeholder={selected.name === 'other' ? 'https://api.example.com/v1' : undefined}
                    className="w-full rounded-xl border border-[var(--border)] bg-[var(--surface)] px-3.5 py-2.5 font-mono text-xs text-[var(--ink)] focus:outline-none focus:border-[var(--ink)]"
                  />
                  {selected.name === 'other' && (
                    <p className="text-[11px] text-[var(--ink-muted)]">
                      Enter any HTTPS endpoint exposing <code>/models</code>. For local/LAN HTTP servers, use the <strong>Local</strong> provider.
                    </p>
                  )}
                </div>

                <div className="flex flex-wrap items-center gap-2 pt-1">
                  <button
                    type="submit"
                    disabled={
                      busy ||
                      !baseUrlDraft.trim() ||
                      (selected.needs_api_key && !selected.has_key && !apiKeyDraft.trim())
                    }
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

                {/* Detected Models & Editable Pricing */}
                {selected.models.length > 0 && (() => {
                  const q = modelFilter.trim().toLowerCase();
                  const filteredModels = q
                    ? selected.models.filter((m) => m.id.toLowerCase().includes(q) || (m.name || '').toLowerCase().includes(q))
                    : selected.models;
                  const fmtRate = (v?: number) => {
                    if (!v || v <= 0) return '$0';
                    if (v < 0.01) return `$${v.toFixed(4)}`;
                    if (v < 1) return `$${v.toFixed(3).replace(/0+$/, '').replace(/\.$/, '')}`;
                    return `$${v.toFixed(2).replace(/\.00$/, '')}`;
                  };
                  return (
                    <div className="pt-2 space-y-2">
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <div className="text-xs font-medium text-[var(--ink-muted)]">
                          Detected Models &amp; Pricing ({selected.models.length}) · <span className="font-mono text-[10px]">USD / 1M tokens</span>
                        </div>
                        <div className="flex items-center gap-1.5">
                          <button
                            type="button"
                            disabled={pricingBusy}
                            onClick={async () => {
                              setPricingBusy(true);
                              setStatusMsg(null);
                              try {
                                const res = await api.syncLivePricing();
                                setStatusMsg({
                                  kind: 'ok',
                                  text: `Synced ${res.updated} live model prices (saved to ~/.tiamat/pricing.json).`,
                                });
                                onChanged();
                              } catch (err) {
                                setStatusMsg({
                                  kind: 'err',
                                  text: err instanceof Error ? err.message : String(err),
                                });
                              } finally {
                                setPricingBusy(false);
                              }
                            }}
                            className="inline-flex items-center gap-1 rounded-lg border border-[var(--border)] bg-[var(--surface)] px-2 py-1 text-[11px] font-medium hover:bg-[var(--surface-subtle)] disabled:opacity-40 cursor-pointer"
                            title="Fetch latest model pricing catalog from models.dev"
                          >
                            <RefreshCw className={`h-3 w-3 ${pricingBusy ? 'animate-spin' : ''}`} />
                            Sync Live Prices
                          </button>
                          <button
                            type="button"
                            disabled={pricingBusy}
                            onClick={async () => {
                              setPricingBusy(true);
                              setStatusMsg(null);
                              try {
                                await api.resetPricing();
                                setEditingPriceModelId(null);
                                setStatusMsg({
                                  kind: 'ok',
                                  text: 'Restored default shipped pricing table (~/.tiamat/pricing.json).',
                                });
                                onChanged();
                              } catch (err) {
                                setStatusMsg({
                                  kind: 'err',
                                  text: err instanceof Error ? err.message : String(err),
                                });
                              } finally {
                                setPricingBusy(false);
                              }
                            }}
                            className="rounded-lg border border-[var(--border)] px-2 py-1 text-[11px] text-[var(--ink-muted)] hover:text-[var(--ink)] disabled:opacity-40 cursor-pointer"
                            title="Restore premade default pricing file"
                          >
                            Reset Defaults
                          </button>
                        </div>
                      </div>

                      {selected.models.length > 6 && (
                        <input
                          type="text"
                          value={modelFilter}
                          onChange={(e) => setModelFilter(e.target.value)}
                          placeholder="Filter models to edit pricing…"
                          className="w-full rounded-xl border border-[var(--border)] bg-[var(--surface)] px-3 py-1.5 text-xs focus:outline-none focus:border-[var(--ink)]"
                        />
                      )}

                      <div className="max-h-60 overflow-y-auto rounded-xl border border-[var(--border)] bg-[var(--surface)] divide-y divide-[var(--border)]/60">
                        {filteredModels.map((m) => {
                          const isEditing = editingPriceModelId === m.id;
                          const hasRate = (m.input_cost_per_1m ?? 0) > 0 || (m.output_cost_per_1m ?? 0) > 0;
                          return (
                            <div key={m.id} className="px-3 py-2 text-xs">
                              <div className="flex items-center justify-between gap-2">
                                <div className="flex items-center gap-1.5 min-w-0">
                                  <span className="font-mono text-[11px] truncate" title={m.id}>
                                    {m.id}
                                  </span>
                                  {m.custom_price && (
                                    <span className="shrink-0 rounded bg-sky-500/15 px-1.5 py-0.2 text-[9px] font-medium text-sky-600 dark:text-sky-300">
                                      custom
                                    </span>
                                  )}
                                </div>
                                <div className="flex items-center gap-2 shrink-0">
                                  <span className="font-mono text-[10px] text-[var(--ink-muted)]">
                                    {hasRate || m.custom_price
                                      ? `In ${fmtRate(m.input_cost_per_1m)} · Out ${fmtRate(m.output_cost_per_1m)}`
                                      : 'Free / unset'}
                                  </span>
                                  <button
                                    type="button"
                                    onClick={() => {
                                      if (isEditing) {
                                        setEditingPriceModelId(null);
                                      } else {
                                        setEditingPriceModelId(m.id);
                                        setPriceInDraft(String(m.input_cost_per_1m ?? 0));
                                        setPriceCachedDraft(String(m.cached_input_cost_per_1m ?? 0));
                                        setPriceOutDraft(String(m.output_cost_per_1m ?? 0));
                                      }
                                    }}
                                    className="rounded-md border border-[var(--border)] px-2 py-0.5 text-[10px] text-[var(--ink-muted)] hover:text-[var(--ink)] hover:bg-[var(--surface-subtle)] cursor-pointer"
                                  >
                                    {isEditing ? 'Cancel' : 'Edit'}
                                  </button>
                                </div>
                              </div>
                              {isEditing && (
                                <div className="mt-2 flex flex-wrap items-end gap-2 rounded-lg bg-[var(--bg)] p-2 border border-[var(--border)]">
                                  <label className="flex flex-col gap-0.5 text-[10px] text-[var(--ink-muted)]">
                                    <span>Input $/1M</span>
                                    <input
                                      type="number"
                                      step="any"
                                      min="0"
                                      value={priceInDraft}
                                      onChange={(e) => setPriceInDraft(e.target.value)}
                                      className="w-24 rounded-lg border border-[var(--border)] bg-[var(--surface)] px-2 py-1 font-mono text-[11px] text-[var(--ink)] focus:outline-none"
                                    />
                                  </label>
                                  <label className="flex flex-col gap-0.5 text-[10px] text-[var(--ink-muted)]">
                                    <span>Cached $/1M</span>
                                    <input
                                      type="number"
                                      step="any"
                                      min="0"
                                      value={priceCachedDraft}
                                      onChange={(e) => setPriceCachedDraft(e.target.value)}
                                      className="w-24 rounded-lg border border-[var(--border)] bg-[var(--surface)] px-2 py-1 font-mono text-[11px] text-[var(--ink)] focus:outline-none"
                                    />
                                  </label>
                                  <label className="flex flex-col gap-0.5 text-[10px] text-[var(--ink-muted)]">
                                    <span>Output $/1M</span>
                                    <input
                                      type="number"
                                      step="any"
                                      min="0"
                                      value={priceOutDraft}
                                      onChange={(e) => setPriceOutDraft(e.target.value)}
                                      className="w-24 rounded-lg border border-[var(--border)] bg-[var(--surface)] px-2 py-1 font-mono text-[11px] text-[var(--ink)] focus:outline-none"
                                    />
                                  </label>
                                  <button
                                    type="button"
                                    disabled={pricingBusy}
                                    onClick={async () => {
                                      setPricingBusy(true);
                                      setStatusMsg(null);
                                      try {
                                        await api.updateProviderModelPricing(selected.name, {
                                          model_id: m.id,
                                          input_cost_per_1m: Math.max(0, Number(priceInDraft) || 0),
                                          cached_input_cost_per_1m: Math.max(0, Number(priceCachedDraft) || 0),
                                          output_cost_per_1m: Math.max(0, Number(priceOutDraft) || 0),
                                        });
                                        setEditingPriceModelId(null);
                                        setStatusMsg({ kind: 'ok', text: `Saved custom pricing for ${m.id}.` });
                                        onChanged();
                                      } catch (err) {
                                        setStatusMsg({
                                          kind: 'err',
                                          text: err instanceof Error ? err.message : String(err),
                                        });
                                      } finally {
                                        setPricingBusy(false);
                                      }
                                    }}
                                    className="rounded-lg bg-[var(--ink)] px-3 py-1 text-[11px] font-medium text-[var(--bg)] hover:opacity-90 disabled:opacity-40 cursor-pointer"
                                  >
                                    Save
                                  </button>
                                </div>
                              )}
                            </div>
                          );
                        })}
                      </div>
                      <p className="text-[10px] text-[var(--ink-muted)]">
                        Pricing is stored in <code>~/.tiamat/pricing.json</code> and applies to new turns &amp; Swarm workers.
                      </p>
                    </div>
                  );
                })()}
              </form>
            </div>
          )}
        </div>
        </>
        )}
      </div>
    </div>
  );
};
