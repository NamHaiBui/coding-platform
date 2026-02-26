package agent

import (
	"context"
	"fmt"

	"github.com/nambui/coding-platform/internal/agent/prompts"
	"github.com/nambui/coding-platform/internal/tools"
	"github.com/nambui/coding-platform/internal/types"
)

// BackendCoderContext holds the per-execution context for the BackendCoder agent.
type BackendCoderContext struct {
	SessionID string
}

// BackendCoder generates the Go BFF backend.
type BackendCoder struct {
	BaseAgent
}

// NewBackendCoder creates a new BackendCoder agent.
func NewBackendCoder(provider ChatProvider, registry *tools.ToolRegistry, opts ...AgentOption) *BackendCoder {
	return &BackendCoder{BaseAgent: NewBaseAgent("backend_coder", provider, registry, opts...)}
}

// BuildSystemPrompt generates the system prompt for the given context.
func (b *BackendCoder) BuildSystemPrompt(bctx *BackendCoderContext) string {
	return prompts.BuildBackendCoderPrompt(bctx.SessionID) + b.SkillsContext(
		"coding_pattern/coding_standarads",
		"front_end_pattern/api_design_pattern",
	)
}

// Generate runs the backend code generation.
func (b *BackendCoder) Generate(ctx context.Context, bctx *BackendCoderContext) (*types.UsageInfo, error) {
	sys := b.BuildSystemPrompt(bctx)
	res, err := b.Run(ctx, bctx.SessionID, sys, "Generate the Go backend. Build it, fix any bugs, and commit each file.", nil)
	if err != nil {
		return nil, fmt.Errorf("backend_coder: %w", err)
	}
	return res.Usage, nil
}
