package analyzer_agent

import (
	"context"

	"github.com/nambui/coding-platform/internal/agents"
	"github.com/nambui/coding-platform/internal/tools"
	"github.com/nambui/coding-platform/internal/types"
)

type mockChatProvider struct {
	responses []*types.LLMResponse
	calls     int
	err       error
}

func newMockProvider(responses ...*types.LLMResponse) *mockChatProvider {
	return &mockChatProvider{responses: responses}
}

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

func emptyRegistry() *tools.ToolRegistry { return tools.NewToolRegistry() }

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

func WithMaxIterations(n int) agents.AgentOption   { return agents.WithMaxIterations(n) }
func WithTemperature(t float64) agents.AgentOption { return agents.WithTemperature(t) }
