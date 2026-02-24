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

- [ ] Implement Analyzer agent
- [ ] Implement FrontendCoder agent
- [ ] Implement BackendCoder agent
- [ ] Implement Tester agent with Playwright
- [ ] Implement Reviewer agent
- [ ] Add template bricks (kb/)
- [ ] Build React Kanban frontend
- [ ] Add git operations tool
- [ ] Implement Docker sandbox controller
- [ ] Add session persistence

## License

MIT
