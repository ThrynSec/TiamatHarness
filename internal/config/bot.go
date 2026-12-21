package config

// BotConfig represents ~/.tiamat/bots/<id>/bot.yaml.
type BotConfig struct {
	ID           string           `yaml:"id" json:"id"`
	Name         string           `yaml:"name" json:"name"`
	OwnerID      string           `yaml:"owner_id,omitempty" json:"owner_id,omitempty"`
	Visibility   string           `yaml:"visibility,omitempty" json:"visibility,omitempty"` // "private" | "public" | "shared"
	SharedWith   []string         `yaml:"shared_with,omitempty" json:"shared_with,omitempty"`
	Provider     string           `yaml:"provider,omitempty" json:"provider,omitempty"`
	Model        string           `yaml:"model,omitempty" json:"model,omitempty"`
	Avatar             AvatarConfig     `yaml:"avatar,omitempty" json:"avatar"`
	MCPAllowlist       []string         `yaml:"mcp_allowlist,omitempty" json:"mcp_allowlist,omitempty"`
	BuiltinAllowlist   *[]string        `yaml:"builtin_allowlist,omitempty" json:"builtin_allowlist,omitempty"` // nil = all built-ins (subject to execution policy); non-nil = strict allowlist enforced in ListTools & Execute
	SwarmAllowedModels []string         `yaml:"swarm_allowed_models,omitempty" json:"swarm_allowed_models,omitempty"` // ["provider/model", ...] overrides global default when non-empty
	Discord            DiscordBotConfig `yaml:"discord,omitempty" json:"discord"`
}

type AvatarConfig struct {
	Palette string `yaml:"palette,omitempty" json:"palette,omitempty"`
	Head    string `yaml:"head,omitempty" json:"head,omitempty"` // horned | crowned | frilled | wyrm | hatchling | drake | serpent | gargoyle | hydra | crystal
	Eyes    string `yaml:"eyes,omitempty" json:"eyes,omitempty"` // dots | arcs | pills | stars | halfmoons | hearts | wink | cat
}

type DiscordBotConfig struct {
	Enabled              bool     `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	TokenEnv             string   `yaml:"token_env,omitempty" json:"token_env,omitempty"`
	Token                string   `yaml:"token,omitempty" json:"-"`
	AdminUserIDs         []string `yaml:"admin_user_ids,omitempty" json:"admin_user_ids,omitempty"`
	ChannelIDs           []string `yaml:"channel_ids,omitempty" json:"channel_ids,omitempty"`
	DebounceMs           int      `yaml:"debounce_ms,omitempty" json:"debounce_ms,omitempty"`
	JitterMinutes        int      `yaml:"jitter_minutes,omitempty" json:"jitter_minutes,omitempty"`
	MaxUnsolicitedPerDay int      `yaml:"max_unsolicited_per_day,omitempty" json:"max_unsolicited_per_day,omitempty"`
	DiscordTools         []string `yaml:"discord_tools,omitempty" json:"discord_tools,omitempty"`
	LocalMCPTools        []string `yaml:"local_mcp_tools,omitempty" json:"local_mcp_tools,omitempty"`
	Muted                bool     `yaml:"muted,omitempty" json:"muted,omitempty"`
}
