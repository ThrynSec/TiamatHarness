import React, { useEffect, useState } from 'react';
import { CheckSquare, GitBranch, Globe, Lock, MessageCircle, Plug, Save, Square, Trash2, Users, X } from 'lucide-react';
import { api } from '../api';
import type { AvatarEyes, AvatarHead, AvatarPalette, AvatarState, BotSnapshot, MCPServerStatus, ProviderConfig, User } from '../types';
import { EYE_SHAPES, HEAD_SHAPES, PALETTE_HEX, ProceduralAvatar } from './ProceduralAvatar';
import { SwarmModelsChecklist } from './SwarmModelsChecklist';

const BRAIN_FILES = ['SOUL.md', 'HEARTBEAT.md', 'MEMORY.md', 'SKILLS.md', 'bot.yaml'] as const;
type BrainFile = (typeof BRAIN_FILES)[number];

interface BotStudioDrawerProps {
  bot: BotSnapshot | null;
  providers?: ProviderConfig[];
  globalSwarmModels?: string[];
  onClose: () => void;
  onUpdated: (updated: BotSnapshot) => void;
  onDeleted?: (botId: string) => void;
  onOpenDiscord?: (bot: BotSnapshot) => void;
}

function yamlScalar(v: string): string {
  if (/^[a-zA-Z0-9._/-]+$/.test(v) && !/^(true|false|null|yes|no|on|off|~)$/i.test(v)) {
    return v;
  }
  return JSON.stringify(v);
}

function serializeBotYaml(bot: BotSnapshot): string {
  const lines = [
    `id: ${yamlScalar(bot.config.id)}`,
    `name: ${yamlScalar(bot.config.name)}`,
  ];
  if (bot.config.owner_id) lines.push(`owner_id: ${yamlScalar(bot.config.owner_id)}`);
  lines.push(`visibility: ${yamlScalar(bot.config.visibility || 'private')}`);
  if (bot.config.shared_with && bot.config.shared_with.length > 0) {
    lines.push('shared_with:');
    for (const uid of bot.config.shared_with) {
      lines.push(`  - ${yamlScalar(uid)}`);
    }
  }
  if (bot.config.provider) lines.push(`provider: ${yamlScalar(bot.config.provider)}`);
  if (bot.config.model) lines.push(`model: ${yamlScalar(bot.config.model)}`);
  lines.push('avatar:');
  lines.push(`  palette: ${yamlScalar(bot.config.avatar?.palette || 'warm_sage')}`);
  lines.push(`  head: ${yamlScalar(bot.config.avatar?.head || 'horned')}`);
  lines.push(`  eyes: ${yamlScalar(bot.config.avatar?.eyes || 'dots')}`);
  if (bot.config.mcp_allowlist && bot.config.mcp_allowlist.length > 0) {
    lines.push('mcp_allowlist:');
    for (const item of bot.config.mcp_allowlist) {
      lines.push(`  - ${yamlScalar(item)}`);
    }
  }
  if (Array.isArray(bot.config.builtin_allowlist)) {
    if (bot.config.builtin_allowlist.length === 0) {
      lines.push('builtin_allowlist: []');
    } else {
      lines.push('builtin_allowlist:');
      for (const item of bot.config.builtin_allowlist) {
        lines.push(`  - ${yamlScalar(item)}`);
      }
    }
  }
  if (bot.config.swarm_allowed_models && bot.config.swarm_allowed_models.length > 0) {
    lines.push('swarm_allowed_models:');
    for (const item of bot.config.swarm_allowed_models) {
      lines.push(`  - ${yamlScalar(item)}`);
    }
  }
  return lines.join('\n') + '\n';
}

export const BotStudioDrawer: React.FC<BotStudioDrawerProps> = ({
  bot,
  providers = [],
  globalSwarmModels = [],
  onClose,
  onUpdated,
  onDeleted,
  onOpenDiscord,
}) => {
  const [activeFile, setActiveFile] = useState<BrainFile>('SOUL.md');
  const [draft, setDraft] = useState('');
  const [previewState, setPreviewState] = useState<AvatarState>('idle');
  const [saving, setSaving] = useState(false);
  const [savedNotice, setSavedNotice] = useState(false);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [allUsers, setAllUsers] = useState<User[]>([]);
  const [mcpServers, setMcpServers] = useState<MCPServerStatus[]>([]);
  const [mcpUserPerms, setMcpUserPerms] = useState<Record<string, boolean>>({});
  const [mcpBusy, setMcpBusy] = useState(false);

  useEffect(() => {
    if (!bot) return;
    api
      .listUsers()
      .then((res) => setAllUsers(res.users ?? []))
      .catch(() => {});
    api
      .listMCPServers()
      .then((res) => {
        setMcpServers(res.servers ?? []);
        setMcpUserPerms(res.user_permissions ?? {});
      })
      .catch(() => {});
  }, [bot?.id]);

  useEffect(() => {
    setConfirmDelete(false);
    if (!bot) return;
    switch (activeFile) {
      case 'SOUL.md':
        setDraft(bot.soul || '');
        break;
      case 'HEARTBEAT.md':
        setDraft(bot.heartbeat || '');
        break;
      case 'MEMORY.md':
        setDraft(bot.memory || '');
        break;
      case 'SKILLS.md':
        setDraft(bot.skills || '');
        break;
      case 'bot.yaml':
        setDraft(serializeBotYaml(bot));
        break;
    }
  }, [bot, activeFile]);

  if (!bot) return null;

  const handleSave = async () => {
    setSaving(true);
    try {
      const updated = await api.updateBotFile(bot.id, activeFile, draft);
      onUpdated(updated);
      setSavedNotice(true);
      setTimeout(() => setSavedNotice(false), 1800);
    } finally {
      setSaving(false);
    }
  };

  const handleAvatarChange = async (palette: AvatarPalette, head: AvatarHead, eyes: AvatarEyes) => {
    const updated = await api.updateBotSettings(bot.id, {
      avatar: { palette, head, eyes },
    });
    if (updated && updated.config) onUpdated(updated);
  };

  const handleVisibilityChange = async (visibility: 'private' | 'public' | 'shared', sharedWith: string[]) => {
    const updated = await api.updateBotSettings(bot.id, {
      visibility,
      shared_with: sharedWith,
    });
    if (updated && updated.config) onUpdated(updated);
  };

  const currentVisibility = (bot.config.visibility as 'private' | 'public' | 'shared') || 'private';
  const currentSharedWith = bot.config.shared_with ?? [];

  const currentPalette = (bot.config.avatar?.palette as AvatarPalette) || 'warm_sage';
  const currentHead = (bot.config.avatar?.head as AvatarHead) || 'horned';
  const currentEyes = (bot.config.avatar?.eyes as AvatarEyes) || 'dots';

  return (
    <div className="fixed inset-0 z-50 flex justify-end bg-black/25 backdrop-blur-[1px]">
      <div className="flex h-full w-full max-w-4xl flex-col border-l border-[var(--border)] bg-[var(--bg)] shadow-2xl">
        {/* Header */}
        <div className="flex items-center justify-between border-b border-[var(--border)] px-6 py-4">
          <div className="flex items-center gap-3">
            <ProceduralAvatar
              botId={bot.id}
              palette={currentPalette}
              head={currentHead}
              eyes={currentEyes}
              state={previewState}
              size={40}
            />
            <div>
              <h2 className="font-serif text-2xl leading-tight">{bot.config.name}</h2>
              <p className="text-xs font-mono text-[var(--ink-muted)]">~/.tiamat/bots/{bot.id}/</p>
            </div>
          </div>
          <div className="flex items-center gap-2">
            {onOpenDiscord && (
              <button
                type="button"
                onClick={() => onOpenDiscord(bot)}
                className="inline-flex items-center gap-1.5 rounded-lg border border-indigo-500/35 bg-indigo-500/10 px-2.5 py-1.5 text-xs font-medium text-indigo-600 dark:text-indigo-300 hover:bg-indigo-500/20 cursor-pointer"
                title="Connect this bot to Discord"
              >
                <MessageCircle className="h-3.5 w-3.5" />
                {bot.config.discord?.enabled ? 'Discord' : 'Connect Discord'}
              </button>
            )}
            {confirmDelete ? (
              <div className="flex items-center gap-1.5">
                <button
                  type="button"
                  onClick={async () => {
                    await api.deleteBot(bot.id);
                    onDeleted?.(bot.id);
                    onClose();
                  }}
                  className="rounded-lg bg-rose-600 px-2.5 py-1.5 text-xs font-medium text-white hover:bg-rose-700 cursor-pointer"
                >
                  Confirm Delete
                </button>
                <button
                  type="button"
                  onClick={() => setConfirmDelete(false)}
                  className="rounded-lg border border-[var(--border)] px-2.5 py-1.5 text-xs text-[var(--ink-muted)] cursor-pointer"
                >
                  Cancel
                </button>
              </div>
            ) : (
              <button
                type="button"
                onClick={() => setConfirmDelete(true)}
                className="inline-flex items-center gap-1.5 rounded-lg border border-rose-500/30 px-2.5 py-1.5 text-xs font-medium text-rose-600 dark:text-rose-400 hover:bg-rose-500/10 cursor-pointer"
                title="Delete Bot"
              >
                <Trash2 className="h-3.5 w-3.5" /> Delete
              </button>
            )}
            <button
              type="button"
              onClick={onClose}
              className="rounded-lg p-2 text-[var(--ink-muted)] hover:bg-[var(--surface-subtle)] hover:text-[var(--ink)] cursor-pointer"
            >
              <X className="h-5 w-5" />
            </button>
          </div>
        </div>

        {/* Split Body */}
        <div className="flex flex-1 min-h-0">
          {/* Left: Interactive 5x5 Avatar Studio */}
          <div className="w-72 shrink-0 border-r border-[var(--border)] p-5 overflow-y-auto space-y-6 bg-[var(--surface)]/50">
            <div className="flex flex-col items-center rounded-2xl border border-[var(--border)] bg-[var(--surface)] p-6">
              <ProceduralAvatar
                botId={bot.id}
                palette={currentPalette}
                head={currentHead}
                eyes={currentEyes}
                state={previewState}
                size={96}
              />
              <div className="mt-4 flex flex-wrap justify-center gap-1.5">
                {(['idle', 'thinking', 'answering', 'error'] as AvatarState[]).map((st) => (
                  <button
                    key={st}
                    type="button"
                    onClick={() => setPreviewState(st)}
                    className={`rounded-full px-2.5 py-1 text-[11px] font-medium transition-colors cursor-pointer ${
                      previewState === st
                        ? 'bg-[var(--ink)] text-[var(--bg)]'
                        : 'bg-[var(--surface-subtle)] text-[var(--ink-muted)] hover:text-[var(--ink)]'
                    }`}
                  >
                    {st}
                  </button>
                ))}
              </div>
            </div>

            <div>
              <div className="text-xs font-medium text-[var(--ink-muted)] mb-2">Dragon Color</div>
              <div className="grid grid-cols-5 gap-2.5">
                {(Object.keys(PALETTE_HEX) as AvatarPalette[]).map((p) => (
                  <button
                    key={p}
                    type="button"
                    title={PALETTE_HEX[p].label}
                    onClick={() => handleAvatarChange(p, currentHead, currentEyes)}
                    className={`h-7 w-7 rounded-full transition-transform cursor-pointer ${
                      currentPalette === p ? 'ring-2 ring-[var(--ink)] ring-offset-2 ring-offset-[var(--bg)] scale-110' : 'hover:scale-105'
                    }`}
                    style={{ backgroundColor: PALETTE_HEX[p].fill }}
                  />
                ))}
              </div>
            </div>

            <div>
              <div className="text-xs font-medium text-[var(--ink-muted)] mb-2">Dragon Head Shape</div>
              <div className="grid grid-cols-2 gap-1.5">
                {HEAD_SHAPES.map((hd) => (
                  <button
                    key={hd.id}
                    type="button"
                    onClick={() => handleAvatarChange(currentPalette, hd.id, currentEyes)}
                    className={`rounded-lg border px-2.5 py-1.5 text-xs text-left transition-colors cursor-pointer ${
                      currentHead === hd.id
                        ? 'border-[var(--ink)] bg-[var(--surface)] font-medium'
                        : 'border-[var(--border)] text-[var(--ink-muted)] hover:text-[var(--ink)]'
                    }`}
                  >
                    {hd.label}
                  </button>
                ))}
              </div>
            </div>

            <div>
              <div className="text-xs font-medium text-[var(--ink-muted)] mb-2">Eye Shape</div>
              <div className="grid grid-cols-2 gap-1.5">
                {EYE_SHAPES.map((e) => (
                  <button
                    key={e.id}
                    type="button"
                    onClick={() => handleAvatarChange(currentPalette, currentHead, e.id)}
                    className={`rounded-lg border px-2.5 py-1.5 text-xs text-left transition-colors cursor-pointer ${
                      currentEyes === e.id
                        ? 'border-[var(--ink)] bg-[var(--surface)] font-medium'
                        : 'border-[var(--border)] text-[var(--ink-muted)] hover:text-[var(--ink)]'
                    }`}
                  >
                    {e.label}
                  </button>
                ))}
              </div>
            </div>

            <div className="pt-2 border-t border-[var(--border)] space-y-2">
              <div className="text-xs font-medium text-[var(--ink-muted)]">Visibility &amp; Sharing</div>
              <div className="grid grid-cols-3 gap-1 text-[11px]">
                {(
                  [
                    { id: 'private', label: 'Private', icon: Lock },
                    { id: 'public', label: 'Public', icon: Globe },
                    { id: 'shared', label: 'Shared', icon: Users },
                  ] as const
                ).map(({ id, label, icon: Icon }) => (
                  <button
                    key={id}
                    type="button"
                    onClick={() => handleVisibilityChange(id, currentSharedWith)}
                    className={`flex items-center justify-center gap-1 rounded-lg border py-1.5 font-medium transition-colors cursor-pointer ${
                      currentVisibility === id
                        ? 'border-[var(--ink)] bg-[var(--surface)] text-[var(--ink)]'
                        : 'border-[var(--border)] text-[var(--ink-muted)] hover:text-[var(--ink)]'
                    }`}
                  >
                    <Icon className="h-3 w-3" />
                    {label}
                  </button>
                ))}
              </div>
              {currentVisibility === 'shared' && (
                <div className="space-y-1 pt-1">
                  {allUsers.length === 0 ? (
                    <p className="text-[11px] text-[var(--ink-muted)]">
                      Create users in Settings → Users to share this bot.
                    </p>
                  ) : (
                    allUsers.map((u) => {
                      const checked = currentSharedWith.includes(u.id) || currentSharedWith.includes(u.username);
                      return (
                        <label
                          key={u.id}
                          className="flex items-center gap-2 rounded-lg px-2 py-1 text-xs hover:bg-[var(--surface-subtle)] cursor-pointer"
                        >
                          <input
                            type="checkbox"
                            checked={checked}
                            onChange={() => {
                              const next = checked
                                ? currentSharedWith.filter((x) => x !== u.id && x !== u.username)
                                : [...currentSharedWith, u.id];
                              handleVisibilityChange('shared', next);
                            }}
                          />
                          <span className="truncate">{u.username}</span>
                        </label>
                      );
                    })
                  )}
                </div>
              )}
            </div>

            {/* Per-Bot Swarm Models Checklist */}
            <div className="pt-2 border-t border-[var(--border)] space-y-2">
              <div className="flex items-center justify-between gap-2">
                <div className="inline-flex items-center gap-1.5 text-xs font-medium text-[var(--ink-muted)]">
                  <GitBranch className="h-3.5 w-3.5" /> Swarm Models
                </div>
                {(bot.config.swarm_allowed_models?.length ?? 0) > 0 ? (
                  <button
                    type="button"
                    onClick={async () => {
                      const updated = await api.updateBotSwarmModels(bot.id, []);
                      onUpdated(updated);
                    }}
                    className="text-[10px] text-[var(--ink-muted)] hover:text-[var(--ink)] underline cursor-pointer"
                  >
                    Use global default
                  </button>
                ) : (
                  <span className="text-[10px] text-[var(--ink-muted)]">
                    {globalSwarmModels.length > 0
                      ? `Inheriting ${globalSwarmModels.length} global`
                      : 'Default model'}
                  </span>
                )}
              </div>
              <SwarmModelsChecklist
                compact
                providers={providers}
                selected={bot.config.swarm_allowed_models ?? []}
                onChange={async (next) => {
                  const updated = await api.updateBotSwarmModels(bot.id, next);
                  onUpdated(updated);
                }}
              />
            </div>

            {/* Per-Bot MCP Servers Access (MCP by MCP) */}
            <div className="pt-2 border-t border-[var(--border)] space-y-2">
              <div className="flex items-center justify-between gap-2">
                <div className="inline-flex items-center gap-1.5 text-xs font-medium text-[var(--ink-muted)]">
                  <Plug className="h-3.5 w-3.5" /> MCP Servers
                </div>
                <span className="text-[10px] text-[var(--ink-muted)]">
                  {(bot.config.mcp_allowlist ?? []).length} enabled
                </span>
              </div>
              {mcpServers.length === 0 ? (
                <p className="text-[11px] text-[var(--ink-muted)]">
                  No MCP servers connected yet. Add them in Settings → MCP Servers.
                </p>
              ) : (
                <div className="space-y-1">
                  {mcpServers.map((srv) => {
                    const current = bot.config.mcp_allowlist ?? [];
                    const hasWildcard = current.includes('*');
                    const checked = hasWildcard || current.includes(srv.name);
                    return (
                      <button
                        key={srv.name}
                        type="button"
                        disabled={mcpBusy}
                        onClick={async () => {
                          setMcpBusy(true);
                          try {
                            let next: string[];
                            if (checked) {
                              if (hasWildcard) {
                                // Expand wildcard to all other servers except this one
                                next = mcpServers.map((s) => s.name).filter((n) => n !== srv.name);
                              } else {
                                next = current.filter(
                                  (x) => x !== srv.name && !x.startsWith(`${srv.name}__`)
                                );
                              }
                            } else {
                              next = [...current, srv.name];
                            }
                            const updated = await api.updateBotMCPAllowlist(bot.id, next);
                            if (updated && updated.config) onUpdated(updated);
                          } finally {
                            setMcpBusy(false);
                          }
                        }}
                        className={`flex w-full items-center justify-between gap-2 rounded-lg border px-2.5 py-1.5 text-left text-xs transition-colors cursor-pointer disabled:opacity-50 ${
                          checked
                            ? 'border-[var(--ink)]/30 bg-[var(--surface)] text-[var(--ink)] font-medium'
                            : 'border-[var(--border)] text-[var(--ink-muted)] hover:bg-[var(--surface-subtle)]/60 hover:text-[var(--ink)]'
                        }`}
                      >
                        <div className="flex items-center gap-2 min-w-0">
                          {checked ? (
                            <CheckSquare className="h-3.5 w-3.5 shrink-0 text-emerald-500" />
                          ) : (
                            <Square className="h-3.5 w-3.5 shrink-0 opacity-50" />
                          )}
                          <span className="truncate font-mono text-[11px]">{srv.name}</span>
                        </div>
                        <div className="flex items-center gap-1.5 shrink-0">
                          {mcpUserPerms[srv.name] === false && (
                            <span
                              title="Disabled for your user account by an admin"
                              className="rounded-full bg-amber-500/15 px-1.5 py-0.5 text-[9px] font-medium text-amber-600 dark:text-amber-400"
                            >
                              User blocked
                            </span>
                          )}
                          <span
                            className={`rounded-full px-1.5 py-0.5 text-[9px] font-medium ${
                              srv.status === 'connected'
                                ? 'bg-emerald-500/15 text-emerald-600 dark:text-emerald-400'
                                : 'bg-rose-500/15 text-rose-600 dark:text-rose-400'
                            }`}
                          >
                            {srv.status === 'connected' ? `${srv.tool_count} tools` : srv.status}
                          </span>
                        </div>
                      </button>
                    );
                  })}
                </div>
              )}
            </div>
          </div>

          {/* Right: Markdown & YAML Editor */}
          <div className="flex flex-1 flex-col min-w-0">
            <div className="flex items-center justify-between gap-3 border-b border-[var(--border)] px-4 pt-2.5 pb-1.5">
              <div className="flex items-center gap-0.5 min-w-0 flex-wrap">
                {BRAIN_FILES.map((f) => (
                  <button
                    key={f}
                    type="button"
                    onClick={() => setActiveFile(f)}
                    className={`px-2.5 py-1.5 text-xs font-mono whitespace-nowrap border-b-2 transition-colors cursor-pointer ${
                      activeFile === f
                        ? 'border-[var(--ink)] text-[var(--ink)] font-medium'
                        : 'border-transparent text-[var(--ink-muted)] hover:text-[var(--ink)]'
                    }`}
                  >
                    {f}
                  </button>
                ))}
              </div>
              <button
                type="button"
                disabled={saving}
                onClick={handleSave}
                className="shrink-0 whitespace-nowrap inline-flex items-center gap-1.5 rounded-lg bg-[var(--ink)] px-3 py-1.5 text-xs font-medium text-[var(--bg)] hover:opacity-90 disabled:opacity-50 cursor-pointer"
              >
                <Save className="h-3.5 w-3.5 shrink-0" />
                <span>{savedNotice ? 'Saved!' : saving ? 'Saving…' : 'Save & Reload'}</span>
              </button>
            </div>
            <textarea
              value={draft}
              onChange={(e) => setDraft(e.target.value)}
              spellCheck={false}
              className="flex-1 w-full resize-none bg-transparent p-5 font-mono text-[13px] leading-relaxed text-[var(--ink)] focus:outline-none"
            />
          </div>
        </div>
      </div>
    </div>
  );
};
