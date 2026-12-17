import React, { useState } from 'react';
import {
  ChevronDown,
  ChevronRight,
  Cpu,
  ShieldAlert,
  Sparkles,
  Wrench,
  Check,
  X,
  GitBranch,
  Users,
} from 'lucide-react';
import type { LiveToolEvent, PendingApproval, SwarmUpdate, TeamHandoff } from '../types';

export const ReasoningCard: React.FC<{ reasoning: string; streaming?: boolean }> = ({
  reasoning,
  streaming,
}) => {
  const [open, setOpen] = useState(false);
  if (!reasoning) return null;

  return (
    <div className="mb-2.5 rounded-xl border border-[var(--border)] bg-[var(--surface)]/80 text-xs">
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        className="flex w-full items-center gap-2 px-3 py-2 text-left text-[var(--ink-muted)] hover:text-[var(--ink)] transition-colors"
      >
        <Sparkles className="h-3.5 w-3.5 shrink-0" />
        <span className="font-medium">
          {streaming ? 'Thinking…' : 'Reasoning trace'}
        </span>
        <span className="ml-auto">
          {open ? <ChevronDown className="h-3.5 w-3.5" /> : <ChevronRight className="h-3.5 w-3.5" />}
        </span>
      </button>
      {open && (
        <div className="border-t border-[var(--border)] px-3 py-2.5 font-mono text-[11.5px] leading-relaxed whitespace-pre-wrap text-[var(--ink-muted)]">
          {reasoning}
        </div>
      )}
    </div>
  );
};

export const ToolCallCard: React.FC<{ tool: LiveToolEvent }> = ({ tool }) => {
  const [open, setOpen] = useState(false);
  const statusColor =
    tool.status === 'ok'
      ? 'text-emerald-600 dark:text-emerald-400'
      : tool.status === 'denied' || tool.status === 'error'
      ? 'text-rose-600 dark:text-rose-400'
      : 'text-amber-600 dark:text-amber-400';

  return (
    <div className="mb-2 rounded-xl border border-[var(--border)] bg-[var(--surface)] text-xs">
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        className="flex w-full items-center gap-2 px-3 py-2 text-left"
      >
        <Wrench className="h-3.5 w-3.5 shrink-0 text-[var(--ink-muted)]" />
        <span className="font-mono font-medium text-[var(--ink)]">{tool.name}</span>
        <span className={`ml-auto text-[11px] font-medium ${statusColor}`}>
          {tool.status === 'running' ? 'running…' : tool.status}
        </span>
        {open ? <ChevronDown className="h-3.5 w-3.5 text-[var(--ink-muted)]" /> : <ChevronRight className="h-3.5 w-3.5 text-[var(--ink-muted)]" />}
      </button>
      {open && (
        <div className="border-t border-[var(--border)] px-3 py-2.5 space-y-2 font-mono text-[11.5px]">
          <div>
            <div className="text-[10px] uppercase tracking-wider text-[var(--ink-muted)] mb-1">Arguments</div>
            <pre className="rounded-lg bg-[var(--surface-subtle)] p-2 overflow-x-auto">{tool.args || '{}'}</pre>
          </div>
          {tool.result !== undefined && (
            <div>
              <div className="text-[10px] uppercase tracking-wider text-[var(--ink-muted)] mb-1">Result</div>
              <pre className="rounded-lg bg-[var(--surface-subtle)] p-2 overflow-x-auto whitespace-pre-wrap">{tool.result}</pre>
            </div>
          )}
        </div>
      )}
    </div>
  );
};

export const ApprovalGateCard: React.FC<{
  approval: PendingApproval;
  onDecision: (approvalId: string, approved: boolean) => void;
}> = ({ approval, onDecision }) => {
  return (
    <div className="mb-3 rounded-xl border border-amber-500/40 bg-amber-50/70 dark:bg-amber-950/20 p-3.5 text-xs">
      <div className="flex items-center gap-2 font-medium text-amber-800 dark:text-amber-300 mb-2">
        <ShieldAlert className="h-4 w-4 shrink-0" />
        <span>Approval required for tool</span>
        <code className="font-mono bg-amber-200/50 dark:bg-amber-900/40 px-1.5 py-0.5 rounded">
          {approval.tool_name}
        </code>
      </div>
      <pre className="font-mono text-[11.5px] rounded-lg bg-[var(--surface)] border border-[var(--border)] p-2 mb-3 overflow-x-auto">
        {typeof approval.args === 'string' ? approval.args : JSON.stringify(approval.args, null, 2)}
      </pre>
      <div className="flex items-center gap-2">
        <button
          type="button"
          onClick={() => onDecision(approval.approval_id, true)}
          className="inline-flex items-center gap-1.5 rounded-lg bg-[var(--ink)] text-[var(--bg)] px-3 py-1.5 font-medium hover:opacity-90 transition-opacity cursor-pointer"
        >
          <Check className="h-3.5 w-3.5" /> Approve
        </button>
        <button
          type="button"
          onClick={() => onDecision(approval.approval_id, false)}
          className="inline-flex items-center gap-1.5 rounded-lg border border-[var(--border)] bg-[var(--surface)] text-[var(--ink)] px-3 py-1.5 font-medium hover:bg-[var(--surface-subtle)] transition-colors cursor-pointer"
        >
          <X className="h-3.5 w-3.5" /> Deny
        </button>
      </div>
    </div>
  );
};

export const SwarmTreeCard: React.FC<{ items: SwarmUpdate[] }> = ({ items }) => {
  const [open, setOpen] = useState(true);
  if (items.length === 0) return null;
  return (
    <div className="mb-2.5 rounded-xl border border-[var(--border)] bg-[var(--surface)] text-xs">
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        className="flex w-full items-center gap-2 px-3 py-2 text-left text-[var(--ink-muted)] hover:text-[var(--ink)]"
      >
        <GitBranch className="h-3.5 w-3.5 shrink-0" />
        <span className="font-medium">Swarm Tree ({items.length} workers)</span>
        <span className="ml-auto">
          {open ? <ChevronDown className="h-3.5 w-3.5" /> : <ChevronRight className="h-3.5 w-3.5" />}
        </span>
      </button>
      {open && (
        <div className="border-t border-[var(--border)] px-3 py-2 space-y-1.5">
          {items.map((w) => (
            <div key={w.trace_id} className="flex items-start gap-2">
              <Cpu className="h-3.5 w-3.5 mt-0.5 shrink-0 text-[var(--ink-muted)]" />
              <div className="min-w-0 flex-1">
                <div className="flex items-center gap-2">
                  <span className="font-medium text-[var(--ink)]">{w.role}</span>
                  <span className="text-[10px] px-1.5 py-0.5 rounded bg-[var(--surface-subtle)] text-[var(--ink-muted)]">
                    {w.status}
                  </span>
                </div>
                {w.summary && <p className="text-[var(--ink-muted)] mt-0.5">{w.summary}</p>}
              </div>
            </div>
          ))}
        </div>
      )}
    </div>
  );
};

export const TeamHandoffCard: React.FC<{ handoff: TeamHandoff }> = ({ handoff }) => (
  <div className="mb-2 rounded-xl border border-[var(--border)] bg-[var(--surface-subtle)]/60 px-3 py-2 text-xs flex items-center gap-2">
    <Users className="h-3.5 w-3.5 shrink-0 text-[var(--ink-muted)]" />
    <span className="font-medium">{handoff.from_bot}</span>
    <span className="text-[var(--ink-muted)]">→</span>
    <span className="font-medium">{handoff.to_bot}</span>
    <span className="text-[var(--ink-muted)] truncate">— {handoff.brief}</span>
  </div>
);
