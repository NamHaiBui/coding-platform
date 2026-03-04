package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDependencyGraphAndImportParsers(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	goFile := filepath.Join(root, "main.go")
	jsFile := filepath.Join(root, "app.js")
	if err := os.WriteFile(goFile, []byte("package main\nimport \"fmt\"\nimport \"os\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(jsFile, []byte("import x from 'react'\nconst y=require('fs')\nimport z from 'react'\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	imports, err := parseGoImports(goFile)
	if err != nil || len(imports) != 2 {
		t.Fatalf("parseGoImports failed: %v %v", imports, err)
	}
	jsImports := parseJSImportLike(jsFile)
	if len(jsImports) != 2 {
		t.Fatalf("expected deduped js imports, got: %v", jsImports)
	}

	g, scanned, err := buildDependencyGraph(root, root, 10)
	if err != nil {
		t.Fatalf("buildDependencyGraph failed: %v", err)
	}
	if scanned != 2 || len(g.Nodes) == 0 || len(g.Edges) == 0 {
		t.Fatalf("unexpected graph stats: scanned=%d nodes=%d edges=%d", scanned, len(g.Nodes), len(g.Edges))
	}

	tool := NewDependencyGraphTool(root)
	r := tool.Execute(context.Background(), map[string]any{"path": ".", "max_files": float64(1)})
	if r.IsError || !strings.Contains(r.ForLLM, "Dependency graph built successfully") {
		t.Fatalf("unexpected dependency_graph result: %#v", r)
	}
}

func TestGrepTool(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("alpha\nbeta\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gt := NewGrepTool(root)

	if r := gt.Execute(context.Background(), map[string]any{"pattern": "("}); !r.IsError {
		t.Fatal("expected regex error")
	}
	if r := gt.Execute(context.Background(), map[string]any{"pattern": "gamma"}); r.IsError || !strings.Contains(r.ForLLM, "No matches") {
		t.Fatalf("expected no matches result: %#v", r)
	}
	r := gt.Execute(context.Background(), map[string]any{"pattern": "alpha", "include": "*.txt"})
	if r.IsError || !strings.Contains(r.ForLLM, "a.txt:1") {
		t.Fatalf("expected grep match, got: %#v", r)
	}
}

func TestExecToolGuardsAndExecution(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	et := NewExecTool(root, true)

	if msg := et.guardCommand("rm -rf /", root); msg == "" {
		t.Fatal("expected dangerous command to be blocked")
	}
	if msg := et.guardCommand("cat ../secret", root); msg == "" {
		t.Fatal("expected traversal to be blocked")
	}

	if err := et.SetAllowPatterns([]string{"^echo"}); err != nil {
		t.Fatal(err)
	}
	if msg := et.guardCommand("pwd", root); msg == "" {
		t.Fatal("expected non-allowlisted command blocked")
	}

	et.allowPatterns = nil
	r := et.Execute(context.Background(), map[string]any{"command": "echo hello"})
	if r.IsError || !strings.Contains(r.ForLLM, "hello") {
		t.Fatalf("expected echo output, got: %#v", r)
	}

	et.SetTimeout(1 * time.Millisecond)
	r = et.Execute(context.Background(), map[string]any{"command": "sleep 1"})
	if !r.IsError || !strings.Contains(r.ForLLM, "timed out") {
		t.Fatalf("expected timeout error, got: %#v", r)
	}
}
