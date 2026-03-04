package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"

	"github.com/nambui/coding-platform/internal/agents/prompts"
	"github.com/nambui/coding-platform/internal/tracing"
	"github.com/nambui/coding-platform/internal/types"
)

// ──────────────────────────────────────────────────────────────────────────────
// Plan types
// ──────────────────────────────────────────────────────────────────────────────

// SubTask represents a single planned subtask in a decomposed plan.
type SubTask struct {
	ID              string   `json:"id"`
	Title           string   `json:"title"`
	Description     string   `json:"description"`
	ToolScope       []string `json:"tool_scope,omitempty"`        // tools this subtask needs
	DependsOn       []string `json:"depends_on,omitempty"`        // IDs of prerequisite subtasks
	SystemPromptExt string   `json:"system_prompt_ext,omitempty"` // extra system prompt context for the subagent
	Priority        int      `json:"priority"`                    // lower = higher priority
}

// Plan holds the decomposed plan for an agent's task.
type Plan struct {
	AgentName string    `json:"agent_name"`
	Objective string    `json:"objective"`
	SubTasks  []SubTask `json:"subtasks"`
	Strategy  string    `json:"strategy"` // "sequential", "parallel", "mixed"
	Summary   string    `json:"summary"`  // human-readable summary of the plan
}

// SubAgentResult holds the output from a subagent execution.
type SubAgentResult struct {
	SubTaskID    string           `json:"subtask_id"`
	SubTaskTitle string           `json:"subtask_title"`
	Content      string           `json:"content"`
	Usage        *types.UsageInfo `json:"usage,omitempty"`
	Error        error            `json:"error,omitempty"`
}

// PlanResult holds the combined output from a planned execution.
type PlanResult struct {
	Plan              *Plan             `json:"plan"`
	SubResults        []*SubAgentResult `json:"sub_results"`
	AggregatedContent string            `json:"aggregated_content"`
	TotalUsage        *types.UsageInfo  `json:"total_usage,omitempty"`
}

// ──────────────────────────────────────────────────────────────────────────────
// Planner config
// ──────────────────────────────────────────────────────────────────────────────

// PlannerConfig holds tunable settings for planning and subagent execution.
type PlannerConfig struct {
	MaxSubAgents    int     // maximum number of subagents per plan
	SubAgentMaxIter int     // max iterations for each subagent
	PlanningTemp    float64 // temperature for the planning LLM call
	SubAgentTemp    float64 // temperature for subagent LLM calls
	EnableParallel  bool    // whether to run independent subtasks in parallel
}

// DefaultPlannerConfig returns sensible defaults.
func DefaultPlannerConfig() PlannerConfig {
	return PlannerConfig{
		MaxSubAgents:    8,
		SubAgentMaxIter: 15,
		PlanningTemp:    0.4,
		SubAgentTemp:    0.7,
		EnableParallel:  true,
	}
}

// PlannerOption is a functional option for the planner config.
type PlannerOption func(*PlannerConfig)

// WithMaxSubAgents sets the maximum number of subagents per plan.
func WithMaxSubAgents(n int) PlannerOption {
	return func(c *PlannerConfig) { c.MaxSubAgents = n }
}

// WithSubAgentMaxIter sets the max iterations for each subagent.
func WithSubAgentMaxIter(n int) PlannerOption {
	return func(c *PlannerConfig) { c.SubAgentMaxIter = n }
}

// WithPlanningTemp sets the temperature for the planning LLM call.
func WithPlanningTemp(t float64) PlannerOption {
	return func(c *PlannerConfig) { c.PlanningTemp = t }
}

// WithParallelExecution enables or disables parallel subagent execution.
func WithParallelExecution(enabled bool) PlannerOption {
	return func(c *PlannerConfig) { c.EnableParallel = enabled }
}

// ──────────────────────────────────────────────────────────────────────────────
// Planning methods — the agent IS the planner
// ──────────────────────────────────────────────────────────────────────────────

// CreatePlan asks the LLM to decompose an objective into subtasks.
func (b *BaseAgent) CreatePlan(ctx context.Context, objective string, history []types.Message) (*Plan, error) {
	ctx, planSpan := tracing.StartPlanSpan(ctx, b.name)

	planningPrompt := prompts.BuildPlannerPrompt(b.name, b.ToolScope(), b.plannerConfig.MaxSubAgents)

	msgs := []types.Message{
		{Role: "system", Content: planningPrompt},
	}
	msgs = append(msgs, history...)
	msgs = append(msgs, types.Message{
		Role:    "user",
		Content: fmt.Sprintf("Create an execution plan for the following objective:\n\n%s", objective),
	})

	resp, err := b.loop.provider.Chat(ctx, "", msgs, nil, "", map[string]interface{}{
		"temperature": b.plannerConfig.PlanningTemp,
	})
	if err != nil {
		tracing.EndPlanSpan(planSpan, "", 0, err)
		return nil, fmt.Errorf("planner LLM call failed: %w", err)
	}

	plan, err := parsePlan(resp.Content, b.name, objective)
	if err != nil {
		tracing.EndPlanSpan(planSpan, "", 0, err)
		return nil, fmt.Errorf("failed to parse plan: %w", err)
	}

	// Enforce max subagents
	if len(plan.SubTasks) > b.plannerConfig.MaxSubAgents {
		plan.SubTasks = plan.SubTasks[:b.plannerConfig.MaxSubAgents]
		log.Printf("[%s] Plan trimmed to %d subtasks (max=%d)", b.name, len(plan.SubTasks), b.plannerConfig.MaxSubAgents)
	}

	log.Printf("[%s] Plan created: %d subtasks, strategy=%s", b.name, len(plan.SubTasks), plan.Strategy)
	for _, st := range plan.SubTasks {
		log.Printf("[%s]   subtask %s: %s (depends_on=%v)", b.name, st.ID, st.Title, st.DependsOn)
	}

	tracing.EndPlanSpan(planSpan, plan.Strategy, len(plan.SubTasks), nil)
	return plan, nil
}

// ExecutePlan runs the subtasks in the plan, respecting dependencies.
// parentSystemPrompt provides the base system context inherited by subagents.
func (b *BaseAgent) ExecutePlan(ctx context.Context, plan *Plan, sessionID, parentSystemPrompt string, history []types.Message) (*PlanResult, error) {
	log.Printf("[%s] Executing plan: %d subtasks, strategy=%s", b.name, len(plan.SubTasks), plan.Strategy)
	ctx, execSpan := tracing.StartPlanExecutionSpan(ctx, b.name, plan.Strategy, len(plan.SubTasks))
	defer execSpan.End()

	result := &PlanResult{
		Plan:       plan,
		TotalUsage: &types.UsageInfo{},
	}

	// Build a map of subtask ID → index for dependency tracking
	taskIdx := make(map[string]int, len(plan.SubTasks))
	for i, st := range plan.SubTasks {
		taskIdx[st.ID] = i
	}

	// Track completed subtask results
	completed := make(map[string]*SubAgentResult, len(plan.SubTasks))
	var mu sync.Mutex

	// Execute based on strategy
	switch plan.Strategy {
	case "parallel":
		if b.plannerConfig.EnableParallel {
			result.SubResults = b.executeParallel(ctx, plan, sessionID, parentSystemPrompt, history, taskIdx, completed, &mu)
		} else {
			result.SubResults = b.executeSequential(ctx, plan, sessionID, parentSystemPrompt, history, completed)
		}
	case "mixed":
		result.SubResults = b.executeMixed(ctx, plan, sessionID, parentSystemPrompt, history, taskIdx, completed, &mu)
	default: // sequential
		result.SubResults = b.executeSequential(ctx, plan, sessionID, parentSystemPrompt, history, completed)
	}

	// Aggregate results
	var contentParts []string
	for _, sr := range result.SubResults {
		if sr.Error != nil {
			contentParts = append(contentParts, fmt.Sprintf("## SubTask: %s [FAILED]\nError: %v", sr.SubTaskTitle, sr.Error))
		} else {
			contentParts = append(contentParts, fmt.Sprintf("## SubTask: %s [DONE]\n%s", sr.SubTaskTitle, sr.Content))
		}
		if sr.Usage != nil {
			result.TotalUsage.PromptTokens += sr.Usage.PromptTokens
			result.TotalUsage.CompletionTokens += sr.Usage.CompletionTokens
			result.TotalUsage.TotalTokens += sr.Usage.TotalTokens
			result.TotalUsage.CostUSD += sr.Usage.CostUSD
		}
	}
	result.AggregatedContent = strings.Join(contentParts, "\n\n---\n\n")

	log.Printf("[%s] Plan execution complete: %d/%d subtasks succeeded",
		b.name,
		countSucceeded(result.SubResults),
		len(result.SubResults))

	return result, nil
}

// PlanAndExecute is a convenience method that creates a plan and executes it in one call.
func (b *BaseAgent) PlanAndExecute(ctx context.Context, sessionID, systemPrompt, objective string, history []types.Message) (*PlanResult, error) {
	plan, err := b.CreatePlan(ctx, objective, history)
	if err != nil {
		return nil, err
	}
	return b.ExecutePlan(ctx, plan, sessionID, systemPrompt, history)
}

// ──────────────────────────────────────────────────────────────────────────────
// Execution strategies
// ──────────────────────────────────────────────────────────────────────────────

// executeSequential runs subtasks one at a time in order.
func (b *BaseAgent) executeSequential(
	ctx context.Context,
	plan *Plan,
	sessionID, parentSystemPrompt string,
	history []types.Message,
	completed map[string]*SubAgentResult,
) []*SubAgentResult {
	var results []*SubAgentResult
	for _, st := range plan.SubTasks {
		sr := b.runSubTask(ctx, st, sessionID, parentSystemPrompt, history, completed)
		results = append(results, sr)
		completed[st.ID] = sr
	}
	return results
}

// executeParallel runs all subtasks concurrently (ignoring deps — use for fully independent tasks).
func (b *BaseAgent) executeParallel(
	ctx context.Context,
	plan *Plan,
	sessionID, parentSystemPrompt string,
	history []types.Message,
	taskIdx map[string]int,
	completed map[string]*SubAgentResult,
	mu *sync.Mutex,
) []*SubAgentResult {
	results := make([]*SubAgentResult, len(plan.SubTasks))
	var wg sync.WaitGroup

	for i, st := range plan.SubTasks {
		wg.Add(1)
		go func(idx int, subtask SubTask) {
			defer wg.Done()
			sr := b.runSubTask(ctx, subtask, sessionID, parentSystemPrompt, history, completed)
			mu.Lock()
			results[idx] = sr
			completed[subtask.ID] = sr
			mu.Unlock()
		}(i, st)
	}

	wg.Wait()
	return results
}

// executeMixed respects dependency ordering: subtasks with met deps run in parallel.
func (b *BaseAgent) executeMixed(
	ctx context.Context,
	plan *Plan,
	sessionID, parentSystemPrompt string,
	history []types.Message,
	taskIdx map[string]int,
	completed map[string]*SubAgentResult,
	mu *sync.Mutex,
) []*SubAgentResult {
	results := make([]*SubAgentResult, len(plan.SubTasks))
	remaining := make(map[string]SubTask, len(plan.SubTasks))
	for _, st := range plan.SubTasks {
		remaining[st.ID] = st
	}

	for len(remaining) > 0 {
		// Find subtasks whose deps are all satisfied
		var ready []SubTask
		for _, st := range remaining {
			if depsReady(st, completed) {
				ready = append(ready, st)
			}
		}

		if len(ready) == 0 {
			// Deadlock — remaining tasks have unsatisfiable deps
			for _, st := range remaining {
				idx := taskIdx[st.ID]
				results[idx] = &SubAgentResult{
					SubTaskID:    st.ID,
					SubTaskTitle: st.Title,
					Error:        fmt.Errorf("deadlock: dependencies not satisfiable"),
				}
			}
			break
		}

		if len(ready) == 1 || !b.plannerConfig.EnableParallel {
			// Run one at a time
			for _, st := range ready {
				idx := taskIdx[st.ID]
				sr := b.runSubTask(ctx, st, sessionID, parentSystemPrompt, history, completed)
				mu.Lock()
				results[idx] = sr
				completed[st.ID] = sr
				mu.Unlock()
				delete(remaining, st.ID)
			}
		} else {
			// Run ready batch in parallel
			var wg sync.WaitGroup
			for _, st := range ready {
				wg.Add(1)
				go func(subtask SubTask) {
					defer wg.Done()
					idx := taskIdx[subtask.ID]
					sr := b.runSubTask(ctx, subtask, sessionID, parentSystemPrompt, history, completed)
					mu.Lock()
					results[idx] = sr
					completed[subtask.ID] = sr
					mu.Unlock()
				}(st)
			}
			wg.Wait()
			for _, st := range ready {
				delete(remaining, st.ID)
			}
		}
	}

	return results
}

// runSubTask spawns a SubAgent and executes a single subtask.
func (b *BaseAgent) runSubTask(
	ctx context.Context,
	st SubTask,
	sessionID, parentSystemPrompt string,
	history []types.Message,
	completed map[string]*SubAgentResult,
) *SubAgentResult {
	subName := fmt.Sprintf("%s::sub::%s", b.name, st.ID)
	log.Printf("[%s] Spawning subagent %s for: %s", b.name, subName, st.Title)
	ctx, subSpan := tracing.StartSubAgentSpan(ctx, subName, b.name, st.Title)
	defer subSpan.End()

	// Build context from completed dependencies
	var depContext []string
	for _, dep := range st.DependsOn {
		if result, ok := completed[dep]; ok && result.Error == nil {
			depContext = append(depContext, fmt.Sprintf("Result from '%s':\n%s", result.SubTaskTitle, result.Content))
		}
	}

	// Build the subagent's system prompt
	subSystemPrompt := buildSubAgentPrompt(parentSystemPrompt, st, depContext)

	// Create and execute subagent
	sub := NewSubAgent(subName, b.name, b.loop.provider, b.registry, b.plannerConfig.SubAgentMaxIter, b.plannerConfig.SubAgentTemp)
	execResult, err := sub.Execute(ctx, sessionID, subSystemPrompt, st.Description, history)
	if err != nil {
		log.Printf("[%s] Subagent %s failed: %v", b.name, subName, err)
		return &SubAgentResult{
			SubTaskID:    st.ID,
			SubTaskTitle: st.Title,
			Error:        err,
		}
	}

	log.Printf("[%s] Subagent %s completed in %d iterations", b.name, subName, execResult.Iterations)
	return &SubAgentResult{
		SubTaskID:    st.ID,
		SubTaskTitle: st.Title,
		Content:      execResult.Content,
		Usage:        execResult.Usage,
	}
}

// ──────────────────────────────────────────────────────────────────────────────
// Helpers
// ──────────────────────────────────────────────────────────────────────────────

// depsReady checks if all dependencies for a subtask have been completed.
func depsReady(st SubTask, completed map[string]*SubAgentResult) bool {
	for _, dep := range st.DependsOn {
		if _, ok := completed[dep]; !ok {
			return false
		}
	}
	return true
}

// parsePlan extracts a Plan from the LLM response content.
// Supports JSON embedded in markdown code fences.
func parsePlan(content, parentName, objective string) (*Plan, error) {
	// Try to extract JSON from markdown code fences
	jsonStr := content
	if idx := strings.Index(content, "```json"); idx >= 0 {
		start := idx + 7
		if end := strings.Index(content[start:], "```"); end >= 0 {
			jsonStr = content[start : start+end]
		}
	} else if idx := strings.Index(content, "```"); idx >= 0 {
		start := idx + 3
		// Skip potential language tag on the same line
		if nl := strings.Index(content[start:], "\n"); nl >= 0 {
			start += nl + 1
		}
		if end := strings.Index(content[start:], "```"); end >= 0 {
			jsonStr = content[start : start+end]
		}
	}

	jsonStr = strings.TrimSpace(jsonStr)

	var plan Plan
	if err := json.Unmarshal([]byte(jsonStr), &plan); err != nil {
		return nil, fmt.Errorf("invalid plan JSON: %w\nraw content:\n%s", err, content)
	}

	plan.AgentName = parentName
	plan.Objective = objective

	// Validate subtask IDs are unique
	seen := make(map[string]bool)
	for i := range plan.SubTasks {
		if plan.SubTasks[i].ID == "" {
			plan.SubTasks[i].ID = fmt.Sprintf("subtask_%d", i+1)
		}
		if seen[plan.SubTasks[i].ID] {
			return nil, fmt.Errorf("duplicate subtask ID: %s", plan.SubTasks[i].ID)
		}
		seen[plan.SubTasks[i].ID] = true
	}

	// Validate dependency references
	for _, st := range plan.SubTasks {
		for _, dep := range st.DependsOn {
			if !seen[dep] {
				return nil, fmt.Errorf("subtask %s depends on unknown subtask %s", st.ID, dep)
			}
		}
	}

	if plan.Strategy == "" {
		plan.Strategy = "sequential"
	}

	return &plan, nil
}

// buildSubAgentPrompt composes the full system prompt for a subagent.
func buildSubAgentPrompt(parentSystemPrompt string, st SubTask, depContext []string) string {
	var sb strings.Builder

	sb.WriteString(parentSystemPrompt)
	sb.WriteString("\n\n---\n")
	sb.WriteString(fmt.Sprintf("# SubAgent Task: %s\n\n", st.Title))
	sb.WriteString(fmt.Sprintf("You are a focused subagent. Your ONLY task is:\n%s\n\n", st.Description))

	if st.SystemPromptExt != "" {
		sb.WriteString("## Additional Context\n")
		sb.WriteString(st.SystemPromptExt)
		sb.WriteString("\n\n")
	}

	if len(depContext) > 0 {
		sb.WriteString("## Results from Prerequisite Tasks\n")
		for _, dc := range depContext {
			sb.WriteString(dc)
			sb.WriteString("\n\n")
		}
	}

	sb.WriteString("## SubAgent Rules\n")
	sb.WriteString("- Focus ONLY on the task described above.\n")
	sb.WriteString("- Do NOT re-do work that prerequisite tasks already completed.\n")
	sb.WriteString("- Report your results clearly when done.\n")
	sb.WriteString("- If blocked, explain what you need and stop.\n")

	return sb.String()
}

// countSucceeded returns the number of SubAgentResults without errors.
func countSucceeded(results []*SubAgentResult) int {
	n := 0
	for _, r := range results {
		if r != nil && r.Error == nil {
			n++
		}
	}
	return n
}
