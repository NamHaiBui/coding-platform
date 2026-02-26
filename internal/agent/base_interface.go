package agent

import (
	"context"
	"log"

	"github.com/nambui/coding-platform/internal/tools"
	"github.com/nambui/coding-platform/internal/types"
)

// ChatProvider abstracts the LLM chat capability for testability.
// *provider.Router satisfies this interface.
type ChatProvider interface {
	Chat(ctx context.Context, providerName string, messages []types.Message, tools []types.ToolDefinition, model string, options map[string]interface{}) (*types.LLMResponse, error)
}

// AgentConfig holds configurable options for an agent.
type AgentConfig struct {
	MaxIterations       int
	Temperature         float64
	SummarizationPrompt string
	TokenThreshold      int
	SkillsDir           string // path to workspace_skills directory
}

// DefaultAgentConfig returns sensible defaults.
func DefaultAgentConfig() AgentConfig {
	return AgentConfig{
		MaxIterations:       20,
		Temperature:         0.7,
		SummarizationPrompt: "Summarize the previous actions taken, working directory, what was changed, and the user opinions on the work in that department.",
		TokenThreshold:      4096, // Default threshold
	}
}

// AgentOption is a functional option for configuring an agent.
type AgentOption func(*AgentConfig)

// WithMaxIterations sets the maximum number of tool-call iterations.
func WithMaxIterations(n int) AgentOption {
	return func(c *AgentConfig) { c.MaxIterations = n }
}

// WithTemperature sets the sampling temperature.
func WithTemperature(t float64) AgentOption {
	return func(c *AgentConfig) { c.Temperature = t }
}

// WithSummarizationPrompt sets the summarization prompt.
func WithSummarizationPrompt(p string) AgentOption {
	return func(c *AgentConfig) { c.SummarizationPrompt = p }
}

// WithTokenThreshold sets the token threshold for summarization.
func WithTokenThreshold(t int) AgentOption {
	return func(c *AgentConfig) { c.TokenThreshold = t }
}

// WithSkillsDir sets the directory from which workspace skills are loaded.
func WithSkillsDir(dir string) AgentOption {
	return func(c *AgentConfig) { c.SkillsDir = dir }
}

// BaseAgent provides shared functionality for all coding agents.
// Embed this struct in concrete agents to reuse the agent loop and configuration.
type BaseAgent struct {
	name              string
	loop              *AgentLoop
	Config            AgentConfig
	toolScope         []string
	contextTokenLimit int
	skills            *WorkspaceSkills
}

// NewBaseAgent creates a BaseAgent with the given name, provider, tool registry, and options.
func NewBaseAgent(name string, provider ChatProvider, registry *tools.ToolRegistry, opts ...AgentOption) BaseAgent {
	cfg := DefaultAgentConfig()
	for _, opt := range opts {
		opt(&cfg)
	}
	loop := NewAgentLoop(name, provider, registry)
	loop.maxIterations = cfg.MaxIterations
	loop.temperature = cfg.Temperature
	loop.summarizationPrompt = cfg.SummarizationPrompt
	loop.tokenThreshold = cfg.TokenThreshold

	var ws *WorkspaceSkills
	if cfg.SkillsDir != "" {
		loaded, err := LoadWorkspaceSkills(cfg.SkillsDir)
		if err != nil {
			// Non-fatal: log and continue without skills.
			log.Printf("[%s] failed to load workspace skills from %s: %v", name, cfg.SkillsDir, err)
		} else {
			ws = loaded
		}
	}

	return BaseAgent{
		name:              name,
		loop:              loop,
		Config:            cfg,
		contextTokenLimit: cfg.TokenThreshold,
		skills:            ws,
	}
}

// Name returns the agent's identifier.
func (b *BaseAgent) Name() string { return b.name }

// Run executes the agent loop with the given system prompt and user message.
// This is the primary method concrete agents call to interact with the LLM.
func (b *BaseAgent) Run(ctx context.Context, sessionID, systemPrompt, userMessage string, history []types.Message) (*ExecutionResult, error) {
	ctxS := context.WithValue(ctx, "session_id", sessionID)
	return b.loop.Execute(ctxS, "", "", systemPrompt, userMessage, history)
}

// ToolScope returns the list of tools the agent is expected to use.
// Empty means "orchestrator policy decides".
func (b *BaseAgent) ToolScope() []string {
	if len(b.toolScope) == 0 {
		return nil
	}
	out := make([]string, len(b.toolScope))
	copy(out, b.toolScope)
	return out
}

// SetToolScope allows caller to provide an explicit tool allow-list for this agent.
func (b *BaseAgent) SetToolScope(scope []string) {
	b.toolScope = b.toolScope[:0]
	b.toolScope = append(b.toolScope, scope...)
}

// ContextTokenLimit returns the preferred context budget for this agent.
func (b *BaseAgent) ContextTokenLimit() int {
	return b.contextTokenLimit
}

// SetContextTokenLimit changes the preferred context budget for this agent.
func (b *BaseAgent) SetContextTokenLimit(limit int) {
	if limit <= 0 {
		return
	}
	b.contextTokenLimit = limit
	b.loop.tokenThreshold = limit
}

// OnGraphUpdate is a default no-op callback used by AgentCoder.
func (b *BaseAgent) OnGraphUpdate(_ types.DependencyGraphEvent) {}

// SkillsContext returns a formatted skills block for the given skill names,
// suitable for embedding directly in a system prompt.
// Calls are safe when no skills directory was configured (returns "").
func (b *BaseAgent) SkillsContext(names ...string) string {
	return b.skills.FormatSkills(names...)
}
