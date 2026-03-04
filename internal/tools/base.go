package tools

import (
	"context"

	"github.com/nambui/coding-platform/internal/types"
)

type Tool interface {
	Name() string
	Description() string
	Parameters() map[string]interface{}
	Execute(ctx context.Context, args map[string]interface{}) *types.ToolResult
}

// Tools that need access to agent context (e.g. current working directory, previous tool calls, etc.) can implement this interface. The agent will call SetContext before execution.
type ContextualTool interface {
	Tool
	SetContext(channel, chatID string)
}


type AsyncTool interface {
	Tool
	// SetCallback ensures that a callback function to be called when the async process ends.
	SetCallback(callback AsyncCallback)
}

// ToolAccessController can allow or deny a tool call for a given agent.
// Return allowed=false with a non-empty reason to explain the rejection.
type ToolAccessController interface {
	AllowTool(agentName, toolName string, args map[string]any) (allowed bool, reason string)
}

// ToolExecutionObserver receives tool execution lifecycle events.
type ToolExecutionObserver interface {
	BeforeToolExecution(ctx context.Context, agentName, toolName string, args map[string]any)
	AfterToolExecution(ctx context.Context, agentName, toolName string, args map[string]any, result *types.ToolResult)
}

func ToolSchema(tool Tool) map[string]any {
	return map[string]any{
		"type": "function",
		"function": map[string]any{
			"name":        tool.Name(),
			"description": tool.Description(),
			"parameters":  tool.Parameters(),
		},
	}
}

// AsyncCallback is a function type for async processes to notify completion with results
// This is called by the async tool

// ctx parameter allows the callback to be canceled if the agent is shutting down. The restult parameter contains the tool's exec result
//
//	func (t *MyAsyncTool) Execute(ctx context.Context, args map[string]interface{}) *ToolResult {
//	    /*Start async work in background*/
//	    go func() {
//	        result := doAsyncWork()
//	        if t.callback != nil {
//	            t.callback(ctx, result)
//	        }
//	    }()
//	    return AsyncResult("Async task started")
//	}
type AsyncCallback func(ctx context.Context, result *types.ToolResult)