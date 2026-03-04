package frontend_agent
import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestFrontendCoder_Name(t *testing.T) {
	f := NewFrontendCoder(newMockProvider(), emptyRegistry())
	if f.Name() != "frontend_coder" {
		t.Errorf("expected name 'frontend_coder', got %q", f.Name())
	}
}

func TestFrontendCoder_BuildSystemPrompt(t *testing.T) {
	f := NewFrontendCoder(newMockProvider(), emptyRegistry())
	fctx := &FrontendCoderContext{SessionID: "test-session"}

	prompt := f.BuildSystemPrompt(fctx)

	if !strings.Contains(prompt, "test-session") {
		t.Error("system prompt should contain the session ID")
	}
	if !strings.Contains(prompt, "Next.js") {
		t.Error("system prompt should mention Next.js")
	}
	if !strings.Contains(prompt, "TypeScript") {
		t.Error("system prompt should mention TypeScript")
	}
	if !strings.Contains(prompt, "analyzer-output.md") {
		t.Error("system prompt should reference analyzer output")
	}
	if !strings.Contains(prompt, "frontend-status.md") {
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

func TestFrontendCoder_Generate_Success(t *testing.T) {
	provider := newMockProvider(simpleResponse("Frontend generation complete."))
	f := NewFrontendCoder(provider, emptyRegistry())

	usage, err := f.Generate(context.Background(), &FrontendCoderContext{SessionID: "sess-1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if usage == nil {
		t.Error("expected usage info to be returned")
	}
}

func TestFrontendCoder_Generate_Error(t *testing.T) {
	provider := newMockProviderWithError(errors.New("connection refused"))
	f := NewFrontendCoder(provider, emptyRegistry())

	_, err := f.Generate(context.Background(), &FrontendCoderContext{SessionID: "sess-2"})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "frontend_coder") {
		t.Errorf("error should be wrapped with 'frontend_coder', got: %v", err)
	}
}

func TestFrontendCoder_SessionIDInPrompt(t *testing.T) {
	f := NewFrontendCoder(newMockProvider(), emptyRegistry())

	prompt1 := f.BuildSystemPrompt(&FrontendCoderContext{SessionID: "session-abc"})
	prompt2 := f.BuildSystemPrompt(&FrontendCoderContext{SessionID: "session-xyz"})

	if !strings.Contains(prompt1, "session-abc") {
		t.Error("prompt should reflect the session ID from context")
	}
	if strings.Contains(prompt1, "session-xyz") {
		t.Error("prompt should not contain other session IDs")
	}
	if !strings.Contains(prompt2, "session-xyz") {
		t.Error("prompt should reflect the session ID from context")
	}
}

func TestFrontendCoder_WriteReport_Success(t *testing.T) {
	provider := newMockProvider(simpleResponse("Report written."))
	f := NewFrontendCoder(provider, emptyRegistry())

	usage, err := f.WriteReport(context.Background(), &FrontendCoderContext{SessionID: "sess-wr"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if usage == nil {
		t.Error("expected usage info to be returned")
	}
}

func TestFrontendCoder_WriteReport_Error(t *testing.T) {
	provider := newMockProviderWithError(errors.New("connection refused"))
	f := NewFrontendCoder(provider, emptyRegistry())

	_, err := f.WriteReport(context.Background(), &FrontendCoderContext{SessionID: "sess-wre"})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "frontend_coder write report") {
		t.Errorf("error should be wrapped with 'frontend_coder write report', got: %v", err)
	}
}
