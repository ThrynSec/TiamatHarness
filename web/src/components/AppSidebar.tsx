import React from 'react';
import {
  Bot,
  ExternalLink,
  Globe,
  LogOut,
  MessageSquare,
  Moon,
  PanelLeftClose,
  Plus,
  Settings,
  SlidersHorizontal,
  Sun,
  Trash2,
  Users,
} from 'lucide-react';
import type { AvatarState, BotSnapshot, Session, TeamConfig, User } from '../types';
import { ProceduralAvatar } from './ProceduralAvatar';

export type SidebarTab = 'bots' | 'teams' | 'sessions';

interface Props {
  dark: boolean;
  sidebarTab: SidebarTab;
  onChangeTab: (tab: SidebarTab) => void;
  onOpenSettings: () => void;
  onToggleTheme: () => void;
  onCollapse: () => void;
  bots: BotSnapshot[];
  remoteBots: BotSnapshot[];
  botById: Map<string, BotSnapshot>;
  teams: TeamConfig[];
  sessions: Session[];
  avatarStates: Record<string, AvatarState>;
  selectedBotId: string;
  activeSessionId: string;
  activeRemoteId: string;
  currentUser: User | null;
  officeEnabled?: boolean;
  onOpenOffice?: () => void;
  onOpenCreateBot: () => void;
  onOpenBotMeta: (botId: string, remoteId?: string) => void;
  onOpenBotStudio: (bot: BotSnapshot) => void;
  onStartNewBotSession: (botId: string, remoteId?: string) => void;
  onDeleteBot: (botId: string) => void;
  onOpenCreateTeam: () => void;
  onOpenTeamMeta: (teamId: string) => void;
  onStartNewTeamSession: (team: TeamConfig) => void;
  onEditTeam: (team: TeamConfig) => void;
  onDeleteTeam: (team: TeamConfig) => void;
  onOpenNewSessionModal: () => void;
  onSelectSession: (session: Session) => void;
  onDeleteSession: (session: Session) => void;
  onSignOut: () => void;
}

export const AppSidebar: React.FC<Props> = ({
  dark,
  sidebarTab,
  onChangeTab,
  onOpenSettings,
  onToggleTheme,
  onCollapse,
  bots,
  remoteBots,
  botById,
  teams,
  sessions,
  avatarStates,
  selectedBotId,
  activeSessionId,
  activeRemoteId,
  currentUser,
  officeEnabled = false,
  onOpenOffice,
  onOpenCreateBot,
  onOpenBotMeta,
  onOpenBotStudio,
  onStartNewBotSession,
  onDeleteBot,
  onOpenCreateTeam,
  onOpenTeamMeta,
  onStartNewTeamSession,
  onEditTeam,
  onDeleteTeam,
  onOpenNewSessionModal,
  onSelectSession,
  onDeleteSession,
  onSignOut,
}) => (
  <aside className="flex w-72 shrink-0 flex-col border-r border-[var(--border)] bg-[var(--surface)]/70">
    <div className="flex items-center justify-between px-4 py-3.5 border-b border-[var(--border)]">
      <div className="flex items-center gap-2.5">
        <img src="/logo.png" alt="Tiamat Harness" className="h-7 w-7 object-contain" />
        <span className="font-serif text-xl tracking-tight">Tiamat</span>
      </div>
      <div className="flex items-center gap-1">
        <button
          type="button"
          onClick={onOpenSettings}
          className="rounded-lg p-1.5 text-[var(--ink-muted)] hover:bg-[var(--surface-subtle)] hover:text-[var(--ink)] cursor-pointer"
          title="Settings & API Providers"
        >
          <Settings className="h-4 w-4" />
        </button>
        <button
          type="button"
          onClick={onToggleTheme}
          className="rounded-lg p-1.5 text-[var(--ink-muted)] hover:bg-[var(--surface-subtle)] hover:text-[var(--ink)] cursor-pointer"
          title="Toggle theme"
        >
          {dark ? <Sun className="h-4 w-4" /> : <Moon className="h-4 w-4" />}
        </button>
        <button
          type="button"
          onClick={onCollapse}
          className="rounded-lg p-1.5 text-[var(--ink-muted)] hover:bg-[var(--surface-subtle)] hover:text-[var(--ink)] cursor-pointer"
          title="Collapse sidebar"
        >
          <PanelLeftClose className="h-4 w-4" />
        </button>
      </div>
    </div>

    {/* Sidebar Tabs */}
    <div className="grid grid-cols-3 gap-1 p-2 border-b border-[var(--border)] text-xs">
      {(
        [
          { id: 'bots', label: 'Bots', icon: Bot },
          { id: 'teams', label: 'Teams', icon: Users },
          { id: 'sessions', label: 'Sessions', icon: MessageSquare },
        ] as const
      ).map(({ id, label, icon: Icon }) => (
        <button
          key={id}
          type="button"
          onClick={() => onChangeTab(id)}
          className={`flex items-center justify-center gap-1.5 rounded-lg py-1.5 font-medium transition-colors cursor-pointer ${
            sidebarTab === id
              ? 'bg-[var(--surface-subtle)] text-[var(--ink)]'
              : 'text-[var(--ink-muted)] hover:text-[var(--ink)]'
          }`}
        >
          <Icon className="h-3.5 w-3.5" />
          {label}
        </button>
      ))}
    </div>

    {/* Sidebar Content */}
    <div className="flex-1 overflow-y-auto p-3 space-y-1.5">
      {sidebarTab === 'bots' && (
        <>
          <button
            type="button"
            onClick={onOpenCreateBot}
            className="mb-2 flex w-full items-center justify-center gap-1.5 rounded-xl border border-dashed border-[var(--border)] py-2 text-xs font-medium text-[var(--ink-muted)] hover:border-[var(--ink)] hover:text-[var(--ink)] transition-colors cursor-pointer"
          >
            <Plus className="h-3.5 w-3.5" /> New Bot
          </button>
          {bots.length === 0 && remoteBots.length === 0 && (
            <p className="px-2 py-6 text-center text-xs text-[var(--ink-muted)]">
              No persistent bots yet. Create one or connect a remote server in Settings.
            </p>
          )}
          {bots.map((b) => {
            const isSelected = !activeRemoteId && selectedBotId === b.id;
            const st = avatarStates[b.id] || 'idle';
            return (
              <div
                key={b.id}
                onClick={() => onOpenBotMeta(b.id)}
                title={`Open Meta Session with ${b.config.name} (knows all your sessions with them)`}
                className={`group flex items-center gap-2.5 rounded-xl px-2.5 py-2 cursor-pointer transition-colors ${
                  isSelected
                    ? 'bg-[var(--surface-subtle)]'
                    : 'hover:bg-[var(--surface-subtle)]/70'
                }`}
              >
                <ProceduralAvatar
                  botId={b.id}
                  palette={b.config.avatar?.palette}
                  head={b.config.avatar?.head}
                  eyes={b.config.avatar?.eyes}
                  state={st}
                  size={32}
                />
                <div className="min-w-0 flex-1">
                  <div className="flex items-center gap-1.5">
                    <span className="truncate text-sm font-medium">{b.config.name}</span>
                    {b.config.discord?.enabled && (
                      <span className="rounded bg-indigo-500/15 px-1.5 py-0.5 text-[10px] font-medium text-indigo-600 dark:text-indigo-300">
                        Discord
                      </span>
                    )}
                  </div>
                  <div className="truncate font-mono text-[11px] text-[var(--ink-muted)]">{b.id}</div>
                </div>
                <button
                  type="button"
                  onClick={(ev) => {
                    ev.stopPropagation();
                    onOpenBotStudio(b);
                  }}
                  title="Open Bot Studio"
                  className="opacity-0 group-hover:opacity-100 rounded-lg p-1.5 text-[var(--ink-muted)] hover:bg-[var(--surface)] hover:text-[var(--ink)] transition-opacity cursor-pointer"
                >
                  <SlidersHorizontal className="h-3.5 w-3.5" />
                </button>
                <button
                  type="button"
                  onClick={(ev) => {
                    ev.stopPropagation();
                    onStartNewBotSession(b.id);
                  }}
                  title="New chat with this bot"
                  className="opacity-0 group-hover:opacity-100 rounded-lg p-1.5 text-[var(--ink-muted)] hover:bg-[var(--surface)] hover:text-[var(--ink)] transition-opacity cursor-pointer"
                >
                  <Plus className="h-3.5 w-3.5" />
                </button>
                <button
                  type="button"
                  onClick={(ev) => {
                    ev.stopPropagation();
                    if (window.confirm(`Delete bot "${b.config.name}"? This removes ~/.tiamat/bots/${b.id}.`)) {
                      onDeleteBot(b.id);
                    }
                  }}
                  title="Delete bot"
                  className="opacity-0 group-hover:opacity-100 rounded-lg p-1.5 text-[var(--ink-muted)] hover:bg-[var(--surface)] hover:text-rose-500 transition-opacity cursor-pointer"
                >
                  <Trash2 className="h-3.5 w-3.5" />
                </button>
              </div>
            );
          })}

          {remoteBots.length > 0 && (
            <div className="pt-2 mt-2 border-t border-[var(--border)]/70 space-y-1.5">
              <div className="flex items-center gap-1.5 px-2 text-[10px] font-semibold uppercase tracking-wider text-[var(--ink-muted)]">
                <Globe className="h-3 w-3" /> Remote Bots
              </div>
              {remoteBots.map((rb) => {
                const isSelected = activeRemoteId === rb.remote_id && selectedBotId === rb.id;
                const st = avatarStates[rb.id] || 'idle';
                return (
                  <div
                    key={`${rb.remote_id}:${rb.id}`}
                    onClick={() => onOpenBotMeta(rb.id, rb.remote_id)}
                    title={`Open Meta Session with ${rb.config.name} on ${rb.remote_name}`}
                    className={`group flex items-center gap-2.5 rounded-xl px-2.5 py-2 cursor-pointer transition-colors ${
                      isSelected
                        ? 'bg-[var(--surface-subtle)]'
                        : 'hover:bg-[var(--surface-subtle)]/70'
                    }`}
                  >
                    <ProceduralAvatar
                      botId={rb.id}
                      palette={rb.config.avatar?.palette}
                      head={rb.config.avatar?.head}
                      eyes={rb.config.avatar?.eyes}
                      state={st}
                      size={32}
                    />
                    <div className="min-w-0 flex-1">
                      <div className="flex items-center gap-1.5">
                        <span className="truncate text-sm font-medium">{rb.config.name}</span>
                        <span className="inline-flex items-center gap-0.5 shrink-0 rounded bg-sky-500/15 px-1.5 py-0.5 text-[9px] font-medium text-sky-600 dark:text-sky-300">
                          <Globe className="h-2.5 w-2.5" /> {rb.remote_name}
                        </span>
                      </div>
                      <div className="truncate font-mono text-[11px] text-[var(--ink-muted)]">{rb.id}</div>
                    </div>
                    <button
                      type="button"
                      onClick={(ev) => {
                        ev.stopPropagation();
                        onStartNewBotSession(rb.id, rb.remote_id);
                      }}
                      title="New chat with this remote bot"
                      className="opacity-0 group-hover:opacity-100 rounded-lg p-1.5 text-[var(--ink-muted)] hover:bg-[var(--surface)] hover:text-[var(--ink)] transition-opacity cursor-pointer"
                    >
                      <Plus className="h-3.5 w-3.5" />
                    </button>
                  </div>
                );
              })}
            </div>
          )}
        </>
      )}

      {sidebarTab === 'teams' && (
        <>
          <button
            type="button"
            disabled={bots.length < 2}
            onClick={onOpenCreateTeam}
            className="mb-2 flex w-full items-center justify-center gap-1.5 rounded-xl border border-dashed border-[var(--border)] py-2 text-xs font-medium text-[var(--ink-muted)] hover:border-[var(--ink)] hover:text-[var(--ink)] disabled:opacity-40 transition-colors cursor-pointer"
          >
            <Plus className="h-3.5 w-3.5" /> New Team (2+ bots)
          </button>
          {teams.length === 0 && (
            <p className="px-2 py-6 text-center text-xs text-[var(--ink-muted)]">
              Create at least 2 bots to form a collaborative Team.
            </p>
          )}
          {teams.map((t) => (
            <div
              key={t.id}
              onClick={() => onOpenTeamMeta(t.id)}
              title={`Open Meta Session with ${t.name} (knows all your team sessions)`}
              className="group flex items-center gap-2.5 rounded-xl px-2.5 py-2 cursor-pointer hover:bg-[var(--surface-subtle)]/70 transition-colors"
            >
              <div className="min-w-0 flex-1 space-y-1.5">
                <div className="flex items-center justify-between gap-1">
                  <span className="truncate text-sm font-medium">{t.name}</span>
                  <div className="flex items-center gap-0.5 shrink-0">
                    <button
                      type="button"
                      onClick={(ev) => {
                        ev.stopPropagation();
                        onStartNewTeamSession(t);
                      }}
                      title="New regular team chat"
                      className="opacity-0 group-hover:opacity-100 rounded-lg p-1 text-[var(--ink-muted)] hover:bg-[var(--surface)] hover:text-[var(--ink)] transition-opacity cursor-pointer"
                    >
                      <Plus className="h-3.5 w-3.5" />
                    </button>
                    <button
                      type="button"
                      onClick={(ev) => {
                        ev.stopPropagation();
                        onEditTeam(t);
                      }}
                      title="Edit team members & leader"
                      className="opacity-0 group-hover:opacity-100 rounded-lg p-1 text-[var(--ink-muted)] hover:bg-[var(--surface)] hover:text-[var(--ink)] transition-opacity cursor-pointer"
                    >
                      <SlidersHorizontal className="h-3.5 w-3.5" />
                    </button>
                    <button
                      type="button"
                      onClick={(ev) => {
                        ev.stopPropagation();
                        if (window.confirm(`Delete team "${t.name}"?`)) {
                          onDeleteTeam(t);
                        }
                      }}
                      title="Delete team"
                      className="opacity-0 group-hover:opacity-100 rounded-lg p-1 text-[var(--ink-muted)] hover:bg-[var(--surface)] hover:text-rose-500 transition-opacity cursor-pointer"
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                    </button>
                  </div>
                </div>
                <div className="flex items-center justify-between gap-2">
                  <div className="flex items-center -space-x-1.5">
                    {t.member_bot_ids.map((mid) => {
                      const mb = botById.get(mid);
                      const isLeader = t.mode === 'leader' && t.leader_bot_id === mid;
                      return (
                        <div
                          key={mid}
                          title={`${mb?.config.name || mid}${isLeader ? ' (Leader)' : ''}`}
                          className={`rounded-full bg-[var(--surface)] p-0.5 ${
                            isLeader ? 'ring-1 ring-amber-500/80 z-10' : ''
                          }`}
                        >
                          <ProceduralAvatar
                            botId={mid}
                            palette={mb?.config.avatar?.palette}
                            head={mb?.config.avatar?.head}
                            eyes={mb?.config.avatar?.eyes}
                            state={avatarStates[mid] || 'idle'}
                            size={22}
                          />
                        </div>
                      );
                    })}
                  </div>
                  <span className="truncate font-mono text-[10px] text-[var(--ink-muted)]">
                    {t.mode}
                  </span>
                </div>
              </div>
            </div>
          ))}
        </>
      )}

      {sidebarTab === 'sessions' && (
        <>
          <button
            type="button"
            onClick={onOpenNewSessionModal}
            className="mb-2 flex w-full items-center justify-center gap-1.5 rounded-xl border border-dashed border-[var(--border)] py-2 text-xs font-medium text-[var(--ink-muted)] hover:border-[var(--ink)] hover:text-[var(--ink)] transition-colors cursor-pointer"
          >
            <Plus className="h-3.5 w-3.5" /> New Session
          </button>
          {sessions.map((s) => (
            <div
              key={`${s.remote_id || 'local'}:${s.id}`}
              onClick={() => onSelectSession(s)}
              className={`group flex items-center gap-2 rounded-xl px-2.5 py-2 cursor-pointer transition-colors ${
                activeSessionId === s.id && activeRemoteId === (s.remote_id || '')
                  ? 'bg-[var(--surface-subtle)]'
                  : 'hover:bg-[var(--surface-subtle)]/60'
              }`}
            >
              <div className="min-w-0 flex-1">
                <div className="flex items-center gap-1.5">
                  <span className="truncate text-xs font-medium">{s.title || 'Untitled'}</span>
                  {s.remote_name && (
                    <span className="inline-flex items-center gap-0.5 shrink-0 rounded bg-sky-500/15 px-1 py-0.5 text-[9px] font-medium text-sky-600 dark:text-sky-300">
                      <Globe className="h-2.5 w-2.5" /> {s.remote_name}
                    </span>
                  )}
                  {(s.kind === 'meta_bot' || s.kind === 'meta_team') && (
                    <span className="rounded bg-purple-500/15 px-1 py-0.5 text-[9px] font-medium text-purple-600 dark:text-purple-300">
                      Meta
                    </span>
                  )}
                  {s.kind === 'discord' && (
                    <span className="rounded bg-indigo-500/15 px-1 py-0.5 text-[9px] font-medium text-indigo-600 dark:text-indigo-300">
                      Discord
                    </span>
                  )}
                  {s.kind === 'heartbeat' && (
                    <span className="rounded bg-emerald-500/15 px-1 py-0.5 text-[9px] font-medium text-emerald-700 dark:text-emerald-300">
                      Cron
                    </span>
                  )}
                </div>
                <div className="truncate font-mono text-[10px] text-[var(--ink-muted)]">
                  {s.bot_id || 'default'}
                </div>
              </div>
              <button
                type="button"
                onClick={(ev) => {
                  ev.stopPropagation();
                  onDeleteSession(s);
                }}
                className="opacity-0 group-hover:opacity-100 rounded p-1 text-[var(--ink-muted)] hover:text-rose-500 cursor-pointer"
              >
                <Trash2 className="h-3.5 w-3.5" />
              </button>
            </div>
          ))}
        </>
      )}
    </div>

    {/* Conditional TiamatWork Launch Button (hidden unless server.office_dist_dir is configured) */}
    {officeEnabled && onOpenOffice && (
      <div className="border-t border-[var(--border)] px-3 py-2.5">
        <button
          type="button"
          onClick={onOpenOffice}
          className="flex w-full items-center justify-center gap-1.5 rounded-xl border border-[var(--border)] bg-[var(--surface)] px-3 py-1.5 text-xs font-medium text-[var(--ink)] hover:bg-[var(--surface-subtle)] transition-colors cursor-pointer"
          title="Open TiamatWork isometric dragon office in your browser"
        >
          <ExternalLink className="h-3.5 w-3.5 text-[var(--ink-muted)]" />
          <span>TiamatWork</span>
        </button>
      </div>
    )}

    {/* Signed-in User Footer (hidden for passwordless desktop superadmin) */}
    {currentUser && currentUser.role !== 'superadmin' && (
      <div className="flex items-center justify-between border-t border-[var(--border)] px-4 py-2.5 text-xs">
        <div className="min-w-0">
          <div className="truncate font-medium">{currentUser.username}</div>
          <div className="font-mono text-[10px] text-[var(--ink-muted)]">{currentUser.role}</div>
        </div>
        <button
          type="button"
          onClick={onSignOut}
          className="inline-flex items-center gap-1 rounded-lg px-2 py-1 text-[11px] text-[var(--ink-muted)] hover:bg-[var(--surface-subtle)] hover:text-[var(--ink)] cursor-pointer"
          title="Sign out"
        >
          <LogOut className="h-3.5 w-3.5" /> Sign out
        </button>
      </div>
    )}
  </aside>
);
