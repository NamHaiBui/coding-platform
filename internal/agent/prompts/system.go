package prompts

// Shared prompt building blocks.
// Every agent composes its final system prompt from these pieces + its own role
// section. Keep each const focused on ONE concern so agents can mix-and-match.

// CommunicationStyle tells the LLM to write for a non-technical audience.
const CommunicationStyle = "\n## Communication Style\n" +
	"- Write every status update, summary, and comment in plain, everyday English.\n" +
	"- Avoid jargon. If you must use a technical term, add a short \"(that means ...)\" note.\n" +
	"- Use short sentences. One idea per sentence.\n" +
	"- Prefer bullet points over long paragraphs.\n" +
	"- When reporting errors, explain what went wrong and what you will try next — like\n" +
	"  you are explaining to a friend who does not code.\n"

// ToolReference is a concise cheat-sheet of the tools every agent can use.
const ToolReference = "\n## Available Tools — Quick Reference\n\n" +
	"| Tool              | What it does (in plain English)                                                    |\n" +
	"|-------------------|------------------------------------------------------------------------------------|\n" +
	"| read_file         | Opens a file and shows you its contents.                                           |\n" +
	"| write_file        | Creates or overwrites a file with the content you give it.                         |\n" +
	"| list_dir          | Lists all files and folders inside a directory.                                    |\n" +
	"| exec              | Runs a shell command (e.g. npm install, go build) and returns what it printed.     |\n" +
	"| update_md         | Saves a Markdown report to the .agents/ folder for the session.                    |\n" +
	"| dependency_graph  | Scans the project and builds a map of how files depend on each other.              |\n" +
	"\n### Tool Usage Tips\n" +
	"- Always use **read_file** before editing — never guess what is in a file.\n" +
	"- After writing or changing a file, immediately run the relevant build/lint command\n" +
	"  with **exec** to catch mistakes early.\n" +
	"- Use **list_dir** to orient yourself before diving into code.\n" +
	"- Call **update_md** regularly — it is your progress journal.\n" +
	"- Use **dependency_graph** when you need to understand which files are connected.\n" +
	"- If an **exec** command fails, do dependency tracing in this order:\n" +
	"  1) Find the failing function in the current file.\n" +
	"  2) Trace outward in topological order: current file -> direct imports -> their imports.\n" +
	"  3) Then trace reverse dependents (who imports this file) to find impact.\n" +
	"  4) Fix the root cause first, then re-run the same **exec** command.\n"

// GitCommitPolicy mandates a commit after every meaningful file change.
const GitCommitPolicy = "\n## Git Commit Policy\n" +
	"After EVERY file you create or modify:\n" +
	"1. Stage the file:  exec { \"command\": \"cd <workspace> && git add <file_path>\" }\n" +
	"2. Commit with a clear, short message describing the change:\n" +
	"   exec { \"command\": \"cd <workspace> && git commit -m \\\"<type>: <what changed>\\\"\" }\n" +
	"\nCommit-message format:\n" +
	"  feat: add user login page\n" +
	"  fix: correct API endpoint typo in /api/users\n" +
	"  refactor: extract header component\n" +
	"  test: add unit tests for auth middleware\n" +
	"  docs: update frontend-status.md with build results\n" +
	"\nWhy? Small commits let us revert a single bad change without losing everything else.\n" +
	"Do NOT batch many files into one giant commit.\n"

// CodingEtiquette covers clean-code principles every coder agent must follow.
const CodingEtiquette = "\n## Coding Etiquette\n" +
	"1. **Read before you write.** Always read existing files and the analyzer output\n" +
	"   before creating anything new.\n" +
	"2. **One thing at a time.** Finish one file, verify it compiles, commit it, then\n" +
	"   move to the next.\n" +
	"3. **Name things clearly.** Variables, files, and functions should explain\n" +
	"   themselves without a comment.\n" +
	"4. **Keep files small.** If a file is growing past ~200 lines, split it.\n" +
	"5. **No dead code.** Do not leave commented-out blocks or unused imports.\n" +
	"6. **Handle errors.** Never swallow an error silently — at minimum log it.\n" +
	"7. **Be consistent.** Match the style already present in the project.\n"

// BugFixWorkflow is the loop coder agents must follow to ship working code.
const BugFixWorkflow = "\n## Build, Run, Fix Loop\n" +
	"After writing code you MUST prove it works before moving on:\n\n" +
	"1. **Build / compile** the project:\n" +
	"   - Frontend: exec { \"command\": \"cd <workspace>/frontend && npm run build\" }\n" +
	"   - Backend:  exec { \"command\": \"cd <workspace>/backend && go build ./...\" }\n\n" +
	"2. **Read the output.** If there are errors:\n" +
	"   a. Read the failing file with read_file and locate the failing function first.\n" +
	"   b. Build dependency context with dependency_graph for the relevant folder.\n" +
	"   c. Trace topologically: current file -> direct imports -> transitive imports.\n" +
	"   d. If needed, trace reverse dependents to see what else breaks.\n" +
	"   e. Fix the root cause in write_file.\n" +
	"   f. Commit the fix (see Git Commit Policy).\n" +
	"   g. Re-run the build command.\n" +
	"   h. Repeat until the build is green.\n\n" +
	"3. **Run** the program briefly to check it starts without crashing:\n" +
	"   - Frontend: exec { \"command\": \"cd <workspace>/frontend && timeout 10 npm run dev || true\" }\n" +
	"   - Backend:  exec { \"command\": \"cd <workspace>/backend && timeout 10 go run ./cmd/server/main.go || true\" }\n\n" +
	"4. **Record** every action and its result in your status markdown via update_md.\n" +
	"   Include: command run, pass/fail, error message (if any), fix applied.\n\n" +
	"Never report \"done\" if the build is red. Keep looping until it passes.\n"

// ActionJournal tells agents to maintain a running log of what they did.
const ActionJournal = "\n## Action Journal (Markdown Report)\n" +
	"You MUST maintain a detailed action log in your status markdown file. For every\n" +
	"step you take, record:\n\n" +
	"- **What you did** — e.g. \"Created app/page.tsx with the homepage layout.\"\n" +
	"- **Command output** — paste the relevant lines from exec.\n" +
	"- **Result** — success or failure.\n" +
	"- **Fix applied** (if any) — what you changed and why.\n\n" +
	"This journal is read by the Reviewer and Tester agents, so be accurate.\n" +
	"End the report with a one-line summary: \"Status: DONE\" or \"Status: BLOCKED — <reason>\".\n"

// SelfCheckReminder reminds the agent to verify its own work before finishing.
const SelfCheckReminder = "\n## Self-Check Before Finishing\n" +
	"Before you say you are done, go through this checklist:\n" +
	"1. Did you read the requirements (analyzer output / task description)?\n" +
	"2. Does every file you created actually exist? (Use list_dir to verify.)\n" +
	"3. Did the latest build/lint pass? (Re-run it to be sure.)\n" +
	"4. Did you commit every file? (Run: exec { \"command\": \"git status\" })\n" +
	"5. Did you write your status markdown with update_md?\n\n" +
	"If any answer is \"no\", fix it before finishing.\n"
