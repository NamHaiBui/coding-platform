package provider

import (
	"context"
	"fmt"

	"github.com/nambui/coding-platform/internal/config"
	"github.com/nambui/coding-platform/internal/tracing"
	"github.com/nambui/coding-platform/internal/types"
)

// Router routes LLM requests to the appropriate provider
type Router struct {
	providers       map[string]types.LLMProvider
	defaultProvider string
}

func NewRouter(cfg *config.Config) (*Router, error) {
	router := &Router{
		providers:       make(map[string]types.LLMProvider),
		defaultProvider: cfg.LLM.DefaultProvider,
	}
	for name, providerCfg := range cfg.LLM.Providers {
		var p types.LLMProvider
		switch providerCfg.Type {
		case "openai", "anthropic", "azure", "ollama", "vllm", "llama.cpp":
			p = NewOpenAICompatibleProvider(
				providerCfg.Endpoint,
				providerCfg.APIKey,
				providerCfg.Model,
				providerCfg.MaxTokens,
			)
		default:
			return nil, fmt.Errorf("unsupported provider type: %s", providerCfg.Type)
		}
		router.providers[name] = p
	}
	return router, nil
}

// Chat routes a chat request to the specified provider (or default if empty)
func (r *Router) Chat(ctx context.Context, providerName string, messages []types.Message, tools []types.ToolDefinition, model string, options map[string]interface{}) (*types.LLMResponse, error) {
	if providerName == "" {
		providerName = r.defaultProvider
	}
	p, ok := r.providers[providerName]
	if !ok {
		return nil, fmt.Errorf("provider not found: %s", providerName)
	}
	ctx, span := tracing.StartLLMSpan(ctx, providerName, model)
	resp, err := p.Chat(ctx, messages, tools, model, options)
	promptTok, compTok, totalTok, toolCalls := 0, 0, 0, 0
	if resp != nil {
		if resp.Usage != nil {
			promptTok = resp.Usage.PromptTokens
			compTok = resp.Usage.CompletionTokens
			totalTok = resp.Usage.TotalTokens
		}
		toolCalls = len(resp.ToolCalls)
	}
	tracing.EndLLMSpan(span, promptTok, compTok, totalTok, toolCalls, err)
	return resp, err
}

// ChatStream routes a streaming chat request to the specified provider (or default if empty)
func (r *Router) ChatStream(ctx context.Context, providerName string, messages []types.Message, tools []types.ToolDefinition, model string, options map[string]interface{}) (<-chan types.StreamDelta, error) {
	if providerName == "" {
		providerName = r.defaultProvider
	}
	p, ok := r.providers[providerName]
	if !ok {
		return nil, fmt.Errorf("provider not found: %s", providerName)
	}
	_, span := tracing.StartLLMSpan(ctx, providerName, model)
	ch, err := p.ChatStream(ctx, messages, tools, model, options)
	if err != nil {
		tracing.EndLLMSpan(span, 0, 0, 0, 0, err)
		return nil, err
	}
	// Wrap the channel to end the span when streaming completes
	wrapped := make(chan types.StreamDelta)
	go func() {
		defer span.End()
		defer close(wrapped)
		for delta := range ch {
			wrapped <- delta
		}
	}()
	return wrapped, nil
}

// GetProvider returns a specific provider by name
func (r *Router) GetProvider(name string) (types.LLMProvider, error) {
	p, ok := r.providers[name]
	if !ok {
		return nil, fmt.Errorf("provider not found: %s", name)
	}
	return p, nil
}
