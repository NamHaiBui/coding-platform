package agent

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/nambui/coding-platform/internal/agent/prompts"
	"github.com/nambui/coding-platform/internal/tools"
	"github.com/nambui/coding-platform/internal/types"
)

// AnalyzerContext holds the per-execution context for the Analyzer agent.
type AnalyzerContext struct {
	SessionID string
	HTML      string
}

// AnalysisResult holds structured output from the Analyzer agent.
type AnalysisResult struct {
	Components []string `json:"components"`
	Pages      []string `json:"pages"`
	DataModel  struct {
		Entities []string `json:"entities"`
	} `json:"dataModel"`
	APIEndpoints []struct {
		Method      string `json:"method"`
		Path        string `json:"path"`
		Description string `json:"description"`
	} `json:"apiEndpoints"`
	TechnicalRequirements struct {
		Frontend []string `json:"frontend"`
		Backend  []string `json:"backend"`
	} `json:"technicalRequirements"`
	EstimatedComplexity string `json:"estimatedComplexity"`
	RawOutput           string `json:"-"`
	Usage               *types.UsageInfo
}

// Analyzer parses HTML and produces a structured analysis.
type Analyzer struct {
	BaseAgent
}

// NewAnalyzer creates a new Analyzer agent.
func NewAnalyzer(provider ChatProvider, registry *tools.ToolRegistry, opts ...AgentOption) *Analyzer {
	return &Analyzer{BaseAgent: NewBaseAgent("analyzer", provider, registry, opts...)}
}

// BuildSystemPrompt generates the system prompt for the given context.
func (a *Analyzer) BuildSystemPrompt(actx *AnalyzerContext) string {
	return prompts.BuildAnalyzerPrompt(actx.SessionID) + a.SkillsContext(
		"coding_pattern/coding_patterns",
	)
}

// Analyze runs the analyzer on the given HTML content.
func (a *Analyzer) Analyze(ctx context.Context, actx *AnalyzerContext) (*AnalysisResult, error) {
	sys := a.BuildSystemPrompt(actx)
	userMsg := fmt.Sprintf("Analyse this HTML:\n\n```html\n%s\n```", actx.HTML)

	res, err := a.Run(ctx, actx.SessionID, sys, userMsg, nil)
	if err != nil {
		return nil, err
	}

	var out AnalysisResult
	if jsonErr := json.Unmarshal([]byte(res.Content), &out); jsonErr != nil {
		out.RawOutput = res.Content
	}
	out.Usage = res.Usage
	return &out, nil
}
