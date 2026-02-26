package server

import (
	"encoding/json"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/cors"
	"github.com/gofiber/fiber/v2/middleware/logger"
	"github.com/gofiber/websocket/v2"

	"github.com/nambui/coding-platform/internal/bus"
	"github.com/nambui/coding-platform/internal/config"
	"github.com/nambui/coding-platform/internal/orchestrator"
)

type Server struct {
	app          *fiber.App
	config       *config.Config
	bus          *bus.MessageBus
	orchestrator *orchestrator.Orchestrator
}

func New(cfg *config.Config, msgBus *bus.MessageBus, orch *orchestrator.Orchestrator) *Server {
	app := fiber.New(fiber.Config{ErrorHandler: defaultErrorHandler})
	app.Use(cors.New())
	app.Use(logger.New())

	s := &Server{app: app, config: cfg, bus: msgBus, orchestrator: orch}
	s.registerRoutes()
	go s.startMessageBusListener()
	return s
}

func (s *Server) Listen(addr string) error {
	return s.app.Listen(addr)
}

func (s *Server) Shutdown() error {
	return s.app.Shutdown()
}

func (s *Server) registerRoutes() {
	s.app.Get("/health", func(c *fiber.Ctx) error {
		return c.JSON(fiber.Map{"status": "ok"})
	})

	api := s.app.Group("/api/v1")

	// List sessions
	api.Get("/sessions", func(c *fiber.Ctx) error {
		sessions, err := s.orchestrator.ListSessions(c.Context())
		if err != nil {
			return c.Status(500).JSON(fiber.Map{"error": err.Error()})
		}
		return c.JSON(sessions)
	})

	// Create a new session
	api.Post("/sessions", func(c *fiber.Ctx) error {
		var body struct {
			HTML string `json:"html"`
		}
		if err := c.BodyParser(&body); err != nil || body.HTML == "" {
			return c.Status(400).JSON(fiber.Map{"error": "html field is required"})
		}
		id, err := s.orchestrator.CreateSession(c.Context(), body.HTML)
		if err != nil {
			return c.Status(500).JSON(fiber.Map{"error": err.Error()})
		}
		return c.Status(201).JSON(fiber.Map{"session_id": id})
	})

	// Get session info
	api.Get("/sessions/:id", func(c *fiber.Ctx) error {
		state, err := s.orchestrator.GetSession(c.Context(), c.Params("id"))
		if err != nil {
			return c.Status(404).JSON(fiber.Map{"error": err.Error()})
		}
		return c.JSON(state)
	})

	// Post a message to a session
	api.Post("/sessions/:id/messages", func(c *fiber.Ctx) error {
		var body struct {
			Content string `json:"content"`
		}
		if err := c.BodyParser(&body); err != nil {
			return c.Status(400).JSON(fiber.Map{"error": "invalid body"})
		}
		s.bus.PublishInbound(c.Params("id"), body.Content, nil)
		return c.JSON(fiber.Map{"status": "received"})
	})

	// Continue an existing session (alias for /messages)
	api.Post("/sessions/:id/continue", func(c *fiber.Ctx) error {
		var body struct {
			Content string `json:"content"`
		}
		if err := c.BodyParser(&body); err != nil {
			return c.Status(400).JSON(fiber.Map{"error": "invalid body"})
		}
		s.bus.PublishInbound(c.Params("id"), body.Content, nil)
		return c.JSON(fiber.Map{"status": "continued"})
	})

	// Get tasks for a session
	api.Get("/sessions/:id/tasks", func(c *fiber.Ctx) error {
		tasks, err := s.orchestrator.GetTasks(c.Context(), c.Params("id"))
		if err != nil {
			return c.Status(404).JSON(fiber.Map{"error": err.Error()})
		}
		return c.JSON(tasks)
	})

	// Get dependency knowledge graph for a session
	api.Get("/sessions/:id/dependency-graph", func(c *fiber.Ctx) error {
		graph, err := s.orchestrator.GetDependencyGraph(c.Context(), c.Params("id"))
		if err != nil {
			return c.Status(404).JSON(fiber.Map{"error": err.Error()})
		}
		return c.JSON(graph)
	})

	// Get calibrated token/cost summary for a session
	api.Get("/sessions/:id/cost", func(c *fiber.Ctx) error {
		summary, err := s.orchestrator.GetCostSummary(c.Context(), c.Params("id"))
		if err != nil {
			return c.Status(404).JSON(fiber.Map{"error": err.Error()})
		}
		return c.JSON(summary)
	})

	// Get memory hierarchy tree for a session
	api.Get("/sessions/:id/memory-tree", func(c *fiber.Ctx) error {
		tree, err := s.orchestrator.GetMemoryTree(c.Context(), c.Params("id"))
		if err != nil {
			return c.Status(404).JSON(fiber.Map{"error": err.Error()})
		}
		return c.JSON(tree)
	})

	// WebSocket upgrade middleware
	s.app.Use("/ws", func(c *fiber.Ctx) error {
		if websocket.IsWebSocketUpgrade(c) {
			return c.Next()
		}
		return fiber.ErrUpgradeRequired
	})

	// WebSocket handler
	s.app.Get("/ws/:session_id", websocket.New(func(conn *websocket.Conn) {
		sessionID := conn.Params("session_id")
		outboundCh := s.bus.Subscribe(bus.MessageTypeOutbound)
		agentCh := s.bus.Subscribe(bus.MessageTypeAgent)
		kanbanCh := s.bus.Subscribe(bus.MessageTypeKanban)
		defer func() {
			s.bus.Unsubscribe(bus.MessageTypeOutbound, outboundCh)
			s.bus.Unsubscribe(bus.MessageTypeAgent, agentCh)
			s.bus.Unsubscribe(bus.MessageTypeKanban, kanbanCh)
			_ = conn.Close()
		}()

		// Read messages from client and publish as inbound
		go func() {
			for {
				_, msg, err := conn.ReadMessage()
				if err != nil {
					return
				}
				s.bus.PublishInbound(sessionID, string(msg), nil)
			}
		}()

		// Fan out bus messages to WS client
		for {
			var m bus.Message
			select {
			case m = <-outboundCh:
			case m = <-agentCh:
			case m = <-kanbanCh:
			}
			if m.SessionID != sessionID {
				continue
			}
			data, _ := json.Marshal(m)
			if err := conn.WriteMessage(1, data); err != nil {
				return
			}
		}
	}))
}

func (s *Server) startMessageBusListener() {
	// Intentionally empty — WS handlers subscribe directly
}

func defaultErrorHandler(c *fiber.Ctx, err error) error {
	code := fiber.StatusInternalServerError
	if e, ok := err.(*fiber.Error); ok {
		code = e.Code
	}
	return c.Status(code).JSON(fiber.Map{"error": err.Error()})
}
