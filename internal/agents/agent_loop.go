package agents

import (
	"context"
	"fmt"
	"log"

	"github.com/nambui/coding-platform/internal/agents/prompts"
	"github.com/nambui/coding-platform/internal/tools"
	"github.com/nambui/coding-platform/internal/tracing"
	"github.com/nambui/coding-platform/internal/types"
)

// ChatProvider abstracts the chat capability used by AgentLoop.
type ChatProvider interface {
	Chat(ctx context.Context, providerName string, messages []types.Message, tools []types.ToolDefinition, model string, options map[string]interface{}) (*types.LLMResponse, error)
}

// ExecutionResult holds the outcome of one agent loop run
type ExecutionResult struct {
	Content    string
	Messages   []types.Message
	Iterations int
	Usage      *types.UsageInfo
}

// AgentLoop implements the ReAct (Reason + Act) pattern.
type AgentLoop struct {
	agentName           string
	provider            ChatProvider
	tools               *tools.ToolRegistry
	maxIterations       int
	temperature         float64
	summarizationPrompt string
	tokenThreshold      int
}

// NewAgentLoop creates a new loop with the given chat provider and tool registry.
func NewAgentLoop(agentName string, provider ChatProvider, registry *tools.ToolRegistry) *AgentLoop {
	return &AgentLoop{
		agentName:           agentName,
		provider:            provider,
		tools:               registry,
		maxIterations:       20,
		temperature:         0.7,
		summarizationPrompt: prompts.SummarizationPrompt,
		tokenThreshold:      8192,
	}
}

// Execute runs the reasoning + tool-execution loop
func (a *AgentLoop) Execute(
	ctx context.Context,
	providerName, model, systemPrompt, userMessage string,
	history []types.Message,
) (*ExecutionResult, error) {
	sessionID, _ := ctx.Value("session_id").(string)
	ctx, agentSpan := tracing.StartAgentSpan(ctx, a.agentName, sessionID)
	defer agentSpan.End()

	msgs := []types.Message{{Role: "system", Content: systemPrompt}}
	msgs = append(msgs, history...)
	msgs = append(msgs, types.Message{Role: "user", Content: userMessage})

	toolDefs := a.tools.ToProviderDefsForAgent(a.agentName)
	var finalContent string

	for i := 1; i <= a.maxIterations; i++ {
		log.Printf("[AgentLoop] iteration %d/%d", i, a.maxIterations)
		iterCtx, iterSpan := tracing.StartIterationSpan(ctx, a.agentName, i, a.maxIterations)

		llmCtx, llmSpan := tracing.StartLLMSpan(iterCtx, providerName, model)
		resp, err := a.provider.Chat(llmCtx, providerName, msgs, toolDefs, model, map[string]interface{}{"temperature": a.temperature})
		if err != nil {
			tracing.EndLLMSpan(llmSpan, 0, 0, 0, 0, err)
			iterSpan.End()
			tracing.RecordError(ctx, err)
			return nil, fmt.Errorf("llm call failed: %w", err)
		}
		promptTok, compTok, totalTok := 0, 0, 0
		if resp.Usage != nil {
			promptTok = resp.Usage.PromptTokens
			compTok = resp.Usage.CompletionTokens
			totalTok = resp.Usage.TotalTokens
		}
		tracing.EndLLMSpan(llmSpan, promptTok, compTok, totalTok, len(resp.ToolCalls), nil)

		// No tool calls → we are done
		if len(resp.ToolCalls) == 0 {
			finalContent = resp.Content
			iterSpan.End()
			return &ExecutionResult{
				Content:    finalContent,
				Messages:   msgs,
				Iterations: i,
				Usage:      resp.Usage,
			}, nil
		}

		// Append assistant turn with tool call requests
		msgs = append(msgs, types.Message{
			Role:      "assistant",
			Content:   resp.Content,
			ToolCalls: resp.ToolCalls,
		})

		// Execute every tool call
		for _, tc := range resp.ToolCalls {
			log.Printf("[AgentLoop] tool call: %s", tc.Name)
			toolCtx, toolSpan := tracing.StartToolSpan(iterCtx, a.agentName, tc.Name)
			result := a.tools.ExecuteForAgent(toolCtx, a.agentName, tc.Name, tc.Arguments, "", "", nil)
			tracing.EndToolSpan(toolSpan, result.IsError, 0)
			if result.IsError {
				msgs = append(msgs, types.Message{
					Role:       "tool",
					Content:    result.ForLLM,
					ToolCallID: tc.ID,
				})
				continue
			}
			msgs = append(msgs, types.Message{
				Role:       "tool",
				Content:    result.ForLLM,
				ToolCallID: tc.ID,
			})
			if result.ForUser != "" && !result.Silent {
				finalContent += result.ForUser + "\n"
			}
		}

		// Proactive summarization if token threshold is exceeded
		if resp.Usage != nil && resp.Usage.TotalTokens > a.tokenThreshold {
			log.Printf("[AgentLoop] Token threshold exceeded (%d > %d), summarizing...", resp.Usage.TotalTokens, a.tokenThreshold)
			tracing.AddEvent(iterCtx, "summarization.triggered",
				tracing.AttrLLMTotalTok.Int(resp.Usage.TotalTokens),
			)

			// Create a prompt for summarization
			summaryMsgs := []types.Message{
				{Role: "system", Content: a.summarizationPrompt},
			}
			// Append all messages except the first system prompt
			if len(msgs) > 1 {
				summaryMsgs = append(summaryMsgs, msgs[1:]...)
			}

			summaryResp, err := a.provider.Chat(iterCtx, providerName, summaryMsgs, nil, model, map[string]interface{}{"temperature": 0.3})
			if err != nil {
				log.Printf("[AgentLoop] Summarization failed: %v", err)
			} else {
				// Replace history with summary
				newMsgs := []types.Message{
					{Role: "system", Content: systemPrompt},
					{Role: "assistant", Content: "Summary of previous actions:\n" + summaryResp.Content},
				}
				// Keep the last user message if it exists
				if len(msgs) > 0 && msgs[len(msgs)-1].Role == "user" {
					newMsgs = append(newMsgs, msgs[len(msgs)-1])
				}
				msgs = newMsgs
				log.Printf("[AgentLoop] Summarization complete.")
			}
		}
		iterSpan.End()
	}

	return &ExecutionResult{
		Content:    finalContent + "\n[max iterations reached]",
		Messages:   msgs,
		Iterations: a.maxIterations,
	}, nil
}
