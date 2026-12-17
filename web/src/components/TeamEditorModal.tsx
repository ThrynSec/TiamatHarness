import React, { useEffect, useState } from 'react';
import { Check, Crown, Globe, Lock, Trash2, Users, X } from 'lucide-react';
import { api } from '../api';
import type { BotSnapshot, TeamConfig, User } from '../types';
import { ProceduralAvatar } from './ProceduralAvatar';

interface TeamEditorModalProps {
  open: boolean;
  team: TeamConfig | null; // null = create new team
  bots: BotSnapshot[];
  onClose: () => void;
  onSaved: () => void;
  onDeleted?: (teamId: string) => void;
}

export const TeamEditorModal: React.FC<TeamEditorModalProps> = ({
  open,
  team,
  bots,
  onClose,
  onSaved,
  onDeleted,
}) => {
  const [name, setName] = useState('');
  const [mode, setMode] = useState<'leader' | 'leaderless'>('leader');
  const [memberIds, setMemberIds] = useState<string[]>([]);
  const [leaderId, setLeaderId] = useState<string>('');
  const [maxTurns, setMaxTurns] = useState(12);
  const [visibility, setVisibility] = useState<'private' | 'public' | 'shared'>('private');
  const [sharedWith, setSharedWith] = useState<string[]>([]);
  const [allUsers, setAllUsers] = useState<User[]>([]);
  const [saving, setSaving] = useState(false);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    if (!open) return;
    setError('');
    setConfirmDelete(false);
    api
      .listUsers()
      .then((res) => setAllUsers(res.users ?? []))
      .catch(() => {});
    if (team) {
      setName(team.name);
      setMode(team.mode || 'leader');
      setMemberIds(team.member_bot_ids ?? []);
      setLeaderId(team.leader_bot_id || team.member_bot_ids?.[0] || '');
      setMaxTurns(team.max_turns || 12);
      setVisibility((team.visibility as 'private' | 'public' | 'shared') || 'private');
      setSharedWith(team.shared_with ?? []);
    } else {
      const initialMembers = bots.slice(0, Math.min(2, bots.length)).map((b) => b.id);
      setName('');
      setMode('leader');
      setMemberIds(initialMembers);
      setLeaderId(initialMembers[0] || '');
      setMaxTurns(12);
      setVisibility('private');
      setSharedWith([]);
    }
  }, [open, team, bots]);

  if (!open) return null;

  const toggleMember = (botId: string) => {
    setMemberIds((prev) => {
      const exists = prev.includes(botId);
      const next = exists ? prev.filter((id) => id !== botId) : [...prev, botId];
      if (!next.includes(leaderId)) {
        setLeaderId(next[0] || '');
      }
      return next;
    });
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (memberIds.length < 2) {
      setError('Select at least 2 bots to form a team.');
      return;
    }
    const effectiveLeader = mode === 'leader' ? (memberIds.includes(leaderId) ? leaderId : memberIds[0]) : '';
    const teamId =
      team?.id ||
      (name.trim()
        ? name.trim().toLowerCase().replace(/[^a-z0-9-_]+/g, '-') + '-' + Date.now().toString(36).slice(-4)
        : 'team-' + Date.now().toString(36));

    setSaving(true);
    setError('');
    try {
      await api.upsertTeam({
        id: teamId,
        name: name.trim() || teamId,
        owner_id: team?.owner_id,
        visibility,
        shared_with: visibility === 'shared' ? sharedWith : [],
        mode,
        leader_bot_id: effectiveLeader || undefined,
        member_bot_ids: memberIds,
        max_turns: Number(maxTurns) || 12,
      });
      onSaved();
      onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setSaving(false);
    }
  };

  const handleDelete = async () => {
    if (!team) return;
    setSaving(true);
    try {
      await api.deleteTeam(team.id);
      onDeleted?.(team.id);
      onSaved();
      onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setSaving(false);
    }
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/40 backdrop-blur-[2px] p-4">
      <form
        onSubmit={handleSubmit}
        className="flex max-h-[86vh] w-full max-w-xl flex-col overflow-hidden rounded-2xl border border-[var(--border)] bg-[var(--bg)] shadow-2xl"
      >
        {/* Header */}
        <div className="flex items-center justify-between border-b border-[var(--border)] px-6 py-4">
          <div className="flex items-center gap-2.5">
            <Users className="h-5 w-5 text-[var(--ink-muted)]" />
            <h2 className="font-serif text-2xl">{team ? 'Edit Team' : 'Create Team'}</h2>
          </div>
          <button
            type="button"
            onClick={onClose}
            className="rounded-lg p-1.5 text-[var(--ink-muted)] hover:bg-[var(--surface-subtle)] hover:text-[var(--ink)] cursor-pointer"
          >
            <X className="h-5 w-5" />
          </button>
        </div>

        {/* Body */}
        <div className="flex-1 overflow-y-auto p-6 space-y-5">
          <div className="space-y-1.5">
            <label className="text-xs font-medium text-[var(--ink-muted)]">Team Name</label>
            <input
              required
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="Research Council"
              className="w-full rounded-xl border border-[var(--border)] bg-[var(--surface)] px-3.5 py-2 text-sm focus:outline-none focus:border-[var(--ink)]"
            />
          </div>

          <div className="space-y-1.5">
            <label className="text-xs font-medium text-[var(--ink-muted)]">Orchestration Mode</label>
            <div className="grid grid-cols-2 gap-2">
              <button
                type="button"
                onClick={() => setMode('leader')}
                className={`rounded-xl border px-3.5 py-2.5 text-left transition-colors cursor-pointer ${
                  mode === 'leader'
                    ? 'border-[var(--ink)] bg-[var(--surface)]'
                    : 'border-[var(--border)] text-[var(--ink-muted)] hover:text-[var(--ink)]'
                }`}
              >
                <div className="text-xs font-semibold flex items-center gap-1.5">
                  <Crown className="h-3.5 w-3.5 text-amber-500" /> With Team Leader
                </div>
                <div className="text-[11px] text-[var(--ink-muted)] mt-0.5">
                  Leader delegates tasks in parallel and synthesizes the final answer.
                </div>
              </button>
              <button
                type="button"
                onClick={() => setMode('leaderless')}
                className={`rounded-xl border px-3.5 py-2.5 text-left transition-colors cursor-pointer ${
                  mode === 'leaderless'
                    ? 'border-[var(--ink)] bg-[var(--surface)]'
                    : 'border-[var(--border)] text-[var(--ink-muted)] hover:text-[var(--ink)]'
                }`}
              >
                <div className="text-xs font-semibold flex items-center gap-1.5">
                  <Users className="h-3.5 w-3.5" /> Leaderless
                </div>
                <div className="text-[11px] text-[var(--ink-muted)] mt-0.5">
                  Bots take turns via @mentions until CONSENSUS_REACHED.
                </div>
              </button>
            </div>
          </div>

          {/* Member Picker with Dragon Avatars */}
          <div className="space-y-2">
            <div className="flex items-center justify-between">
              <label className="text-xs font-medium text-[var(--ink-muted)]">
                Select Team Members ({memberIds.length} selected, min 2)
              </label>
              {mode === 'leader' && (
                <span className="text-[11px] text-[var(--ink-muted)]">Click crown to pick Leader</span>
              )}
            </div>
            <div className="space-y-1.5 max-h-56 overflow-y-auto pr-1">
              {bots.map((b) => {
                const isMember = memberIds.includes(b.id);
                const isLeader = mode === 'leader' && isMember && leaderId === b.id;
                return (
                  <div
                    key={b.id}
                    onClick={() => toggleMember(b.id)}
                    className={`flex items-center justify-between gap-3 rounded-xl border px-3 py-2 cursor-pointer transition-colors ${
                      isMember
                        ? 'border-[var(--ink)]/50 bg-[var(--surface)]'
                        : 'border-[var(--border)] bg-[var(--surface)]/40 opacity-70 hover:opacity-100'
                    }`}
                  >
                    <div className="flex items-center gap-2.5 min-w-0">
                      <div
                        className={`flex h-4 w-4 shrink-0 items-center justify-center rounded border ${
                          isMember
                            ? 'border-[var(--ink)] bg-[var(--ink)] text-[var(--bg)]'
                            : 'border-[var(--border)]'
                        }`}
                      >
                        {isMember && <Check className="h-3 w-3" />}
                      </div>
                      <ProceduralAvatar
                        botId={b.id}
                        palette={b.config.avatar?.palette}
                        head={b.config.avatar?.head}
                        eyes={b.config.avatar?.eyes}
                        size={30}
                      />
                      <div className="min-w-0">
                        <div className="truncate text-xs font-medium">{b.config.name}</div>
                        <div className="truncate font-mono text-[10px] text-[var(--ink-muted)]">{b.id}</div>
                      </div>
                    </div>

                    {mode === 'leader' && isMember && (
                      <button
                        type="button"
                        onClick={(ev) => {
                          ev.stopPropagation();
                          setLeaderId(b.id);
                        }}
                        title={isLeader ? 'Team Leader' : 'Set as Team Leader'}
                        className={`inline-flex items-center gap-1 rounded-full px-2.5 py-1 text-[10px] font-medium transition-colors cursor-pointer ${
                          isLeader
                            ? 'bg-amber-500/20 text-amber-600 dark:text-amber-300 border border-amber-500/40'
                            : 'bg-[var(--surface-subtle)] text-[var(--ink-muted)] hover:text-[var(--ink)]'
                        }`}
                      >
                        <Crown className="h-3 w-3" />
                        {isLeader ? 'Leader' : 'Make Leader'}
                      </button>
                    )}
                  </div>
                );
              })}
            </div>
          </div>

          {mode === 'leaderless' && (
            <div className="space-y-1.5">
              <label className="text-xs font-medium text-[var(--ink-muted)]">Max Turns Guardrail</label>
              <input
                type="number"
                min={2}
                max={30}
                value={maxTurns}
                onChange={(e) => setMaxTurns(Number(e.target.value))}
                className="w-28 rounded-xl border border-[var(--border)] bg-[var(--surface)] px-3 py-1.5 font-mono text-xs focus:outline-none"
              />
            </div>
          )}

          {/* Team Visibility & Sharing */}
          <div className="space-y-2 pt-2 border-t border-[var(--border)]">
            <label className="text-xs font-medium text-[var(--ink-muted)]">Visibility &amp; Sharing</label>
            <div className="grid grid-cols-3 gap-1.5 text-xs">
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
                  onClick={() => setVisibility(id)}
                  className={`flex items-center justify-center gap-1.5 rounded-xl border py-1.5 font-medium transition-colors cursor-pointer ${
                    visibility === id
                      ? 'border-[var(--ink)] bg-[var(--surface)] text-[var(--ink)]'
                      : 'border-[var(--border)] text-[var(--ink-muted)] hover:text-[var(--ink)]'
                  }`}
                >
                  <Icon className="h-3.5 w-3.5" />
                  {label}
                </button>
              ))}
            </div>
            {visibility === 'shared' && (
              <div className="space-y-1 pt-1">
                {allUsers.length === 0 ? (
                  <p className="text-[11px] text-[var(--ink-muted)]">
                    Create users in Settings → Users to share this team.
                  </p>
                ) : (
                  allUsers.map((u) => {
                    const checked = sharedWith.includes(u.id) || sharedWith.includes(u.username);
                    return (
                      <label
                        key={u.id}
                        className="flex items-center gap-2 rounded-lg px-2 py-1 text-xs hover:bg-[var(--surface-subtle)] cursor-pointer"
                      >
                        <input
                          type="checkbox"
                          checked={checked}
                          onChange={() => {
                            setSharedWith((prev) =>
                              checked
                                ? prev.filter((x) => x !== u.id && x !== u.username)
                                : [...prev, u.id]
                            );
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

          {error && (
            <div className="rounded-xl border border-rose-500/40 bg-rose-500/10 px-3.5 py-2 text-xs text-rose-600 dark:text-rose-300">
              {error}
            </div>
          )}
        </div>

        {/* Footer */}
        <div className="flex items-center justify-between border-t border-[var(--border)] px-6 py-3.5 bg-[var(--surface)]/50">
          <div>
            {team &&
              (confirmDelete ? (
                <div className="flex items-center gap-1.5">
                  <button
                    type="button"
                    disabled={saving}
                    onClick={handleDelete}
                    className="rounded-lg bg-rose-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-rose-700 cursor-pointer"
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
                  className="inline-flex items-center gap-1.5 rounded-lg border border-rose-500/30 px-3 py-1.5 text-xs font-medium text-rose-600 dark:text-rose-400 hover:bg-rose-500/10 cursor-pointer"
                >
                  <Trash2 className="h-3.5 w-3.5" /> Delete Team
                </button>
              ))}
          </div>
          <div className="flex items-center gap-2">
            <button
              type="button"
              onClick={onClose}
              className="rounded-xl border border-[var(--border)] px-4 py-2 text-xs font-medium cursor-pointer"
            >
              Cancel
            </button>
            <button
              type="submit"
              disabled={saving || memberIds.length < 2}
              className="rounded-xl bg-[var(--ink)] px-4 py-2 text-xs font-medium text-[var(--bg)] hover:opacity-90 disabled:opacity-40 cursor-pointer"
            >
              {saving ? 'Saving…' : team ? 'Save Team' : 'Create Team'}
            </button>
          </div>
        </div>
      </form>
    </div>
  );
};
