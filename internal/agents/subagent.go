package agents

import (
	"context"
	"fmt"
	"log"

	"github.com/nambui/coding-platform/internal/tools"
	"github.com/nambui/coding-platform/internal/tracing"
	"github.com/nambui/coding-platform/internal/types"
)

// SubAgent is a lightweight child agent spawned by a planner to handle a specific subtask.
// It inherits the parent's ChatProvider and ToolRegistry but runs with its own
// AgentLoop, system prompt, and (optionally) a restricted tool scope.
type SubAgent struct {
	name       string
	parentName string
	loop       *AgentLoop
}

// NewSubAgent creates a SubAgent with a focused scope.
func NewSubAgent(
	name string,
	parentName string,
	provider ChatProvider,
	registry *tools.ToolRegistry,
	maxIterations int,
	temperature float64,
) *SubAgent {
	loop := NewAgentLoop(name, provider, registry)
	loop.maxIterations = maxIterations
	loop.temperature = temperature
	return &SubAgent{
		name:       name,
		parentName: parentName,
		loop:       loop,
	}
}

// Name returns the subagent's fully qualified name (parent::sub::taskID).
func (s *SubAgent) Name() string { return s.name }

// ParentName returns the name of the parent agent that spawned this subagent.
func (s *SubAgent) ParentName() string { return s.parentName }

// Execute runs the subagent's task and returns the result.
func (s *SubAgent) Execute(
	ctx context.Context,
	sessionID string,
	systemPrompt string,
	userMessage string,
	history []types.Message,
) (*ExecutionResult, error) {
	log.Printf("[subagent:%s] Starting execution (parent=%s)", s.name, s.parentName)
	ctx, span := tracing.StartSubAgentSpan(ctx, s.name, s.parentName, userMessage)
	defer span.End()
	systemPrompt = systemPrompt + "\n\nManager policy: operate strictly at code-file level. Do not expand beyond file-level changes."

	ctxS := context.WithValue(ctx, "session_id", sessionID)
	result, err := s.loop.Execute(ctxS, "", "", systemPrompt, userMessage, history)
	if err != nil {
		return nil, fmt.Errorf("subagent %s execution failed: %w", s.name, err)
	}

	log.Printf("[subagent:%s] Completed in %d iterations", s.name, result.Iterations)
	return result, nil
}
