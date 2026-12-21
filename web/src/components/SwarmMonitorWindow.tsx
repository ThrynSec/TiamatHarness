import React, { useCallback, useEffect, useRef, useState } from 'react';
import {
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Cpu,
  GitBranch,
  GripHorizontal,
  Loader2,
  Users,
  X,
  XCircle,
} from 'lucide-react';
import type { SwarmUpdate, TeamHandoff } from '../types';

export interface PersistedSwarmTrace {
  id: string;
  model?: string;
  prompt_tokens: number;
  completion_tokens: number;
  cost_usd: number;
  latency_ms: number;
  status: string;
  payload_json?: string;
}

interface SwarmMonitorWindowProps {
  open: boolean;
  liveSwarm: SwarmUpdate[];
  persistedTraces: PersistedSwarmTrace[];
  handoffs: TeamHandoff[];
  onClose: () => void;
}

export const SwarmMonitorWindow: React.FC<SwarmMonitorWindowProps> = ({
  open,
  liveSwarm,
  persistedTraces,
  handoffs,
  onClose,
}) => {
  const [minimized, setMinimized] = useState(false);
  const [pos, setPos] = useState<{ x: number; y: number } | null>(null);
  const [dragging, setDragging] = useState(false);
  const boxRef = useRef<HTMLDivElement>(null);
  const dragOffsetRef = useRef<{ dx: number; dy: number }>({ dx: 0, dy: 0 });

  const clampPos = useCallback((x: number, y: number) => {
    const rect = boxRef.current?.getBoundingClientRect();
    const w = rect?.width ?? 320;
    const h = rect?.height ?? 200;
    const maxX = Math.max(8, window.innerWidth - w - 8);
    const maxY = Math.max(8, window.innerHeight - h - 8);
    return {
      x: Math.min(maxX, Math.max(8, x)),
      y: Math.min(maxY, Math.max(8, y)),
    };
  }, []);

  const handleHeaderMouseDown = (e: React.MouseEvent<HTMLDivElement>) => {
    if (e.button !== 0 || (e.target as HTMLElement).closest('button')) return;
    e.preventDefault();
    const rect = boxRef.current?.getBoundingClientRect();
    if (!rect) return;
    dragOffsetRef.current = { dx: e.clientX - rect.left, dy: e.clientY - rect.top };
    setPos({ x: rect.left, y: rect.top });
    setDragging(true);
  };

  useEffect(() => {
    if (!dragging) return;
    const onMove = (e: MouseEvent) => {
      const next = clampPos(e.clientX - dragOffsetRef.current.dx, e.clientY - dragOffsetRef.current.dy);
      setPos(next);
    };
    const onUp = () => setDragging(false);
    window.addEventListener('mousemove', onMove);
    window.addEventListener('mouseup', onUp);
    return () => {
      window.removeEventListener('mousemove', onMove);
      window.removeEventListener('mouseup', onUp);
    };
  }, [dragging, clampPos]);

  useEffect(() => {
    if (!pos) return;
    const onResize = () => setPos((prev) => (prev ? clampPos(prev.x, prev.y) : null));
    window.addEventListener('resize', onResize);
    return () => window.removeEventListener('resize', onResize);
  }, [pos, clampPos]);

  if (!open) return null;

  // Merge live SSE swarm updates with persisted swarm_agent traces (deduped by trace_id)
  const mergedMap = new Map<
    string,
    {
      trace_id: string;
      role: string;
      status: string;
      summary?: string;
      tokens?: number;
      latency_ms?: number;
      cost_usd?: number;
    }
  >();

  for (const t of persistedTraces) {
    let summary = '';
    if (t.payload_json) {
      try {
        const parsed = JSON.parse(t.payload_json) as { summary?: string };
        summary = parsed.summary || '';
      } catch {
        // ignore
      }
    }
    mergedMap.set(t.id, {
      trace_id: t.id,
      role: t.model ? `Swarm Worker (${t.model})` : 'Swarm Worker',
      status: t.status || 'ok',
      summary,
      tokens: t.prompt_tokens + t.completion_tokens,
      latency_ms: t.latency_ms,
      cost_usd: t.cost_usd,
    });
  }

  for (const s of liveSwarm) {
    const existing = mergedMap.get(s.trace_id);
    mergedMap.set(s.trace_id, {
      ...(existing ?? {}),
      trace_id: s.trace_id,
      role: s.role || existing?.role || 'Swarm Worker',
      status: s.status,
      summary: s.summary || existing?.summary,
    });
  }

  const workers = Array.from(mergedMap.values());
  const runningCount = workers.filter((w) => w.status === 'running').length;

  return (
    <div
      ref={boxRef}
      style={pos ? { left: `${pos.x}px`, top: `${pos.y}px` } : undefined}
      className={`fixed z-40 w-80 overflow-hidden rounded-2xl border border-[var(--border)] bg-[var(--surface)]/95 shadow-2xl backdrop-blur-md ${
        pos ? '' : 'bottom-24 right-5'
      }`}
    >
      {/* Draggable Mini-Window Header */}
      <div
        onMouseDown={handleHeaderMouseDown}
        title="Drag to move Swarm Monitor"
        className={`flex items-center justify-between border-b border-[var(--border)] bg-[var(--surface-subtle)]/70 px-3.5 py-2 select-none ${
          dragging ? 'cursor-grabbing' : 'cursor-grab'
        }`}
      >
        <div className="flex items-center gap-2 text-xs font-semibold">
          <GripHorizontal className="h-3.5 w-3.5 text-[var(--ink-muted)] opacity-60" />
          <GitBranch className="h-3.5 w-3.5 text-[var(--ink-muted)]" />
          <span>Swarm Monitor</span>
          {runningCount > 0 ? (
            <span className="inline-flex items-center gap-1 rounded-full bg-amber-500/15 px-1.5 py-0.5 text-[10px] font-medium text-amber-600 dark:text-amber-300">
              <Loader2 className="h-2.5 w-2.5 animate-spin" /> {runningCount} active
            </span>
          ) : (
            <span className="rounded-full bg-[var(--surface)] px-1.5 py-0.5 text-[10px] font-mono text-[var(--ink-muted)]">
              {workers.length}
            </span>
          )}
        </div>
        <div className="flex items-center gap-0.5">
          <button
            type="button"
            onClick={() => setMinimized((m) => !m)}
            className="rounded p-1 text-[var(--ink-muted)] hover:bg-[var(--surface)] hover:text-[var(--ink)] cursor-pointer"
            title={minimized ? 'Expand' : 'Minimize'}
          >
            {minimized ? <ChevronUp className="h-3.5 w-3.5" /> : <ChevronDown className="h-3.5 w-3.5" />}
          </button>
          <button
            type="button"
            onClick={onClose}
            className="rounded p-1 text-[var(--ink-muted)] hover:bg-[var(--surface)] hover:text-[var(--ink)] cursor-pointer"
            title="Close Swarm Monitor"
          >
            <X className="h-3.5 w-3.5" />
          </button>
        </div>
      </div>

      {/* Mini-Window Body */}
      {!minimized && (
        <div className="max-h-72 overflow-y-auto p-3 space-y-2.5 text-xs">
          {workers.length === 0 && handoffs.length === 0 && (
            <div className="py-6 text-center text-[11px] text-[var(--ink-muted)] space-y-1">
              <Cpu className="h-5 w-5 mx-auto opacity-45" />
              <p>No swarm workers active in this session yet.</p>
              <p className="text-[10px] opacity-75">
                Workers spawned via <code>spawn_swarm_agent</code> appear here live.
              </p>
            </div>
          )}

          {workers.map((w) => (
            <div
              key={w.trace_id}
              className="rounded-xl border border-[var(--border)] bg-[var(--bg)]/70 p-2.5 space-y-1"
            >
              <div className="flex items-center justify-between gap-2">
                <div className="flex items-center gap-1.5 min-w-0">
                  {w.status === 'running' ? (
                    <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin text-amber-500" />
                  ) : w.status === 'error' ? (
                    <XCircle className="h-3.5 w-3.5 shrink-0 text-rose-500" />
                  ) : (
                    <CheckCircle2 className="h-3.5 w-3.5 shrink-0 text-emerald-500" />
                  )}
                  <span className="truncate font-medium text-[var(--ink)]">{w.role}</span>
                </div>
                <span className="shrink-0 font-mono text-[10px] text-[var(--ink-muted)]">
                  {w.status}
                </span>
              </div>
              {w.summary && (
                <p className="text-[11px] leading-snug text-[var(--ink-muted)] line-clamp-3">
                  {w.summary}
                </p>
              )}
              {(w.tokens !== undefined || w.latency_ms !== undefined) && (
                <div className="flex items-center gap-2 pt-0.5 font-mono text-[10px] text-[var(--ink-muted)]">
                  {w.tokens !== undefined && w.tokens > 0 && <span>{w.tokens} tok</span>}
                  {w.latency_ms !== undefined && w.latency_ms > 0 && <span>{w.latency_ms}ms</span>}
                  {w.cost_usd !== undefined && w.cost_usd > 0 && (
                    <span>${w.cost_usd.toFixed(4)}</span>
                  )}
                </div>
              )}
            </div>
          ))}

          {handoffs.length > 0 && (
            <div className="pt-1 border-t border-[var(--border)] space-y-1.5">
              <div className="flex items-center gap-1 text-[10px] font-semibold uppercase tracking-wider text-[var(--ink-muted)]">
                <Users className="h-3 w-3" /> Team Handoffs
              </div>
              {handoffs.map((h, i) => (
                <div
                  key={i}
                  className="rounded-lg bg-[var(--surface-subtle)]/70 px-2.5 py-1.5 text-[11px]"
                >
                  <span className="font-medium">{h.from_bot}</span>{' '}
                  <span className="text-[var(--ink-muted)]">→</span>{' '}
                  <span className="font-medium">{h.to_bot}</span>
                  <div className="text-[10px] text-[var(--ink-muted)] truncate">{h.brief}</div>
                </div>
              ))}
            </div>
          )}
        </div>
      )}
    </div>
  );
};
