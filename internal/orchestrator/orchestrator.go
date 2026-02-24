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

	"github.com/nambui/coding-platform/internal/agent"
	"github.com/nambui/coding-platform/internal/bus"
	"github.com/nambui/coding-platform/internal/config"
	"github.com/nambui/coding-platform/internal/provider"
	"github.com/nambui/coding-platform/internal/tools"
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
- Current project state`

// SessionState tracks the state of an active coding session
type SessionState struct {
	ID            string            `json:"id"`
	WorkspacePath string            `json:"workspace_path"`
	CurrentPhase  string            `json:"current_phase"`
	LoopCount     int               `json:"loop_count"`
	MaxLoops      int               `json:"max_loops"`
	Status        string            `json:"status"`
	HTMLContent   string            `json:"html_content,omitempty"`
	Tasks         []*types.Task     `json:"tasks"`
	TokenUsage    []TokenUsage      `json:"token_usage"`
	UserMemory    *types.MemoryNode `json:"user_memory,omitempty"`
	ProjectMemory *types.MemoryNode `json:"project_memory,omitempty"`
	CreatedAt     time.Time         `json:"created_at"`
	UpdatedAt     time.Time         `json:"updated_at"`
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

// Orchestrator manages the full multi-agent workflow
type Orchestrator struct {
	config            *config.Config
	bus               *bus.MessageBus
	workspace         *workspace.Manager
	router            *provider.Router
	toolRegistry      *tools.ToolRegistry
	analyzer          *agent.Analyzer
	backendCoder      *agent.BackendCoder
	tester            *agent.Tester
	reviewer          *agent.Reviewer
	sessions          map[string]*SessionState
	stateFilePath     string
	cleanupPolicy     CleanupPolicy
	initialUserMemory string // Loaded from file at startup
	mu                sync.RWMutex
}

func New(cfg *config.Config, msgBus *bus.MessageBus, wsManager *workspace.Manager) *Orchestrator {
	router, err := provider.NewRouter(cfg)
	if err != nil {
		log.Fatalf("provider router: %v", err)
	}

	reg := tools.NewToolRegistry()
	reg.Register(tools.NewReadFileTool(cfg.Workspace.BasePath))
	reg.Register(tools.NewWriteFileTool(cfg.Workspace.BasePath))
	reg.Register(tools.NewListDirTool(cfg.Workspace.BasePath))

	reg.Register(tools.NewUpdateMDTool(func(sessionID, filename, content string) error {
		return wsManager.WriteMDFile(sessionID, filename, content)
	}))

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

	o := &Orchestrator{
		config:            cfg,
		bus:               msgBus,
		workspace:         wsManager,
		router:            router,
		toolRegistry:      reg,
		analyzer:          agent.NewAnalyzer(router, reg),
		backendCoder:      agent.NewBackendCoder(router, reg),
		tester:            agent.NewTester(router, reg),
		reviewer:          agent.NewReviewer(router, reg),
		sessions:          make(map[string]*SessionState),
		stateFilePath:     filepath.Join(cfg.Workspace.BasePath, ".orchestrator", "sessions.json"),
		cleanupPolicy:     NoopCleanupPolicy{},
		initialUserMemory: initialUserMemory,
	}
	if err := o.loadPersistedSessions(); err != nil {
		log.Printf("[orchestrator] failed to load persisted sessions: %v", err)
	}
	go o.listenInbound()
	return o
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
		TokenThreshold: 2000,
		PromptTemplate: userMemorySummarizationPrompt,
	}

	// Initialize Project memory node as a child of User memory
	projectMemory := &types.MemoryNode{
		Level:          types.MemoryLevelProject,
		Summary:        "",
		RecentActivity: []types.Message{},
		TokenThreshold: 4000,
		PromptTemplate: projectMemorySummarizationPrompt,
	}
	userMemory.SubNodes = append(userMemory.SubNodes, projectMemory)

	state := &SessionState{
		ID:            id,
		WorkspacePath: wsPath,
		CurrentPhase:  "initialization",
		MaxLoops:      5,
		Status:        "created",
		HTMLContent:   htmlContent,
		Tasks:         o.defaultTasks(id),
		TokenUsage:    o.defaultTokenUsage(),
		UserMemory:    userMemory,
		ProjectMemory: projectMemory,
		CreatedAt:     time.Now(),
		UpdatedAt:     time.Now(),
	}

	o.mu.Lock()
	o.sessions[id] = state
	o.persistSessionsLocked()
	o.mu.Unlock()

	o.appendOrchestratorLog(id, "Session created")
	o.bus.PublishKanban(id, map[string]interface{}{"action": "session_created", "status": "initialized"})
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

// listenInbound routes inbound messages to the appropriate phase handler
func (o *Orchestrator) listenInbound() {
	ch := o.bus.Subscribe(bus.MessageTypeInbound)
	for msg := range ch {
		go o.routeMessage(context.Background(), msg)
	}
}

func (o *Orchestrator) routeMessage(ctx context.Context, msg bus.Message) {
	o.mu.RLock()
	state, ok := o.sessions[msg.SessionID]
	o.mu.RUnlock()
	if !ok {
		o.bus.PublishOutbound(msg.SessionID, "Session not found", nil)
		return
	}

	switch state.CurrentPhase {
	case "initialization":
		o.phaseAnalyze(ctx, state)
	case "confirmation_pending":
		o.phaseConfirm(ctx, state, msg.Content)
	case "executing":
		o.bus.PublishOutbound(msg.SessionID, "Execution in progress…", nil)
	case "awaiting_user_review":
		o.phaseUserReview(ctx, state, msg.Content)
	default:
		o.bus.PublishOutbound(msg.SessionID, fmt.Sprintf("Unknown phase: %s", state.CurrentPhase), nil)
	}
}

// phaseAnalyze runs the Analyzer agent
func (o *Orchestrator) phaseAnalyze(ctx context.Context, state *SessionState) {
	o.setPhase(state, "analyzing")
	o.setTaskStatus(state.ID, "analyze", types.TaskStatusTesting, "Analyzing HTML input")
	o.bus.PublishAgent(state.ID, "analyzer", "Analysing HTML…", nil)
	o.bus.PublishOutbound(state.ID, "🔍 Analysing your HTML…", nil)

	go func() {
		result, err := o.analyzer.Analyze(ctx, &agent.AnalyzerContext{SessionID: state.ID, HTML: state.HTMLContent})
		if err != nil {
			o.setTaskStatus(state.ID, "analyze", types.TaskStatusFailed, err.Error())
			o.bus.PublishOutbound(state.ID, fmt.Sprintf("Analysis failed: %v", err), nil)
			o.setPhase(state, "initialization")
			return
		}
		o.recordUsage(state.ID, "analyzer", result.Usage)
		o.setTaskStatus(state.ID, "analyze", types.TaskStatusDone, "Analysis complete")
		o.setPhase(state, "confirmation_pending")
		o.bus.PublishAgent(state.ID, "analyzer", "Analysis complete", map[string]interface{}{
			"components": len(result.Components),
			"pages":      len(result.Pages),
			"endpoints":  len(result.APIEndpoints),
		})
		o.bus.PublishOutbound(state.ID, fmt.Sprintf(
			"✅ Analysis complete!\n- **%d** components  \n- **%d** pages  \n- **%d** API endpoints\n\nType **proceed** to start generating the application.",
			len(result.Components), len(result.Pages), len(result.APIEndpoints),
		), nil)
	}()
}

// phaseConfirm handles user confirmation before execution
func (o *Orchestrator) phaseConfirm(ctx context.Context, state *SessionState, content string) {
	switch content {
	case "proceed", "yes", "y":
		o.setPhase(state, "executing")
		o.setStatus(state, "running")
		o.appendOrchestratorLog(state.ID, "User confirmed — starting execution")
		o.bus.PublishOutbound(state.ID, "🚀 Starting artifact generation…", nil)
		go o.runWorkflow(ctx, state)
	default:
		o.bus.PublishOutbound(state.ID, "Type **proceed** when you are ready to generate.", nil)
	}
}

// phaseUserReview handles user feedback after generation, enforcing a comment and extracting memory.
func (o *Orchestrator) phaseUserReview(ctx context.Context, state *SessionState, content string) {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		o.bus.PublishOutbound(state.ID, "📝 Please share your thoughts on the generated output before we continue.", nil)
		return
	}

	o.bus.PublishOutbound(state.ID, "💬 Processing your feedback…", nil)

	// Check if feedback contains sentiment terms via fuzzy match
	match := feedbackRegex.FindStringSubmatch(trimmed)
	if match == nil {
		// No sentiment detected — treat as positive, record raw and proceed
		o.recordUserFeedback(state, trimmed, "POSITIVE", trimmed)
		o.setPhase(state, "done")
		o.setStatus(state, "completed")
		o.bus.PublishOutbound(state.ID, "✅ Thank you! Feedback recorded.", nil)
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
		o.bus.PublishOutbound(state.ID, "⏪ Understood — reverting and re-running the workflow with your feedback…", nil)
		go o.runWorkflow(ctx, state)
	case "negative":
		o.setPhase(state, "executing")
		o.setStatus(state, "running")
		o.bus.PublishOutbound(state.ID, "🔧 Got it — applying fixes based on your feedback…", nil)
		go o.runWorkflow(ctx, state)
	default: // positive
		o.setPhase(state, "done")
		o.setStatus(state, "completed")
		o.bus.PublishOutbound(state.ID, "✅ Great! Feedback recorded. Session complete.", nil)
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
			TokenThreshold: 4000,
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

	o.mu.Unlock()

	// Proactive project memory summarization
	if tokenCount > threshold {
		log.Printf("[orchestrator] Project memory threshold exceeded (%d > %d), summarizing…", tokenCount, threshold)
		o.summarizeProjectMemory(ctx, state)
	}
}

// runWorkflow executes the full Frontend → Contract → Backend → Test → Review loop
func (o *Orchestrator) runWorkflow(ctx context.Context, state *SessionState) {
	for state.LoopCount < state.MaxLoops {
		o.mu.Lock()
		state.LoopCount++
		state.UpdatedAt = time.Now()
		o.persistSessionsLocked()
		o.mu.Unlock()
		log.Printf("[orchestrator] session=%s loop=%d/%d", state.ID, state.LoopCount, state.MaxLoops)

		o.bus.PublishOutbound(state.ID, fmt.Sprintf("🧩 Loop %d — Frontend coder disabled; validating current setup…", state.LoopCount), nil)

		// --- Backend --- (temporarily disabled)
		// o.bus.PublishAgent(state.ID, "backend_coder", "Generating backend…", map[string]interface{}{"loop": state.LoopCount})
		// o.bus.PublishOutbound(state.ID, fmt.Sprintf("⚙️  Loop %d — Generating Go backend…", state.LoopCount), nil)
		// if _, err := o.backendCoder.Generate(ctx, &agent.BackendCoderContext{SessionID: state.ID}); err != nil {
		// 	o.bus.PublishOutbound(state.ID, fmt.Sprintf("Backend failed: %v", err), nil)
		// 	continue
		// }
		o.setTaskStatus(state.ID, "backend", types.TaskStatusDone, "Skipped real backend generation; backend interactions may be mocked/stubbed")

		// --- Test ---
		o.setTaskStatus(state.ID, "testing", types.TaskStatusTesting, fmt.Sprintf("Loop %d", state.LoopCount))
		o.bus.PublishAgent(state.ID, "tester", "Running tests…", map[string]interface{}{"loop": state.LoopCount})
		o.bus.PublishOutbound(state.ID, fmt.Sprintf("🧪 Loop %d — Running tests…", state.LoopCount), nil)
		testResult, err := o.tester.Test(ctx, &agent.TesterContext{SessionID: state.ID})
		if err != nil {
			o.setTaskStatus(state.ID, "testing", types.TaskStatusFailed, err.Error())
			o.bus.PublishOutbound(state.ID, fmt.Sprintf("Tests errored: %v", err), nil)
			continue
		}
		o.recordUsage(state.ID, "tester", testResult.Usage)
		if testResult.Passed {
			o.setTaskStatus(state.ID, "testing", types.TaskStatusDone, "Tests passed")
			o.recordProjectActivity(ctx, state, "tester", "Tests passed")
		} else {
			o.setTaskStatus(state.ID, "testing", types.TaskStatusFailed, "Tests failed")
			o.recordProjectActivity(ctx, state, "tester", "Tests failed")
		}

		// --- Review ---
		o.setTaskStatus(state.ID, "review", types.TaskStatusReview, "Review in progress")
		o.bus.PublishAgent(state.ID, "reviewer", "Reviewing…", nil)
		reviewResult, err := o.reviewer.Review(ctx, &agent.ReviewerContext{SessionID: state.ID})
		if err != nil {
			o.setTaskStatus(state.ID, "review", types.TaskStatusFailed, err.Error())
			o.bus.PublishOutbound(state.ID, fmt.Sprintf("Review failed: %v", err), nil)
			continue
		}
		o.recordUsage(state.ID, "reviewer", reviewResult.Usage)

		if reviewResult.ReadyForProduction {
			o.setTaskStatus(state.ID, "review", types.TaskStatusDone, "Ready for production")
			o.recordProjectActivity(ctx, state, "reviewer", "Review passed — ready for production")
		} else {
			o.setTaskStatus(state.ID, "review", types.TaskStatusFailed, "Review found blocking issues")
			o.recordProjectActivity(ctx, state, "reviewer", "Review found blocking issues")
		}

		if testResult.Passed && reviewResult.ReadyForProduction {
			o.recordProjectActivity(ctx, state, "orchestrator", fmt.Sprintf("Loop %d complete — all tests passed, ready for production", state.LoopCount))
			o.setPhase(state, "awaiting_user_review")
			o.setStatus(state, "awaiting_review")
			o.bus.PublishOutbound(state.ID, "✅ All tests passed — application is ready!\n\n📝 Please share your thoughts on the generated output. Your feedback will be recorded to improve future sessions.", nil)
			o.bus.PublishKanban(state.ID, map[string]interface{}{"action": "workflow_complete", "status": "awaiting_review"})
			o.archiveReports(state.ID)
			return
		}

		o.recordProjectActivity(ctx, state, "orchestrator", fmt.Sprintf("Loop %d failed — applying fixes", state.LoopCount))
		o.bus.PublishOutbound(state.ID, fmt.Sprintf("⚠️  Tests failed (loop %d/%d). Applying fixes…", state.LoopCount, state.MaxLoops), nil)
		time.Sleep(2 * time.Second)
	}

	// HitL escalation
	o.setPhase(state, "requires_human")
	o.setStatus(state, "requires_human_intervention")
	o.bus.PublishOutbound(state.ID, fmt.Sprintf(
		"🛑 Max loops (%d) reached. Please review errors in `.agents/` and provide guidance.", state.MaxLoops), nil)
	o.bus.PublishKanban(state.ID, map[string]interface{}{"action": "human_intervention_required", "loops": state.LoopCount})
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

func (o *Orchestrator) setPhase(state *SessionState, phase string) {
	o.mu.Lock()
	state.CurrentPhase = phase
	state.UpdatedAt = time.Now()
	o.persistSessionsLocked()
	o.mu.Unlock()
	o.appendOrchestratorLog(state.ID, "Phase → "+phase)
	o.bus.PublishKanban(state.ID, map[string]interface{}{"action": "phase_change", "phase": phase})
}

func (o *Orchestrator) setStatus(state *SessionState, status string) {
	o.mu.Lock()
	state.Status = status
	state.UpdatedAt = time.Now()
	o.persistSessionsLocked()
	o.mu.Unlock()
	o.bus.PublishKanban(state.ID, map[string]interface{}{"action": "status_change", "status": status})
}

func (o *Orchestrator) appendOrchestratorLog(id, msg string) {
	entry := fmt.Sprintf("\n- `%s` %s", time.Now().Format("15:04:05"), msg)
	_ = o.workspace.AppendMDFile(id, ".agents/orchestrator.md", entry)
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
		{ID: "backend", SessionID: sessionID, Title: "Backend integration", Description: "Use mocked/stubbed backend interactions for now", Status: types.TaskStatusBacklog, AgentID: "backend_coder", CreatedAt: now, UpdatedAt: now},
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

	o.bus.PublishKanban(sessionID, map[string]interface{}{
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
		o.bus.PublishKanban(sessionID, map[string]interface{}{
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
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}

	var stored map[string]*SessionState
	if err := json.Unmarshal(data, &stored); err != nil {
		return err
	}

	o.mu.Lock()
	defer o.mu.Unlock()
	if stored == nil {
		stored = make(map[string]*SessionState)
	}
	o.sessions = stored
	return nil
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
	o.persistSessionsLocked()

	if err := os.RemoveAll(filepath.Join(o.config.Workspace.BasePath, sessionID)); err != nil {
		log.Printf("[orchestrator] cleanup remove session dir failed: %v", err)
	}
}
