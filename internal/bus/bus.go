package bus

import (
	"sync"
)

// MessageType represents the type of message
type MessageType string

const (
	MessageTypeInbound  MessageType = "inbound"
	MessageTypeOutbound MessageType = "outbound"
	MessageTypeAgent    MessageType = "agent"
	MessageTypeKanban   MessageType = "kanban"
)

// Message represents a message on the bus
type Message struct {
	Type      MessageType            `json:"type"`
	SessionID string                 `json:"session_id"`
	AgentID   string                 `json:"agent_id,omitempty"`
	Content   string                 `json:"content"`
	Metadata  map[string]interface{} `json:"metadata,omitempty"`
}

// MessageBus provides pub/sub messaging for inter-service communication
type MessageBus struct {
	subscribers map[MessageType][]chan Message
	mu          sync.RWMutex
}

func NewMessageBus() *MessageBus {
	return &MessageBus{
		subscribers: make(map[MessageType][]chan Message),
	}
}

// Subscribe creates a channel that receives messages of the specified type
func (mb *MessageBus) Subscribe(msgType MessageType) chan Message {
	mb.mu.Lock()
	defer mb.mu.Unlock()

	ch := make(chan Message, 100) // Buffered channel
	mb.subscribers[msgType] = append(mb.subscribers[msgType], ch)
	return ch
}

// Unsubscribe removes a channel subscriber for a specific message type.
func (mb *MessageBus) Unsubscribe(msgType MessageType, ch chan Message) {
	mb.mu.Lock()
	defer mb.mu.Unlock()

	subs, ok := mb.subscribers[msgType]
	if !ok {
		return
	}

	for i, sub := range subs {
		if sub == ch {
			close(sub)
			mb.subscribers[msgType] = append(subs[:i], subs[i+1:]...)
			if len(mb.subscribers[msgType]) == 0 {
				delete(mb.subscribers, msgType)
			}
			return
		}
	}
}

// Publish sends a message to all subscribers of its type
func (mb *MessageBus) Publish(msg Message) {
	mb.mu.RLock()
	defer mb.mu.RUnlock()

	if subs, ok := mb.subscribers[msg.Type]; ok {
		for _, ch := range subs {
			select {
			case ch <- msg:
			default:
				// Channel full, skip
			}
		}
	}
}

// PublishInbound publishes an inbound message (from user/external)
func (mb *MessageBus) PublishInbound(sessionID, content string, metadata map[string]interface{}) {
	mb.Publish(Message{
		Type:      MessageTypeInbound,
		SessionID: sessionID,
		Content:   content,
		Metadata:  metadata,
	})
}

// PublishOutbound publishes an outbound message (to user/external)
func (mb *MessageBus) PublishOutbound(sessionID, content string, metadata map[string]interface{}) {
	mb.Publish(Message{
		Type:      MessageTypeOutbound,
		SessionID: sessionID,
		Content:   content,
		Metadata:  metadata,
	})
}

// PublishAgent publishes an agent status update
func (mb *MessageBus) PublishAgent(sessionID, agentID, content string, metadata map[string]interface{}) {
	mb.Publish(Message{
		Type:      MessageTypeAgent,
		SessionID: sessionID,
		AgentID:   agentID,
		Content:   content,
		Metadata:  metadata,
	})
}

// PublishKanban publishes a Kanban board update
func (mb *MessageBus) PublishKanban(sessionID string, metadata map[string]interface{}) {
	mb.Publish(Message{
		Type:      MessageTypeKanban,
		SessionID: sessionID,
		Metadata:  metadata,
	})
}
