package agent

import (
	"context"
	"fmt"
	"log"

	"github.com/nambui/coding-platform/internal/tools"
	"github.com/nambui/coding-platform/internal/types"
)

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
		summarizationPrompt: "Summarize the previous actions taken, working directory, what was changed, and the user opinions on the work in that department.",
		tokenThreshold:      4096,
	}
}

// Execute runs the reasoning + tool-execution loop
func (a *AgentLoop) Execute(
	ctx context.Context,
	providerName, model, systemPrompt, userMessage string,
	history []types.Message,
) (*ExecutionResult, error) {
	msgs := []types.Message{{Role: "system", Content: systemPrompt}}
	msgs = append(msgs, history...)
	msgs = append(msgs, types.Message{Role: "user", Content: userMessage})

	toolDefs := a.tools.ToProviderDefsForAgent(a.agentName)
	var finalContent string

	for i := 1; i <= a.maxIterations; i++ {
		log.Printf("[AgentLoop] iteration %d/%d", i, a.maxIterations)

		resp, err := a.provider.Chat(ctx, providerName, msgs, toolDefs, model, map[string]interface{}{"temperature": a.temperature})
		if err != nil {
			return nil, fmt.Errorf("llm call failed: %w", err)
		}

		// No tool calls → we are done
		if len(resp.ToolCalls) == 0 {
			finalContent = resp.Content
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
			result := a.tools.ExecuteForAgent(ctx, a.agentName, tc.Name, tc.Arguments, "", "", nil)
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

			// Create a prompt for summarization
			summaryMsgs := []types.Message{
				{Role: "system", Content: a.summarizationPrompt},
			}
			// Append all messages except the first system prompt
			if len(msgs) > 1 {
				summaryMsgs = append(summaryMsgs, msgs[1:]...)
			}

			summaryResp, err := a.provider.Chat(ctx, providerName, summaryMsgs, nil, model, map[string]interface{}{"temperature": 0.3})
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
	}

	return &ExecutionResult{
		Content:    finalContent + "\n[max iterations reached]",
		Messages:   msgs,
		Iterations: a.maxIterations,
	}, nil
}
