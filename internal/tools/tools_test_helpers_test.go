package tools

import (
	"context"
	"errors"
	"sync"

	"github.com/nambui/coding-platform/internal/types"
)

type fakeTool struct {
	name        string
	description string
	params      map[string]any
	result      *types.ToolResult
	called      bool
	lastArgs    map[string]any
}

func (f *fakeTool) Name() string { return f.name }
func (f *fakeTool) Description() string {
	if f.description == "" {
		return "fake"
	}
	return f.description
}
func (f *fakeTool) Parameters() map[string]any {
	if f.params == nil {
		return map[string]any{"type": "object"}
	}
	return f.params
}
func (f *fakeTool) Execute(_ context.Context, args map[string]any) *types.ToolResult {
	f.called = true
	f.lastArgs = args
	if f.result == nil {
		return NewToolResult("ok")
	}
	return f.result
}

type fakeContextualAsyncTool struct {
	fakeTool
	channel   string
	chatID    string
	callback  AsyncCallback
	callbackM sync.Mutex
}

func (f *fakeContextualAsyncTool) SetContext(channel, chatID string) {
	f.channel = channel
	f.chatID = chatID
}

func (f *fakeContextualAsyncTool) SetCallback(callback AsyncCallback) {
	f.callbackM.Lock()
	defer f.callbackM.Unlock()
	f.callback = callback
}

type fakeAccessController struct {
	allow  bool
	reason string
	seen   []string
}

func (f *fakeAccessController) AllowTool(agentName, toolName string, _ map[string]any) (bool, string) {
	f.seen = append(f.seen, agentName+":"+toolName)
	return f.allow, f.reason
}

type fakeObserver struct {
	before int
	after  int
}

func (f *fakeObserver) BeforeToolExecution(_ context.Context, _, _ string, _ map[string]any) {
	f.before++
}
func (f *fakeObserver) AfterToolExecution(_ context.Context, _, _ string, _ map[string]any, _ *types.ToolResult) {
	f.after++
}

type fakeProvider struct {
	chatResponses   []*types.LLMResponse
	chatErr         error
	chatCalls       int
	streamDeltas    []types.StreamDelta
	streamErr       error
	streamCalls     int
	capturedTools   [][]types.ToolDefinition
	capturedMessage [][]types.Message
}

func (f *fakeProvider) Chat(_ context.Context, messages []types.Message, tools []types.ToolDefinition, _ string, _ map[string]interface{}) (*types.LLMResponse, error) {
	f.chatCalls++
	f.capturedTools = append(f.capturedTools, tools)
	f.capturedMessage = append(f.capturedMessage, messages)
	if f.chatErr != nil {
		return nil, f.chatErr
	}
	idx := f.chatCalls - 1
	if idx >= 0 && idx < len(f.chatResponses) {
		return f.chatResponses[idx], nil
	}
	return &types.LLMResponse{Content: ""}, nil
}

func (f *fakeProvider) ChatStream(_ context.Context, messages []types.Message, tools []types.ToolDefinition, _ string, _ map[string]interface{}) (<-chan types.StreamDelta, error) {
	f.streamCalls++
	f.capturedTools = append(f.capturedTools, tools)
	f.capturedMessage = append(f.capturedMessage, messages)
	if f.streamErr != nil {
		return nil, f.streamErr
	}
	ch := make(chan types.StreamDelta, len(f.streamDeltas))
	for _, d := range f.streamDeltas {
		ch <- d
	}
	close(ch)
	return ch, nil
}

func (f *fakeProvider) GetDefaultModel() string { return "fake-model" }

func errProvider() *fakeProvider {
	return &fakeProvider{chatErr: errors.New("chat failed")}
}
