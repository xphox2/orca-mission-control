package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/xphox2/orca-mission-control/internal/model"
)

// Every response carries the headers that keep a page in the owner's
// browser from framing the dashboard or loading anything but the dashboard.
func TestSecurityHeaders(t *testing.T) {
	srv := newTestServer(t, http.NotFoundHandler(), 0)
	defer srv.Close()

	for _, path := range []string{"/api/state", "/api/health", "/", "/style.css"} {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		resp.Body.Close()
		csp := resp.Header.Get("Content-Security-Policy")
		if !strings.Contains(csp, "default-src 'self'") {
			t.Errorf("%s: Content-Security-Policy = %q, want it to allow only the dashboard itself", path, csp)
		}
		if got := resp.Header.Get("X-Frame-Options"); got != "DENY" {
			t.Errorf("%s: X-Frame-Options = %q, want DENY", path, got)
		}
		if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%s: X-Content-Type-Options = %q, want nosniff", path, got)
		}
	}
}

// HEAD is a GET without a body: it is answered like a GET.
func TestHeadIsAnsweredLikeAGet(t *testing.T) {
	srv := newTestServer(t, http.NotFoundHandler(), 0)
	defer srv.Close()

	for _, path := range []string{"/api/state", "/api/health"} {
		resp, err := http.Head(srv.URL + path)
		if err != nil {
			t.Fatalf("HEAD %s: %v", path, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("HEAD %s: %s, want 200", path, resp.Status)
		}
	}
}

// A directory is not a page: the static route must not list the files in it.
func TestDirectoryIsNotListed(t *testing.T) {
	static := fstest.MapFS{
		"index.html":     &fstest.MapFile{Data: []byte("<html></html>")},
		"views/board.js": &fstest.MapFile{Data: []byte("// board")},
	}
	srv := httptest.NewServer(New(
		func() model.Snapshot { return model.Snapshot{} },
		http.NotFoundHandler(),
		func() int { return 0 },
		static,
	))
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/views/")
	if err != nil {
		t.Fatalf("GET /views/: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("GET /views/: %s, want 404", resp.Status)
	}

	// The file itself is still served.
	resp2, err := http.Get(srv.URL + "/views/board.js")
	if err != nil {
		t.Fatalf("GET /views/board.js: %v", err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Errorf("GET /views/board.js: %s, want 200", resp2.Status)
	}
}
