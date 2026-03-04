package orchestrator

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/nambui/coding-platform/internal/agents"
	"github.com/nambui/coding-platform/internal/agents/analyzer_agent"
	"github.com/nambui/coding-platform/internal/agents/frontend_agent"
	"github.com/nambui/coding-platform/internal/agents/reviewer_agent"
	"github.com/nambui/coding-platform/internal/agents/tester_agent"
	"github.com/nambui/coding-platform/internal/bus"
	"github.com/nambui/coding-platform/internal/config"
	"github.com/nambui/coding-platform/internal/provider"
	"github.com/nambui/coding-platform/internal/tools"
	"github.com/nambui/coding-platform/internal/tracing"
	"github.com/nambui/coding-platform/internal/types"
	"github.com/nambui/coding-platform/internal/workspace"
)

// feedbackRegex matches sentiment terms with named capture groups for positive, negative and backtracking intents.
var feedbackRegex = regexp.MustCompile(
	`(?i)\b(?:` +
		`(?P<positive>good|great|awesome|perfect|excellent|looks good|well done|nice|correct|approved|lgtm|proceed|yes|y|ok|okay|sure|fine|accept|love it|love this|wonderful|brilliant|superb|solid|clean|neat)|` +
		`(?P<negative>bad|terrible|wrong|incorrect|no|nope|fail|failed|issue|bug|error|broken|awful|poor|horrible|ugly|messy|not right|doesn't work|not working|fix this|change this|redo)|` +
		`(?P<backtrack>revert|undo|back|previous|go back|rollback|stop|cancel|abandon|discard|start over|reset|restart)` +
		`)\b`,
)

// userMemorySummarizationPrompt is the system prompt used when extracting preferences from user feedback.
const userMemorySummarizationPrompt = `You are a preference extractor for a coding assistant. 
Analyze the user's feedback message and extract key information.

Classify the overall intent as one of: [POSITIVE], [NEGATIVE], or [BACKTRACK]
Then extract any actionable preferences, opinions, or constraints the user expressed.

Response format (JSON):
{
  "intent": "[POSITIVE|NEGATIVE|BACKTRACK]",
  "summary": "A single sentence summarizing the user's feedback",
  "preferences": ["list", "of", "extracted", "preferences"]
}`

// projectMemorySummarizationPrompt is used for the project memory tracklist.
const projectMemorySummarizationPrompt = `You are a project historian for a coding assistant.
You maintain a tracklist of what agents have done, what prompts were used, steps taken, and user preferences.

Summarize the conversation history below into a concise project tracklist.

Format your response as a Markdown bullet list covering:
- Agent actions and their outcomes
- User instructions and prompts
- Key decisions and preferences established
- Current project state
`

// SessionState tracks the state of an active coding session
type SessionState struct {
	ID              string                 `json:"id"`
	WorkspacePath   string                 `json:"workspace_path"`
	CurrentPhase    string                 `json:"current_phase"`
	LoopCount       int                    `json:"loop_count"`
	MaxLoops        int                    `json:"max_loops"`
	Status          string                 `json:"status"`
	HTMLContent     string                 `json:"html_content,omitempty"`
	Tasks           []*types.Task          `json:"tasks"`
	TokenUsage      []TokenUsage           `json:"token_usage"`
	UserMemory      *types.MemoryNode      `json:"user_memory,omitempty"`
	ProjectMemory   *types.MemoryNode      `json:"project_memory,omitempty"`
	DependencyGraph *types.DependencyGraph `json:"dependency_graph,omitempty"`
	CreatedAt       time.Time              `json:"created_at"`
	UpdatedAt       time.Time              `json:"updated_at"`
}

// TokenUsage represents cumulative token usage for a source (agent or total).
type TokenUsage struct {
	Source           string  `json:"source"`
	Provider         string  `json:"provider"`
	Model            string  `json:"model"`
	PromptTokens     int     `json:"prompt_tokens"`
	CompletionTokens int     `json:"completion_tokens"`
	TotalTokens      int     `json:"total_tokens"`
	CostUSD          float64 `json:"cost_usd"`
}

// SessionSummary is a compact view used by CLI/API listings.
type SessionSummary struct {
	ID            string    `json:"id"`
	WorkspacePath string    `json:"workspace_path"`
	CurrentPhase  string    `json:"current_phase"`
	Status        string    `json:"status"`
	LoopCount     int       `json:"loop_count"`
	MaxLoops      int       `json:"max_loops"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// CostSummary reports token/cost information with optional estimated fallback.
type CostSummary struct {
	SessionID         string  `json:"session_id"`
	Provider          string  `json:"provider"`
	Model             string  `json:"model"`
	PromptTokens      int     `json:"prompt_tokens"`
	CompletionTokens  int     `json:"completion_tokens"`
	TotalTokens       int     `json:"total_tokens"`
	ReportedCostUSD   float64 `json:"reported_cost_usd"`
	EstimatedCostUSD  float64 `json:"estimated_cost_usd"`
	CalibratedCostUSD float64 `json:"calibrated_cost_usd"`
	UsedEstimate      bool    `json:"used_estimate"`
}

// CleanupPolicy determines when a session should be cleaned up.
// A custom policy can be injected later during the build process.
type CleanupPolicy interface {
	Name() string
	ShouldCleanup(state *SessionState, now time.Time) bool
}

// NoopCleanupPolicy never cleans sessions. Use SetCleanupPolicy to inject a real policy later.
type NoopCleanupPolicy struct{}

func (NoopCleanupPolicy) Name() string { return "noop" }
func (NoopCleanupPolicy) ShouldCleanup(_ *SessionState, _ time.Time) bool {
	return false
}

// ToolGovernancePolicy controls tool availability and context budgets by agent.
type ToolGovernancePolicy struct {
	AllowedToolsByAgent  map[string][]string
	ContextBudgetByAgent map[string]int
}

func defaultToolGovernancePolicy() *ToolGovernancePolicy {
	return &ToolGovernancePolicy{
		AllowedToolsByAgent: map[string][]string{
			"analyzer":       {"read_file", "list_dir", "update_md", "dependency_graph"},
			"frontend_coder": {"read_file", "write_file", "list_dir", "update_md", "dependency_graph", "exec", "frontend_scaffold", "frontend_install", "frontend_build", "frontend_dev_check", "frontend_check_all", "frontend_lint", "frontend_test", "test_scaffold", "test_run"},
			"tester":         {"read_file", "list_dir", "update_md", "dependency_graph", "exec", "frontend_check_all", "frontend_install", "frontend_lint", "frontend_build", "frontend_test", "frontend_dev_check", "test_scaffold", "test_run", "test_coverage", "test_check_all"},
			"reviewer":       {"read_file", "list_dir", "update_md", "dependency_graph", "exec"},
		},
		ContextBudgetByAgent: map[string]int{
			"analyzer":       8192,
			"frontend_coder": 8192,
			"tester":         8192,
			"reviewer":       8192,
		},
	}
}

// Orchestrator manages the full multi-agent workflow
type Orchestrator struct {
	config            *config.Config
	bus               *bus.MessageBusv2
	workspace         *workspace.Manager
	router            *provider.Router
	toolRegistry      *tools.ToolRegistry
	analyzer          *analyzer_agent.Analyzer
	frontendCoder     *frontend_agent.FrontendCoder
	tester            *tester_agent.Tester
	reviewer          *reviewer_agent.Reviewer
	sessions          map[string]*SessionState
	stateFilePath     string
	cleanupPolicy     CleanupPolicy
	toolPolicy        *ToolGovernancePolicy
	dependencyGraphs  map[string]*types.DependencyGraph
	initialUserMemory string // Loaded from file at startup
	mu                sync.RWMutex
}

func New(cfg *config.Config, msgBus *bus.MessageBusv2, wsManager *workspace.Manager) *Orchestrator {
	router, err := provider.NewRouter(cfg)
	if err != nil {
		log.Fatalf("provider router: %v", err)
	}

	reg := tools.NewToolRegistry()
	reg.Register(tools.NewReadFileTool(cfg.Workspace.BasePath))
	reg.Register(tools.NewWriteFileTool(cfg.Workspace.BasePath))
	reg.Register(tools.NewListDirTool(cfg.Workspace.BasePath))
	reg.Register(tools.NewDependencyGraphTool(cfg.Workspace.BasePath))
	reg.Register(tools.NewErrorStackTool())
	reg.Register(tools.NewExecToolWithConfig(cfg.Workspace.BasePath, true, cfg))

	// Pre-built frontend tools — generators & checkers that replace raw exec calls.
	reg.Register(tools.NewFrontendScaffoldTool(cfg.Workspace.BasePath))
	reg.Register(tools.NewFrontendInstallTool(cfg.Workspace.BasePath))
	reg.Register(tools.NewFrontendLintTool(cfg.Workspace.BasePath))
	reg.Register(tools.NewFrontendBuildTool(cfg.Workspace.BasePath))
	reg.Register(tools.NewFrontendTestTool(cfg.Workspace.BasePath))
	reg.Register(tools.NewFrontendDevCheckTool(cfg.Workspace.BasePath))
	reg.Register(tools.NewFrontendCheckAllTool(cfg.Workspace.BasePath))

	// Pre-built test tools — Jest + RTL scaffolding & execution.
	reg.Register(tools.NewTestScaffoldTool(cfg.Workspace.BasePath))
	reg.Register(tools.NewTestRunTool(cfg.Workspace.BasePath))
	reg.Register(tools.NewTestCoverageTool(cfg.Workspace.BasePath))
	reg.Register(tools.NewTestCheckAllTool(cfg.Workspace.BasePath))

	// Load initial user memory from file
	initialUserMemory := ""
	if cfg.Workspace.UserMemoryPath != "" {
		if data, err := os.ReadFile(cfg.Workspace.UserMemoryPath); err == nil {
			initialUserMemory = string(data)
			log.Printf("[orchestrator] Loaded user memory from %s", cfg.Workspace.UserMemoryPath)
		} else if !os.IsNotExist(err) {
			log.Printf("[orchestrator] Failed to read user memory file: %v", err)
		}
	}

	// Build agent options – include skills directory when configured.
	var agentOpts []agents.AgentOption
	if cfg.Workspace.SkillsPath != "" {
		agentOpts = append(agentOpts, agents.WithSkillsDir(cfg.Workspace.SkillsPath))
		log.Printf("[orchestrator] Using workspace skills from %s", cfg.Workspace.SkillsPath)
	}

	o := &Orchestrator{
		config:            cfg,
		bus:               msgBus,
		workspace:         wsManager,
		router:            router,
		toolRegistry:      reg,
		analyzer:          analyzer_agent.NewAnalyzer(router, reg, agentOpts...),
		frontendCoder:     frontend_agent.NewFrontendCoder(router, reg, agentOpts...),
		tester:            tester_agent.NewTester(router, reg, agentOpts...),
		reviewer:          reviewer_agent.NewReviewer(router, reg, agentOpts...),
		sessions:          make(map[string]*SessionState),
		stateFilePath:     filepath.Join(cfg.Workspace.BasePath, ".orchestrator", "sessions.json"),
		cleanupPolicy:     NoopCleanupPolicy{},
		toolPolicy:        defaultToolGovernancePolicy(),
		dependencyGraphs:  make(map[string]*types.DependencyGraph),
		initialUserMemory: initialUserMemory,
	}
	o.toolRegistry.SetAccessController(o)
	o.toolRegistry.SetObserver(o)
	o.applyToolPolicyToAgents()
	if err := o.loadPersistedSessions(); err != nil {
		log.Printf("[orchestrator] failed to load persisted sessions: %v", err)
	}
	o.recoverStaleSessions()
	go o.listenInbound()
	return o
}

func (o *Orchestrator) applyToolPolicyToAgents() {
	if o.toolPolicy == nil {
		return
	}
	type limiter interface{ SetContextTokenLimit(int) }
	agents := map[string]limiter{
		"analyzer":       o.analyzer,
		"frontend_coder": o.frontendCoder,
		"tester":         o.tester,
		"reviewer":       o.reviewer,
	}
	for name, a := range agents {
		if limit, ok := o.toolPolicy.ContextBudgetByAgent[name]; ok {
			a.SetContextTokenLimit(limit)
		}
	}
}

// EnablePlanner turns on planning for the named agents.
// If no names are provided, it enables planning for ALL agents.
func (o *Orchestrator) EnablePlanner(agentNames ...string) {
	agentMap := o.codingAgentMap()
	if len(agentNames) == 0 {
		for _, a := range agentMap {
			a.SetPlannerEnabled(true)
		}
		log.Printf("[orchestrator] Planner enabled for ALL agents")
		return
	}
	for _, name := range agentNames {
		if a, ok := agentMap[name]; ok {
			a.SetPlannerEnabled(true)
			log.Printf("[orchestrator] Planner enabled for %s", name)
		}
	}
}

// DisablePlanner turns off planning for the named agents.
// If no names are provided, it disables planning for ALL agents.
func (o *Orchestrator) DisablePlanner(agentNames ...string) {
	agentMap := o.codingAgentMap()
	if len(agentNames) == 0 {
		for _, a := range agentMap {
			a.SetPlannerEnabled(false)
		}
		log.Printf("[orchestrator] Planner disabled for ALL agents")
		return
	}
	for _, name := range agentNames {
		if a, ok := agentMap[name]; ok {
			a.SetPlannerEnabled(false)
			log.Printf("[orchestrator] Planner disabled for %s", name)
		}
	}
}

// codingAgentMap returns a lookup of all agents.
func (o *Orchestrator) codingAgentMap() map[string]agents.CodingAgent {
	return map[string]agents.CodingAgent{
		"analyzer":       o.analyzer,
		"frontend_coder": o.frontendCoder,
		"tester":         o.tester,
		"reviewer":       o.reviewer,
	}
}

// CreateSession initialises a new coding session
func (o *Orchestrator) CreateSession(ctx context.Context, htmlContent string) (string, error) {
	id := uuid.New().String()
	wsPath, err := o.workspace.CreateSession(id)
	if err != nil {
		return "", fmt.Errorf("create workspace: %w", err)
	}

	// Initialize User memory node, seeded from the file loaded at startup
	userMemory := &types.MemoryNode{
		Level:          types.MemoryLevelUser,
		Summary:        o.initialUserMemory,
		RecentActivity: []types.Message{},
		TokenThreshold: 2048,
		PromptTemplate: userMemorySummarizationPrompt,
	}

	// Initialize Project memory node as a child of User memory
	projectMemory := &types.MemoryNode{
		Level:          types.MemoryLevelProject,
		Summary:        "",
		RecentActivity: []types.Message{},
		TokenThreshold: 8192,
		PromptTemplate: projectMemorySummarizationPrompt,
	}
	userMemory.SubNodes = append(userMemory.SubNodes, projectMemory)

	state := &SessionState{
		ID:            id,
		WorkspacePath: wsPath,
		CurrentPhase:  "initialization",
		MaxLoops:      1000,
		Status:        "created",
		HTMLContent:   htmlContent,
		Tasks:         o.defaultTasks(id),
		TokenUsage:    o.defaultTokenUsage(),
		UserMemory:    userMemory,
		ProjectMemory: projectMemory,
		DependencyGraph: &types.DependencyGraph{
			WorkspacePath: wsPath,
			UpdatedAt:     time.Now(),
			Nodes:         []types.GraphNode{},
			Edges:         []types.GraphEdge{},
		},
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}

	o.mu.Lock()
	o.sessions[id] = state
	o.dependencyGraphs[id] = state.DependencyGraph
	o.persistSessionsLocked()
	o.mu.Unlock()

	o.appendOrchestratorLog(id, "Session created")
	o.publishKanban(id, map[string]interface{}{"action": "session_created", "status": "initialized"})
	return id, nil
}

// GetSession returns session state
func (o *Orchestrator) GetSession(_ context.Context, id string) (*SessionState, error) {
	o.mu.RLock()
	defer o.mu.RUnlock()
	s, ok := o.sessions[id]
	if !ok {
		return nil, fmt.Errorf("session not found: %s", id)
	}
	return s, nil
}

// GetTasks returns tasks for a session
func (o *Orchestrator) GetTasks(_ context.Context, id string) ([]*types.Task, error) {
	o.mu.RLock()
	defer o.mu.RUnlock()
	s, ok := o.sessions[id]
	if !ok {
		return nil, fmt.Errorf("session not found: %s", id)
	}
	return s.Tasks, nil
}

// ListSessions returns a compact list of all persisted orchestrator sessions.
func (o *Orchestrator) ListSessions(_ context.Context) ([]SessionSummary, error) {
	o.mu.RLock()
	defer o.mu.RUnlock()
	items := make([]SessionSummary, 0, len(o.sessions))
	for _, s := range o.sessions {
		if s == nil {
			continue
		}
		items = append(items, SessionSummary{
			ID:            s.ID,
			WorkspacePath: s.WorkspacePath,
			CurrentPhase:  s.CurrentPhase,
			Status:        s.Status,
			LoopCount:     s.LoopCount,
			MaxLoops:      s.MaxLoops,
			CreatedAt:     s.CreatedAt,
			UpdatedAt:     s.UpdatedAt,
		})
	}
	return items, nil
}

// GetMemoryTree returns a clone of the session memory hierarchy rooted at user memory.
func (o *Orchestrator) GetMemoryTree(_ context.Context, id string) (*types.MemoryNode, error) {
	o.mu.RLock()
	defer o.mu.RUnlock()
	s, ok := o.sessions[id]
	if !ok {
		return nil, fmt.Errorf("session not found: %s", id)
	}
	if s.UserMemory == nil {
		return nil, fmt.Errorf("memory tree not initialized for session: %s", id)
	}
	return cloneMemoryNode(s.UserMemory), nil
}

// GetDependencyGraph returns the session dependency graph snapshot.
func (o *Orchestrator) GetDependencyGraph(_ context.Context, id string) (*types.DependencyGraph, error) {
	o.mu.RLock()
	defer o.mu.RUnlock()
	if _, ok := o.sessions[id]; !ok {
		return nil, fmt.Errorf("session not found: %s", id)
	}
	g, ok := o.dependencyGraphs[id]
	if !ok || g == nil {
		return &types.DependencyGraph{WorkspacePath: o.config.Workspace.BasePath, UpdatedAt: time.Now()}, nil
	}
	clone := *g
	clone.Nodes = append([]types.GraphNode(nil), g.Nodes...)
	clone.Edges = append([]types.GraphEdge(nil), g.Edges...)
	return &clone, nil
}

// GetCostSummary returns calibrated token/cost information for a session.
func (o *Orchestrator) GetCostSummary(_ context.Context, id string) (*CostSummary, error) {
	o.mu.RLock()
	defer o.mu.RUnlock()
	s, ok := o.sessions[id]
	if !ok {
		return nil, fmt.Errorf("session not found: %s", id)
	}

	summary := &CostSummary{SessionID: id}
	for _, item := range s.TokenUsage {
		if item.Source != "total" {
			continue
		}
		summary.Provider = item.Provider
		summary.Model = item.Model
		summary.PromptTokens = item.PromptTokens
		summary.CompletionTokens = item.CompletionTokens
		summary.TotalTokens = item.TotalTokens
		summary.ReportedCostUSD = item.CostUSD
		break
	}

	estimated := estimateModelCostUSD(summary.Model, summary.PromptTokens, summary.CompletionTokens)
	summary.EstimatedCostUSD = estimated
	summary.CalibratedCostUSD = summary.ReportedCostUSD
	if summary.CalibratedCostUSD <= 0 && estimated > 0 {
		summary.CalibratedCostUSD = estimated
		summary.UsedEstimate = true
	}
	return summary, nil
}

func estimateModelCostUSD(model string, promptTokens, completionTokens int) float64 {
	// TODO: This is not accurate and just placeholder
	pricingPerM := map[string]struct{ in, out float64 }{
		"claude-3.5-sonnet": {in: 3.0, out: 15.0},
		"claude-3.7-sonnet": {in: 3.0, out: 15.0},
		"claude-4.6-sonnet": {in: 3.0, out: 15.0},
		"claude-4.5-opus":   {in: 9.0, out: 45.0},
	}
	m := strings.ToLower(strings.TrimSpace(model))
	for key, p := range pricingPerM {
		if strings.Contains(m, key) {
			return (float64(promptTokens)/1_000_000.0)*p.in + (float64(completionTokens)/1_000_000.0)*p.out
		}
	}
	return 0
}

// listenInbound routes inbound messages to the appropriate phase handler
func (o *Orchestrator) listenInbound() {
	ctx := context.Background()
	for {
		msg, ok := o.bus.ConsumeInbound(ctx)
		if !ok {
			return
		}
		go o.routeMessage(context.Background(), msg)
	}
}

func (o *Orchestrator) routeMessage(ctx context.Context, msg bus.InboundMessage) {
	sessionID := msg.SessionKey
	if sessionID == "" {
		sessionID = msg.ChatID
	}

	o.mu.RLock()
	state, ok := o.sessions[sessionID]
	o.mu.RUnlock()
	if !ok {
		o.publishOutbound(sessionID, "Session not found")
		return
	}

	switch state.CurrentPhase {
	case "initialization":
		o.phaseAnalyze(ctx, state)
	case "confirmation_pending":
		o.phaseConfirm(ctx, state, msg.Content)
	case "executing":
		o.publishOutbound(sessionID, "Execution in progress…")
	case "awaiting_user_review":
		o.phaseUserReview(ctx, state, msg.Content)
	case "requires_human":
		o.phaseUserReview(ctx, state, msg.Content)
	case "done":
		o.publishOutbound(sessionID, "Session is complete. Start a new session for another task.")
	default:
		o.publishOutbound(sessionID, fmt.Sprintf("Unknown phase: %s", state.CurrentPhase))
	}
}

// phaseAnalyze runs the Analyzer agent
func (o *Orchestrator) phaseAnalyze(ctx context.Context, state *SessionState) {
	o.setPhase(state, "analyzing")
	o.setTaskStatus(state.ID, "analyze", types.TaskStatusTesting, "Analyzing HTML input")
	o.publishAgent(state.ID, "analyzer", "Analysing HTML…", nil)
	o.publishOutbound(state.ID, "🔍 Analysing your HTML…")

	go func() {
		analyzeCtx, analyzeSpan := tracing.StartPhaseSpan(ctx, state.ID, "analyze")
		defer analyzeSpan.End()

		// Persist the original HTML so every downstream agent can reference it.
		if err := o.workspace.WriteMDFile(state.ID, ".agents/original-design.html", state.HTMLContent); err != nil {
			log.Printf("[orchestrator] failed to save original HTML: %v", err)
		}

		result, err := o.analyzer.Analyze(analyzeCtx, &analyzer_agent.AnalyzerContext{SessionID: state.ID, HTML: state.HTMLContent})
		if err != nil {
			o.setTaskStatus(state.ID, "analyze", types.TaskStatusFailed, err.Error())
			o.publishOutbound(state.ID, fmt.Sprintf("Analysis failed: %v", err))
			o.setPhase(state, "initialization")
			return
		}
		if err := o.requireReport(state.ID, ".agents/analyzer-output.md", "# Analyzer Output"); err != nil {
			o.setTaskStatus(state.ID, "analyze", types.TaskStatusFailed, err.Error())
			o.publishOutbound(state.ID, fmt.Sprintf("Analysis report missing/invalid: %v", err))
			o.setPhase(state, "initialization")
			return
		}
		o.recordUsage(state.ID, "analyzer", result.Usage)
		o.setTaskStatus(state.ID, "analyze", types.TaskStatusDone, "Analysis complete")
		o.setPhase(state, "confirmation_pending")
		o.publishAgent(state.ID, "analyzer", "Analysis complete", nil)
		o.publishOutbound(state.ID, "✅ Analysis complete! Implementation blueprint written to analyzer-output.md.\n\nType **proceed** to start generating the application.")
	}()
}

// phaseConfirm handles user confirmation before execution
func (o *Orchestrator) phaseConfirm(ctx context.Context, state *SessionState, content string) {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		o.publishOutbound(state.ID, "📝 Please share your thoughts on the generated output before we continue.")
		return
	}

	o.publishOutbound(state.ID, "💬 Processing your feedback…")
	switch content {
	case "proceed", "yes", "y":
		o.setPhase(state, "executing")
		o.setStatus(state, "running")
		o.appendOrchestratorLog(state.ID, "User confirmed — starting execution")
		o.publishOutbound(state.ID, "🚀 Starting artifact generation…")
		go o.runWorkflow(ctx, state)
	default:
		o.publishOutbound(state.ID, "Type **proceed** when you are ready to generate.")
	}
}

// phaseUserReview handles user feedback after generation, enforcing a comment and extracting memory.
func (o *Orchestrator) phaseUserReview(ctx context.Context, state *SessionState, content string) {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		o.publishOutbound(state.ID, "📝 Please share your thoughts on the generated output before we continue.")
		return
	}

	o.publishOutbound(state.ID, "💬 Processing your feedback…")

	// Check if feedback contains sentiment terms via fuzzy match
	match := feedbackRegex.FindStringSubmatch(trimmed)
	if match == nil {
		// No sentiment detected — treat as positive, record raw and proceed
		o.recordUserFeedback(state, trimmed, "POSITIVE", trimmed)
		o.setPhase(state, "done")
		o.setStatus(state, "completed")
		o.publishOutbound(state.ID, "✅ Thank you! Feedback recorded.")
		return
	}

	// Determine which group matched
	groupNames := feedbackRegex.SubexpNames()
	matchedGroup := ""
	for i, name := range groupNames {
		if i < len(match) && match[i] != "" && name != "" {
			matchedGroup = name
			break
		}
	}

	// Pass to LLM for semantic extraction
	log.Printf("[orchestrator] Fuzzy match detected group=%s for session=%s, running semantic extraction…", matchedGroup, state.ID)

	extractionMsgs := []types.Message{
		{Role: "system", Content: userMemorySummarizationPrompt},
		{Role: "user", Content: trimmed},
	}

	providerName := o.config.LLM.DefaultProvider
	providerCfg, _ := o.config.LLM.Providers[providerName]

	resp, err := o.router.Chat(ctx, providerName, extractionMsgs, nil, providerCfg.Model, map[string]interface{}{"temperature": 0.3})
	if err != nil {
		log.Printf("[orchestrator] Semantic extraction failed: %v", err)
		// Fall back: record raw and proceed
		o.recordUserFeedback(state, trimmed, strings.ToUpper(matchedGroup), trimmed)
	} else {
		o.recordUserFeedback(state, trimmed, strings.ToUpper(matchedGroup), resp.Content)
	}

	// Route based on detected intent
	switch matchedGroup {
	case "backtrack":
		o.setPhase(state, "executing")
		o.setStatus(state, "running")
		o.publishOutbound(state.ID, "⏪ Understood — reverting and re-running the workflow with your feedback…")
		go o.runWorkflow(ctx, state)
	case "negative":
		o.setPhase(state, "executing")
		o.setStatus(state, "running")
		o.publishOutbound(state.ID, "🔧 Got it — applying fixes based on your feedback…")
		go o.runWorkflow(ctx, state)
	default: // positive
		o.setPhase(state, "done")
		o.setStatus(state, "completed")
		o.publishOutbound(state.ID, "✅ Great! Feedback recorded. Session complete.")
	}
}

// recordUserFeedback appends user feedback to the UserMemory node and persists it.
func (o *Orchestrator) recordUserFeedback(state *SessionState, rawContent, intent, extracted string) {
	o.mu.Lock()
	defer o.mu.Unlock()

	if state.UserMemory == nil {
		state.UserMemory = &types.MemoryNode{
			Level:          types.MemoryLevelUser,
			TokenThreshold: 2000,
			PromptTemplate: userMemorySummarizationPrompt,
		}
	}

	entry := fmt.Sprintf("[%s] %s\nExtracted: %s", intent, rawContent, extracted)
	state.UserMemory.RecentActivity = append(state.UserMemory.RecentActivity, types.Message{
		Role:    "user",
		Content: entry,
	})
	state.UserMemory.TokenCount += len(strings.Fields(entry)) // rough token estimate

	// Write to persistent user memory file
	if o.config.Workspace.UserMemoryPath != "" {
		dir := filepath.Dir(o.config.Workspace.UserMemoryPath)
		_ = os.MkdirAll(dir, 0755)
		line := fmt.Sprintf("\n- **%s** `%s`: %s", time.Now().Format("2006-01-02 15:04"), intent, extracted)
		if existing, err := os.ReadFile(o.config.Workspace.UserMemoryPath); err == nil {
			_ = os.WriteFile(o.config.Workspace.UserMemoryPath, append(existing, []byte(line)...), 0644)
		} else {
			_ = os.WriteFile(o.config.Workspace.UserMemoryPath, []byte("# User Memory\n"+line), 0644)
		}
	}

	o.appendOrchestratorLog(state.ID, fmt.Sprintf("User feedback recorded: intent=%s", intent))
	state.UpdatedAt = time.Now()
	o.persistSessionsLocked()
}

// recordProjectActivity appends a project-level activity entry and triggers summarization if needed.
func (o *Orchestrator) recordProjectActivity(ctx context.Context, state *SessionState, agentName, description string) {
	o.mu.Lock()

	if state.ProjectMemory == nil {
		state.ProjectMemory = &types.MemoryNode{
			Level:          types.MemoryLevelProject,
			TokenThreshold: 8192,
			PromptTemplate: projectMemorySummarizationPrompt,
		}
	}

	entry := fmt.Sprintf("[%s] %s: %s", time.Now().Format("15:04:05"), agentName, description)
	state.ProjectMemory.RecentActivity = append(state.ProjectMemory.RecentActivity, types.Message{
		Role:    "assistant",
		Content: entry,
	})
	state.ProjectMemory.TokenCount += len(strings.Fields(entry))
	tokenCount := state.ProjectMemory.TokenCount
	threshold := state.ProjectMemory.TokenThreshold
	state.UpdatedAt = time.Now()
	o.persistSessionsLocked()

	o.mu.Unlock()

	// Proactive project memory summarization
	if tokenCount > threshold {
		log.Printf("[orchestrator] Project memory threshold exceeded (%d > %d), summarizing…", tokenCount, threshold)
		o.summarizeProjectMemory(ctx, state)
	}
}

// readAgentReport reads a session MD file, returning "" on error (non-fatal).
func (o *Orchestrator) readAgentReport(sessionID, relPath string) string {
	content, err := o.workspace.ReadMDFile(sessionID, relPath)
	if err != nil {
		return ""
	}
	return content
}

// frontendCheckResult holds the outcome of an orchestrator-driven frontend_check_all verification.
type frontendCheckResult struct {
	passed  bool
	output  string // full markdown table for agent context
	summary string // short one-liner for logs
}

// runFrontendCheckAll executes the frontend_check_all tool directly and returns structured results.
// This is the orchestrator's build verification gate — it runs OUTSIDE the agent loop.
func (o *Orchestrator) runFrontendCheckAll(ctx context.Context, sessionID string) frontendCheckResult {
	tool := tools.NewFrontendCheckAllTool(o.config.Workspace.BasePath)
	result := tool.Execute(ctx, map[string]any{"session_id": sessionID})
	if result == nil {
		return frontendCheckResult{passed: false, output: "frontend_check_all returned nil", summary: "nil result"}
	}
	output := result.ForLLM
	passed := !result.IsError
	summary := "passed"
	if !passed {
		// Extract the summary line from the markdown table.
		for _, line := range strings.Split(output, "\n") {
			if strings.Contains(line, "**Summary:**") {
				summary = strings.TrimSpace(line)
				break
			}
		}
	}
	return frontendCheckResult{passed: passed, output: output, summary: summary}
}

// runWorkflow executes the full Frontend → Test → Review loop
func (o *Orchestrator) runWorkflow(ctx context.Context, state *SessionState) {
	ctx, workflowSpan := tracing.StartWorkflowSpan(ctx, state.ID)
	defer workflowSpan.End()

	// Cross-loop memory: carry forward the last report contents so agents can
	// see what they (and other agents) did in the previous iteration.
	var prevFrontendReport, prevTesterReport, prevReviewerReport string

	for state.LoopCount < state.MaxLoops {
		o.mu.Lock()
		state.LoopCount++
		state.UpdatedAt = time.Now()
		o.persistSessionsLocked()
		o.mu.Unlock()
		log.Printf("[orchestrator] session=%s loop=%d/%d", state.ID, state.LoopCount, state.MaxLoops)
		loopCtx, loopSpan := tracing.StartLoopSpan(ctx, state.ID, state.LoopCount)

		o.setTaskStatus(state.ID, "frontend", types.TaskStatusFrontend, fmt.Sprintf("Loop %d", state.LoopCount))
		o.publishAgent(state.ID, "frontend_coder", "Generating frontend…", map[string]interface{}{"loop": state.LoopCount})
		o.publishOutbound(state.ID, fmt.Sprintf("🧩 Loop %d — Generating frontend…", state.LoopCount))
		feCtx, feSpan := tracing.StartPhaseSpan(loopCtx, state.ID, "frontend")
		fctx := &frontend_agent.FrontendCoderContext{
			SessionID:        state.ID,
			LoopCount:        state.LoopCount,
			PriorReport:      prevFrontendReport,
			ReviewerFeedback: prevReviewerReport,
			TesterReport:     prevTesterReport,
		}
		frontendUsage, err := o.frontendCoder.Generate(feCtx, fctx)
		if err != nil {
			o.setTaskStatus(state.ID, "frontend", types.TaskStatusFailed, err.Error())
			o.publishOutbound(state.ID, fmt.Sprintf("Frontend generation failed: %v", err))
			feSpan.End()
			loopSpan.End()
			continue
		}
		o.recordUsage(state.ID, "frontend_coder", frontendUsage)
		o.ensureAgentReport(feCtx, state, "frontend_coder", ".agents/frontend-status.md", "# Frontend Status")

		// ── Build Verification Gate ──────────────────────────────────
		// Run frontend_check_all to verify the site actually works.
		// If it fails, give the frontend coder up to 2 focused fix attempts.
		const maxVerifyAttempts = 2
		buildVerified := false
		for attempt := 0; attempt < maxVerifyAttempts; attempt++ {
			checkResult := o.runFrontendCheckAll(feCtx, state.ID)
			if checkResult.passed {
				buildVerified = true
				o.publishOutbound(state.ID, "✅ Frontend build verified — all checks passed.")
				break
			}
			o.publishOutbound(state.ID, fmt.Sprintf("⚠️ Frontend build verification failed (attempt %d/%d). Requesting targeted fixes…", attempt+1, maxVerifyAttempts))
			o.appendOrchestratorLog(state.ID, fmt.Sprintf("Build verification attempt %d failed: %s", attempt+1, checkResult.summary))
			fixUsage, fixErr := o.frontendCoder.VerifyBuild(feCtx, fctx, checkResult.output)
			if fixErr != nil {
				o.appendOrchestratorLog(state.ID, fmt.Sprintf("VerifyBuild call failed: %v", fixErr))
				break
			}
			o.recordUsage(state.ID, "frontend_coder", fixUsage)
		}
		if !buildVerified {
			// Final check after all fix attempts.
			final := o.runFrontendCheckAll(feCtx, state.ID)
			buildVerified = final.passed
			if buildVerified {
				o.publishOutbound(state.ID, "✅ Frontend build verified after fixes.")
			} else {
				o.appendOrchestratorLog(state.ID, "Build verification exhausted — proceeding to tester with red build")
				o.publishOutbound(state.ID, "⚠️ Frontend build still failing after fix attempts — proceeding to tester.")
			}
		}

		if buildVerified {
			o.setTaskStatus(state.ID, "frontend", types.TaskStatusDone, "Frontend verified — build green")
		} else {
			o.setTaskStatus(state.ID, "frontend", types.TaskStatusDone, "Frontend generated — build has issues")
		}
		o.recordProjectActivity(feCtx, state, "frontend_coder", fmt.Sprintf("Frontend generated (verified=%t)", buildVerified))
		feSpan.End()

		// Snapshot the current frontend report for tester/reviewer context.
		curFrontendReport := o.readAgentReport(state.ID, ".agents/frontend-status.md")

		// --- Test ---
		o.setTaskStatus(state.ID, "testing", types.TaskStatusTesting, fmt.Sprintf("Loop %d", state.LoopCount))
		o.publishAgent(state.ID, "tester", "Running tests…", map[string]interface{}{"loop": state.LoopCount})
		o.publishOutbound(state.ID, fmt.Sprintf("🧪 Loop %d — Running tests…", state.LoopCount))
		testCtx, testSpan := tracing.StartPhaseSpan(loopCtx, state.ID, "testing")
		testResult, err := o.tester.Test(testCtx, &tester_agent.TesterContext{
			SessionID:      state.ID,
			LoopCount:      state.LoopCount,
			PriorReport:    prevTesterReport,
			FrontendStatus: curFrontendReport,
		})
		if err != nil {
			o.setTaskStatus(state.ID, "testing", types.TaskStatusFailed, err.Error())
			o.publishOutbound(state.ID, fmt.Sprintf("Tests errored: %v", err))
			testSpan.End()
			loopSpan.End()
			continue
		}
		o.recordUsage(state.ID, "tester", testResult.Usage)
		o.ensureAgentReport(testCtx, state, "tester", ".agents/tester-report.md", "# Test Report")
		testPassed, testerErr := o.evaluateTesterReport(state.ID)
		if testerErr != nil {
			o.setTaskStatus(state.ID, "testing", types.TaskStatusFailed, testerErr.Error())
			o.publishOutbound(state.ID, fmt.Sprintf("Tester report invalid: %v", testerErr))
			o.recordProjectActivity(loopCtx, state, "orchestrator", "tester report missing/invalid")
			testSpan.End()
			loopSpan.End()
			continue
		}
		if testResult.Passed != testPassed {
			o.appendOrchestratorLog(state.ID, fmt.Sprintf("Tester output mismatch (raw=%t report=%t). Using report as source of truth.", testResult.Passed, testPassed))
		}
		if testPassed {
			o.setTaskStatus(state.ID, "testing", types.TaskStatusDone, "Tests passed")
			o.recordProjectActivity(loopCtx, state, "tester", "Tests passed")
		} else {
			o.setTaskStatus(state.ID, "testing", types.TaskStatusFailed, "Tests failed")
			o.recordProjectActivity(loopCtx, state, "tester", "Tests failed")
		}
		testSpan.End()

		// --- Review ---
		curTesterReport := o.readAgentReport(state.ID, ".agents/tester-report.md")
		o.setTaskStatus(state.ID, "review", types.TaskStatusReview, "Review in progress")
		o.publishAgent(state.ID, "reviewer", "Reviewing…", nil)
		revCtx, revSpan := tracing.StartPhaseSpan(loopCtx, state.ID, "review")
		reviewResult, err := o.reviewer.Review(revCtx, &reviewer_agent.ReviewerContext{
			SessionID:    state.ID,
			LoopCount:    state.LoopCount,
			PriorReport:  prevReviewerReport,
			TesterReport: curTesterReport,
		})
		if err != nil {
			o.setTaskStatus(state.ID, "review", types.TaskStatusFailed, err.Error())
			o.publishOutbound(state.ID, fmt.Sprintf("Review failed: %v", err))
			revSpan.End()
			loopSpan.End()
			continue
		}
		o.recordUsage(state.ID, "reviewer", reviewResult.Usage)
		o.ensureAgentReport(revCtx, state, "reviewer", ".agents/reviewer-feedback.md", "# Reviewer Feedback")

		reviewReady, reviewErr := o.evaluateReviewerReport(state.ID)
		if reviewErr != nil {
			o.setTaskStatus(state.ID, "review", types.TaskStatusFailed, reviewErr.Error())
			o.publishOutbound(state.ID, fmt.Sprintf("Reviewer report invalid: %v", reviewErr))
			o.recordProjectActivity(loopCtx, state, "orchestrator", "reviewer report missing/invalid")
			revSpan.End()
			loopSpan.End()
			continue
		}
		if reviewResult.ReadyForProduction != reviewReady {
			o.appendOrchestratorLog(state.ID, fmt.Sprintf("Reviewer output mismatch (raw=%t report=%t). Using report as source of truth.", reviewResult.ReadyForProduction, reviewReady))
		}

		if reviewReady {
			o.setTaskStatus(state.ID, "review", types.TaskStatusDone, "Ready for production")
			o.recordProjectActivity(loopCtx, state, "reviewer", "Review passed — ready for production")
		} else {
			o.setTaskStatus(state.ID, "review", types.TaskStatusFailed, "Review found blocking issues")
			o.recordProjectActivity(loopCtx, state, "reviewer", "Review found blocking issues")
		}
		revSpan.End()

		// Snapshot all reports for the NEXT loop iteration's agent context.
		prevFrontendReport = o.readAgentReport(state.ID, ".agents/frontend-status.md")
		prevTesterReport = o.readAgentReport(state.ID, ".agents/tester-report.md")
		prevReviewerReport = o.readAgentReport(state.ID, ".agents/reviewer-feedback.md")

		if testPassed && reviewReady {
			o.appendOrchestratorLog(state.ID, "Orchestrator checked tester/reviewer reports and validated final result")
			o.recordProjectActivity(loopCtx, state, "orchestrator", fmt.Sprintf("Loop %d complete — all tests passed, ready for production", state.LoopCount))
			o.setPhase(state, "awaiting_user_review")
			o.setStatus(state, "awaiting_review")
			o.publishOutbound(state.ID, "✅ All tests passed — application is ready!\n\n📝 Please share your thoughts on the generated output. Your feedback will be recorded to improve future sessions.")
			o.publishKanban(state.ID, map[string]interface{}{"action": "workflow_complete", "status": "awaiting_review"})
			o.archiveReports(state.ID)
			loopSpan.End()
			return
		}

		o.recordProjectActivity(loopCtx, state, "orchestrator", fmt.Sprintf("Loop %d failed — applying fixes", state.LoopCount))
		o.publishOutbound(state.ID, fmt.Sprintf("⚠️  Tests failed (loop %d/%d). Applying fixes…", state.LoopCount, state.MaxLoops))
		loopSpan.End()
		time.Sleep(2 * time.Second)
	}

	// HitL escalation
	o.setPhase(state, "requires_human")
	o.setStatus(state, "requires_human_intervention")
	o.publishOutbound(state.ID, fmt.Sprintf(
		"🛑 Max loops (%d) reached. Please review errors in `.agents/` and provide guidance.", state.MaxLoops))
	o.publishKanban(state.ID, map[string]interface{}{"action": "human_intervention_required", "loops": state.LoopCount})
	o.maybeCleanupSession(state)
}

// summarizeProjectMemory condenses the project's RecentActivity into a Summary via LLM.
func (o *Orchestrator) summarizeProjectMemory(ctx context.Context, state *SessionState) {
	o.mu.RLock()
	if state.ProjectMemory == nil || len(state.ProjectMemory.RecentActivity) == 0 {
		o.mu.RUnlock()
		return
	}
	msgs := make([]types.Message, len(state.ProjectMemory.RecentActivity))
	copy(msgs, state.ProjectMemory.RecentActivity)
	prompt := state.ProjectMemory.PromptTemplate
	o.mu.RUnlock()

	providerName := o.config.LLM.DefaultProvider
	providerCfg, _ := o.config.LLM.Providers[providerName]

	summaryMsgs := []types.Message{{Role: "system", Content: prompt}}
	summaryMsgs = append(summaryMsgs, msgs...)

	resp, err := o.router.Chat(ctx, providerName, summaryMsgs, nil, providerCfg.Model, map[string]interface{}{"temperature": 0.3})
	if err != nil {
		log.Printf("[orchestrator] Project memory summarization failed: %v", err)
		return
	}

	o.mu.Lock()
	if state.ProjectMemory != nil {
		state.ProjectMemory.Summary = resp.Content
		state.ProjectMemory.RecentActivity = []types.Message{}
		state.ProjectMemory.TokenCount = 0
	}
	state.UpdatedAt = time.Now()
	o.persistSessionsLocked()
	o.mu.Unlock()

	log.Printf("[orchestrator] Project memory summarized for session=%s", state.ID)
}

// AllowTool enforces orchestrator policy for agent tool usage.
// Subagent names use the format "parent::sub::taskID" and inherit the parent's policy.
func (o *Orchestrator) AllowTool(agentName, toolName string, _ map[string]any) (bool, string) {
	o.mu.RLock()
	policy := o.toolPolicy
	o.mu.RUnlock()
	if policy == nil {
		return true, ""
	}

	// Subagents inherit the parent agent's tool policy.
	// Names follow: "parent_name::sub::subtask_id"
	policyAgent := agentName
	if idx := strings.Index(agentName, "::sub::"); idx >= 0 {
		policyAgent = agentName[:idx]
	}

	allowedTools, ok := policy.AllowedToolsByAgent[policyAgent]
	if !ok || len(allowedTools) == 0 {
		// Unknown agent falls back to allow-all for backward compatibility.
		return true, ""
	}
	for _, allowed := range allowedTools {
		if allowed == toolName {
			return true, ""
		}
	}
	return false, "not in allowed tool scope"
}

// BeforeToolExecution receives pre-execution hooks from the tool registry.
func (o *Orchestrator) BeforeToolExecution(ctx context.Context, agentName, toolName string, args map[string]any) {
	sessionID, _ := ctx.Value("session_id").(string)
	o.publishAgent(sessionID, agentName, "tool_start", map[string]any{
		"tool": toolName,
		"args": args,
	})
}

// AfterToolExecution receives post-execution hooks from the tool registry.
func (o *Orchestrator) AfterToolExecution(ctx context.Context, agentName, toolName string, args map[string]any, result *types.ToolResult) {
	sessionID := ""
	if v, ok := ctx.Value("session_id").(string); ok {
		sessionID = v
	}

	if sessionID == "" {
		return
	}

	graph := o.ensureDependencyGraph(sessionID)
	now := time.Now()

	maybePath := ""
	if p, ok := args["path"].(string); ok {
		maybePath = filepath.ToSlash(p)
	}

	switch toolName {
	case "read_file", "write_file", "edit_file":
		if maybePath == "" {
			break
		}
		nodeID := "file:" + maybePath
		o.upsertGraphNode(graph, types.GraphNode{ID: nodeID, Type: "file", Path: maybePath, Label: filepath.Base(maybePath)})
		edgeType := "reads"
		if toolName == "write_file" || toolName == "edit_file" {
			edgeType = "writes"
		}
		o.upsertGraphEdge(graph, types.GraphEdge{From: "agent:" + agentName, To: nodeID, Type: edgeType})
	case "dependency_graph":
		if result != nil && result.Metadata != nil {
			if snapshot, ok := result.Metadata["dependency_graph"].(*types.DependencyGraph); ok && snapshot != nil {
				o.mergeDependencyGraph(graph, snapshot)
			}
		}
	}

	graph.UpdatedAt = now
	o.mu.Lock()
	if s, ok := o.sessions[sessionID]; ok && s != nil {
		s.DependencyGraph = graph
		s.UpdatedAt = now
		o.persistSessionsLocked()
	}
	o.mu.Unlock()
	o.publishKanban(sessionID, map[string]interface{}{
		"action": "dependency_graph_update",
		"nodes":  len(graph.Nodes),
		"edges":  len(graph.Edges),
	})
}

func (o *Orchestrator) ensureDependencyGraph(sessionID string) *types.DependencyGraph {
	o.mu.Lock()
	defer o.mu.Unlock()
	if existing, ok := o.dependencyGraphs[sessionID]; ok && existing != nil {
		return existing
	}
	workspacePath := o.config.Workspace.BasePath
	if s, ok := o.sessions[sessionID]; ok && s != nil && s.WorkspacePath != "" {
		if s.DependencyGraph != nil {
			o.dependencyGraphs[sessionID] = s.DependencyGraph
			return s.DependencyGraph
		}
		workspacePath = s.WorkspacePath
	}
	g := &types.DependencyGraph{
		WorkspacePath: workspacePath,
		UpdatedAt:     time.Now(),
		Nodes:         []types.GraphNode{},
		Edges:         []types.GraphEdge{},
	}
	o.dependencyGraphs[sessionID] = g
	if s, ok := o.sessions[sessionID]; ok && s != nil {
		s.DependencyGraph = g
		s.UpdatedAt = time.Now()
		o.persistSessionsLocked()
	}
	return g
}

func (o *Orchestrator) upsertGraphNode(graph *types.DependencyGraph, node types.GraphNode) {
	for i := range graph.Nodes {
		if graph.Nodes[i].ID == node.ID {
			if node.Metadata != nil {
				graph.Nodes[i].Metadata = node.Metadata
			}
			if node.Path != "" {
				graph.Nodes[i].Path = node.Path
			}
			if node.Label != "" {
				graph.Nodes[i].Label = node.Label
			}
			if node.Type != "" {
				graph.Nodes[i].Type = node.Type
			}
			return
		}
	}
	graph.Nodes = append(graph.Nodes, node)
}

func (o *Orchestrator) upsertGraphEdge(graph *types.DependencyGraph, edge types.GraphEdge) {
	for i := range graph.Edges {
		e := graph.Edges[i]
		if e.From == edge.From && e.To == edge.To && e.Type == edge.Type {
			if edge.Metadata != nil {
				graph.Edges[i].Metadata = edge.Metadata
			}
			return
		}
	}
	graph.Edges = append(graph.Edges, edge)
}

func (o *Orchestrator) mergeDependencyGraph(target, source *types.DependencyGraph) {
	for _, n := range source.Nodes {
		o.upsertGraphNode(target, n)
	}
	for _, e := range source.Edges {
		o.upsertGraphEdge(target, e)
	}
}

func cloneMemoryNode(node *types.MemoryNode) *types.MemoryNode {
	if node == nil {
		return nil
	}
	out := &types.MemoryNode{
		Level:          node.Level,
		Summary:        node.Summary,
		RecentActivity: append([]types.Message(nil), node.RecentActivity...),
		TokenCount:     node.TokenCount,
		TokenThreshold: node.TokenThreshold,
		PromptTemplate: node.PromptTemplate,
		SubNodes:       make([]*types.MemoryNode, 0, len(node.SubNodes)),
	}
	for _, child := range node.SubNodes {
		out.SubNodes = append(out.SubNodes, cloneMemoryNode(child))
	}
	return out
}

func (o *Orchestrator) setPhase(state *SessionState, phase string) {
	o.mu.Lock()
	state.CurrentPhase = phase
	state.UpdatedAt = time.Now()
	o.persistSessionsLocked()
	o.mu.Unlock()
	o.appendOrchestratorLog(state.ID, "Phase → "+phase)
	o.publishKanban(state.ID, map[string]interface{}{"action": "phase_change", "phase": phase})
}

func (o *Orchestrator) setStatus(state *SessionState, status string) {
	o.mu.Lock()
	state.Status = status
	state.UpdatedAt = time.Now()
	o.persistSessionsLocked()
	o.mu.Unlock()
	o.publishKanban(state.ID, map[string]interface{}{"action": "status_change", "status": status})
}

// ── Bus v2 convenience helpers ───────────────────────────────────────────────
// These thin wrappers keep the call-sites identical to the old v1 API.

func (o *Orchestrator) publishOutbound(sessionID, content string) {
	_ = o.bus.PublishOutbound(context.Background(), bus.OutboundMessage{
		Channel: "orchestrator",
		ChatID:  sessionID,
		Content: content,
	})
}

func (o *Orchestrator) publishAgent(sessionID, agentID, content string, metadata map[string]interface{}) {
	_ = o.bus.PublishAgent(context.Background(), bus.AgentMessage{
		SessionID: sessionID,
		AgentID:   agentID,
		Content:   content,
		Metadata:  metadata,
	})
}

func (o *Orchestrator) publishKanban(sessionID string, metadata map[string]interface{}) {
	_ = o.bus.PublishKanban(context.Background(), bus.KanbanMessage{
		SessionID: sessionID,
		Metadata:  metadata,
	})
}

func (o *Orchestrator) publishInbound(sessionID, content string) {
	_ = o.bus.PublishInbound(context.Background(), bus.InboundMessage{
		Channel:    "orchestrator",
		ChatID:     sessionID,
		Content:    content,
		SessionKey: sessionID,
	})
}

func (o *Orchestrator) appendOrchestratorLog(id, msg string) {
	entry := fmt.Sprintf("\n- `%s` %s", time.Now().Format("15:04:05"), msg)
	_ = o.workspace.AppendMDFile(id, ".agents/orchestrator.md", entry)
}

func (o *Orchestrator) requireReport(sessionID, relPath, defaultHeader string) error {
	content, err := o.workspace.ReadMDFile(sessionID, relPath)
	if err != nil {
		return fmt.Errorf("failed reading %s: %w", relPath, err)
	}
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return fmt.Errorf("report %s is empty", relPath)
	}
	if strings.EqualFold(trimmed, strings.TrimSpace(defaultHeader)) {
		return fmt.Errorf("report %s was not updated from template", relPath)
	}
	return nil
}

// ensureAgentReport validates that an agent produced its MD report.
// If missing, it tries an agent-specific retry and, as a last resort,
// writes a fallback report so downstream agents can proceed instead of
// re-running the entire workflow loop.
func (o *Orchestrator) ensureAgentReport(ctx context.Context, state *SessionState, agentName, reportPath, defaultHeader string) {
	if err := o.requireReport(state.ID, reportPath, defaultHeader); err == nil {
		return
	}

	// Agent-specific retry: give the agent a focused second chance.
	switch agentName {
	case "frontend_coder":
		o.publishOutbound(state.ID, "Frontend report missing — requesting focused report write…")
		if usage, err := o.frontendCoder.WriteReport(ctx, &frontend_agent.FrontendCoderContext{SessionID: state.ID}); err == nil {
			o.recordUsage(state.ID, agentName, usage)
		}
		if err := o.requireReport(state.ID, reportPath, defaultHeader); err == nil {
			return
		}
	case "tester":
		o.publishOutbound(state.ID, "Tester report missing — requesting focused report write…")
		if testResult, err := o.tester.Test(ctx, &tester_agent.TesterContext{SessionID: state.ID}); err == nil {
			o.recordUsage(state.ID, agentName, testResult.Usage)
		}
		if err := o.requireReport(state.ID, reportPath, defaultHeader); err == nil {
			return
		}
	case "reviewer":
		o.publishOutbound(state.ID, "Reviewer report missing — requesting focused report write…")
		if reviewResult, err := o.reviewer.Review(ctx, &reviewer_agent.ReviewerContext{SessionID: state.ID}); err == nil {
			o.recordUsage(state.ID, agentName, reviewResult.Usage)
		}
		if err := o.requireReport(state.ID, reportPath, defaultHeader); err == nil {
			return
		}
	}

	// Last resort: orchestrator writes a fallback so downstream agents can proceed.
	fallback := fmt.Sprintf(
		"%s\n\n_Written by orchestrator — %s did not produce a report._\n\nStatus: DONE (unverified)\n",
		defaultHeader, agentName,
	)
	_ = o.workspace.WriteMDFile(state.ID, reportPath, fallback)
	o.appendOrchestratorLog(state.ID, fmt.Sprintf("Wrote fallback report for %s at %s", agentName, reportPath))
	o.recordProjectActivity(ctx, state, "orchestrator", fmt.Sprintf("Wrote fallback %s (%s did not produce one)", reportPath, agentName))
}

func (o *Orchestrator) evaluateTesterReport(sessionID string) (bool, error) {
	if err := o.requireReport(sessionID, ".agents/tester-report.md", "# Test Report"); err != nil {
		return false, err
	}
	content, err := o.workspace.ReadMDFile(sessionID, ".agents/tester-report.md")
	if err != nil {
		return false, fmt.Errorf("failed reading tester report: %w", err)
	}
	lower := strings.ToLower(content)
	if strings.Contains(lower, "tests passed") {
		return true, nil
	}
	if strings.Contains(lower, "tests failed") {
		return false, nil
	}
	return false, fmt.Errorf("tester report must end with 'Tests passed' or 'Tests failed: N'")
}

func (o *Orchestrator) evaluateReviewerReport(sessionID string) (bool, error) {
	if err := o.requireReport(sessionID, ".agents/reviewer-feedback.md", "# Reviewer Feedback"); err != nil {
		return false, err
	}
	content, err := o.workspace.ReadMDFile(sessionID, ".agents/reviewer-feedback.md")
	if err != nil {
		return false, fmt.Errorf("failed reading reviewer report: %w", err)
	}
	lower := strings.ToLower(content)
	if strings.Contains(lower, "no issues found") {
		return true, nil
	}
	if strings.Contains(lower, "critical: 0") {
		return true, nil
	}
	if strings.Contains(lower, "critical:") {
		return false, nil
	}
	return false, fmt.Errorf("reviewer report must include 'No issues found' or 'Critical: N'")
}

func (o *Orchestrator) archiveReports(id string) {
	for _, f := range []string{".agents/tester-report.md", ".agents/reviewer-feedback.md"} {
		_ = o.workspace.ArchiveFile(id, f)
	}
}

func (o *Orchestrator) defaultTasks(sessionID string) []*types.Task {
	now := time.Now()
	return []*types.Task{
		{ID: "analyze", SessionID: sessionID, Title: "Analyze HTML", Description: "Extract components, pages and API needs", Status: types.TaskStatusBacklog, AgentID: "analyzer", CreatedAt: now, UpdatedAt: now},
		{ID: "frontend", SessionID: sessionID, Title: "Generate frontend", Description: "Generate frontend UI from analyzer output", Status: types.TaskStatusBacklog, AgentID: "frontend_coder", CreatedAt: now, UpdatedAt: now},
		{ID: "testing", SessionID: sessionID, Title: "Test application workflow", Description: "Run deterministic checks and collect results", Status: types.TaskStatusBacklog, AgentID: "tester", CreatedAt: now, UpdatedAt: now},
		{ID: "review", SessionID: sessionID, Title: "Review UI quality", Description: "Review visual issues and responsiveness", Status: types.TaskStatusBacklog, AgentID: "reviewer", CreatedAt: now, UpdatedAt: now},
	}
}

func (o *Orchestrator) defaultTokenUsage() []TokenUsage {
	providerName := o.config.LLM.DefaultProvider
	providerCfg, ok := o.config.LLM.Providers[providerName]
	model := ""
	if ok {
		model = providerCfg.Model
	}
	return []TokenUsage{{
		Source:   "total",
		Provider: providerName,
		Model:    model,
	}}
}

func (o *Orchestrator) recordUsage(sessionID, source string, usage *types.UsageInfo) {
	if usage == nil {
		return
	}

	o.mu.Lock()
	state, ok := o.sessions[sessionID]
	if !ok {
		o.mu.Unlock()
		return
	}

	providerName := o.config.LLM.DefaultProvider
	providerCfg, hasProvider := o.config.LLM.Providers[providerName]
	model := ""
	if hasProvider {
		model = providerCfg.Model
	}

	agentIdx := -1
	totalIdx := -1
	for i, item := range state.TokenUsage {
		if item.Source == source {
			agentIdx = i
		}
		if item.Source == "total" {
			totalIdx = i
		}
	}

	if agentIdx == -1 {
		state.TokenUsage = append(state.TokenUsage, TokenUsage{
			Source:   source,
			Provider: providerName,
			Model:    model,
		})
		agentIdx = len(state.TokenUsage) - 1
	}
	if totalIdx == -1 {
		state.TokenUsage = append(state.TokenUsage, TokenUsage{
			Source:   "total",
			Provider: providerName,
			Model:    model,
		})
		totalIdx = len(state.TokenUsage) - 1
	}

	state.TokenUsage[agentIdx].PromptTokens += usage.PromptTokens
	state.TokenUsage[agentIdx].CompletionTokens += usage.CompletionTokens
	state.TokenUsage[agentIdx].TotalTokens += usage.TotalTokens
	state.TokenUsage[agentIdx].CostUSD += usage.CostUSD

	state.TokenUsage[totalIdx].PromptTokens += usage.PromptTokens
	state.TokenUsage[totalIdx].CompletionTokens += usage.CompletionTokens
	state.TokenUsage[totalIdx].TotalTokens += usage.TotalTokens
	state.TokenUsage[totalIdx].CostUSD += usage.CostUSD

	state.UpdatedAt = time.Now()
	o.persistSessionsLocked()

	usageSnapshot := make([]TokenUsage, len(state.TokenUsage))
	copy(usageSnapshot, state.TokenUsage)
	o.mu.Unlock()

	o.publishKanban(sessionID, map[string]interface{}{
		"action": "token_usage",
		"usage":  usageSnapshot,
	})
}

func (o *Orchestrator) setTaskStatus(sessionID, taskID string, status types.TaskStatus, detail string) {
	o.mu.Lock()
	defer o.mu.Unlock()

	state, ok := o.sessions[sessionID]
	if !ok {
		return
	}
	for _, task := range state.Tasks {
		if task.ID != taskID {
			continue
		}
		task.Status = status
		task.UpdatedAt = time.Now()
		if task.Metadata == nil {
			task.Metadata = map[string]interface{}{}
		}
		if detail != "" {
			task.Metadata["detail"] = detail
		}
		o.persistSessionsLocked()
		o.publishKanban(sessionID, map[string]interface{}{
			"action":  "task_update",
			"task_id": task.ID,
			"status":  status,
			"detail":  detail,
		})
		return
	}
}

func (o *Orchestrator) loadPersistedSessions() error {
	data, err := os.ReadFile(o.stateFilePath)
	stored := make(map[string]*SessionState)
	if err == nil {
		if unmarshalErr := json.Unmarshal(data, &stored); unmarshalErr != nil {
			return unmarshalErr
		}
	} else if !os.IsNotExist(err) {
		return err
	}

	discovered, discoverErr := o.discoverSessionStatesFromWorkspace()
	if discoverErr != nil {
		log.Printf("[orchestrator] session discovery warning: %v", discoverErr)
	}
	for id, s := range discovered {
		if _, exists := stored[id]; !exists {
			stored[id] = s
		}
	}

	o.mu.Lock()
	defer o.mu.Unlock()
	if stored == nil {
		stored = make(map[string]*SessionState)
	}
	o.sessions = stored
	o.dependencyGraphs = make(map[string]*types.DependencyGraph, len(stored))
	for id, s := range stored {
		if s != nil && s.DependencyGraph != nil {
			o.dependencyGraphs[id] = s.DependencyGraph
		}
	}
	return nil
}

func (o *Orchestrator) discoverSessionStatesFromWorkspace() (map[string]*SessionState, error) {
	entries, err := os.ReadDir(o.config.Workspace.BasePath)
	if err != nil {
		return nil, err
	}

	discovered := make(map[string]*SessionState)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasPrefix(name, ".") || name == "frontend" || name == "contracts" || name == "sandbox" || name == "archive" {
			continue
		}

		sessionDir := filepath.Join(o.config.Workspace.BasePath, name)
		if !isSessionWorkspaceDir(sessionDir) {
			continue
		}

		createdAt, updatedAt := discoverSessionTimestamps(sessionDir)
		discovered[name] = &SessionState{
			ID:            name,
			WorkspacePath: sessionDir,
			CurrentPhase:  "unknown",
			LoopCount:     0,
			MaxLoops:      50,
			Status:        "discovered",
			Tasks:         o.defaultTasks(name),
			TokenUsage:    o.defaultTokenUsage(),
			CreatedAt:     createdAt,
			UpdatedAt:     updatedAt,
		}
	}

	return discovered, nil
}

func isSessionWorkspaceDir(sessionDir string) bool {
	agentsDir := filepath.Join(sessionDir, ".agents")
	if info, err := os.Stat(agentsDir); err != nil || !info.IsDir() {
		return false
	}
	markers := []string{
		filepath.Join(agentsDir, "orchestrator.md"),
		filepath.Join(agentsDir, "analyzer-output.md"),
		filepath.Join(agentsDir, "frontend-status.md"),
	}
	for _, marker := range markers {
		if _, err := os.Stat(marker); err == nil {
			return true
		}
	}
	return false
}

func discoverSessionTimestamps(sessionDir string) (time.Time, time.Time) {
	now := time.Now()
	updatedAt := now
	createdAt := now

	if info, err := os.Stat(sessionDir); err == nil {
		updatedAt = info.ModTime()
		createdAt = info.ModTime()
	}

	if info, err := os.Stat(filepath.Join(sessionDir, ".agents", "orchestrator.md")); err == nil {
		if info.ModTime().After(updatedAt) {
			updatedAt = info.ModTime()
		}
		createdAt = info.ModTime()
	}

	return createdAt, updatedAt
}

// recoverStaleSessions resets sessions that were stuck mid-execution when the
// process was killed (e.g. SIGINT). Without this, routeMessage replies
// "Execution in progress…" but nothing is actually running.
func (o *Orchestrator) recoverStaleSessions() {
	o.mu.Lock()
	defer o.mu.Unlock()
	var recovered int
	for _, s := range o.sessions {
		if s == nil {
			continue
		}
		switch s.CurrentPhase {
		case "executing", "analyzing":
			log.Printf("[orchestrator] Recovering stale session %s (was %s/%s)", s.ID, s.CurrentPhase, s.Status)
			s.CurrentPhase = "confirmation_pending"
			s.Status = "recovered"
			s.UpdatedAt = time.Now()
			recovered++
		case "unknown":
			// Discovered from workspace but never persisted — make resumable
			s.CurrentPhase = "confirmation_pending"
			s.Status = "discovered"
			s.UpdatedAt = time.Now()
			recovered++
		}
	}
	if recovered > 0 {
		log.Printf("[orchestrator] Recovered %d stale session(s)", recovered)
		o.persistSessionsLocked()
	}
}

func (o *Orchestrator) persistSessionsLocked() {
	if err := os.MkdirAll(filepath.Dir(o.stateFilePath), 0755); err != nil {
		log.Printf("[orchestrator] persist mkdir failed: %v", err)
		return
	}

	data, err := json.MarshalIndent(o.sessions, "", "  ")
	if err != nil {
		log.Printf("[orchestrator] persist marshal failed: %v", err)
		return
	}

	if err := os.WriteFile(o.stateFilePath, data, 0644); err != nil {
		log.Printf("[orchestrator] persist write failed: %v", err)
	}
}

// SetCleanupPolicy injects a cleanup condition implementation.
// Callers can provide this later in the build process.
func (o *Orchestrator) SetCleanupPolicy(policy CleanupPolicy) {
	if policy == nil {
		return
	}
	o.mu.Lock()
	o.cleanupPolicy = policy
	o.mu.Unlock()
}

// RunCleanupSweep evaluates all sessions against the current cleanup policy.
func (o *Orchestrator) RunCleanupSweep() {
	o.mu.RLock()
	sessions := make([]*SessionState, 0, len(o.sessions))
	for _, s := range o.sessions {
		sessions = append(sessions, s)
	}
	policy := o.cleanupPolicy
	o.mu.RUnlock()

	now := time.Now()
	for _, s := range sessions {
		if policy != nil && policy.ShouldCleanup(s, now) {
			o.cleanupSession(s.ID)
		}
	}
}

func (o *Orchestrator) maybeCleanupSession(state *SessionState) {
	o.mu.RLock()
	policy := o.cleanupPolicy
	o.mu.RUnlock()
	if policy == nil {
		return
	}
	if policy.ShouldCleanup(state, time.Now()) {
		o.cleanupSession(state.ID)
	}
}

func (o *Orchestrator) cleanupSession(sessionID string) {
	o.mu.Lock()
	defer o.mu.Unlock()

	if _, ok := o.sessions[sessionID]; !ok {
		return
	}
	delete(o.sessions, sessionID)
	delete(o.dependencyGraphs, sessionID)
	o.persistSessionsLocked()

	if err := os.RemoveAll(filepath.Join(o.config.Workspace.BasePath, sessionID)); err != nil {
		log.Printf("[orchestrator] cleanup remove session dir failed: %v", err)
	}
}
