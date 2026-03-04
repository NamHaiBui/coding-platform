package tester_agent

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestTester_Name(t *testing.T) {
	te := NewTester(newMockProvider(), emptyRegistry())
	if te.Name() != "tester" {
		t.Errorf("expected name 'tester', got %q", te.Name())
	}
}

func TestTester_BuildSystemPrompt(t *testing.T) {
	te := NewTester(newMockProvider(), emptyRegistry())
	tctx := &TesterContext{SessionID: "test-session"}

	prompt := te.BuildSystemPrompt(tctx)

	if !strings.Contains(prompt, "test-session") {
		t.Error("system prompt should contain the session ID")
	}
	if !strings.Contains(prompt, "QA Tester") {
		t.Error("system prompt should mention QA Tester role")
	}
	if !strings.Contains(prompt, "package.json") {
		t.Error("system prompt should reference package.json check")
	}
	if !strings.Contains(prompt, "tester-report.md") {
		t.Error("system prompt should mention tester report output")
	}
	if !strings.Contains(prompt, "Communication Style") {
		t.Error("system prompt should include layman communication style")
	}
	if !strings.Contains(prompt, "Available Tools") {
		t.Error("system prompt should include tool reference")
	}
}

func TestTester_Test_Passed(t *testing.T) {
	provider := newMockProvider(simpleResponse("All checks completed.\nTests passed"))
	te := NewTester(provider, emptyRegistry())

	result, err := te.Test(context.Background(), &TesterContext{SessionID: "sess-1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !result.Passed {
		t.Error("expected Passed to be true when 'Tests passed' in output")
	}
	if result.Usage == nil {
		t.Error("expected usage info to be set")
	}
}

func TestTester_Test_PassedFailedZero(t *testing.T) {
	provider := newMockProvider(simpleResponse("Test results: failed: 0"))
	te := NewTester(provider, emptyRegistry())

	result, err := te.Test(context.Background(), &TesterContext{SessionID: "sess-2"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !result.Passed {
		t.Error("expected Passed to be true when 'failed: 0' in output")
	}
}

func TestTester_Test_Failed(t *testing.T) {
	provider := newMockProvider(simpleResponse("Build errors found.\nTests failed: 5"))
	te := NewTester(provider, emptyRegistry())

	result, err := te.Test(context.Background(), &TesterContext{SessionID: "sess-3"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Passed {
		t.Error("expected Passed to be false when tests failed")
	}
	if result.RawOutput == "" {
		t.Error("expected RawOutput to be set")
	}
}

func TestTester_Test_Error(t *testing.T) {
	provider := newMockProviderWithError(errors.New("api error"))
	te := NewTester(provider, emptyRegistry())

	_, err := te.Test(context.Background(), &TesterContext{SessionID: "sess-4"})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "tester") {
		t.Errorf("error should be wrapped with 'tester', got: %v", err)
	}
}
