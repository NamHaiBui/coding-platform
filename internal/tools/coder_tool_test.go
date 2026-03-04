package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFrontendHelpers(t *testing.T) {
	t.Parallel()
	if sid, errRes := parseSessionID(map[string]any{"session_id": "abc"}); errRes != nil || sid != "abc" {
		t.Fatalf("parseSessionID unexpected: sid=%q err=%#v", sid, errRes)
	}
	if _, errRes := parseSessionID(map[string]any{}); errRes == nil || !errRes.IsError {
		t.Fatal("expected parseSessionID error")
	}
	if got := sessionSubDir("/w", "s1", "frontend"); got != filepath.Join("/w", "s1", "frontend") {
		t.Fatalf("sessionSubDir unexpected: %s", got)
	}
	if got := testDir("/w", "s1"); got != filepath.Join("/w", "s1", "frontend") {
		t.Fatalf("testDir unexpected: %s", got)
	}
}

func TestScaffoldSpecApplyAndUtilities(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	s := &ScaffoldSpec{Files: map[string]string{"a.txt": "1", "b/c.txt": "2"}}
	created, skipped, err := s.Apply(root)
	if err != nil || len(created) != 2 || len(skipped) != 0 {
		t.Fatalf("apply #1 unexpected: created=%v skipped=%v err=%v", created, skipped, err)
	}
	created, skipped, err = s.Apply(root)
	if err != nil || len(created) != 0 || len(skipped) != 2 {
		t.Fatalf("apply #2 unexpected: created=%v skipped=%v err=%v", created, skipped, err)
	}

	out := truncateOutput("abcdef", 3)
	if !strings.Contains(out, "truncated") {
		t.Fatalf("truncateOutput unexpected: %q", out)
	}

	pkg := filepath.Join(root, "package.json")
	if err := os.WriteFile(pkg, []byte(`{"scripts":{"lint":"x"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if !scriptExists(pkg, "lint") || scriptExists(pkg, "test") {
		t.Fatal("scriptExists result unexpected")
	}

	pr := RunPipeline(context.Background(), "Checks", []PipelineCheck{{Name: "ok", Run: func(context.Context) (string, string, int) {
		return statusPass, "done", 0
	}}})
	tr := pr.ToToolResult()
	if tr.IsError || !strings.Contains(tr.ForLLM, "Summary") {
		t.Fatalf("pipeline result unexpected: %#v", tr)
	}

	ok := NpmRunToResult("Build", NpmRunResult{Output: "x", ExitCode: 0})
	if ok.IsError {
		t.Fatal("expected pass result")
	}
	fail := NpmRunToResult("Build", NpmRunResult{Output: "x", ExitCode: 2})
	if !fail.IsError {
		t.Fatal("expected fail result")
	}
}

func TestEnsureNodeModulesAlreadyPresent(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "node_modules"), 0o755); err != nil {
		t.Fatal(err)
	}
	if res := EnsureNodeModules(context.Background(), root); res != nil {
		t.Fatalf("expected nil when node_modules exists, got: %#v", res)
	}
}

func TestFrontendToolsFastPaths(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	sid := "s1"
	frontendDir := filepath.Join(root, sid, "frontend")
	if err := os.MkdirAll(frontendDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(frontendDir, "package.json"), []byte(`{"scripts":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	if r := NewFrontendScaffoldTool(root).Execute(context.Background(), map[string]any{"session_id": sid}); r.IsError {
		t.Fatalf("scaffold skip should succeed: %#v", r)
	}
	if r := NewFrontendInstallTool(root).Execute(context.Background(), map[string]any{"session_id": "missing"}); !r.IsError {
		t.Fatal("expected install error when package missing")
	}
	if r := NewFrontendLintTool(root).Execute(context.Background(), map[string]any{"session_id": sid}); r.IsError || !strings.Contains(r.ForLLM, "skipped") {
		t.Fatalf("expected lint skip, got: %#v", r)
	}
	if r := NewFrontendTestTool(root).Execute(context.Background(), map[string]any{"session_id": sid}); r.IsError || !strings.Contains(r.ForLLM, "skipped") {
		t.Fatalf("expected test skip, got: %#v", r)
	}
	if r := NewFrontendBuildTool(root).Execute(context.Background(), map[string]any{}); !r.IsError {
		t.Fatal("expected build parse error for missing session_id")
	}
	if r := NewFrontendDevCheckTool(root).Execute(context.Background(), map[string]any{}); !r.IsError {
		t.Fatal("expected dev_check parse error for missing session_id")
	}
	if r := NewFrontendCheckAllTool(root).Execute(context.Background(), map[string]any{}); !r.IsError {
		t.Fatal("expected check_all parse error for missing session_id")
	}

	// Ensure low-level shell helper remains callable.
	out, code, err := runShell(context.Background(), root, "echo ok", 2*time.Second)
	if err != nil || code != 0 || !strings.Contains(out, "ok") {
		t.Fatalf("runShell unexpected: out=%q code=%d err=%v", out, code, err)
	}
}

func TestTestToolsFastPaths(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	sid := "s1"
	frontendDir := filepath.Join(root, sid, "frontend")
	if err := os.MkdirAll(frontendDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(frontendDir, "package.json"), []byte(`{"scripts":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(frontendDir, "node_modules"), 0o755); err != nil {
		t.Fatal(err)
	}

	if r := NewTestScaffoldTool(root).Execute(context.Background(), map[string]any{"session_id": "missing"}); !r.IsError {
		t.Fatal("expected test_scaffold error without package")
	}
	if r := NewTestRunTool(root).Execute(context.Background(), map[string]any{"session_id": sid}); r.IsError || !strings.Contains(r.ForLLM, "No test script") {
		t.Fatalf("expected test_run no-script message, got: %#v", r)
	}
	if r := NewTestCoverageTool(root).Execute(context.Background(), map[string]any{}); !r.IsError {
		t.Fatal("expected test_coverage parse error")
	}
	if r := NewTestCheckAllTool(root).Execute(context.Background(), map[string]any{}); !r.IsError {
		t.Fatal("expected test_check_all parse error")
	}
}
