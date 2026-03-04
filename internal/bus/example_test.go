package bus_test

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/nambui/coding-platform/internal/bus"
)

// Example_busV2Lifecycle shows a full publish → consume cycle using MessageBusv2.
func Example_busV2Lifecycle() {
	mb := bus.NewMessageBusv2()
	defer mb.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	var wg sync.WaitGroup

	// ── Producer: simulate the orchestrator publishing messages ──────────
	wg.Add(1)
	go func() {
		defer wg.Done()

		// 1. Inbound — user sends "start" to kick off a session.
		_ = mb.PublishInbound(ctx, bus.InboundMessage{
			Channel:    "cli",
			SenderID:   "user-1",
			ChatID:     "session-abc",
			Content:    "start",
			SessionKey: "session-abc",
		})

		// 2. Outbound — orchestrator replies to the user.
		_ = mb.PublishOutbound(ctx, bus.OutboundMessage{
			Channel: "cli",
			ChatID:  "session-abc",
			Content: "🔍 Analysing your HTML…",
		})

		// 3. Outbound media — e.g. generated screenshot.
		_ = mb.PublishOutboundMedia(ctx, bus.OutboundMediaMessage{
			Channel: "cli",
			ChatID:  "session-abc",
			Parts: []bus.MediaPart{
				{Type: "image", Ref: "media://screenshot-1", Caption: "Build preview"},
			},
		})
	}()

	// ── Consumer: simulate the CLI or WS reader draining each channel ───
	wg.Add(1)
	go func() {
		defer wg.Done()

		// Drain inbound (orchestrator side)
		in, ok := mb.ConsumeInbound(ctx)
		if ok {
			fmt.Printf("inbound:  channel=%s content=%q\n", in.Channel, in.Content)
		}

		// Drain outbound (UI side)
		out, ok := mb.SubscribeOutbound(ctx)
		if ok {
			fmt.Printf("outbound: channel=%s content=%q\n", out.Channel, out.Content)
		}

		// Drain outbound media
		media, ok := mb.SubscribeOutboundMedia(ctx)
		if ok {
			fmt.Printf("media:    channel=%s parts=%d caption=%q\n", media.Channel, len(media.Parts), media.Parts[0].Caption)
		}
	}()

	wg.Wait()

	// Output:
	// inbound:  channel=cli content="start"
	// outbound: channel=cli content="🔍 Analysing your HTML…"
	// media:    channel=cli parts=1 caption="Build preview"
}
