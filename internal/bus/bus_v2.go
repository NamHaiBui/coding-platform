package bus

import (
	"context"
	"errors"
	"sync/atomic"

	"github.com/nambui/coding-platform/internal/logger"
)

const defaultBusBufferSize = 100

var ErrorBusClosed = errors.New("message bus is closed")

type MessageBusv2 struct {
	inbound       chan InboundMessage
	outbound      chan OutboundMessage
	outboundMedia chan OutboundMediaMessage
	agent         chan AgentMessage
	kanban        chan KanbanMessage
	done          chan struct{}
	closed        atomic.Bool
}

func NewMessageBusv2() *MessageBusv2 {
	return &MessageBusv2{
		inbound:       make(chan InboundMessage, defaultBusBufferSize),
		outbound:      make(chan OutboundMessage, defaultBusBufferSize),
		outboundMedia: make(chan OutboundMediaMessage, defaultBusBufferSize),
		agent:         make(chan AgentMessage, defaultBusBufferSize),
		kanban:        make(chan KanbanMessage, defaultBusBufferSize),
		done:          make(chan struct{}),
	}
}

func (mb *MessageBusv2) PublishInbound(ctx context.Context, msg InboundMessage) error {
	if mb.closed.Load() {
		return ErrorBusClosed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case mb.inbound <- msg:
		return nil
	case <-mb.done:
		return ErrorBusClosed
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (mb *MessageBusv2) ConsumeInbound(ctx context.Context) (InboundMessage, bool) {
	select {
	case msg, ok := <-mb.inbound:
		return msg, ok
	case <-mb.done:
		return InboundMessage{}, false
	case <-ctx.Done():
		return InboundMessage{}, false
	}
}

func (mb *MessageBusv2) PublishOutbound(ctx context.Context, msg OutboundMessage) error {
	if mb.closed.Load() {
		return ErrorBusClosed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case mb.outbound <- msg:
		return nil
	case <-mb.done:
		return ErrorBusClosed
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (mb *MessageBusv2) SubscribeOutbound(ctx context.Context) (OutboundMessage, bool) {
	select {
	case msg, ok := <-mb.outbound:
		return msg, ok
	case <-mb.done:
		return OutboundMessage{}, false
	case <-ctx.Done():
		return OutboundMessage{}, false
	}

}

func (mb *MessageBusv2) PublishOutboundMedia(ctx context.Context, msg OutboundMediaMessage) error {
	if mb.closed.Load() {
		return ErrorBusClosed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case mb.outboundMedia <- msg:
		return nil
	case <-mb.done:
		return ErrorBusClosed
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (mb *MessageBusv2) SubscribeOutboundMedia(ctx context.Context) (OutboundMediaMessage, bool) {
	select {
	case msg, ok := <-mb.outboundMedia:
		return msg, ok
	case <-mb.done:
		return OutboundMediaMessage{}, false
	case <-ctx.Done():
		return OutboundMediaMessage{}, false
	}
}

func (mb *MessageBusv2) PublishAgent(ctx context.Context, msg AgentMessage) error {
	if mb.closed.Load() {
		return ErrorBusClosed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case mb.agent <- msg:
		return nil
	case <-mb.done:
		return ErrorBusClosed
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (mb *MessageBusv2) SubscribeAgent(ctx context.Context) (AgentMessage, bool) {
	select {
	case msg, ok := <-mb.agent:
		return msg, ok
	case <-mb.done:
		return AgentMessage{}, false
	case <-ctx.Done():
		return AgentMessage{}, false
	}
}

func (mb *MessageBusv2) PublishKanban(ctx context.Context, msg KanbanMessage) error {
	if mb.closed.Load() {
		return ErrorBusClosed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case mb.kanban <- msg:
		return nil
	case <-mb.done:
		return ErrorBusClosed
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (mb *MessageBusv2) SubscribeKanban(ctx context.Context) (KanbanMessage, bool) {
	select {
	case msg, ok := <-mb.kanban:
		return msg, ok
	case <-mb.done:
		return KanbanMessage{}, false
	case <-ctx.Done():
		return KanbanMessage{}, false
	}
}

func (mb *MessageBusv2) Close() {
	if mb.closed.CompareAndSwap(false, true) {
		close(mb.done)
		// Drain all buffered channels so that messages are not lost silently
		// Channels are NOT closed to avoid send-on-closed panics from the concurrent publishers
		var drained int = 0
		for {
			select {
			case <-mb.inbound:
				drained++
			default:
				goto doneInbound
			}
		}
	doneInbound:
		for {
			select {
			case <-mb.outbound:
				drained++
			default:
				goto doneOutbound
			}
		}
	doneOutbound:
		for {
			select {
			case <-mb.outboundMedia:
				drained++
			default:
				goto doneOutboundMedia
			}
		}
	doneOutboundMedia:
		for {
			select {
			case <-mb.agent:
				drained++
			default:
				goto doneAgent
			}
		}
	doneAgent:
		for {
			select {
			case <-mb.kanban:
				drained++
			default:
				goto doneKanban
			}
		}
	doneKanban:
		if drained > 0 {
			logger.DebugCF("bus", "Drained buffered messages during close", map[string]any{
				"count": drained,
			})
		}
	}

}
