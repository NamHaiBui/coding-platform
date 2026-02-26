package tools

import "testing"

func TestNormalizeMDFilename(t *testing.T) {
	tests := []struct {
		name string
		in   string
		out  string
	}{
		{name: "plain name", in: "frontend-status.md", out: "frontend-status.md"},
		{name: "with dot agents prefix", in: ".agents/frontend-status.md", out: "frontend-status.md"},
		{name: "with relative prefix", in: "./frontend-status.md", out: "frontend-status.md"},
		{name: "with nested path", in: "reports/frontend-status.md", out: "frontend-status.md"},
		{name: "with whitespace", in: "  frontend-status.md  ", out: "frontend-status.md"},
		{name: "empty", in: "", out: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := normalizeMDFilename(tt.in)
			if got != tt.out {
				t.Fatalf("normalizeMDFilename(%q) = %q, want %q", tt.in, got, tt.out)
			}
		})
	}
}
