package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/nambui/coding-platform/internal/agent/prompts"
	"github.com/nambui/coding-platform/internal/tools"
	"github.com/nambui/coding-platform/internal/types"
)

// ReviewerContext holds the per-execution context for the Reviewer agent.
type ReviewerContext struct {
	SessionID string
}

// ReviewResult holds the outcome of a code review.
type ReviewResult struct {
	ReadyForProduction bool
	RawOutput          string
	Usage              *types.UsageInfo
}

// Reviewer analyses test failures and produces fix instructions.
type Reviewer struct {
	BaseAgent
}

// NewReviewer creates a new Reviewer agent.
func NewReviewer(provider ChatProvider, registry *tools.ToolRegistry, opts ...AgentOption) *Reviewer {
	return &Reviewer{BaseAgent: NewBaseAgent("reviewer", provider, registry, opts...)}
}

// BuildSystemPrompt generates the system prompt for the given context.
func (r *Reviewer) BuildSystemPrompt(rctx *ReviewerContext) string {
	return prompts.BuildReviewerPrompt(rctx.SessionID) + r.SkillsContext(
		"coding_pattern/coding_patterns",
		"coding_pattern/coding_standarads",
		"front_end_pattern/front_end_pattern",
	)
}

// Review runs the code review agent.
func (r *Reviewer) Review(ctx context.Context, rctx *ReviewerContext) (*ReviewResult, error) {
	sys := r.BuildSystemPrompt(rctx)
	res, err := r.Run(ctx, rctx.SessionID, sys, "Review test results and propose fixes.", nil)
	if err != nil {
		return nil, fmt.Errorf("reviewer: %w", err)
	}

	ready := strings.Contains(res.Content, "No issues found") ||
		strings.Contains(res.Content, "Critical: 0")

	return &ReviewResult{ReadyForProduction: ready, RawOutput: res.Content, Usage: res.Usage}, nil
}
