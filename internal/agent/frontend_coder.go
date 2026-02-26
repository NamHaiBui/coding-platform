package agent

import (
	"context"
	"fmt"

	"github.com/nambui/coding-platform/internal/agent/prompts"
	"github.com/nambui/coding-platform/internal/tools"
	"github.com/nambui/coding-platform/internal/types"
)

// FrontendCoderContext holds the per-execution context for the FrontendCoder agent.
type FrontendCoderContext struct {
	SessionID        string
	LoopCount        int    // Current workflow loop iteration (1-based)
	PriorReport      string // Content of frontend-status.md from the previous loop
	ReviewerFeedback string // Content of reviewer-feedback.md from the previous loop
	TesterReport     string // Content of tester-report.md from the previous loop
}

// FrontendCoder generates a Next.js + TypeScript frontend.
type FrontendCoder struct {
	BaseAgent
}

// NewFrontendCoder creates a new FrontendCoder agent.
func NewFrontendCoder(provider ChatProvider, registry *tools.ToolRegistry, opts ...AgentOption) *FrontendCoder {
	return &FrontendCoder{BaseAgent: NewBaseAgent("frontend_coder", provider, registry, opts...)}
}

// BuildSystemPrompt generates the system prompt for the given context.
func (f *FrontendCoder) BuildSystemPrompt(fctx *FrontendCoderContext) string {
	return prompts.BuildFrontendCoderPrompt(fctx.SessionID)
}

// Generate runs the frontend code generation.
func (f *FrontendCoder) Generate(ctx context.Context, fctx *FrontendCoderContext) (*types.UsageInfo, error) {
	sys := f.BuildSystemPrompt(fctx)

	// Build loop-continuity history so the LLM knows what happened before.
	var history []types.Message
	if fctx.LoopCount > 1 {
		var sections []string
		sections = append(sections, fmt.Sprintf("This is loop %d. Do NOT start from scratch — fix the issues from the previous loop.", fctx.LoopCount))
		if fctx.PriorReport != "" {
			sections = append(sections, "## Your previous frontend-status.md\n"+fctx.PriorReport)
		}
		if fctx.TesterReport != "" {
			sections = append(sections, "## Tester report from last loop\n"+fctx.TesterReport)
		}
		if fctx.ReviewerFeedback != "" {
			sections = append(sections, "## Reviewer feedback from last loop\n"+fctx.ReviewerFeedback)
		}
		history = append(history, types.Message{
			Role:    "user",
			Content: "Context from the previous loop:\n\n" + joinSections(sections),
		})
		history = append(history, types.Message{
			Role:    "assistant",
			Content: "Understood. I will read the prior reports, identify the failing issues, and apply targeted fixes — not re-scaffold.",
		})
	}

	userMsg := "Generate the Next.js frontend. Build it, fix any bugs, and commit each file. You MUST call update_md to write frontend-status.md before finishing."
	if fctx.LoopCount > 1 {
		userMsg = "Fix the issues identified in the tester report and reviewer feedback above. " +
			"Read the existing frontend files, apply targeted fixes, rebuild, and commit. " +
			"You MUST call update_md to write frontend-status.md before finishing."
	}

	res, err := f.Run(ctx, fctx.SessionID, sys, userMsg, history)
	if err != nil {
		return nil, fmt.Errorf("frontend_coder: %w", err)
	}
	return res.Usage, nil
}

// joinSections joins non-empty text sections with double newlines.
func joinSections(parts []string) string {
	var out string
	for i, p := range parts {
		if i > 0 {
			out += "\n\n"
		}
		out += p
	}
	return out
}

// WriteReport performs a focused follow-up call to produce the status report
// when the main Generate run did not write one.
func (f *FrontendCoder) WriteReport(ctx context.Context, fctx *FrontendCoderContext) (*types.UsageInfo, error) {
	sys := f.BuildSystemPrompt(fctx)
	msg := "Your earlier frontend work is complete but the mandatory status report " +
		"(frontend-status.md) was NOT written or still contains only the template header.\n\n" +
		"Use list_dir and read_file to inspect what exists under the frontend/ directory.\n" +
		"Then call update_md with filename=\"frontend-status.md\" and substantive content including:\n" +
		"- List of files created or modified\n" +
		"- Build result (pass/fail and relevant output)\n" +
		"- Execution proof (re-run the build if needed)\n" +
		"- Risks or missing pieces\n" +
		"- Final line: \"Status: DONE\" or \"Status: BLOCKED — <reason>\"\n\n" +
		"Do NOT finish without calling update_md."
	res, err := f.Run(ctx, fctx.SessionID, sys, msg, nil)
	if err != nil {
		return nil, fmt.Errorf("frontend_coder write report: %w", err)
	}
	return res.Usage, nil
}
