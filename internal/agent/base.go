package agent

import (
	"context"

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
}

// DefaultAgentConfig returns sensible defaults.
func DefaultAgentConfig() AgentConfig {
	return AgentConfig{
		MaxIterations:       20,
		Temperature:         0.7,
		SummarizationPrompt: "Summarize the previous actions taken, working directory, what was changed, and the user opinions on the work in that department.",
		TokenThreshold:      4000, // Default threshold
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

// BaseAgent provides shared functionality for all coding agents.
// Embed this struct in concrete agents to reuse the agent loop and configuration.
type BaseAgent struct {
	name   string
	loop   *AgentLoop
	Config AgentConfig
}

// NewBaseAgent creates a BaseAgent with the given name, provider, tool registry, and options.
func NewBaseAgent(name string, provider ChatProvider, registry *tools.ToolRegistry, opts ...AgentOption) BaseAgent {
	cfg := DefaultAgentConfig()
	for _, opt := range opts {
		opt(&cfg)
	}
	loop := NewAgentLoop(provider, registry)
	loop.maxIterations = cfg.MaxIterations
	loop.temperature = cfg.Temperature
	loop.summarizationPrompt = cfg.SummarizationPrompt
	loop.tokenThreshold = cfg.TokenThreshold
	return BaseAgent{name: name, loop: loop, Config: cfg}
}

// Name returns the agent's identifier.
func (b *BaseAgent) Name() string { return b.name }

// Run executes the agent loop with the given system prompt and user message.
// This is the primary method concrete agents call to interact with the LLM.
func (b *BaseAgent) Run(ctx context.Context, sessionID, systemPrompt, userMessage string, history []types.Message) (*ExecutionResult, error) {
	ctxS := context.WithValue(ctx, "session_id", sessionID)
	return b.loop.Execute(ctxS, "", "", systemPrompt, userMessage, history)
}
