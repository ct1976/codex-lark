package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/viper"
)

type Config struct {
	AppID     string `mapstructure:"app_id"`
	AppSecret string `mapstructure:"app_secret"`
	Region    string `mapstructure:"region"`
	Defaults  struct {
		Timezone        string `mapstructure:"timezone"`
		ReminderMinutes int    `mapstructure:"reminder_minutes"`
	} `mapstructure:"defaults"`
	OAuth struct {
		RedirectPort int `mapstructure:"redirect_port"`
	} `mapstructure:"oauth"`
	Agent struct {
		Enabled        bool   `mapstructure:"enabled"`
		CodexBinary    string `mapstructure:"codex_binary"`
		Workspace      string `mapstructure:"workspace"`
		Model          string `mapstructure:"model"`
		AckText        string `mapstructure:"ack_text"`
		ResultMaxChars int    `mapstructure:"result_max_chars"`
		TimeoutMinutes int    `mapstructure:"timeout_minutes"`
		SessionDir     string `mapstructure:"session_dir"`
		HistoryTurns   int    `mapstructure:"history_turns"`
		MemoryDir      string `mapstructure:"memory_dir"`
		MemoryLimit    int    `mapstructure:"memory_limit"`
		Orchestrate    bool   `mapstructure:"orchestrate"`
		MaxSteps       int    `mapstructure:"max_steps"`
	} `mapstructure:"agent"`
	Gateway struct {
		EventLog            string `mapstructure:"event_log"`
		AutoReplyText       string `mapstructure:"auto_reply_text"`
		ScheduleDir         string `mapstructure:"schedule_dir"`
		SchedulePollSeconds int    `mapstructure:"schedule_poll_seconds"`
	} `mapstructure:"gateway"`
	Webhook struct {
		ListenAddr        string `mapstructure:"listen_addr"`
		Path              string `mapstructure:"path"`
		VerificationToken string `mapstructure:"verification_token"`
		EventLog          string `mapstructure:"event_log"`
		AutoReplyText     string `mapstructure:"auto_reply_text"`
	} `mapstructure:"webhook"`
	CustomEmojis map[string]string `mapstructure:"custom_emojis"`
}

var (
	cfg     *Config
	cfgDir  string
	rootDir string
)

// GetConfigDir returns the .lark directory path
func GetConfigDir() string {
	return cfgDir
}

// GetRootDir returns the project root directory
func GetRootDir() string {
	return rootDir
}

// Init initializes the configuration
func Init() error {
	cfgDir = os.Getenv("LARK_CONFIG_DIR")
	if cfgDir == "" {
		cfgDir = os.Getenv("LARK_CAL_CONFIG_DIR")
	}
	if cfgDir == "" {
		return fmt.Errorf("LARK_CONFIG_DIR environment variable is not set")
	}

	rootDir = filepath.Dir(cfgDir)

	if err := os.MkdirAll(cfgDir, 0700); err != nil {
		return fmt.Errorf("failed to create config directory: %w", err)
	}

	viper.SetConfigName("config")
	viper.SetConfigType("yaml")
	viper.AddConfigPath(cfgDir)

	viper.SetDefault("region", "lark")
	viper.SetDefault("defaults.timezone", "Asia/Singapore")
	viper.SetDefault("defaults.reminder_minutes", 15)
	viper.SetDefault("oauth.redirect_port", 9999)
	viper.SetDefault("agent.enabled", false)
	viper.SetDefault("agent.codex_binary", "codex")
	viper.SetDefault("agent.ack_text", "收到，开始处理。")
	viper.SetDefault("agent.result_max_chars", 1800)
	viper.SetDefault("agent.timeout_minutes", 20)
	viper.SetDefault("agent.session_dir", filepath.Join(cfgDir, "agent-sessions"))
	viper.SetDefault("agent.history_turns", 6)
	viper.SetDefault("agent.memory_dir", filepath.Join(cfgDir, "agent-memory"))
	viper.SetDefault("agent.memory_limit", 5)
	viper.SetDefault("agent.orchestrate", true)
	viper.SetDefault("agent.max_steps", 3)
	viper.SetDefault("gateway.event_log", filepath.Join(cfgDir, "gateway-events.jsonl"))
	viper.SetDefault("gateway.schedule_dir", filepath.Join(cfgDir, "scheduled-tasks"))
	viper.SetDefault("gateway.schedule_poll_seconds", 15)
	viper.SetDefault("webhook.listen_addr", "0.0.0.0:8080")
	viper.SetDefault("webhook.path", "/webhook/feishu")
	viper.SetDefault("webhook.event_log", filepath.Join(cfgDir, "webhook-events.jsonl"))

	viper.SetEnvPrefix("LARK")
	viper.BindEnv("app_id", "LARK_APP_ID")
	viper.BindEnv("app_secret", "LARK_APP_SECRET")
	viper.BindEnv("agent.enabled", "LARK_AGENT_ENABLED")
	viper.BindEnv("agent.codex_binary", "LARK_AGENT_CODEX_BINARY")
	viper.BindEnv("agent.workspace", "LARK_AGENT_WORKSPACE")
	viper.BindEnv("agent.model", "LARK_AGENT_MODEL")
	viper.BindEnv("agent.ack_text", "LARK_AGENT_ACK_TEXT")
	viper.BindEnv("agent.result_max_chars", "LARK_AGENT_RESULT_MAX_CHARS")
	viper.BindEnv("agent.timeout_minutes", "LARK_AGENT_TIMEOUT_MINUTES")
	viper.BindEnv("agent.session_dir", "LARK_AGENT_SESSION_DIR")
	viper.BindEnv("agent.history_turns", "LARK_AGENT_HISTORY_TURNS")
	viper.BindEnv("agent.memory_dir", "LARK_AGENT_MEMORY_DIR")
	viper.BindEnv("agent.memory_limit", "LARK_AGENT_MEMORY_LIMIT")
	viper.BindEnv("agent.orchestrate", "LARK_AGENT_ORCHESTRATE")
	viper.BindEnv("agent.max_steps", "LARK_AGENT_MAX_STEPS")
	viper.BindEnv("gateway.event_log", "LARK_GATEWAY_EVENT_LOG")
	viper.BindEnv("gateway.auto_reply_text", "LARK_GATEWAY_AUTO_REPLY_TEXT")
	viper.BindEnv("gateway.schedule_dir", "LARK_GATEWAY_SCHEDULE_DIR")
	viper.BindEnv("gateway.schedule_poll_seconds", "LARK_GATEWAY_SCHEDULE_POLL_SECONDS")
	viper.BindEnv("webhook.listen_addr", "LARK_WEBHOOK_LISTEN")
	viper.BindEnv("webhook.path", "LARK_WEBHOOK_PATH")
	viper.BindEnv("webhook.verification_token", "LARK_WEBHOOK_TOKEN")
	viper.BindEnv("webhook.event_log", "LARK_WEBHOOK_EVENT_LOG")
	viper.BindEnv("webhook.auto_reply_text", "LARK_WEBHOOK_AUTO_REPLY_TEXT")

	if err := viper.ReadInConfig(); err != nil {
		if _, ok := err.(viper.ConfigFileNotFoundError); !ok {
			return fmt.Errorf("error reading config: %w", err)
		}
	}

	cfg = &Config{}
	if err := viper.Unmarshal(cfg); err != nil {
		return fmt.Errorf("failed to unmarshal config: %w", err)
	}

	return nil
}

// Get returns the current configuration
func Get() *Config {
	if cfg == nil {
		cfg = &Config{}
	}
	return cfg
}

// GetAppID returns the app ID from config or environment
func GetAppID() string {
	return viper.GetString("app_id")
}

// GetAppSecret returns the app secret from environment
func GetAppSecret() string {
	return viper.GetString("app_secret")
}

// GetRegion returns the API/auth region: lark (default) or feishu
func GetRegion() string {
	region := strings.ToLower(strings.TrimSpace(viper.GetString("region")))
	switch region {
	case "feishu":
		return "feishu"
	case "lark", "":
		return "lark"
	default:
		return "lark"
	}
}

// GetTimezone returns the default timezone
func GetTimezone() string {
	return viper.GetString("defaults.timezone")
}

// GetRedirectPort returns the OAuth redirect port
func GetRedirectPort() int {
	return viper.GetInt("oauth.redirect_port")
}

// GetAgentEnabled returns whether inbound messages should be dispatched to local Codex tasks.
func GetAgentEnabled() bool {
	return viper.GetBool("agent.enabled")
}

// GetAgentCodexBinary returns the codex binary path or command name.
func GetAgentCodexBinary() string {
	return strings.TrimSpace(viper.GetString("agent.codex_binary"))
}

// GetAgentWorkspace returns the workspace root used for Codex tasks.
func GetAgentWorkspace() string {
	path := strings.TrimSpace(viper.GetString("agent.workspace"))
	if path != "" {
		if !filepath.IsAbs(path) {
			return filepath.Join(rootDir, path)
		}
		return path
	}

	home, err := os.UserHomeDir()
	if err == nil {
		candidate := filepath.Join(home, "WorkSpace")
		if stat, statErr := os.Stat(candidate); statErr == nil && stat.IsDir() {
			return candidate
		}
	}

	if wd, wdErr := os.Getwd(); wdErr == nil {
		return wd
	}

	return rootDir
}

// GetAgentModel returns the optional model override for Codex tasks.
func GetAgentModel() string {
	return strings.TrimSpace(viper.GetString("agent.model"))
}

// GetAgentAckText returns the acknowledgement text sent immediately after accepting a task.
func GetAgentAckText() string {
	return viper.GetString("agent.ack_text")
}

// GetAgentResultMaxChars returns the maximum reply length for Feishu messages.
func GetAgentResultMaxChars() int {
	return viper.GetInt("agent.result_max_chars")
}

// GetAgentTimeoutMinutes returns the maximum runtime for a single Codex task.
func GetAgentTimeoutMinutes() int {
	return viper.GetInt("agent.timeout_minutes")
}

// GetAgentSessionDir returns the directory that stores per-chat agent session state.
func GetAgentSessionDir() string {
	path := strings.TrimSpace(viper.GetString("agent.session_dir"))
	if path == "" {
		return filepath.Join(cfgDir, "agent-sessions")
	}
	if !filepath.IsAbs(path) {
		return filepath.Join(rootDir, path)
	}
	return path
}

// GetAgentHistoryTurns returns the number of recent turns included in prompt context.
func GetAgentHistoryTurns() int {
	return viper.GetInt("agent.history_turns")
}

// GetAgentMemoryDir returns the directory that stores cross-session agent memory.
func GetAgentMemoryDir() string {
	path := strings.TrimSpace(viper.GetString("agent.memory_dir"))
	if path == "" {
		return filepath.Join(cfgDir, "agent-memory")
	}
	if !filepath.IsAbs(path) {
		return filepath.Join(rootDir, path)
	}
	return path
}

// GetAgentMemoryLimit returns the maximum number of retrieved memory items.
func GetAgentMemoryLimit() int {
	return viper.GetInt("agent.memory_limit")
}

// GetAgentOrchestrate returns whether complex requests should be decomposed into staged subtasks.
func GetAgentOrchestrate() bool {
	return viper.GetBool("agent.orchestrate")
}

// GetAgentMaxSteps returns the maximum number of orchestration subtasks.
func GetAgentMaxSteps() int {
	return viper.GetInt("agent.max_steps")
}

// GetGatewayScheduleDir returns the directory used for scheduled tasks.
func GetGatewayScheduleDir() string {
	path := strings.TrimSpace(viper.GetString("gateway.schedule_dir"))
	if path == "" {
		return filepath.Join(cfgDir, "scheduled-tasks")
	}
	if !filepath.IsAbs(path) {
		return filepath.Join(rootDir, path)
	}
	return path
}

// GetGatewaySchedulePollSeconds returns the scheduler poll interval in seconds.
func GetGatewaySchedulePollSeconds() int {
	return viper.GetInt("gateway.schedule_poll_seconds")
}

// GetGatewayEventLogPath returns the JSONL path used for gateway event persistence.
func GetGatewayEventLogPath() string {
	path := strings.TrimSpace(viper.GetString("gateway.event_log"))
	if path == "" {
		return filepath.Join(cfgDir, "gateway-events.jsonl")
	}
	if !filepath.IsAbs(path) {
		return filepath.Join(rootDir, path)
	}
	return path
}

// GetGatewayAutoReplyText returns the optional static auto-reply text.
func GetGatewayAutoReplyText() string {
	return viper.GetString("gateway.auto_reply_text")
}

// GetWebhookListenAddr returns the listen address for webhook server.
func GetWebhookListenAddr() string {
	return viper.GetString("webhook.listen_addr")
}

// GetWebhookPath returns the webhook callback path.
func GetWebhookPath() string {
	path := strings.TrimSpace(viper.GetString("webhook.path"))
	if path == "" {
		return "/webhook/feishu"
	}
	if !strings.HasPrefix(path, "/") {
		return "/" + path
	}
	return path
}

// GetWebhookVerificationToken returns the verification token for event callbacks.
func GetWebhookVerificationToken() string {
	return viper.GetString("webhook.verification_token")
}

// GetWebhookEventLogPath returns the JSONL path used for webhook event persistence.
func GetWebhookEventLogPath() string {
	path := strings.TrimSpace(viper.GetString("webhook.event_log"))
	if path == "" {
		return filepath.Join(cfgDir, "webhook-events.jsonl")
	}
	if !filepath.IsAbs(path) {
		return filepath.Join(rootDir, path)
	}
	return path
}

// GetWebhookAutoReplyText returns the optional static auto-reply text.
func GetWebhookAutoReplyText() string {
	return viper.GetString("webhook.auto_reply_text")
}

// TokensFilePath returns the path to the tokens file
func TokensFilePath() string {
	return filepath.Join(cfgDir, "tokens.json")
}

// TenantTokensFilePath returns the path to the tenant tokens file
func TenantTokensFilePath() string {
	return filepath.Join(cfgDir, "tenant_tokens.json")
}

// GetCustomEmojis returns the custom emoji mappings
func GetCustomEmojis() map[string]string {
	return viper.GetStringMapString("custom_emojis")
}
