// End-to-end test for Mission Control.
//
// It builds a store from fake.Events, serves it through api.New with
// httptest, and checks /api/state and the first /api/stream event, plus the
// round trip of the fake data through the event log.
//
// Every piece the test needs is implemented: a broken piece is a failure of
// this test, not a reason to skip it. A skip would hide a broken pipeline.
package missioncontrol_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/xphox2/orca-mission-control/defaults"
	"github.com/xphox2/orca-mission-control/internal/api"
	"github.com/xphox2/orca-mission-control/internal/eventlog"
	"github.com/xphox2/orca-mission-control/internal/fake"
	"github.com/xphox2/orca-mission-control/internal/hub"
	"github.com/xphox2/orca-mission-control/internal/model"
	"github.com/xphox2/orca-mission-control/internal/store"
)

// loadRoles reads the embedded default Unreal studio roster.
func loadRoles(t *testing.T) []model.Department {
	t.Helper()
	depts, err := defaults.UnrealRoles()
	if err != nil {
		t.Fatalf("loading embedded roles: %v", err)
	}
	if len(depts) == 0 {
		t.Fatal("default roles has no departments")
	}
	return depts
}

// TestE2EStateAndStream is the end-to-end check: fake events go into a store,
// the store is served through the real API surface, and the browser-visible
// endpoints must carry the merged snapshot.
func TestE2EStateAndStream(t *testing.T) {
	now := time.Now().UTC()
	events := fake.Events(now, 7)
	if len(events) == 0 {
		t.Fatal("fake.Events returned no events")
	}

	st := store.New(loadRoles(t))
	if !st.Apply(model.Patch{Source: "events", Events: events}, nil, 5*time.Second, now) {
		t.Error("store.Apply reported no change after the first events patch")
	}
	snap := st.Snapshot(now)
	if len(snap.Agents) == 0 {
		t.Fatal("snapshot has no agents after applying the fake events")
	}

	h := hub.New()
	h.Publish(snap)
	static := fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("<html></html>")}}
	srv := httptest.NewServer(api.New(func() model.Snapshot { return st.Snapshot(time.Now().UTC()) }, h, h.Clients, static))
	defer srv.Close()

	t.Run("state", func(t *testing.T) {
		resp, err := http.Get(srv.URL + "/api/state")
		if err != nil {
			t.Fatalf("GET /api/state: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/state: %s", resp.Status)
		}
		var got model.Snapshot
		if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
			t.Fatalf("decoding the snapshot: %v", err)
		}
		if len(got.Agents) == 0 {
			t.Error("/api/state carries no agents")
		}
		if len(got.Feed) == 0 {
			t.Error("/api/state carries no feed")
		}
		for i := 1; i < len(got.Feed); i++ {
			if got.Feed[i].Time.After(got.Feed[i-1].Time) {
				t.Fatalf("feed is not newest first at index %d", i)
			}
		}
		question := false
		for _, a := range got.Attention {
			if a.Kind == "question" {
				question = true
			}
		}
		if !question {
			t.Error("attention does not include the scripted question")
		}
		if got.EditorLock == nil {
			t.Error("the scripted editor lock is not shown")
		}
		if len(got.Spend) == 0 {
			t.Error("the spend table is empty")
		}
	})

	t.Run("stream", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/stream", nil)
		if err != nil {
			t.Fatalf("building the stream request: %v", err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("GET /api/stream: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/stream: %s", resp.Status)
		}
		if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
			t.Errorf("Content-Type = %q, want text/event-stream", ct)
		}

		// The first event frame must be the current snapshot.
		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		sawStateEvent, sawData := false, false
		var data string
		for scanner.Scan() {
			line := scanner.Text()
			switch {
			case strings.HasPrefix(line, "event: state"):
				sawStateEvent = true
			case strings.HasPrefix(line, "data: "):
				data = strings.TrimPrefix(line, "data: ")
				sawData = true
			}
			if sawStateEvent && sawData {
				break
			}
		}
		if err := scanner.Err(); err != nil {
			t.Fatalf("reading the stream: %v", err)
		}
		if !sawStateEvent || !sawData {
			t.Fatal("the first /api/stream event is not a state event with data")
		}
		var streamed model.Snapshot
		if err := json.Unmarshal([]byte(data), &streamed); err != nil {
			t.Fatalf("the stream data is not a snapshot: %v", err)
		}
		if len(streamed.Agents) != len(snap.Agents) {
			t.Errorf("streamed snapshot has %d agents, the store has %d", len(streamed.Agents), len(snap.Agents))
		}
	})
}

// TestFakeEventsRoundTripThroughEventLog checks that the scripted demo data
// passes the event log's validation and survives a write and read round trip
// unchanged. This is the path `mcfake` uses, so the demo cannot drift from
// what the server accepts.
func TestFakeEventsRoundTripThroughEventLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	if _, err := eventlog.Append(path, model.Event{Type: model.EvNote, Text: "probe"}); err != nil {
		t.Fatalf("the event log did not accept a plain note: %v", err)
	}
	// Start from an empty log.
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatalf("truncating the log: %v", err)
	}

	now := time.Now().UTC()
	events := fake.Events(now, 3)
	for i, e := range events {
		stored, err := eventlog.Append(path, e)
		if err != nil {
			t.Fatalf("event %d (%s %q) rejected by Append: %v", i, e.Type, e.Text, err)
		}
		if stored.ID == "" {
			t.Errorf("event %d: Append did not fill the ID", i)
		}
	}

	got, next, skipped, err := eventlog.ReadFrom(path, 0)
	if err != nil {
		t.Fatalf("ReadFrom: %v", err)
	}
	if skipped != 0 {
		t.Errorf("ReadFrom skipped %d well-formed lines", skipped)
	}
	if next <= 0 {
		t.Errorf("ReadFrom returned offset %d, want the end of the file", next)
	}
	if len(got) != len(events) {
		t.Fatalf("ReadFrom returned %d events, want %d", len(got), len(events))
	}
	for i := range events {
		want, have := events[i], got[i]
		if have.Type != want.Type || have.State != want.State || have.Level != want.Level ||
			have.Text != want.Text || have.Ref != want.Ref || have.Tokens != want.Tokens {
			t.Errorf("event %d changed in the round trip: %+v, want %+v", i, have, want)
		}
		if !have.Time.Equal(want.Time) {
			t.Errorf("event %d: time changed: %s, want %s", i, have.Time, want.Time)
		}
		if (have.Agent == nil) != (want.Agent == nil) {
			t.Errorf("event %d: agent presence changed", i)
		} else if want.Agent != nil && *have.Agent != *want.Agent {
			t.Errorf("event %d: agent changed: %+v, want %+v", i, have.Agent, want.Agent)
		}
	}
}
