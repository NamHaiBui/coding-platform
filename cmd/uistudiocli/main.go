package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/nambui/coding-platform/internal/config"
	"github.com/nambui/coding-platform/internal/provider"
	"github.com/nambui/coding-platform/internal/tools"
	"github.com/nambui/coding-platform/internal/types"
)

const cliVersion = "0.1.0"

// ── ANSI helpers ─────────────────────────────────────────────

func bold(s string) string      { return "\033[1m" + s + "\033[0m" }
func dim(s string) string       { return "\033[2m" + s + "\033[0m" }
func italic(s string) string    { return "\033[3m" + s + "\033[0m" }
func red(s string) string       { return "\033[31m" + s + "\033[0m" }
func green(s string) string     { return "\033[32m" + s + "\033[0m" }
func yellow(s string) string    { return "\033[33m" + s + "\033[0m" }
func blue(s string) string      { return "\033[34m" + s + "\033[0m" }
func magenta(s string) string   { return "\033[35m" + s + "\033[0m" }
func cyan(s string) string      { return "\033[36m" + s + "\033[0m" }
func boldCyan(s string) string  { return "\033[1;36m" + s + "\033[0m" }
func boldGreen(s string) string { return "\033[1;32m" + s + "\033[0m" }
func bgDim(s string) string     { return "\033[48;5;236m" + s + "\033[0m" }

// ── Session persistence ──────────────────────────────────────

type ConversationSession struct {
	ID        string          `json:"id"`
	Model     string          `json:"model"`
	Provider  string          `json:"provider"`
	Messages  []types.Message `json:"messages"`
	CreatedAt time.Time       `json:"created_at"`
	UpdatedAt time.Time       `json:"updated_at"`
	Usage     types.UsageInfo `json:"usage"`
}

func conversationsDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".coding-platform", "conversations")
}

func saveSession(session *ConversationSession) error {
	dir := conversationsDir()
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	session.UpdatedAt = time.Now()
	data, err := json.MarshalIndent(session, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, session.ID+".json"), data, 0644)
}

func loadSession(id string) (*ConversationSession, error) {
	data, err := os.ReadFile(filepath.Join(conversationsDir(), id+".json"))
	if err != nil {
		return nil, err
	}
	var session ConversationSession
	if err := json.Unmarshal(data, &session); err != nil {
		return nil, err
	}
	return &session, nil
}

func listSessions() ([]ConversationSession, error) {
	dir := conversationsDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var sessions []ConversationSession
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var s ConversationSession
		if json.Unmarshal(data, &s) == nil {
			sessions = append(sessions, s)
		}
	}
	return sessions, nil
}

// ── Image helpers ────────────────────────────────────────────

var imageExtensions = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
	".bmp":  "image/bmp",
}

func isImagePath(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	_, ok := imageExtensions[ext]
	return ok
}

func loadImageAsDataURI(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("failed to read image: %w", err)
	}
	ext := strings.ToLower(filepath.Ext(path))
	mime, ok := imageExtensions[ext]
	if !ok {
		return "", fmt.Errorf("unsupported image format: %s", ext)
	}
	encoded := base64.StdEncoding.EncodeToString(data)
	return fmt.Sprintf("data:%s;base64,%s", mime, encoded), nil
}

func isImageURL(s string) bool {
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://")
}

func downloadImageAsDataURI(url string) (string, error) {
	resp, err := http.Get(url)
	if err != nil {
		return "", fmt.Errorf("failed to download image: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		ct = "image/png"
	}
	encoded := base64.StdEncoding.EncodeToString(data)
	return fmt.Sprintf("data:%s;base64,%s", ct, encoded), nil
}

// ── System prompt ────────────────────────────────────────────

func buildSystemPrompt(workDir string) string {
	return fmt.Sprintf(`You are an expert AI coding assistant operating directly on the user's project.

Working directory: %s

You have access to the following tools:
- read_file: Read file contents
- write_file: Create or overwrite a file
- edit_file: Search-and-replace edit (provide old_string and new_string)
- list_dir: List directory contents
- grep: Search file contents with regex
- exec: Execute shell commands

Guidelines:
- Be concise and direct in your responses.
- When editing files, use edit_file with enough context in old_string to uniquely identify the location.
- When creating new files, use write_file.
- Always read files before editing to understand the current content.
- Use exec for running tests, builds, git commands, etc.
- Explain what you're doing briefly before taking actions.
- If a task is ambiguous, ask for clarification.
- Use relative paths from the working directory when possible.`, workDir)
}

// ── REPL ─────────────────────────────────────────────────────

type REPL struct {
	cfg        *config.Config
	router     *provider.Router
	registry   *tools.ToolRegistry
	session    *ConversationSession
	workDir    string
	model      string
	provName   string
	autoAccept bool
	verbose    bool
	scanner    *bufio.Scanner
	// Pending images for the next message
	pendingImages []types.ContentPart
}

func newREPL(cfg *config.Config, workDir, modelOverride, providerOverride string, autoAccept, verbose bool, resumeID string) (*REPL, error) {
	router, err := provider.NewRouter(cfg)
	if err != nil {
		return nil, fmt.Errorf("failed to create provider router: %w", err)
	}

	// Determine provider and model
	provName := cfg.LLM.DefaultProvider
	if providerOverride != "" {
		provName = providerOverride
	}
	model := ""
	if modelOverride != "" {
		model = modelOverride
	}

	// Create tool registry
	registry := tools.NewToolRegistry()
	registry.Register(tools.NewReadFileTool(workDir))
	registry.Register(tools.NewWriteFileTool(workDir))
	registry.Register(tools.NewEditFileTool(workDir))
	registry.Register(tools.NewListDirTool(workDir))
	registry.Register(tools.NewGrepTool(workDir))
	registry.Register(tools.NewExecToolWithConfig(workDir, false, cfg))

	repl := &REPL{
		cfg:        cfg,
		router:     router,
		registry:   registry,
		workDir:    workDir,
		model:      model,
		provName:   provName,
		autoAccept: autoAccept,
		verbose:    verbose,
		scanner:    bufio.NewScanner(os.Stdin),
	}

	// Resume or create session
	if resumeID != "" {
		session, err := loadSession(resumeID)
		if err != nil {
			return nil, fmt.Errorf("failed to load session %s: %w", resumeID, err)
		}
		repl.session = session
		repl.model = session.Model
		repl.provName = session.Provider
	} else {
		repl.session = &ConversationSession{
			ID:        fmt.Sprintf("%d", time.Now().UnixNano()),
			Model:     repl.model,
			Provider:  repl.provName,
			Messages:  nil,
			CreatedAt: time.Now(),
			UpdatedAt: time.Now(),
		}
	}

	return repl, nil
}

func (r *REPL) printBanner() {
	fmt.Println()
	fmt.Println(boldCyan("  ╔══════════════════════════════════════════╗"))
	fmt.Println(boldCyan("  ║") + bold("     UI Studio • Interactive Agent      ") + boldCyan("║"))
	fmt.Println(boldCyan("  ╚══════════════════════════════════════════╝"))
	fmt.Println()

	p, _ := r.router.GetProvider(r.provName)
	displayModel := r.model
	if displayModel == "" && p != nil {
		displayModel = p.GetDefaultModel()
	}
	fmt.Printf("  %s %s  %s %s\n", dim("model:"), bold(displayModel), dim("provider:"), bold(r.provName))
	fmt.Printf("  %s %s\n", dim("cwd:"), r.workDir)

	toolNames := r.registry.List()
	fmt.Printf("  %s %s\n", dim("tools:"), strings.Join(toolNames, ", "))

	if r.autoAccept {
		fmt.Printf("  %s\n", yellow("⚠ auto-accept mode: all tool calls will be approved automatically"))
	}

	fmt.Println()
	fmt.Println(dim("  Type /help for commands, /quit to exit"))
	fmt.Println()
}

func (r *REPL) run(ctx context.Context) {
	r.printBanner()

	for {
		// Print prompt
		fmt.Print(boldGreen("❯ "))

		if !r.scanner.Scan() {
			break // EOF
		}
		input := strings.TrimSpace(r.scanner.Text())
		if input == "" {
			continue
		}

		// Handle slash commands
		if strings.HasPrefix(input, "/") {
			if r.handleCommand(ctx, input) {
				return // /quit
			}
			continue
		}

		// Build message (potentially multimodal)
		msg := r.buildUserMessage(input)
		r.session.Messages = append(r.session.Messages, msg)

		// Clear pending images after use
		r.pendingImages = nil

		// Run the agent loop
		fmt.Println()
		r.runAgent(ctx)
		fmt.Println()

		// Auto-save session
		_ = saveSession(r.session)
	}
}

func (r *REPL) buildUserMessage(text string) types.Message {
	if len(r.pendingImages) > 0 {
		// Multimodal message
		parts := make([]types.ContentPart, 0, len(r.pendingImages)+1)
		parts = append(parts, r.pendingImages...)
		parts = append(parts, types.ContentPart{
			Type: "text",
			Text: text,
		})
		return types.Message{
			Role:         "user",
			Content:      text,
			ContentParts: parts,
		}
	}
	return types.Message{
		Role:    "user",
		Content: text,
	}
}

func (r *REPL) runAgent(ctx context.Context) {
	llmProvider, err := r.router.GetProvider(r.provName)
	if err != nil {
		fmt.Println(red("Error: ") + err.Error())
		return
	}

	// Build full message list with system prompt
	systemMsg := types.Message{
		Role:    "system",
		Content: buildSystemPrompt(r.workDir),
	}
	messages := make([]types.Message, 0, len(r.session.Messages)+1)
	messages = append(messages, systemMsg)
	messages = append(messages, r.session.Messages...)

	streamStarted := false
	result, err := tools.RunStreamLoop(ctx, tools.StreamLoopConfig{
		Provider:         llmProvider,
		Model:            r.model,
		Tools:            r.registry,
		MaxIterations:    30,
		AutoApproveReads: true,
		AutoApproveAll:   r.autoAccept,
		PermissionFn:     r.permissionPrompt,
		OnText: func(text string) {
			if !streamStarted {
				streamStarted = true
			}
			fmt.Print(text)
		},
		OnToolStart: func(toolName string, args map[string]interface{}) {
			if streamStarted {
				fmt.Println()
				streamStarted = false
			}
			r.printToolStart(toolName, args)
		},
		OnToolEnd: func(toolName string, result *types.ToolResult) {
			r.printToolEnd(toolName, result)
		},
	}, messages)

	if streamStarted {
		fmt.Println()
	}

	if err != nil {
		fmt.Println(red("\nError: ") + err.Error())
		return
	}

	// Append assistant response to history
	if result.Content != "" {
		r.session.Messages = append(r.session.Messages, types.Message{
			Role:    "assistant",
			Content: result.Content,
		})
	}

	// Update usage
	if result.Usage != nil {
		r.session.Usage.PromptTokens += result.Usage.PromptTokens
		r.session.Usage.CompletionTokens += result.Usage.CompletionTokens
		r.session.Usage.TotalTokens += result.Usage.TotalTokens
	}
}

func (r *REPL) permissionPrompt(toolName string, args map[string]interface{}) bool {
	fmt.Println()
	fmt.Printf("  %s wants to use %s\n", yellow("⚡"), bold(toolName))

	// Show relevant args
	switch toolName {
	case "exec":
		if cmd, ok := args["command"].(string); ok {
			fmt.Printf("  %s %s\n", dim("command:"), cmd)
		}
	case "write_file":
		if p, ok := args["path"].(string); ok {
			fmt.Printf("  %s %s\n", dim("path:"), p)
		}
	case "edit_file":
		if p, ok := args["path"].(string); ok {
			fmt.Printf("  %s %s\n", dim("path:"), p)
		}
	}

	fmt.Printf("  %s ", bold("Allow? [y/n]:"))

	r.scanner.Scan()
	answer := strings.TrimSpace(strings.ToLower(r.scanner.Text()))
	return answer == "y" || answer == "yes" || answer == ""
}

func (r *REPL) printToolStart(toolName string, args map[string]interface{}) {
	switch toolName {
	case "read_file":
		path, _ := args["path"].(string)
		fmt.Printf("  %s %s %s\n", cyan("📖"), dim("read"), path)
	case "write_file":
		path, _ := args["path"].(string)
		fmt.Printf("  %s %s %s\n", green("📝"), dim("write"), path)
	case "edit_file":
		path, _ := args["path"].(string)
		fmt.Printf("  %s %s %s\n", yellow("✏️"), dim("edit"), path)
	case "list_dir":
		path, _ := args["path"].(string)
		fmt.Printf("  %s %s %s\n", cyan("📂"), dim("list"), path)
	case "grep":
		pattern, _ := args["pattern"].(string)
		fmt.Printf("  %s %s %s\n", cyan("🔍"), dim("grep"), pattern)
	case "exec":
		cmd, _ := args["command"].(string)
		if len(cmd) > 80 {
			cmd = cmd[:77] + "..."
		}
		fmt.Printf("  %s %s %s\n", magenta("⚡"), dim("exec"), bgDim(cmd))
	default:
		fmt.Printf("  %s %s\n", dim("🔧"), toolName)
	}
}

func (r *REPL) printToolEnd(toolName string, result *types.ToolResult) {
	if result.IsError {
		fmt.Printf("  %s %s\n", red("✗"), dim(truncate(result.ForLLM, 120)))
	} else if r.verbose && result.ForUser != "" {
		fmt.Printf("  %s\n", dim(truncate(result.ForUser, 200)))
	}
}

// ── Slash commands ───────────────────────────────────────────

func (r *REPL) handleCommand(ctx context.Context, input string) bool {
	parts := strings.Fields(input)
	cmd := parts[0]

	switch cmd {
	case "/quit", "/exit", "/q":
		_ = saveSession(r.session)
		fmt.Println(dim("  Goodbye!"))
		return true

	case "/help", "/h":
		r.printHelp()

	case "/clear":
		r.session.Messages = nil
		r.pendingImages = nil
		fmt.Println(dim("  Conversation cleared."))

	case "/compact":
		r.compactHistory(ctx)

	case "/model":
		if len(parts) < 2 {
			p, _ := r.router.GetProvider(r.provName)
			m := r.model
			if m == "" && p != nil {
				m = p.GetDefaultModel()
			}
			fmt.Printf("  Current model: %s\n", bold(m))
		} else {
			r.model = parts[1]
			r.session.Model = r.model
			fmt.Printf("  Model set to: %s\n", bold(r.model))
		}

	case "/provider":
		if len(parts) < 2 {
			fmt.Printf("  Current provider: %s\n", bold(r.provName))
			fmt.Printf("  Available: %s\n", dim(strings.Join(r.listProviders(), ", ")))
		} else {
			name := parts[1]
			if _, err := r.router.GetProvider(name); err != nil {
				fmt.Printf("  %s\n", red("Provider not found: "+name))
			} else {
				r.provName = name
				r.session.Provider = name
				fmt.Printf("  Provider set to: %s\n", bold(name))
			}
		}

	case "/cost":
		r.printCost()

	case "/image":
		if len(parts) < 2 {
			fmt.Println(dim("  Usage: /image <path-or-url>"))
		} else {
			r.attachImage(parts[1])
		}

	case "/sessions":
		r.printSessions()

	case "/resume":
		if len(parts) < 2 {
			fmt.Println(dim("  Usage: /resume <session-id>"))
		} else {
			r.resumeSession(parts[1])
		}

	case "/tools":
		summaries := r.registry.GetSummaries()
		fmt.Println(bold("  Available tools:"))
		for _, s := range summaries {
			fmt.Printf("    %s\n", s)
		}

	default:
		fmt.Printf("  %s\n", red("Unknown command: "+cmd))
		fmt.Println(dim("  Type /help for available commands"))
	}

	return false
}

func (r *REPL) printHelp() {
	fmt.Println()
	fmt.Println(bold("  Commands:"))
	fmt.Printf("    %s  %s\n", bold("/help"), dim("Show this help"))
	fmt.Printf("    %s  %s\n", bold("/quit"), dim("Exit the CLI"))
	fmt.Printf("    %s  %s\n", bold("/clear"), dim("Clear conversation history"))
	fmt.Printf("    %s  %s\n", bold("/compact"), dim("Summarize conversation to save context"))
	fmt.Printf("    %s  %s\n", bold("/model [name]"), dim("Show or switch model"))
	fmt.Printf("    %s  %s\n", bold("/provider [name]"), dim("Show or switch provider"))
	fmt.Printf("    %s  %s\n", bold("/cost"), dim("Show token usage and estimated cost"))
	fmt.Printf("    %s  %s\n", bold("/image <path|url>"), dim("Attach an image to your next message"))
	fmt.Printf("    %s  %s\n", bold("/sessions"), dim("List saved sessions"))
	fmt.Printf("    %s  %s\n", bold("/resume <id>"), dim("Resume a saved session"))
	fmt.Printf("    %s  %s\n", bold("/tools"), dim("List available tools"))
	fmt.Println()
}

func (r *REPL) compactHistory(ctx context.Context) {
	if len(r.session.Messages) < 4 {
		fmt.Println(dim("  Not enough messages to compact."))
		return
	}

	fmt.Print(dim("  Compacting conversation... "))

	llmProvider, err := r.router.GetProvider(r.provName)
	if err != nil {
		fmt.Println(red("failed: " + err.Error()))
		return
	}

	// Build summarization request
	summaryPrompt := "Please provide a concise summary of this conversation so far, preserving key decisions, code changes made, and important context. Be specific about file paths and technical details."

	msgs := []types.Message{
		{Role: "system", Content: "You are a helpful assistant that summarizes conversations."},
	}
	// Add conversation messages (skip tool messages to save tokens)
	for _, m := range r.session.Messages {
		if m.Role != "tool" {
			msgs = append(msgs, types.Message{Role: m.Role, Content: m.Content})
		}
	}
	msgs = append(msgs, types.Message{Role: "user", Content: summaryPrompt})

	resp, err := llmProvider.Chat(ctx, msgs, nil, r.model, map[string]interface{}{
		"temperature": 0.3,
	})
	if err != nil {
		fmt.Println(red("failed: " + err.Error()))
		return
	}

	// Replace history with summary
	r.session.Messages = []types.Message{
		{Role: "assistant", Content: "[Conversation Summary]\n" + resp.Content},
	}

	fmt.Println(green("done!"))
	fmt.Printf("  %s\n", dim("History compacted to summary. Previous context preserved."))
}

func (r *REPL) printCost() {
	u := r.session.Usage
	fmt.Println()
	fmt.Println(bold("  Token Usage:"))
	fmt.Printf("    Prompt:     %d\n", u.PromptTokens)
	fmt.Printf("    Completion: %d\n", u.CompletionTokens)
	fmt.Printf("    Total:      %d\n", u.TotalTokens)
	fmt.Println()
}

func (r *REPL) attachImage(pathOrURL string) {
	var dataURI string
	var err error

	if isImageURL(pathOrURL) {
		fmt.Print(dim("  Downloading image... "))
		dataURI, err = downloadImageAsDataURI(pathOrURL)
	} else {
		// Resolve relative to CWD
		absPath := pathOrURL
		if !filepath.IsAbs(pathOrURL) {
			absPath = filepath.Join(r.workDir, pathOrURL)
		}
		if !isImagePath(absPath) {
			fmt.Printf("  %s\n", red("Not a supported image format. Supported: .png, .jpg, .jpeg, .gif, .webp, .bmp"))
			return
		}
		dataURI, err = loadImageAsDataURI(absPath)
	}

	if err != nil {
		fmt.Printf("  %s\n", red("Failed to load image: "+err.Error()))
		return
	}

	r.pendingImages = append(r.pendingImages, types.ContentPart{
		Type: "image_url",
		ImageURL: &types.ImageURL{
			URL: dataURI,
		},
	})

	fmt.Printf("  %s Image attached. It will be sent with your next message.\n", green("📎"))
}

func (r *REPL) printSessions() {
	sessions, err := listSessions()
	if err != nil {
		fmt.Printf("  %s\n", red("Failed to list sessions: "+err.Error()))
		return
	}
	if len(sessions) == 0 {
		fmt.Println(dim("  No saved sessions."))
		return
	}
	fmt.Println(bold("  Saved Sessions:"))
	for _, s := range sessions {
		msgCount := len(s.Messages)
		age := time.Since(s.UpdatedAt).Truncate(time.Minute)
		fmt.Printf("    %s  %s  %s  %s\n",
			bold(s.ID),
			dim(fmt.Sprintf("%d msgs", msgCount)),
			dim(s.Model),
			dim(fmt.Sprintf("%v ago", age)),
		)
	}
}

func (r *REPL) resumeSession(id string) {
	session, err := loadSession(id)
	if err != nil {
		fmt.Printf("  %s\n", red("Failed to load session: "+err.Error()))
		return
	}
	r.session = session
	r.model = session.Model
	r.provName = session.Provider
	fmt.Printf("  %s Resumed session %s (%d messages)\n",
		green("✓"), bold(id), len(session.Messages))
}

func (r *REPL) listProviders() []string {
	var names []string
	for name := range r.cfg.LLM.Providers {
		names = append(names, name)
	}
	return names
}

// ── Utilities ────────────────────────────────────────────────

func truncate(s string, max int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > max {
		return s[:max-3] + "..."
	}
	return s
}

// ── Main ─────────────────────────────────────────────────────

func main() {
	fs := flag.NewFlagSet("uistudiocli", flag.ExitOnError)
	modelFlag := fs.String("model", "", "Model name to use (overrides config)")
	providerFlag := fs.String("provider", "", "Provider name to use (overrides config)")
	autoAcceptFlag := fs.Bool("auto-accept", false, "Auto-approve all tool calls")
	verboseFlag := fs.Bool("verbose", false, "Show verbose tool output")
	resumeFlag := fs.String("resume", "", "Resume a saved session by ID")
	versionFlag := fs.Bool("version", false, "Print version")
	promptFlag := fs.String("p", "", "Run a single prompt non-interactively and exit")

	fs.Parse(os.Args[1:])

	if *versionFlag {
		fmt.Printf("uistudiocli v%s\n", cliVersion)
		return
	}

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, red("Error: ")+"Failed to load config: %v\n", err)
		os.Exit(1)
	}

	workDir, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(os.Stderr, red("Error: ")+"Failed to get working directory: %v\n", err)
		os.Exit(1)
	}

	repl, err := newREPL(cfg, workDir, *modelFlag, *providerFlag, *autoAcceptFlag, *verboseFlag, *resumeFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, red("Error: ")+"%v\n", err)
		os.Exit(1)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	// Non-interactive mode: run a single prompt
	if *promptFlag != "" {
		repl.session.Messages = append(repl.session.Messages, types.Message{
			Role:    "user",
			Content: *promptFlag,
		})
		fmt.Println()
		repl.runAgent(ctx)
		fmt.Println()
		_ = saveSession(repl.session)
		return
	}

	// Also check for remaining args as prompt
	remaining := fs.Args()
	if len(remaining) > 0 {
		prompt := strings.Join(remaining, " ")
		repl.session.Messages = append(repl.session.Messages, types.Message{
			Role:    "user",
			Content: prompt,
		})
		fmt.Println()
		repl.runAgent(ctx)
		fmt.Println()
		_ = saveSession(repl.session)
		return
	}

	// Interactive REPL
	repl.run(ctx)
}
