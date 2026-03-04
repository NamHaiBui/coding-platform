package config

import (
	"encoding/json"
	"os"
	"path/filepath"
)

type Config struct {
	Server    ServerConfig    `json:"server"`
	Workspace WorkspaceConfig `json:"workspace"`
	Sandbox   SandboxConfig   `json:"sandbox"`
	Tools     ToolsConfig     `json:"tools"`
	LLM       LLMConfig       `json:"llm"`
	CLI       CLIConfig       `json:"cli"`
	Tracing   TracingConfig   `json:"tracing"`
}

type CLIConfig struct {
	AutoApproveReads bool   `json:"auto_approve_reads"`
	DefaultModel     string `json:"default_model"`
	MaxIterations    int    `json:"max_iterations"`
	Verbose          bool   `json:"verbose"`
}
type WebToolsConfig struct {
	Brave      BraveConfig      `json:"brave"`
	DuckDuckGo DuckDuckGoConfig `json:"duckduckgo"`
}
type BraveConfig struct {
	Enabled    bool   `json:"enabled"     env:"WEB_BRAVE_ENABLED"`
	APIKey     string `json:"api_key"     env:"BRAVE_API_KEY"`
	MaxResults int    `json:"max_results" env:"BRAVE_MAX_RESULTS"`
}
type DuckDuckGoConfig struct {
	Enabled    bool `json:"enabled"     env:"DUCKDUCKGO_ENABLED"`
	MaxResults int  `json:"max_results" env:"DUCKDUCKGO_MAX_RESULTS"`
}

type ToolsConfig struct {
	Web  WebToolsConfig `json:"web"`
	Exec ExecConfig     `json:"exec"`
}
type ExecConfig struct {
	EnableDenyPatterns bool     `json:"enable_deny_patterns" env:"PICOCLAW_TOOLS_EXEC_ENABLE_DENY_PATTERNS"`
	CustomDenyPatterns []string `json:"custom_deny_patterns" env:"PICOCLAW_TOOLS_EXEC_CUSTOM_DENY_PATTERNS"`
}

type ServerConfig struct {
	Address string `json:"address"`
	Port    int    `json:"port"`
}

type WorkspaceConfig struct {
	BasePath       string `json:"base_path"`
	UserMemoryPath string `json:"user_memory_path"`
	SkillsPath     string `json:"skills_path"` // path to workspace_skills directory
}

type LLMConfig struct {
	DefaultProvider string              `json:"default_provider"`
	Providers       map[string]Provider `json:"providers"`
}

type Provider struct {
	Type      string            `json:"type"` // openai, anthropic, azure, bedrock, vertexai, ollama, llama.cpp, vllm
	Endpoint  string            `json:"endpoint"`
	APIKey    string            `json:"api_key"`
	Model     string            `json:"model"`
	MaxTokens int               `json:"max_tokens"`
	Metadata  map[string]string `json:"metadata"`
}

type SandboxConfig struct {
	DockerComposePath string `json:"docker_compose_path"`
	NetworkName       string `json:"network_name"`
}

// TracingConfig controls OpenTelemetry distributed tracing.
type TracingConfig struct {
	Enabled      bool    `json:"enabled"`       // master on/off switch
	Exporter     string  `json:"exporter"`      // "otlp", "stdout", "none"
	OTLPEndpoint string  `json:"otlp_endpoint"` // e.g. "localhost:4318"
	OTLPInsecure bool    `json:"otlp_insecure"` // skip TLS for local dev
	ServiceName  string  `json:"service_name"`  // e.g. "coding-platform"
	SampleRate   float64 `json:"sample_rate"`   // 0.0–1.0 (1.0 = trace everything)
}

func Load() (*Config, error) {
	configPath := os.Getenv("CONFIG_PATH")
	if configPath == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		configPath = filepath.Join(home, ".coding-platform", "config.json")
	}

	data, err := os.ReadFile(configPath)
	if err != nil {
		// Return default config if file doesn't exist
		if os.IsNotExist(err) {
			return defaultConfig(), nil
		}
		return nil, err
	}

	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}

	return &cfg, nil
}

func defaultConfig() *Config {
	home, _ := os.UserHomeDir()
	return &Config{
		Server: ServerConfig{
			Address: "0.0.0.0:8080",
			Port:    8080,
		},
		Workspace: WorkspaceConfig{
			BasePath:       filepath.Join(home, ".coding-platform", "workspace"),
			UserMemoryPath: filepath.Join(home, ".coding-platform", "user_memory.md"),
			SkillsPath:     "./workspace_skills",
		},
		LLM: LLMConfig{
			DefaultProvider: "llama.cpp",
			Providers: map[string]Provider{
				"llama.cpp": {
					Type:      "llama.cpp",
					Endpoint:  "http://localhost:8001/v1",
					Model:     "Qwen-3-Coder",
					MaxTokens: 8192,
				},
			},
		},
		Sandbox: SandboxConfig{
			DockerComposePath: "./sandbox/docker-compose.yml",
			NetworkName:       "coding-platform-sandbox",
		},
		Tracing: TracingConfig{
			Enabled:      false,
			Exporter:     "stdout",
			OTLPEndpoint: "localhost:4318",
			OTLPInsecure: true,
			ServiceName:  "coding-platform",
			SampleRate:   1.0,
		},
	}
}
