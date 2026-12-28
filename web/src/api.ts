import type { AppDefaults, Attachment, AuthMeResponse, BotDiscordStatus, BotSnapshot, ExecutionMode, MCPServerStatus, Message, ProviderConfig, RemoteServer, Session, TeamConfig, User, WorkspaceFileResponse } from './types';

function apiBase(remoteId?: string): string {
  return remoteId ? `/api/remotes/${encodeURIComponent(remoteId)}` : '/api';
}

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
  createOfficeLaunchToken: () =>
    req<{ url: string; expires_in: number }>('/api/office/launch-token', { method: 'POST' }),
  login: (username: string, password: string) =>
    req<{ authenticated: boolean; user: User }>('/api/auth/login', {
      method: 'POST',
      body: JSON.stringify({ username, password }),
    }),
  logout: () => req<{ ok: boolean }>('/api/auth/logout', { method: 'POST' }),
  listUsers: () =>
    req<{ users: User[]; mcp_permissions?: Record<string, Record<string, boolean>> }>('/api/users'),
  createUser: (body: { username: string; password: string; role: 'user' | 'admin' }) =>
    req<User>('/api/users', { method: 'POST', body: JSON.stringify(body) }),
  deleteUser: (id: string) =>
    req<void>(`/api/users/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  getUserMCPPermissions: (userId: string) =>
    req<{ user_id: string; permissions: Record<string, boolean> }>(
      `/api/users/${encodeURIComponent(userId)}/mcp`
    ),
  updateUserMCPPermissions: (userId: string, permissions: Record<string, boolean>) =>
    req<{ user_id: string; permissions: Record<string, boolean> }>(
      `/api/users/${encodeURIComponent(userId)}/mcp`,
      { method: 'PUT', body: JSON.stringify({ permissions }) }
    ),
  getMyFavorites: () => req<{ favorite_models: string[] }>('/api/me/favorites'),
  updateMyFavorites: (favoriteModels: string[]) =>
    req<{ favorite_models: string[] }>('/api/me/favorites', {
      method: 'PUT',
      body: JSON.stringify({ favorite_models: favoriteModels }),
    }),
  getProviders: (remoteId?: string) =>
    req<{ providers: ProviderConfig[]; defaults: AppDefaults; pricing_updated_at?: string }>(`${apiBase(remoteId)}/providers`),
  updateProvider: (
    name: string,
    body: { api_key?: string; base_url?: string; protocol?: 'openai' | 'anthropic'; clear_key?: boolean; enabled?: boolean }
  ) =>
    req<{ provider: ProviderConfig; defaults: AppDefaults }>(
      `/api/providers/${encodeURIComponent(name)}`,
      { method: 'PUT', body: JSON.stringify(body) }
    ),
  updateProviderModelPricing: (
    name: string,
    body: {
      model_id: string;
      input_cost_per_1m: number;
      output_cost_per_1m: number;
      cached_input_cost_per_1m: number;
    }
  ) =>
    req<{ provider: ProviderConfig }>(
      `/api/providers/${encodeURIComponent(name)}/pricing`,
      { method: 'PUT', body: JSON.stringify(body) }
    ),
  syncLivePricing: () =>
    req<{ updated: number; pricing_updated_at?: string; providers: ProviderConfig[] }>(
      '/api/pricing/sync',
      { method: 'POST' }
    ),
  resetPricing: () =>
    req<{ pricing_updated_at?: string; providers: ProviderConfig[] }>(
      '/api/pricing/reset',
      { method: 'POST' }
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
    tool_limit_enabled?: boolean;
    max_tool_iterations?: number;
    swarm_allowed_models?: string[];
    favorite_models?: string[];
  }) =>
    req<{ defaults: AppDefaults }>('/api/config/defaults', {
      method: 'PUT',
      body: JSON.stringify(body),
    }),
  listRemotes: () => req<{ remotes: RemoteServer[] }>('/api/remotes'),
  connectRemote: (body: { name?: string; base_url: string; username: string; password: string }) =>
    req<RemoteServer>('/api/remotes', { method: 'POST', body: JSON.stringify(body) }),
  reauthRemote: (id: string, body: { username?: string; password: string }) =>
    req<RemoteServer>(`/api/remotes/${encodeURIComponent(id)}/reauth`, {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  deleteRemote: (id: string) =>
    req<void>(`/api/remotes/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  listBots: (remoteId?: string) => req<{ bots: BotSnapshot[] }>(`${apiBase(remoteId)}/bots`),
  createBot: (body: { id: string; name: string; provider?: string; model?: string; avatar?: { palette?: string; eyes?: string }; soul?: string }) =>
    req<BotSnapshot>('/api/bots', { method: 'POST', body: JSON.stringify(body) }),
  updateBotFile: (botId: string, filename: string, content: string) =>
    req<BotSnapshot>(`/api/bots/${encodeURIComponent(botId)}/files/${encodeURIComponent(filename)}`, {
      method: 'PUT',
      body: JSON.stringify({ content }),
    }),
  updateBotSettings: (
    botId: string,
    body: {
      name?: string;
      avatar?: { palette?: string; head?: string; eyes?: string };
      visibility?: 'private' | 'public' | 'shared';
      shared_with?: string[];
    }
  ) =>
    req<BotSnapshot>(`/api/bots/${encodeURIComponent(botId)}/settings`, {
      method: 'PATCH',
      body: JSON.stringify(body),
    }),
  updateBotSwarmModels: (botId: string, swarmAllowedModels: string[]) =>
    req<BotSnapshot>(`/api/bots/${encodeURIComponent(botId)}/swarm-models`, {
      method: 'PUT',
      body: JSON.stringify({ swarm_allowed_models: swarmAllowedModels }),
    }),
  updateBotMCPAllowlist: (botId: string, mcpAllowlist: string[]) =>
    req<BotSnapshot>(`/api/bots/${encodeURIComponent(botId)}/mcp-allowlist`, {
      method: 'PUT',
      body: JSON.stringify({ mcp_allowlist: mcpAllowlist }),
    }),
  deleteBot: (botId: string) =>
    req<void>(`/api/bots/${encodeURIComponent(botId)}`, { method: 'DELETE' }),
  openBotMetaSession: (botId: string, remoteId?: string) =>
    req<Session>(`${apiBase(remoteId)}/bots/${encodeURIComponent(botId)}/meta-session`, { method: 'POST' }),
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
  listSessions: (botId?: string, remoteId?: string) =>
    req<{ sessions: Session[] }>(`${apiBase(remoteId)}/sessions${botId ? `?bot_id=${encodeURIComponent(botId)}` : ''}`),
  createSession: (body: { bot_id?: string; team_id?: string; kind?: string; title?: string; workspace_dir?: string }, remoteId?: string) =>
    req<Session>(`${apiBase(remoteId)}/sessions`, { method: 'POST', body: JSON.stringify(body) }),
  getSession: (id: string, remoteId?: string) =>
    req<{ session: Session; messages: Message[] }>(`${apiBase(remoteId)}/sessions/${encodeURIComponent(id)}`),
  getSessionWorkspaceFile: (id: string, filePath: string, remoteId?: string) =>
    req<WorkspaceFileResponse>(
      `${apiBase(remoteId)}/sessions/${encodeURIComponent(id)}/workspace-file?path=${encodeURIComponent(filePath)}`
    ),
  listSessionTraces: (id: string, remoteId?: string) =>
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
        cached_tokens?: number;
        cost_usd: number;
        latency_ms: number;
        status: string;
        payload_json?: string;
        created_at: string;
      }[];
    }>(`${apiBase(remoteId)}/sessions/${encodeURIComponent(id)}/traces`),
  updateSessionWorkspace: (id: string, workspaceDir: string) =>
    req<Session>(`/api/sessions/${encodeURIComponent(id)}/workspace`, {
      method: 'PATCH',
      body: JSON.stringify({ workspace_dir: workspaceDir }),
    }),
  resetSessionCost: (id: string, remoteId?: string) =>
    req<Session>(`${apiBase(remoteId)}/sessions/${encodeURIComponent(id)}/cost-reset`, {
      method: 'POST',
    }),
  pickFolder: () => req<{ path: string; canceled: boolean }>('/api/dialog/pick-folder', { method: 'POST' }),
  deleteSession: (id: string, remoteId?: string) =>
    req<void>(`${apiBase(remoteId)}/sessions/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  uploadAttachment: async (sessionId: string, file: File, remoteId?: string): Promise<Attachment> => {
    const fd = new FormData();
    fd.append('file', file);
    const res = await fetch(`${apiBase(remoteId)}/sessions/${encodeURIComponent(sessionId)}/attachments`, {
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
    },
    remoteId?: string
  ) =>
    req<{ message: Message }>(`${apiBase(remoteId)}/sessions/${encodeURIComponent(sessionId)}/messages`, {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  cancelSessionTurn: (sessionId: string, remoteId?: string) =>
    req<{ cancelled: boolean }>(`${apiBase(remoteId)}/sessions/${encodeURIComponent(sessionId)}/cancel`, {
      method: 'POST',
    }),
  regenerateSessionTurn: (
    sessionId: string,
    body: {
      provider?: string;
      model?: string;
      reasoning_effort?: string;
      execution_mode?: ExecutionMode;
    },
    remoteId?: string
  ) =>
    req<{ regenerating: boolean; last_user_message_id: string }>(
      `${apiBase(remoteId)}/sessions/${encodeURIComponent(sessionId)}/regenerate`,
      {
        method: 'POST',
        body: JSON.stringify(body),
      }
    ),
  forkSession: (
    sessionId: string,
    body?: { up_to_message_id?: string; title?: string },
    remoteId?: string
  ) =>
    req<Session>(`${apiBase(remoteId)}/sessions/${encodeURIComponent(sessionId)}/fork`, {
      method: 'POST',
      body: JSON.stringify(body ?? {}),
    }),
  sessionStreamUrl: (sessionId: string, remoteId?: string) =>
    `${apiBase(remoteId)}/sessions/${encodeURIComponent(sessionId)}/stream`,
  listMCPServers: () =>
    req<{ servers: MCPServerStatus[]; user_permissions?: Record<string, boolean> }>('/api/mcp/servers'),
  upsertMCPServer: (body: {
    name: string;
    transport: 'stdio' | 'http' | 'sse';
    command?: string;
    args?: string[];
    env?: Record<string, string>;
    url?: string;
    headers?: Record<string, string>;
    requires_approval?: string[];
  }) =>
    req<{ servers: MCPServerStatus[]; warning?: string }>('/api/mcp/servers', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  reconnectMCPServer: (name: string) =>
    req<{ servers: MCPServerStatus[]; warning?: string }>(
      `/api/mcp/servers/${encodeURIComponent(name)}/reconnect`,
      { method: 'POST' }
    ),
  deleteMCPServer: (name: string) =>
    req<{ servers: MCPServerStatus[] }>(`/api/mcp/servers/${encodeURIComponent(name)}`, {
      method: 'DELETE',
    }),
  listMCPTools: (botId?: string) =>
    req<{ tools: { name: string; description?: string }[] }>(
      `/api/mcp/tools${botId ? `?bot_id=${encodeURIComponent(botId)}` : ''}`
    ),
  resolveApproval: (approvalId: string, approved: boolean, remoteId?: string) =>
    req<{ approval_id: string; approved: boolean }>(`${apiBase(remoteId)}/approvals/${encodeURIComponent(approvalId)}`, {
      method: 'POST',
      body: JSON.stringify({ approved }),
    }),
  listTeams: () => req<{ teams: TeamConfig[] }>('/api/teams'),
  upsertTeam: (team: TeamConfig) =>
    req<TeamConfig>('/api/teams', { method: 'POST', body: JSON.stringify(team) }),
  deleteTeam: (id: string) =>
    req<void>(`/api/teams/${encodeURIComponent(id)}`, { method: 'DELETE' }),
};
