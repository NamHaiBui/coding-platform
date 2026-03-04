package tools

import (
	"context"
	"strings"
	"testing"

	"github.com/nambui/coding-platform/internal/types"
)

func TestToolRegistryBasics(t *testing.T) {
	t.Parallel()
	r := NewToolRegistry()
	a := &fakeTool{name: "a", description: "A"}
	b := &fakeTool{name: "b", description: "B"}
	r.Register(a)
	r.Register(b)

	if r.Count() != 2 {
		t.Fatalf("expected count 2, got %d", r.Count())
	}
	if _, ok := r.Get("a"); !ok {
		t.Fatal("expected to get registered tool")
	}
	if len(r.List()) != 2 || len(r.GetDefinitions()) != 2 || len(r.ToProviderDefs()) != 2 {
		t.Fatal("expected two definitions/lists")
	}
	summaries := r.GetSummaries()
	if len(summaries) != 2 || !strings.Contains(strings.Join(summaries, "\n"), "`a`") {
		t.Fatalf("unexpected summaries: %#v", summaries)
	}
}

func TestToolRegistryExecuteNotFound(t *testing.T) {
	t.Parallel()
	r := NewToolRegistry()
	res := r.Execute(context.Background(), "missing", nil)
	if !res.IsError || !strings.Contains(res.ForLLM, "not found") {
		t.Fatalf("expected not found error, got: %#v", res)
	}
	if res.Metadata == nil || res.Metadata["error"] == nil {
		t.Fatal("expected metadata error for not found")
	}
}

func TestToolRegistryExecuteWithContextAndAsync(t *testing.T) {
	t.Parallel()
	r := NewToolRegistry()
	tool := &fakeContextualAsyncTool{fakeTool: fakeTool{name: "ctx_tool", result: NewToolResult("ok")}}
	r.Register(tool)

	called := false
	res := r.ExecuteWithContext(context.Background(), "ctx_tool", map[string]any{"k": "v"}, "ch", "chat", func(_ context.Context, _ *types.ToolResult) {
		called = true
	})

	if res.IsError || !tool.called {
		t.Fatalf("tool should execute: %#v", res)
	}
	if tool.channel != "ch" || tool.chatID != "chat" || tool.callback == nil {
		t.Fatal("expected context and callback injection")
	}
	if called {
		t.Fatal("callback should not be called by registry directly")
	}
}

func TestToolRegistryExecuteForAgentPolicyAndObserver(t *testing.T) {
	t.Parallel()
	r := NewToolRegistry()
	tool := &fakeTool{name: "safe", result: NewToolResult("ok")}
	r.Register(tool)

	deny := &fakeAccessController{allow: false, reason: "nope"}
	r.SetAccessController(deny)
	obs := &fakeObserver{}
	r.SetObserver(obs)

	res := r.ExecuteForAgent(context.Background(), "agent", "safe", nil, "", "", nil)
	if !res.IsError || !strings.Contains(res.ForLLM, "denied") {
		t.Fatalf("expected denied result, got: %#v", res)
	}
	if obs.before != 0 || obs.after != 0 {
		t.Fatal("observer should not run when policy denied")
	}

	allow := &fakeAccessController{allow: true}
	r.SetAccessController(allow)
	res = r.ExecuteForAgent(context.Background(), "agent", "safe", nil, "", "", nil)
	if res.IsError || obs.before != 1 || obs.after != 1 {
		t.Fatalf("expected observer callbacks once, got before=%d after=%d res=%#v", obs.before, obs.after, res)
	}

	defs := r.ToProviderDefsForAgent("agent")
	if len(defs) != 1 || defs[0].Function.Name != "safe" {
		t.Fatalf("unexpected filtered defs: %#v", defs)
	}
}
