package agent

import (
	"context"
	"fmt"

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
	return fmt.Sprintf(`You are an expert Next.js 14 + TypeScript developer.
Session workspace root: "%s/".
Steps:
1. Read %s/.agents/analyzer-output.md to understand the application.
2. Scaffold a Next.js App Router project under %s/frontend/:
   - app/  (pages & layouts)
   - components/  (React components, TailwindCSS)
   - lib/  (API client, types, utils)
3. Write every file using write_file with paths prefixed by "%s/".
4. When done, call update_md filename="frontend-status.md" with a summary.`,
		fctx.SessionID, fctx.SessionID, fctx.SessionID, fctx.SessionID)
}

// Generate runs the frontend code generation.
func (f *FrontendCoder) Generate(ctx context.Context, fctx *FrontendCoderContext) (*types.UsageInfo, error) {
	sys := f.BuildSystemPrompt(fctx)
	res, err := f.Run(ctx, fctx.SessionID, sys, "Generate the Next.js frontend.", nil)
	if err != nil {
		return nil, fmt.Errorf("frontend_coder: %w", err)
	}
	return res.Usage, nil
}
