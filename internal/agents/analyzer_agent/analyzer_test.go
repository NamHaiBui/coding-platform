package analyzer_agent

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
	if !strings.Contains(prompt, "Implementation Planner") {
		t.Error("system prompt should contain role description")
	}
	if !strings.Contains(prompt, "Component") {
		t.Error("system prompt should mention components")
	}
	if !strings.Contains(prompt, "Design Tokens") {
		t.Error("system prompt should describe design token extraction")
	}
	if !strings.Contains(prompt, "Tailwind") {
		t.Error("system prompt should reference Tailwind classes")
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
	if !strings.Contains(prompt, "File Creation Order") {
		t.Error("system prompt should include file creation order")
	}
}

func TestAnalyzer_Analyze_Blueprint(t *testing.T) {
	blueprintResponse := "# Implementation Blueprint\n\n## Design Tokens\n| Token | Value |\n|-------|-------|\n| primary | #1a2b3c |\n\n## Component Specifications\n### Header\n- **File:** src/components/Header.tsx"
	provider := newMockProvider(simpleResponse(blueprintResponse))
	a := NewAnalyzer(provider, emptyRegistry())

	result, err := a.Analyze(context.Background(), &AnalyzerContext{
		SessionID: "sess-1",
		HTML:      "<div>Hello</div>",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Blueprint == "" {
		t.Error("expected Blueprint to be set")
	}
	if !strings.Contains(result.Blueprint, "Implementation Blueprint") {
		t.Error("Blueprint should contain the implementation plan")
	}
	if result.RawOutput == "" {
		t.Error("RawOutput should always be set")
	}
	if result.Usage == nil {
		t.Error("expected usage info to be set")
	}
}

func TestAnalyzer_Analyze_FreeText(t *testing.T) {
	provider := newMockProvider(simpleResponse("This is a free-text analysis without structure."))
	a := NewAnalyzer(provider, emptyRegistry())

	result, err := a.Analyze(context.Background(), &AnalyzerContext{
		SessionID: "sess-2",
		HTML:      "<p>Test</p>",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.RawOutput == "" {
		t.Error("RawOutput should always be set")
	}
	if result.Blueprint == "" {
		t.Error("Blueprint should be set even for free-text")
	}
	if result.Usage == nil {
		t.Error("expected usage info")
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
