// Tests for the hub: SSE framing, the newest-snapshot-wins client buffer,
// client bookkeeping and keep-alive.
package hub

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xphox2/orca-mission-control/internal/model"
)

// testEpoch is a fixed timestamp so streamed snapshots can be compared after
// the JSON round trip.
var testEpoch = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

// snapshotWith returns a snapshot identifiable by the text of its one feed
// event.
func snapshotWith(text string) model.Snapshot {
	return model.Snapshot{
		GeneratedAt: testEpoch,
		Feed:        []model.Event{{Type: model.EvNote, Text: text}},
	}
}

// feedText pulls the identifying text back out of a decoded snapshot.
func feedText(s model.Snapshot) string {
	if len(s.Feed) != 1 {
		return "<no feed>"
	}
	return s.Feed[0].Text
}

// openStream connects to the hub over HTTP and returns the response plus a
// scanner over its body. The caller must cancel and close the response.
func openStream(t *testing.T, srvURL string, timeout time.Duration) (*http.Response, *bufio.Scanner, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srvURL+"/api/stream", nil)
	if err != nil {
		cancel()
		t.Fatalf("building the stream request: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		t.Fatalf("connecting to the stream: %v", err)
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	return resp, scanner, cancel
}

// readState scans frames until the next "state" event arrives and decodes its
// snapshot, skipping keep-alive comment lines.
func readState(t *testing.T, scan *bufio.Scanner) model.Snapshot {
	t.Helper()
	var sawEvent bool
	var data string
	for scan.Scan() {
		line := scan.Text()
		switch {
		case strings.HasPrefix(line, "event: state"):
			sawEvent = true
		case strings.HasPrefix(line, "data: "):
			data = strings.TrimPrefix(line, "data: ")
		}
		if sawEvent && data != "" {
			break
		}
	}
	if err := scan.Err(); err != nil {
		t.Fatalf("reading the stream: %v", err)
	}
	if !sawEvent || data == "" {
		t.Fatal("the stream ended without a state event")
	}
	var s model.Snapshot
	if err := json.Unmarshal([]byte(data), &s); err != nil {
		t.Fatalf("the state event data is not a snapshot: %v", err)
	}
	return s
}

// waitFor polls cond until it holds or 5 s pass.
func waitFor(cond func() bool) bool {
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(2 * time.Millisecond)
	}
	return cond()
}

// TestStreamFramingAndDelivery checks the SSE wire format, the response
// headers, that a snapshot published before a client connects is its first
// frame, and that every later Publish reaches, in order, a client that keeps up.
func TestStreamFramingAndDelivery(t *testing.T) {
	h := New()
	srv := httptest.NewServer(h)
	defer srv.Close()

	h.Publish(snapshotWith("first"))

	resp, scan, cancel := openStream(t, srv.URL, 30*time.Second)
	defer func() { cancel(); resp.Body.Close() }()

	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Errorf("Content-Type = %q, want text/event-stream", ct)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-cache" {
		t.Errorf("Cache-Control = %q, want no-cache", cc)
	}

	// The first frame is the snapshot published before the client connected,
	// in the SSE wire format: event line, data line, blank line.
	scanLine := func(what string) string {
		if !scan.Scan() {
			t.Fatalf("reading %s: %v", what, scan.Err())
		}
		return scan.Text()
	}
	if got := scanLine("the first stream line"); got != "event: state" {
		t.Fatalf("first stream line = %q, want %q", got, "event: state")
	}
	dataLine := scanLine("the data line")
	if !strings.HasPrefix(dataLine, "data: {") {
		t.Fatalf("second stream line = %q, want a data: line carrying JSON", dataLine)
	}
	if got := scanLine("the blank line"); got != "" {
		t.Errorf("third stream line = %q, want the blank line that ends the frame", got)
	}
	var first model.Snapshot
	if err := json.Unmarshal([]byte(strings.TrimPrefix(dataLine, "data: ")), &first); err != nil {
		t.Fatalf("decoding the first frame: %v", err)
	}
	if got := feedText(first); got != "first" {
		t.Errorf("first frame = %q, want the snapshot published before connecting", got)
	}

	// One frame per later Publish, in order. Each frame is read before the
	// next Publish: the hub keeps only the newest snapshot for a client that
	// has not read its last one, so two back-to-back publishes may rightly
	// arrive as one frame.
	for _, want := range []string{"second", "third"} {
		h.Publish(snapshotWith(want))
		if got := feedText(readState(t, scan)); got != want {
			t.Errorf("streamed snapshot = %q, want %q", got, want)
		}
	}
}

// TestClientsBookkeeping checks that connecting raises Clients and that a
// client is removed when its request context ends.
func TestClientsBookkeeping(t *testing.T) {
	h := New()
	if h.Clients() != 0 {
		t.Fatalf("a fresh hub has %d clients, want 0", h.Clients())
	}
	srv := httptest.NewServer(h)
	defer srv.Close()

	type conn struct {
		resp   *http.Response
		cancel context.CancelFunc
	}
	conns := make([]conn, 0, 3)
	defer func() {
		for _, c := range conns {
			c.resp.Body.Close()
			c.cancel()
		}
	}()

	for i := 0; i < 3; i++ {
		resp, _, cancel := openStream(t, srv.URL, 30*time.Second)
		conns = append(conns, conn{resp, cancel})
	}
	if !waitFor(func() bool { return h.Clients() == 3 }) {
		t.Fatalf("Clients() = %d after three connects, want 3", h.Clients())
	}

	conns[1].cancel()
	conns[1].resp.Body.Close()
	if !waitFor(func() bool { return h.Clients() == 2 }) {
		t.Fatalf("Clients() = %d after one disconnect, want 2", h.Clients())
	}
}

// TestKeepAliveComment checks that an idle stream sends a comment line on the
// keep-alive interval. The interval is shortened for the test.
func TestKeepAliveComment(t *testing.T) {
	orig := keepAliveInterval
	keepAliveInterval = 40 * time.Millisecond
	t.Cleanup(func() { keepAliveInterval = orig })

	h := New()
	srv := httptest.NewServer(h)
	defer srv.Close()

	resp, scan, cancel := openStream(t, srv.URL, 30*time.Second)
	defer func() { cancel(); resp.Body.Close() }()

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if !scan.Scan() {
			t.Fatalf("the stream ended before a keep-alive line: %v", scan.Err())
		}
		if strings.HasPrefix(scan.Text(), ": keep-alive") {
			return
		}
	}
	t.Fatal("no keep-alive comment within 10s")
}

// TestSlowClientNeverBlocksPublish is the slow-client acceptance check: a
// client that never reads must not delay Publish, and the one-slot buffer
// must still deliver the newest snapshot once the client reads.
func TestSlowClientNeverBlocksPublish(t *testing.T) {
	h := New()
	srv := httptest.NewServer(h)
	defer srv.Close()

	resp, scan, cancel := openStream(t, srv.URL, 60*time.Second)
	defer func() { cancel(); resp.Body.Close() }()
	if !waitFor(func() bool { return h.Clients() == 1 }) {
		t.Fatal("the stream client never registered")
	}

	// The client never reads. Publish must return no matter how many
	// snapshots pile up; a Publish that blocked on the client would hang this
	// goroutine until the test binary's deadline.
	published := make(chan time.Duration, 1)
	go func() {
		start := time.Now()
		for i := 0; i < 5000; i++ {
			h.Publish(snapshotWith(fmt.Sprintf("burst %d", i)))
		}
		published <- time.Since(start)
	}()
	select {
	case elapsed := <-published:
		t.Logf("5000 publishes to a client that never read took %s", elapsed)
		if elapsed > 5*time.Second {
			t.Fatalf("publishes to a client that never read took %s", elapsed)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("Publish blocked on a client that never read")
	}

	// The newest snapshot is never lost: publish a final one and read until
	// it arrives. Intermediate snapshots may have been dropped, which is the
	// point of the one-slot buffer.
	h.Publish(snapshotWith("final"))
	for {
		if got := feedText(readState(t, scan)); got == "final" {
			return
		}
	}
}

// TestConcurrentPublishes hammers Publish from several goroutines while
// clients are connected, so -race can check the bookkeeping.
func TestConcurrentPublishes(t *testing.T) {
	h := New()
	srv := httptest.NewServer(h)
	defer srv.Close()

	const readers = 3
	// Registered after srv.Close's defer, so it runs first (LIFO): the
	// connections are gone before Close waits for them.
	var conns []func()
	defer func() {
		for _, c := range conns {
			c()
		}
	}()
	for i := 0; i < readers; i++ {
		resp, scan, cancel := openStream(t, srv.URL, 60*time.Second)
		conns = append(conns, func() { cancel(); resp.Body.Close() })
		go func() {
			for scan.Scan() { // discard everything until the connection ends
			}
		}()
	}
	if !waitFor(func() bool { return h.Clients() == readers }) {
		t.Fatalf("Clients() = %d, want %d", h.Clients(), readers)
	}

	var wg sync.WaitGroup
	for p := 0; p < 4; p++ {
		wg.Add(1)
		go func(p int) {
			defer wg.Done()
			for i := 0; i < 250; i++ {
				h.Publish(snapshotWith(fmt.Sprintf("p%d-%d", p, i)))
			}
		}(p)
	}
	wg.Wait()

	if h.Clients() != readers {
		t.Errorf("Clients() = %d after the burst, want %d", h.Clients(), readers)
	}
}
