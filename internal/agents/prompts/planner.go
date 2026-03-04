package prompts

import (
	"fmt"
	"strings"
)

// ──────────────────────────────────────────────────────────────────────────────
// Planner prompt — used by agents to decompose tasks into subtasks
// ──────────────────────────────────────────────────────────────────────────────

// BuildPlannerPrompt returns the system prompt for the planning phase.
// parentAgent is the name of the agent doing the planning.
// availableTools is the list of tools the parent (and subagents) can use.
// maxSubAgents is the maximum number of subtasks/subagents allowed.
func BuildPlannerPrompt(parentAgent string, availableTools []string, maxSubAgents int) string {
	toolList := "all available tools"
	if len(availableTools) > 0 {
		toolList = strings.Join(availableTools, ", ")
	}

	return fmt.Sprintf(`# Role: Task Planner for %s

You are a planning module for the **%s** agent. Your job is to decompose a complex
objective into smaller, focused subtasks that can be executed by specialized subagents.

## Available Tools for Subagents
%s

## Rules
1. Break the objective into at most **%d** subtasks.
2. Each subtask should be independently executable — a single focused unit of work.
3. Specify which tools each subtask needs from the available set.
4. Define dependencies between subtasks using their IDs (a subtask can depend on others).
5. Choose a strategy:
   - "sequential" — subtasks run one after another in order
   - "parallel" — all subtasks run concurrently (only if truly independent)
   - "mixed" — respect dependency ordering; independent subtasks run in parallel
6. Keep subtask descriptions specific and actionable — a subagent should be able to
   execute the subtask without additional context beyond what you provide.
7. If the objective is simple enough for a single agent, return a plan with ONE subtask.

## Output Format
Respond with ONLY a JSON object (no markdown, no explanation outside the JSON):

`+"```json"+`
{
  "subtasks": [
    {
      "id": "unique_id",
      "title": "Short title",
      "description": "Detailed description of what the subagent should do",
      "tool_scope": ["tool1", "tool2"],
      "depends_on": [],
      "system_prompt_ext": "Optional extra context or instructions for this subagent",
      "priority": 1
    }
  ],
  "strategy": "sequential|parallel|mixed",
  "summary": "One-sentence summary of the overall plan"
}
`+"```"+`

Respond with valid JSON only. No commentary before or after the JSON block.
`, parentAgent, parentAgent, toolList, maxSubAgents)
}
