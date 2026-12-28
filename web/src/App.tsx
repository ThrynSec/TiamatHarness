import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import ReactMarkdown from 'react-markdown';
import remarkGfm from 'remark-gfm';
import {
  AlertTriangle,
  ArrowUp,
  FileText,
  FolderOpen,
  GitBranch,
  GitFork,
  Globe,
  MessageCircle,
  PanelLeftOpen,
  Paperclip,
  Plus,
  RotateCcw,
  RotateCw,
  Settings,
  SlidersHorizontal,
  Sparkles,
  Square,
  Wrench,
  X,
} from 'lucide-react';
import { api } from './api';
import type {
  Attachment,
  BotSnapshot,
  ExecutionMode,
  Message,
  TeamConfig,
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
import { DesktopTitleBar } from './components/DesktopTitleBar';
import { CreateBotModal } from './components/CreateBotModal';
import { AppSidebar, type SidebarTab } from './components/AppSidebar';
import { ModelSelector } from './components/ModelSelector';
import { useSessionStream } from './hooks/useSessionStream';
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
    tiamatOpenExternal?: (url: string) => void;
  }
}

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
  const [activeRemoteId, setActiveRemoteId] = useState<string>('');
  const [studioBot, setStudioBot] = useState<BotSnapshot | null>(null);
  const [discordBot, setDiscordBot] = useState<BotSnapshot | null>(null);
  const [teamModalOpen, setTeamModalOpen] = useState(false);
  const [editingTeam, setEditingTeam] = useState<TeamConfig | null>(null);
  const [newSessionModalOpen, setNewSessionModalOpen] = useState(false);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [creatingBot, setCreatingBot] = useState(false);
  const [metaBranchConfirm, setMetaBranchConfirm] = useState<{ messageId: string } | null>(null);
  const [branching, setBranching] = useState(false);
  const [resettingCost, setResettingCost] = useState(false);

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
  const [favoriteModels, setFavoriteModels] = useState<string[]>([]);
  const favoriteModelsRef = useRef<string[]>([]);
  favoriteModelsRef.current = favoriteModels;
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

  const [swarmWindowOpen, setSwarmWindowOpen] = useState(false);
  const bottomRef = useRef<HTMLDivElement>(null);
  const chatScrollRef = useRef<HTMLDivElement>(null);
  const shouldAutoScrollRef = useRef(true);
  const lastScrollTopRef = useRef(0);
  const programmaticScrollRef = useRef(false);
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
  const officeEnabled = authQuery.data?.office_enabled === true;

  const handleOpenOffice = useCallback(async () => {
    try {
      const res = await api.createOfficeLaunchToken();
      const fullUrl = `${window.location.origin}${res.url}`;
      if (window.__tiamatDesktop && typeof window.tiamatOpenExternal === 'function') {
        window.tiamatOpenExternal(fullUrl);
      } else {
        window.open(fullUrl, '_blank', 'noopener');
      }
    } catch (err) {
      setStreamError(err instanceof Error ? err.message : 'Failed to open TiamatWork');
    }
  }, []);

  const providersQuery = useQuery({
    queryKey: ['providers'],
    queryFn: () => api.getProviders(),
    enabled: isAuthenticated,
  });

  const myFavoritesQuery = useQuery({
    queryKey: ['my-favorites', currentUser?.id],
    queryFn: api.getMyFavorites,
    enabled: isAuthenticated && !!currentUser?.id,
  });

  const remotesQuery = useQuery({
    queryKey: ['remotes'],
    queryFn: api.listRemotes,
    enabled: isAuthenticated,
  });

  const remotes = remotesQuery.data?.remotes ?? [];

  const remoteProvidersQuery = useQuery({
    queryKey: ['providers', activeRemoteId],
    queryFn: () => api.getProviders(activeRemoteId),
    enabled: isAuthenticated && !!activeRemoteId,
  });

  const botsQuery = useQuery({
    queryKey: ['bots'],
    queryFn: () => api.listBots(),
    enabled: isAuthenticated,
  });

  const remoteBotsQuery = useQuery({
    queryKey: ['remote-bots', remotes.map((r) => `${r.id}:${r.status}`).join(',')],
    queryFn: async () => {
      const results = await Promise.all(
        remotes
          .filter((r) => r.status === 'connected')
          .map(async (r) => {
            try {
              const res = await api.listBots(r.id);
              return (res.bots ?? []).map((b) => ({ ...b, remote_id: r.id, remote_name: r.name }));
            } catch {
              return [] as BotSnapshot[];
            }
          })
      );
      return results.flat();
    },
    enabled: isAuthenticated && remotes.length > 0,
  });

  const sessionsQuery = useQuery({
    queryKey: ['sessions'],
    queryFn: () => api.listSessions(),
    enabled: isAuthenticated,
  });

  const remoteSessionsQuery = useQuery({
    queryKey: ['remote-sessions', remotes.map((r) => `${r.id}:${r.status}`).join(',')],
    queryFn: async () => {
      const results = await Promise.all(
        remotes
          .filter((r) => r.status === 'connected')
          .map(async (r) => {
            try {
              const res = await api.listSessions(undefined, r.id);
              return (res.sessions ?? []).map((s) => ({ ...s, remote_id: r.id, remote_name: r.name }));
            } catch {
              return [];
            }
          })
      );
      return results.flat();
    },
    enabled: isAuthenticated && remotes.length > 0,
  });

  const teamsQuery = useQuery({
    queryKey: ['teams'],
    queryFn: api.listTeams,
    enabled: isAuthenticated,
  });

  const activeSessionQuery = useQuery({
    queryKey: ['session', activeRemoteId, activeSessionId],
    queryFn: () => api.getSession(activeSessionId, activeRemoteId || undefined),
    enabled: isAuthenticated && !!activeSessionId,
  });

  const sessionTracesQuery = useQuery({
    queryKey: ['session-traces', activeRemoteId, activeSessionId],
    queryFn: () => api.listSessionTraces(activeSessionId, activeRemoteId || undefined),
    enabled: isAuthenticated && !!activeSessionId,
  });

  const mcpToolsQuery = useQuery({
    queryKey: ['mcp-tools', selectedBotId],
    queryFn: () => api.listMCPTools(selectedBotId || undefined),
    enabled: isAuthenticated && !activeRemoteId,
  });

  const bots = botsQuery.data?.bots ?? [];
  const remoteBots = remoteBotsQuery.data ?? [];
  const teams = teamsQuery.data?.teams ?? [];
  const sessions = useMemo(() => {
    const local = sessionsQuery.data?.sessions ?? [];
    const remote = remoteSessionsQuery.data ?? [];
    return [...local, ...remote].sort(
      (a, b) => new Date(b.updated_at).getTime() - new Date(a.updated_at).getTime()
    );
  }, [sessionsQuery.data?.sessions, remoteSessionsQuery.data]);
  const providers = providersQuery.data?.providers ?? [];
  const defaults = providersQuery.data?.defaults ?? { provider: '', model: '', theme: 'light' };
  const activeProviders = activeRemoteId ? remoteProvidersQuery.data?.providers ?? [] : providers;
  const activeDefaults = activeRemoteId ? remoteProvidersQuery.data?.defaults ?? defaults : defaults;
  const activeRemote = useMemo(
    () => (activeRemoteId ? remotes.find((r) => r.id === activeRemoteId) : undefined),
    [remotes, activeRemoteId]
  );

  // Sync saved theme preference from backend config.yaml on initial load
  useEffect(() => {
    if (themeSyncedRef.current || !providersQuery.data?.defaults?.theme) return;
    themeSyncedRef.current = true;
    const saved = providersQuery.data.defaults.theme;
    if (saved === 'dark' || saved === 'light') {
      setDark(saved === 'dark');
    }
  }, [providersQuery.data?.defaults?.theme]);

  const favStorageKey = currentUser?.id ? `tiamat_favorite_models:${currentUser.id}` : '';

  // Load user-scoped cached favorites on user switch, then sync from per-user backend endpoint (N19)
  useEffect(() => {
    if (!favStorageKey) {
      setFavoriteModels([]);
      return;
    }
    try {
      const raw = localStorage.getItem(favStorageKey);
      if (raw) {
        const parsed = JSON.parse(raw);
        if (Array.isArray(parsed)) {
          setFavoriteModels(parsed.filter((x): x is string => typeof x === 'string'));
          return;
        }
      }
    } catch {
      // ignore storage errors
    }
    setFavoriteModels([]);
  }, [favStorageKey]);

  useEffect(() => {
    if (!favStorageKey || !myFavoritesQuery.data) return;
    const saved = myFavoritesQuery.data.favorite_models ?? [];
    setFavoriteModels(saved);
    try {
      localStorage.setItem(favStorageKey, JSON.stringify(saved));
    } catch {
      // ignore storage errors
    }
  }, [favStorageKey, myFavoritesQuery.data]);

  const handleToggleFavoriteModel = useCallback(
    (key: string) => {
      const prev = favoriteModelsRef.current;
      const exists = prev.includes(key);
      const next = exists ? prev.filter((x) => x !== key) : [key, ...prev];
      setFavoriteModels(next);
      if (favStorageKey) {
        try {
          localStorage.setItem(favStorageKey, JSON.stringify(next));
        } catch {
          // ignore storage errors
        }
      }
      api.updateMyFavorites(next).catch(() => {});
    },
    [favStorageKey]
  );

  const handleToggleTheme = () => {
    const next = !dark;
    setDark(next);
    if (currentUser?.role === 'superadmin' || currentUser?.role === 'admin') {
      api.updateDefaults({ theme: next ? 'dark' : 'light' }).catch(() => {});
    }
  };

  const handleDeleteBot = async (botId: string) => {
    await api.deleteBot(botId);
    if (selectedBotId === botId) setSelectedBotId('');
    if (studioBot?.id === botId) setStudioBot(null);
    await qc.invalidateQueries({ queryKey: ['bots'] });
  };

  const activeBot = useMemo(() => {
    const targetId = activeSessionQuery.data?.session.bot_id || selectedBotId;
    if (activeRemoteId) {
      return remoteBots.find((b) => b.remote_id === activeRemoteId && b.id === targetId);
    }
    return bots.find((b) => b.id === targetId);
  }, [bots, remoteBots, activeRemoteId, activeSessionQuery.data?.session.bot_id, selectedBotId]);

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

  // Strictly only models from configured providers with auto-detected models (switches to remote providers when chatting remotely)
  const modelOptions = useMemo(() => {
    const out: { provider: string; model: string; label: string }[] = [];
    for (const p of activeProviders) {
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
  }, [activeProviders]);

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
        (o) => o.provider === activeDefaults.provider && o.model === activeDefaults.model
      );
      const pick = defMatch ?? modelOptions[0];
      setSelectedProvider(pick.provider);
      setSelectedModel(pick.model);
    }
  }, [modelOptions, activeDefaults.provider, activeDefaults.model, selectedProvider, selectedModel]);

  const {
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
  } = useSessionStream(
    activeSessionId,
    activeRemoteId,
    sessionTracesQuery.data?.traces,
    qc,
    () => setSwarmWindowOpen(true)
  );

  useEffect(() => {
    shouldAutoScrollRef.current = true;
    lastScrollTopRef.current = 0;
  }, [activeSessionId]);

  // N21: Any intentional upward scroll (even small) immediately unlocks auto-scroll;
  // only re-lock when the user scrolls back down near the bottom.
  const handleChatScroll = useCallback(() => {
    const el = chatScrollRef.current;
    if (!el) return;
    const curTop = el.scrollTop;
    if (programmaticScrollRef.current) {
      programmaticScrollRef.current = false;
      lastScrollTopRef.current = curTop;
      return;
    }
    const prevTop = lastScrollTopRef.current;
    lastScrollTopRef.current = curTop;
    const distanceFromBottom = el.scrollHeight - curTop - el.clientHeight;
    if (curTop < prevTop - 1) {
      shouldAutoScrollRef.current = false;
    } else if (distanceFromBottom < 40) {
      shouldAutoScrollRef.current = true;
    }
  }, []);

  useEffect(() => {
    if (!shouldAutoScrollRef.current) return;
    const el = chatScrollRef.current;
    if (el) {
      programmaticScrollRef.current = true;
      el.scrollTop = el.scrollHeight;
      lastScrollTopRef.current = el.scrollTop;
    } else {
      bottomRef.current?.scrollIntoView({ behavior: 'auto' });
    }
  }, [activeSessionQuery.data?.messages, liveSegments, pendingApprovals]);
  const handleStartNewSession = async (botId?: string, remoteId?: string) => {
    const targetBot = botId ?? selectedBotId;
    const targetRemote = remoteId ?? '';
    const sess = await api.createSession(
      {
        bot_id: targetBot || undefined,
        kind: 'bot_chat',
        title: 'New Session',
        workspace_dir: !targetRemote && pendingWorkspaceDir ? pendingWorkspaceDir : undefined,
      },
      targetRemote || undefined
    );
    setActiveRemoteId(targetRemote);
    setSelectedBotId(targetBot || '');
    setActiveSessionId(sess.id);
    await qc.invalidateQueries({ queryKey: [targetRemote ? 'remote-sessions' : 'sessions'] });
  };

  const handleOpenBotMeta = async (botId: string, remoteId?: string) => {
    const targetRemote = remoteId ?? '';
    setActiveRemoteId(targetRemote);
    setSelectedBotId(botId);
    const metaSess = await api.openBotMetaSession(botId, targetRemote || undefined);
    setActiveSessionId(metaSess.id);
    await qc.invalidateQueries({ queryKey: [targetRemote ? 'remote-sessions' : 'sessions'] });
  };

  const handleOpenTeamMeta = async (teamId: string) => {
    setActiveRemoteId('');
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
        await qc.invalidateQueries({ queryKey: ['session', activeRemoteId, activeSessionId] });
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
      await qc.invalidateQueries({ queryKey: ['session', activeRemoteId, activeSessionId] });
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
      const sess = await api.createSession(
        {
          bot_id: selectedBotId || undefined,
          kind: 'bot_chat',
          title: (text || pendingFiles[0]?.file.name || 'New Session').slice(0, 50),
          workspace_dir: !activeRemoteId && pendingWorkspaceDir ? pendingWorkspaceDir : undefined,
        },
        activeRemoteId || undefined
      );
      sid = sess.id;
      setActiveSessionId(sid);
      await qc.invalidateQueries({ queryKey: [activeRemoteId ? 'remote-sessions' : 'sessions'] });
    }

    let uploaded: Attachment[] = [];
    if (pendingFiles.length > 0) {
      setUploadingFiles(true);
      try {
        for (const pf of pendingFiles) {
          const att = await api.uploadAttachment(sid, pf.file, activeRemoteId || undefined);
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
    shouldAutoScrollRef.current = true;
    setIsStreaming(true);
    try {
      await api.sendMessage(
        sid,
        {
          content: text,
          provider: selectedProvider,
          model: selectedModel,
          reasoning_effort: effortLevel || undefined,
          execution_mode: activeDefaults.execution_mode || 'external_only',
          attachments: uploaded.length > 0 ? uploaded : undefined,
        },
        activeRemoteId || undefined
      );
      await qc.invalidateQueries({ queryKey: ['session', activeRemoteId, sid] });
    } catch (err) {
      setIsStreaming(false);
      setStreamError(err instanceof Error ? err.message : 'Failed to send message');
    }
  };

  const handleApproval = async (approvalId: string, approved: boolean) => {
    await api.resolveApproval(approvalId, approved, activeRemoteId || undefined);
    setPendingApprovals((prev) => prev.filter((a) => a.approval_id !== approvalId));
  };

  const handleStopTurn = async () => {
    if (!activeSessionId) return;
    try {
      await api.cancelSessionTurn(activeSessionId, activeRemoteId || undefined);
      setIsStreaming(false);
    } catch (err) {
      setStreamError(err instanceof Error ? `Failed to stop agent: ${err.message}` : 'Failed to stop agent');
    }
  };

  const handleRegenerate = async () => {
    if (!activeSessionId || isStreaming) return;
    if (!selectedProvider || !selectedModel) {
      setSettingsOpen(true);
      return;
    }
    setStreamError('');
    setLiveSegments([]);
    shouldAutoScrollRef.current = true;
    setIsStreaming(true);
    try {
      await api.regenerateSessionTurn(
        activeSessionId,
        {
          provider: selectedProvider,
          model: selectedModel,
          reasoning_effort: effortLevel || undefined,
          execution_mode: activeDefaults.execution_mode || 'external_only',
        },
        activeRemoteId || undefined
      );
      await qc.invalidateQueries({ queryKey: ['session', activeRemoteId, activeSessionId] });
    } catch (err) {
      setIsStreaming(false);
      setStreamError(err instanceof Error ? err.message : 'Failed to regenerate answer');
    }
  };

  const performBranchSession = async (upToMessageId: string) => {
    if (!activeSessionId || branching) return;
    setBranching(true);
    try {
      const forked = await api.forkSession(
        activeSessionId,
        { up_to_message_id: upToMessageId },
        activeRemoteId || undefined
      );
      setMetaBranchConfirm(null);
      setActiveSessionId(forked.id);
      await qc.invalidateQueries({ queryKey: [activeRemoteId ? 'remote-sessions' : 'sessions'] });
    } catch (err) {
      setStreamError(err instanceof Error ? err.message : 'Failed to branch session');
    } finally {
      setBranching(false);
    }
  };

  const handleRequestBranch = (upToMessageId: string) => {
    const kind = activeSessionQuery.data?.session.kind;
    if (kind === 'meta_bot' || kind === 'meta_team') {
      setMetaBranchConfirm({ messageId: upToMessageId });
      return;
    }
    void performBranchSession(upToMessageId);
  };

  const handleResetSessionCost = async () => {
    if (!activeSessionId || resettingCost) return;
    setResettingCost(true);
    try {
      await api.resetSessionCost(activeSessionId, activeRemoteId || undefined);
      await qc.invalidateQueries({ queryKey: ['session', activeRemoteId, activeSessionId] });
    } catch (err) {
      setStreamError(err instanceof Error ? `Failed to reset cost counter: ${err.message}` : 'Failed to reset cost counter');
    } finally {
      setResettingCost(false);
    }
  };

  const messages: Message[] = activeSessionQuery.data?.messages ?? [];
  const lastAssistantMessageId = useMemo(() => {
    for (let i = messages.length - 1; i >= 0; i--) {
      if (messages[i].role === 'assistant') {
        return messages[i].id;
      }
    }
    return '';
  }, [messages]);
  const showStopButton = isStreaming && !input.trim() && pendingFiles.length === 0 && Boolean(activeSessionId);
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

  const contextStats = useMemo(() => {
    // 1. Determine active model's max context window
    let maxTokens = 0;
    for (const p of activeProviders) {
      if (p.name !== selectedProvider) continue;
      const found = (p.models ?? []).find((m) => m.id === selectedModel);
      if (found?.context_window && found.context_window > 0) {
        maxTokens = found.context_window;
      }
      break;
    }
    if (maxTokens <= 0) {
      const id = (selectedModel || '').toLowerCase();
      if (id.includes('gemini-2') || id.includes('gemini-1.5') || id.includes('gemini-3') || id.includes('gpt-4.1')) {
        maxTokens = 1000000;
      } else if (id.includes('gpt-5')) {
        maxTokens = 400000;
      } else if (id.includes('codestral') || id.includes('devstral') || id.includes('qwen3') || id.includes('qwen-max') || id.includes('qwen-plus')) {
        maxTokens = 256000;
      } else if (id.includes('claude-') || id.includes('o1') || id.includes('o3') || id.includes('o4')) {
        maxTokens = 200000;
      } else {
        maxTokens = 128000;
      }
    }

    // 2. Determine current session context tokens from latest llm_call trace (+ live streaming delta) or char estimate
    let currentTokens = 0;
    const traces = sessionTracesQuery.data?.traces ?? [];
    for (let i = traces.length - 1; i >= 0; i--) {
      const tr = traces[i];
      if (tr.kind === 'llm_call' && (tr.prompt_tokens > 0 || tr.completion_tokens > 0)) {
        currentTokens = tr.prompt_tokens + tr.completion_tokens;
        break;
      }
    }
    if (currentTokens === 0 && messages.length > 0) {
      let chars = 0;
      for (const m of messages) {
        chars += (m.content?.length ?? 0) + (m.reasoning?.length ?? 0) + (m.tool_calls_json?.length ?? 0);
      }
      currentTokens = Math.round(chars / 4);
    }
    if (liveSegments.length > 0) {
      let liveChars = 0;
      for (const seg of liveSegments) {
        if (seg.kind === 'text' || seg.kind === 'reasoning') liveChars += seg.text.length;
        else if (seg.kind === 'tool') liveChars += (seg.tool.args?.length ?? 0) + (seg.tool.result?.length ?? 0);
      }
      currentTokens += Math.round(liveChars / 4);
    }

    const formatK = (n: number) => {
      const k = n / 1000;
      if (k === 0) return '0k';
      if (k < 10) return `${k.toFixed(1)}k`;
      return `${Math.round(k)}k`;
    };

    const pct = maxTokens > 0 ? Math.min(100, (currentTokens / maxTokens) * 100) : 0;
    return {
      currentTokens,
      maxTokens,
      currentLabel: formatK(currentTokens),
      maxLabel: formatK(maxTokens),
      pct,
    };
  }, [activeProviders, selectedProvider, selectedModel, sessionTracesQuery.data?.traces, messages, liveSegments]);

  const sessionCostStats = useMemo(() => {
    const traces = sessionTracesQuery.data?.traces ?? [];
    const resetIso = activeSessionQuery.data?.session.cost_reset_at;
    const resetMs = resetIso ? new Date(resetIso).getTime() : 0;

    let totalCost = 0;
    let promptTokens = 0;
    let cachedTokens = 0;
    let completionTokens = 0;
    let calls = 0;

    for (const tr of traces) {
      if (tr.kind !== 'llm_call' && tr.kind !== 'swarm_agent') continue;
      if (resetMs > 0) {
        const ts = new Date(tr.created_at).getTime();
        if (!Number.isNaN(ts) && ts < resetMs) continue;
      }
      totalCost += tr.cost_usd || 0;
      promptTokens += tr.prompt_tokens || 0;
      cachedTokens += tr.cached_tokens || 0;
      completionTokens += tr.completion_tokens || 0;
      calls++;
    }

    let label = '$0.00';
    if (totalCost > 0) {
      if (totalCost < 0.01) label = `$${totalCost.toFixed(4)}`;
      else if (totalCost < 1) label = `$${totalCost.toFixed(3)}`;
      else label = `$${totalCost.toFixed(2)}`;
    }

    return {
      totalCost,
      label,
      promptTokens,
      cachedTokens,
      completionTokens,
      calls,
      hasReset: resetMs > 0,
    };
  }, [sessionTracesQuery.data?.traces, activeSessionQuery.data?.session.cost_reset_at]);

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
        <DesktopTitleBar
          activeFloorMeta={activeFloorMeta}
          onClearFloor={() => setActiveFloor(null)}
        />
      )}

      {/* Main Workspace */}
      <div className="relative z-10 flex flex-1 min-h-0 overflow-hidden">
        {/* Collapsible Left Sidebar */}
        {sidebarOpen && (
          <AppSidebar
            dark={dark}
            sidebarTab={sidebarTab}
            onChangeTab={setSidebarTab}
            onOpenSettings={() => setSettingsOpen(true)}
            onToggleTheme={handleToggleTheme}
            onCollapse={() => setSidebarOpen(false)}
            bots={bots}
            remoteBots={remoteBots}
            botById={botById}
            teams={teams}
            sessions={sessions}
            avatarStates={avatarStates}
            selectedBotId={selectedBotId}
            activeSessionId={activeSessionId}
            activeRemoteId={activeRemoteId}
            currentUser={currentUser}
            officeEnabled={officeEnabled}
            onOpenOffice={handleOpenOffice}
            onOpenCreateBot={() => setCreatingBot(true)}
            onOpenBotMeta={handleOpenBotMeta}
            onOpenBotStudio={(b) => setStudioBot(b)}
            onStartNewBotSession={handleStartNewSession}
            onDeleteBot={handleDeleteBot}
            onOpenCreateTeam={() => {
              setEditingTeam(null);
              setTeamModalOpen(true);
            }}
            onOpenTeamMeta={handleOpenTeamMeta}
            onStartNewTeamSession={async (t) => {
              const sess = await api.createSession({
                kind: 'team',
                team_id: t.id,
                title: t.name,
                workspace_dir: pendingWorkspaceDir || undefined,
              });
              setActiveRemoteId('');
              setActiveSessionId(sess.id);
              qc.invalidateQueries({ queryKey: ['sessions'] });
            }}
            onEditTeam={(t) => {
              setEditingTeam(t);
              setTeamModalOpen(true);
            }}
            onDeleteTeam={async (t) => {
              await api.deleteTeam(t.id);
              qc.invalidateQueries({ queryKey: ['teams'] });
            }}
            onOpenNewSessionModal={() => setNewSessionModalOpen(true)}
            onSelectSession={(s) => {
              setActiveRemoteId(s.remote_id || '');
              setSelectedBotId(s.bot_id || '');
              setActiveSessionId(s.id);
            }}
            onDeleteSession={async (s) => {
              await api.deleteSession(s.id, s.remote_id || undefined);
              if (activeSessionId === s.id) setActiveSessionId('');
              qc.invalidateQueries({ queryKey: [s.remote_id ? 'remote-sessions' : 'sessions'] });
            }}
            onSignOut={async () => {
              await api.logout();
              setActiveSessionId('');
              qc.clear();
              qc.invalidateQueries({ queryKey: ['auth-me'] });
            }}
          />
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
                  onClick={() => handleOpenBotMeta(activeBot.id, activeRemoteId || undefined)}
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
                  {activeRemote && (
                    <span className="inline-flex items-center gap-1 rounded-full bg-sky-500/15 px-2 py-0.5 text-[10px] font-medium text-sky-600 dark:text-sky-300">
                      <Globe className="h-2.5 w-2.5" /> {activeRemote.name}
                    </span>
                  )}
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

            <div className="flex flex-col items-end gap-1.5 shrink-0">
              <div className="flex items-center gap-2">
                {activeSessionId && (
                  <button
                    type="button"
                    onClick={() => setSwarmWindowOpen((v) => !v)}
                    className={`inline-flex items-center gap-1.5 whitespace-nowrap rounded-xl border px-3 py-1.5 text-xs font-medium transition-colors cursor-pointer ${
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
                    className="inline-flex items-center gap-1.5 whitespace-nowrap rounded-xl border border-[var(--border)] bg-[var(--surface)] px-3 py-1.5 text-xs font-medium hover:bg-[var(--surface-subtle)] transition-colors cursor-pointer"
                  >
                    <SlidersHorizontal className="h-3.5 w-3.5" /> Edit Team
                  </button>
                )}
                {!activeTeam && activeBot && !activeRemoteId && (
                  <>
                    <button
                      type="button"
                      onClick={() => setDiscordBot(activeBot)}
                      className="inline-flex items-center gap-1.5 whitespace-nowrap rounded-xl border border-indigo-500/35 bg-indigo-500/10 px-3 py-1.5 text-xs font-medium text-indigo-600 dark:text-indigo-300 hover:bg-indigo-500/20 transition-colors cursor-pointer"
                    >
                      <MessageCircle className="h-3.5 w-3.5" />
                      {activeBot.config.discord?.enabled ? 'Discord' : 'Connect Discord'}
                    </button>
                    <button
                      type="button"
                      onClick={() => setStudioBot(activeBot)}
                      className="inline-flex items-center gap-1.5 whitespace-nowrap rounded-xl border border-[var(--border)] bg-[var(--surface)] px-3 py-1.5 text-xs font-medium hover:bg-[var(--surface-subtle)] transition-colors cursor-pointer"
                    >
                      <SlidersHorizontal className="h-3.5 w-3.5" /> Bot Studio
                    </button>
                  </>
                )}
                <button
                  type="button"
                  onClick={() => setSettingsOpen(true)}
                  className="inline-flex items-center gap-1.5 whitespace-nowrap rounded-xl border border-[var(--border)] bg-[var(--surface)] px-3 py-1.5 text-xs font-medium hover:bg-[var(--surface-subtle)] transition-colors cursor-pointer"
                >
                  <Settings className="h-3.5 w-3.5" /> Settings
                </button>
                <button
                  type="button"
                  onClick={() => handleStartNewSession()}
                  className="inline-flex items-center gap-1.5 whitespace-nowrap rounded-xl border border-[var(--border)] bg-[var(--surface)] px-3 py-1.5 text-xs font-medium hover:bg-[var(--surface-subtle)] transition-colors cursor-pointer"
                >
                  <Plus className="h-3.5 w-3.5" /> New Chat
                </button>
              </div>
              <div className="flex items-center justify-end gap-2">
                {activeSessionId && (
                  <div className="flex items-center gap-1 shrink-0">
                    <span
                      title={`Estimated session spend${sessionCostStats.hasReset ? ' (since reset)' : ''}: $${sessionCostStats.totalCost.toFixed(6)} · ${sessionCostStats.calls} call(s) · ${sessionCostStats.promptTokens.toLocaleString()} in (${sessionCostStats.cachedTokens.toLocaleString()} cached) / ${sessionCostStats.completionTokens.toLocaleString()} out`}
                      className="font-mono text-[10px] text-[var(--ink-muted)]"
                    >
                      {sessionCostStats.label}
                    </span>
                    <button
                      type="button"
                      disabled={resettingCost}
                      onClick={handleResetSessionCost}
                      title="Reset session cost counter to $0.00 (only calculate spend from now on)"
                      aria-label="Reset session cost counter"
                      className="rounded p-0.5 text-[var(--ink-muted)] hover:bg-[var(--surface-subtle)] hover:text-[var(--ink)] disabled:opacity-40 transition-colors cursor-pointer"
                    >
                      <RotateCw className={`h-2.5 w-2.5 ${resettingCost ? 'animate-spin' : ''}`} />
                    </button>
                    <span className="text-[10px] text-[var(--border)] select-none">|</span>
                  </div>
                )}
                <div
                  title={`${contextStats.currentTokens.toLocaleString()} / ${contextStats.maxTokens.toLocaleString()} tokens (${contextStats.pct.toFixed(1)}%)`}
                  className="flex items-center gap-2"
                >
                  <span className="shrink-0 font-mono text-[10px] text-[var(--ink-muted)]">
                    Context : {contextStats.currentLabel}/{contextStats.maxLabel}
                  </span>
                  <div className="h-1.5 w-20 overflow-hidden rounded-full bg-[var(--surface-subtle)] border border-[var(--border)]/60">
                    <div
                      style={{ width: `${contextStats.pct}%` }}
                      className={`h-full rounded-full transition-all duration-300 ${
                        contextStats.pct >= 80
                          ? 'bg-rose-500'
                          : contextStats.pct >= 60
                          ? 'bg-amber-500'
                          : 'bg-emerald-500'
                      }`}
                    />
                  </div>
                </div>
              </div>
            </div>
          </header>

          {/* Editorial Reading Column */}
          <div
            ref={chatScrollRef}
            onScroll={handleChatScroll}
            onWheel={(e) => {
              if (e.deltaY < 0) {
                shouldAutoScrollRef.current = false;
              }
            }}
            className="flex-1 overflow-y-auto px-4 py-8"
          >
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
                        {m.role === 'assistant' &&
                          m.id === lastAssistantMessageId &&
                          !isStreaming &&
                          liveSegments.length === 0 && (
                            <div className="flex items-center gap-1 pt-1">
                              <button
                                type="button"
                                onClick={handleRegenerate}
                                title="Regenerate answer"
                                className="inline-flex items-center gap-1 rounded-lg px-2 py-1 text-[11px] text-[var(--ink-muted)] hover:bg-[var(--surface-subtle)] hover:text-[var(--ink)] transition-colors cursor-pointer"
                                aria-label="Regenerate answer"
                              >
                                <RotateCcw className="h-3.5 w-3.5" />
                              </button>
                              <button
                                type="button"
                                disabled={branching}
                                onClick={() => handleRequestBranch(m.id)}
                                title="Branch into a new session"
                                className="inline-flex items-center gap-1 rounded-lg px-2 py-1 text-[11px] text-[var(--ink-muted)] hover:bg-[var(--surface-subtle)] hover:text-[var(--ink)] disabled:opacity-40 transition-colors cursor-pointer"
                                aria-label="Branch session"
                              >
                                <GitFork className="h-3.5 w-3.5" />
                              </button>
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
                    <option value="none">Effort: None</option>
                    <option value="low">Effort: Low</option>
                    <option value="medium">Effort: Medium</option>
                    <option value="high">Effort: High</option>
                  </select>
                  {modelOptions.length > 0 ? (
                    <ModelSelector
                      options={modelOptions}
                      value={`${selectedProvider}::${selectedModel}`}
                      favorites={favoriteModels}
                      onChange={(p, m) => {
                        setSelectedProvider(p);
                        setSelectedModel(m);
                      }}
                      onToggleFavorite={handleToggleFavoriteModel}
                      direction="up"
                    />
                  ) : (
                    <button
                      type="button"
                      onClick={() => setSettingsOpen(true)}
                      className="inline-flex items-center gap-1.5 rounded-full border border-amber-500/40 bg-amber-500/10 px-2.5 py-1 text-[11px] font-medium text-amber-700 dark:text-amber-300 hover:bg-amber-500/20 cursor-pointer"
                    >
                      <Settings className="h-3 w-3" /> No models configured — Open Settings
                    </button>
                  )}
                  {activeRemoteId ? (
                    <span
                      title={`Hosted on ${activeRemote?.name || 'remote server'}`}
                      className="inline-flex items-center gap-1.5 rounded-full border border-sky-500/30 bg-sky-500/10 px-2.5 py-1 text-[11px] font-medium text-sky-600 dark:text-sky-300"
                    >
                      <Globe className="h-3 w-3 shrink-0" />
                      <span>Remote workspace</span>
                    </span>
                  ) : (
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
                  )}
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
                {showStopButton ? (
                  <button
                    type="button"
                    onClick={handleStopTurn}
                    title="Stop agent"
                    className="flex h-8 w-8 items-center justify-center rounded-full bg-rose-600 text-white hover:bg-rose-700 transition-colors cursor-pointer"
                    aria-label="Stop agent"
                  >
                    <Square className="h-3.5 w-3.5 fill-current" />
                  </button>
                ) : (
                  <button
                    type="submit"
                    disabled={(!input.trim() && pendingFiles.length === 0) || modelOptions.length === 0 || uploadingFiles}
                    className="flex h-8 w-8 items-center justify-center rounded-full bg-[var(--ink)] text-[var(--bg)] hover:opacity-90 disabled:opacity-30 transition-opacity cursor-pointer"
                    aria-label="Send message"
                  >
                    <ArrowUp className="h-4 w-4" />
                  </button>
                )}
              </div>
            </form>
          </div>
        </main>

        {/* Right-side Resizable Workspace File Viewer */}
        {activeSessionId && (
          <WorkspaceFilePane
            sessionId={activeSessionId}
            remoteId={activeRemoteId || undefined}
            open={filePaneOpen}
            tabs={editedFileTabs}
            activePath={activeFileTabPath}
            onSelectTab={(path) => setActiveFileTabPath(path)}
            onCloseTab={closeFileTab}
            onClosePane={closeFilePane}
            onOpenPane={openFilePane}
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


      {/* Meta Session Branch Warning Modal */}
      {metaBranchConfirm && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/35 backdrop-blur-[2px] p-4">
          <div className="w-full max-w-md rounded-2xl border border-[var(--border)] bg-[var(--surface)] p-6 shadow-2xl space-y-4">
            <div className="flex items-start gap-3">
              <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-xl bg-amber-500/15 text-amber-600 dark:text-amber-400">
                <AlertTriangle className="h-5 w-5" />
              </div>
              <div className="space-y-1">
                <h3 className="font-serif text-xl leading-tight">Branching a Meta Session</h3>
                <p className="text-xs leading-relaxed text-[var(--ink-muted)]">
                  The new branched session will copy this conversation up to this point, but it{' '}
                  <strong className="text-[var(--ink)]">will not be a Meta Session</strong> — it will be a regular session without live cross-session awareness.
                </p>
              </div>
            </div>
            <div className="flex justify-end gap-2 pt-1">
              <button
                type="button"
                disabled={branching}
                onClick={() => setMetaBranchConfirm(null)}
                className="rounded-xl border border-[var(--border)] px-4 py-2 text-xs font-medium text-[var(--ink-muted)] hover:text-[var(--ink)] cursor-pointer"
              >
                Cancel
              </button>
              <button
                type="button"
                disabled={branching}
                onClick={() => performBranchSession(metaBranchConfirm.messageId)}
                className="inline-flex items-center gap-1.5 rounded-xl bg-[var(--ink)] px-4 py-2 text-xs font-medium text-[var(--bg)] hover:opacity-90 disabled:opacity-50 cursor-pointer"
              >
                <GitFork className="h-3.5 w-3.5" />
                {branching ? 'Branching…' : 'Branch Anyway'}
              </button>
            </div>
          </div>
        </div>
      )}

      {/* Create Bot Modal */}
      <CreateBotModal
        open={creatingBot}
        onClose={() => setCreatingBot(false)}
        onCreated={(created) => {
          setSelectedBotId(created.id);
          qc.invalidateQueries({ queryKey: ['bots'] });
        }}
      />

      {/* Bot Studio Drawer */}
      <BotStudioDrawer
        bot={studioBot}
        providers={providers}
        globalSwarmModels={defaults.swarm_allowed_models ?? []}
        onClose={() => setStudioBot(null)}
        onOpenDiscord={(b) => setDiscordBot(b)}
        onUpdated={(updated) => {
          setStudioBot(updated);
          qc.invalidateQueries({ queryKey: ['bots'] });
          qc.invalidateQueries({ queryKey: ['mcp-tools'] });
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
        favoriteModels={favoriteModels}
        onToggleFavoriteModel={handleToggleFavoriteModel}
        currentUser={currentUser}
        onClose={() => setSettingsOpen(false)}
        onChanged={() => {
          qc.invalidateQueries({ queryKey: ['providers'] });
          qc.invalidateQueries({ queryKey: ['auth-me'] });
          qc.invalidateQueries({ queryKey: ['remotes'] });
          qc.invalidateQueries({ queryKey: ['remote-bots'] });
          qc.invalidateQueries({ queryKey: ['remote-sessions'] });
          qc.invalidateQueries({ queryKey: ['mcp-tools'] });
        }}
      />
    </div>
  );
}
