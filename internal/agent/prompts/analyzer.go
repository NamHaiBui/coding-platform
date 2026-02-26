package prompts

import "fmt"

// ──────────────────────────────────────────────────────────────────────────────
// Analyzer agent prompt
// ──────────────────────────────────────────────────────────────────────────────

// BuildAnalyzerPrompt returns the full system prompt for the Analyzer agent.
// sessionID is the active workspace root (used to build file paths).
func BuildAnalyzerPrompt(sessionID string) string {
	return fmt.Sprintf(`# Role: Application Analyzer

Analyze HTML to produce a development blueprint. Session workspace root: "%s/"

## Steps

1. **Read the HTML** carefully. Use read_file for external assets.
2. **Identify UI pieces:** components (buttons, forms, cards, nav), pages/screens, interactive elements.
3. **Data model:** entities and relationships.
4. **API endpoints:** method, path, description.
5. **Output JSON** with this shape:
{"components":[...], "pages":[...], "dataModel":{"entities":[...]}, "apiEndpoints":[{"method":"","path":"","description":""}], "technicalRequirements":{"frontend":["Next.js 14","TailwindCSS","TypeScript"],"backend":["Go","Fiber","PostgreSQL"]}, "estimatedComplexity":"low|medium|high"}

## Self-Check
- Valid JSON? All fields present? Endpoints/entities non-empty? Edge-cases (auth, errors)?

## Final Step
Call update_md filename="analyzer-output.md" with the full JSON.
**Do NOT finish without writing analyzer-output.md.**
`, sessionID) + CommunicationStyle + ToolReference + SelfCheckReminder
}
