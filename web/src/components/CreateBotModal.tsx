import React, { useState } from 'react';
import { api } from '../api';
import type { BotSnapshot } from '../types';

interface Props {
  open: boolean;
  onClose: () => void;
  onCreated: (bot: BotSnapshot) => void;
}

export const CreateBotModal: React.FC<Props> = ({ open, onClose, onCreated }) => {
  const [newBotId, setNewBotId] = useState('');
  const [newBotName, setNewBotName] = useState('');
  const [newBotSoul, setNewBotSoul] = useState('');

  if (!open) return null;

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!newBotId.trim()) return;
    const created = await api.createBot({
      id: newBotId.trim().toLowerCase().replace(/[^a-z0-9-_]/g, '-'),
      name: newBotName.trim() || newBotId.trim(),
      soul: newBotSoul.trim() || undefined,
    });
    setNewBotId('');
    setNewBotName('');
    setNewBotSoul('');
    onCreated(created);
    onClose();
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/30 backdrop-blur-[1px] p-4">
      <form
        onSubmit={handleSubmit}
        className="w-full max-w-md rounded-2xl border border-[var(--border)] bg-[var(--surface)] p-6 shadow-xl space-y-4"
      >
        <h3 className="font-serif text-2xl">Create Persistent Bot</h3>
        <div className="space-y-1">
          <label className="text-xs font-medium text-[var(--ink-muted)]">Bot ID (folder name)</label>
          <input
            required
            value={newBotId}
            onChange={(e) => setNewBotId(e.target.value)}
            placeholder="researcher-01"
            className="w-full rounded-xl border border-[var(--border)] bg-[var(--bg)] px-3 py-2 font-mono text-sm focus:outline-none"
          />
        </div>
        <div className="space-y-1">
          <label className="text-xs font-medium text-[var(--ink-muted)]">Display Name</label>
          <input
            value={newBotName}
            onChange={(e) => setNewBotName(e.target.value)}
            placeholder="Researcher"
            className="w-full rounded-xl border border-[var(--border)] bg-[var(--bg)] px-3 py-2 text-sm focus:outline-none"
          />
        </div>
        <div className="space-y-1">
          <label className="text-xs font-medium text-[var(--ink-muted)]">SOUL.md (optional)</label>
          <textarea
            rows={3}
            value={newBotSoul}
            onChange={(e) => setNewBotSoul(e.target.value)}
            placeholder="Calm, analytical researcher who cites every claim."
            className="w-full rounded-xl border border-[var(--border)] bg-[var(--bg)] px-3 py-2 text-sm focus:outline-none"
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
            className="rounded-xl bg-[var(--ink)] text-[var(--bg)] px-4 py-2 text-xs font-medium cursor-pointer"
          >
            Create Bot
          </button>
        </div>
      </form>
    </div>
  );
};
