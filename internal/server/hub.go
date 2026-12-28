package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
)

// Event is a typed Server-Sent Event matching the Tiamat Harness SSE contract.
type Event struct {
	Type string `json:"type"`
	Data any    `json:"data"`
}

// Hub fans out real-time session events to all active SSE subscribers.
type Hub struct {
	mu        sync.RWMutex
	subs      map[string]map[chan Event]struct{}
	onPublish func(sessionID string, evt Event)
}

func NewHub() *Hub {
	return &Hub{
		subs: make(map[string]map[chan Event]struct{}),
	}
}

// SetOnPublish registers an optional observer invoked on every Publish call.
func (h *Hub) SetOnPublish(fn func(sessionID string, evt Event)) {
	h.mu.Lock()
	h.onPublish = fn
	h.mu.Unlock()
}

func (h *Hub) Subscribe(sessionID string) (<-chan Event, func()) {
	ch := make(chan Event, 64)
	h.mu.Lock()
	if h.subs[sessionID] == nil {
		h.subs[sessionID] = make(map[chan Event]struct{})
	}
	h.subs[sessionID][ch] = struct{}{}
	h.mu.Unlock()

	cancel := func() {
		h.mu.Lock()
		if set, ok := h.subs[sessionID]; ok {
			if _, exists := set[ch]; exists {
				delete(set, ch)
				close(ch)
			}
			if len(set) == 0 {
				delete(h.subs, sessionID)
			}
		}
		h.mu.Unlock()
	}
	return ch, cancel
}

func (h *Hub) Publish(sessionID string, evt Event) {
	h.mu.RLock()
	set := h.subs[sessionID]
	cb := h.onPublish
	for ch := range set {
		select {
		case ch <- evt:
		default:
			// Slow consumer: drop rather than blocking the agent goroutine.
		}
	}
	h.mu.RUnlock()
	if cb != nil {
		cb(sessionID, evt)
	}
}

func writeSSEEvent(w http.ResponseWriter, flusher http.Flusher, evt Event) error {
	payload, err := json.Marshal(evt.Data)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", evt.Type, payload); err != nil {
		return err
	}
	if flusher != nil {
		flusher.Flush()
	}
	return nil
}
