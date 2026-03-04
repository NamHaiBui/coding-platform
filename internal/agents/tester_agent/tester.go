package tester_agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/nambui/coding-platform/internal/agents"

	"github.com/nambui/coding-platform/internal/agents/prompts"
	"github.com/nambui/coding-platform/internal/tools"
	"github.com/nambui/coding-platform/internal/types"
)

// TesterContext holds the per-execution context for the Tester agent.
type TesterContext struct {
	SessionID      string
	LoopCount      int    // Current workflow loop iteration (1-based)
	PriorReport    string // Content of tester-report.md from the previous loop
	FrontendStatus string // Content of frontend-status.md from the current loop
}

// TestResult holds the outcome of a test run.
type TestResult struct {
	Passed    bool
	RawOutput string
	Usage     *types.UsageInfo
}

// Tester runs validation checks on the generated application.
type Tester struct {
	agents.BaseAgent
}

// NewTester creates a new Tester agent.
func NewTester(provider agents.ChatProvider, registry *tools.ToolRegistry, opts ...agents.AgentOption) *Tester {
	return &Tester{BaseAgent: agents.NewBaseAgent("tester", provider, registry, opts...)}
}

// BuildSystemPrompt generates the system prompt for the given context.
func (t *Tester) BuildSystemPrompt(tctx *TesterContext) string {
	return prompts.BuildTesterPrompt(tctx.SessionID)
}

// Test runs the test suite on the generated application.
// When the planner is enabled, it decomposes testing into subtasks.
func (t *Tester) Test(ctx context.Context, tctx *TesterContext) (*TestResult, error) {
	sys := t.BuildSystemPrompt(tctx)

	// Build loop-continuity history.
	var history []types.Message
	if tctx.LoopCount > 1 {
		var sections []string
		sections = append(sections, fmt.Sprintf("This is loop %d. Compare with your previous results to detect regressions.", tctx.LoopCount))
		if tctx.PriorReport != "" {
			sections = append(sections, "## Your previous tester-report.md\n"+tctx.PriorReport)
		}
		history = append(history, types.Message{
			Role:    "user",
			Content: "Context from the previous loop:\n\n" + strings.Join(sections, "\n\n"),
		})
		history = append(history, types.Message{
			Role:    "assistant",
			Content: "Understood. I will re-run all checks and compare against my previous report.",
		})
	}

	userMsg := "Run end-to-end tests."

	if t.PlannerEnabled() {
		planResult, err := t.PlanAndExecute(ctx, tctx.SessionID, sys, userMsg, history)
		if err != nil {
			return nil, fmt.Errorf("tester plan-and-execute: %w", err)
		}
		passed := strings.Contains(planResult.AggregatedContent, "Tests passed") ||
			strings.Contains(planResult.AggregatedContent, "failed: 0")
		return &TestResult{Passed: passed, RawOutput: planResult.AggregatedContent, Usage: planResult.TotalUsage}, nil
	}

	res, err := t.Run(ctx, tctx.SessionID, sys, userMsg, history)
	if err != nil {
		return nil, fmt.Errorf("tester: %w", err)
	}

	passed := strings.Contains(res.Content, "Tests passed") ||
		strings.Contains(res.Content, "failed: 0")

	return &TestResult{Passed: passed, RawOutput: res.Content, Usage: res.Usage}, nil
}
