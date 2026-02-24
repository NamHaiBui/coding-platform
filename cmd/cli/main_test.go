package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveHTML_Inline(t *testing.T) {
	got := resolveHTML("", "<div>hello</div>")
	if got != "<div>hello</div>" {
		t.Errorf("expected inline HTML, got %q", got)
	}
}

func TestResolveHTML_FromFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "test.html")
	os.WriteFile(p, []byte("<p>from file</p>"), 0644)

	got := resolveHTML(p, "")
	if got != "<p>from file</p>" {
		t.Errorf("expected file content, got %q", got)
	}
}

func TestResolveHTML_InlinePrecedence(t *testing.T) {
	// When both are provided, inline wins
	got := resolveHTML("nonexistent.html", "<span>inline</span>")
	if got != "<span>inline</span>" {
		t.Errorf("expected inline to take precedence, got %q", got)
	}
}

func TestResolveHTML_Empty(t *testing.T) {
	got := resolveHTML("", "")
	if got != "" {
		t.Errorf("expected empty string, got %q", got)
	}
}

func TestIsTerminalMessage(t *testing.T) {
	tests := []struct {
		input string
		want  bool
	}{
		{"✅ All tests passed — application is ready!", true},
		{"🛑 Max loops (5) reached.", true},
		{"requires_human intervention", true},
		{"🔍 Analysing your HTML…", false},
		{"🧪 Loop 1 — Running tests…", false},
		{"", false},
	}
	for _, tt := range tests {
		got := isTerminalMessage(tt.input)
		if got != tt.want {
			t.Errorf("isTerminalMessage(%q) = %v, want %v", tt.input, got, tt.want)
		}
	}
}

func TestTaskIcon(t *testing.T) {
	// Just ensure no panics and non-empty output
	icons := []string{"done", "failed", "testing", "review", "backlog", ""}
	for _, status := range icons {
		icon := taskIcon(status)
		if icon == "" {
			t.Errorf("taskIcon(%q) returned empty string", status)
		}
	}
}

func TestPhaseIcon(t *testing.T) {
	icons := []string{"done", "requires_human", "executing", "analyzing", "initialization", ""}
	for _, phase := range icons {
		icon := phaseIcon(phase)
		if icon == "" {
			t.Errorf("phaseIcon(%q) returned empty string", phase)
		}
	}
}

func TestColorFunctions(t *testing.T) {
	// Verify ANSI wrapping
	s := colorBold("hello")
	if s != "\033[1mhello\033[0m" {
		t.Errorf("colorBold mismatch: %q", s)
	}
	s = colorRed("err")
	if s != "\033[31merr\033[0m" {
		t.Errorf("colorRed mismatch: %q", s)
	}
	s = colorGreen("ok")
	if s != "\033[32mok\033[0m" {
		t.Errorf("colorGreen mismatch: %q", s)
	}
	s = colorYellow("warn")
	if s != "\033[33mwarn\033[0m" {
		t.Errorf("colorYellow mismatch: %q", s)
	}
	s = colorCyan("info")
	if s != "\033[36minfo\033[0m" {
		t.Errorf("colorCyan mismatch: %q", s)
	}
	s = colorDim("dim")
	if s != "\033[2mdim\033[0m" {
		t.Errorf("colorDim mismatch: %q", s)
	}
}
