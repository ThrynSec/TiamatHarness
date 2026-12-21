import { useCallback, useEffect, useRef, useState } from 'react';
import type { QueryClient } from '@tanstack/react-query';
import { api } from '../api';
import type {
  AvatarState,
  EditedFileTab,
  LiveToolEvent,
  PendingApproval,
  SwarmUpdate,
  TeamHandoff,
} from '../types';

export type LiveSegment =
  | { kind: 'reasoning'; id: string; text: string }
  | { kind: 'text'; id: string; text: string }
  | { kind: 'tool'; tool: LiveToolEvent }
  | { kind: 'handoff'; id: string; handoff: TeamHandoff };

interface TraceRecord {
  id: string;
  kind: string;
  status: string;
  payload_json?: string;
  created_at: string;
}

export function useSessionStream(
  activeSessionId: string,
  activeRemoteId: string,
  traces: TraceRecord[] | undefined,
  qc: QueryClient,
  onSwarmActivity: () => void
) {
  const [avatarStates, setAvatarStates] = useState<Record<string, AvatarState>>({});
  const [liveSegments, setLiveSegments] = useState<LiveSegment[]>([]);
  const [pendingApprovals, setPendingApprovals] = useState<PendingApproval[]>([]);
  const [swarmUpdates, setSwarmUpdates] = useState<SwarmUpdate[]>([]);
  const [teamHandoffs, setTeamHandoffs] = useState<TeamHandoff[]>([]);
  const [editedFileTabs, setEditedFileTabs] = useState<EditedFileTab[]>([]);
  const [activeFileTabPath, setActiveFileTabPath] = useState('');
  const [filePaneOpen, setFilePaneOpen] = useState(false);
  const filePaneDismissedRef = useRef(false);
  const [streamError, setStreamError] = useState('');
  const [isStreaming, setIsStreaming] = useState(false);

  const doneSoundRef = useRef<HTMLAudioElement | null>(null);
  const playDoneSound = useCallback(() => {
    try {
      if (!doneSoundRef.current) {
        doneSoundRef.current = new Audio('/done-sound.wav');
        doneSoundRef.current.volume = 0.75;
      }
      doneSoundRef.current.currentTime = 0;
      void doneSoundRef.current.play().catch(() => {});
    } catch {
      // ignore autoplay/audio errors
    }
  }, []);

  const onSwarmRef = useRef(onSwarmActivity);
  onSwarmRef.current = onSwarmActivity;

  // Connect EventSource for active session (local or remote)
  useEffect(() => {
    if (!activeSessionId) return;
    setLiveSegments([]);
    setPendingApprovals([]);
    setSwarmUpdates([]);
    setTeamHandoffs([]);
    setEditedFileTabs([]);
    setActiveFileTabPath('');
    setFilePaneOpen(false);
    filePaneDismissedRef.current = false;
    setStreamError('');
    setIsStreaming(false);

    const es = new EventSource(api.sessionStreamUrl(activeSessionId, activeRemoteId || undefined));

    es.addEventListener('avatar_state', (e) => {
      const data = JSON.parse((e as MessageEvent).data) as { bot_id: string; state: AvatarState };
      const key = data.bot_id || '__default__';
      setAvatarStates((prev) => ({ ...prev, [key]: data.state }));
      if (data.state === 'thinking' || data.state === 'answering') {
        setIsStreaming(true);
      }
    });

    es.addEventListener('reasoning_delta', (e) => {
      const data = JSON.parse((e as MessageEvent).data) as { text: string };
      setLiveSegments((prev) => {
        const last = prev[prev.length - 1];
        if (last && last.kind === 'reasoning') {
          return [...prev.slice(0, -1), { ...last, text: last.text + data.text }];
        }
        return [...prev, { kind: 'reasoning', id: `r-${Date.now()}-${prev.length}`, text: data.text }];
      });
      setIsStreaming(true);
    });

    es.addEventListener('content_delta', (e) => {
      const data = JSON.parse((e as MessageEvent).data) as { text: string };
      setLiveSegments((prev) => {
        const last = prev[prev.length - 1];
        if (last && last.kind === 'text') {
          return [...prev.slice(0, -1), { ...last, text: last.text + data.text }];
        }
        return [...prev, { kind: 'text', id: `t-${Date.now()}-${prev.length}`, text: data.text }];
      });
      setIsStreaming(true);
    });

    es.addEventListener('tool_start', (e) => {
      const data = JSON.parse((e as MessageEvent).data) as { call_id: string; name: string; args: string };
      setLiveSegments((prev) => [...prev, { kind: 'tool', tool: { ...data, status: 'running' } }]);
      setIsStreaming(true);
    });

    es.addEventListener('tool_end', (e) => {
      const data = JSON.parse((e as MessageEvent).data) as LiveToolEvent;
      setLiveSegments((prev) =>
        prev.map((seg) =>
          seg.kind === 'tool' && seg.tool.call_id === data.call_id
            ? { kind: 'tool', tool: { ...seg.tool, result: data.result, status: data.status } }
            : seg
        )
      );
    });

    es.addEventListener('file_edited', (e) => {
      const data = JSON.parse((e as MessageEvent).data) as { path: string; tool?: string };
      if (!data.path) return;
      const now = Date.now();
      setEditedFileTabs((prev) => {
        const idx = prev.findIndex((t) => t.path === data.path);
        if (idx >= 0) {
          const next = [...prev];
          next[idx] = { ...next[idx], tool: data.tool || next[idx].tool, updatedAt: now };
          return next;
        }
        return [...prev, { path: data.path, tool: data.tool, updatedAt: now }];
      });
      setActiveFileTabPath(data.path);
      if (!filePaneDismissedRef.current) {
        setFilePaneOpen(true);
      }
    });

    es.addEventListener('approval_required', (e) => {
      const data = JSON.parse((e as MessageEvent).data) as PendingApproval;
      setPendingApprovals((prev) => [...prev, data]);
    });

    es.addEventListener('swarm_update', (e) => {
      const data = JSON.parse((e as MessageEvent).data) as SwarmUpdate;
      onSwarmRef.current();
      setSwarmUpdates((prev) => {
        const idx = prev.findIndex((x) => x.trace_id === data.trace_id);
        if (idx >= 0) {
          const next = [...prev];
          next[idx] = data;
          return next;
        }
        return [...prev, data];
      });
    });

    es.addEventListener('team_handoff', (e) => {
      const data = JSON.parse((e as MessageEvent).data) as TeamHandoff;
      setTeamHandoffs((prev) => [...prev, data]);
      setLiveSegments((prev) => [
        ...prev,
        { kind: 'handoff', id: `h-${Date.now()}-${prev.length}`, handoff: data },
      ]);
    });

    es.addEventListener('message_saved', () => {
      setIsStreaming(false);
      setLiveSegments([]);
      setPendingApprovals([]);
      playDoneSound();
      qc.invalidateQueries({ queryKey: ['session', activeRemoteId, activeSessionId] });
      qc.invalidateQueries({ queryKey: ['session-traces', activeRemoteId, activeSessionId] });
      qc.invalidateQueries({ queryKey: ['sessions'] });
      qc.invalidateQueries({ queryKey: ['remote-sessions'] });
    });

    es.addEventListener('turn_cancelled', () => {
      setIsStreaming(false);
      setLiveSegments([]);
      setPendingApprovals([]);
      qc.invalidateQueries({ queryKey: ['session', activeRemoteId, activeSessionId] });
      qc.invalidateQueries({ queryKey: ['session-traces', activeRemoteId, activeSessionId] });
      qc.invalidateQueries({ queryKey: ['sessions'] });
      qc.invalidateQueries({ queryKey: ['remote-sessions'] });
    });

    es.addEventListener('error', (e) => {
      if ((e as MessageEvent).data) {
        const data = JSON.parse((e as MessageEvent).data) as { error: string };
        setStreamError(data.error);
        setIsStreaming(false);
        setLiveSegments([]);
        qc.invalidateQueries({ queryKey: ['session', activeRemoteId, activeSessionId] });
      }
    });

    return () => {
      es.close();
    };
  }, [activeSessionId, activeRemoteId, playDoneSound, qc]);

  // Populate right-edge Files pill from historical session traces (without auto-opening the pane)
  useEffect(() => {
    if (!activeSessionId || !traces || traces.length === 0) return;
    const discovered: EditedFileTab[] = [];
    const seen = new Set<string>();
    for (const tr of traces) {
      if (tr.kind !== 'mcp_tool' || tr.status !== 'ok' || !tr.payload_json) continue;
      try {
        const p = JSON.parse(tr.payload_json) as { name?: string; args?: string };
        const name = (p.name || '').toLowerCase();
        const isEdit =
          name === 'workspace_write' ||
          name === 'write_file' ||
          name === 'edit_file' ||
          name === 'create_file' ||
          name === 'save_file' ||
          name === 'patch_file' ||
          name === 'write_to_file' ||
          name.endsWith('_write_file') ||
          name.endsWith('_edit_file');
        if (!isEdit || !p.args) continue;
        const a = JSON.parse(p.args) as Record<string, unknown>;
        const raw =
          (typeof a.path === 'string' && a.path) ||
          (typeof a.file_path === 'string' && a.file_path) ||
          (typeof a.filepath === 'string' && a.filepath) ||
          (typeof a.target_file === 'string' && a.target_file) ||
          '';
        const norm = raw.trim().replace(/\\/g, '/').replace(/^\.\//, '');
        if (!norm || norm.startsWith('..') || norm.startsWith('/') || /^[a-zA-Z]:/.test(norm)) continue;
        if (!seen.has(norm)) {
          seen.add(norm);
          discovered.push({
            path: norm,
            tool: p.name,
            updatedAt: new Date(tr.created_at).getTime() || Date.now(),
          });
        }
      } catch {
        // ignore malformed trace payloads
      }
    }
    if (discovered.length === 0) return;
    setEditedFileTabs((prev) => {
      const existing = new Set(prev.map((t) => t.path));
      const merged = [...prev];
      for (const d of discovered) {
        if (!existing.has(d.path)) {
          merged.push(d);
        }
      }
      return merged;
    });
    setActiveFileTabPath((prev) => prev || discovered[discovered.length - 1].path);
  }, [activeSessionId, traces]);

  const closeFileTab = useCallback(
    (path: string) => {
      setEditedFileTabs((prev) => {
        const idx = prev.findIndex((t) => t.path === path);
        const next = prev.filter((t) => t.path !== path);
        if (activeFileTabPath === path) {
          const fallback = next[Math.min(idx, next.length - 1)]?.path ?? '';
          setActiveFileTabPath(fallback);
        }
        if (next.length === 0) {
          setFilePaneOpen(false);
        }
        return next;
      });
    },
    [activeFileTabPath]
  );

  const closeFilePane = useCallback(() => {
    filePaneDismissedRef.current = true;
    setFilePaneOpen(false);
  }, []);

  const openFilePane = useCallback(() => {
    filePaneDismissedRef.current = false;
    setFilePaneOpen(true);
  }, []);

  return {
    avatarStates,
    liveSegments,
    setLiveSegments,
    pendingApprovals,
    setPendingApprovals,
    swarmUpdates,
    teamHandoffs,
    editedFileTabs,
    activeFileTabPath,
    setActiveFileTabPath,
    filePaneOpen,
    closeFileTab,
    closeFilePane,
    openFilePane,
    streamError,
    setStreamError,
    isStreaming,
    setIsStreaming,
  };
}
