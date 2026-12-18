package telemetry

import (
	"context"
	"encoding/json"
	"sync"
	"time"
)

const defaultMaxSSEClients = 100

// Hub manages Server-Sent Events subscribers and broadcasts periodic telemetry snapshots.
type Hub struct {
	collector  *Collector
	maxClients int
	mu         sync.RWMutex
	clients    map[chan []byte]struct{}
	closed     bool
}

// NewHub creates a new telemetry broadcast hub backed by the given Collector.
func NewHub(collector *Collector) *Hub {
	return NewHubWithLimit(collector, defaultMaxSSEClients)
}

// NewHubWithLimit creates a telemetry broadcast hub with an explicit maximum concurrent client cap.
func NewHubWithLimit(collector *Collector, maxClients int) *Hub {
	if maxClients < 1 {
		maxClients = defaultMaxSSEClients
	}
	return &Hub{
		collector:  collector,
		maxClients: maxClients,
		clients:    make(map[chan []byte]struct{}),
	}
}

// Subscribe registers a client channel and returns an unsubscribe cleanup function.
// If the hub is full or closed, ok is false.
func (h *Hub) TrySubscribe() (<-chan []byte, func(), bool) {
	ch := make(chan []byte, 4)

	h.mu.Lock()
	if h.closed || len(h.clients) >= h.maxClients {
		h.mu.Unlock()
		return nil, func() {}, false
	}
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

	return ch, cleanup, true
}

// Subscribe registers a client channel and returns an unsubscribe cleanup function.
func (h *Hub) Subscribe() (<-chan []byte, func()) {
	ch, cleanup, _ := h.TrySubscribe()
	return ch, cleanup
}

// CloseAll closes all active subscriber channels so streaming HTTP handlers exit promptly on shutdown.
func (h *Hub) CloseAll() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for ch := range h.clients {
		delete(h.clients, ch)
		close(ch)
		h.collector.DecSSE()
	}
}

// Start runs the periodic telemetry broadcast loop until ctx is canceled.
func (h *Hub) Start(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			h.CloseAll()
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
