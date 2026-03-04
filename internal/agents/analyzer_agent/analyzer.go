package analyzer_agent

import (
	"context"
	"fmt"

	"github.com/nambui/coding-platform/internal/agents/prompts"

	"github.com/nambui/coding-platform/internal/agents"
	"github.com/nambui/coding-platform/internal/tools"
	"github.com/nambui/coding-platform/internal/types"
)

// AnalyzerContext holds the per-execution context for the Analyzer agent.
type AnalyzerContext struct {
	SessionID string
	HTML      string
}

// AnalysisResult holds the output from the Analyzer agent.
// The blueprint is now a detailed Markdown document (not JSON).
type AnalysisResult struct {
	// Blueprint is the full Markdown implementation plan written to analyzer-output.md.
	Blueprint string
	RawOutput string
	Usage     *types.UsageInfo
}

// Analyzer parses HTML and produces a detailed implementation blueprint.
type Analyzer struct {
	agents.BaseAgent
}

// NewAnalyzer creates a new Analyzer agent.
func NewAnalyzer(provider agents.ChatProvider, registry *tools.ToolRegistry, opts ...agents.AgentOption) *Analyzer {
	return &Analyzer{BaseAgent: agents.NewBaseAgent("analyzer", provider, registry, opts...)}
}

// BuildSystemPrompt generates the system prompt for the given context.
func (a *Analyzer) BuildSystemPrompt(actx *AnalyzerContext) string {
	return prompts.BuildAnalyzerPrompt(actx.SessionID)
}

// Analyze runs the analyzer on the given HTML content.
// When the planner is enabled, it decomposes the analysis into subtasks.
func (a *Analyzer) Analyze(ctx context.Context, actx *AnalyzerContext) (*AnalysisResult, error) {
	sys := a.BuildSystemPrompt(actx)
	userMsg := fmt.Sprintf("Analyse this HTML and produce a detailed implementation blueprint:\n\n```html\n%s\n```", actx.HTML)

	if a.PlannerEnabled() {
		return a.analyzeWithPlan(ctx, actx, sys, userMsg)
	}

	res, err := a.Run(ctx, actx.SessionID, sys, userMsg, nil)
	if err != nil {
		return nil, err
	}

	return &AnalysisResult{
		Blueprint: res.Content,
		RawOutput: res.Content,
		Usage:     res.Usage,
	}, nil
}

// analyzeWithPlan uses the planner to decompose analysis into focused subtasks.
func (a *Analyzer) analyzeWithPlan(ctx context.Context, actx *AnalyzerContext, sys, userMsg string) (*AnalysisResult, error) {
	planResult, err := a.PlanAndExecute(ctx, actx.SessionID, sys, userMsg, nil)
	if err != nil {
		return nil, fmt.Errorf("analyzer plan-and-execute: %w", err)
	}

	return &AnalysisResult{
		Blueprint: planResult.AggregatedContent,
		RawOutput: planResult.AggregatedContent,
		Usage:     planResult.TotalUsage,
	}, nil
}
