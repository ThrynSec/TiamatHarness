export type AvatarPalette =
  | 'warm_sage'
  | 'slate_mist'
  | 'soft_terracotta'
  | 'muted_lavender'
  | 'sand_ochre'
  | 'dusty_rose'
  | 'muted_teal'
  | 'tiamat_crimson'
  | 'warm_pebble'
  | 'moss_olive';

export type AvatarHead =
  | 'horned'
  | 'crowned'
  | 'frilled'
  | 'wyrm'
  | 'hatchling'
  | 'drake'
  | 'serpent'
  | 'gargoyle'
  | 'hydra'
  | 'crystal';

export type AvatarEyes =
  | 'dots'
  | 'arcs'
  | 'pills'
  | 'stars'
  | 'halfmoons'
  | 'hearts'
  | 'wink'
  | 'cat';

export type AvatarState = 'idle' | 'thinking' | 'answering' | 'error';

export interface BotConfig {
  id: string;
  name: string;
  owner_id?: string;
  visibility?: 'private' | 'public' | 'shared' | string;
  shared_with?: string[];
  provider?: string;
  model?: string;
  avatar: {
    palette?: AvatarPalette | string;
    head?: AvatarHead | string;
    eyes?: AvatarEyes | string;
  };
  mcp_allowlist?: string[];
  builtin_allowlist?: string[];
  swarm_allowed_models?: string[];
  discord?: {
    enabled?: boolean;
    muted?: boolean;
  };
}

export interface BotSnapshot {
  id: string;
  config: BotConfig;
  soul: string;
  heartbeat: string;
  memory: string;
  skills: string;
  updated_at: string;
  remote_id?: string;
  remote_name?: string;
}

export interface RemoteServer {
  id: string;
  name: string;
  base_url: string;
  username: string;
  status: 'connected' | 'auth_expired' | 'unreachable' | string;
  last_error?: string;
  last_checked_at?: string;
}

export interface MCPServerStatus {
  name: string;
  transport: 'stdio' | 'http' | 'sse' | string;
  command?: string;
  args?: string[];
  url?: string;
  requires_approval?: string[];
  status: 'connected' | 'connecting' | 'error' | string;
  tool_count: number;
  tools?: string[];
  last_error?: string;
}

export interface Session {
  id: string;
  kind: 'bot_chat' | 'heartbeat' | 'discord' | 'team' | 'meta_bot' | 'meta_team';
  bot_id?: string;
  team_id?: string;
  external_id?: string;
  title: string;
  workspace_dir?: string;
  parent_session_id?: string;
  cost_reset_at?: string;
  created_at: string;
  updated_at: string;
  remote_id?: string;
  remote_name?: string;
}

export interface WorkspaceFileResponse {
  path: string;
  content: string;
  size: number;
  ext: string;
  is_binary: boolean;
  truncated: boolean;
}

export interface EditedFileTab {
  path: string;
  tool?: string;
  updatedAt: number;
}

export interface Attachment {
  id: string;
  name: string;
  mime_type: string;
  size: number;
  kind: 'image' | 'text' | 'binary';
  url: string;
}

export interface Message {
  id: string;
  session_id: string;
  role: 'user' | 'assistant' | 'tool' | 'system';
  author_name?: string;
  content: string;
  reasoning?: string;
  tool_calls_json?: string;
  tool_call_id?: string;
  attachments_json?: string;
  created_at: string;
}

export interface ProviderConfig {
  name: string;
  display_name: string;
  protocol: string;
  base_url: string;
  api_key_env?: string;
  needs_api_key: boolean;
  has_key: boolean;
  enabled: boolean;
  configured: boolean;
  models: {
    id: string;
    name?: string;
    context_window?: number;
    input_cost_per_1m?: number;
    output_cost_per_1m?: number;
    cached_input_cost_per_1m?: number;
    custom_price?: boolean;
  }[];
}

export interface PendingApproval {
  approval_id: string;
  tool_name: string;
  args: unknown;
  bot_id?: string;
}

export interface LiveToolEvent {
  call_id: string;
  name: string;
  args: string;
  result?: string;
  status: 'running' | 'ok' | 'error' | 'denied';
}

export interface SwarmUpdate {
  trace_id: string;
  role: string;
  status: string;
  summary?: string;
}

export interface TeamHandoff {
  from_bot: string;
  to_bot: string;
  brief: string;
}

export type ExecutionMode = 'prompt_each' | 'external_only' | 'yolo' | 'team_lead';

export interface AppDefaults {
  provider: string;
  model: string;
  theme: string;
  admin_see_all?: boolean;
  execution_mode?: ExecutionMode;
  tool_limit_enabled?: boolean;
  max_tool_iterations?: number;
  swarm_allowed_models?: string[];
  favorite_models?: string[];
}

export interface TeamConfig {
  id: string;
  name: string;
  owner_id?: string;
  visibility?: 'private' | 'public' | 'shared' | string;
  shared_with?: string[];
  mode: 'leader' | 'leaderless';
  leader_bot_id?: string;
  member_bot_ids: string[];
  max_turns?: number;
}

export interface BotDiscordStatus {
  bot_id: string;
  enabled: boolean;
  connected: boolean;
  muted: boolean;
  has_token: boolean;
  token_env?: string;
  admin_user_ids: string[];
  channel_ids: string[];
  debounce_ms: number;
  jitter_minutes: number;
  max_unsolicited_per_day: number;
  last_error?: string;
}

export interface User {
  id: string;
  username: string;
  role: 'superadmin' | 'admin' | 'user';
  created_at?: string;
}

export interface AuthMeResponse {
  authenticated: boolean;
  has_web_users: boolean;
  office_enabled?: boolean;
  user?: User;
}
