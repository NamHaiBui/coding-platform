package agent

import (
	"context"
	"encoding/json"
	"fmt"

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
	return fmt.Sprintf(`You are an expert web application analyser. The active session workspace root is "%s/".
Given an HTML file you must:
1. Identify every UI component, page, and interactive element.
2. Derive the data model (entities & relationships).
3. List the REST API endpoints required.
4. Output a JSON block with this exact schema:

{
  "components": [],
  "pages": [],
  "dataModel": { "entities": [] },
  "apiEndpoints": [{"method":"GET","path":"/","description":""}],
  "technicalRequirements": { "frontend": [], "backend": [] },
  "estimatedComplexity": "low|medium|high"
}

Then call update_md with filename="analyzer-output.md" and the full JSON as content.`, actx.SessionID)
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
