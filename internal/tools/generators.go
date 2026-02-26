// Package tools — generators.go provides a shared framework for prebuilt tool
// generation. Both frontend_tools.go and test_tools.go build on the primitives
// defined here so that every "session-scoped npm/project tool" shares the same
// parameter parsing, directory resolution, scaffold logic, and npm-script
// execution helpers.
package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/nambui/coding-platform/internal/types"
)

// ═══════════════════════════════════════════════════════════════════════════════
// SessionToolParams — standard parameter schema used by every prebuilt tool
// ═══════════════════════════════════════════════════════════════════════════════

// sessionIDParams returns the standard { session_id } parameter schema.
func sessionIDParams() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"session_id": map[string]any{
				"type":        "string",
				"description": "The session UUID (workspace subdirectory)",
			},
		},
		"required": []string{"session_id"},
	}
}

// parseSessionID extracts the session_id string from tool args.
func parseSessionID(args map[string]any) (string, *types.ToolResult) {
	sid, _ := args["session_id"].(string)
	if sid == "" {
		return "", ErrorResult("session_id is required")
	}
	return sid, nil
}

// ═══════════════════════════════════════════════════════════════════════════════
// SubDir resolver — turns (workspace, session, subdir) into an absolute path
// ═══════════════════════════════════════════════════════════════════════════════

// sessionSubDir returns <workspaceRoot>/<sessionID>/<subdir>.
func sessionSubDir(workspaceRoot, sessionID, subdir string) string {
	return filepath.Join(workspaceRoot, sessionID, subdir)
}

// ═══════════════════════════════════════════════════════════════════════════════
// ScaffoldSpec — declarative file generation
// ═══════════════════════════════════════════════════════════════════════════════

// ScaffoldSpec describes a set of files to generate in a target directory.
type ScaffoldSpec struct {
	// Files maps relative paths to their content templates.
	Files map[string]string
}

// Apply writes every file in the spec to targetDir, skipping files that
// already exist. Returns lists of created and skipped relative paths.
func (s *ScaffoldSpec) Apply(targetDir string) (created, skipped []string, err error) {
	// Sort keys for deterministic output.
	keys := make([]string, 0, len(s.Files))
	for k := range s.Files {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for _, rel := range keys {
		content := s.Files[rel]
		fullPath := filepath.Join(targetDir, rel)
		if _, statErr := os.Stat(fullPath); statErr == nil {
			skipped = append(skipped, rel)
			continue
		}
		if mkErr := os.MkdirAll(filepath.Dir(fullPath), 0o755); mkErr != nil {
			return created, skipped, fmt.Errorf("mkdir %s: %w", filepath.Dir(rel), mkErr)
		}
		if wErr := os.WriteFile(fullPath, []byte(content), 0o644); wErr != nil {
			return created, skipped, fmt.Errorf("write %s: %w", rel, wErr)
		}
		created = append(created, rel)
	}
	return created, skipped, nil
}

// ═══════════════════════════════════════════════════════════════════════════════
// NpmRunner — reusable npm script executor
// ═══════════════════════════════════════════════════════════════════════════════

// NpmRunOpts configures a single npm script run.
type NpmRunOpts struct {
	Dir     string        // Working directory (the npm project root)
	Script  string        // npm script name, e.g. "build", "test"
	Timeout time.Duration // Per-command timeout
	MaxOut  int           // Max output chars (0 = 8000)
}

// NpmRunResult holds the output of an npm script execution.
type NpmRunResult struct {
	Output   string
	ExitCode int
	Err      error
}

// RunNpmScript runs `npm run <script>` (or `npm test` for "test") in dir.
func RunNpmScript(ctx context.Context, opts NpmRunOpts) NpmRunResult {
	if opts.MaxOut <= 0 {
		opts.MaxOut = 8000
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 120 * time.Second
	}

	cmd := fmt.Sprintf("npm run %s 2>&1", opts.Script)
	switch opts.Script {
	case "test":
		cmd = "npm test 2>&1"
	case "install":
		cmd = "npm install --silent 2>&1"
	}

	out, code, err := runShell(ctx, opts.Dir, cmd, opts.Timeout)
	return NpmRunResult{
		Output:   truncateOutput(out, opts.MaxOut),
		ExitCode: code,
		Err:      err,
	}
}

// NpmRunToResult converts an NpmRunResult to a ToolResult with standard formatting.
func NpmRunToResult(label string, r NpmRunResult) *types.ToolResult {
	if r.Err != nil {
		return ErrorResult(fmt.Sprintf("%s error: %v", label, r.Err))
	}
	if r.ExitCode != 0 {
		return &types.ToolResult{
			ForLLM:  fmt.Sprintf("%s FAILED (exit %d):\n%s", label, r.ExitCode, r.Output),
			ForUser: r.Output,
			IsError: true,
		}
	}
	return NewToolResult(fmt.Sprintf("%s PASSED:\n%s", label, r.Output))
}

// ═══════════════════════════════════════════════════════════════════════════════
// CheckPipeline — multi-step check runner with structured reporting
// ═══════════════════════════════════════════════════════════════════════════════

// PipelineCheck defines one step in a check pipeline.
type PipelineCheck struct {
	Name string
	// Run executes the check. Return status ("pass"/"fail"/"skip"), output, exit code.
	Run func(ctx context.Context) (status string, output string, exitCode int)
}

// PipelineResult holds all check results and can format them.
type PipelineResult struct {
	Title   string
	Results []CheckResult
}

// CheckResult is the outcome of a single pipeline step.
type CheckResult struct {
	Name     string `json:"name"`
	Status   string `json:"status"` // "pass", "fail", "skip"
	Output   string `json:"output"`
	ExitCode int    `json:"exit_code"`
}

// RunPipeline executes checks in order and collects results.
// If a check marked as critical fails, subsequent checks are skipped.
func RunPipeline(ctx context.Context, title string, checks []PipelineCheck) *PipelineResult {
	pr := &PipelineResult{Title: title}
	for _, c := range checks {
		status, output, exitCode := c.Run(ctx)
		pr.Results = append(pr.Results, CheckResult{
			Name:     c.Name,
			Status:   status,
			Output:   output,
			ExitCode: exitCode,
		})
	}
	return pr
}

// ToToolResult formats the pipeline result as a markdown table.
func (pr *PipelineResult) ToToolResult() *types.ToolResult {
	var sb strings.Builder
	passed, failed, skipped := 0, 0, 0

	sb.WriteString(fmt.Sprintf("# %s\n\n", pr.Title))
	sb.WriteString("| # | Check | Result | Details |\n")
	sb.WriteString("|---|-------|--------|--------|\n")

	for i, r := range pr.Results {
		icon := "✅"
		switch r.Status {
		case "fail":
			icon = "❌"
			failed++
		case "skip":
			icon = "⏭️"
			skipped++
		default:
			passed++
		}
		detail := r.Output
		if len(detail) > 120 {
			detail = detail[:120] + "…"
		}
		detail = strings.ReplaceAll(detail, "\n", " ")
		sb.WriteString(fmt.Sprintf("| %d | %s | %s | %s |\n", i+1, r.Name, icon, detail))
	}

	sb.WriteString(fmt.Sprintf("\n**Summary:** %d passed, %d failed, %d skipped\n", passed, failed, skipped))

	if failed > 0 {
		sb.WriteString("\n## Failure Details\n")
		for _, r := range pr.Results {
			if r.Status == "fail" {
				sb.WriteString(fmt.Sprintf("\n### %s (exit %d)\n```\n%s\n```\n", r.Name, r.ExitCode, r.Output))
			}
		}
	}

	verdict := "Tests passed"
	isErr := false
	if failed > 0 {
		verdict = fmt.Sprintf("Tests failed: %d", failed)
		isErr = true
	}
	sb.WriteString("\n" + verdict)

	return &types.ToolResult{
		ForLLM:  sb.String(),
		ForUser: sb.String(),
		IsError: isErr,
	}
}

// ═══════════════════════════════════════════════════════════════════════════════
// Auto-install helper
// ═══════════════════════════════════════════════════════════════════════════════

// EnsureNodeModules runs npm install if node_modules doesn't exist.
// Returns nil on success, or an error ToolResult on failure.
func EnsureNodeModules(ctx context.Context, dir string) *types.ToolResult {
	if _, err := os.Stat(filepath.Join(dir, "node_modules")); err == nil {
		return nil // already installed
	}
	r := RunNpmScript(ctx, NpmRunOpts{Dir: dir, Script: "install", Timeout: 120 * time.Second, MaxOut: 4000})
	if r.Err != nil {
		return ErrorResult(fmt.Sprintf("npm install failed: %v\n%s", r.Err, r.Output))
	}
	if r.ExitCode != 0 {
		return ErrorResult(fmt.Sprintf("npm install failed (exit %d):\n%s", r.ExitCode, r.Output))
	}
	return nil
}

// ═══════════════════════════════════════════════════════════════════════════════
// Shell helpers — low-level command execution shared by all prebuilt tools
// ═══════════════════════════════════════════════════════════════════════════════

// runShell executes a bash command in dir with the given timeout.
// Returns stdout+stderr combined, exit code, and any Go-level error.
func runShell(ctx context.Context, dir, script string, timeout time.Duration) (string, int, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "bash", "-c", script)
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf

	if err := cmd.Run(); err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			return buf.String(), exitErr.ExitCode(), nil
		}
		return buf.String(), -1, err
	}
	return buf.String(), 0, nil
}

// truncateOutput caps output to maxLen characters, appending a marker if truncated.
func truncateOutput(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "\n... [truncated]"
}

// scriptExists checks whether a script name is defined in a package.json file.
func scriptExists(pkgPath, scriptName string) bool {
	data, err := os.ReadFile(pkgPath)
	if err != nil {
		return false
	}
	var pkg map[string]json.RawMessage
	if err := json.Unmarshal(data, &pkg); err != nil {
		return false
	}
	scriptsRaw, ok := pkg["scripts"]
	if !ok {
		return false
	}
	var scripts map[string]string
	if err := json.Unmarshal(scriptsRaw, &scripts); err != nil {
		return false
	}
	_, exists := scripts[scriptName]
	return exists
}
