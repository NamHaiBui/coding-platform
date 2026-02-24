package tools

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/nambui/coding-platform/internal/types"
)

// GrepTool searches file contents using a regex pattern.
type GrepTool struct {
	workspaceRoot string
}

func NewGrepTool(workspaceRoot string) *GrepTool {
	return &GrepTool{workspaceRoot: workspaceRoot}
}

func (t *GrepTool) Name() string { return "grep" }
func (t *GrepTool) Description() string {
	return "Search file contents for a regex pattern. Returns matching lines with file paths and line numbers."
}
func (t *GrepTool) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"pattern": map[string]interface{}{
				"type":        "string",
				"description": "Regular expression pattern to search for",
			},
			"path": map[string]interface{}{
				"type":        "string",
				"description": "Directory or file to search in (relative to workspace, defaults to '.')",
			},
			"include": map[string]interface{}{
				"type":        "string",
				"description": "File glob pattern to filter files (e.g. '*.go', '*.ts')",
			},
		},
		"required": []string{"pattern"},
	}
}

func (t *GrepTool) Execute(_ context.Context, args map[string]interface{}) *types.ToolResult {
	pattern, ok := args["pattern"].(string)
	if !ok {
		return ErrorResult("pattern parameter is required")
	}

	searchPath := "."
	if p, ok := args["path"].(string); ok && p != "" {
		searchPath = p
	}

	includeGlob := ""
	if inc, ok := args["include"].(string); ok {
		includeGlob = inc
	}

	re, err := regexp.Compile(pattern)
	if err != nil {
		return ErrorResult(fmt.Sprintf("Invalid regex pattern: %v", err))
	}

	fullPath := searchPath
	if !filepath.IsAbs(searchPath) {
		fullPath = filepath.Join(t.workspaceRoot, searchPath)
	}

	var results []string
	maxResults := 100

	err = filepath.WalkDir(fullPath, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil // Skip files we can't access
		}
		if d.IsDir() {
			// Skip hidden dirs and common non-code dirs
			name := d.Name()
			if strings.HasPrefix(name, ".") || name == "node_modules" || name == "vendor" || name == "__pycache__" {
				return filepath.SkipDir
			}
			return nil
		}
		if len(results) >= maxResults {
			return filepath.SkipAll
		}

		// Apply include glob
		if includeGlob != "" {
			matched, _ := filepath.Match(includeGlob, d.Name())
			if !matched {
				return nil
			}
		}

		// Skip binary files (simple heuristic: check extension)
		ext := strings.ToLower(filepath.Ext(d.Name()))
		binaryExts := map[string]bool{
			".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".ico": true,
			".woff": true, ".woff2": true, ".ttf": true, ".eot": true,
			".zip": true, ".tar": true, ".gz": true, ".bz2": true,
			".exe": true, ".dll": true, ".so": true, ".dylib": true,
			".pdf": true, ".mp3": true, ".mp4": true, ".webm": true,
		}
		if binaryExts[ext] {
			return nil
		}

		// Read and search file
		f, err := os.Open(path)
		if err != nil {
			return nil
		}
		defer f.Close()

		relPath, _ := filepath.Rel(t.workspaceRoot, path)

		scanner := bufio.NewScanner(f)
		lineNum := 0
		for scanner.Scan() {
			lineNum++
			line := scanner.Text()
			if re.MatchString(line) {
				results = append(results, fmt.Sprintf("%s:%d: %s", relPath, lineNum, line))
				if len(results) >= maxResults {
					break
				}
			}
		}
		return nil
	})

	if err != nil {
		return ErrorResult(fmt.Sprintf("Search failed: %v", err))
	}

	if len(results) == 0 {
		return NewToolResult(fmt.Sprintf("No matches found for pattern %q", pattern))
	}

	output := strings.Join(results, "\n")
	if len(results) >= maxResults {
		output += fmt.Sprintf("\n... (results truncated at %d matches)", maxResults)
	}

	return NewToolResult(output)
}
