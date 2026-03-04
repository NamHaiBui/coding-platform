package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/nambui/coding-platform/internal/bus"
	"github.com/nambui/coding-platform/internal/config"
	"github.com/nambui/coding-platform/internal/orchestrator"
	"github.com/nambui/coding-platform/internal/provider"
	"github.com/nambui/coding-platform/internal/server"
	"github.com/nambui/coding-platform/internal/tools"
	"github.com/nambui/coding-platform/internal/tracing"
	"github.com/nambui/coding-platform/internal/types"
	"github.com/nambui/coding-platform/internal/workspace"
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
	ID             string            `json:"id"`
	Model          string            `json:"model"`
	Provider       string            `json:"provider"`
	Messages       []types.Message   `json:"messages"`
	WorkspacePath  string            `json:"workspace_path,omitempty"`
	TempWorkspace  bool              `json:"temp_workspace,omitempty"`
	KeepTempOnExit bool              `json:"keep_temp_on_exit,omitempty"`
	UserMemory     *types.MemoryNode `json:"user_memory,omitempty"`
	ProjectMemory  *types.MemoryNode `json:"project_memory,omitempty"`
	CreatedAt      time.Time         `json:"created_at"`
	UpdatedAt      time.Time         `json:"updated_at"`
	Usage          types.UsageInfo   `json:"usage"`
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

func buildRoutedSystemPrompt(workDir, route string) string {
	base := buildSystemPrompt(workDir)
	switch route {
	case "analyzer":
		return base + `

Routing mode: analyzer
- Focus on requirements analysis, structure discovery, API/data modeling.
- Prefer read-only actions unless explicitly asked to modify files.`
	case "frontend_coder":
		return base + `

Routing mode: frontend_coder
- Focus on frontend implementation, components, UX consistency, and responsiveness.
- Prefer frontend paths and frontend checks.`
	case "tester":
		return base + `

Routing mode: tester
- Focus on verification, tests, and reproducible quality checks.
- Prioritize deterministic commands and concise defect reports.`
	case "reviewer":
		return base + `

Routing mode: reviewer
- Focus on code review quality, risk detection, and actionable fixes.
- Emphasize critical issues first, then major/minor.`
	default:
		return base
	}
}

func detectRouteFromInput(input string) string {
	v := strings.ToLower(input)
	switch {
	case strings.Contains(v, "analy") || strings.Contains(v, "requirements") || strings.Contains(v, "spec"):
		return "analyzer"
	case strings.Contains(v, "frontend") || strings.Contains(v, "front-end") || strings.Contains(v, "ui") || strings.Contains(v, "ux") || strings.Contains(v, "react") || strings.Contains(v, "next"):
		return "frontend_coder"
	case strings.Contains(v, "test") || strings.Contains(v, "qa") || strings.Contains(v, "verify") || strings.Contains(v, "lint"):
		return "tester"
	case strings.Contains(v, "review") || strings.Contains(v, "audit") || strings.Contains(v, "critique"):
		return "reviewer"
	default:
		return "general"
	}
}

func normalizeRoute(route string) string {
	r := strings.ToLower(strings.TrimSpace(route))
	switch r {
	case "auto", "general", "analyzer", "frontend_coder", "frontend", "tester", "reviewer":
		if r == "frontend" {
			return "frontend_coder"
		}
		return r
	default:
		return "auto"
	}
}

// ── REPL ─────────────────────────────────────────────────────

type REPL struct {
	cfg            *config.Config
	router         *provider.Router
	registry       *tools.ToolRegistry
	session        *ConversationSession
	workDir        string
	model          string
	provName       string
	autoAccept     bool
	verbose        bool
	tempWorkspace  bool
	keepTempOnExit bool
	liveMemoryTree bool
	agentRoute     string
	scanner        *bufio.Scanner
	// Pending images for the next message
	pendingImages []types.ContentPart
}

func newREPL(cfg *config.Config, workDir, modelOverride, providerOverride string, autoAccept, verbose, tempWorkspace, keepTempOnExit, liveMemoryTree bool, resumeID string) (*REPL, error) {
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

	repl := &REPL{
		cfg:            cfg,
		router:         router,
		workDir:        workDir,
		model:          model,
		provName:       provName,
		autoAccept:     autoAccept,
		verbose:        verbose,
		tempWorkspace:  tempWorkspace,
		keepTempOnExit: keepTempOnExit,
		liveMemoryTree: liveMemoryTree,
		agentRoute:     "auto",
		scanner:        bufio.NewScanner(os.Stdin),
	}

	// Resume or create session
	if resumeID != "" {
		session, err := loadSession(resumeID)
		if err != nil {
			return nil, fmt.Errorf("failed to load session %s: %w", resumeID, err)
		}
		if session.WorkspacePath != "" {
			repl.workDir = session.WorkspacePath
		}
		repl.session = session
		repl.model = session.Model
		repl.provName = session.Provider
		repl.tempWorkspace = session.TempWorkspace
		repl.keepTempOnExit = session.KeepTempOnExit
		if repl.session.UserMemory == nil || repl.session.ProjectMemory == nil {
			repl.ensureMemoryTree()
		}
	} else {
		if repl.tempWorkspace {
			tempDir, err := os.MkdirTemp("", "coding-platform-cli-*")
			if err != nil {
				return nil, fmt.Errorf("failed to create temp workspace: %w", err)
			}
			repl.workDir = tempDir
		}
		repl.session = &ConversationSession{
			ID:             fmt.Sprintf("%d", time.Now().UnixNano()),
			Model:          repl.model,
			Provider:       repl.provName,
			Messages:       nil,
			WorkspacePath:  repl.workDir,
			TempWorkspace:  repl.tempWorkspace,
			KeepTempOnExit: repl.keepTempOnExit,
			CreatedAt:      time.Now(),
			UpdatedAt:      time.Now(),
		}
		repl.ensureMemoryTree()
	}

	repl.rebuildRegistry()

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
	fmt.Printf("  %s %s\n", dim("route:"), r.agentRoute)
	if r.tempWorkspace {
		mode := "temp"
		if r.keepTempOnExit {
			mode = "temp (keep on exit)"
		}
		fmt.Printf("  %s %s\n", dim("workspace mode:"), mode)
	}

	toolNames := r.registry.List()
	fmt.Printf("  %s %s\n", dim("tools:"), strings.Join(toolNames, ", "))

	if r.autoAccept {
		fmt.Printf("  %s\n", yellow("⚠ auto-accept mode: all tool calls will be approved automatically"))
	}

	fmt.Println()
	fmt.Println(dim("  Type /help for commands, /quit to exit"))
	fmt.Println()
}

func (r *REPL) rebuildRegistry() {
	registry := tools.NewToolRegistry()
	registry.Register(tools.NewReadFileTool(r.workDir))
	registry.Register(tools.NewWriteFileTool(r.workDir))
	registry.Register(tools.NewEditFileTool(r.workDir))
	registry.Register(tools.NewListDirTool(r.workDir))
	registry.Register(tools.NewGrepTool(r.workDir))
	registry.Register(tools.NewDependencyGraphTool(r.workDir))
	registry.Register(tools.NewErrorStackTool())
	registry.Register(tools.NewExecToolWithConfig(r.workDir, false, r.cfg))
	r.registry = registry
}

func (r *REPL) cleanupWorkspaceOnExit() {
	if !r.tempWorkspace || r.keepTempOnExit || r.workDir == "" {
		return
	}
	tmp := filepath.Clean(os.TempDir())
	wd := filepath.Clean(r.workDir)
	if !strings.HasPrefix(wd, tmp) {
		return
	}
	if err := os.RemoveAll(wd); err != nil {
		fmt.Printf("  %s\n", yellow("Warning: failed to cleanup temp workspace: "+err.Error()))
		return
	}
	fmt.Printf("  %s %s\n", dim("Temp workspace cleaned:"), wd)
}

func (r *REPL) ensureMemoryTree() {
	if r.session.UserMemory == nil {
		r.session.UserMemory = &types.MemoryNode{
			Level:          types.MemoryLevelUser,
			Summary:        "User-level memory (CLI session)",
			RecentActivity: []types.Message{},
			TokenThreshold: 4000,
			PromptTemplate: "Summarize user preferences and constraints.",
		}
	}
	if r.session.ProjectMemory == nil {
		r.session.ProjectMemory = &types.MemoryNode{
			Level:          types.MemoryLevelProject,
			Summary:        "Project-level memory (CLI session)",
			RecentActivity: []types.Message{},
			TokenThreshold: 8192,
			PromptTemplate: "Summarize project actions and outcomes.",
		}
	}
	projectIdx := -1
	for i, n := range r.session.UserMemory.SubNodes {
		if n != nil && n.Level == types.MemoryLevelProject {
			projectIdx = i
			break
		}
	}
	if projectIdx >= 0 {
		// Reuse existing persisted project node as canonical reference.
		r.session.ProjectMemory = r.session.UserMemory.SubNodes[projectIdx]
	} else {
		r.session.UserMemory.SubNodes = append(r.session.UserMemory.SubNodes, r.session.ProjectMemory)
	}
}

func (r *REPL) updateMemory(role, content string) {
	r.ensureMemoryTree()
	entry := types.Message{Role: role, Content: content}
	r.session.ProjectMemory.RecentActivity = append(r.session.ProjectMemory.RecentActivity, entry)
	r.session.ProjectMemory.TokenCount += len(strings.Fields(content))
	if role == "user" {
		r.session.UserMemory.RecentActivity = append(r.session.UserMemory.RecentActivity, entry)
		r.session.UserMemory.TokenCount += len(strings.Fields(content))
	}
}

func printMemoryNode(node *types.MemoryNode, indent string) {
	if node == nil {
		return
	}
	level := strings.ToUpper(string(node.Level))
	fmt.Printf("%s%s  %s=%d %s=%d\n", indent, bold(level), dim("tokens"), node.TokenCount, dim("recent"), len(node.RecentActivity))
	if node.Summary != "" {
		fmt.Printf("%s  %s %s\n", indent, dim("summary:"), truncate(node.Summary, 110))
	}
	for _, child := range node.SubNodes {
		printMemoryNode(child, indent+"  ")
	}
}

func (r *REPL) printMemoryTree() {
	r.ensureMemoryTree()
	fmt.Println()
	fmt.Println(bold("  Memory Tree:"))
	printMemoryNode(r.session.UserMemory, "    ")
	fmt.Println()
}

func (r *REPL) startNewSession() {
	if r.tempWorkspace {
		tempDir, err := os.MkdirTemp("", "coding-platform-cli-*")
		if err != nil {
			fmt.Printf("  %s\n", red("Failed to create temp workspace: "+err.Error()))
			return
		}
		r.workDir = tempDir
		r.rebuildRegistry()
	}
	r.session = &ConversationSession{
		ID:             fmt.Sprintf("%d", time.Now().UnixNano()),
		Model:          r.model,
		Provider:       r.provName,
		Messages:       nil,
		WorkspacePath:  r.workDir,
		TempWorkspace:  r.tempWorkspace,
		KeepTempOnExit: r.keepTempOnExit,
		CreatedAt:      time.Now(),
		UpdatedAt:      time.Now(),
	}
	r.ensureMemoryTree()
	_ = saveSession(r.session)
	fmt.Printf("  %s New session started: %s\n", green("✓"), bold(r.session.ID))
}

func (r *REPL) run(ctx context.Context) {
	r.printBanner()
	defer func() {
		r.session.WorkspacePath = r.workDir
		r.session.TempWorkspace = r.tempWorkspace
		r.session.KeepTempOnExit = r.keepTempOnExit
		_ = saveSession(r.session)
		r.cleanupWorkspaceOnExit()
	}()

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

		runAutoAccept := r.autoAccept
		turnInput := input
		if strings.HasPrefix(strings.ToLower(turnInput), "--auto-accept ") {
			runAutoAccept = true
			turnInput = strings.TrimSpace(turnInput[len("--auto-accept "):])
			if turnInput == "" {
				fmt.Println(dim("  Inline flag detected: auto-accept enabled for this turn."))
				continue
			}
		}

		// Build message (potentially multimodal)
		msg := r.buildUserMessage(turnInput)
		r.session.Messages = append(r.session.Messages, msg)
		r.updateMemory("user", turnInput)

		// Clear pending images after use
		r.pendingImages = nil

		// Run the agent loop
		fmt.Println()

		r.runAgent(ctx, turnInput, runAutoAccept)
		fmt.Println()

		// Auto-save session
		r.session.WorkspacePath = r.workDir
		r.session.TempWorkspace = r.tempWorkspace
		r.session.KeepTempOnExit = r.keepTempOnExit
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

func (r *REPL) runAgent(ctx context.Context, userInput string, autoAcceptOverride bool) {
	llmProvider, err := r.router.GetProvider(r.provName)
	if err != nil {
		fmt.Println(red("Error: ") + err.Error())
		return
	}

	route := r.agentRoute
	if route == "auto" {
		route = detectRouteFromInput(userInput)
	}

	// Build full message list with system prompt
	systemMsg := types.Message{
		Role:    "system",
		Content: buildRoutedSystemPrompt(r.workDir, route),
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
		AutoApproveAll:   autoAcceptOverride,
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
		r.updateMemory("assistant", result.Content)
	}

	// Update usage
	if result.Usage != nil {
		r.session.Usage.PromptTokens += result.Usage.PromptTokens
		r.session.Usage.CompletionTokens += result.Usage.CompletionTokens
		r.session.Usage.TotalTokens += result.Usage.TotalTokens
		r.session.Usage.CostUSD += result.Usage.CostUSD
	}

	if r.liveMemoryTree {
		r.printMemoryTree()
	}
}

func (r *REPL) permissionPrompt(toolName string, args map[string]interface{}) bool {
	fmt.Printf("Agent want to use%s\n", bold(toolName))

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
		r.session.WorkspacePath = r.workDir
		r.session.TempWorkspace = r.tempWorkspace
		r.session.KeepTempOnExit = r.keepTempOnExit
		_ = saveSession(r.session)
		r.cleanupWorkspaceOnExit()
		fmt.Println(dim("  Goodbye!"))
		return true

	case "/help", "/h":
		r.printHelp()

	case "/agent":
		if len(parts) < 2 {
			fmt.Printf("  Active route: %s\n", bold(r.agentRoute))
			fmt.Printf("  Available: %s\n", dim("auto, general, analyzer, frontend_coder, tester, reviewer"))
			break
		}
		r.agentRoute = normalizeRoute(parts[1])
		fmt.Printf("  Agent route set to: %s\n", bold(r.agentRoute))

	case "/auto-accept":
		if len(parts) < 2 {
			state := "off"
			if r.autoAccept {
				state = "on"
			}
			fmt.Printf("  Auto-accept: %s\n", bold(state))
			break
		}
		switch strings.ToLower(parts[1]) {
		case "on", "true", "1":
			r.autoAccept = true
			fmt.Println(dim("  Auto-accept enabled."))
		case "off", "false", "0":
			r.autoAccept = false
			fmt.Println(dim("  Auto-accept disabled."))
		default:
			fmt.Println(dim("  Usage: /auto-accept <on|off>"))
		}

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

	case "/new":
		r.startNewSession()

	case "/workspace":
		fmt.Printf("  %s %s\n", dim("path:"), r.workDir)
		mode := "persistent"
		if r.tempWorkspace {
			mode = "temporary"
		}
		fmt.Printf("  %s %s\n", dim("mode:"), mode)

	case "/memtree":
		r.printMemoryTree()

	case "/memlive":
		if len(parts) < 2 {
			state := "off"
			if r.liveMemoryTree {
				state = "on"
			}
			fmt.Printf("  Live memory rendering: %s\n", bold(state))
			break
		}
		switch strings.ToLower(parts[1]) {
		case "on", "true", "1":
			r.liveMemoryTree = true
			fmt.Println(dim("  Live memory rendering enabled."))
		case "off", "false", "0":
			r.liveMemoryTree = false
			fmt.Println(dim("  Live memory rendering disabled."))
		default:
			fmt.Println(dim("  Usage: /memlive <on|off>"))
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
	fmt.Printf("    %s  %s\n", bold("/agent [name]"), dim("Show/set routing: auto|general|analyzer|frontend_coder|tester|reviewer"))
	fmt.Printf("    %s  %s\n", bold("/auto-accept <on|off>"), dim("Toggle approval bypass interactively"))
	fmt.Printf("    %s  %s\n", bold("/clear"), dim("Clear conversation history"))
	fmt.Printf("    %s  %s\n", bold("/compact"), dim("Summarize conversation to save context"))
	fmt.Printf("    %s  %s\n", bold("/model [name]"), dim("Show or switch model"))
	fmt.Printf("    %s  %s\n", bold("/provider [name]"), dim("Show or switch provider"))
	fmt.Printf("    %s  %s\n", bold("/cost"), dim("Show token usage and estimated cost"))
	fmt.Printf("    %s  %s\n", bold("/image <path|url>"), dim("Attach an image to your next message"))
	fmt.Printf("    %s  %s\n", bold("/sessions"), dim("List saved sessions"))
	fmt.Printf("    %s  %s\n", bold("/resume <id>"), dim("Resume a saved session"))
	fmt.Printf("    %s  %s\n", bold("/new"), dim("Start a new session (new temp workspace if enabled)"))
	fmt.Printf("    %s  %s\n", bold("/workspace"), dim("Show current workspace path and mode"))
	fmt.Printf("    %s  %s\n", bold("/memtree"), dim("Render hierarchical memory tree"))
	fmt.Printf("    %s  %s\n", bold("/memlive <on|off>"), dim("Toggle live memory tree rendering"))
	fmt.Printf("    %s  %s\n", bold("/tools"), dim("List available tools"))
	fmt.Printf("    %s  %s\n", bold("--auto-accept <prompt>"), dim("Inline: auto-accept this single turn"))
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
	estimated := estimateModelCostUSD(r.model, u.PromptTokens, u.CompletionTokens)
	calibrated := u.CostUSD
	usedEstimate := false
	if calibrated <= 0 && estimated > 0 {
		calibrated = estimated
		usedEstimate = true
	}
	fmt.Println()
	fmt.Println(bold("  Token Usage:"))
	fmt.Printf("    Prompt:     %d\n", u.PromptTokens)
	fmt.Printf("    Completion: %d\n", u.CompletionTokens)
	fmt.Printf("    Total:      %d\n", u.TotalTokens)
	fmt.Printf("    Reported:   $%.6f\n", u.CostUSD)
	fmt.Printf("    Estimated:  $%.6f\n", estimated)
	fmt.Printf("    Calibrated: $%.6f\n", calibrated)
	if usedEstimate {
		fmt.Printf("    %s\n", dim("(calibrated from model pricing estimate)"))
	}
	fmt.Println()
}

func estimateModelCostUSD(model string, promptTokens, completionTokens int) float64 {
	pricingPerM := map[string]struct{ in, out float64 }{
		"gpt-4o":            {in: 5.0, out: 15.0},
		"gpt-4o-mini":       {in: 0.15, out: 0.6},
		"gpt-4.1":           {in: 2.0, out: 8.0},
		"gpt-4.1-mini":      {in: 0.4, out: 1.6},
		"claude-3-5-sonnet": {in: 3.0, out: 15.0},
		"claude-3-7-sonnet": {in: 3.0, out: 15.0},
	}
	m := strings.ToLower(strings.TrimSpace(model))
	for key, p := range pricingPerM {
		if strings.Contains(m, key) {
			return (float64(promptTokens)/1_000_000.0)*p.in + (float64(completionTokens)/1_000_000.0)*p.out
		}
	}
	return 0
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
		mode := "persistent"
		if s.TempWorkspace {
			mode = "temp"
		}
		fmt.Printf("    %s  %s  %s  %s\n",
			bold(s.ID),
			dim(fmt.Sprintf("%d msgs", msgCount)),
			dim(s.Model),
			dim(fmt.Sprintf("%v ago", age)),
		)
		if s.WorkspacePath != "" {
			fmt.Printf("      %s %s  %s %s\n", dim("workspace:"), dim(s.WorkspacePath), dim("mode:"), dim(mode))
		}
	}
}

func (r *REPL) resumeSession(id string) {
	session, err := loadSession(id)
	if err != nil {
		fmt.Printf("  %s\n", red("Failed to load session: "+err.Error()))
		return
	}
	r.session = session
	if session.WorkspacePath != "" {
		r.workDir = session.WorkspacePath
		r.rebuildRegistry()
	}
	r.model = session.Model
	r.provName = session.Provider
	r.tempWorkspace = session.TempWorkspace
	r.keepTempOnExit = session.KeepTempOnExit
	r.ensureMemoryTree()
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

func loadOrchestratorHTMLInput(workDir, input string) (string, error) {
	trimmed := strings.TrimSpace(input)
	if trimmed == "" {
		return "", fmt.Errorf("html input is empty")
	}

	if strings.Contains(trimmed, "<") && strings.Contains(trimmed, ">") {
		return trimmed, nil
	}

	candidates := []string{trimmed}
	if !filepath.IsAbs(trimmed) {
		candidates = append(candidates, filepath.Join(workDir, trimmed))
	}

	for _, c := range candidates {
		data, err := os.ReadFile(c)
		if err == nil {
			return string(data), nil
		}
		if !os.IsNotExist(err) {
			return "", fmt.Errorf("failed reading html file %s: %w", c, err)
		}
	}

	return "", fmt.Errorf("html file not found: %s", trimmed)
}

func formatSessionStatus(status, phase string) string {
	label := phase
	if status != "" && status != phase {
		label = phase + "/" + status
	}
	switch {
	case strings.Contains(phase, "done") || strings.Contains(status, "completed"):
		return green(label)
	case strings.Contains(status, "recovered") || strings.Contains(status, "discovered"):
		return yellow(label)
	case strings.Contains(phase, "requires_human"):
		return red(label)
	case strings.Contains(phase, "executing") || strings.Contains(status, "running"):
		return cyan(label)
	default:
		return dim(label)
	}
}

func formatKanbanMetadata(meta map[string]interface{}) string {
	if len(meta) == 0 {
		return "(no metadata)"
	}
	keys := make([]string, 0, len(meta))
	for k := range meta {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%v", k, meta[k]))
	}
	return strings.Join(parts, " ")
}

func runOrchestratorConversation(ctx context.Context, cfg *config.Config, msgBus *bus.MessageBusv2, orch *orchestrator.Orchestrator, initialSessionID string, traceEnabled bool, htmlSeed string) {
	fmt.Println()
	fmt.Println(boldCyan("  ╔══════════════════════════════════════════════╗"))
	fmt.Println(boldCyan("  ║") + bold("      Orchestrator • Conversational Trace      ") + boldCyan("║"))
	fmt.Println(boldCyan("  ╚══════════════════════════════════════════════╝"))
	fmt.Println()
	fmt.Printf("  %s %s\n", dim("workspace:"), cfg.Workspace.BasePath)
	fmt.Printf("  %s %t\n", dim("trace:"), traceEnabled)
	fmt.Println(dim("  Commands: /new <html-file|raw-html>, /list, /resume <id>, /session, /trace <on|off>, /quit"))
	fmt.Println(dim("  Any other input is sent to the active orchestrator session."))
	fmt.Println()

	var mu sync.RWMutex
	currentSessionID := strings.TrimSpace(initialSessionID)
	traceOn := traceEnabled

	traceCtx, traceCancel := context.WithCancel(ctx)
	defer traceCancel()

	// Helper to publish an inbound message via bus v2.
	publishInbound := func(sessionID, content string) {
		_ = msgBus.PublishInbound(ctx, bus.InboundMessage{
			Channel:    "cli",
			ChatID:     sessionID,
			Content:    content,
			SessionKey: sessionID,
		})
	}

	// Outbound trace listener
	go func() {
		for {
			msg, ok := msgBus.SubscribeOutbound(traceCtx)
			if !ok {
				return
			}
			mu.RLock()
			sid := currentSessionID
			trace := traceOn
			mu.RUnlock()
			if !trace {
				continue
			}
			if sid != "" && sid != msg.ChatID {
				continue
			}
			fmt.Printf("\n%s %s %s\n", cyan("[outbound]"), dim(msg.ChatID), msg.Content)
			fmt.Print(boldGreen("❯ "))
		}
	}()

	// Agent trace listener
	go func() {
		for {
			msg, ok := msgBus.SubscribeAgent(traceCtx)
			if !ok {
				return
			}
			mu.RLock()
			sid := currentSessionID
			trace := traceOn
			mu.RUnlock()
			if !trace {
				continue
			}
			if sid != "" && sid != msg.SessionID {
				continue
			}
			meta := ""
			if len(msg.Metadata) > 0 {
				meta = " " + dim(formatKanbanMetadata(msg.Metadata))
			}
			fmt.Printf("\n%s %s %s %s%s\n", yellow("[agent]"), dim(msg.SessionID), bold(msg.AgentID), msg.Content, meta)
			fmt.Print(boldGreen("❯ "))
		}
	}()

	// Kanban trace listener
	go func() {
		for {
			msg, ok := msgBus.SubscribeKanban(traceCtx)
			if !ok {
				return
			}
			mu.RLock()
			sid := currentSessionID
			trace := traceOn
			mu.RUnlock()
			if !trace {
				continue
			}
			if sid != "" && sid != msg.SessionID {
				continue
			}
			fmt.Printf("\n%s %s %s\n", magenta("[kanban]"), dim(msg.SessionID), dim(formatKanbanMetadata(msg.Metadata)))
			fmt.Print(boldGreen("❯ "))
		}
	}()

	if htmlSeed != "" {
		html, err := loadOrchestratorHTMLInput(cfg.Workspace.BasePath, htmlSeed)
		if err != nil {
			fmt.Printf("  %s\n", red(err.Error()))
		} else {
			sid, err := orch.CreateSession(ctx, html)
			if err != nil {
				fmt.Printf("  %s\n", red("Failed to create session: "+err.Error()))
			} else {
				mu.Lock()
				currentSessionID = sid
				mu.Unlock()
				fmt.Printf("  %s session=%s\n", green("Created session"), bold(sid))
				publishInbound(sid, "start")
			}
		}
	}

	scanner := bufio.NewScanner(os.Stdin)
	for {
		fmt.Print(boldGreen("❯ "))
		if !scanner.Scan() {
			return
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}

		switch {
		case line == "/quit" || line == "/exit" || line == "/q":
			fmt.Println(dim("  Goodbye!"))
			return
		case line == "/session":
			mu.RLock()
			sid := currentSessionID
			mu.RUnlock()
			if sid == "" {
				fmt.Println(dim("  No active session. Use /new <html-file|raw-html>."))
			} else {
				fmt.Printf("  Active session: %s\n", bold(sid))
			}
		case strings.HasPrefix(line, "/trace"):
			parts := strings.Fields(line)
			if len(parts) < 2 {
				mu.RLock()
				trace := traceOn
				mu.RUnlock()
				fmt.Printf("  Trace: %t\n", trace)
				continue
			}
			switch strings.ToLower(parts[1]) {
			case "on", "1", "true":
				mu.Lock()
				traceOn = true
				mu.Unlock()
				fmt.Println(dim("  Trace enabled."))
			case "off", "0", "false":
				mu.Lock()
				traceOn = false
				mu.Unlock()
				fmt.Println(dim("  Trace disabled."))
			default:
				fmt.Println(dim("  Usage: /trace <on|off>"))
			}
		case line == "/list":
			sessions, err := orch.ListSessions(ctx)
			if err != nil {
				fmt.Printf("  %s\n", red("Failed to list sessions: "+err.Error()))
				continue
			}
			if len(sessions) == 0 {
				fmt.Println(dim("  No sessions found. Use /new <html-file> to create one."))
				continue
			}
			fmt.Printf("  %s\n", bold(fmt.Sprintf("%d session(s):", len(sessions))))
			for _, s := range sessions {
				mu.RLock()
				active := s.ID == currentSessionID
				mu.RUnlock()
				marker := " "
				if active {
					marker = green("▸")
				}
				fmt.Printf("  %s %s  %s  loops=%d/%d  %s\n",
					marker, bold(s.ID[:12]+"…"),
					formatSessionStatus(s.Status, s.CurrentPhase),
					s.LoopCount, s.MaxLoops,
					dim(s.UpdatedAt.Format("Jan 02 15:04")),
				)
			}
		case strings.HasPrefix(line, "/resume"):
			idArg := strings.TrimSpace(strings.TrimPrefix(line, "/resume"))
			if idArg == "" {
				fmt.Println(dim("  Usage: /resume <session-id-or-prefix>"))
				continue
			}
			// Support prefix matching
			sessions, _ := orch.ListSessions(ctx)
			var match string
			var matches int
			for _, s := range sessions {
				if strings.HasPrefix(s.ID, idArg) {
					match = s.ID
					matches++
				}
			}
			if matches == 0 {
				fmt.Printf("  %s\n", red("No session found matching: "+idArg))
				continue
			}
			if matches > 1 {
				fmt.Printf("  %s\n", red("Ambiguous prefix — matches "+fmt.Sprintf("%d", matches)+" sessions. Be more specific."))
				continue
			}
			mu.Lock()
			currentSessionID = match
			mu.Unlock()
			fmt.Printf("  %s session=%s\n", green("Resumed"), bold(match))
			fmt.Println(dim("  Type 'proceed' to re-run the workflow, or send any message."))
		case strings.HasPrefix(line, "/new "):
			htmlArg := strings.TrimSpace(strings.TrimPrefix(line, "/new"))
			html, err := loadOrchestratorHTMLInput(cfg.Workspace.BasePath, htmlArg)
			if err != nil {
				fmt.Printf("  %s\n", red(err.Error()))
				continue
			}
			sid, err := orch.CreateSession(ctx, html)
			if err != nil {
				fmt.Printf("  %s\n", red("Failed to create session: "+err.Error()))
				continue
			}
			mu.Lock()
			currentSessionID = sid
			mu.Unlock()
			fmt.Printf("  %s session=%s\n", green("Created session"), bold(sid))
			publishInbound(sid, "start")
		default:
			mu.RLock()
			sid := currentSessionID
			mu.RUnlock()
			if sid == "" {
				fmt.Println(dim("  No active session. Use /new <html-file|raw-html> first."))
				continue
			}
			publishInbound(sid, line)
		}
	}
}

// ── Main ─────────────────────────────────────────────────────

func main() {
	fs := flag.NewFlagSet("uistudiocli", flag.ExitOnError)
	modelFlag := fs.String("model", "", "Model name to use (overrides config)")
	providerFlag := fs.String("provider", "", "Provider name to use (overrides config)")
	autoAcceptFlag := fs.Bool("auto-accept", false, "Auto-approve all tool calls")
	verboseFlag := fs.Bool("verbose", false, "Show verbose tool output")
	resumeFlag := fs.String("resume", "", "Resume a saved session by ID")
	tempWorkspaceFlag := fs.Bool("temp-workspace", false, "Run session in a temporary workspace")
	keepTempFlag := fs.Bool("keep-temp", false, "Keep temporary workspace on exit")
	liveMemoryFlag := fs.Bool("live-memory", false, "Render memory tree after each assistant response")
	orchestratorFlag := fs.Bool("orchestrator", false, "Launch orchestrator API server mode from CLI")
	orchestratorServerFlag := fs.Bool("orchestrator-server", false, "Run orchestrator HTTP API server (use with --orchestrator)")
	orchestratorAddrFlag := fs.String("orchestrator-addr", "", "Override orchestrator server listen address")
	orchestratorSessionFlag := fs.String("orchestrator-session", "", "Attach conversational trace to an existing orchestrator session ID")
	orchestratorTraceFlag := fs.Bool("orchestrator-trace", true, "Show live orchestrator bus traces in conversational mode")
	orchestratorHTMLFlag := fs.String("orchestrator-html", "", "Session bootstrap HTML (raw string or file path) for conversational mode")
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

	// Initialise OpenTelemetry tracing
	tracingCtx := context.Background()
	shutdownTracing, err := tracing.Init(tracingCtx, tracing.Config{
		Enabled:      cfg.Tracing.Enabled,
		Exporter:     cfg.Tracing.Exporter,
		OTLPEndpoint: cfg.Tracing.OTLPEndpoint,
		OTLPInsecure: cfg.Tracing.OTLPInsecure,
		ServiceName:  cfg.Tracing.ServiceName,
		SampleRate:   cfg.Tracing.SampleRate,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, red("Error: ")+"Failed to init tracing: %v\n", err)
		os.Exit(1)
	}
	defer shutdownTracing(tracingCtx)

	if *orchestratorFlag {
		msgBus := bus.NewMessageBusv2()
		defer msgBus.Close()
		wsManager := workspace.NewManager(cfg.Workspace.BasePath)
		orch := orchestrator.New(cfg, msgBus, wsManager)

		if !*orchestratorServerFlag {
			runOrchestratorConversation(context.Background(), cfg, msgBus, orch, *orchestratorSessionFlag, *orchestratorTraceFlag, *orchestratorHTMLFlag)
			return
		}

		srv := server.New(cfg, msgBus, orch)

		addr := cfg.Server.Address
		if *orchestratorAddrFlag != "" {
			addr = *orchestratorAddrFlag
		}

		ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
		defer cancel()

		go func() {
			log.Printf("Orchestrator server listening on %s", addr)
			if err := srv.Listen(addr); err != nil {
				log.Fatalf("orchestrator server: %v", err)
			}
		}()

		<-ctx.Done()
		_ = srv.Shutdown()
		return
	}

	workDir, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(os.Stderr, red("Error: ")+"Failed to get working directory: %v\n", err)
		os.Exit(1)
	}

	repl, err := newREPL(cfg, workDir, *modelFlag, *providerFlag, *autoAcceptFlag, *verboseFlag, *tempWorkspaceFlag, *keepTempFlag, *liveMemoryFlag, *resumeFlag)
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
		repl.updateMemory("user", *promptFlag)
		fmt.Println()
		repl.runAgent(ctx, *promptFlag, *autoAcceptFlag)
		fmt.Println()
		repl.session.WorkspacePath = repl.workDir
		repl.session.TempWorkspace = repl.tempWorkspace
		repl.session.KeepTempOnExit = repl.keepTempOnExit
		_ = saveSession(repl.session)
		repl.cleanupWorkspaceOnExit()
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
		repl.updateMemory("user", prompt)
		fmt.Println()
		repl.runAgent(ctx, prompt, *autoAcceptFlag)
		fmt.Println()
		repl.session.WorkspacePath = repl.workDir
		repl.session.TempWorkspace = repl.tempWorkspace
		repl.session.KeepTempOnExit = repl.keepTempOnExit
		_ = saveSession(repl.session)
		repl.cleanupWorkspaceOnExit()
		return
	}

	// Interactive REPL
	repl.run(ctx)
}
