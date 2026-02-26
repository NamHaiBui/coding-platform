package agent

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestBackendCoder_Name(t *testing.T) {
	b := NewBackendCoder(newMockProvider(), emptyRegistry())
	if b.Name() != "backend_coder" {
		t.Errorf("expected name 'backend_coder', got %q", b.Name())
	}
}

func TestBackendCoder_BuildSystemPrompt(t *testing.T) {
	b := NewBackendCoder(newMockProvider(), emptyRegistry())
	bctx := &BackendCoderContext{SessionID: "test-session"}

	prompt := b.BuildSystemPrompt(bctx)

	if !strings.Contains(prompt, "Go backend") && !strings.Contains(prompt, "Backend Developer") {
		t.Error("system prompt should mention Go backend or Backend Developer role")
	}
	if !strings.Contains(prompt, "Fiber") {
		t.Error("system prompt should mention Fiber framework")
	}
	if !strings.Contains(prompt, "analyzer-output.md") {
		t.Error("system prompt should reference analyzer output")
	}
	if !strings.Contains(prompt, "backend-status.md") {
		t.Error("system prompt should reference status output file")
	}
	if !strings.Contains(prompt, "Git Commit Policy") {
		t.Error("system prompt should include git commit policy")
	}
	if !strings.Contains(prompt, "Build") {
		t.Error("system prompt should include build-fix workflow")
	}
	if !strings.Contains(prompt, "Communication Style") {
		t.Error("system prompt should include layman communication style")
	}
}

func TestBackendCoder_Generate_Success(t *testing.T) {
	provider := newMockProvider(simpleResponse("Backend generation complete."))
	b := NewBackendCoder(provider, emptyRegistry())

	usage, err := b.Generate(context.Background(), &BackendCoderContext{SessionID: "sess-1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if usage == nil {
		t.Error("expected usage info to be returned")
	}
}

func TestBackendCoder_Generate_Error(t *testing.T) {
	provider := newMockProviderWithError(errors.New("provider timeout"))
	b := NewBackendCoder(provider, emptyRegistry())

	_, err := b.Generate(context.Background(), &BackendCoderContext{SessionID: "sess-2"})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "backend_coder") {
		t.Errorf("error should be wrapped with 'backend_coder', got: %v", err)
	}
}

func TestBackendCoder_WithCustomOptions(t *testing.T) {
	b := NewBackendCoder(newMockProvider(), emptyRegistry(),
		WithMaxIterations(30),
	)
	if b.Config.MaxIterations != 30 {
		t.Errorf("expected MaxIterations 30, got %d", b.Config.MaxIterations)
	}
}
