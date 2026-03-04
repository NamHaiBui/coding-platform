package reviewer_agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/nambui/coding-platform/internal/agents"
	"github.com/nambui/coding-platform/internal/agents/prompts"
	"github.com/nambui/coding-platform/internal/tools"
	"github.com/nambui/coding-platform/internal/types"
)

// ReviewerContext holds the per-execution context for the Reviewer agent.
type ReviewerContext struct {
	SessionID    string
	LoopCount    int    // Current workflow loop iteration (1-based)
	PriorReport  string // Content of reviewer-feedback.md from the previous loop
	TesterReport string // Content of tester-report.md from the current loop
}

// ReviewResult holds the outcome of a code review.
type ReviewResult struct {
	ReadyForProduction bool
	RawOutput          string
	Usage              *types.UsageInfo
}

// Reviewer analyses test failures and produces fix instructions.
type Reviewer struct {
	agents.BaseAgent
}

// NewReviewer creates a new Reviewer agent.
func NewReviewer(provider agents.ChatProvider, registry *tools.ToolRegistry, opts ...agents.AgentOption) *Reviewer {
	return &Reviewer{BaseAgent: agents.NewBaseAgent("reviewer", provider, registry, opts...)}
}

// BuildSystemPrompt generates the system prompt for the given context.
func (r *Reviewer) BuildSystemPrompt(rctx *ReviewerContext) string {
	return prompts.BuildReviewerPrompt(rctx.SessionID) + r.SkillsContext(
		"coding_pattern/coding_patterns",
		"coding_pattern/coding_standards",
	)
}

// Review runs the code review agent.
// When the planner is enabled, it decomposes the review into subtasks.
func (r *Reviewer) Review(ctx context.Context, rctx *ReviewerContext) (*ReviewResult, error) {
	sys := r.BuildSystemPrompt(rctx)

	// Build loop-continuity history.
	var history []types.Message
	if rctx.LoopCount > 1 {
		var sections []string
		sections = append(sections, fmt.Sprintf("This is loop %d. Check whether previously reported issues were fixed.", rctx.LoopCount))
		if rctx.PriorReport != "" {
			sections = append(sections, "## Your previous reviewer-feedback.md\n"+rctx.PriorReport)
		}
		if rctx.TesterReport != "" {
			sections = append(sections, "## Current tester-report.md\n"+rctx.TesterReport)
		}
		history = append(history, types.Message{
			Role:    "user",
			Content: "Context from the previous loop:\n\n" + strings.Join(sections, "\n\n"),
		})
		history = append(history, types.Message{
			Role:    "assistant",
			Content: "Understood. I will verify which of my previous findings were addressed and report any remaining or new issues.",
		})
	}

	userMsg := "Review test results and propose fixes."

	if r.PlannerEnabled() {
		planResult, err := r.PlanAndExecute(ctx, rctx.SessionID, sys, userMsg, history)
		if err != nil {
			return nil, fmt.Errorf("reviewer plan-and-execute: %w", err)
		}
		ready := strings.Contains(planResult.AggregatedContent, "No issues found") ||
			strings.Contains(planResult.AggregatedContent, "Critical: 0")
		return &ReviewResult{ReadyForProduction: ready, RawOutput: planResult.AggregatedContent, Usage: planResult.TotalUsage}, nil
	}

	res, err := r.Run(ctx, rctx.SessionID, sys, userMsg, history)
	if err != nil {
		return nil, fmt.Errorf("reviewer: %w", err)
	}

	ready := strings.Contains(res.Content, "No issues found") ||
		strings.Contains(res.Content, "Critical: 0")

	return &ReviewResult{ReadyForProduction: ready, RawOutput: res.Content, Usage: res.Usage}, nil
}
