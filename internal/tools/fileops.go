package tools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/nambui/coding-platform/internal/types"
)

// ReadFileTool reads file contents
type ReadFileTool struct {
	workspaceRoot string
}

func NewReadFileTool(workspaceRoot string) *ReadFileTool {
	return &ReadFileTool{workspaceRoot: workspaceRoot}
}

func (t *ReadFileTool) Name() string        { return "read_file" }
func (t *ReadFileTool) Description() string { return "Read the contents of a file from the workspace" }
func (t *ReadFileTool) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"path": map[string]interface{}{
				"type":        "string",
				"description": "Relative path to the file within the workspace",
			},
		},
		"required": []string{"path"},
	}
}

func (t *ReadFileTool) Execute(_ context.Context, args map[string]interface{}) *types.ToolResult {
	pathArg, ok := args["path"].(string)
	if !ok {
		return &types.ToolResult{ForLLM: "Error: path parameter is required", IsError: true}
	}
	fullPath := filepath.Join(t.workspaceRoot, pathArg)
	data, err := os.ReadFile(fullPath)
	if err != nil {
		return &types.ToolResult{ForLLM: fmt.Sprintf("Error reading file: %v", err), IsError: true}
	}
	return &types.ToolResult{ForLLM: fmt.Sprintf("File content:\n```\n%s\n```", string(data))}
}

// WriteFileTool writes content to a file
type WriteFileTool struct {
	workspaceRoot string
}

func NewWriteFileTool(workspaceRoot string) *WriteFileTool {
	return &WriteFileTool{workspaceRoot: workspaceRoot}
}

func (t *WriteFileTool) Name() string        { return "write_file" }
func (t *WriteFileTool) Description() string { return "Write content to a file in the workspace" }
func (t *WriteFileTool) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"path":    map[string]interface{}{"type": "string", "description": "Relative path to the file within the workspace"},
			"content": map[string]interface{}{"type": "string", "description": "Content to write to the file"},
		},
		"required": []string{"path", "content"},
	}
}

func (t *WriteFileTool) Execute(_ context.Context, args map[string]interface{}) *types.ToolResult {
	pathArg, ok := args["path"].(string)
	if !ok {
		return &types.ToolResult{ForLLM: "Error: path parameter is required", IsError: true}
	}
	content, ok := args["content"].(string)
	if !ok {
		return &types.ToolResult{ForLLM: "Error: content parameter is required", IsError: true}
	}
	fullPath := filepath.Join(t.workspaceRoot, pathArg)
	if err := os.MkdirAll(filepath.Dir(fullPath), 0755); err != nil {
		return &types.ToolResult{ForLLM: fmt.Sprintf("Error creating directory: %v", err), IsError: true}
	}
	if err := os.WriteFile(fullPath, []byte(content), 0644); err != nil {
		return &types.ToolResult{ForLLM: fmt.Sprintf("Error writing file: %v", err), IsError: true}
	}
	return &types.ToolResult{ForLLM: fmt.Sprintf("Successfully wrote to %s", pathArg)}
}

// ListDirTool lists directory contents
type ListDirTool struct {
	workspaceRoot string
}

func NewListDirTool(workspaceRoot string) *ListDirTool {
	return &ListDirTool{workspaceRoot: workspaceRoot}
}

func (t *ListDirTool) Name() string        { return "list_dir" }
func (t *ListDirTool) Description() string { return "List contents of a directory in the workspace" }
func (t *ListDirTool) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"path": map[string]interface{}{
				"type":        "string",
				"description": "Relative path to the directory within the workspace (use '.' for root)",
			},
		},
		"required": []string{"path"},
	}
}

func (t *ListDirTool) Execute(_ context.Context, args map[string]interface{}) *types.ToolResult {
	pathArg, ok := args["path"].(string)
	if !ok {
		return &types.ToolResult{ForLLM: "Error: path parameter is required", IsError: true}
	}
	fullPath := filepath.Join(t.workspaceRoot, pathArg)
	entries, err := os.ReadDir(fullPath)
	if err != nil {
		return &types.ToolResult{ForLLM: fmt.Sprintf("Error reading directory: %v", err), IsError: true}
	}
	var result string
	for _, entry := range entries {
		if entry.IsDir() {
			result += fmt.Sprintf("%s/\n", entry.Name())
		} else {
			result += fmt.Sprintf("%s\n", entry.Name())
		}
	}
	return &types.ToolResult{ForLLM: fmt.Sprintf("Directory contents of %s:\n%s", pathArg, result)}
}

// validatePath ensures that the requested path is within the workspace root.
func validatePath(requestedPath, workspaceRoot string, mustBeDir bool) (string, error) {
	if !filepath.IsAbs(requestedPath) {
		requestedPath = filepath.Join(workspaceRoot, requestedPath)
	}
	cleanPath := filepath.Clean(requestedPath)
	if !filepath.HasPrefix(cleanPath, filepath.Clean(workspaceRoot)) {
		return "", fmt.Errorf("path %s is outside workspace %s", requestedPath, workspaceRoot)
	}
	if mustBeDir {
		info, err := os.Stat(cleanPath)
		if err != nil {
			return "", err
		}
		if !info.IsDir() {
			return "", fmt.Errorf("path %s is not a directory", cleanPath)
		}
	}
	return cleanPath, nil
}
