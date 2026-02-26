package agent

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestAnalyzer_Name(t *testing.T) {
	a := NewAnalyzer(newMockProvider(), emptyRegistry())
	if a.Name() != "analyzer" {
		t.Errorf("expected name 'analyzer', got %q", a.Name())
	}
}

func TestAnalyzer_BuildSystemPrompt(t *testing.T) {
	a := NewAnalyzer(newMockProvider(), emptyRegistry())
	actx := &AnalyzerContext{SessionID: "test-session", HTML: "<div>test</div>"}

	prompt := a.BuildSystemPrompt(actx)

	if !strings.Contains(prompt, "test-session") {
		t.Error("system prompt should contain the session ID")
	}
	if !strings.Contains(prompt, "Application Analyzer") {
		t.Error("system prompt should contain role description")
	}
	if !strings.Contains(prompt, "components") {
		t.Error("system prompt should mention components")
	}
	if !strings.Contains(prompt, "apiEndpoints") {
		t.Error("system prompt should describe expected JSON schema")
	}
	if !strings.Contains(prompt, "Communication Style") {
		t.Error("system prompt should include communication style guidance")
	}
	if !strings.Contains(prompt, "Available Tools") {
		t.Error("system prompt should include tool reference")
	}
	if !strings.Contains(prompt, "analyzer-output.md") {
		t.Error("system prompt should reference analyzer-output.md")
	}
}

func TestAnalyzer_Analyze_ValidJSON(t *testing.T) {
	jsonResponse := `{
		"components": ["Header", "Footer"],
		"pages": ["Home"],
		"dataModel": {"entities": ["User"]},
		"apiEndpoints": [{"method": "GET", "path": "/api/users", "description": "List users"}],
		"technicalRequirements": {"frontend": ["React"], "backend": ["Go"]},
		"estimatedComplexity": "medium"
	}`
	provider := newMockProvider(simpleResponse(jsonResponse))
	a := NewAnalyzer(provider, emptyRegistry())

	result, err := a.Analyze(context.Background(), &AnalyzerContext{
		SessionID: "sess-1",
		HTML:      "<div>Hello</div>",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(result.Components) != 2 {
		t.Errorf("expected 2 components, got %d", len(result.Components))
	}
	if result.Components[0] != "Header" {
		t.Errorf("expected first component 'Header', got %q", result.Components[0])
	}
	if len(result.Pages) != 1 || result.Pages[0] != "Home" {
		t.Errorf("unexpected pages: %v", result.Pages)
	}
	if result.EstimatedComplexity != "medium" {
		t.Errorf("expected complexity 'medium', got %q", result.EstimatedComplexity)
	}
	if result.Usage == nil {
		t.Error("expected usage info to be set")
	}
	if result.RawOutput != "" {
		t.Error("RawOutput should be empty when JSON parses successfully")
	}
}

func TestAnalyzer_Analyze_InvalidJSON(t *testing.T) {
	provider := newMockProvider(simpleResponse("This is not JSON, but a free-text analysis."))
	a := NewAnalyzer(provider, emptyRegistry())

	result, err := a.Analyze(context.Background(), &AnalyzerContext{
		SessionID: "sess-2",
		HTML:      "<p>Test</p>",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.RawOutput == "" {
		t.Error("RawOutput should be set when JSON parsing fails")
	}
	if result.Usage == nil {
		t.Error("expected usage info even with invalid JSON")
	}
}

func TestAnalyzer_Analyze_Error(t *testing.T) {
	provider := newMockProviderWithError(errors.New("llm unavailable"))
	a := NewAnalyzer(provider, emptyRegistry())

	_, err := a.Analyze(context.Background(), &AnalyzerContext{
		SessionID: "sess-3",
		HTML:      "<p>Test</p>",
	})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "llm") {
		t.Errorf("error should mention LLM failure, got: %v", err)
	}
}

func TestAnalyzer_WithCustomOptions(t *testing.T) {
	a := NewAnalyzer(newMockProvider(), emptyRegistry(),
		WithMaxIterations(10),
		WithTemperature(0.5),
	)
	if a.Config.MaxIterations != 10 {
		t.Errorf("expected MaxIterations 10, got %d", a.Config.MaxIterations)
	}
	if a.Config.Temperature != 0.5 {
		t.Errorf("expected Temperature 0.5, got %f", a.Config.Temperature)
	}
}
