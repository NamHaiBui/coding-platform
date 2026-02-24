package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/nambui/coding-platform/internal/logger"
	"github.com/nambui/coding-platform/internal/types"
)

// PermissionFunc is called before executing a tool that requires user approval.
// It receives the tool name, arguments, and should return true if approved.
type PermissionFunc func(toolName string, args map[string]interface{}) bool

// OutputFunc is called to print text to the terminal.
type OutputFunc func(text string)

// StreamLoopConfig configures the streaming tool execution loop.
type StreamLoopConfig struct {
	Provider      types.LLMProvider
	Model         string
	Tools         *ToolRegistry
	MaxIterations int
	LLMOptions    map[string]any

	// AutoApproveReads auto-approves read-only tools (read_file, list_dir, grep)
	AutoApproveReads bool
	// AutoApproveAll auto-approves all tools (no permission prompts)
	AutoApproveAll bool
	// PermissionFn is called for tools that need user approval
	PermissionFn PermissionFunc
	// OnText is called for each streamed text delta
	OnText OutputFunc
	// OnToolStart is called when a tool execution begins
	OnToolStart func(toolName string, args map[string]interface{})
	// OnToolEnd is called when a tool execution completes
	OnToolEnd func(toolName string, result *types.ToolResult)
}

// StreamLoopResult contains the result of running the streaming tool loop.
type StreamLoopResult struct {
	Content    string
	Iterations int
	Usage      *types.UsageInfo
}

// ReadOnlyTools are tools that don't modify anything and can be auto-approved.
var ReadOnlyTools = map[string]bool{
	"read_file": true,
	"list_dir":  true,
	"grep":      true,
}

// RunStreamLoop executes an LLM + tool call loop with streaming output.
func RunStreamLoop(
	ctx context.Context,
	config StreamLoopConfig,
	messages []types.Message,
) (*StreamLoopResult, error) {
	iteration := 0
	var finalContent string
	var totalUsage types.UsageInfo

	if config.MaxIterations == 0 {
		config.MaxIterations = 30
	}

	for iteration < config.MaxIterations {
		iteration++

		logger.DebugCF("streamloop", "Streaming LLM iteration",
			map[string]any{
				"iteration": iteration,
				"max":       config.MaxIterations,
			})

		// Build tool definitions
		var providerToolDefs []types.ToolDefinition
		if config.Tools != nil {
			providerToolDefs = config.Tools.ToProviderDefs()
		}

		llmOpts := config.LLMOptions
		if llmOpts == nil {
			llmOpts = map[string]any{}
		}

		// Try streaming first, fall back to non-streaming
		streamCh, err := config.Provider.ChatStream(ctx, messages, providerToolDefs, config.Model, llmOpts)
		if err != nil {
			// Fallback to non-streaming
			logger.WarnCF("streamloop", "Streaming failed, falling back to non-streaming",
				map[string]any{"error": err.Error()})
			return runNonStreamingFallback(ctx, config, messages, iteration)
		}

		// Consume the stream
		var contentBuilder strings.Builder
		var toolCalls []types.ToolCall
		var chunkUsage *types.UsageInfo

		for delta := range streamCh {
			if delta.Err != nil {
				return nil, fmt.Errorf("stream error: %w", delta.Err)
			}
			if delta.Content != "" {
				contentBuilder.WriteString(delta.Content)
				if config.OnText != nil {
					config.OnText(delta.Content)
				}
			}
			if delta.Done {
				toolCalls = delta.ToolCalls
				chunkUsage = delta.Usage
			}
		}

		// Accumulate usage
		if chunkUsage != nil {
			totalUsage.PromptTokens += chunkUsage.PromptTokens
			totalUsage.CompletionTokens += chunkUsage.CompletionTokens
			totalUsage.TotalTokens += chunkUsage.TotalTokens
		}

		responseContent := contentBuilder.String()

		// If no tool calls, we're done
		if len(toolCalls) == 0 {
			finalContent = responseContent
			break
		}

		// Build assistant message with tool calls
		assistantMsg := types.Message{
			Role:      "assistant",
			Content:   responseContent,
			ToolCalls: toolCalls,
		}
		messages = append(messages, assistantMsg)

		// Execute tool calls
		for _, tc := range toolCalls {
			argsJSON, _ := json.Marshal(tc.Arguments)
			argsStr := string(argsJSON)
			argsPreview := argsStr
			if len(argsStr) > 200 {
				argsPreview = argsStr[:197] + "..."
			}

			logger.InfoCF("streamloop", fmt.Sprintf("Tool call: %s(%s)", tc.Name, argsPreview),
				map[string]any{
					"tool":      tc.Name,
					"iteration": iteration,
				})

			// Permission check
			if !config.AutoApproveAll {
				needsApproval := !ReadOnlyTools[tc.Name] || !config.AutoApproveReads
				if needsApproval && config.PermissionFn != nil {
					if !config.PermissionFn(tc.Name, tc.Arguments) {
						toolResultMsg := types.Message{
							Role:       "tool",
							Content:    "User denied permission to execute this tool.",
							ToolCallID: tc.ID,
						}
						messages = append(messages, toolResultMsg)
						continue
					}
				}
			}

			if config.OnToolStart != nil {
				config.OnToolStart(tc.Name, tc.Arguments)
			}

			// Execute tool
			var toolResult *types.ToolResult
			if config.Tools != nil {
				toolResult = config.Tools.Execute(ctx, tc.Name, tc.Arguments)
			} else {
				toolResult = ErrorResult("No tools available")
			}

			if config.OnToolEnd != nil {
				config.OnToolEnd(tc.Name, toolResult)
			}

			contentForLLM := toolResult.ForLLM
			if contentForLLM == "" && toolResult.Metadata != nil && toolResult.Metadata["error"] != nil {
				contentForLLM = fmt.Sprintf("%v", toolResult.Metadata["error"])
			}

			toolResultMsg := types.Message{
				Role:       "tool",
				Content:    contentForLLM,
				ToolCallID: tc.ID,
			}
			messages = append(messages, toolResultMsg)
		}
	}

	return &StreamLoopResult{
		Content:    finalContent,
		Iterations: iteration,
		Usage:      &totalUsage,
	}, nil
}

// runNonStreamingFallback handles providers that don't support streaming.
func runNonStreamingFallback(
	ctx context.Context,
	config StreamLoopConfig,
	messages []types.Message,
	startIteration int,
) (*StreamLoopResult, error) {
	iteration := startIteration
	var finalContent string
	var totalUsage types.UsageInfo

	for iteration <= config.MaxIterations {
		var providerToolDefs []types.ToolDefinition
		if config.Tools != nil {
			providerToolDefs = config.Tools.ToProviderDefs()
		}

		llmOpts := config.LLMOptions
		if llmOpts == nil {
			llmOpts = map[string]any{}
		}

		response, err := config.Provider.Chat(ctx, messages, providerToolDefs, config.Model, llmOpts)
		if err != nil {
			return nil, fmt.Errorf("LLM call failed: %w", err)
		}

		if response.Usage != nil {
			totalUsage.PromptTokens += response.Usage.PromptTokens
			totalUsage.CompletionTokens += response.Usage.CompletionTokens
			totalUsage.TotalTokens += response.Usage.TotalTokens
		}

		if response.Content != "" && config.OnText != nil {
			config.OnText(response.Content)
		}

		if len(response.ToolCalls) == 0 {
			finalContent = response.Content
			break
		}

		assistantMsg := types.Message{
			Role:      "assistant",
			Content:   response.Content,
			ToolCalls: response.ToolCalls,
		}
		messages = append(messages, assistantMsg)

		for _, tc := range response.ToolCalls {
			if !config.AutoApproveAll {
				needsApproval := !ReadOnlyTools[tc.Name] || !config.AutoApproveReads
				if needsApproval && config.PermissionFn != nil {
					if !config.PermissionFn(tc.Name, tc.Arguments) {
						toolResultMsg := types.Message{
							Role:       "tool",
							Content:    "User denied permission to execute this tool.",
							ToolCallID: tc.ID,
						}
						messages = append(messages, toolResultMsg)
						continue
					}
				}
			}

			if config.OnToolStart != nil {
				config.OnToolStart(tc.Name, tc.Arguments)
			}

			var toolResult *types.ToolResult
			if config.Tools != nil {
				toolResult = config.Tools.Execute(ctx, tc.Name, tc.Arguments)
			} else {
				toolResult = ErrorResult("No tools available")
			}

			if config.OnToolEnd != nil {
				config.OnToolEnd(tc.Name, toolResult)
			}

			contentForLLM := toolResult.ForLLM
			if contentForLLM == "" && toolResult.Metadata != nil && toolResult.Metadata["error"] != nil {
				contentForLLM = fmt.Sprintf("%v", toolResult.Metadata["error"])
			}

			toolResultMsg := types.Message{
				Role:       "tool",
				Content:    contentForLLM,
				ToolCallID: tc.ID,
			}
			messages = append(messages, toolResultMsg)
		}

		iteration++
	}

	return &StreamLoopResult{
		Content:    finalContent,
		Iterations: iteration,
		Usage:      &totalUsage,
	}, nil
}
