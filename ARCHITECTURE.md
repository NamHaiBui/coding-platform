# Architecture Document — Coding Platform

> **Last updated:** 2026-03-03  
> **Go version:** 1.22 · **Next.js version:** 15 (App Router)

---

## 1. Purpose

The Coding Platform is an **agentic, full-stack code-generation system**.  
Given an HTML mock-up, it automatically:

1. Analyses the UI to derive components, pages, and an API surface.
2. Generates a production-grade **Next.js + TypeScript** frontend.
3. Verifies the build via an orchestrator-driven **build verification gate** — the frontend coder iterates until the site compiles and runs.
4. Spins up an isolated **Docker sandbox**, runs **Playwright e2e tests**, and if any tests fail it feeds the failures into a Reviewer agent that produces targeted patches—then loops (up to 5 times).
5. Surfaces everything in real-time through a **WebSocket + Kanban** dashboard.

---

## 2. High-Level System Diagram

```
┌─────────────────────────────────────────────────────────────────┐
│                          Browser UI                             │
│   ┌──────────┐ ┌──────────────┐ ┌────────────┐ ┌───────────┐  │
│   │ ChatPanel│ │ AgentGrid    │ │KanbanBoard │ │ActivityLog│  │
│   └────┬─────┘ └──────┬───────┘ └─────┬──────┘ └─────┬─────┘  │
│        │              │               │               │         │
│        └──────────────┴───────────────┴───────────────┘         │
│                     WebSocket /ws/:session_id                   │
└─────────────────────────────┬───────────────────────────────────┘
                              │ WS / REST
┌─────────────────────────────▼───────────────────────────────────┐
│                     Go Backend  (cmd/server)                    │
│                                                                 │
│   ┌──────────────────────────────────────────────────────────┐  │
│   │  HTTP Server  (Fiber v2)                                 │  │
│   │  POST /api/v1/sessions                                   │  │
│   │  GET  /api/v1/sessions/:id                               │  │
│   │  POST /api/v1/sessions/:id/messages                      │  │
│   │  GET  /api/v1/sessions/:id/tasks                         │  │
│   │  WS   /ws/:session_id                                    │  │
│   └────────────────────┬─────────────────────────────────────┘  │
│                        │                                        │
│   ┌────────────────────▼─────────────────────────────────────┐  │
│   │  MessageBus  (pub/sub channels)                          │  │
│   │  inbound · outbound · agent · kanban                     │  │
│   └──┬──────────────────────────────────────────────────┬───┘  │
│      │                                                   │      │
│   ┌──▼──────────────────────────────────────────────┐    │      │
│   │  Orchestrator                                   │    │      │
│   │  ┌──────────┐ ┌──────┐ ┌──────┐ ┌───────────┐  │    │      │
│   │  │ Analyzer │ │Front │ │Back  │ │  Tester / │  │    │      │
│   │  │          │ │Coder │ │Coder │ │  Reviewer │  │    │      │
│   │  └────┬─────┘ └──┬───┘ └──┬───┘ └─────┬─────┘  │    │      │
│   │       └──────────┴────────┴───────────┘         │    │      │
│   │                  AgentLoop (ReAct)               │    │      │
│   └─────────────────────────────────────────────────┘    │      │
│                                                           │      │
│   ┌──────────────────┐  ┌────────────────┐               │      │
│   │  Provider Router │  │ Tool Registry  │               │      │
│   │  (LLM routing)   │  │ read/write/    │               │      │
│   │  OpenAI-compat.  │  │ exec/edit/     │               │      │
│   └──────────────────┘  │ dep_graph/mgr  │               │      │
│                          └────────────────┘               │      │
│   ┌──────────────────┐                                    │      │
│   │  OpenTelemetry   │  Traces: agents, LLM calls,       │      │
│   │  Tracing Layer   │  tools, orchestrator phases        │      │
│   └──────────────────┘                                    │      │
│                                                           │      │
│   ┌───────────────────────────────────────────────────────┘      │
│   │  Workspace Manager   ($BASE/$SESSION_ID/)                   │
│   │  .agents/  contracts/  frontend/  sandbox/        │
│   └─────────────────────────────────────────────────────────────┘
│                                                                 │
│   ┌──────────────────────────────────────────────────────────┐  │
│   │  Docker Sandbox  (sandbox/docker-compose.yml)            │  │
│   │  frontend :3000                                            │  │
│   └──────────────────────────────────────────────────────────┘  │
└─────────────────────────────────────────────────────────────────┘
```

---

## 3. Package Map

| Path | Responsibility |
|---|---|
| `cmd/server/` | HTTP server entry-point. Wires config → bus → workspace → orchestrator → HTTP server; initialises tracing. |
| `cmd/cli/` | Interactive CLI entry-point. Same agent pipeline without the HTTP layer; also initialises tracing. |
| `internal/config/` | JSON config loading (`Config`, `LLMConfig`, `SandboxConfig`, `TracingConfig`). Falls back to `~/.coding-platform/config.json`. |
| `internal/bus/` | In-process pub/sub (`MessageBus`). Four channels: `inbound`, `outbound`, `agent`, `kanban`. |
| `internal/types/` | Shared data contracts: `Message`, `ToolCall`, `LLMProvider`, `ToolResult`, `Task`, `Session`, `UsageInfo`, `DependencyGraph`, `MemoryNode`. |
| `internal/provider/` | LLM abstraction layer. `Router` maps named providers to `LLMProvider` implementations. `OpenAICompatibleProvider` handles OpenAI / Azure / Ollama / vLLM / LocalAI via a single HTTP client. Instrumented with tracing spans. |
| `internal/tools/` | Agent tool implementations registered in `ToolRegistry`. See §7. |
| `internal/workspace/` | File-system manager for session workspaces. Creates directory skeleton and `.agents/*.md` coordination files. |
| `internal/agents/` | Four specialist agents, shared `AgentLoop`, built-in planning, and `SubAgent`. See §6. |
| `internal/orchestrator/` | Session state machine. Drives agents in sequence; manages the test→review feedback loop. |
| `internal/server/` | Fiber HTTP server, route registration, WebSocket fan-out. |
| `internal/tracing/` | OpenTelemetry-based distributed tracing. Instruments agent loops, LLM calls, tool executions, orchestrator phases, and planner/subagent operations. |
| `sandbox/` | `docker-compose.yml` template used by the Tester agent. |
| `workspace_skills/` | Skill files (ground identity/soul, coding patterns, front-end patterns, git workflow) that agents can load into their system prompts. |

---

## 4. Data Flow — Session Lifecycle

```
Client                 HTTP Server           MessageBus         Orchestrator
  │                        │                     │                   │
  │  POST /api/v1/sessions │                     │                   │
  │───────────────────────►│                     │                   │
  │                        │ CreateSession()────────────────────────►│
  │  { session_id }        │◄────────────────────────────────────────│
  │◄───────────────────────│                     │                   │
  │                        │                     │                   │
  │  WS /ws/:session_id    │                     │                   │
  │◄──────────────────────►│ Subscribe(outbound) │                   │
  │                        │ Subscribe(agent)    │                   │
  │                        │ Subscribe(kanban)   │                   │
  │                        │                     │                   │
  │  "start" (WS msg)      │                     │                   │
  │───────────────────────►│ PublishInbound()────►                   │
  │                        │                     │ routeMessage()    │
  │                        │                     │──────────────────►│
  │                        │                     │  phaseAnalyze()   │
  │◄───────────────────────│◄────── outbound ────│◄──────────────────│
  │  (analysis results)    │                     │                   │
  │                        │                     │                   │
  │  "proceed" (WS msg)    │                     │                   │
  │───────────────────────►│ PublishInbound()────►                   │
  │                        │                     │ runWorkflow()     │
  │                        │                     │──────────────────►│
  │◄═══════════════════════│◄═══ outbound/agent/kanban ══════════════│
  │  (real-time updates)   │    (streamed for each loop iteration)   │
```

---

## 5. Orchestrator State Machine

```
 ┌─────────────────┐
 │  initialization │  ← session created
 └────────┬────────┘
          │ inbound message
          ▼
 ┌─────────────────┐
 │    analyzing    │  Analyzer agent runs
 └────────┬────────┘
          │ analysis complete
          ▼
 ┌──────────────────────┐
 │ confirmation_pending │  waits for "proceed"
 └────────┬─────────────┘
          │ "proceed" / "yes" / "y"
          ▼
 ┌─────────────────┐
 │    executing    │  runWorkflow() goroutine
 └────────┬────────┘
          │ loop (max 5)
          │
          │  ┌─────────────────────────────────────────────────┐
          │  │  frontend_coder → verify_build (retry ×2) →    │
          │  │  tester → reviewer → if (passed && ready)    │
          │  │  → done   else → next iteration              │
          │  └─────────────────────────────────────────────────┘
          │
          ├── all tests pass ──────────────►  ┌──────┐
          │                                   │ done │
          │                                   └──────┘
          └── max loops reached ─────────────► ┌──────────────────┐
                                               │ requires_human   │
                                               └──────────────────┘
```

---

## 6. Agent Architecture

### 6.1 BaseAgent (shared foundation)

`BaseAgent` (`internal/agents/base_interface.go`) is embedded by every concrete agent.

- **Functional options**: `WithMaxIterations`, `WithTemperature`, `WithSkillsDir`, `WithPlannerEnabled`, …
- **`Run()`**: passes the system prompt, user message, and history to the shared `AgentLoop`.
- **Planning**: when `PlannerEnabled`, agents decompose objectives into subtasks via `CreatePlan()` and spawn `SubAgent` instances to execute them.
- Context budget is set by the orchestrator via `SetContextTokenLimit()` and enforced by the agent loop's summarisation threshold.

### 6.2 AgentLoop (ReAct)

All agents share a single **ReAct** (Reason + Act) loop in `internal/agents/agent_loop.go`.

```
iteration N
  ├─ call LLM with [system, history, user, tool_results…]
  ├─ if no tool_calls → return content (done)
  └─ for each tool_call
       ├─ look up tool in Registry
       ├─ execute tool → ToolResult
       └─ append tool result to message history → next iteration
```

- Maximum **20 iterations** per call (configurable at construction).
- Token usage is accumulated across all iterations and returned in `ExecutionResult`.
- Each LLM call and tool execution emits an OpenTelemetry span.

### 6.3 Planning & SubAgent

Agents with `PlannerEnabled` can decompose an objective into subtasks via `CreatePlan()` (defined on `BaseAgent`) and execute them by spawning lightweight `SubAgent` instances.

- **SubAgent** inherits the parent's provider and registry but runs its own loop.
- A **file-level scope policy** is appended to every subagent system prompt:
  > *"Manager policy: operate strictly at code-file level. Do not expand beyond file-level changes."*

### 6.4 Analyzer

| | |
|---|---|
| **Input** | Raw HTML string |
| **Output** | `AnalysisResult` (components, pages, data model, API endpoints, complexity) |
| **Side-effect** | Writes `.agents/analyzer-output.md` via `update_md` tool |

### 6.5 FrontendCoder

| | |
|---|---|
| **Input** | Session ID (reads `analyzer-output.md`) |
| **Output** | Files written under `frontend/` |
| **Stack** | Next.js 14 App Router · TypeScript · TailwindCSS |
| **Side-effect** | Writes `.agents/frontend-status.md` |
| **Planning** | When planner enabled, decomposes frontend work into file-level subtasks and spawns subagents |

### 6.6 Tester

| | |
|---|---|
| **Input** | Session ID |
| **Actions** | `docker-compose up --build` → health-check → `playwright test` → `docker-compose down` |
| **Output** | `TestResult{Passed bool, RawOutput string}` |
| **Side-effect** | Writes `.agents/tester-report.md` |
| **Planning** | When planner enabled, decomposes test strategy into subtasks |

### 6.7 Reviewer

| | |
|---|---|
| **Input** | Session ID (reads `tester-report.md`) |
| **Output** | `ReviewResult{ReadyForProduction bool, RawOutput string}` |
| **Logic** | Classifies failures as Critical / Major / Minor; produces file-level fix instructions |
| **Side-effect** | Writes `.agents/reviewer-feedback.md` |
| **Planning** | When planner enabled, decomposes review into targeted subtasks |

---

## 7. Tool Registry

Tools are registered once in the `Orchestrator` constructor (or in `cmd/cli/main.go`) and shared across all agents.  
Tool definitions are serialised to OpenAI function-calling format and sent with every LLM request.

The registry supports `ToolAccessController` (allow/deny per agent) and `ToolExecutionObserver` (lifecycle hooks).

### Core tools

| Tool name | Go type | File | Description |
|---|---|---|---|
| `read_file` | `ReadFileTool` | `fileops.go` | Read any file inside the workspace root |
| `write_file` | `WriteFileTool` | `fileops.go` | Write / overwrite a file (creates parent dirs) |
| `list_dir` | `ListDirTool` | `fileops.go` | List a directory |
| `edit_file` | `EditFileTool` | `edit.go` | Search-and-replace edit on a file |
| `grep` | `GrepTool` | `filesystem.go` | Recursive text search in the workspace |
| `exec` | `ExecTool` | `shell.go` | Run a shell command with a configurable deny-pattern blocklist |
| `update_md` | `UpdateMDTool` | `mdtools.go` | Write/append a named Markdown coordination file |
| `dependency_graph` | `DependencyGraphTool` | `dependency_graph.go` | Build a workspace dependency knowledge graph (Go/JS/TS imports) |

### Utility tools (`manager_tools.go`)

| Tool name | Go type | Description |
|---|---|---|
| `error_stack` | `ErrorStackTool` | Parse raw error/stack-trace text into structured frames (file, line, column, message) |

### Frontend tools (`frontend_tools.go`)

| Tool name | Go type | Description |
|---|---|---|
| `frontend_scaffold` | `FrontendScaffoldTool` | Scaffold a new Next.js frontend project |
| `frontend_install` | `FrontendInstallTool` | Run `npm install` in the frontend directory |
| `frontend_lint` | `FrontendLintTool` | Lint frontend code |
| `frontend_build` | `FrontendBuildTool` | Build the frontend (`next build`) |
| `frontend_test` | `FrontendTestTool` | Run frontend tests |
| `frontend_dev_check` | `FrontendDevCheckTool` | Quick dev check (lint + type-check) |
| `frontend_check_all` | `FrontendCheckAllTool` | Full pre-commit check (lint + type-check + build + test) |

### Test tools (`test_tools.go`)

| Tool name | Go type | Description |
|---|---|---|
| `test_scaffold` | `TestScaffoldTool` | Scaffold Playwright test infrastructure |
| `test_run` | `TestRunTool` | Run Playwright tests |
| `test_coverage` | `TestCoverageTool` | Collect and report test coverage |
| `test_check_all` | `TestCheckAllTool` | Full test suite run with coverage |

---

## 8. LLM Provider Layer

```
Orchestrator
    │
    └── provider.Router
            │
            ├── "openai"    → OpenAICompatibleProvider (api.openai.com)
            ├── "azure"     → OpenAICompatibleProvider (Azure endpoint)
            ├── "ollama"    → OpenAICompatibleProvider (localhost:11434)
            └── "vllm"      → OpenAICompatibleProvider (custom endpoint)
```

`OpenAICompatibleProvider` implements `types.LLMProvider` via a single `POST /chat/completions` call. Provider type (`openai`, `anthropic`, `azure`, `ollama`, `vllm`) selects the endpoint; all share the same wire format. HTTP timeout is **5 minutes** to accommodate long model responses.

Every `Router.ChatCompletion` call is wrapped in an OpenTelemetry span that records the provider name, model, token counts, tool-call count, and any error.

---

## 8.5. Distributed Tracing

`internal/tracing/` provides OpenTelemetry-based instrumentation. Tracing is initialised in both `cmd/server/main.go` and `cmd/cli/main.go`.

| Span helper | Instrumented area |
|---|---|
| `StartAgentSpan` / `EndAgentSpan` | Agent loop iterations |
| `StartLLMSpan` / `EndLLMSpan` | Provider `ChatCompletion` calls |
| `StartToolSpan` / `EndToolSpan` | Individual tool executions |
| `StartOrchestratorSpan` | Workflow phases (analyze, execute, test, review) |
| `StartPlanSpan` / `StartPlanExecutionSpan` | Planner decomposition and plan execution |
| `StartSubAgentSpan` | SubAgent execution |

Configuration via `config.json`:

```json
"tracing": {
  "enabled": true,
  "exporter": "otlp",
  "otlp_endpoint": "localhost:4318",
  "service_name": "coding-platform",
  "sample_rate": 1.0
}
```

Supported exporters: `otlp` (OTLP/HTTP), `stdout` (console), or disabled when `enabled: false`.

---

## 9. Message Bus

`internal/bus.MessageBus` is an **in-process, buffered pub/sub** (channel capacity = 100 messages). It is *not* persistent and is *not* distributed.

| Channel | Direction | Consumers |
|---|---|---|
| `inbound` | user → system | `Orchestrator.listenInbound()` |
| `outbound` | system → user | WS fan-out in `server.startMessageBusListener()` |
| `agent` | agent → dashboard | WS fan-out |
| `kanban` | orchestrator → board | WS fan-out |

All four channels are multiplexed over the **single WebSocket connection** per session (`/ws/:session_id`).

---

## 10. Workspace Layout

Each session gets an isolated directory tree under `$BASE_PATH/$SESSION_ID/`:

```
$SESSION_ID/
├── .agents/
│   ├── orchestrator.md        # Append-only phase log
│   ├── analyzer-output.md     # JSON analysis + prose
│   ├── frontend-status.md     # Frontend generation summary
│   ├── tester-report.md       # Playwright output
│   └── reviewer-feedback.md   # Structured fix instructions
├── contracts/
│   └── api.json               # OpenAPI spec (generated by FrontendCoder)
├── frontend/                  # Generated Next.js app
├── sandbox/                   # docker-compose runtime copy
└── archive/                   # Timestamped report snapshots
```

On workflow completion `tester-report.md` and `reviewer-feedback.md` are **archived** (moved with a `YYYYMMDD-HHMMSS` timestamp prefix) so subsequent loops start clean.

---

## 11. HTTP API

| Method | Path | Description |
|---|---|---|
| `GET` | `/health` | Liveness probe → `{"status":"ok"}` |
| `POST` | `/api/v1/sessions` | Create session. Body: `{"html":"…"}`. Returns `{"session_id":"…"}`. |
| `GET` | `/api/v1/sessions/:id` | Get `SessionState` (phase, loop count, status, tasks). |
| `POST` | `/api/v1/sessions/:id/messages` | Send a chat message. Body: `{"content":"…"}`. |
| `GET` | `/api/v1/sessions/:id/tasks` | Get Kanban tasks for a session. |
| `WS` | `/ws/:session_id` | Bidirectional stream: send messages, receive `outbound`/`agent`/`kanban` events. |

---

## 12. Dashboard UI (Next.js)

The dashboard is a **single-page app** using the Next.js 15 App Router. All components are currently wired to mock data in `ui/lib/mock-data.ts`; real WebSocket integration is the next planned step.

| Component | Description |
|---|---|
| `SessionHeader` | Session ID, phase badge, loop counter |
| `ChatPanel` | Conversational interface to send messages and see `outbound` events |
| `AgentGrid` | Card per agent with status, iteration count, token usage, last message |
| `KanbanBoard` | Tasks across columns: Backlog → Frontend → Testing → Review → Done |
| `ActivityLog` | Timestamped, colour-coded event feed |
| `TokenUsagePanel` | Cumulative token + cost breakdown per agent |

---

## 13. Configuration

`config.json` (see `config.example.json`):

```json
{
  "server":    { "address": "0.0.0.0:8080", "port": 8080 },
  "workspace": { "base_path": "/data/workspaces" },
  "llm": {
    "default_provider": "openai",
    "providers": {
      "openai": {
        "type": "openai",
        "endpoint": "https://api.openai.com/v1",
        "api_key": "sk-…",
        "model": "gpt-4o",
        "max_tokens": 8192
      },
      "ollama": {
        "type": "ollama",
        "endpoint": "http://localhost:11434/v1",
        "model": "qwen2.5-coder:32b"
      }
    }
  },
  "sandbox": {
    "docker_compose_path": "sandbox/docker-compose.yml",
    "network_name": "coding-platform-sandbox"
  },
  "tracing": {
    "enabled": true,
    "exporter": "otlp",
    "otlp_endpoint": "localhost:4318",
    "otlp_insecure": true,
    "service_name": "coding-platform",
    "sample_rate": 1.0
  }
}
```

Config is loaded from `$CONFIG_PATH` env var, or `~/.coding-platform/config.json`, with compile-time defaults as a fallback.

---

## 14. Key Design Decisions

| Decision | Rationale |
|---|---|
| **Single OpenAI-compatible provider** | Eliminates per-vendor SDKs; supports OpenAI, Azure, Ollama, vLLM, LocalAI with one implementation. |
| **In-process message bus** | Zero infrastructure dependencies for the core loop; easy to replace with NATS/Redis Streams later. |
| **Markdown coordination files** | Agents communicate state through human-readable files the LLM can also read and write, acting as a shared scratchpad that survives process restarts. |
| **ReAct loop (max 20 iters)** | Balances task completion depth against runaway token cost. |
| **Docker sandbox per session** | True isolation; prevents generated code from escaping the workspace. |
| **5-loop max before HitL escalation** | Caps unbounded LLM spend; involves the human when automation cannot converge. |
| **Agents as managers** | Removed. Agents are lean — they delegate to the ReAct loop. When a planner is enabled, agents decompose objectives and spawn subagents. Session state, memory, and dependency graphs are managed by the orchestrator. |
| **File-level scope policy** | Subagents are restricted to code-file-level modifications, preventing unbounded scope creep. The parent agent controls context flow. |
| **OpenTelemetry tracing** | Provides end-to-end observability across agents, LLM calls, tool executions, and workflow phases without coupling to a specific backend. |

---

## 15. Dependency Summary

### Go (backend)

| Package | Role |
|---|---|
| `github.com/gofiber/fiber/v2` | HTTP framework |
| `github.com/gofiber/websocket/v2` | WebSocket upgrade middleware |
| `github.com/google/uuid` | Session ID generation |
| `go.opentelemetry.io/otel` | Distributed tracing (API + SDK) |
| `go.opentelemetry.io/otel/exporters/otlp/otlptrace` | OTLP trace exporter |
| `go.opentelemetry.io/otel/exporters/stdout/stdouttrace` | Console trace exporter (dev) |

### TypeScript / Node (UI)

| Package | Role |
|---|---|
| `next` 15 | React framework (App Router) |
| `tailwindcss` | Utility-first CSS |
| `lucide-react` | Icon set |
| `typescript` | Type safety |

---

## 16. Known Gaps & Roadmap

| Area | Status | Notes |
|---|---|---|
| WebSocket integration in UI | ❌ Not yet | UI currently renders mock data |
| Session persistence | ❌ Not yet | Sessions lost on restart; needs DB (SQLite / Postgres) |
| API contract generation | ❌ Not yet | FrontendCoder writes `contracts/api.json`; no dedicated ContractCoder agent |
| Git operations in workflow | ❌ Not yet | No `GitTool` is currently registered; could be added to the registry |
| Docker sandbox controller | ⚠️ Partial | Tester shells out to `docker-compose`; no lifecycle manager |
| Workspace skill auto-loading | ⚠️ Partial | `workspace_skills/` directory exists; agents load skills via `WithSkillsDir` but not all agents opt in |
| Multi-tenant auth | ❌ Not yet | No auth layer; single-user assumed |
| Provider streaming | ❌ Not yet | Full response buffered; streaming would reduce TTFT |
| Tool access control | ⚠️ Partial | Per-agent deny policies are supported by `ToolAccessController` but not fully configured for all tool/agent combinations |
