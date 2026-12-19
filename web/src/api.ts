import type { AppDefaults, Attachment, AuthMeResponse, BotDiscordStatus, BotSnapshot, ExecutionMode, Message, ProviderConfig, Session, TeamConfig, User, WorkspaceFileResponse } from './types';

async function req<T>(url: string, init?: RequestInit): Promise<T> {
  const res = await fetch(url, {
    headers: { 'Content-Type': 'application/json', ...(init?.headers ?? {}) },
    ...init,
  });
  if (!res.ok) {
    const err = await res.json().catch(() => ({ error: res.statusText }));
    throw new Error(err.error || `HTTP ${res.status}`);
  }
  if (res.status === 204) return undefined as T;
  return res.json();
}

export const api = {
  getAuthMe: () => req<AuthMeResponse>('/api/auth/me'),
  login: (username: string, password: string) =>
    req<{ authenticated: boolean; user: User }>('/api/auth/login', {
      method: 'POST',
      body: JSON.stringify({ username, password }),
    }),
  logout: () => req<{ ok: boolean }>('/api/auth/logout', { method: 'POST' }),
  listUsers: () => req<{ users: User[] }>('/api/users'),
  createUser: (body: { username: string; password: string; role: 'user' | 'admin' }) =>
    req<User>('/api/users', { method: 'POST', body: JSON.stringify(body) }),
  deleteUser: (id: string) =>
    req<void>(`/api/users/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  getProviders: () =>
    req<{ providers: ProviderConfig[]; defaults: AppDefaults }>('/api/providers'),
  updateProvider: (
    name: string,
    body: { api_key?: string; base_url?: string; clear_key?: boolean; enabled?: boolean }
  ) =>
    req<{ provider: ProviderConfig; defaults: AppDefaults }>(
      `/api/providers/${encodeURIComponent(name)}`,
      { method: 'PUT', body: JSON.stringify(body) }
    ),
  detectProviderModels: (name: string) =>
    req<{ provider: ProviderConfig; defaults: AppDefaults }>(
      `/api/providers/${encodeURIComponent(name)}/detect`,
      { method: 'POST' }
    ),
  updateDefaults: (body: {
    provider?: string;
    model?: string;
    theme?: string;
    admin_see_all?: boolean;
    execution_mode?: ExecutionMode;
    max_tool_iterations?: number;
  }) =>
    req<{ defaults: AppDefaults }>('/api/config/defaults', {
      method: 'PUT',
      body: JSON.stringify(body),
    }),
  listBots: () => req<{ bots: BotSnapshot[] }>('/api/bots'),
  createBot: (body: { id: string; name: string; provider?: string; model?: string; avatar?: { palette?: string; eyes?: string }; soul?: string }) =>
    req<BotSnapshot>('/api/bots', { method: 'POST', body: JSON.stringify(body) }),
  updateBotFile: (botId: string, filename: string, content: string) =>
    req<BotSnapshot>(`/api/bots/${encodeURIComponent(botId)}/files/${encodeURIComponent(filename)}`, {
      method: 'PUT',
      body: JSON.stringify({ content }),
    }),
  deleteBot: (botId: string) =>
    req<void>(`/api/bots/${encodeURIComponent(botId)}`, { method: 'DELETE' }),
  openBotMetaSession: (botId: string) =>
    req<Session>(`/api/bots/${encodeURIComponent(botId)}/meta-session`, { method: 'POST' }),
  openTeamMetaSession: (teamId: string) =>
    req<Session>(`/api/teams/${encodeURIComponent(teamId)}/meta-session`, { method: 'POST' }),
  getBotDiscord: (botId: string) =>
    req<BotDiscordStatus>(`/api/bots/${encodeURIComponent(botId)}/discord`),
  updateBotDiscord: (
    botId: string,
    body: {
      enabled: boolean;
      token?: string;
      clear_token?: boolean;
      admin_user_ids?: string[];
      channel_ids?: string[];
      debounce_ms?: number;
    }
  ) =>
    req<BotDiscordStatus>(`/api/bots/${encodeURIComponent(botId)}/discord`, {
      method: 'PUT',
      body: JSON.stringify(body),
    }),
  muteBotDiscord: (botId: string, muted: boolean) =>
    req<BotDiscordStatus>(`/api/bots/${encodeURIComponent(botId)}/discord/mute`, {
      method: 'POST',
      body: JSON.stringify({ muted }),
    }),
  listSessions: (botId?: string) =>
    req<{ sessions: Session[] }>(`/api/sessions${botId ? `?bot_id=${encodeURIComponent(botId)}` : ''}`),
  createSession: (body: { bot_id?: string; team_id?: string; kind?: string; title?: string; workspace_dir?: string }) =>
    req<Session>('/api/sessions', { method: 'POST', body: JSON.stringify(body) }),
  getSession: (id: string) =>
    req<{ session: Session; messages: Message[] }>(`/api/sessions/${encodeURIComponent(id)}`),
  getSessionWorkspaceFile: (id: string, filePath: string) =>
    req<WorkspaceFileResponse>(
      `/api/sessions/${encodeURIComponent(id)}/workspace-file?path=${encodeURIComponent(filePath)}`
    ),
  listSessionTraces: (id: string) =>
    req<{
      traces: {
        id: string;
        session_id: string;
        parent_trace_id?: string;
        kind: string;
        bot_id?: string;
        model?: string;
        prompt_tokens: number;
        completion_tokens: number;
        cost_usd: number;
        latency_ms: number;
        status: string;
        payload_json?: string;
        created_at: string;
      }[];
    }>(`/api/sessions/${encodeURIComponent(id)}/traces`),
  updateSessionWorkspace: (id: string, workspaceDir: string) =>
    req<Session>(`/api/sessions/${encodeURIComponent(id)}/workspace`, {
      method: 'PATCH',
      body: JSON.stringify({ workspace_dir: workspaceDir }),
    }),
  pickFolder: () => req<{ path: string; canceled: boolean }>('/api/dialog/pick-folder', { method: 'POST' }),
  deleteSession: (id: string) =>
    req<void>(`/api/sessions/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  uploadAttachment: async (sessionId: string, file: File): Promise<Attachment> => {
    const fd = new FormData();
    fd.append('file', file);
    const res = await fetch(`/api/sessions/${encodeURIComponent(sessionId)}/attachments`, {
      method: 'POST',
      body: fd,
    });
    if (!res.ok) {
      const err = await res.json().catch(() => ({ error: res.statusText }));
      throw new Error(err.error || `HTTP ${res.status}`);
    }
    return res.json();
  },
  sendMessage: (
    sessionId: string,
    body: {
      content: string;
      provider?: string;
      model?: string;
      reasoning_effort?: string;
      execution_mode?: ExecutionMode;
      attachments?: Attachment[];
    }
  ) =>
    req<{ message: Message }>(`/api/sessions/${encodeURIComponent(sessionId)}/messages`, {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  listMCPTools: (botId?: string) =>
    req<{ tools: { name: string; description?: string }[] }>(
      `/api/mcp/tools${botId ? `?bot_id=${encodeURIComponent(botId)}` : ''}`
    ),
  resolveApproval: (approvalId: string, approved: boolean) =>
    req<{ approval_id: string; approved: boolean }>(`/api/approvals/${encodeURIComponent(approvalId)}`, {
      method: 'POST',
      body: JSON.stringify({ approved }),
    }),
  listTeams: () => req<{ teams: TeamConfig[] }>('/api/teams'),
  upsertTeam: (team: TeamConfig) =>
    req<TeamConfig>('/api/teams', { method: 'POST', body: JSON.stringify(team) }),
  deleteTeam: (id: string) =>
    req<void>(`/api/teams/${encodeURIComponent(id)}`, { method: 'DELETE' }),
};
