// Package hub fans snapshots out to connected browsers over Server-Sent
// Events.
package hub

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/xphox2/orca-mission-control/internal/model"
)

// keepAliveInterval is how often the stream writes a comment line so idle
// connections stay open. It is a variable so tests can shorten it.
var keepAliveInterval = 15 * time.Second

// client is one connected browser. Its channel has exactly one slot and
// holds only the newest snapshot, so Publish never blocks on a slow client:
// a client that cannot keep up drops the snapshots it has not read yet and
// only ever sees the newest one.
type client struct {
	ch chan model.Snapshot
}

// Hub tracks connected clients.
type Hub struct {
	mu        sync.Mutex
	clients   map[*client]struct{}
	latest    model.Snapshot
	hasLatest bool // whether latest holds a published snapshot
}

// New creates a hub.
func New() *Hub {
	return &Hub{clients: map[*client]struct{}{}}
}

// Publish sends a snapshot to every connected client. It never blocks on a
// slow client: a client that cannot keep up gets only the newest snapshot.
// The snapshot is also kept as the latest one, which every client that
// connects later receives immediately.
func (h *Hub) Publish(s model.Snapshot) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.latest = s
	h.hasLatest = true
	for c := range h.clients {
		select {
		case c.ch <- s:
		default:
			// The client has not read its queued snapshot yet: drop that
			// one and put the newer one in its place. The lock is held, so
			// nothing else can refill the slot in between.
			select {
			case <-c.ch:
			default:
			}
			select {
			case c.ch <- s:
			default:
			}
		}
	}
}

// ServeHTTP handles GET /api/stream: it sends the latest snapshot at once,
// then one "state" event per Publish, and a comment line every 15 seconds to
// keep the connection open.
func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming is not supported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")

	// Register the client and take the latest snapshot under one lock hold:
	// a Publish that lands before this point is delivered as the latest
	// snapshot below, and a Publish that lands after arrives on the client
	// channel. Either way no snapshot is lost and none is sent twice.
	c := &client{ch: make(chan model.Snapshot, 1)}
	h.mu.Lock()
	h.clients[c] = struct{}{}
	latest, hasLatest := h.latest, h.hasLatest
	h.mu.Unlock()
	defer h.remove(c)

	if hasLatest {
		if !writeState(w, latest) {
			return
		}
	}
	flusher.Flush() // send the response headers right away

	ticker := time.NewTicker(keepAliveInterval)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case s := <-c.ch:
			if !writeState(w, s) {
				return
			}
			flusher.Flush()
		case <-ticker.C:
			if _, err := fmt.Fprint(w, ": keep-alive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

// Clients returns the number of connected clients.
func (h *Hub) Clients() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.clients)
}

// remove drops a client once its request context has ended.
func (h *Hub) remove(c *client) {
	h.mu.Lock()
	delete(h.clients, c)
	h.mu.Unlock()
}

// writeState writes one SSE frame carrying the snapshot as JSON:
//
//	event: state
//	data: <json>
//	(blank line)
//
// json.Marshal never emits a raw newline, so the frame is always well formed.
// It reports whether the write succeeded.
func writeState(w http.ResponseWriter, s model.Snapshot) bool {
	data, err := json.Marshal(s)
	if err != nil {
		return false
	}
	if _, err := fmt.Fprintf(w, "event: state\ndata: %s\n\n", data); err != nil {
		return false
	}
	return true
}
