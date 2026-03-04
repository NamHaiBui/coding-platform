package tools

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestToolSchema(t *testing.T) {
	t.Parallel()
	f := &fakeTool{name: "x", description: "desc", params: map[string]any{"type": "object"}}
	s := ToolSchema(f)
	fn := s["function"].(map[string]any)
	if fn["name"] != "x" || fn["description"] != "desc" {
		t.Fatalf("unexpected schema: %#v", s)
	}
}

func TestToolResultHelpers(t *testing.T) {
	t.Parallel()
	if r := NewToolResult("ok"); r.ForLLM != "ok" || r.IsError || r.Async {
		t.Fatalf("unexpected NewToolResult: %#v", r)
	}
	if r := SilentResult("s"); !r.Silent || r.IsError || r.Async {
		t.Fatalf("unexpected SilentResult: %#v", r)
	}
	if r := AsyncResult("a"); !r.Async || r.IsError || r.Silent {
		t.Fatalf("unexpected AsyncResult: %#v", r)
	}
	if r := ErrorResult("e"); !r.IsError || r.ForLLM != "e" {
		t.Fatalf("unexpected ErrorResult: %#v", r)
	}
	if r := UserResult("u"); r.ForLLM != "u" || r.ForUser != "u" {
		t.Fatalf("unexpected UserResult: %#v", r)
	}
	err := errors.New("boom")
	r := WithError(NewToolResult("x"), err)
	if r.Metadata == nil || r.Metadata["error"] != err {
		t.Fatalf("expected error in metadata: %#v", r)
	}
}

func TestReadWriteListDirAndValidatePath(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	wt := NewWriteFileTool(root)
	rt := NewReadFileTool(root)
	lt := NewListDirTool(root)

	res := wt.Execute(context.Background(), map[string]any{"path": "a/b.txt", "content": "hello"})
	if res.IsError {
		t.Fatalf("write failed: %s", res.ForLLM)
	}

	r := rt.Execute(context.Background(), map[string]any{"path": "a/b.txt"})
	if r.IsError || !strings.Contains(r.ForLLM, "hello") {
		t.Fatalf("read result unexpected: %#v", r)
	}

	l := lt.Execute(context.Background(), map[string]any{"path": "a"})
	if l.IsError || !strings.Contains(l.ForLLM, "b.txt") {
		t.Fatalf("list result unexpected: %#v", l)
	}

	if _, err := validatePath("../x", root, false); err == nil {
		t.Fatal("expected outside-workspace validation error")
	}
	if _, err := validatePath("a/b.txt", root, true); err == nil {
		t.Fatal("expected not-directory error")
	}
}

func TestEditFileTool(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	path := filepath.Join(root, "f.txt")
	if err := os.WriteFile(path, []byte("alpha\nbeta\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	tool := NewEditFileTool(root)
	if r := tool.Execute(context.Background(), map[string]any{"path": "f.txt", "old_string": "beta", "new_string": "gamma"}); r.IsError {
		t.Fatalf("edit should succeed: %s", r.ForLLM)
	}
	b, _ := os.ReadFile(path)
	if !strings.Contains(string(b), "gamma") {
		t.Fatalf("expected replacement, got: %s", string(b))
	}

	if r := tool.Execute(context.Background(), map[string]any{"path": "f.txt", "old_string": "missing", "new_string": "x"}); !r.IsError {
		t.Fatal("expected missing old_string error")
	}

	if err := os.WriteFile(path, []byte("x\nx\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := tool.Execute(context.Background(), map[string]any{"path": "f.txt", "old_string": "x", "new_string": "y"}); !r.IsError {
		t.Fatal("expected non-unique old_string error")
	}
}

func TestUpdateMDToolAndNormalize(t *testing.T) {
	t.Parallel()
	var gotSession, gotName, gotContent string
	tool := NewUpdateMDTool(func(sessionID, filename, content string) error {
		gotSession, gotName, gotContent = sessionID, filename, content
		return nil
	})

	ctx := context.WithValue(context.Background(), "session_id", "s1")
	r := tool.Execute(ctx, map[string]any{"filename": "./.agents/x.md", "content": "hello"})
	if r.IsError {
		t.Fatalf("update_md failed: %s", r.ForLLM)
	}
	if gotSession != "s1" || gotName != ".agents/x.md" || gotContent != "hello" {
		t.Fatalf("unexpected callback args: %q %q %q", gotSession, gotName, gotContent)
	}
	if normalizeMDFilename(" .agents/a/b.md ") != "b.md" {
		t.Fatal("normalizeMDFilename failed")
	}
}
