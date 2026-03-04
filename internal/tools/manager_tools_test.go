package tools

import (
	"context"
	"strings"
	"testing"
)

func TestErrorStackTool(t *testing.T) {
	t.Parallel()
	es := NewErrorStackTool()

	r := es.Execute(context.Background(), map[string]interface{}{
		"error": "internal/agents/base_interface.go:120: llm call failed",
	})
	if r.IsError || !strings.Contains(r.ForLLM, "primary_location") {
		t.Fatalf("unexpected error stack extraction: %#v", r)
	}
}

func TestErrorStackTool_Empty(t *testing.T) {
	t.Parallel()
	es := NewErrorStackTool()

	r := es.Execute(context.Background(), map[string]interface{}{
		"error": "",
	})
	if !r.IsError {
		t.Fatal("expected error for empty input")
	}
}
