package main

import (
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/nambui/coding-platform/internal/bus"
	"github.com/nambui/coding-platform/internal/config"
	"github.com/nambui/coding-platform/internal/orchestrator"
	"github.com/nambui/coding-platform/internal/server"
	"github.com/nambui/coding-platform/internal/workspace"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	msgBus := bus.NewMessageBus()
	wsManager := workspace.NewManager(cfg.Workspace.BasePath)
	orch := orchestrator.New(cfg, msgBus, wsManager)
	srv := server.New(cfg, msgBus, orch)

	go func() {
		log.Printf("Server listening on %s", cfg.Server.Address)
		if err := srv.Listen(cfg.Server.Address); err != nil {
			log.Fatalf("server: %v", err)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	log.Println("Shutting down…")
	_ = srv.Shutdown()
}
