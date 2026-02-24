package agent

import (
	"context"
	"fmt"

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
func (b *BackendCoder) BuildSystemPrompt(_ *BackendCoderContext) string {
	return `You are an expert Go backend developer using Fiber.
Steps:
1. Read contracts/api.json for the API specification.
2. Scaffold a Go project under backend/:
   - cmd/server/main.go
   - internal/handlers/
   - internal/models/
   - internal/middleware/
   - Dockerfile
3. Implement every endpoint in the contract.
4. Call update_md filename="backend-status.md" with a summary when done.`
}

// Generate runs the backend code generation.
func (b *BackendCoder) Generate(ctx context.Context, bctx *BackendCoderContext) (*types.UsageInfo, error) {
	sys := b.BuildSystemPrompt(bctx)
	res, err := b.Run(ctx, bctx.SessionID, sys, "Generate the Go backend.", nil)
	if err != nil {
		return nil, fmt.Errorf("backend_coder: %w", err)
	}
	return res.Usage, nil
}
