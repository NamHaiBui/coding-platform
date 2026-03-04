package agents

import (
	"context"

	"github.com/nambui/coding-platform/internal/types"
)

// CodingAgent defines the full agent contract.
// Every agent can plan, spawn subagents, and execute tool loops.
//
// Orchestrator can use this to:
// - scope tools per agent,
// - constrain context budget,
// - enable/disable planning per agent,
// - observe graph updates emitted by each agent.
type CodingAgent interface {
	Name() string
	Run(ctx context.Context, sessionID, systemPrompt, userMessage string, history []types.Message) (*ExecutionResult, error)
	ToolScope() []string
	ContextTokenLimit() int
	OnGraphUpdate(event types.DependencyGraphEvent)

	// Planning — the agent IS the planner.
	CreatePlan(ctx context.Context, objective string, history []types.Message) (*Plan, error)
	ExecutePlan(ctx context.Context, plan *Plan, sessionID, systemPrompt string, history []types.Message) (*PlanResult, error)
	PlanAndExecute(ctx context.Context, sessionID, systemPrompt, objective string, history []types.Message) (*PlanResult, error)
	PlannerEnabled() bool
	SetPlannerEnabled(enabled bool)
}
