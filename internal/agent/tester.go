package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/nambui/coding-platform/internal/agent/prompts"
	"github.com/nambui/coding-platform/internal/tools"
	"github.com/nambui/coding-platform/internal/types"
)

// TesterContext holds the per-execution context for the Tester agent.
type TesterContext struct {
	SessionID string
}

// TestResult holds the outcome of a test run.
type TestResult struct {
	Passed    bool
	RawOutput string
	Usage     *types.UsageInfo
}

// Tester runs validation checks on the generated application.
type Tester struct {
	BaseAgent
}

// NewTester creates a new Tester agent.
func NewTester(provider ChatProvider, registry *tools.ToolRegistry, opts ...AgentOption) *Tester {
	return &Tester{BaseAgent: NewBaseAgent("tester", provider, registry, opts...)}
}

// BuildSystemPrompt generates the system prompt for the given context.
func (t *Tester) BuildSystemPrompt(tctx *TesterContext) string {
	return prompts.BuildTesterPrompt(tctx.SessionID) + t.SkillsContext(
		"coding_pattern/development_workflow",
	)
}

// Test runs the test suite on the generated application.
func (t *Tester) Test(ctx context.Context, tctx *TesterContext) (*TestResult, error) {
	sys := t.BuildSystemPrompt(tctx)
	res, err := t.Run(ctx, tctx.SessionID, sys, "Run end-to-end tests.", nil)
	if err != nil {
		return nil, fmt.Errorf("tester: %w", err)
	}

	passed := strings.Contains(res.Content, "Tests passed") ||
		strings.Contains(res.Content, "failed: 0")

	return &TestResult{Passed: passed, RawOutput: res.Content, Usage: res.Usage}, nil
}
