// Tests for the API handler: routes, JSON bodies, static files, headers and
// the read-only 405 behaviour.
package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/xphox2/orca-mission-control/internal/model"
)

func testSnapshot() model.Snapshot {
	return model.Snapshot{
		GeneratedAt: time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC),
		Feed:        []model.Event{{Type: model.EvNote, Text: "hello"}},
	}
}

// newTestServer wires api.New over a fixed snapshot, a stub stream handler,
// a fixed client count and a small static site.
func newTestServer(t *testing.T, stream http.Handler, clients int) *httptest.Server {
	t.Helper()
	snap := testSnapshot()
	static := fstest.MapFS{
		"index.html": &fstest.MapFile{Data: []byte("<html>mission control</html>")},
		"style.css":  &fstest.MapFile{Data: []byte("body{}")},
	}
	return httptest.NewServer(New(
		func() model.Snapshot { return snap },
		stream,
		func() int { return clients },
		static,
	))
}

// TestStateEndpoint checks GET /api/state answers with the current snapshot.
func TestStateEndpoint(t *testing.T) {
	srv := newTestServer(t, http.NotFoundHandler(), 0)
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/api/state")
	if err != nil {
		t.Fatalf("GET /api/state: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/state: %s, want 200", resp.Status)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
	}
	var got model.Snapshot
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatalf("decoding the snapshot: %v", err)
	}
	want := testSnapshot()
	if !got.GeneratedAt.Equal(want.GeneratedAt) {
		t.Errorf("generatedAt = %s, want %s", got.GeneratedAt, want.GeneratedAt)
	}
	if len(got.Feed) != 1 || got.Feed[0].Text != "hello" {
		t.Errorf("feed = %+v, want one event with text %q", got.Feed, "hello")
	}
}

// TestHealthEndpoint checks the exact health body from the spec.
func TestHealthEndpoint(t *testing.T) {
	srv := newTestServer(t, http.NotFoundHandler(), 3)
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/api/health")
	if err != nil {
		t.Fatalf("GET /api/health: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/health: %s, want 200", resp.Status)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading the health body: %v", err)
	}
	if got := strings.TrimSpace(string(body)); got != `{"ok":true,"clients":3}` {
		t.Errorf("health body = %s, want %s", got, `{"ok":true,"clients":3}`)
	}
	if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
	}
}

// TestStreamDelegates checks that GET /api/stream reaches the handler the
// server was wired with (the hub in production).
func TestStreamDelegates(t *testing.T) {
	called := false
	stream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.Header().Set("X-Stream-Stub", "yes")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("streamed"))
	})
	srv := newTestServer(t, stream, 0)
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/api/stream")
	if err != nil {
		t.Fatalf("GET /api/stream: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/stream: %s, want 200", resp.Status)
	}
	if !called {
		t.Error("the stream handler was not called")
	}
	if got := resp.Header.Get("X-Stream-Stub"); got != "yes" {
		t.Errorf("X-Stream-Stub = %q, want yes", got)
	}
	if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading the stream body: %v", err)
	}
	if string(body) != "streamed" {
		t.Errorf("body = %q, want %q", body, "streamed")
	}
}

// TestReadOnlyRejectsNonGet is the read-only acceptance check: every non-GET
// request gets 405 and never reaches a handler.
func TestReadOnlyRejectsNonGet(t *testing.T) {
	streamCalled := false
	stream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		streamCalled = true
	})
	srv := newTestServer(t, stream, 0)
	defer srv.Close()

	cases := []struct{ method, path string }{
		{http.MethodPost, "/api/state"},
		{http.MethodPost, "/api/stream"},
		{http.MethodPost, "/api/health"},
		{http.MethodPost, "/"},
		{http.MethodPut, "/api/state"},
		{http.MethodDelete, "/api/stream"},
		{http.MethodPatch, "/style.css"},
	}
	for _, tc := range cases {
		req, err := http.NewRequest(tc.method, srv.URL+tc.path, nil)
		if err != nil {
			t.Fatalf("building %s %s: %v", tc.method, tc.path, err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", tc.method, tc.path, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("%s %s: %s, want 405", tc.method, tc.path, resp.Status)
		}
		if allow := resp.Header.Get("Allow"); !strings.Contains(allow, "GET") {
			t.Errorf("%s %s: Allow = %q, want it to mention GET", tc.method, tc.path, allow)
		}
	}
	if streamCalled {
		t.Error("the stream handler ran for a non-GET request")
	}
}

// TestStaticFiles checks the static site, its no-cache header and 404s for
// unknown paths.
func TestStaticFiles(t *testing.T) {
	srv := newTestServer(t, http.NotFoundHandler(), 0)
	defer srv.Close()

	get := func(path string) *http.Response {
		t.Helper()
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		return resp
	}

	resp := get("/")
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatalf("reading /: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /: %s, want 200", resp.Status)
	}
	if !strings.Contains(string(body), "mission control") {
		t.Errorf("GET / body = %q, want it to carry index.html", body)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-cache" {
		t.Errorf("GET / Cache-Control = %q, want no-cache", cc)
	}
	if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("GET / X-Content-Type-Options = %q, want nosniff", got)
	}

	resp = get("/style.css")
	body, err = io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatalf("reading /style.css: %v", err)
	}
	if resp.StatusCode != http.StatusOK || string(body) != "body{}" {
		t.Errorf("GET /style.css = %s %q, want 200 %q", resp.Status, body, "body{}")
	}

	for _, path := range []string{"/nope.html", "/api/nope"} {
		resp := get(path)
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s: %s, want 404", path, resp.Status)
		}
	}

	// HEAD is allowed on static files, like any file server.
	req, err := http.NewRequest(http.MethodHead, srv.URL+"/", nil)
	if err != nil {
		t.Fatalf("building HEAD /: %v", err)
	}
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("HEAD /: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("HEAD /: %s, want 200", resp.Status)
	}
}
