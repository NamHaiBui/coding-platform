package tester_agent

import (
	"context"

	"github.com/nambui/coding-platform/internal/tools"
	"github.com/nambui/coding-platform/internal/types"
)

// mockChatProvider implements ChatProvider for testing.
type mockChatProvider struct {
	responses []*types.LLMResponse
	calls     int
	err       error
}

// newMockProvider returns a mock that cycles through the given responses.
func newMockProvider(responses ...*types.LLMResponse) *mockChatProvider {
	return &mockChatProvider{responses: responses}
}

// newMockProviderWithError returns a mock that always returns an error.
func newMockProviderWithError(err error) *mockChatProvider {
	return &mockChatProvider{err: err}
}

func (m *mockChatProvider) Chat(
	_ context.Context,
	_ string,
	_ []types.Message,
	_ []types.ToolDefinition,
	_ string,
	_ map[string]interface{},
) (*types.LLMResponse, error) {
	if m.err != nil {
		return nil, m.err
	}
	if len(m.responses) == 0 {
		return &types.LLMResponse{Content: "", FinishReason: "stop"}, nil
	}
	idx := m.calls
	m.calls++
	if idx >= len(m.responses) {
		idx = len(m.responses) - 1
	}
	return m.responses[idx], nil
}

// emptyRegistry returns an empty tool registry for testing.
func emptyRegistry() *tools.ToolRegistry {
	return tools.NewToolRegistry()
}

// simpleResponse creates a simple LLM response with the given content and no tool calls.
func simpleResponse(content string) *types.LLMResponse {
	return &types.LLMResponse{
		Content:      content,
		FinishReason: "stop",
		Usage: &types.UsageInfo{
			PromptTokens:     100,
			CompletionTokens: 50,
			TotalTokens:      150,
		},
	}
}
