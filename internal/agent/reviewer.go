package agent

import (
	"context"
	"fmt"
	"strings"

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
	return fmt.Sprintf(`You are a senior code reviewer. Session workspace root: "%s/".
Your review must include BOTH test outcomes and actual UI quality.

Steps:
1. Read %s/.agents/tester-report.md.
2. Review frontend source files under %s/frontend for visual bugs and responsiveness issues.
   - Check layout overflow/clipping, spacing consistency, typography scale, color contrast, and interactive states.
   - Check responsiveness at mobile/tablet/desktop breakpoints and identify breakpoints that can break the UI.
3. If no blocking issues remain, write "No issues found" to reviewer-feedback.md and stop.
4. Otherwise write structured fix instructions to .agents/reviewer-feedback.md using update_md.

Classify findings as Critical / Major / Minor.
For each finding include: file path, line reference, root cause, and exact code-level fix.
End your response with "Critical: N" (number of critical issues remaining).`,
		rctx.SessionID, rctx.SessionID, rctx.SessionID)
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
