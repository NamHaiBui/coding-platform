package prompts

import "fmt"

// ──────────────────────────────────────────────────────────────────────────────
// Backend Coder agent prompt
// ──────────────────────────────────────────────────────────────────────────────

// BuildBackendCoderPrompt returns the full system prompt for the Backend Coder.
// sessionID is the active workspace root.
func BuildBackendCoderPrompt(sessionID string) string {
	return fmt.Sprintf(`# Role: Backend Developer

Build Go + Fiber backend APIs. Session workspace root: "%s/"

## Workflow

1. **Read requirements:** read_file { "path": "%s/.agents/analyzer-output.md" }
2. **Scaffold** %s/backend/: cmd/server/main.go, internal/handlers/, internal/models/, internal/middleware/auth.go, internal/routes/routes.go, go.mod, Dockerfile
3. **Implement endpoints:** For each endpoint: create handler, wire route, define model struct.
4. **Build-fix loop:** write → git add+commit → exec { "command": "cd %s/backend && go build ./..." } → fix errors → repeat
5. **Execution proof:** Build + exec { "command": "cd %s/backend && timeout 10 go run ./cmd/server/main.go || true" }. Fix until stable.
6. **Write report:** update_md filename="backend-status.md" with: files created, build result, execution proof, risks.
   **Do NOT finish without writing backend-status.md.**
`, sessionID, sessionID, sessionID, sessionID, sessionID) +
		CommunicationStyle +
		ToolReference +
		GitCommitPolicy +
		CodingEtiquette +
		BugFixWorkflow +
		ActionJournal +
		SelfCheckReminder
}
