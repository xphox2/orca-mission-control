// Package api builds the HTTP handler of Mission Control.
package api

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"path"
	"strings"

	"github.com/xphox2/orca-mission-control/internal/model"
)

// healthResponse is the body of GET /api/health. The field order matches the
// shape the spec states: {"ok":true,"clients":N}.
type healthResponse struct {
	OK      bool `json:"ok"`
	Clients int  `json:"clients"`
}

// New returns the handler for the whole server:
//
//	GET /api/state    the current Snapshot as JSON
//	GET /api/stream   Server-Sent Events (stream)
//	GET /api/health   {"ok":true,"clients":N}
//	GET /             the static site from static
//
// Every other method on an API path gets 405. The server is read-only.
func New(snapshot func() model.Snapshot, stream http.Handler, clients func() int, static fs.FS) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/api/state", func(w http.ResponseWriter, r *http.Request) {
		if !onlyGet(w, r) {
			return
		}
		writeJSON(w, snapshot())
	})

	mux.HandleFunc("/api/stream", func(w http.ResponseWriter, r *http.Request) {
		if !onlyGet(w, r) {
			return
		}
		stream.ServeHTTP(w, r)
	})

	mux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		if !onlyGet(w, r) {
			return
		}
		writeJSON(w, healthResponse{OK: true, Clients: clients()})
	})

	files := http.FileServerFS(static)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		// A directory is not a page: without this the static route answers
		// /views/ with a listing of every file in it.
		if isDir(static, r.URL.Path) {
			http.NotFound(w, r)
			return
		}
		files.ServeHTTP(w, r)
	})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		// The dashboard shows the owner's plan, the tracker and the event
		// feed. No page may frame it, and it may load nothing but itself.
		// Inline styles are allowed: the progress bars set their width with
		// a style attribute.
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'")
		w.Header().Set("X-Frame-Options", "DENY")
		mux.ServeHTTP(w, r)
	})
}

// isDir reports whether the static path names a directory. The root ("/") is
// served by the file server as the index page, so it is not a directory here.
func isDir(static fs.FS, urlPath string) bool {
	name := strings.TrimPrefix(path.Clean("/"+urlPath), "/")
	if name == "" || name == "." {
		return false
	}
	st, err := fs.Stat(static, name)
	return err == nil && st.IsDir()
}

// writeJSON sends v as the body of a JSON response.
func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache")
	_ = json.NewEncoder(w).Encode(v)
}

// onlyGet reports whether r is a GET or a HEAD, replying 405 to anything
// else. The server never changes state, so it serves reads only. HEAD is a
// GET without a body, so it is answered like a GET.
func onlyGet(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return false
	}
	return true
}
