package bus

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestPublishConsume(t *testing.T) {
	mb := NewMessageBusv2()
	defer mb.Close()

	ctx := context.Background()

	msg := InboundMessage{
		Channel:  "test",
		SenderID: "user1",
		ChatID:   "chat1",
		Content:  "hello",
	}

	if err := mb.PublishInbound(ctx, msg); err != nil {
		t.Fatalf("PublishInbound failed: %v", err)
	}

	got, ok := mb.ConsumeInbound(ctx)
	if !ok {
		t.Fatal("ConsumeInbound returned ok=false")
	}
	if got.Content != "hello" {
		t.Fatalf("expected content 'hello', got %q", got.Content)
	}
	if got.Channel != "test" {
		t.Fatalf("expected channel 'test', got %q", got.Channel)
	}
}

func TestPublishOutboundSubscribe(t *testing.T) {
	mb := NewMessageBusv2()
	defer mb.Close()

	ctx := context.Background()

	msg := OutboundMessage{
		Channel: "telegram",
		ChatID:  "123",
		Content: "world",
	}

	if err := mb.PublishOutbound(ctx, msg); err != nil {
		t.Fatalf("PublishOutbound failed: %v", err)
	}

	got, ok := mb.SubscribeOutbound(ctx)
	if !ok {
		t.Fatal("SubscribeOutbound returned ok=false")
	}
	if got.Content != "world" {
		t.Fatalf("expected content 'world', got %q", got.Content)
	}
}

func TestPublishInbound_ContextCancel(t *testing.T) {
	mb := NewMessageBusv2()
	defer mb.Close()

	// Fill the buffer
	ctx := context.Background()
	for i := range defaultBusBufferSize {
		if err := mb.PublishInbound(ctx, InboundMessage{Content: "fill"}); err != nil {
			t.Fatalf("fill failed at %d: %v", i, err)
		}
	}

	// Now buffer is full; publish with a canceled context
	cancelCtx, cancel := context.WithCancel(context.Background())
	cancel()

	err := mb.PublishInbound(cancelCtx, InboundMessage{Content: "overflow"})
	if err == nil {
		t.Fatal("expected error from canceled context, got nil")
	}
	if err != context.Canceled {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

func TestPublishInbound_BusClosed(t *testing.T) {
	mb := NewMessageBusv2()
	mb.Close()

	err := mb.PublishInbound(context.Background(), InboundMessage{Content: "test"})
	if err != ErrorBusClosed {
		t.Fatalf("expected ErrorBusClosed, got %v", err)
	}
}

func TestPublishOutbound_BusClosed(t *testing.T) {
	mb := NewMessageBusv2()
	mb.Close()

	err := mb.PublishOutbound(context.Background(), OutboundMessage{Content: "test"})
	if err != ErrorBusClosed {
		t.Fatalf("expected ErrorBusClosed, got %v", err)
	}
}

func TestConsumeInbound_ContextCancel(t *testing.T) {
	mb := NewMessageBusv2()
	defer mb.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, ok := mb.ConsumeInbound(ctx)
	if ok {
		t.Fatal("expected ok=false when context is canceled")
	}
}

func TestConsumeInbound_BusClosed(t *testing.T) {
	mb := NewMessageBusv2()
	mb.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	_, ok := mb.ConsumeInbound(ctx)
	if ok {
		t.Fatal("expected ok=false when bus is closed")
	}
}

func TestSubscribeOutbound_BusClosed(t *testing.T) {
	mb := NewMessageBusv2()
	mb.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	_, ok := mb.SubscribeOutbound(ctx)
	if ok {
		t.Fatal("expected ok=false when bus is closed")
	}
}

func TestConcurrentPublishClose(t *testing.T) {
	mb := NewMessageBusv2()
	ctx := context.Background()

	const numGoroutines = 100
	var wg sync.WaitGroup
	wg.Add(numGoroutines + 1)

	// Spawn many goroutines trying to publish
	for range numGoroutines {
		go func() {
			defer wg.Done()
			// Use a short timeout context so we don't block forever after close
			publishCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
			defer cancel()
			// Errors are expected; we just must not panic or deadlock
			_ = mb.PublishInbound(publishCtx, InboundMessage{Content: "concurrent"})
		}()
	}

	// Close from another goroutine
	go func() {
		defer wg.Done()
		time.Sleep(5 * time.Millisecond)
		mb.Close()
	}()

	// Must complete without deadlock
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		// success
	case <-time.After(5 * time.Second):
		t.Fatal("test timed out - possible deadlock")
	}
}

func TestPublishInbound_FullBuffer(t *testing.T) {
	mb := NewMessageBusv2()
	defer mb.Close()

	ctx := context.Background()

	// Fill the buffer
	for i := range defaultBusBufferSize {
		if err := mb.PublishInbound(ctx, InboundMessage{Content: "fill"}); err != nil {
			t.Fatalf("fill failed at %d: %v", i, err)
		}
	}

	// Buffer is full; publish with short timeout
	timeoutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()

	err := mb.PublishInbound(timeoutCtx, InboundMessage{Content: "overflow"})
	if err == nil {
		t.Fatal("expected error when buffer is full and context times out")
	}
	if err != context.DeadlineExceeded {
		t.Fatalf("expected context.DeadlineExceeded, got %v", err)
	}
}

func TestCloseIdempotent(t *testing.T) {
	mb := NewMessageBusv2()

	// Multiple Close calls must not panic
	mb.Close()
	mb.Close()
	mb.Close()

	// After close, publish should return ErrorBusClosed
	err := mb.PublishInbound(context.Background(), InboundMessage{Content: "test"})
	if err != ErrorBusClosed {
		t.Fatalf("expected ErrorBusClosed after multiple closes, got %v", err)
	}
}

// ── Agent channel tests ─────────────────────────────────────────────────────

func TestPublishAgentSubscribe(t *testing.T) {
	mb := NewMessageBusv2()
	defer mb.Close()

	ctx := context.Background()

	msg := AgentMessage{
		SessionID: "sess-1",
		AgentID:   "analyzer",
		Content:   "Analysing…",
		Metadata:  map[string]interface{}{"loop": 1},
	}

	if err := mb.PublishAgent(ctx, msg); err != nil {
		t.Fatalf("PublishAgent failed: %v", err)
	}

	got, ok := mb.SubscribeAgent(ctx)
	if !ok {
		t.Fatal("SubscribeAgent returned ok=false")
	}
	if got.AgentID != "analyzer" {
		t.Fatalf("expected AgentID 'analyzer', got %q", got.AgentID)
	}
	if got.Content != "Analysing…" {
		t.Fatalf("expected content 'Analysing…', got %q", got.Content)
	}
	if got.SessionID != "sess-1" {
		t.Fatalf("expected SessionID 'sess-1', got %q", got.SessionID)
	}
}

func TestPublishAgent_BusClosed(t *testing.T) {
	mb := NewMessageBusv2()
	mb.Close()

	err := mb.PublishAgent(context.Background(), AgentMessage{Content: "test"})
	if err != ErrorBusClosed {
		t.Fatalf("expected ErrorBusClosed, got %v", err)
	}
}

func TestSubscribeAgent_BusClosed(t *testing.T) {
	mb := NewMessageBusv2()
	mb.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	_, ok := mb.SubscribeAgent(ctx)
	if ok {
		t.Fatal("expected ok=false when bus is closed")
	}
}

// ── Kanban channel tests ────────────────────────────────────────────────────

func TestPublishKanbanSubscribe(t *testing.T) {
	mb := NewMessageBusv2()
	defer mb.Close()

	ctx := context.Background()

	msg := KanbanMessage{
		SessionID: "sess-2",
		Metadata:  map[string]interface{}{"action": "phase_change", "phase": "analyzing"},
	}

	if err := mb.PublishKanban(ctx, msg); err != nil {
		t.Fatalf("PublishKanban failed: %v", err)
	}

	got, ok := mb.SubscribeKanban(ctx)
	if !ok {
		t.Fatal("SubscribeKanban returned ok=false")
	}
	if got.SessionID != "sess-2" {
		t.Fatalf("expected SessionID 'sess-2', got %q", got.SessionID)
	}
	if got.Metadata["action"] != "phase_change" {
		t.Fatalf("expected action 'phase_change', got %v", got.Metadata["action"])
	}
}

func TestPublishKanban_BusClosed(t *testing.T) {
	mb := NewMessageBusv2()
	mb.Close()

	err := mb.PublishKanban(context.Background(), KanbanMessage{SessionID: "x"})
	if err != ErrorBusClosed {
		t.Fatalf("expected ErrorBusClosed, got %v", err)
	}
}

func TestSubscribeKanban_BusClosed(t *testing.T) {
	mb := NewMessageBusv2()
	mb.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	_, ok := mb.SubscribeKanban(ctx)
	if ok {
		t.Fatal("expected ok=false when bus is closed")
	}
}

// ── Close drains all channels ───────────────────────────────────────────────

func TestCloseDrainsAllChannels(t *testing.T) {
	mb := NewMessageBusv2()
	ctx := context.Background()

	// Publish one message to each channel
	_ = mb.PublishInbound(ctx, InboundMessage{Content: "in"})
	_ = mb.PublishOutbound(ctx, OutboundMessage{Content: "out"})
	_ = mb.PublishOutboundMedia(ctx, OutboundMediaMessage{Channel: "c"})
	_ = mb.PublishAgent(ctx, AgentMessage{Content: "agent"})
	_ = mb.PublishKanban(ctx, KanbanMessage{SessionID: "k"})

	// Close should drain without panic
	mb.Close()

	// All publishes should return ErrorBusClosed now
	if err := mb.PublishAgent(ctx, AgentMessage{}); err != ErrorBusClosed {
		t.Fatalf("expected ErrorBusClosed after close, got %v", err)
	}
	if err := mb.PublishKanban(ctx, KanbanMessage{}); err != ErrorBusClosed {
		t.Fatalf("expected ErrorBusClosed after close, got %v", err)
	}
}
