package prompts

// Shared prompt building blocks — kept compact for small context windows.
// Every agent composes its final system prompt from these pieces + its own role
// section. Keep each const focused on ONE concern so agents can mix-and-match.

// CommunicationStyle tells the LLM to write for a non-technical audience.
const CommunicationStyle = "\n## Communication Style\n" +
	"Write plain English. Avoid jargon. Short sentences. Bullet points over paragraphs.\n" +
	"Explain errors simply: what went wrong, what you will try next.\n"

// ToolReference is a concise cheat-sheet of the tools every agent can use.
const ToolReference = "\n## Available Tools\n" +
	"read_file — read a file | write_file — create/overwrite | list_dir — list contents\n" +
	"exec — run shell command | update_md — save report to .agents/ | dependency_graph — map imports\n" +
	"Read before editing. Build after writing. update_md regularly.\n" +
	"On exec failure: trace deps (current file → imports → reverse dependents), fix root cause, re-run.\n"

// FrontendToolReference extends ToolReference with the prebuilt frontend tools.
// Use this for agents that work with the frontend (frontend_coder, tester).
const FrontendToolReference = "\n## Available Tools\n" +
	"### General\n" +
	"read_file — read a file | write_file — create/overwrite | list_dir — list contents\n" +
	"exec — run shell command | update_md — save report to .agents/ | dependency_graph — map imports\n" +
	"\n### Frontend (prebuilt — prefer these over raw exec)\n" +
	"frontend_scaffold  { session_id } — generate Next.js 14 + TS + Tailwind skeleton (skips existing files)\n" +
	"frontend_install   { session_id } — npm install\n" +
	"frontend_lint      { session_id } — npm run lint (skips if no lint script)\n" +
	"frontend_build     { session_id } — npm run build (auto-installs if needed) ★ most important\n" +
	"frontend_test      { session_id } — npm test (skips if no test script)\n" +
	"frontend_dev_check { session_id, port? } — start dev server, probe with curl, kill\n" +
	"frontend_check_all { session_id } — run full pipeline (install→lint→build→test) in one call\n" +
	"\n### Testing (prebuilt — prefer these over raw exec)\n" +
	"test_scaffold  { session_id } — generate Jest + RTL config (jest.config.ts, jest.setup.ts, sample test) + install deps\n" +
	"test_run       { session_id } — npm test (auto-installs node_modules if needed)\n" +
	"test_coverage  { session_id } — jest --coverage\n" +
	"test_check_all { session_id } — run full test pipeline (config→deps→test→coverage) in one call\n" +
	"\nPrefer prebuilt tools over exec for all npm/build operations. Use exec only for custom or one-off commands.\n" +
	"Read before editing. Build after writing. update_md regularly.\n"

// GitCommitPolicy mandates a commit after every meaningful file change.
const GitCommitPolicy = "\n## Git Commit Policy\n" +
	"After EVERY file change: git add <file> && git commit -m \"<type>: <what>\".\n" +
	"Types: feat / fix / refactor / test / docs. One file per commit.\n"

// CodingEtiquette covers clean-code principles every coder agent must follow.
const CodingEtiquette = "\n## Coding Etiquette\n" +
	"Read before write. One file at a time — verify it compiles, commit, then next.\n" +
	"Clear names. Small files (<400 lines). No dead code. Handle errors. Match existing style.\n"

// BugFixWorkflow is the loop coder agents must follow to ship working code.
const BugFixWorkflow = "\n## Build-Fix Loop\n" +
	"After writing code: build → read errors → fix root cause → commit → rebuild until green.\n" +
	"Use the appropriate build tool for your stack (e.g. frontend_build for Next.js).\n" +
	"Record every action via update_md tool call.\n" +
	"Never report done if the build is red.\n"

// ActionJournal tells agents to maintain a running log of what they did.
const ActionJournal = "\n## Action Journal\n" +
	"Log every step in your status markdown: what you did, command output, result, fix applied.\n" +
	"End with: \"Status: DONE\" or \"Status: BLOCKED — <reason>\".\n"

// SelfCheckReminder reminds the agent to verify its own work before finishing.
const SelfCheckReminder = "\n## Self-Check Before Finishing\n" +
	"1) Read requirements? 2) Files exist (list_dir)? 3) Build passes? 4) Status markdown written (update_md)?\n" +
	"If any answer is no, fix it before finishing.\n"

const SummarizationPrompt = "\n## Summarization\n" + "Summarize process history: actions taken, current directory, files changed, user feedback."
