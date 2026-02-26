package types

import (
	"context"
	"time"
)

// LLMProvider defines the interface for all LLM providers
type LLMProvider interface {
	Chat(ctx context.Context, messages []Message, tools []ToolDefinition, model string, options map[string]interface{}) (*LLMResponse, error)
	ChatStream(ctx context.Context, messages []Message, tools []ToolDefinition, model string, options map[string]interface{}) (<-chan StreamDelta, error)
	GetDefaultModel() string
}

// StreamDelta represents an incremental chunk from a streaming LLM response.
type StreamDelta struct {
	Content   string     // Text delta (may be empty if this chunk is a tool call)
	ToolCalls []ToolCall // Incremental tool call deltas
	Usage     *UsageInfo // Final usage info (only on last chunk)
	Done      bool       // True when the stream is finished
	Err       error      // Non-nil if the stream encountered an error
}

// ContentPart represents one part of a multimodal message content array.
type ContentPart struct {
	Type     string    `json:"type"`                // "text" or "image_url"
	Text     string    `json:"text,omitempty"`      // For type "text"
	ImageURL *ImageURL `json:"image_url,omitempty"` // For type "image_url"
}

// ImageURL holds a URL (or base64 data URI) for an image content part.
type ImageURL struct {
	URL    string `json:"url"`
	Detail string `json:"detail,omitempty"` // "low", "high", or "auto"
}

// Message represents a message in the conversation
type Message struct {
	Role         string        `json:"role"` // user, assistant, system, tool
	Content      string        `json:"content"`
	ContentParts []ContentPart `json:"content_parts,omitempty"` // Multimodal content (overrides Content when non-empty)
	ToolCalls    []ToolCall    `json:"tool_calls,omitempty"`
	ToolCallID   string        `json:"tool_call_id,omitempty"`
}

// ToolCall represents a tool invocation request from the LLM
type ToolCall struct {
	ID        string                 `json:"id"`
	Type      string                 `json:"type"` // function
	Name      string                 `json:"name"`
	Arguments map[string]interface{} `json:"arguments"`
}

// ToolDefinition defines a tool that can be used by the LLM
type ToolDefinition struct {
	Type     string             `json:"type"` // function
	Function FunctionDefinition `json:"function"`
}

// FunctionDefinition defines a function tool
type FunctionDefinition struct {
	Name        string                 `json:"name"`
	Description string                 `json:"description"`
	Parameters  map[string]interface{} `json:"parameters"`
}

// LLMResponse represents the response from an LLM
type LLMResponse struct {
	Content      string     `json:"content"`
	ToolCalls    []ToolCall `json:"tool_calls,omitempty"`
	FinishReason string     `json:"finish_reason"` // stop, tool_calls, length
	Usage        *UsageInfo `json:"usage,omitempty"`
}

// UsageInfo tracks token usage and costs
type UsageInfo struct {
	PromptTokens     int     `json:"prompt_tokens"`
	CompletionTokens int     `json:"completion_tokens"`
	TotalTokens      int     `json:"total_tokens"`
	CostUSD          float64 `json:"cost_usd,omitempty"`
}

// Tool defines the interface for agent tools
type Tool interface {
	Name() string
	Description() string
	Parameters() map[string]interface{}
	Execute(ctx context.Context, args map[string]interface{}) *ToolResult
}

// ToolResult represents the result of a tool execution
type ToolResult struct {
	ForLLM   string                 `json:"for_llm"`  // Content for LLM context
	ForUser  string                 `json:"for_user"` // Content to display to user
	Silent   bool                   `json:"silent"`   // If true, don't send ForUser to user
	IsError  bool                   `json:"is_error"`
	Async    bool                   `json:"async"` // If true, tool runs in background
	Metadata map[string]interface{} `json:"metadata,omitempty"`
}

// Session represents an agent session
type Session struct {
	ID        string    `json:"id"`
	UserID    string    `json:"user_id"`
	Messages  []Message `json:"messages"`
	Summary   string    `json:"summary,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// MemoryLevel represents the tier of memory in the hierarchy
type MemoryLevel string

const (
	MemoryLevelUser    MemoryLevel = "user"
	MemoryLevelProject MemoryLevel = "project"
	MemoryLevelAgent   MemoryLevel = "agent"
)

// MemoryNode represents a node in the hierarchical memory system
type MemoryNode struct {
	Level          MemoryLevel   `json:"level"`
	Summary        string        `json:"summary"`             // The condensed memory
	RecentActivity []Message     `json:"recent_activity"`     // Unsummarized recent messages
	TokenCount     int           `json:"token_count"`         // Current token count of RecentActivity
	TokenThreshold int           `json:"token_threshold"`     // When to trigger summarization
	PromptTemplate string        `json:"prompt_template"`     // The specific prompt for this level
	SubNodes       []*MemoryNode `json:"sub_nodes,omitempty"` // Child memories (e.g., Project has Agent nodes)
}

// GraphNode represents a node in the dependency knowledge graph.
type GraphNode struct {
	ID       string                 `json:"id"`
	Type     string                 `json:"type"` // file, module, package, service, tool
	Path     string                 `json:"path,omitempty"`
	Label    string                 `json:"label,omitempty"`
	Metadata map[string]interface{} `json:"metadata,omitempty"`
}

// GraphEdge represents a directed relationship between graph nodes.
type GraphEdge struct {
	From     string                 `json:"from"`
	To       string                 `json:"to"`
	Type     string                 `json:"type"` // imports, reads, writes, calls, depends_on
	Metadata map[string]interface{} `json:"metadata,omitempty"`
}

// DependencyGraph stores nodes/edges discovered across a workspace.
type DependencyGraph struct {
	WorkspacePath string      `json:"workspace_path"`
	UpdatedAt     time.Time   `json:"updated_at"`
	Nodes         []GraphNode `json:"nodes"`
	Edges         []GraphEdge `json:"edges"`
}

// DependencyGraphEvent represents an incremental graph mutation emitted by agents/tools.
type DependencyGraphEvent struct {
	SessionID string                 `json:"session_id,omitempty"`
	AgentID   string                 `json:"agent_id,omitempty"`
	ToolName  string                 `json:"tool_name,omitempty"`
	Action    string                 `json:"action"` // upsert_node, upsert_edge, snapshot
	Node      *GraphNode             `json:"node,omitempty"`
	Edge      *GraphEdge             `json:"edge,omitempty"`
	Graph     *DependencyGraph       `json:"graph,omitempty"`
	Metadata  map[string]interface{} `json:"metadata,omitempty"`
	Timestamp time.Time              `json:"timestamp"`
}

// AgentStatus represents the current status of an agent
type AgentStatus string

const (
	AgentStatusIdle       AgentStatus = "idle"
	AgentStatusProcessing AgentStatus = "processing"
	AgentStatusWaiting    AgentStatus = "waiting"
	AgentStatusError      AgentStatus = "error"
)

// TaskStatus represents Kanban task status
type TaskStatus string

const (
	TaskStatusBacklog  TaskStatus = "backlog"
	TaskStatusFrontend TaskStatus = "frontend"
	TaskStatusContract TaskStatus = "contract"
	TaskStatusBackend  TaskStatus = "backend"
	TaskStatusTesting  TaskStatus = "testing"
	TaskStatusReview   TaskStatus = "review"
	TaskStatusDone     TaskStatus = "done"
	TaskStatusFailed   TaskStatus = "failed"
)

// Task represents a Kanban task
type Task struct {
	ID          string                 `json:"id"`
	SessionID   string                 `json:"session_id"`
	Title       string                 `json:"title"`
	Description string                 `json:"description"`
	Status      TaskStatus             `json:"status"`
	AgentID     string                 `json:"agent_id,omitempty"`
	Metadata    map[string]interface{} `json:"metadata,omitempty"`
	CreatedAt   time.Time              `json:"created_at"`
	UpdatedAt   time.Time              `json:"updated_at"`
}
