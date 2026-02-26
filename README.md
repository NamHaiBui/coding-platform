# Coding Platform

An agentic coding platform for full-stack development with multi-agent orchestration, feedback loops, and observable Kanban workflow.

## Architecture

- **Backend:** Go (Fiber framework)
- **Frontend:** Next.js + TypeScript (for artifacts)
- **Agents:** Analyzer, FrontendCoder, BackendCoder, Tester, Reviewer
- **Communication:** Markdown files in `.agents/` directory
- **Sandbox:** Docker Compose with fresh rebuilds
- **Orchestration:** Message bus with WebSocket for real-time updates

## Getting Started

### Prerequisites

- Go 1.22+
- Docker & Docker Compose
- Node.js 18+ (for frontend artifacts)

### Setup

1. Install dependencies:
```bash
go mod download
```

2. Configure the platform:
```bash
cp config.example.json config.json
# Edit config.json with your LLM provider settings
```

3. Run the server:
```bash
go run cmd/server/main.go
```

The server will start on `http://localhost:8080`

## Workflow

1. **Create Session**: POST `/api/v1/sessions` with HTML content
2. **Analyzer**: Extracts components and generates CourseOfAction
3. **Frontend Generation**: Creates Next.js + TypeScript app
4. **API Contract**: Generates OpenAPI spec from frontend needs
5. **Backend Generation**: Creates Go BFF implementing the contract
6. **Testing Loop**: Fresh sandbox rebuild → test → review → fix (max 5 iterations)
7. **Success**: Archive reports, commit code

## Workspace Structure

```
workspace/{session_id}/
├── .agents/
│   ├── orchestrator.md      # Task queue, Kanban state
│   ├── analyzer-output.md   # Requirements, CourseOfAction
│   ├── frontend-status.md   # Frontend progress
│   ├── backend-status.md    # Backend progress
│   ├── tester-report.md     # Test results
│   ├── reviewer-feedback.md # Fix instructions
│   └── escalation.md        # HitL summary (after 5 failures)
├── contracts/
│   └── api-contract.yaml
├── frontend/                # Next.js app
├── backend/                 # Go BFF
└── archive/                 # Old reports after success
```

## API Endpoints

- `GET /health` - Health check
- `POST /api/v1/sessions` - Create new session
- `POST /api/v1/sessions/:id/messages` - Send message to session
- `GET /api/v1/sessions/:id` - Get session state
- `GET /api/v1/sessions/:id/tasks` - Get Kanban tasks
- `GET /ws/:session_id` - WebSocket for real-time updates

## Development

### Project Structure

```
.
├── cmd/server/              # Main entry point
├── internal/
│   ├── bus/                 # Message bus (pub/sub)
│   ├── config/              # Configuration
│   ├── orchestrator/        # Main orchestrator
│   ├── provider/            # LLM provider abstraction
│   ├── server/              # HTTP server & WebSocket
│   ├── tools/               # Agent tools (file ops, etc.)
│   ├── types/               # Shared types
│   └── workspace/           # Workspace management
├── sandbox/                 # Docker Compose templates
└── config.example.json      # Example configuration
```

## TODO

- [x] Implement Analyzer agent
- [x] Implement FrontendCoder agent
- [x] Implement BackendCoder agent
- [ ] Implement Tester agent with Playwright
- [ ] Implement Reviewer agent
- [ ] Add template bricks (kb/)
- [ ] Build React Kanban frontend
- [ ] Add git operations tool
- [ ] Implement Docker sandbox controller
- [ ] Add session persistence

```txt
/new <html lang=\"en\"> <head> <meta charset=\"UTF-8\"/> <title>Weather Card</title> <style> *{box-sizing:border-box;margin:0;padding:0} body{min-height:100vh;display:flex;align-items:center;justify-content:center; background:linear-gradient(135deg,#1a1a2e,#16213e,#0f3460);font-family:\"Inter\",sans-serif} .card{width:320px;background:rgba(255,255,255,0.08);backdrop-filter:blur(20px); border:1px solid rgba(255,255,255,0.15);border-radius:24px;padding:32px;color:#fff; box-shadow:0 25px 50px rgba(0,0,0,0.4)} .location{font-size:.8rem;letter-spacing:.15em;text-transform:uppercase;opacity:.6;margin-bottom:4px} .city{font-size:1.6rem;font-weight:700;margin-bottom:24px} .temp-row{display:flex;align-items:flex-start;gap:8px;margin-bottom:8px} .temp{font-size:5rem;font-weight:200;line-height:1} .unit{font-size:1.5rem;margin-top:12px;opacity:.5} .desc{font-size:1rem;opacity:.7;margin-bottom:28px;text-transform:capitalize} .stats{display:grid;grid-template-columns:1fr 1fr 1fr;gap:12px} .stat{background:rgba(255,255,255,0.06);border-radius:14px;padding:14px;text-align:center} .stat-val{font-size:1.1rem;font-weight:600} .stat-lbl{font-size:.65rem;opacity:.5;text-transform:uppercase;letter-spacing:.1em;margin-top:4px} .toggle{margin-top:24px;display:flex;gap:8px} .toggle button{flex:1;padding:10px;border-radius:99px;border:1px solid rgba(255,255,255,.2);}</style></head><body></body></html>
```

## License

MIT
