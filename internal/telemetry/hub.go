package telemetry

import (
	"context"
	"encoding/json"
	"sync"
	"time"
)

// Hub manages Server-Sent Events subscribers and broadcasts periodic telemetry snapshots.
type Hub struct {
	collector *Collector
	mu        sync.RWMutex
	clients   map[chan []byte]struct{}
}

// NewHub creates a new telemetry broadcast hub backed by the given Collector.
func NewHub(collector *Collector) *Hub {
	return &Hub{
		collector: collector,
		clients:   make(map[chan []byte]struct{}),
	}
}

// Subscribe registers a client channel and returns an unsubscribe cleanup function.
func (h *Hub) Subscribe() (<-chan []byte, func()) {
	ch := make(chan []byte, 4)

	h.mu.Lock()
	h.clients[ch] = struct{}{}
	h.mu.Unlock()
	h.collector.IncSSE()

	// Send immediate initial snapshot so new clients render without waiting for the next tick.
	if payload, err := json.Marshal(h.collector.Snapshot()); err == nil {
		select {
		case ch <- payload:
		default:
		}
	}

	cleanup := func() {
		h.mu.Lock()
		if _, exists := h.clients[ch]; exists {
			delete(h.clients, ch)
			close(ch)
			h.collector.DecSSE()
		}
		h.mu.Unlock()
	}

	return ch, cleanup
}

// Start runs the periodic telemetry broadcast loop until ctx is canceled.
func (h *Hub) Start(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			h.broadcastOnce()
		}
	}
}

func (h *Hub) broadcastOnce() {
	h.mu.RLock()
	hasClients := len(h.clients) > 0
	h.mu.RUnlock()
	if !hasClients {
		return
	}

	payload, err := json.Marshal(h.collector.Snapshot())
	if err != nil {
		return
	}

	h.mu.RLock()
	defer h.mu.RUnlock()
	for ch := range h.clients {
		select {
		case ch <- payload:
		default:
			// Drop frame for slow subscribers rather than stalling other clients.
		}
	}
}
