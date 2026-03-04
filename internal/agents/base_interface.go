package agents

import (
	"context"
	"log"

	"github.com/nambui/coding-platform/internal/tools"
	"github.com/nambui/coding-platform/internal/types"
)

// ChatProvider abstracts the LLM chat capability for testability.
// AgentConfig holds configurable options for an agent.
type AgentConfig struct {
	MaxIterations       int
	Temperature         float64
	SummarizationPrompt string
	TokenThreshold      int
	SkillsDir           string
	PlannerEnabled      bool // whether to use the planner layer
}

// DefaultAgentConfig returns sensible defaults.
func DefaultAgentConfig() AgentConfig {
	return AgentConfig{
		MaxIterations:       20,
		Temperature:         0.7,
		SummarizationPrompt: "Summarize: actions taken, current directory, files changed, user feedback.",
		TokenThreshold:      4096,
		PlannerEnabled:      false, // opt-in per agent or via orchestrator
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

// WithPlannerEnabled enables or disables the planner layer.
func WithPlannerEnabled(enabled bool) AgentOption {
	return func(c *AgentConfig) { c.PlannerEnabled = enabled }
}

// BaseAgent provides shared functionality for all coding agents.
// Agents are planners — they decompose objectives and spawn subagents directly.
type BaseAgent struct {
	name              string
	loop              *AgentLoop
	Config            AgentConfig
	toolScope         []string
	contextTokenLimit int
	skills            *tools.WorkspaceSkills
	registry          *tools.ToolRegistry
	plannerConfig     PlannerConfig
	plannerEnabled    bool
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

	var ws *tools.WorkspaceSkills
	if cfg.SkillsDir != "" {
		loaded, err := tools.LoadWorkspaceSkills(cfg.SkillsDir)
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
		registry:          registry,
		plannerConfig:     DefaultPlannerConfig(),
		plannerEnabled:    cfg.PlannerEnabled,
	}
}

// Name returns the agent's identifier.
func (b *BaseAgent) Name() string { return b.name }

// Run executes the agent loop with the given system prompt and user message.
func (b *BaseAgent) Run(ctx context.Context, sessionID, systemPrompt, userMessage string, history []types.Message) (*ExecutionResult, error) {
	ctxS := context.WithValue(ctx, "session_id", sessionID)
	res, err := b.loop.Execute(ctxS, "", "", systemPrompt, userMessage, history)
	if err != nil {
		return nil, err
	}
	return res, nil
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

// PlannerEnabled returns true if the planner is enabled for this agent.
func (b *BaseAgent) PlannerEnabled() bool {
	return b.plannerEnabled
}

// SetPlannerEnabled enables or disables the planner for this agent.
func (b *BaseAgent) SetPlannerEnabled(enabled bool) {
	b.plannerEnabled = enabled
}
