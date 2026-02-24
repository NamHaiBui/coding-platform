package tools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nambui/coding-platform/internal/types"
)

// EditFileTool performs a search-and-replace edit on a file.
type EditFileTool struct {
	workspaceRoot string
}

func NewEditFileTool(workspaceRoot string) *EditFileTool {
	return &EditFileTool{workspaceRoot: workspaceRoot}
}

func (t *EditFileTool) Name() string { return "edit_file" }
func (t *EditFileTool) Description() string {
	return "Edit a file by replacing an exact string with a new string. Provide enough context in old_string to uniquely identify the location."
}
func (t *EditFileTool) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"path": map[string]interface{}{
				"type":        "string",
				"description": "Path to the file to edit (relative to workspace or absolute)",
			},
			"old_string": map[string]interface{}{
				"type":        "string",
				"description": "The exact text to find and replace. Must match exactly including whitespace.",
			},
			"new_string": map[string]interface{}{
				"type":        "string",
				"description": "The replacement text.",
			},
		},
		"required": []string{"path", "old_string", "new_string"},
	}
}

func (t *EditFileTool) Execute(_ context.Context, args map[string]interface{}) *types.ToolResult {
	pathArg, ok := args["path"].(string)
	if !ok {
		return ErrorResult("path parameter is required")
	}
	oldStr, ok := args["old_string"].(string)
	if !ok {
		return ErrorResult("old_string parameter is required")
	}
	newStr, _ := args["new_string"].(string) // new_string can be empty (deletion)

	// Resolve path
	fullPath := pathArg
	if !filepath.IsAbs(pathArg) {
		fullPath = filepath.Join(t.workspaceRoot, pathArg)
	}

	// Read file
	data, err := os.ReadFile(fullPath)
	if err != nil {
		return ErrorResult(fmt.Sprintf("Failed to read file: %v", err))
	}

	content := string(data)

	// Count occurrences
	count := strings.Count(content, oldStr)
	if count == 0 {
		// Try to give a helpful message
		return ErrorResult(fmt.Sprintf("old_string not found in %s. Make sure the text matches exactly including whitespace and newlines.", pathArg))
	}
	if count > 1 {
		return ErrorResult(fmt.Sprintf("old_string found %d times in %s. Include more surrounding context to make the match unique.", count, pathArg))
	}

	// Perform replacement
	newContent := strings.Replace(content, oldStr, newStr, 1)

	// Write back
	if err := os.WriteFile(fullPath, []byte(newContent), 0644); err != nil {
		return ErrorResult(fmt.Sprintf("Failed to write file: %v", err))
	}

	return NewToolResult(fmt.Sprintf("Successfully edited %s", pathArg))
}
