package tools

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/nambui/coding-platform/internal/types"
)

// UpdateMDTool updates markdown files in the .agents/ directory
type UpdateMDTool struct {
	updateFunc func(sessionID, filename, content string) error
}

func NewUpdateMDTool(fn func(sessionID, filename, content string) error) *UpdateMDTool {
	return &UpdateMDTool{updateFunc: fn}
}

func (t *UpdateMDTool) Name() string { return "update_md" }
func (t *UpdateMDTool) Description() string {
	return "Update a markdown file in the .agents/ directory with status or results"
}
func (t *UpdateMDTool) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"filename": map[string]interface{}{"type": "string", "description": "Filename in .agents/ (e.g. 'frontend-status.md')"},
			"content":  map[string]interface{}{"type": "string", "description": "Content to write"},
		},
		"required": []string{"filename", "content"},
	}
}

func (t *UpdateMDTool) Execute(ctx context.Context, args map[string]interface{}) *types.ToolResult {
	filename, ok := args["filename"].(string)
	if !ok {
		return &types.ToolResult{ForLLM: "Error: filename required", IsError: true}
	}
	filename = normalizeMDFilename(filename)
	if filename == "" {
		return &types.ToolResult{ForLLM: "Error: filename required", IsError: true}
	}
	content, ok := args["content"].(string)
	if !ok {
		return &types.ToolResult{ForLLM: "Error: content required", IsError: true}
	}
	sessionID, _ := ctx.Value("session_id").(string)
	if err := t.updateFunc(sessionID, ".agents/"+filename, content); err != nil {
		return &types.ToolResult{ForLLM: fmt.Sprintf("Error updating %s: %v", filename, err), IsError: true}
	}
	return &types.ToolResult{ForLLM: "Successfully updated " + filename}
}

func normalizeMDFilename(raw string) string {
	name := strings.TrimSpace(raw)
	if name == "" {
		return ""
	}
	name = filepath.ToSlash(name)
	name = strings.TrimPrefix(name, "./")
	name = strings.TrimPrefix(name, ".agents/")
	name = filepath.Base(name)
	if name == "." || name == "/" {
		return ""
	}
	return name
}
