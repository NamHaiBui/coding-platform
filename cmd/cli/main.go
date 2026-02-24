package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/nambui/coding-platform/internal/bus"
	"github.com/nambui/coding-platform/internal/config"
	"github.com/nambui/coding-platform/internal/orchestrator"
	"github.com/nambui/coding-platform/internal/workspace"
)

const version = "0.1.0"

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	switch os.Args[1] {
	case "run":
		cmdRun(os.Args[2:])
	case "analyze":
		cmdAnalyze(os.Args[2:])
	case "status":
		cmdStatus(os.Args[2:])
	case "sessions":
		cmdSessions(os.Args[2:])
	case "version":
		fmt.Printf("coding-platform CLI v%s\n", version)
	case "help", "-h", "--help":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "Unknown command: %s\n\n", os.Args[1])
		printUsage()
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Println(`coding-platform — Interactive multi-agent coding CLI

Usage:
  coding-platform <command> [flags]

Commands:
  run        Run the full multi-agent workflow on an HTML file
  analyze    Run only the Analyzer agent on an HTML file
  status     Show status of an existing session
  sessions   List all sessions
  version    Print version
  help       Show this help

Flags (global):
  --config   Path to config JSON (default: ~/.coding-platform/config.json or $CONFIG_PATH)

Examples:
  coding-platform run --file mockup.html
  coding-platform run --html "<div>Hello</div>"
  coding-platform analyze --file mockup.html
  coding-platform status --session <id>`)
}

// bootstrap loads config and creates the core objects.
func bootstrap() (*config.Config, *bus.MessageBus, *workspace.Manager, *orchestrator.Orchestrator) {
	cfg, err := config.Load()
	if err != nil {
		fatal("Failed to load config: %v", err)
	}
	msgBus := bus.NewMessageBus()
	wsManager := workspace.NewManager(cfg.Workspace.BasePath)
	orch := orchestrator.New(cfg, msgBus, wsManager)
	return cfg, msgBus, wsManager, orch
}

// cmdRun runs the full multi-agent workflow interactively.
func cmdRun(args []string) {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	filePath := fs.String("file", "", "Path to HTML file")
	htmlInline := fs.String("html", "", "Inline HTML string")
	maxLoops := fs.Int("max-loops", 5, "Maximum workflow loops")
	fs.Parse(args)

	html := resolveHTML(*filePath, *htmlInline)
	if html == "" {
		fatal("Either --file or --html is required")
	}

	_, msgBus, _, orch := bootstrap()

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	// Subscribe to bus channels for live output
	outCh := msgBus.Subscribe(bus.MessageTypeOutbound)
	agentCh := msgBus.Subscribe(bus.MessageTypeAgent)
	kanbanCh := msgBus.Subscribe(bus.MessageTypeKanban)

	// Create session
	sessionID, err := orch.CreateSession(ctx, html)
	if err != nil {
		fatal("Failed to create session: %v", err)
	}
	_ = maxLoops // orchestrator uses its own default for now

	fmt.Println(colorBold("╔══════════════════════════════════════════╗"))
	fmt.Println(colorBold("║   coding-platform • Live Agent Runner    ║"))
	fmt.Println(colorBold("╚══════════════════════════════════════════╝"))
	fmt.Println()
	fmt.Printf("  Session: %s\n", colorCyan(sessionID))
	fmt.Printf("  HTML:    %d bytes\n", len(html))
	fmt.Println()

	// Kick off analysis by sending first inbound message
	msgBus.PublishInbound(sessionID, "start", nil)

	// Live output loop
	done := false
	for !done {
		select {
		case <-ctx.Done():
			fmt.Println(colorYellow("\n⚠  Interrupted"))
			done = true

		case msg := <-outCh:
			if msg.SessionID != sessionID {
				continue
			}
			printOutbound(msg.Content)
			if isTerminalMessage(msg.Content) {
				done = true
			}

		case msg := <-agentCh:
			if msg.SessionID != sessionID {
				continue
			}
			printAgentStatus(msg.AgentID, msg.Content)

		case msg := <-kanbanCh:
			if msg.SessionID != sessionID {
				continue
			}
			if action, ok := msg.Metadata["action"].(string); ok {
				switch action {
				case "workflow_complete":
					fmt.Println(colorGreen("\n✅ Workflow complete — application is ready!"))
					done = true
				case "human_intervention_required":
					fmt.Println(colorRed("\n🛑 Max loops reached. Review .agents/ for details."))
					done = true
				case "task_update":
					taskID, _ := msg.Metadata["task_id"].(string)
					status, _ := msg.Metadata["status"].(string)
					detail, _ := msg.Metadata["detail"].(string)
					printTaskUpdate(taskID, status, detail)
				case "token_usage":
					// silently consume
				}
			}
		}
	}

	// Print final summary
	printSessionSummary(ctx, orch, sessionID)
}

// cmdAnalyze runs only the Analyzer agent.
func cmdAnalyze(args []string) {
	fs := flag.NewFlagSet("analyze", flag.ExitOnError)
	filePath := fs.String("file", "", "Path to HTML file")
	htmlInline := fs.String("html", "", "Inline HTML string")
	fs.Parse(args)

	html := resolveHTML(*filePath, *htmlInline)
	if html == "" {
		fatal("Either --file or --html is required")
	}

	_, msgBus, _, orch := bootstrap()

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	outCh := msgBus.Subscribe(bus.MessageTypeOutbound)
	agentCh := msgBus.Subscribe(bus.MessageTypeAgent)

	sessionID, err := orch.CreateSession(ctx, html)
	if err != nil {
		fatal("Failed to create session: %v", err)
	}

	fmt.Println(colorBold("🔍 Running Analyzer…"))
	fmt.Printf("   Session: %s\n\n", colorCyan(sessionID))

	// Trigger analysis
	msgBus.PublishInbound(sessionID, "start", nil)

	// Wait for analysis to complete
	for {
		select {
		case <-ctx.Done():
			fmt.Println(colorYellow("\n⚠  Interrupted"))
			return
		case msg := <-outCh:
			if msg.SessionID != sessionID {
				continue
			}
			printOutbound(msg.Content)
			// After analysis the orchestrator moves to "confirmation_pending"
			if strings.Contains(msg.Content, "Analysis complete") {
				fmt.Println(colorGreen("\n✅ Analysis finished."))
				return
			}
		case msg := <-agentCh:
			if msg.SessionID != sessionID {
				continue
			}
			printAgentStatus(msg.AgentID, msg.Content)
		}
	}
}

// cmdStatus prints the state of a session.
func cmdStatus(args []string) {
	fs := flag.NewFlagSet("status", flag.ExitOnError)
	sessionID := fs.String("session", "", "Session ID")
	fs.Parse(args)

	if *sessionID == "" {
		fatal("--session is required")
	}

	_, _, _, orch := bootstrap()
	state, err := orch.GetSession(context.Background(), *sessionID)
	if err != nil {
		fatal("Session not found: %v", err)
	}

	fmt.Println(colorBold("Session Status"))
	fmt.Printf("  ID:      %s\n", colorCyan(state.ID))
	fmt.Printf("  Phase:   %s\n", state.CurrentPhase)
	fmt.Printf("  Status:  %s\n", state.Status)
	fmt.Printf("  Loop:    %d / %d\n", state.LoopCount, state.MaxLoops)
	fmt.Printf("  Created: %s\n", state.CreatedAt.Format("2006-01-02 15:04:05"))
	fmt.Printf("  Updated: %s\n", state.UpdatedAt.Format("2006-01-02 15:04:05"))
	fmt.Println()

	if len(state.Tasks) > 0 {
		fmt.Println(colorBold("Tasks:"))
		for _, t := range state.Tasks {
			icon := taskIcon(string(t.Status))
			fmt.Printf("  %s %-20s %s\n", icon, t.Title, colorDim(string(t.Status)))
		}
	}
	fmt.Println()

	if len(state.TokenUsage) > 0 {
		fmt.Println(colorBold("Token Usage:"))
		for _, u := range state.TokenUsage {
			if u.TotalTokens > 0 {
				fmt.Printf("  %-12s %d tokens ($%.4f)\n", u.Source, u.TotalTokens, u.CostUSD)
			}
		}
	}
}

// cmdSessions lists all sessions from persisted state.
func cmdSessions(_ []string) {
	_, _, _, orch := bootstrap()

	// Use GetSession with known IDs — or we list by checking the workspace dir
	// For now, there's no ListSessions on orchestrator, so we print a note.
	fmt.Println(colorBold("Active Sessions"))
	fmt.Println()

	// Check workspace directory for session folders
	cfg, _ := config.Load()
	entries, err := os.ReadDir(cfg.Workspace.BasePath)
	if err != nil {
		fmt.Println(colorDim("  No sessions found (workspace not initialized)"))
		return
	}

	count := 0
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		state, err := orch.GetSession(context.Background(), e.Name())
		if err != nil {
			fmt.Printf("  %s %s\n", colorDim("?"), e.Name())
			continue
		}
		icon := phaseIcon(state.CurrentPhase)
		fmt.Printf("  %s %-38s  phase=%-20s  loop=%d/%d\n",
			icon, state.ID, state.CurrentPhase, state.LoopCount, state.MaxLoops)
		count++
	}

	if count == 0 {
		fmt.Println(colorDim("  No sessions found"))
	}
}

// ── Helpers ──────────────────────────────────────────────────────────

func resolveHTML(filePath, inline string) string {
	if inline != "" {
		return inline
	}
	if filePath != "" {
		data, err := os.ReadFile(filePath)
		if err != nil {
			fatal("Failed to read file %s: %v", filePath, err)
		}
		return string(data)
	}
	return ""
}

func isTerminalMessage(content string) bool {
	return strings.Contains(content, "application is ready") ||
		strings.Contains(content, "Max loops") ||
		strings.Contains(content, "requires_human")
}

func printOutbound(content string) {
	fmt.Printf("  %s\n", content)
}

func printAgentStatus(agentID, content string) {
	fmt.Printf("  %s %s: %s\n", colorDim("▸"), colorBold(agentID), content)
}

func printTaskUpdate(taskID, status, detail string) {
	icon := taskIcon(status)
	msg := taskID
	if detail != "" {
		msg += " — " + detail
	}
	fmt.Printf("  %s %s\n", icon, msg)
}

func printSessionSummary(ctx context.Context, orch *orchestrator.Orchestrator, sessionID string) {
	state, err := orch.GetSession(ctx, sessionID)
	if err != nil {
		return
	}
	fmt.Println()
	fmt.Println(colorBold("── Summary ──────────────────────────────"))
	fmt.Printf("  Phase: %s  |  Loops: %d/%d\n", state.CurrentPhase, state.LoopCount, state.MaxLoops)
	for _, u := range state.TokenUsage {
		if u.TotalTokens > 0 {
			fmt.Printf("  %-12s %6d tokens  $%.4f\n", u.Source, u.TotalTokens, u.CostUSD)
		}
	}
	fmt.Println()
}

func taskIcon(status string) string {
	switch status {
	case "done":
		return colorGreen("✓")
	case "failed":
		return colorRed("✗")
	case "testing", "review", "frontend", "backend", "contract":
		return colorYellow("◉")
	default:
		return colorDim("○")
	}
}

func phaseIcon(phase string) string {
	switch phase {
	case "done":
		return colorGreen("✓")
	case "requires_human":
		return colorRed("!")
	case "executing", "analyzing":
		return colorYellow("▶")
	default:
		return colorDim("○")
	}
}

// ── Terminal colors (ANSI) ───────────────────────────────────────────

func colorBold(s string) string   { return "\033[1m" + s + "\033[0m" }
func colorDim(s string) string    { return "\033[2m" + s + "\033[0m" }
func colorRed(s string) string    { return "\033[31m" + s + "\033[0m" }
func colorGreen(s string) string  { return "\033[32m" + s + "\033[0m" }
func colorYellow(s string) string { return "\033[33m" + s + "\033[0m" }
func colorCyan(s string) string   { return "\033[36m" + s + "\033[0m" }

func fatal(format string, args ...interface{}) {
	fmt.Fprintf(os.Stderr, colorRed("Error: ")+format+"\n", args...)
	os.Exit(1)
}
