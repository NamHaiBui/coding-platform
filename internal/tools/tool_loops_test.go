package tools

import (
	"context"
	"errors"
	"testing"

	"github.com/nambui/coding-platform/internal/types"
)

func TestRunToolLoopWithToolCall(t *testing.T) {
	t.Parallel()
	prov := &fakeProvider{chatResponses: []*types.LLMResponse{
		{Content: "thinking", ToolCalls: []types.ToolCall{{ID: "1", Name: "echo", Arguments: map[string]any{"x": "1"}}}},
		{Content: "done"},
	}}
	reg := NewToolRegistry()
	tool := &fakeTool{name: "echo", result: NewToolResult("ok")}
	reg.Register(tool)

	r, err := RunToolLoop(context.Background(), ToolLoopConfig{Provider: prov, Tools: reg, MaxIterations: 3}, []types.Message{{Role: "user", Content: "hi"}}, "c", "id")
	if err != nil {
		t.Fatalf("RunToolLoop error: %v", err)
	}
	if r.Content != "done" || !tool.called || prov.chatCalls != 2 {
		t.Fatalf("unexpected loop result: %#v called=%v chats=%d", r, tool.called, prov.chatCalls)
	}
}

func TestRunToolLoopProviderError(t *testing.T) {
	t.Parallel()
	_, err := RunToolLoop(context.Background(), ToolLoopConfig{Provider: errProvider(), MaxIterations: 1}, nil, "", "")
	if err == nil {
		t.Fatal("expected provider error")
	}
}

func TestRunStreamLoopStreamingDirectAnswer(t *testing.T) {
	t.Parallel()
	prov := &fakeProvider{streamDeltas: []types.StreamDelta{{Content: "hel"}, {Content: "lo", Done: true, Usage: &types.UsageInfo{TotalTokens: 2}}}}
	r, err := RunStreamLoop(context.Background(), StreamLoopConfig{Provider: prov, MaxIterations: 2}, []types.Message{{Role: "user", Content: "hi"}})
	if err != nil {
		t.Fatalf("RunStreamLoop error: %v", err)
	}
	if r.Content != "hello" || r.Usage.TotalTokens != 2 {
		t.Fatalf("unexpected stream result: %#v", r)
	}
}

func TestRunStreamLoopFallbackAndPermissionDeny(t *testing.T) {
	t.Parallel()
	prov := &fakeProvider{
		streamErr: errors.New("no stream"),
		chatResponses: []*types.LLMResponse{
			{Content: "need tool", ToolCalls: []types.ToolCall{{ID: "t1", Name: "exec", Arguments: map[string]any{"command": "echo x"}}}},
			{Content: "final"},
		},
	}
	reg := NewToolRegistry()
	called := false
	reg.Register(&fakeTool{name: "exec", result: NewToolResult("ok"), called: called})

	res, err := RunStreamLoop(context.Background(), StreamLoopConfig{
		Provider:         prov,
		Tools:            reg,
		MaxIterations:    3,
		AutoApproveReads: false,
		AutoApproveAll:   false,
		PermissionFn:     func(_ string, _ map[string]interface{}) bool { return false },
	}, []types.Message{{Role: "user", Content: "hi"}})
	if err != nil {
		t.Fatalf("RunStreamLoop fallback error: %v", err)
	}
	if res.Content != "final" {
		t.Fatalf("unexpected fallback final content: %#v", res)
	}
}
