import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import ReactMarkdown from 'react-markdown';
import remarkGfm from 'remark-gfm';
import {
  ArrowUp,
  Bot,
  FileText,
  FolderOpen,
  GitBranch,
  LogOut,
  MessageCircle,
  MessageSquare,
  Minus,
  Moon,
  PanelLeftClose,
  PanelLeftOpen,
  Paperclip,
  Plus,
  Settings,
  SlidersHorizontal,
  Sparkles,
  Square,
  Sun,
  Trash2,
  Users,
  Wrench,
  X,
} from 'lucide-react';
import { api } from './api';
import type {
  Attachment,
  AvatarState,
  BotSnapshot,
  EditedFileTab,
  ExecutionMode,
  LiveToolEvent,
  Message,
  PendingApproval,
  SwarmUpdate,
  TeamConfig,
  TeamHandoff,
} from './types';
import { ProceduralAvatar } from './components/ProceduralAvatar';
import {
  ApprovalGateCard,
  ReasoningCard,
  SwarmTreeCard,
  TeamHandoffCard,
  ToolCallCard,
} from './components/InlineCards';
import { BotStudioDrawer } from './components/BotStudioDrawer';
import { SettingsModal } from './components/SettingsModal';
import { DiscordConnectModal } from './components/DiscordConnectModal';
import { TeamEditorModal } from './components/TeamEditorModal';
import { AuthGate } from './components/AuthGate';
import { SwarmMonitorWindow } from './components/SwarmMonitorWindow';
import { NewSessionModal } from './components/NewSessionModal';
import { WorkspaceFilePane } from './components/WorkspaceFilePane';
import {
  ELEMENTAL_FLOORS,
  ElementalFloorBackground,
  pickRandomFloor,
  type ElementalFloor,
} from './components/ElementalFloorBackground';
import { playDragonRoar, useKonamiCode } from './utils/konami';

declare global {
  interface Window {
    __tiamatDesktop?: boolean;
    tiamatStartDrag?: () => void;
    tiamatMinimize?: () => void;
    tiamatToggleMaximize?: () => void;
    tiamatClose?: () => void;
  }
}

type SidebarTab = 'bots' | 'teams' | 'sessions';

type LiveSegment =
  | { kind: 'reasoning'; id: string; text: string }
  | { kind: 'text'; id: string; text: string }
  | { kind: 'tool'; tool: LiveToolEvent }
  | { kind: 'handoff'; id: string; handoff: TeamHandoff };

export default function App() {
  const qc = useQueryClient();
  const [dark, setDark] = useState<boolean>(() => {
    try {
      return localStorage.getItem('tiamat_theme') === 'dark';
    } catch {
      return false;
    }
  });
  const themeSyncedRef = useRef(false);
  const [sidebarOpen, setSidebarOpen] = useState(true);
  const [sidebarTab, setSidebarTab] = useState<SidebarTab>('bots');
  const [selectedBotId, setSelectedBotId] = useState<string>('');
  const [activeSessionId, setActiveSessionId] = useState<string>('');
  const [studioBot, setStudioBot] = useState<BotSnapshot | null>(null);
  const [discordBot, setDiscordBot] = useState<BotSnapshot | null>(null);
  const [teamModalOpen, setTeamModalOpen] = useState(false);
  const [editingTeam, setEditingTeam] = useState<TeamConfig | null>(null);
  const [newSessionModalOpen, setNewSessionModalOpen] = useState(false);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [creatingBot, setCreatingBot] = useState(false);
  const [newBotId, setNewBotId] = useState('');
  const [newBotName, setNewBotName] = useState('');
  const [newBotSoul, setNewBotSoul] = useState('');

  // Konami Code Elemental Dragon-Lair Floor Easter Egg
  const [activeFloor, setActiveFloor] = useState<ElementalFloor | null>(null);
  const [floorToast, setFloorToast] = useState('');

  const handleKonami = useCallback(() => {
    setActiveFloor((prev) => {
      const next = pickRandomFloor(prev);
      playDragonRoar();
      const meta = ELEMENTAL_FLOORS.find((f) => f.id === next);
      setFloorToast(meta?.toastText ?? 'Tiamat Awakens');
      setTimeout(() => setFloorToast(''), 3200);
      return next;
    });
  }, []);
  useKonamiCode(handleKonami);

  const activeFloorMeta = useMemo(
    () => ELEMENTAL_FLOORS.find((f) => f.id === activeFloor) ?? null,
    [activeFloor]
  );

  // Composer state
  const [input, setInput] = useState('');
  const [selectedProvider, setSelectedProvider] = useState('');
  const [selectedModel, setSelectedModel] = useState('');
  const [effortLevel, setEffortLevel] = useState<string>(() => {
    try {
      return localStorage.getItem('tiamat_effort') || '';
    } catch {
      return '';
    }
  });
  const [pendingWorkspaceDir, setPendingWorkspaceDir] = useState('');
  const [pickingFolder, setPickingFolder] = useState(false);
  const [pendingFiles, setPendingFiles] = useState<{ id: string; file: File; previewUrl?: string }[]>([]);
  const [uploadingFiles, setUploadingFiles] = useState(false);
  const [dragOverComposer, setDragOverComposer] = useState(false);
  const fileInputRef = useRef<HTMLInputElement>(null);

  // Live SSE streaming state per active session (ordered chronologically!)
  const [avatarStates, setAvatarStates] = useState<Record<string, AvatarState>>({});
  const [liveSegments, setLiveSegments] = useState<LiveSegment[]>([]);
  const [pendingApprovals, setPendingApprovals] = useState<PendingApproval[]>([]);
  const [swarmUpdates, setSwarmUpdates] = useState<SwarmUpdate[]>([]);
  const [teamHandoffs, setTeamHandoffs] = useState<TeamHandoff[]>([]);
  const [swarmWindowOpen, setSwarmWindowOpen] = useState(false);
  const [editedFileTabs, setEditedFileTabs] = useState<EditedFileTab[]>([]);
  const [activeFileTabPath, setActiveFileTabPath] = useState('');
  const [filePaneOpen, setFilePaneOpen] = useState(false);
  const filePaneDismissedRef = useRef(false);
  const [streamError, setStreamError] = useState('');
  const [isStreaming, setIsStreaming] = useState(false);

  const bottomRef = useRef<HTMLDivElement>(null);
  const isDesktop = typeof window !== 'undefined' && Boolean(window.__tiamatDesktop);

  useEffect(() => {
    document.documentElement.classList.toggle('dark', dark);
    try {
      localStorage.setItem('tiamat_theme', dark ? 'dark' : 'light');
    } catch {
      // ignore storage errors
    }
  }, [dark]);

  const authQuery = useQuery({
    queryKey: ['auth-me'],
    queryFn: api.getAuthMe,
    retry: false,
  });

  const isAuthenticated = authQuery.data?.authenticated === true;
  const currentUser = authQuery.data?.user ?? null;

  const providersQuery = useQuery({
    queryKey: ['providers'],
    queryFn: api.getProviders,
    enabled: isAuthenticated,
  });

  const botsQuery = useQuery({
    queryKey: ['bots'],
    queryFn: api.listBots,
    enabled: isAuthenticated,
  });

  const sessionsQuery = useQuery({
    queryKey: ['sessions'],
    queryFn: () => api.listSessions(),
    enabled: isAuthenticated,
  });

  const teamsQuery = useQuery({
    queryKey: ['teams'],
    queryFn: api.listTeams,
    enabled: isAuthenticated,
  });

  const activeSessionQuery = useQuery({
    queryKey: ['session', activeSessionId],
    queryFn: () => api.getSession(activeSessionId),
    enabled: isAuthenticated && !!activeSessionId,
  });

  const sessionTracesQuery = useQuery({
    queryKey: ['session-traces', activeSessionId],
    queryFn: () => api.listSessionTraces(activeSessionId),
    enabled: isAuthenticated && !!activeSessionId,
  });

  const mcpToolsQuery = useQuery({
    queryKey: ['mcp-tools', selectedBotId],
    queryFn: () => api.listMCPTools(selectedBotId || undefined),
    enabled: isAuthenticated,
  });

  const bots = botsQuery.data?.bots ?? [];
  const teams = teamsQuery.data?.teams ?? [];
  const sessions = sessionsQuery.data?.sessions ?? [];
  const providers = providersQuery.data?.providers ?? [];
  const defaults = providersQuery.data?.defaults ?? { provider: '', model: '', theme: 'light' };

  // Sync saved theme preference from backend config.yaml on initial load
  useEffect(() => {
    if (themeSyncedRef.current || !providersQuery.data?.defaults?.theme) return;
    themeSyncedRef.current = true;
    const saved = providersQuery.data.defaults.theme;
    if (saved === 'dark' || saved === 'light') {
      setDark(saved === 'dark');
    }
  }, [providersQuery.data?.defaults?.theme]);

  const handleToggleTheme = () => {
    setDark((prev) => {
      const next = !prev;
      const theme = next ? 'dark' : 'light';
      api.updateDefaults({ theme }).catch(() => {});
      return next;
    });
  };

  const handleDeleteBot = async (botId: string) => {
    await api.deleteBot(botId);
    if (selectedBotId === botId) setSelectedBotId('');
    if (studioBot?.id === botId) setStudioBot(null);
    await qc.invalidateQueries({ queryKey: ['bots'] });
  };

  const activeBot = useMemo(
    () => bots.find((b) => b.id === (activeSessionQuery.data?.session.bot_id || selectedBotId)),
    [bots, activeSessionQuery.data?.session.bot_id, selectedBotId]
  );

  const activeTeam = useMemo(() => {
    const tid = activeSessionQuery.data?.session.team_id;
    if (!tid) return undefined;
    return teams.find((t) => t.id === tid);
  }, [teams, activeSessionQuery.data?.session.team_id]);

  const botById = useMemo(() => {
    const map = new Map<string, BotSnapshot>();
    for (const b of bots) map.set(b.id, b);
    return map;
  }, [bots]);

  // Strictly only models from configured providers with auto-detected models
  const modelOptions = useMemo(() => {
    const out: { provider: string; model: string; label: string }[] = [];
    for (const p of providers) {
      if (!p.configured) continue;
      for (const m of p.models ?? []) {
        out.push({
          provider: p.name,
          model: m.id,
          label: `${p.display_name || p.name} / ${m.name || m.id}`,
        });
      }
    }
    return out;
  }, [providers]);

  // Keep selectedProvider/selectedModel valid against configured models
  useEffect(() => {
    if (modelOptions.length === 0) {
      setSelectedProvider('');
      setSelectedModel('');
      return;
    }
    const stillValid = modelOptions.some(
      (o) => o.provider === selectedProvider && o.model === selectedModel
    );
    if (!stillValid) {
      const defMatch = modelOptions.find(
        (o) => o.provider === defaults.provider && o.model === defaults.model
      );
      const pick = defMatch ?? modelOptions[0];
      setSelectedProvider(pick.provider);
      setSelectedModel(pick.model);
    }
  }, [modelOptions, defaults.provider, defaults.model, selectedProvider, selectedModel]);

  // Connect EventSource for active session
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

    const es = new EventSource(`/api/sessions/${encodeURIComponent(activeSessionId)}/stream`);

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
      setSwarmWindowOpen(true);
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
      qc.invalidateQueries({ queryKey: ['session', activeSessionId] });
      qc.invalidateQueries({ queryKey: ['session-traces', activeSessionId] });
      qc.invalidateQueries({ queryKey: ['sessions'] });
    });

    es.addEventListener('error', (e) => {
      if ((e as MessageEvent).data) {
        const data = JSON.parse((e as MessageEvent).data) as { error: string };
        setStreamError(data.error);
        setIsStreaming(false);
      }
    });

    return () => {
      es.close();
    };
  }, [activeSessionId, qc]);

  useEffect(() => {
    bottomRef.current?.scrollIntoView({ behavior: 'smooth' });
  }, [activeSessionQuery.data?.messages, liveSegments, pendingApprovals]);

  // Populate right-edge Files pill from historical session traces (without auto-opening the pane)
  useEffect(() => {
    const traces = sessionTracesQuery.data?.traces;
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
  }, [activeSessionId, sessionTracesQuery.data?.traces]);

  const handleCreateBot = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!newBotId.trim()) return;
    const created = await api.createBot({
      id: newBotId.trim().toLowerCase().replace(/[^a-z0-9-_]/g, '-'),
      name: newBotName.trim() || newBotId.trim(),
      soul: newBotSoul.trim() || undefined,
    });
    setCreatingBot(false);
    setNewBotId('');
    setNewBotName('');
    setNewBotSoul('');
    setSelectedBotId(created.id);
    await qc.invalidateQueries({ queryKey: ['bots'] });
  };

  const handleStartNewSession = async (botId?: string) => {
    const targetBot = botId ?? selectedBotId;
    const sess = await api.createSession({
      bot_id: targetBot || undefined,
      kind: 'bot_chat',
      title: 'New Session',
      workspace_dir: pendingWorkspaceDir || undefined,
    });
    setActiveSessionId(sess.id);
    await qc.invalidateQueries({ queryKey: ['sessions'] });
  };

  const handleOpenBotMeta = async (botId: string) => {
    setSelectedBotId(botId);
    const metaSess = await api.openBotMetaSession(botId);
    setActiveSessionId(metaSess.id);
    await qc.invalidateQueries({ queryKey: ['sessions'] });
  };

  const handleOpenTeamMeta = async (teamId: string) => {
    const metaSess = await api.openTeamMetaSession(teamId);
    setActiveSessionId(metaSess.id);
    await qc.invalidateQueries({ queryKey: ['sessions'] });
  };

  const activeWorkspaceDir = activeSessionId
    ? activeSessionQuery.data?.session.workspace_dir || ''
    : pendingWorkspaceDir;

  const workspaceLabel = useMemo(() => {
    if (!activeWorkspaceDir) return 'Workspace';
    const parts = activeWorkspaceDir.replace(/[/\\]+$/, '').split(/[/\\]/);
    return parts[parts.length - 1] || activeWorkspaceDir;
  }, [activeWorkspaceDir]);

  const handlePickWorkspace = async () => {
    if (pickingFolder) return;
    setPickingFolder(true);
    try {
      const res = await api.pickFolder();
      if (res.canceled || !res.path) return;
      if (activeSessionId) {
        await api.updateSessionWorkspace(activeSessionId, res.path);
        await qc.invalidateQueries({ queryKey: ['session', activeSessionId] });
      } else {
        setPendingWorkspaceDir(res.path);
      }
    } catch {
      // ignore if user cancels or platform doesn't support native picker
    } finally {
      setPickingFolder(false);
    }
  };

  const handleClearWorkspace = async (e: React.MouseEvent) => {
    e.stopPropagation();
    if (activeSessionId) {
      await api.updateSessionWorkspace(activeSessionId, '');
      await qc.invalidateQueries({ queryKey: ['session', activeSessionId] });
    } else {
      setPendingWorkspaceDir('');
    }
  };

  const addPendingFiles = (files: FileList | File[]) => {
    const incoming = Array.from(files).slice(0, 5 - pendingFiles.length);
    if (incoming.length === 0) return;
    const mapped = incoming.map((file) => ({
      id: `${file.name}-${file.size}-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
      file,
      previewUrl: file.type.startsWith('image/') ? URL.createObjectURL(file) : undefined,
    }));
    setPendingFiles((prev) => [...prev, ...mapped]);
  };

  const removePendingFile = (id: string) => {
    setPendingFiles((prev) => {
      const target = prev.find((f) => f.id === id);
      if (target?.previewUrl) URL.revokeObjectURL(target.previewUrl);
      return prev.filter((f) => f.id !== id);
    });
  };

  const formatFileSize = (bytes: number) => {
    if (bytes < 1024) return `${bytes} B`;
    if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
    return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
  };

  const handleSend = async (e?: React.FormEvent) => {
    e?.preventDefault();
    const text = input.trim();
    if (!text && pendingFiles.length === 0) return;
    if (!selectedProvider || !selectedModel) {
      setSettingsOpen(true);
      return;
    }

    let sid = activeSessionId;
    if (!sid) {
      const sess = await api.createSession({
        bot_id: selectedBotId || undefined,
        kind: 'bot_chat',
        title: (text || pendingFiles[0]?.file.name || 'New Session').slice(0, 50),
        workspace_dir: pendingWorkspaceDir || undefined,
      });
      sid = sess.id;
      setActiveSessionId(sid);
      await qc.invalidateQueries({ queryKey: ['sessions'] });
    }

    let uploaded: Attachment[] = [];
    if (pendingFiles.length > 0) {
      setUploadingFiles(true);
      try {
        for (const pf of pendingFiles) {
          const att = await api.uploadAttachment(sid, pf.file);
          uploaded.push(att);
          if (pf.previewUrl) URL.revokeObjectURL(pf.previewUrl);
        }
        setPendingFiles([]);
      } catch (err) {
        setStreamError(err instanceof Error ? err.message : 'File upload failed');
        setUploadingFiles(false);
        return;
      } finally {
        setUploadingFiles(false);
      }
    }

    setInput('');
    setStreamError('');
    setLiveSegments([]);
    await api.sendMessage(sid, {
      content: text,
      provider: selectedProvider,
      model: selectedModel,
      reasoning_effort: effortLevel || undefined,
      execution_mode: defaults.execution_mode || 'external_only',
      attachments: uploaded.length > 0 ? uploaded : undefined,
    });
    await qc.invalidateQueries({ queryKey: ['session', sid] });
  };

  const handleApproval = async (approvalId: string, approved: boolean) => {
    await api.resolveApproval(approvalId, approved);
    setPendingApprovals((prev) => prev.filter((a) => a.approval_id !== approvalId));
  };

  const messages: Message[] = activeSessionQuery.data?.messages ?? [];
  const activeAvatarState = avatarStates[activeBot?.id || '__default__'] || 'idle';

  // Map persisted tool outputs by tool_call_id so assistant tool calls render inline chronologically
  const toolResultByCallId = useMemo(() => {
    const map = new Map<string, string>();
    for (const m of messages) {
      if (m.role === 'tool' && m.tool_call_id) {
        map.set(m.tool_call_id, m.content);
      }
    }
    return map;
  }, [messages]);

  const persistedSwarmTraces = useMemo(
    () => (sessionTracesQuery.data?.traces ?? []).filter((t) => t.kind === 'swarm_agent'),
    [sessionTracesQuery.data?.traces]
  );

  const activeSwarmCount = useMemo(() => {
    const ids = new Set<string>();
    for (const t of persistedSwarmTraces) ids.add(t.id);
    for (const s of swarmUpdates) ids.add(s.trace_id);
    return ids.size;
  }, [persistedSwarmTraces, swarmUpdates]);

  if (authQuery.isLoading) {
    return (
      <div className="flex h-full w-full items-center justify-center bg-[var(--bg)] text-[var(--ink-muted)] text-xs">
        Loading Tiamat Harness…
      </div>
    );
  }

  if (!isAuthenticated) {
    return (
      <AuthGate
        hasWebUsers={Boolean(authQuery.data?.has_web_users)}
        onLoggedIn={() => {
          qc.invalidateQueries({ queryKey: ['auth-me'] });
        }}
      />
    );
  }

  return (
    <div className="relative flex h-full w-full flex-col overflow-hidden bg-[var(--bg)] text-[var(--ink)]">
      {activeFloor && <ElementalFloorBackground floor={activeFloor} />}

      {/* Custom Integrated Titlebar (for frameless native desktop window) */}
      {isDesktop && (
        <div
          onMouseDown={(e) => {
            if (e.button === 0 && !(e.target as HTMLElement).closest('button')) {
              window.tiamatStartDrag?.();
            }
          }}
          onDoubleClick={(e) => {
            if (!(e.target as HTMLElement).closest('button')) {
              window.tiamatToggleMaximize?.();
            }
          }}
          className="relative z-10 flex h-9 shrink-0 select-none items-center justify-between border-b border-[var(--border)] bg-[var(--surface)]/85 px-3 backdrop-blur-sm"
        >
          <div className="flex items-center gap-2">
            <img src="/logo.png" alt="Tiamat" className="h-4 w-4 object-contain pointer-events-none" />
            <span className="font-serif text-sm tracking-wide pointer-events-none">Tiamat Harness</span>
            {activeFloorMeta && (
              <button
                type="button"
                onClick={() => setActiveFloor(null)}
                title="Clear elemental floor"
                className={`inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[10px] font-medium cursor-pointer ${activeFloorMeta.badgeClass}`}
              >
                {activeFloorMeta.label}
                <X className="h-2.5 w-2.5" />
              </button>
            )}
          </div>
          <div className="flex items-center gap-0.5">
            <button
              type="button"
              onClick={() => window.tiamatMinimize?.()}
              className="flex h-7 w-8 items-center justify-center rounded-md text-[var(--ink-muted)] hover:bg-[var(--surface-subtle)] hover:text-[var(--ink)] transition-colors cursor-pointer"
              aria-label="Minimize"
            >
              <Minus className="h-3.5 w-3.5" />
            </button>
            <button
              type="button"
              onClick={() => window.tiamatToggleMaximize?.()}
              className="flex h-7 w-8 items-center justify-center rounded-md text-[var(--ink-muted)] hover:bg-[var(--surface-subtle)] hover:text-[var(--ink)] transition-colors cursor-pointer"
              aria-label="Maximize"
            >
              <Square className="h-3 w-3" />
            </button>
            <button
              type="button"
              onClick={() => window.tiamatClose?.()}
              className="flex h-7 w-8 items-center justify-center rounded-md text-[var(--ink-muted)] hover:bg-rose-500 hover:text-white transition-colors cursor-pointer"
              aria-label="Close"
            >
              <X className="h-3.5 w-3.5" />
            </button>
          </div>
        </div>
      )}

      {/* Main Workspace */}
      <div className="relative z-10 flex flex-1 min-h-0 overflow-hidden">
        {/* Collapsible Left Sidebar */}
        {sidebarOpen && (
          <aside className="flex w-72 shrink-0 flex-col border-r border-[var(--border)] bg-[var(--surface)]/70">
            <div className="flex items-center justify-between px-4 py-3.5 border-b border-[var(--border)]">
              <div className="flex items-center gap-2.5">
                <img src="/logo.png" alt="Tiamat Harness" className="h-7 w-7 object-contain" />
                <span className="font-serif text-xl tracking-tight">Tiamat</span>
              </div>
              <div className="flex items-center gap-1">
                <button
                  type="button"
                  onClick={() => setSettingsOpen(true)}
                  className="rounded-lg p-1.5 text-[var(--ink-muted)] hover:bg-[var(--surface-subtle)] hover:text-[var(--ink)] cursor-pointer"
                  title="Settings & API Providers"
                >
                  <Settings className="h-4 w-4" />
                </button>
                <button
                  type="button"
                  onClick={handleToggleTheme}
                  className="rounded-lg p-1.5 text-[var(--ink-muted)] hover:bg-[var(--surface-subtle)] hover:text-[var(--ink)] cursor-pointer"
                  title="Toggle theme"
                >
                  {dark ? <Sun className="h-4 w-4" /> : <Moon className="h-4 w-4" />}
                </button>
                <button
                  type="button"
                  onClick={() => setSidebarOpen(false)}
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
                  onClick={() => setSidebarTab(id)}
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
                    onClick={() => setCreatingBot(true)}
                    className="mb-2 flex w-full items-center justify-center gap-1.5 rounded-xl border border-dashed border-[var(--border)] py-2 text-xs font-medium text-[var(--ink-muted)] hover:border-[var(--ink)] hover:text-[var(--ink)] transition-colors cursor-pointer"
                  >
                    <Plus className="h-3.5 w-3.5" /> New Bot
                  </button>
                  {bots.length === 0 && (
                    <p className="px-2 py-6 text-center text-xs text-[var(--ink-muted)]">
                      No bots yet. Create your first persistent bot to begin.
                    </p>
                  )}
                  {bots.map((b) => {
                    const st = avatarStates[b.id] || 'idle';
                    const selected = selectedBotId === b.id;
                    return (
                      <div
                        key={b.id}
                        onClick={() => handleOpenBotMeta(b.id)}
                        title={`Open Meta Session with ${b.config.name} (knows all your sessions)`}
                        className={`group flex items-center gap-2.5 rounded-xl px-2.5 py-2 cursor-pointer transition-colors ${
                          selected ? 'bg-[var(--surface-subtle)]' : 'hover:bg-[var(--surface-subtle)]/60'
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
                            setStudioBot(b);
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
                            handleStartNewSession(b.id);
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
                              handleDeleteBot(b.id);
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
                </>
              )}

              {sidebarTab === 'teams' && (
                <>
                  <button
                    type="button"
                    disabled={bots.length < 2}
                    onClick={() => {
                      setEditingTeam(null);
                      setTeamModalOpen(true);
                    }}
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
                      onClick={() => handleOpenTeamMeta(t.id)}
                      title={`Open Meta Session with ${t.name} (knows all your team sessions)`}
                      className="group flex items-center gap-2.5 rounded-xl px-2.5 py-2 cursor-pointer hover:bg-[var(--surface-subtle)]/70 transition-colors"
                    >
                      <div className="min-w-0 flex-1 space-y-1.5">
                        <div className="flex items-center justify-between gap-1">
                          <span className="truncate text-sm font-medium">{t.name}</span>
                          <div className="flex items-center gap-0.5 shrink-0">
                            <button
                              type="button"
                              onClick={async (ev) => {
                                ev.stopPropagation();
                                const sess = await api.createSession({
                                  kind: 'team',
                                  team_id: t.id,
                                  title: t.name,
                                  workspace_dir: pendingWorkspaceDir || undefined,
                                });
                                setActiveSessionId(sess.id);
                                qc.invalidateQueries({ queryKey: ['sessions'] });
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
                                setEditingTeam(t);
                                setTeamModalOpen(true);
                              }}
                              title="Edit team members & leader"
                              className="opacity-0 group-hover:opacity-100 rounded-lg p-1 text-[var(--ink-muted)] hover:bg-[var(--surface)] hover:text-[var(--ink)] transition-opacity cursor-pointer"
                            >
                              <SlidersHorizontal className="h-3.5 w-3.5" />
                            </button>
                            <button
                              type="button"
                              onClick={async (ev) => {
                                ev.stopPropagation();
                                if (window.confirm(`Delete team "${t.name}"?`)) {
                                  await api.deleteTeam(t.id);
                                  qc.invalidateQueries({ queryKey: ['teams'] });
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
                    onClick={() => setNewSessionModalOpen(true)}
                    className="mb-2 flex w-full items-center justify-center gap-1.5 rounded-xl border border-dashed border-[var(--border)] py-2 text-xs font-medium text-[var(--ink-muted)] hover:border-[var(--ink)] hover:text-[var(--ink)] transition-colors cursor-pointer"
                  >
                    <Plus className="h-3.5 w-3.5" /> New Session
                  </button>
                  {sessions.map((s) => (
                    <div
                      key={s.id}
                      onClick={() => setActiveSessionId(s.id)}
                      className={`group flex items-center gap-2 rounded-xl px-2.5 py-2 cursor-pointer transition-colors ${
                        activeSessionId === s.id
                          ? 'bg-[var(--surface-subtle)]'
                          : 'hover:bg-[var(--surface-subtle)]/60'
                      }`}
                    >
                      <div className="min-w-0 flex-1">
                        <div className="flex items-center gap-1.5">
                          <span className="truncate text-xs font-medium">{s.title || 'Untitled'}</span>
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
                        onClick={async (ev) => {
                          ev.stopPropagation();
                          await api.deleteSession(s.id);
                          if (activeSessionId === s.id) setActiveSessionId('');
                          qc.invalidateQueries({ queryKey: ['sessions'] });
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

            {/* Signed-in User Footer (hidden for passwordless desktop superadmin) */}
            {currentUser && currentUser.role !== 'superadmin' && (
              <div className="flex items-center justify-between border-t border-[var(--border)] px-4 py-2.5 text-xs">
                <div className="min-w-0">
                  <div className="truncate font-medium">{currentUser.username}</div>
                  <div className="font-mono text-[10px] text-[var(--ink-muted)]">{currentUser.role}</div>
                </div>
                <button
                  type="button"
                  onClick={async () => {
                    await api.logout();
                    setActiveSessionId('');
                    qc.clear();
                    qc.invalidateQueries({ queryKey: ['auth-me'] });
                  }}
                  className="inline-flex items-center gap-1 rounded-lg px-2 py-1 text-[11px] text-[var(--ink-muted)] hover:bg-[var(--surface-subtle)] hover:text-[var(--ink)] cursor-pointer"
                  title="Sign out"
                >
                  <LogOut className="h-3.5 w-3.5" /> Sign out
                </button>
              </div>
            )}
          </aside>
        )}

        {/* Main Center Stage */}
        <main className="flex flex-1 flex-col min-w-0">
          {/* Top Bar */}
          <header className="flex items-center justify-between border-b border-[var(--border)] px-5 py-3 bg-[var(--bg)]/80 backdrop-blur-sm">
            <div className="flex items-center gap-3">
              {!sidebarOpen && (
                <button
                  type="button"
                  onClick={() => setSidebarOpen(true)}
                  className="rounded-lg p-1.5 text-[var(--ink-muted)] hover:bg-[var(--surface-subtle)] hover:text-[var(--ink)] cursor-pointer"
                >
                  <PanelLeftOpen className="h-4 w-4" />
                </button>
              )}
              {activeTeam ? (
                <div className="flex items-center -space-x-1.5">
                  {activeTeam.member_bot_ids.map((mid) => {
                    const mb = botById.get(mid);
                    const isLeader = activeTeam.mode === 'leader' && activeTeam.leader_bot_id === mid;
                    return (
                      <div
                        key={mid}
                        title={`${mb?.config.name || mid}${isLeader ? ' (Leader)' : ''}`}
                        className={`rounded-full bg-[var(--bg)] p-0.5 ${
                          isLeader ? 'ring-1 ring-amber-500/80 z-10' : ''
                        }`}
                      >
                        <ProceduralAvatar
                          botId={mid}
                          palette={mb?.config.avatar?.palette}
                          head={mb?.config.avatar?.head}
                          eyes={mb?.config.avatar?.eyes}
                          state={avatarStates[mid] || 'idle'}
                          size={30}
                        />
                      </div>
                    );
                  })}
                </div>
              ) : activeBot ? (
                <button
                  type="button"
                  onClick={() => handleOpenBotMeta(activeBot.id)}
                  title={`Open Meta Session with ${activeBot.config.name}`}
                  className="rounded-full transition-transform hover:scale-105 cursor-pointer"
                >
                  <ProceduralAvatar
                    botId={activeBot.id}
                    palette={activeBot.config.avatar?.palette}
                    head={activeBot.config.avatar?.head}
                    eyes={activeBot.config.avatar?.eyes}
                    state={activeAvatarState}
                    size={34}
                  />
                </button>
              ) : (
                <img src="/logo.png" alt="Tiamat Harness" className="h-8 w-8 object-contain" />
              )}
              <div>
                <div className="flex items-center gap-2">
                  <h1 className="font-serif text-xl leading-tight">
                    {activeTeam ? activeTeam.name : activeBot ? activeBot.config.name : 'Tiamat Harness'}
                  </h1>
                  {(activeSessionQuery.data?.session.kind === 'meta_bot' ||
                    activeSessionQuery.data?.session.kind === 'meta_team') && (
                    <span className="inline-flex items-center gap-1 rounded-full bg-purple-500/15 px-2 py-0.5 text-[10px] font-medium text-purple-600 dark:text-purple-300">
                      <Sparkles className="h-2.5 w-2.5" /> Meta Session
                    </span>
                  )}
                </div>
                <p className="text-[11px] text-[var(--ink-muted)]">
                  {activeSessionQuery.data?.session.kind === 'meta_bot' ||
                  activeSessionQuery.data?.session.kind === 'meta_team'
                    ? 'Knows all your other sessions here'
                    : activeTeam
                    ? `${activeTeam.mode} team · ${activeTeam.member_bot_ids.length} members`
                    : activeAvatarState === 'idle'
                    ? 'Ready'
                    : activeAvatarState}
                </p>
              </div>
            </div>

            <div className="flex items-center gap-2">
              {activeSessionId && (
                <button
                  type="button"
                  onClick={() => setSwarmWindowOpen((v) => !v)}
                  className={`inline-flex items-center gap-1.5 rounded-xl border px-3 py-1.5 text-xs font-medium transition-colors cursor-pointer ${
                    swarmWindowOpen
                      ? 'border-[var(--ink)] bg-[var(--ink)] text-[var(--bg)]'
                      : 'border-[var(--border)] bg-[var(--surface)] hover:bg-[var(--surface-subtle)]'
                  }`}
                  title="Toggle Swarm Monitor mini-window"
                >
                  <GitBranch className="h-3.5 w-3.5" />
                  <span>Swarm</span>
                  {activeSwarmCount > 0 && (
                    <span className="rounded-full bg-amber-500/20 px-1.5 py-0.2 text-[10px] font-mono">
                      {activeSwarmCount}
                    </span>
                  )}
                </button>
              )}
              {activeTeam && (
                <button
                  type="button"
                  onClick={() => {
                    setEditingTeam(activeTeam);
                    setTeamModalOpen(true);
                  }}
                  className="inline-flex items-center gap-1.5 rounded-xl border border-[var(--border)] bg-[var(--surface)] px-3 py-1.5 text-xs font-medium hover:bg-[var(--surface-subtle)] transition-colors cursor-pointer"
                >
                  <SlidersHorizontal className="h-3.5 w-3.5" /> Edit Team
                </button>
              )}
              {!activeTeam && activeBot && (
                <>
                  <button
                    type="button"
                    onClick={() => setDiscordBot(activeBot)}
                    className="inline-flex items-center gap-1.5 rounded-xl border border-indigo-500/35 bg-indigo-500/10 px-3 py-1.5 text-xs font-medium text-indigo-600 dark:text-indigo-300 hover:bg-indigo-500/20 transition-colors cursor-pointer"
                  >
                    <MessageCircle className="h-3.5 w-3.5" />
                    {activeBot.config.discord?.enabled ? 'Discord' : 'Connect Discord'}
                  </button>
                  <button
                    type="button"
                    onClick={() => setStudioBot(activeBot)}
                    className="inline-flex items-center gap-1.5 rounded-xl border border-[var(--border)] bg-[var(--surface)] px-3 py-1.5 text-xs font-medium hover:bg-[var(--surface-subtle)] transition-colors cursor-pointer"
                  >
                    <SlidersHorizontal className="h-3.5 w-3.5" /> Bot Studio
                  </button>
                </>
              )}
              <button
                type="button"
                onClick={() => setSettingsOpen(true)}
                className="inline-flex items-center gap-1.5 rounded-xl border border-[var(--border)] bg-[var(--surface)] px-3 py-1.5 text-xs font-medium hover:bg-[var(--surface-subtle)] transition-colors cursor-pointer"
              >
                <Settings className="h-3.5 w-3.5" /> Settings
              </button>
              <button
                type="button"
                onClick={() => handleStartNewSession()}
                className="inline-flex items-center gap-1.5 rounded-xl border border-[var(--border)] bg-[var(--surface)] px-3 py-1.5 text-xs font-medium hover:bg-[var(--surface-subtle)] transition-colors cursor-pointer"
              >
                <Plus className="h-3.5 w-3.5" /> New Chat
              </button>
            </div>
          </header>

          {/* Editorial Reading Column */}
          <div className="flex-1 overflow-y-auto px-4 py-8">
            <div className="mx-auto max-w-3xl space-y-6">
              {messages.length === 0 && !isStreaming && (
                <div className="py-20 text-center space-y-4">
                  <div className="flex justify-center">
                    {activeBot ? (
                      <ProceduralAvatar
                        botId={activeBot.id}
                        palette={activeBot.config.avatar?.palette}
                        head={activeBot.config.avatar?.head}
                        eyes={activeBot.config.avatar?.eyes}
                        state={activeAvatarState}
                        size={72}
                      />
                    ) : (
                      <img src="/logo.png" alt="Tiamat Harness" className="h-20 w-20 object-contain" />
                    )}
                  </div>
                  <h2 className="font-serif text-3xl">
                    {activeBot ? `Chat with ${activeBot.config.name}` : 'Welcome to Tiamat Harness'}
                  </h2>
                  <p className="mx-auto max-w-md text-sm text-[var(--ink-muted)] leading-relaxed">
                    Calm, local-first multi-agent workspace. Configure an API provider in Settings to
                    auto-detect your models, then start chatting.
                  </p>
                  {modelOptions.length === 0 && (
                    <button
                      type="button"
                      onClick={() => setSettingsOpen(true)}
                      className="inline-flex items-center gap-1.5 rounded-xl bg-[var(--ink)] px-4 py-2 text-xs font-medium text-[var(--bg)] hover:opacity-90 cursor-pointer"
                    >
                      <Settings className="h-3.5 w-3.5" /> Configure API Provider
                    </button>
                  )}
                </div>
              )}

              {messages
                .filter((m) => m.role !== 'tool')
                .map((m) => {
                  let parsedToolCalls: { id: string; name: string; arguments: string }[] = [];
                  if (m.role === 'assistant' && m.tool_calls_json) {
                    try {
                      parsedToolCalls = JSON.parse(m.tool_calls_json);
                    } catch {
                      // ignore malformed JSON
                    }
                  }
                  let parsedAttachments: Attachment[] = [];
                  if (m.attachments_json) {
                    try {
                      parsedAttachments = JSON.parse(m.attachments_json);
                    } catch {
                      // ignore malformed JSON
                    }
                  }
                  return (
                    <div
                      key={m.id}
                      className={m.role === 'user' ? 'flex justify-end' : 'flex items-start gap-3.5'}
                    >
                      {m.role === 'assistant' && (() => {
                        const speaker = (m.author_name ? botById.get(m.author_name) : undefined) ?? activeBot;
                        return (
                          <ProceduralAvatar
                            botId={m.author_name || speaker?.id || 'tiamat'}
                            palette={speaker?.config.avatar?.palette}
                            head={speaker?.config.avatar?.head}
                            eyes={speaker?.config.avatar?.eyes}
                            state="idle"
                            size={32}
                            className="mt-0.5"
                          />
                        );
                      })()}
                      <div
                        className={
                          m.role === 'user'
                            ? 'max-w-[80%] rounded-2xl bg-[var(--surface-subtle)] px-4 py-3 text-sm leading-relaxed'
                            : 'min-w-0 flex-1 space-y-2'
                        }
                      >
                        {m.role === 'assistant' && m.reasoning && <ReasoningCard reasoning={m.reasoning} />}
                        {parsedAttachments.length > 0 && (
                          <div className="mb-2 flex flex-wrap gap-2">
                            {parsedAttachments.map((att) =>
                              att.kind === 'image' ? (
                                <a
                                  key={att.id}
                                  href={att.url}
                                  target="_blank"
                                  rel="noreferrer"
                                  className="block overflow-hidden rounded-xl border border-[var(--border)] bg-[var(--surface)]"
                                >
                                  <img
                                    src={att.url}
                                    alt={att.name}
                                    className="max-h-44 max-w-[220px] object-cover"
                                  />
                                </a>
                              ) : (
                                <a
                                  key={att.id}
                                  href={att.url}
                                  download={att.name}
                                  className="inline-flex items-center gap-1.5 rounded-xl border border-[var(--border)] bg-[var(--surface)] px-2.5 py-1.5 text-xs hover:bg-[var(--surface-subtle)]"
                                >
                                  <FileText className="h-3.5 w-3.5 shrink-0 text-[var(--ink-muted)]" />
                                  <span className="max-w-[160px] truncate font-medium">{att.name}</span>
                                  <span className="font-mono text-[10px] text-[var(--ink-muted)]">
                                    {formatFileSize(att.size)}
                                  </span>
                                </a>
                              )
                            )}
                          </div>
                        )}
                        {m.content && (
                          <div className="tiamat-prose text-[15px]">
                            <ReactMarkdown remarkPlugins={[remarkGfm]}>{m.content}</ReactMarkdown>
                          </div>
                        )}
                        {parsedToolCalls.length > 0 && (
                          <div className="pt-1">
                            {parsedToolCalls.map((tc) => (
                              <ToolCallCard
                                key={tc.id}
                                tool={{
                                  call_id: tc.id,
                                  name: tc.name,
                                  args: tc.arguments,
                                  result: toolResultByCallId.get(tc.id),
                                  status: toolResultByCallId.has(tc.id) ? 'ok' : 'running',
                                }}
                              />
                            ))}
                          </div>
                        )}
                      </div>
                    </div>
                  );
                })}

              {/* Live Streaming Turn — Strictly Chronological Segments */}
              {(isStreaming || liveSegments.length > 0 || pendingApprovals.length > 0) && (
                <div className="flex items-start gap-3.5">
                  <ProceduralAvatar
                    botId={activeBot?.id || 'tiamat'}
                    palette={activeBot?.config.avatar?.palette}
                    head={activeBot?.config.avatar?.head}
                    eyes={activeBot?.config.avatar?.eyes}
                    state={activeAvatarState}
                    size={32}
                    className="mt-0.5"
                  />
                  <div className="min-w-0 flex-1 space-y-2">
                    {liveSegments.map((seg) => {
                      switch (seg.kind) {
                        case 'reasoning':
                          return <ReasoningCard key={seg.id} reasoning={seg.text} streaming={isStreaming} />;
                        case 'text':
                          return (
                            <div key={seg.id} className="tiamat-prose text-[15px]">
                              <ReactMarkdown remarkPlugins={[remarkGfm]}>{seg.text}</ReactMarkdown>
                            </div>
                          );
                        case 'tool':
                          return <ToolCallCard key={seg.tool.call_id} tool={seg.tool} />;
                        case 'handoff':
                          return <TeamHandoffCard key={seg.id} handoff={seg.handoff} />;
                      }
                    })}
                    {swarmUpdates.length > 0 && <SwarmTreeCard items={swarmUpdates} />}
                    {pendingApprovals.map((a) => (
                      <ApprovalGateCard key={a.approval_id} approval={a} onDecision={handleApproval} />
                    ))}
                  </div>
                </div>
              )}

              {streamError && (
                <div className="rounded-xl border border-rose-500/40 bg-rose-500/10 px-4 py-3 text-xs text-rose-700 dark:text-rose-300">
                  {streamError}
                </div>
              )}

              <div ref={bottomRef} />
            </div>
          </div>

          {/* Floating Pill Composer */}
          <div className="px-4 pb-5 pt-2">
            <form
              onSubmit={handleSend}
              onDragOver={(e) => {
                e.preventDefault();
                setDragOverComposer(true);
              }}
              onDragLeave={() => setDragOverComposer(false)}
              onDrop={(e) => {
                e.preventDefault();
                setDragOverComposer(false);
                if (e.dataTransfer.files?.length) {
                  addPendingFiles(e.dataTransfer.files);
                }
              }}
              className={`mx-auto max-w-3xl rounded-3xl border bg-[var(--surface)] shadow-sm transition-all focus-within:shadow-md ${
                dragOverComposer ? 'border-[var(--ink)] ring-2 ring-[var(--ink)]/20' : 'border-[var(--border)]'
              }`}
            >
              <input
                ref={fileInputRef}
                type="file"
                multiple
                className="hidden"
                onChange={(e) => {
                  if (e.target.files?.length) {
                    addPendingFiles(e.target.files);
                    e.target.value = '';
                  }
                }}
              />
              {pendingFiles.length > 0 && (
                <div className="flex flex-wrap gap-2 px-4 pt-3">
                  {pendingFiles.map((pf) => (
                    <div
                      key={pf.id}
                      className="flex items-center gap-2 rounded-xl border border-[var(--border)] bg-[var(--surface-subtle)] px-2.5 py-1.5 text-xs"
                    >
                      {pf.previewUrl ? (
                        <img
                          src={pf.previewUrl}
                          alt={pf.file.name}
                          className="h-7 w-7 rounded-md object-cover"
                        />
                      ) : (
                        <FileText className="h-4 w-4 shrink-0 text-[var(--ink-muted)]" />
                      )}
                      <div className="max-w-[140px]">
                        <div className="truncate text-[11px] font-medium">{pf.file.name}</div>
                        <div className="font-mono text-[10px] text-[var(--ink-muted)]">
                          {formatFileSize(pf.file.size)}
                        </div>
                      </div>
                      <button
                        type="button"
                        onClick={() => removePendingFile(pf.id)}
                        className="rounded-full p-0.5 text-[var(--ink-muted)] hover:bg-[var(--border)] hover:text-[var(--ink)] cursor-pointer"
                        title="Remove attachment"
                      >
                        <X className="h-3 w-3" />
                      </button>
                    </div>
                  ))}
                </div>
              )}
              <textarea
                rows={2}
                value={input}
                onChange={(e) => setInput(e.target.value)}
                onPaste={(e) => {
                  const files: File[] = [];
                  for (const item of Array.from(e.clipboardData.items ?? [])) {
                    if (item.kind === 'file') {
                      const f = item.getAsFile();
                      if (f) files.push(f);
                    }
                  }
                  if (files.length > 0) {
                    addPendingFiles(files);
                  }
                }}
                onKeyDown={(e) => {
                  if (e.key === 'Enter' && !e.shiftKey) {
                    e.preventDefault();
                    handleSend();
                  }
                }}
                placeholder={
                  modelOptions.length === 0
                    ? 'Configure an API provider in Settings to begin…'
                    : activeBot
                    ? `Message ${activeBot.config.name}… (drop or paste files)`
                    : 'Ask Tiamat anything… (drop or paste files)'
                }
                className="w-full resize-none bg-transparent px-5 pt-4 pb-2 text-sm text-[var(--ink)] placeholder:text-[var(--ink-muted)] focus:outline-none"
              />
              <div className="flex items-center justify-between px-4 pb-3 pt-1">
                <div className="flex items-center gap-2 text-xs text-[var(--ink-muted)] flex-wrap">
                  <button
                    type="button"
                    onClick={() => fileInputRef.current?.click()}
                    disabled={pendingFiles.length >= 5 || uploadingFiles}
                    title="Attach files or images (max 5, 10 MiB each)"
                    className="inline-flex items-center gap-1 rounded-full border border-[var(--border)] bg-[var(--surface-subtle)] px-2.5 py-1 text-[11px] font-medium text-[var(--ink-muted)] hover:text-[var(--ink)] disabled:opacity-40 cursor-pointer"
                  >
                    <Paperclip className="h-3 w-3" />
                    <span>{pendingFiles.length > 0 ? `${pendingFiles.length}/5` : 'Attach'}</span>
                  </button>
                  <select
                    value={effortLevel}
                    onChange={(e) => {
                      const val = e.target.value;
                      setEffortLevel(val);
                      try {
                        localStorage.setItem('tiamat_effort', val);
                      } catch {
                        // ignore
                      }
                    }}
                    title="Reasoning effort level"
                    className="rounded-full border border-[var(--border)] bg-[var(--surface-subtle)] px-2.5 py-1 text-[11px] font-medium text-[var(--ink)] focus:outline-none cursor-pointer"
                  >
                    <option value="">Effort: Auto</option>
                    <option value="low">Effort: Low</option>
                    <option value="medium">Effort: Medium</option>
                    <option value="high">Effort: High</option>
                  </select>
                  {modelOptions.length > 0 ? (
                    <select
                      value={`${selectedProvider}::${selectedModel}`}
                      onChange={(e) => {
                        const [p, m] = e.target.value.split('::');
                        setSelectedProvider(p);
                        setSelectedModel(m);
                      }}
                      className="max-w-[260px] truncate rounded-full border border-[var(--border)] bg-[var(--surface-subtle)] px-2.5 py-1 text-[11px] font-medium text-[var(--ink)] focus:outline-none"
                    >
                      {modelOptions.map((o) => (
                        <option key={`${o.provider}::${o.model}`} value={`${o.provider}::${o.model}`}>
                          {o.label}
                        </option>
                      ))}
                    </select>
                  ) : (
                    <button
                      type="button"
                      onClick={() => setSettingsOpen(true)}
                      className="inline-flex items-center gap-1.5 rounded-full border border-amber-500/40 bg-amber-500/10 px-2.5 py-1 text-[11px] font-medium text-amber-700 dark:text-amber-300 hover:bg-amber-500/20 cursor-pointer"
                    >
                      <Settings className="h-3 w-3" /> No models configured — Open Settings
                    </button>
                  )}
                  <button
                    type="button"
                    onClick={handlePickWorkspace}
                    disabled={pickingFolder}
                    title={activeWorkspaceDir || 'Select workspace folder for this session'}
                    className={`inline-flex max-w-[180px] items-center gap-1.5 rounded-full border px-2.5 py-1 text-[11px] font-medium transition-colors cursor-pointer ${
                      activeWorkspaceDir
                        ? 'border-[var(--ink)]/30 bg-[var(--surface-subtle)] text-[var(--ink)]'
                        : 'border-[var(--border)] bg-[var(--surface-subtle)] text-[var(--ink-muted)] hover:text-[var(--ink)]'
                    }`}
                  >
                    <FolderOpen className="h-3 w-3 shrink-0" />
                    <span className="truncate">{pickingFolder ? 'Choosing…' : workspaceLabel}</span>
                    {activeWorkspaceDir && (
                      <span
                        role="button"
                        onClick={handleClearWorkspace}
                        title="Reset to default bot workspace"
                        className="ml-0.5 rounded-full p-0.5 hover:bg-[var(--border)]"
                      >
                        <X className="h-2.5 w-2.5" />
                      </span>
                    )}
                  </button>
                  <select
                    value={defaults.execution_mode || 'external_only'}
                    onChange={async (e) => {
                      await api.updateDefaults({ execution_mode: e.target.value as ExecutionMode });
                      qc.invalidateQueries({ queryKey: ['providers'] });
                    }}
                    title="Tool & Python execution approval policy"
                    className="rounded-full border border-[var(--border)] bg-[var(--surface-subtle)] px-2.5 py-1 text-[11px] font-medium text-[var(--ink)] focus:outline-none cursor-pointer"
                  >
                    <option value="prompt_each">Exec: Ask Each</option>
                    <option value="external_only">Exec: External Only</option>
                    <option value="yolo">Exec: YOLO</option>
                    <option value="team_lead">Exec: Team Lead</option>
                  </select>
                  <span className="inline-flex items-center gap-1 rounded-full bg-[var(--surface-subtle)] px-2.5 py-1 text-[11px]">
                    <Wrench className="h-3 w-3" />
                    {mcpToolsQuery.data?.tools.length ?? 0} tools
                  </span>
                </div>
                <button
                  type="submit"
                  disabled={(!input.trim() && pendingFiles.length === 0) || modelOptions.length === 0 || uploadingFiles}
                  className="flex h-8 w-8 items-center justify-center rounded-full bg-[var(--ink)] text-[var(--bg)] hover:opacity-90 disabled:opacity-30 transition-opacity cursor-pointer"
                  aria-label="Send message"
                >
                  <ArrowUp className="h-4 w-4" />
                </button>
              </div>
            </form>
          </div>
        </main>

        {/* Right-side Resizable Workspace File Viewer */}
        {activeSessionId && (
          <WorkspaceFilePane
            sessionId={activeSessionId}
            open={filePaneOpen}
            tabs={editedFileTabs}
            activePath={activeFileTabPath}
            onSelectTab={(path) => setActiveFileTabPath(path)}
            onCloseTab={(path) => {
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
            }}
            onClosePane={() => {
              filePaneDismissedRef.current = true;
              setFilePaneOpen(false);
            }}
            onOpenPane={() => {
              filePaneDismissedRef.current = false;
              setFilePaneOpen(true);
            }}
          />
        )}
      </div>

      {/* Floating Swarm Monitor Mini-Window */}
      <SwarmMonitorWindow
        open={swarmWindowOpen && !!activeSessionId}
        liveSwarm={swarmUpdates}
        persistedTraces={persistedSwarmTraces}
        handoffs={teamHandoffs}
        onClose={() => setSwarmWindowOpen(false)}
      />

      {/* Elemental Floor Easter Egg Toast */}
      {floorToast && (
        <div className="fixed bottom-6 right-6 z-50 rounded-2xl border border-[var(--border)] bg-[var(--surface)] px-4 py-2.5 text-xs font-medium shadow-xl flex items-center gap-2">
          <img src="/logo.png" alt="Tiamat" className="h-5 w-5 object-contain" />
          <span>{floorToast}</span>
        </div>
      )}

      {/* Create Bot Modal */}
      {creatingBot && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/30 backdrop-blur-[1px] p-4">
          <form
            onSubmit={handleCreateBot}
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
                onClick={() => setCreatingBot(false)}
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
      )}

      {/* Bot Studio Drawer */}
      <BotStudioDrawer
        bot={studioBot}
        onClose={() => setStudioBot(null)}
        onOpenDiscord={(b) => setDiscordBot(b)}
        onUpdated={(updated) => {
          setStudioBot(updated);
          qc.invalidateQueries({ queryKey: ['bots'] });
        }}
        onDeleted={(deletedId) => {
          if (selectedBotId === deletedId) setSelectedBotId('');
          setStudioBot(null);
          qc.invalidateQueries({ queryKey: ['bots'] });
        }}
      />

      {/* Discord Bot Integration Modal */}
      <DiscordConnectModal
        bot={discordBot}
        onClose={() => setDiscordBot(null)}
        onChanged={() => qc.invalidateQueries({ queryKey: ['bots'] })}
      />

      {/* New Session Picker Modal (Existing Bot / Temporary Bot / Create New Bot) */}
      <NewSessionModal
        open={newSessionModalOpen}
        bots={bots}
        workspaceDir={pendingWorkspaceDir}
        onClose={() => setNewSessionModalOpen(false)}
        onSessionCreated={(sess, createdBotId) => {
          if (createdBotId) {
            setSelectedBotId(createdBotId);
            qc.invalidateQueries({ queryKey: ['bots'] });
          } else if (sess.bot_id) {
            setSelectedBotId(sess.bot_id);
          } else {
            setSelectedBotId('');
          }
          setActiveSessionId(sess.id);
          qc.invalidateQueries({ queryKey: ['sessions'] });
        }}
      />

      {/* Team Create / Edit / Delete Modal */}
      <TeamEditorModal
        open={teamModalOpen}
        team={editingTeam}
        bots={bots}
        onClose={() => setTeamModalOpen(false)}
        onSaved={() => qc.invalidateQueries({ queryKey: ['teams'] })}
        onDeleted={() => {
          if (activeTeam && editingTeam && activeTeam.id === editingTeam.id) {
            setActiveSessionId('');
          }
        }}
      />

      {/* Settings & API Providers Modal */}
      <SettingsModal
        open={settingsOpen}
        providers={providers}
        defaults={defaults}
        currentUser={currentUser}
        onClose={() => setSettingsOpen(false)}
        onChanged={() => {
          qc.invalidateQueries({ queryKey: ['providers'] });
          qc.invalidateQueries({ queryKey: ['auth-me'] });
        }}
      />
    </div>
  );
}
