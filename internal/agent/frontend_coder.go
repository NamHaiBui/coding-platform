package agent

import (
	"context"
	"fmt"

	"github.com/nambui/coding-platform/internal/agent/prompts"
	"github.com/nambui/coding-platform/internal/tools"
	"github.com/nambui/coding-platform/internal/types"
)

// FrontendCoderContext holds the per-execution context for the FrontendCoder agent.
type FrontendCoderContext struct {
	SessionID string
}

// FrontendCoder generates a Next.js + TypeScript frontend.
type FrontendCoder struct {
	BaseAgent
}

// NewFrontendCoder creates a new FrontendCoder agent.
func NewFrontendCoder(provider ChatProvider, registry *tools.ToolRegistry, opts ...AgentOption) *FrontendCoder {
	return &FrontendCoder{BaseAgent: NewBaseAgent("frontend_coder", provider, registry, opts...)}
}

// BuildSystemPrompt generates the system prompt for the given context.
func (f *FrontendCoder) BuildSystemPrompt(fctx *FrontendCoderContext) string {
	return prompts.BuildFrontendCoderPrompt(fctx.SessionID) + f.SkillsContext(
		"coding_pattern/coding_standarads",
		"front_end_pattern/front_end_pattern",
		"front_end_pattern/api_design_pattern",
	)
}

// Generate runs the frontend code generation.
func (f *FrontendCoder) Generate(ctx context.Context, fctx *FrontendCoderContext) (*types.UsageInfo, error) {
	sys := f.BuildSystemPrompt(fctx)
	res, err := f.Run(ctx, fctx.SessionID, sys, "Generate the Next.js frontend. Build it, fix any bugs, and commit each file.", nil)
	if err != nil {
		return nil, fmt.Errorf("frontend_coder: %w", err)
	}
	return res.Usage, nil
}
