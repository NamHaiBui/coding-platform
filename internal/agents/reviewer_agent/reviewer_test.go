package reviewer_agent

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestReviewer_Name(t *testing.T) {
	r := NewReviewer(newMockProvider(), emptyRegistry())
	if r.Name() != "reviewer" {
		t.Errorf("expected name 'reviewer', got %q", r.Name())
	}
}

func TestReviewer_BuildSystemPrompt(t *testing.T) {
	r := NewReviewer(newMockProvider(), emptyRegistry())
	rctx := &ReviewerContext{SessionID: "test-session"}

	prompt := r.BuildSystemPrompt(rctx)

	if !strings.Contains(prompt, "test-session") {
		t.Error("system prompt should contain the session ID")
	}
	if !strings.Contains(prompt, "Senior Code Reviewer") {
		t.Error("system prompt should mention Senior Code Reviewer role")
	}
	if !strings.Contains(prompt, "tester-report.md") {
		t.Error("system prompt should reference tester report")
	}
	if !strings.Contains(prompt, "Critical") {
		t.Error("system prompt should mention severity classification")
	}
	if !strings.Contains(prompt, "Communication Style") {
		t.Error("system prompt should include layman communication style")
	}
	if !strings.Contains(prompt, "Available Tools") {
		t.Error("system prompt should include tool reference")
	}
}

func TestReviewer_Review_ReadyNoIssues(t *testing.T) {
	provider := newMockProvider(simpleResponse("No issues found. The code is clean."))
	r := NewReviewer(provider, emptyRegistry())

	result, err := r.Review(context.Background(), &ReviewerContext{SessionID: "sess-1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !result.ReadyForProduction {
		t.Error("expected ReadyForProduction to be true when 'No issues found'")
	}
	if result.Usage == nil {
		t.Error("expected usage info to be set")
	}
}

func TestReviewer_Review_ReadyCriticalZero(t *testing.T) {
	provider := newMockProvider(simpleResponse("Review complete. Critical: 0"))
	r := NewReviewer(provider, emptyRegistry())

	result, err := r.Review(context.Background(), &ReviewerContext{SessionID: "sess-2"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !result.ReadyForProduction {
		t.Error("expected ReadyForProduction to be true when 'Critical: 0'")
	}
}

func TestReviewer_Review_NotReady(t *testing.T) {
	provider := newMockProvider(simpleResponse("Found 3 critical issues.\nCritical: 3"))
	r := NewReviewer(provider, emptyRegistry())

	result, err := r.Review(context.Background(), &ReviewerContext{SessionID: "sess-3"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.ReadyForProduction {
		t.Error("expected ReadyForProduction to be false when critical issues exist")
	}
	if result.RawOutput == "" {
		t.Error("expected RawOutput to be set")
	}
}

func TestReviewer_Review_Error(t *testing.T) {
	provider := newMockProviderWithError(errors.New("rate limited"))
	r := NewReviewer(provider, emptyRegistry())

	_, err := r.Review(context.Background(), &ReviewerContext{SessionID: "sess-4"})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "reviewer") {
		t.Errorf("error should be wrapped with 'reviewer', got: %v", err)
	}
}
