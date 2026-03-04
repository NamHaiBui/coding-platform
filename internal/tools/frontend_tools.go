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

//====utils
func parseSessionID(args map[string]any) (string, *types.ToolResult) {
	sid, _ := args["session_id"].(string)
	if sid == "" {
		return "", ErrorResult("session_id is required")
	}
	return sid, nil
}
func sessionSubDir(workspaceRoot, sessionID, subdir string) string {
	return filepath.Join(workspaceRoot, sessionID, subdir)
}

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

//====tools
const (
	frontendDirectoryName            = "frontend"
	packageJsonFileName              = "package.json"
	nextJsVersion                    = "14.2.21"
	
	installScriptTimeout             = 120 * time.Second
	lintScriptTimeout                = 90 * time.Second
	buildScriptTimeout               = 180 * time.Second
	testScriptTimeout                = 120 * time.Second
	devServerCheckTimeout            = 30 * time.Second
	
	devServerDefaultPort             = 4173
	devServerInitialSleepSeconds     = 2
	devServerProbeMaxAttempts        = 13
	devServerProbeIntervalSeconds    = 1
	
	devServerHttpSuccessCode         = "000"
	devServerHttpPrefix              = "DEV_SERVER_HTTP="
	httpStatusUnknown                = "UNKNOWN"
	httpStatusTimeout                = "TIMEOUT"
	
	maxDevCheckOutputLength          = 4000
	maxInstallOutputLength           = 2000
	maxLintOutputLength              = 2000
	maxBuildOutputLength             = 4000
	maxTestOutputLength              = 2000
	maxPipelinePassOutputLength      = 500
	maxPipelineBuildPassOutputLength = 1000
	
	successExitCode                  = 0
	errorExitCode                    = 1
	pipelineFailureCode              = -1
	
	scriptInstall                    = "install"
	scriptLint                       = "lint"
	scriptBuild                      = "build"
	scriptTest                       = "test"
	
	statusPass                       = "pass"
	statusFail                       = "fail"
	statusSkip                       = "skip"
)

func getFrontendDirectoryPath(workspaceRoot, sessionID string) string {
	return sessionSubDir(workspaceRoot, sessionID, frontendDirectoryName)
}

type FrontendScaffoldTool struct {
	workspaceRoot string
}

func NewFrontendScaffoldTool(workspaceRoot string) *FrontendScaffoldTool {
	return &FrontendScaffoldTool{workspaceRoot: workspaceRoot}
}

func (tool *FrontendScaffoldTool) Name() string { 
	return "frontend_scaffold" 
}

func (tool *FrontendScaffoldTool) Description() string {
	return "Generate a Next.js 14 project scaffold using create-next-app under <session>/frontend/. " +
		"Configures TypeScript, TailwindCSS, ESLint, and App Router automatically."
}

func (tool *FrontendScaffoldTool) Parameters() map[string]any { 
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

func (tool *FrontendScaffoldTool) Execute(ctx context.Context, arguments map[string]any) *types.ToolResult {
	sessionID, parseError := parseSessionID(arguments)
	if parseError != nil {
		return parseError
	}

	frontendDirectoryPath := getFrontendDirectoryPath(tool.workspaceRoot, sessionID)

	if stat, err := os.Stat(frontendDirectoryPath); err == nil && stat.IsDir() {
		packageJsonPath := filepath.Join(frontendDirectoryPath, packageJsonFileName)
		if _, pkgErr := os.Stat(packageJsonPath); pkgErr == nil {
			return NewToolResult(fmt.Sprintf("Scaffold skipped: %s already exists.", frontendDirectoryPath))
		}
	} else {
		if mkdirErr := os.MkdirAll(frontendDirectoryPath, os.ModePerm); mkdirErr != nil {
			return ErrorResult(fmt.Sprintf("Failed to create frontend directory: %v", mkdirErr))
		}
	}

	createNextAppCommand := fmt.Sprintf(
		"npx create-next-app@%s . --ts --tailwind --eslint --app --src-dir --import-alias \"@/*\" --use-npm --yes",
		nextJsVersion,
	)

	commandOutput, exitCode, executionError := runShell(ctx, frontendDirectoryPath, createNextAppCommand, installScriptTimeout)

	if executionError != nil || exitCode != successExitCode {
		return ErrorResult(fmt.Sprintf("Scaffold failed (exit code %d): %v\n%s", exitCode, executionError, commandOutput))
	}

	summary := fmt.Sprintf("Scaffold complete in %s\nOutput:\n%s", frontendDirectoryPath, truncateOutput(commandOutput, maxPipelinePassOutputLength))
	return NewToolResult(summary)
}

type FrontendInstallTool struct {
	workspaceRoot string
}

func NewFrontendInstallTool(workspaceRoot string) *FrontendInstallTool {
	return &FrontendInstallTool{workspaceRoot: workspaceRoot}
}

func (tool *FrontendInstallTool) Name() string { 
	return "frontend_install" 
}

func (tool *FrontendInstallTool) Description() string {
	return "Run npm install in the session's frontend directory."
}

func (tool *FrontendInstallTool) Parameters() map[string]any { 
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

func (tool *FrontendInstallTool) Execute(ctx context.Context, arguments map[string]any) *types.ToolResult {
	sessionID, parseError := parseSessionID(arguments)
	if parseError != nil {
		return parseError
	}

	frontendDirectoryPath := getFrontendDirectoryPath(tool.workspaceRoot, sessionID)
	
	if _, err := os.Stat(filepath.Join(frontendDirectoryPath, packageJsonFileName)); os.IsNotExist(err) {
		return ErrorResult("package.json not found — run frontend_scaffold first")
	}

	runOptions := NpmRunOpts{Dir: frontendDirectoryPath, Script: scriptInstall, Timeout: installScriptTimeout}
	return NpmRunToResult("Install", RunNpmScript(ctx, runOptions))
}

type FrontendLintTool struct {
	workspaceRoot string
}

func NewFrontendLintTool(workspaceRoot string) *FrontendLintTool {
	return &FrontendLintTool{workspaceRoot: workspaceRoot}
}

func (tool *FrontendLintTool) Name() string { 
	return "frontend_lint" 
}

func (tool *FrontendLintTool) Description() string {
	return "Run npm run lint in the session's frontend directory."
}

func (tool *FrontendLintTool) Parameters() map[string]any { 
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

func (tool *FrontendLintTool) Execute(ctx context.Context, arguments map[string]any) *types.ToolResult {
	sessionID, parseError := parseSessionID(arguments)
	if parseError != nil {
		return parseError
	}

	frontendDirectoryPath := getFrontendDirectoryPath(tool.workspaceRoot, sessionID)
	
	if !scriptExists(filepath.Join(frontendDirectoryPath, packageJsonFileName), scriptLint) {
		return NewToolResult("Lint script not present in package.json — skipped.")
	}

	runOptions := NpmRunOpts{Dir: frontendDirectoryPath, Script: scriptLint, Timeout: lintScriptTimeout}
	return NpmRunToResult("Lint", RunNpmScript(ctx, runOptions))
}

type FrontendBuildTool struct {
	workspaceRoot string
}

func NewFrontendBuildTool(workspaceRoot string) *FrontendBuildTool {
	return &FrontendBuildTool{workspaceRoot: workspaceRoot}
}

func (tool *FrontendBuildTool) Name() string { 
	return "frontend_build" 
}

func (tool *FrontendBuildTool) Description() string {
	return "Run `npm run build` (Next.js production build). Auto-installs if node_modules missing."
}

func (tool *FrontendBuildTool) Parameters() map[string]any { 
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

func (tool *FrontendBuildTool) Execute(ctx context.Context, arguments map[string]any) *types.ToolResult {
	sessionID, parseError := parseSessionID(arguments)
	if parseError != nil {
		return parseError
	}

	frontendDirectoryPath := getFrontendDirectoryPath(tool.workspaceRoot, sessionID)
	
	if installError := EnsureNodeModules(ctx, frontendDirectoryPath); installError != nil {
		return installError
	}

	runOptions := NpmRunOpts{Dir: frontendDirectoryPath, Script: scriptBuild, Timeout: buildScriptTimeout}
	return NpmRunToResult("Build", RunNpmScript(ctx, runOptions))
}

type FrontendTestTool struct {
	workspaceRoot string
}

func NewFrontendTestTool(workspaceRoot string) *FrontendTestTool {
	return &FrontendTestTool{workspaceRoot: workspaceRoot}
}

func (tool *FrontendTestTool) Name() string { 
	return "frontend_test" 
}

func (tool *FrontendTestTool) Description() string {
	return "Run npm test in the session's frontend directory."
}

func (tool *FrontendTestTool) Parameters() map[string]any { 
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

func (tool *FrontendTestTool) Execute(ctx context.Context, arguments map[string]any) *types.ToolResult {
	sessionID, parseError := parseSessionID(arguments)
	if parseError != nil {
		return parseError
	}

	frontendDirectoryPath := getFrontendDirectoryPath(tool.workspaceRoot, sessionID)
	
	if !scriptExists(filepath.Join(frontendDirectoryPath, packageJsonFileName), scriptTest) {
		return NewToolResult("Test script not present in package.json — skipped.")
	}

	runOptions := NpmRunOpts{Dir: frontendDirectoryPath, Script: scriptTest, Timeout: testScriptTimeout}
	return NpmRunToResult("Test", RunNpmScript(ctx, runOptions))
}

type FrontendDevCheckTool struct {
	workspaceRoot string
}

func NewFrontendDevCheckTool(workspaceRoot string) *FrontendDevCheckTool {
	return &FrontendDevCheckTool{workspaceRoot: workspaceRoot}
}

func (tool *FrontendDevCheckTool) Name() string { 
	return "frontend_dev_check" 
}

func (tool *FrontendDevCheckTool) Description() string {
	return "Start the Next.js dev server, probe with curl, return HTTP status. Server auto-killed."
}

func (tool *FrontendDevCheckTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"session_id": map[string]any{"type": "string", "description": "The session UUID"},
			"port":       map[string]any{"type": "integer", "description": "Port (default 4173)"},
		},
		"required": []string{"session_id"},
	}
}

func (tool *FrontendDevCheckTool) Execute(ctx context.Context, arguments map[string]any) *types.ToolResult {
	sessionID, parseError := parseSessionID(arguments)
	if parseError != nil {
		return parseError
	}

	targetPort := devServerDefaultPort
	if requestedPort, ok := arguments["port"].(float64); ok && int(requestedPort) > 0 {
		targetPort = int(requestedPort)
	}
	
	frontendDirectoryPath := getFrontendDirectoryPath(tool.workspaceRoot, sessionID)

	probeScript := fmt.Sprintf(`
cd %q
npm run dev -- --port %d &
SERVER_PID=$!
sleep %d
for i in $(seq 1 %d); do
  HTTP_CODE=$(curl -s -o /dev/null -w '%%{http_code}' http://127.0.0.1:%d/ 2>/dev/null)
  if [ "$HTTP_CODE" != "%s" ]; then
    echo "%s$HTTP_CODE"
    kill -- -$SERVER_PID 2>/dev/null || kill $SERVER_PID 2>/dev/null
    wait $SERVER_PID 2>/dev/null
    exit %d
  fi
  sleep %d
done
echo "%s%s"
kill -- -$SERVER_PID 2>/dev/null || kill $SERVER_PID 2>/dev/null
wait $SERVER_PID 2>/dev/null
exit %d
`, 
		frontendDirectoryPath, 
		targetPort, 
		devServerInitialSleepSeconds, 
		devServerProbeMaxAttempts, 
		targetPort, 
		devServerHttpSuccessCode, 
		devServerHttpPrefix, 
		successExitCode, 
		devServerProbeIntervalSeconds, 
		devServerHttpPrefix, 
		httpStatusTimeout, 
		errorExitCode,
	)

	scriptOutput, exitCode, executionError := runShell(ctx, frontendDirectoryPath, probeScript, devServerCheckTimeout)
	if executionError != nil {
		return ErrorResult(fmt.Sprintf("dev check error: %v", executionError))
	}
	
	truncatedOutput := truncateOutput(scriptOutput, maxDevCheckOutputLength)
	httpStatusCode := httpStatusUnknown
	
	for _, outputLine := range strings.Split(truncatedOutput, "\n") {
		if strings.HasPrefix(outputLine, devServerHttpPrefix) {
			httpStatusCode = strings.TrimPrefix(outputLine, devServerHttpPrefix)
			break
		}
	}

	executionSummary := fmt.Sprintf("Dev server check (port %d): HTTP %s\n\n%s", targetPort, httpStatusCode, truncatedOutput)
	if exitCode != successExitCode || httpStatusCode == httpStatusTimeout || httpStatusCode == httpStatusUnknown {
		return &types.ToolResult{ForLLM: executionSummary, ForUser: executionSummary, IsError: true}
	}
	
	return NewToolResult(executionSummary)
}

type FrontendCheckAllTool struct {
	workspaceRoot string
}

func NewFrontendCheckAllTool(workspaceRoot string) *FrontendCheckAllTool {
	return &FrontendCheckAllTool{workspaceRoot: workspaceRoot}
}

func (tool *FrontendCheckAllTool) Name() string { 
	return "frontend_check_all" 
}

func (tool *FrontendCheckAllTool) Description() string {
	return "Run the FULL frontend check pipeline (package.json → install → lint → build → test) in one call."
}

func (tool *FrontendCheckAllTool) Parameters() map[string]any { 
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

func (tool *FrontendCheckAllTool) Execute(ctx context.Context, arguments map[string]any) *types.ToolResult {
	sessionID, parseError := parseSessionID(arguments)
	if parseError != nil {
		return parseError
	}
	
	frontendDirectoryPath := getFrontendDirectoryPath(tool.workspaceRoot, sessionID)
	packageJsonPath := filepath.Join(frontendDirectoryPath, packageJsonFileName)

	pipelineChecks := []PipelineCheck{
		{
			Name: packageJsonFileName, 
			Run: func(_ context.Context) (string, string, int) {
				if _, err := os.Stat(packageJsonPath); os.IsNotExist(err) {
					return statusFail, "not found", errorExitCode
				}
				return statusPass, "exists", successExitCode
			},
		},
		{
			Name: scriptInstall, 
			Run: func(ctx context.Context) (string, string, int) {
				runOptions := NpmRunOpts{Dir: frontendDirectoryPath, Script: scriptInstall, Timeout: installScriptTimeout, MaxOut: maxInstallOutputLength}
				result := RunNpmScript(ctx, runOptions)
				if result.Err != nil {
					return statusFail, result.Err.Error(), pipelineFailureCode
				}
				if result.ExitCode != successExitCode {
					return statusFail, result.Output, result.ExitCode
				}
				return statusPass, truncateOutput(result.Output, maxPipelinePassOutputLength), successExitCode
			},
		},
		{
			Name: scriptLint, 
			Run: func(ctx context.Context) (string, string, int) {
				if !scriptExists(packageJsonPath, scriptLint) {
					return statusSkip, "no lint script", successExitCode
				}
				runOptions := NpmRunOpts{Dir: frontendDirectoryPath, Script: scriptLint, Timeout: lintScriptTimeout, MaxOut: maxLintOutputLength}
				result := RunNpmScript(ctx, runOptions)
				if result.Err != nil {
					return statusFail, result.Err.Error(), pipelineFailureCode
				}
				if result.ExitCode != successExitCode {
					return statusFail, result.Output, result.ExitCode
				}
				return statusPass, truncateOutput(result.Output, maxPipelinePassOutputLength), successExitCode
			},
		},
		{
			Name: scriptBuild, 
			Run: func(ctx context.Context) (string, string, int) {
				runOptions := NpmRunOpts{Dir: frontendDirectoryPath, Script: scriptBuild, Timeout: buildScriptTimeout, MaxOut: maxBuildOutputLength}
				result := RunNpmScript(ctx, runOptions)
				if result.Err != nil {
					return statusFail, result.Err.Error(), pipelineFailureCode
				}
				if result.ExitCode != successExitCode {
					return statusFail, result.Output, result.ExitCode
				}
				return statusPass, truncateOutput(result.Output, maxPipelineBuildPassOutputLength), successExitCode
			},
		},
		{
			Name: scriptTest, 
			Run: func(ctx context.Context) (string, string, int) {
				if !scriptExists(packageJsonPath, scriptTest) {
					return statusSkip, "no test script", successExitCode
				}
				runOptions := NpmRunOpts{Dir: frontendDirectoryPath, Script: scriptTest, Timeout: testScriptTimeout, MaxOut: maxTestOutputLength}
				result := RunNpmScript(ctx, runOptions)
				if result.Err != nil {
					return statusFail, result.Err.Error(), pipelineFailureCode
				}
				if result.ExitCode != successExitCode {
					return statusFail, result.Output, result.ExitCode
				}
				return statusPass, truncateOutput(result.Output, maxPipelinePassOutputLength), successExitCode
			},
		},
	}

	return RunPipeline(ctx, "Frontend Check Results", pipelineChecks).ToToolResult()
}