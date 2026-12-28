package config

import (
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"

	"tiamat-harness/internal/secrets"
)

// Config represents the global ~/.tiamat/config.yaml configuration.
type Config struct {
	HomeDir    string                     `yaml:"-"`
	Server     ServerConfig               `yaml:"server"`
	Defaults   DefaultsConfig             `yaml:"defaults"`
	Providers  []ProviderConfig           `yaml:"providers"`
	MCPServers map[string]MCPServerConfig `yaml:"mcp_servers,omitempty"`
}

type ServerConfig struct {
	Host               string   `yaml:"host"`
	Port               int      `yaml:"port"`
	CORSAllowedOrigins []string `yaml:"cors_allowed_origins,omitempty" json:"cors_allowed_origins,omitempty"`
	OfficeDistDir      string   `yaml:"office_dist_dir,omitempty" json:"office_dist_dir,omitempty"`
}

type DefaultsConfig struct {
	Provider          string `yaml:"provider" json:"provider"`
	Model             string `yaml:"model" json:"model"`
	Theme             string `yaml:"theme" json:"theme"`
	AdminSeeAll       bool   `yaml:"admin_see_all,omitempty" json:"admin_see_all"`
	ExecutionMode      string   `yaml:"execution_mode,omitempty" json:"execution_mode"` // "prompt_each" | "external_only" | "yolo" | "team_lead"
	ToolLimitEnabled   bool     `yaml:"tool_limit_enabled,omitempty" json:"tool_limit_enabled"`
	MaxToolIterations  int      `yaml:"max_tool_iterations,omitempty" json:"max_tool_iterations"`
	SwarmAllowedModels []string `yaml:"swarm_allowed_models,omitempty" json:"swarm_allowed_models,omitempty"` // ["provider/model", ...]
	FavoriteModels     []string `yaml:"favorite_models,omitempty" json:"favorite_models,omitempty"`           // ["provider::model", ...]
}

type ProviderConfig struct {
	Name          string            `yaml:"name" json:"name"`
	DisplayName   string            `yaml:"display_name,omitempty" json:"display_name,omitempty"`
	Protocol      string            `yaml:"protocol" json:"protocol"` // "openai" | "anthropic"
	BaseURL       string            `yaml:"base_url" json:"base_url"`
	APIKeyEnv     string            `yaml:"api_key_env,omitempty" json:"api_key_env,omitempty"`
	APIKey        string            `yaml:"api_key,omitempty" json:"-"`
	RequiresKey   *bool             `yaml:"requires_key,omitempty" json:"requires_key,omitempty"`
	Enabled       bool              `yaml:"enabled,omitempty" json:"enabled"`
	CustomHeaders map[string]string `yaml:"custom_headers,omitempty" json:"custom_headers,omitempty"`
	Models        []ModelConfig     `yaml:"models,omitempty" json:"models,omitempty"`
}

// NeedsAPIKey returns true unless RequiresKey is explicitly false (e.g. Local provider).
func (p ProviderConfig) NeedsAPIKey() bool {
	if p.RequiresKey != nil {
		return *p.RequiresKey
	}
	return p.Name != "local"
}

// ResolveAPIKey returns the API key from inline config (saved via Settings) or environment variable.
func (p ProviderConfig) ResolveAPIKey() string {
	if p.APIKey != "" {
		return p.APIKey
	}
	if p.APIKeyEnv != "" {
		if v := os.Getenv(p.APIKeyEnv); v != "" {
			return v
		}
	}
	return ""
}

// IsConfigured returns true when the provider has credentials (or is Local & enabled) and detected models.
func (p ProviderConfig) IsConfigured() bool {
	if len(p.Models) == 0 {
		return false
	}
	if p.NeedsAPIKey() {
		return p.ResolveAPIKey() != ""
	}
	return p.Enabled
}

type ModelConfig struct {
	ID                   string  `yaml:"id" json:"id"`
	Name                 string  `yaml:"name,omitempty" json:"name,omitempty"`
	ContextWindow        int     `yaml:"context_window,omitempty" json:"context_window,omitempty"`
	InputCostPer1M       float64 `yaml:"input_cost_per_1m,omitempty" json:"input_cost_per_1m,omitempty"`
	OutputCostPer1M      float64 `yaml:"output_cost_per_1m,omitempty" json:"output_cost_per_1m,omitempty"`
	CachedInputCostPer1M float64 `yaml:"cached_input_cost_per_1m,omitempty" json:"cached_input_cost_per_1m,omitempty"`
	CustomPrice          bool    `yaml:"custom_price,omitempty" json:"custom_price,omitempty"`
}

type MCPServerConfig struct {
	Transport        string            `yaml:"transport" json:"transport"` // "stdio" | "http"
	Command          string            `yaml:"command,omitempty" json:"command,omitempty"`
	Args             []string          `yaml:"args,omitempty" json:"args,omitempty"`
	Env              map[string]string `yaml:"env,omitempty" json:"env,omitempty"`
	URL              string            `yaml:"url,omitempty" json:"url,omitempty"`
	Headers          map[string]string `yaml:"headers,omitempty" json:"headers,omitempty"`
	RequiresApproval []string          `yaml:"requires_approval,omitempty" json:"requires_approval,omitempty"`
}

func boolPtr(b bool) *bool { return &b }

// PresetProviders returns the 8 built-in preconfigured API providers (no models until auto-detected).
func PresetProviders() []ProviderConfig {
	return []ProviderConfig{
		{
			Name:        "openai",
			DisplayName: "OpenAI",
			Protocol:    "openai",
			BaseURL:     "https://api.openai.com/v1",
			APIKeyEnv:   "OPENAI_API_KEY",
			RequiresKey: boolPtr(true),
		},
		{
			Name:        "anthropic",
			DisplayName: "Anthropic",
			Protocol:    "anthropic",
			BaseURL:     "https://api.anthropic.com/v1",
			APIKeyEnv:   "ANTHROPIC_API_KEY",
			RequiresKey: boolPtr(true),
		},
		{
			Name:        "google",
			DisplayName: "Google (Gemini)",
			Protocol:    "openai",
			BaseURL:     "https://generativelanguage.googleapis.com/v1beta/openai",
			APIKeyEnv:   "GEMINI_API_KEY",
			RequiresKey: boolPtr(true),
		},
		{
			Name:        "qwencloud-payg",
			DisplayName: "Qwencloud (Pay-as-you-go)",
			Protocol:    "openai",
			BaseURL:     "https://dashscope-intl.aliyuncs.com/compatible-mode/v1",
			APIKeyEnv:   "DASHSCOPE_API_KEY",
			RequiresKey: boolPtr(true),
		},
		{
			Name:        "qwencloud-token",
			DisplayName: "Qwencloud (Token Plan)",
			Protocol:    "openai",
			BaseURL:     "https://coding-intl.dashscope.aliyuncs.com/v1",
			APIKeyEnv:   "DASHSCOPE_TOKEN_API_KEY",
			RequiresKey: boolPtr(true),
		},
		{
			Name:        "mistral",
			DisplayName: "Mistral",
			Protocol:    "openai",
			BaseURL:     "https://api.mistral.ai/v1",
			APIKeyEnv:   "MISTRAL_API_KEY",
			RequiresKey: boolPtr(true),
		},
		{
			Name:        "zai",
			DisplayName: "z.ai",
			Protocol:    "openai",
			BaseURL:     "https://api.z.ai/api/paas/v4",
			APIKeyEnv:   "ZAI_API_KEY",
			RequiresKey: boolPtr(true),
		},
		{
			Name:        "openrouter",
			DisplayName: "OpenRouter",
			Protocol:    "openai",
			BaseURL:     "https://openrouter.ai/api/v1",
			APIKeyEnv:   "OPENROUTER_API_KEY",
			RequiresKey: boolPtr(true),
		},
		{
			Name:        "local",
			DisplayName: "Local",
			Protocol:    "openai",
			BaseURL:     "http://127.0.0.1:11434/v1",
			RequiresKey: boolPtr(false),
		},
		{
			Name:        "other",
			DisplayName: "Other (Custom)",
			Protocol:    "openai",
			BaseURL:     "",
			APIKeyEnv:   "CUSTOM_API_KEY",
			RequiresKey: boolPtr(false),
		},
	}
}

// DefaultHomeDir returns ~/.tiamat (or $TIAMAT_HOME if set).
func DefaultHomeDir() (string, error) {
	if env := os.Getenv("TIAMAT_HOME"); env != "" {
		return env, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve user home dir: %w", err)
	}
	return filepath.Join(home, ".tiamat"), nil
}

// DefaultConfig returns a sensible starter configuration with the 8 preconfigured providers.
func DefaultConfig(homeDir string) *Config {
	return &Config{
		HomeDir: homeDir,
		Server: ServerConfig{
			Host: "127.0.0.1",
			Port: 8420,
		},
		Defaults: DefaultsConfig{
			Theme:             "light",
			AdminSeeAll:       false,
			ExecutionMode:     "external_only",
			MaxToolIterations: 30,
		},
		Providers:  PresetProviders(),
		MCPServers: map[string]MCPServerConfig{},
	}
}

// EnsurePresetProviders appends any missing preset providers so upgraded workspaces get all 8 presets.
func (c *Config) EnsurePresetProviders() {
	existing := make(map[string]int, len(c.Providers))
	for i, p := range c.Providers {
		existing[p.Name] = i
	}
	for _, preset := range PresetProviders() {
		if idx, ok := existing[preset.Name]; ok {
			if c.Providers[idx].DisplayName == "" {
				c.Providers[idx].DisplayName = preset.DisplayName
			}
			if c.Providers[idx].RequiresKey == nil {
				c.Providers[idx].RequiresKey = preset.RequiresKey
			}
			continue
		}
		c.Providers = append(c.Providers, preset)
	}
}

// EnsureWorkspace creates ~/.tiamat and its standard subdirectories.
func EnsureWorkspace(homeDir string) error {
	dirs := []string{
		homeDir,
		filepath.Join(homeDir, "bots"),
		filepath.Join(homeDir, "workspaces"),
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return fmt.Errorf("create workspace dir %s: %w", d, err)
		}
	}
	return nil
}

// Load loads config.yaml from homeDir, creating a default config.yaml if it does not exist.
func Load(homeDir string) (*Config, error) {
	if homeDir == "" {
		var err error
		homeDir, err = DefaultHomeDir()
		if err != nil {
			return nil, err
		}
	}
	if err := EnsureWorkspace(homeDir); err != nil {
		return nil, err
	}
	secrets.Init(homeDir)

	cfgPath := filepath.Join(homeDir, "config.yaml")
	data, err := os.ReadFile(cfgPath)
	if os.IsNotExist(err) {
		cfg := DefaultConfig(homeDir)
		if saveErr := Save(cfg); saveErr != nil {
			return nil, saveErr
		}
		return cfg, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read config %s: %w", cfgPath, err)
	}

	cfg := DefaultConfig(homeDir)
	cfg.Providers = nil
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", cfgPath, err)
	}
	cfg.HomeDir = homeDir
	if cfg.Server.Host == "" {
		cfg.Server.Host = "127.0.0.1"
	}
	if cfg.Server.Port == 0 {
		cfg.Server.Port = 8420
	}
	if cfg.MCPServers == nil {
		cfg.MCPServers = map[string]MCPServerConfig{}
	}
	if cfg.Defaults.MaxToolIterations <= 0 {
		cfg.Defaults.MaxToolIterations = 30
	}
	cfg.EnsurePresetProviders()

	// Decrypt at-rest secrets into memory and auto-migrate legacy plaintext keys on disk.
	hadPlaintext := false
	for i := range cfg.Providers {
		if raw := cfg.Providers[i].APIKey; raw != "" {
			if !secrets.IsEncrypted(raw) {
				hadPlaintext = true
			} else if dec, decErr := secrets.Decrypt(raw); decErr == nil {
				cfg.Providers[i].APIKey = dec
			}
		}
	}
	for name, srv := range cfg.MCPServers {
		for k, v := range srv.Env {
			if v == "" {
				continue
			}
			if !secrets.IsEncrypted(v) {
				hadPlaintext = true
			} else if dec, decErr := secrets.Decrypt(v); decErr == nil {
				srv.Env[k] = dec
			}
		}
		for k, v := range srv.Headers {
			if v == "" {
				continue
			}
			if !secrets.IsEncrypted(v) {
				hadPlaintext = true
			} else if dec, decErr := secrets.Decrypt(v); decErr == nil {
				srv.Headers[k] = dec
			}
		}
		cfg.MCPServers[name] = srv
	}
	if hadPlaintext {
		_ = Save(cfg)
	}
	return cfg, nil
}

// Save writes cfg to <HomeDir>/config.yaml with all inline API keys and MCP credentials encrypted at rest.
func Save(cfg *Config) error {
	if err := EnsureWorkspace(cfg.HomeDir); err != nil {
		return err
	}
	secrets.Init(cfg.HomeDir)

	diskCfg := *cfg
	if len(cfg.Providers) > 0 {
		diskCfg.Providers = make([]ProviderConfig, len(cfg.Providers))
		for i, p := range cfg.Providers {
			if p.APIKey != "" {
				enc, err := secrets.Encrypt(p.APIKey)
				if err != nil {
					return fmt.Errorf("encrypt api_key for provider %s: %w", p.Name, err)
				}
				p.APIKey = enc
			}
			diskCfg.Providers[i] = p
		}
	}
	if len(cfg.MCPServers) > 0 {
		diskCfg.MCPServers = make(map[string]MCPServerConfig, len(cfg.MCPServers))
		for name, srv := range cfg.MCPServers {
			if len(srv.Env) > 0 {
				encEnv := make(map[string]string, len(srv.Env))
				for k, v := range srv.Env {
					if v != "" {
						enc, err := secrets.Encrypt(v)
						if err != nil {
							return fmt.Errorf("encrypt mcp env %s.%s: %w", name, k, err)
						}
						encEnv[k] = enc
					} else {
						encEnv[k] = v
					}
				}
				srv.Env = encEnv
			}
			if len(srv.Headers) > 0 {
				encHeaders := make(map[string]string, len(srv.Headers))
				for k, v := range srv.Headers {
					if v != "" {
						enc, err := secrets.Encrypt(v)
						if err != nil {
							return fmt.Errorf("encrypt mcp header %s.%s: %w", name, k, err)
						}
						encHeaders[k] = enc
					} else {
						encHeaders[k] = v
					}
				}
				srv.Headers = encHeaders
			}
			diskCfg.MCPServers[name] = srv
		}
	}

	data, err := yaml.Marshal(&diskCfg)
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	cfgPath := filepath.Join(cfg.HomeDir, "config.yaml")
	tmpPath := cfgPath + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0o600); err != nil {
		return fmt.Errorf("write config %s: %w", cfgPath, err)
	}
	if err := os.Rename(tmpPath, cfgPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("replace config %s: %w", cfgPath, err)
	}
	return nil
}

// DBPath returns the SQLite database file path inside the workspace.
func (c *Config) DBPath() string {
	return filepath.Join(c.HomeDir, "tiamat.db")
}

// BotsDir returns the bots directory path inside the workspace.
func (c *Config) BotsDir() string {
	return filepath.Join(c.HomeDir, "bots")
}

// WorkspacesDir returns the per-bot sandboxed workspaces directory path.
func (c *Config) WorkspacesDir() string {
	return filepath.Join(c.HomeDir, "workspaces")
}

// FindProvider returns a ProviderConfig by name.
func (c *Config) FindProvider(name string) (ProviderConfig, bool) {
	for _, p := range c.Providers {
		if p.Name == name {
			return p, true
		}
	}
	return ProviderConfig{}, false
}

// UpsertProvider updates an existing provider by name or appends a new one.
func (c *Config) UpsertProvider(p ProviderConfig) {
	for i := range c.Providers {
		if c.Providers[i].Name == p.Name {
			c.Providers[i] = p
			return
		}
	}
	c.Providers = append(c.Providers, p)
}

// FindModel returns a ModelConfig by provider name and model ID.
func (c *Config) FindModel(providerName, modelID string) (ModelConfig, bool) {
	p, ok := c.FindProvider(providerName)
	if !ok {
		return ModelConfig{}, false
	}
	for _, m := range p.Models {
		if m.ID == modelID {
			return m, true
		}
	}
	return ModelConfig{}, false
}
