package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/nambui/coding-platform/internal/types"
)

// ─── Error Stack ─────────────────────────────────────────────────────────────

var stackFrameRe = regexp.MustCompile(
	`(?m)([\w./\\-]+):(\d+)(?::(\d+))?\s*[:\-]?\s*(.*)$`,
)

type extractedFrame struct {
	File    string `json:"file"`
	Line    int    `json:"line"`
	Column  int    `json:"column,omitempty"`
	Message string `json:"message,omitempty"`
}

// ErrorStackTool extracts structured error frames from raw error/stack-trace text.
// It returns a JSON payload with the primary location, frame count, and parsed frames.
type ErrorStackTool struct{}

func NewErrorStackTool() *ErrorStackTool { return &ErrorStackTool{} }

func (t *ErrorStackTool) Name() string { return "error_stack" }
func (t *ErrorStackTool) Description() string {
	return "Parse raw error text into a structured error stack with file, line, column, and message."
}

func (t *ErrorStackTool) Parameters() map[string]interface{} {
	return map[string]interface{}{
		"type": "object",
		"properties": map[string]interface{}{
			"error": map[string]interface{}{
				"type":        "string",
				"description": "Raw error or stack trace text",
			},
		},
		"required": []string{"error"},
	}
}

func (t *ErrorStackTool) Execute(_ context.Context, args map[string]interface{}) *types.ToolResult {
	raw := strings.TrimSpace(stringArg(args, "error"))
	if raw == "" {
		return ErrorResult("error parameter is required")
	}

	frames := extractFrames(raw)
	primary := primaryLocation(frames)

	payload := map[string]interface{}{
		"primary_location": primary,
		"frame_count":      len(frames),
		"frames":           frames,
		"raw":              raw,
	}
	b, _ := json.MarshalIndent(payload, "", "  ")

	return &types.ToolResult{
		ForLLM: string(b),
		Metadata: map[string]interface{}{
			"primary_location": primary,
			"frames":           frames,
		},
	}
}

// ─── Helpers ─────────────────────────────────────────────────────────────────

// stringArg returns the string value for key, or "" if missing.
func stringArg(args map[string]interface{}, key string) string {
	v, _ := args[key].(string)
	return v
}

// extractFrames parses file:line[:col] patterns from raw error text.
func extractFrames(raw string) []extractedFrame {
	matches := stackFrameRe.FindAllStringSubmatch(raw, -1)
	frames := make([]extractedFrame, 0, len(matches))
	for _, m := range matches {
		if len(m) < 5 {
			continue
		}
		frames = append(frames, extractedFrame{
			File:    normaliseSlash(m[1]),
			Line:    parseIntOrZero(m[2]),
			Column:  parseIntOrZero(m[3]),
			Message: strings.TrimSpace(m[4]),
		})
	}
	return frames
}

// primaryLocation returns a concise "file:line[:col]" string for the first frame.
func primaryLocation(frames []extractedFrame) string {
	if len(frames) == 0 {
		return ""
	}
	f := frames[0]
	if f.Column > 0 {
		return fmt.Sprintf("%s:%d:%d", f.File, f.Line, f.Column)
	}
	return fmt.Sprintf("%s:%d", f.File, f.Line)
}

// parseIntOrZero parses a decimal integer or returns 0 on failure.
func parseIntOrZero(v string) int {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	var n int
	fmt.Sscanf(v, "%d", &n)
	return n
}

// normaliseSlash converts backslashes to forward slashes for consistent paths.
func normaliseSlash(p string) string {
	return strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
}
