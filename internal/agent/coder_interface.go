package agent

import (
	"context"

	"github.com/nambui/coding-platform/internal/types"
)

// AgentCoder defines a coder-capable agent contract.
//
// Orchestrator can use this to:
// - scope tools per agent,
// - constrain context budget,
// - observe graph updates emitted by each agent.
type AgentCoder interface {
	Name() string
	Run(ctx context.Context, sessionID, systemPrompt, userMessage string, history []types.Message) (*ExecutionResult, error)
	ToolScope() []string
	ContextTokenLimit() int
	OnGraphUpdate(event types.DependencyGraphEvent)
}
