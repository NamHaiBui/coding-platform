package tools

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/nambui/coding-platform/internal/logger"
	"github.com/nambui/coding-platform/internal/types"
)

type ToolRegistry struct {
	tools            map[string]Tool
	accessController ToolAccessController
	observer         ToolExecutionObserver
	mu               sync.RWMutex
}

func NewToolRegistry() *ToolRegistry {
	return &ToolRegistry{
		tools: make(map[string]Tool),
	}
}

func (r *ToolRegistry) Register(tool Tool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.tools[tool.Name()] = tool
}

func (r *ToolRegistry) Get(name string) (Tool, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	tool, ok := r.tools[name]
	return tool, ok
}

// SetAccessController sets a policy used to authorize tool usage per agent.
func (r *ToolRegistry) SetAccessController(controller ToolAccessController) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.accessController = controller
}

// SetObserver sets a lifecycle observer for tool execution.
func (r *ToolRegistry) SetObserver(observer ToolExecutionObserver) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.observer = observer
}

func (r *ToolRegistry) Execute(ctx context.Context, name string, args map[string]any) *types.ToolResult {
	return r.ExecuteWithContext(ctx, name, args, "", "", nil)
}

// ExecuteForAgent applies access policy and emits observer hooks around execution.
func (r *ToolRegistry) ExecuteForAgent(
	ctx context.Context,
	agentName, name string,
	args map[string]any,
	channel, chatID string,
	asyncCallback AsyncCallback,
) *types.ToolResult {
	r.mu.RLock()
	controller := r.accessController
	observer := r.observer
	r.mu.RUnlock()

	if controller != nil {
		allowed, reason := controller.AllowTool(agentName, name, args)
		if !allowed {
			if reason == "" {
				reason = "blocked by tool policy"
			}
			return ErrorResult(fmt.Sprintf("tool %q denied for agent %q: %s", name, agentName, reason))
		}
	}

	if observer != nil {
		observer.BeforeToolExecution(ctx, agentName, name, args)
	}

	result := r.ExecuteWithContext(ctx, name, args, channel, chatID, asyncCallback)

	if observer != nil {
		observer.AfterToolExecution(ctx, agentName, name, args, result)
	}

	return result
}

// ExecuteWithContext executes a tool with channel/chatID context and optional async callback.
// If the tool implements AsyncTool and a non-nil callback is provided,
// the callback will be set on the tool before execution.
func (r *ToolRegistry) ExecuteWithContext(
	ctx context.Context,
	name string,
	args map[string]any,
	channel, chatID string,
	asyncCallback AsyncCallback,
) *types.ToolResult {
	logger.InfoCF("tool", "Tool execution started",
		map[string]any{
			"tool": name,
			"args": args,
		})

	tool, ok := r.Get(name)
	if !ok {
		logger.ErrorCF("tool", "Tool not found",
			map[string]any{
				"tool": name,
			})
		return WithError(ErrorResult(fmt.Sprintf("tool %q not found", name)), fmt.Errorf("tool not found"))
	}

	// If tool implements ContextualTool, set context
	if contextualTool, ok := tool.(ContextualTool); ok && channel != "" && chatID != "" {
		contextualTool.SetContext(channel, chatID)
	}

	// If tool implements AsyncTool and callback is provided, set callback
	if asyncTool, ok := tool.(AsyncTool); ok && asyncCallback != nil {
		asyncTool.SetCallback(asyncCallback)
		logger.DebugCF("tool", "Async callback injected",
			map[string]any{
				"tool": name,
			})
	}

	start := time.Now()
	result := tool.Execute(ctx, args)
	duration := time.Since(start)

	// Log based on result type
	if result.IsError {
		logger.ErrorCF("tool", "Tool execution failed",
			map[string]any{
				"tool":     name,
				"duration": duration.Milliseconds(),
				"error":    result.ForLLM,
			})
	} else if result.Async {
		logger.InfoCF("tool", "Tool started (async)",
			map[string]any{
				"tool":     name,
				"duration": duration.Milliseconds(),
			})
	} else {
		logger.InfoCF("tool", "Tool execution completed",
			map[string]any{
				"tool":          name,
				"duration_ms":   duration.Milliseconds(),
				"result_length": len(result.ForLLM),
			})
	}

	return result
}

func (r *ToolRegistry) GetDefinitions() []map[string]any {
	r.mu.RLock()
	defer r.mu.RUnlock()

	definitions := make([]map[string]any, 0, len(r.tools))
	for _, tool := range r.tools {
		definitions = append(definitions, ToolSchema(tool))
	}
	return definitions
}

// List returns a list of all registered tool names.
func (r *ToolRegistry) List() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()

	names := make([]string, 0, len(r.tools))
	for name := range r.tools {
		names = append(names, name)
	}
	return names
}

// Count returns the number of registered tools.
func (r *ToolRegistry) Count() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.tools)
}

// GetSummaries returns human-readable summaries of all registered tools.
// Returns a slice of "name - description" strings.
func (r *ToolRegistry) GetSummaries() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()

	summaries := make([]string, 0, len(r.tools))
	for _, tool := range r.tools {
		summaries = append(summaries, fmt.Sprintf("- `%s` - %s", tool.Name(), tool.Description()))
	}
	return summaries
}

// ToProviderDefs returns the tool definitions for the LLM provider.
func (r *ToolRegistry) ToProviderDefs() []types.ToolDefinition {
	r.mu.RLock()
	defer r.mu.RUnlock()

	defs := make([]types.ToolDefinition, 0, len(r.tools))
	for _, tool := range r.tools {
		defs = append(defs, types.ToolDefinition{
			Type: "function",
			Function: types.FunctionDefinition{
				Name:        tool.Name(),
				Description: tool.Description(),
				Parameters:  tool.Parameters(),
			},
		})
	}
	return defs
}

// ToProviderDefsForAgent returns tool definitions filtered by access policy for one agent.
func (r *ToolRegistry) ToProviderDefsForAgent(agentName string) []types.ToolDefinition {
	r.mu.RLock()
	controller := r.accessController
	r.mu.RUnlock()

	if controller == nil {
		return r.ToProviderDefs()
	}

	r.mu.RLock()
	defer r.mu.RUnlock()

	defs := make([]types.ToolDefinition, 0, len(r.tools))
	for _, tool := range r.tools {
		allowed, _ := controller.AllowTool(agentName, tool.Name(), nil)
		if !allowed {
			continue
		}
		defs = append(defs, types.ToolDefinition{
			Type: "function",
			Function: types.FunctionDefinition{
				Name:        tool.Name(),
				Description: tool.Description(),
				Parameters:  tool.Parameters(),
			},
		})
	}
	return defs
}
