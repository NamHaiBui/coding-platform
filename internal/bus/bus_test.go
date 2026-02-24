package bus

import "testing"

func TestUnsubscribeStopsDelivery(t *testing.T) {
	mb := NewMessageBus()
	ch := mb.Subscribe(MessageTypeOutbound)

	mb.PublishOutbound("s1", "first", nil)
	select {
	case msg := <-ch:
		if msg.Content != "first" {
			t.Fatalf("unexpected message content: %s", msg.Content)
		}
	default:
		t.Fatal("expected first message to be delivered")
	}

	mb.Unsubscribe(MessageTypeOutbound, ch)
	mb.PublishOutbound("s1", "second", nil)

	_, ok := <-ch
	if ok {
		t.Fatal("expected channel to be closed after unsubscribe")
	}
}
