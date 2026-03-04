// Package tools — test_tools.go provides prebuilt testing tools that let the
// tester and frontend-coder agents set up and run Jest + React Testing Library
// test infrastructure without composing shell commands from scratch.
//
// All tools build on the shared generator framework in generators.go.
package tools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nambui/coding-platform/internal/types"
)

// ─────────────────────────── helpers ──────────────────────────────────────────

// testDir resolves <workspace>/<session>/frontend — tests live alongside the
// Next.js project (co-located __tests__/ and *.test.tsx files).
func testDir(workspaceRoot, sessionID string) string {
	return sessionSubDir(workspaceRoot, sessionID, "frontend")
}

// ═══════════════════════════════════════════════════════════════════════════════
// Test scaffold spec — Jest + React Testing Library config files
// ═══════════════════════════════════════════════════════════════════════════════

var testScaffold = &ScaffoldSpec{Files: map[string]string{
	"jest.config.ts": `import type { Config } from "jest";
import nextJest from "next/jest";

const createJestConfig = nextJest({ dir: "./" });

const config: Config = {
  testEnvironment: "jsdom",
  setupFilesAfterSetup: ["<rootDir>/jest.setup.ts"],
  moduleNameMapper: {
    "^@/(.*)$": "<rootDir>/src/$1",
  },
  testPathIgnorePatterns: ["<rootDir>/node_modules/", "<rootDir>/.next/"],
  collectCoverageFrom: [
    "src/**/*.{ts,tsx}",
    "!src/**/*.d.ts",
    "!src/**/layout.tsx",
  ],
};

export default createJestConfig(config);
`,
	"jest.setup.ts": `import "@testing-library/jest-dom";
`,
	"src/__tests__/page.test.tsx": `import { render, screen } from "@testing-library/react";
import Home from "../app/page";

describe("Home page", () => {
  it("renders the heading", () => {
    render(<Home />);
    expect(screen.getByRole("heading", { level: 1 })).toBeInTheDocument();
  });
});
`,
}}

// ═══════════════════════════════════════════════════════════════════════════════
// 1. TestScaffoldTool — generate Jest + RTL test infrastructure
// ═══════════════════════════════════════════════════════════════════════════════

type TestScaffoldTool struct{ workspaceRoot string }

func NewTestScaffoldTool(root string) *TestScaffoldTool {
	return &TestScaffoldTool{workspaceRoot: root}
}
func (t *TestScaffoldTool) Name() string { return "test_scaffold" }
func (t *TestScaffoldTool) Description() string {
	return "Generate Jest + React Testing Library config files (jest.config.ts, jest.setup.ts, " +
		"sample page test) under <session>/frontend/. Also installs test devDependencies into " +
		"package.json. Skips files that already exist."
}
func (t *TestScaffoldTool) Parameters() map[string]any { return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"session_id": map[string]any{
				"type":        "string",
				"description": "The session UUID (workspace subdirectory)",
			},
		},
		"required": []string{"session_id"},
	} }

func (t *TestScaffoldTool) Execute(ctx context.Context, args map[string]any) *types.ToolResult {
	sid, errR := parseSessionID(args)
	if errR != nil {
		return errR
	}
	dir := testDir(t.workspaceRoot, sid)

	// Ensure frontend scaffold exists first.
	pkgPath := filepath.Join(dir, "package.json")
	if _, err := os.Stat(pkgPath); os.IsNotExist(err) {
		return ErrorResult("package.json not found — run frontend_scaffold first")
	}

	// Write config files.
	created, skipped, err := testScaffold.Apply(dir)
	if err != nil {
		return ErrorResult(err.Error())
	}

	// Add test devDependencies + test script via npm.
	testDeps := []string{
		"jest", "@types/jest", "ts-jest",
		"@testing-library/react", "@testing-library/jest-dom", "@testing-library/user-event",
		"jest-environment-jsdom",
	}
	installCmd := fmt.Sprintf("npm install --save-dev %s 2>&1", strings.Join(testDeps, " "))
	out, code, installErr := runShell(ctx, dir, installCmd, 120*time.Second)
	installOK := installErr == nil && code == 0
	if !installOK {
		out = truncateOutput(out, 2000)
	}

	// Ensure "test" script exists in package.json.
	if !scriptExists(pkgPath, "test") {
		// Inject test script via npm pkg set (npm 8+).
		runShell(ctx, dir, `npm pkg set "scripts.test"="jest --passWithNoTests" 2>&1`, 10*time.Second)
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Test scaffold in %s/frontend/\n", sid))
	sb.WriteString(fmt.Sprintf("Created: %s\n", strings.Join(created, ", ")))
	sb.WriteString(fmt.Sprintf("Skipped: %s\n", strings.Join(skipped, ", ")))
	if installOK {
		sb.WriteString("Test dependencies installed ✅\n")
	} else {
		sb.WriteString(fmt.Sprintf("⚠️ Dependency install issue (exit %d): %s\n", code, out))
	}
	return NewToolResult(sb.String())
}

// ═══════════════════════════════════════════════════════════════════════════════
// 2. TestRunTool — run npm test
// ═══════════════════════════════════════════════════════════════════════════════

type TestRunTool struct{ workspaceRoot string }

func NewTestRunTool(root string) *TestRunTool {
	return &TestRunTool{workspaceRoot: root}
}
func (t *TestRunTool) Name() string        { return "test_run" }
func (t *TestRunTool) Description() string { return "Run `npm test` (Jest) in the session's frontend/ directory." }
func (t *TestRunTool) Parameters() map[string]any { return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"session_id": map[string]any{
				"type":        "string",
				"description": "The session UUID (workspace subdirectory)",
			},
		},
		"required": []string{"session_id"},
	} }

func (t *TestRunTool) Execute(ctx context.Context, args map[string]any) *types.ToolResult {
	sid, errR := parseSessionID(args)
	if errR != nil {
		return errR
	}
	dir := testDir(t.workspaceRoot, sid)

	if errInstall := EnsureNodeModules(ctx, dir); errInstall != nil {
		return errInstall
	}

	if !scriptExists(filepath.Join(dir, "package.json"), "test") {
		return NewToolResult("No test script in package.json — run test_scaffold first.")
	}
	return NpmRunToResult("Test", RunNpmScript(ctx, NpmRunOpts{Dir: dir, Script: "test", Timeout: 120 * time.Second}))
}

// ═══════════════════════════════════════════════════════════════════════════════
// 3. TestCoverageTool — run npm test with coverage
// ═══════════════════════════════════════════════════════════════════════════════

type TestCoverageTool struct{ workspaceRoot string }

func NewTestCoverageTool(root string) *TestCoverageTool {
	return &TestCoverageTool{workspaceRoot: root}
}
func (t *TestCoverageTool) Name() string { return "test_coverage" }
func (t *TestCoverageTool) Description() string {
	return "Run `npm test -- --coverage` (Jest with coverage report) in the session's frontend/ directory."
}
func (t *TestCoverageTool) Parameters() map[string]any { return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"session_id": map[string]any{
				"type":        "string",
				"description": "The session UUID (workspace subdirectory)",
			},
		},
		"required": []string{"session_id"},
	} }

func (t *TestCoverageTool) Execute(ctx context.Context, args map[string]any) *types.ToolResult {
	sid, errR := parseSessionID(args)
	if errR != nil {
		return errR
	}
	dir := testDir(t.workspaceRoot, sid)

	if errInstall := EnsureNodeModules(ctx, dir); errInstall != nil {
		return errInstall
	}

	if !scriptExists(filepath.Join(dir, "package.json"), "test") {
		return NewToolResult("No test script in package.json — run test_scaffold first.")
	}

	// Run with --coverage flag.
	out, code, err := runShell(ctx, dir, "npx jest --passWithNoTests --coverage 2>&1", 180*time.Second)
	if err != nil {
		return ErrorResult(fmt.Sprintf("Coverage error: %v", err))
	}
	out = truncateOutput(out, 8000)
	if code != 0 {
		return &types.ToolResult{
			ForLLM:  fmt.Sprintf("Coverage FAILED (exit %d):\n%s", code, out),
			ForUser: out,
			IsError: true,
		}
	}
	return NewToolResult(fmt.Sprintf("Coverage PASSED:\n%s", out))
}

// ═══════════════════════════════════════════════════════════════════════════════
// 4. TestCheckAllTool — full test pipeline: scaffold → install → test → coverage
// ═══════════════════════════════════════════════════════════════════════════════

type TestCheckAllTool struct{ workspaceRoot string }

func NewTestCheckAllTool(root string) *TestCheckAllTool {
	return &TestCheckAllTool{workspaceRoot: root}
}
func (t *TestCheckAllTool) Name() string { return "test_check_all" }
func (t *TestCheckAllTool) Description() string {
	return "Run the FULL test pipeline (jest.config check → test deps → npm test → coverage) " +
		"in one call. Returns a structured ✅/❌ summary table."
}
func (t *TestCheckAllTool) Parameters() map[string]any { return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"session_id": map[string]any{
				"type":        "string",
				"description": "The session UUID (workspace subdirectory)",
			},
		},
		"required": []string{"session_id"},
	} }

func (t *TestCheckAllTool) Execute(ctx context.Context, args map[string]any) *types.ToolResult {
	sid, errR := parseSessionID(args)
	if errR != nil {
		return errR
	}
	dir := testDir(t.workspaceRoot, sid)
	pkgPath := filepath.Join(dir, "package.json")

	checks := []PipelineCheck{
		{Name: "package.json", Run: func(_ context.Context) (string, string, int) {
			if _, err := os.Stat(pkgPath); os.IsNotExist(err) {
				return "fail", "not found — run frontend_scaffold first", 1
			}
			return "pass", "exists", 0
		}},
		{Name: "jest.config", Run: func(_ context.Context) (string, string, int) {
			jestCfg := filepath.Join(dir, "jest.config.ts")
			if _, err := os.Stat(jestCfg); os.IsNotExist(err) {
				return "fail", "not found — run test_scaffold first", 1
			}
			return "pass", "exists", 0
		}},
		{Name: "node_modules", Run: func(ctx context.Context) (string, string, int) {
			if errI := EnsureNodeModules(ctx, dir); errI != nil {
				return "fail", errI.ForLLM, 1
			}
			return "pass", "ready", 0
		}},
		{Name: "test", Run: func(ctx context.Context) (string, string, int) {
			if !scriptExists(pkgPath, "test") {
				return "skip", "no test script", 0
			}
			r := RunNpmScript(ctx, NpmRunOpts{Dir: dir, Script: "test", Timeout: 120 * time.Second, MaxOut: 4000})
			if r.Err != nil {
				return "fail", r.Err.Error(), -1
			}
			if r.ExitCode != 0 {
				return "fail", r.Output, r.ExitCode
			}
			return "pass", truncateOutput(r.Output, 1000), 0
		}},
		{Name: "coverage", Run: func(ctx context.Context) (string, string, int) {
			out, code, err := runShell(ctx, dir, "npx jest --passWithNoTests --coverage 2>&1", 180*time.Second)
			if err != nil {
				return "fail", err.Error(), -1
			}
			if code != 0 {
				return "fail", truncateOutput(out, 2000), code
			}
			return "pass", truncateOutput(out, 1000), 0
		}},
	}

	return RunPipeline(ctx, "Test Check Results", checks).ToToolResult()
}
