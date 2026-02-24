package agent

import (
	"context"
	"testing"
)

func TestBaseAgent_Name(t *testing.T) {
	b := NewBaseAgent("test-agent", newMockProvider(), emptyRegistry())
	if b.Name() != "test-agent" {
		t.Errorf("expected name 'test-agent', got %q", b.Name())
	}
}

func TestBaseAgent_DefaultConfig(t *testing.T) {
	cfg := DefaultAgentConfig()
	if cfg.MaxIterations != 20 {
		t.Errorf("expected default MaxIterations 20, got %d", cfg.MaxIterations)
	}
	if cfg.Temperature != 0.7 {
		t.Errorf("expected default Temperature 0.7, got %f", cfg.Temperature)
	}
}

func TestBaseAgent_WithOptions(t *testing.T) {
	b := NewBaseAgent("test-agent", newMockProvider(), emptyRegistry(),
		WithMaxIterations(5),
		WithTemperature(0.3),
	)
	if b.Config.MaxIterations != 5 {
		t.Errorf("expected MaxIterations 5, got %d", b.Config.MaxIterations)
	}
	if b.Config.Temperature != 0.3 {
		t.Errorf("expected Temperature 0.3, got %f", b.Config.Temperature)
	}
}

func TestBaseAgent_Run_Success(t *testing.T) {
	provider := newMockProvider(simpleResponse("Hello from LLM"))
	b := NewBaseAgent("test-agent", provider, emptyRegistry())

	result, err := b.Run(context.Background(), "session-1", "You are helpful.", "Say hello.", nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Content != "Hello from LLM" {
		t.Errorf("expected content 'Hello from LLM', got %q", result.Content)
	}
	if result.Iterations != 1 {
		t.Errorf("expected 1 iteration, got %d", result.Iterations)
	}
	if result.Usage == nil {
		t.Error("expected usage info to be set")
	}
}

func TestBaseAgent_Run_Error(t *testing.T) {
	provider := newMockProviderWithError(context.DeadlineExceeded)
	b := NewBaseAgent("test-agent", provider, emptyRegistry())

	_, err := b.Run(context.Background(), "session-1", "system", "user", nil)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}
