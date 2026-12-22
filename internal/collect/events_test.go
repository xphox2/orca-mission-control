package collect

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xphox2/orca-mission-control/internal/eventlog"
	"github.com/xphox2/orca-mission-control/internal/model"
)

var _ Collector = (*Events)(nil)

// ---- helpers (all prefixed, this package is shared with other collectors) ---

// eventsFakeRunner records every command the collector tries to run. The
// events collector reads a file and must never run anything.
type eventsFakeRunner struct {
	mu    sync.Mutex
	calls []string
}

func (r *eventsFakeRunner) run(_ context.Context, name string, args ...string) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, strings.Join(append([]string{name}, args...), " "))
	return nil, errors.New("the events collector must not run commands")
}

func (r *eventsFakeRunner) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.calls)
}

// eventsLogPath returns the path of a log inside a fresh temp directory.
func eventsLogPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "data", "events.jsonl")
}

// eventsAppend appends one note to the log, failing the test if it cannot.
func eventsAppend(t *testing.T, path, text string) model.Event {
	t.Helper()
	e, err := eventlog.Append(path, model.Event{Type: model.EvNote, Text: text})
	if err != nil {
		t.Fatalf("eventlog.Append(%q): %v", text, err)
	}
	return e
}

// eventsCollect runs one Collect and fails the test on error.
func eventsCollect(t *testing.T, c *Events) model.Patch {
	t.Helper()
	patch, err := c.Collect(context.Background())
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if patch.Source != "events" {
		t.Fatalf("patch source = %q, want events", patch.Source)
	}
	return patch
}

// eventsTexts lists the texts of the events in a patch, in order.
func eventsTexts(patch model.Patch) []string {
	texts := make([]string, 0, len(patch.Events))
	for _, e := range patch.Events {
		texts = append(texts, e.Text)
	}
	return texts
}

func eventsEqual(got []string, want ...string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

// ---- tests ------------------------------------------------------------------

func TestEventsNameAndInterval(t *testing.T) {
	c := NewEvents(Config{})
	if c.Name() != "events" {
		t.Errorf("Name() = %q, want events", c.Name())
	}
	if c.Interval() <= 0 {
		t.Errorf("Interval() = %v, want a positive interval", c.Interval())
	}
	if c.Interval() > 3*time.Second {
		t.Errorf("Interval() = %v, too slow for a live push within 3 s", c.Interval())
	}
}

func TestEventsFirstRunReturnsTheWholeLog(t *testing.T) {
	path := eventsLogPath(t)
	want := []model.Event{
		eventsAppend(t, path, "one"),
		eventsAppend(t, path, "two"),
		eventsAppend(t, path, "three"),
	}
	raw := eventsRaw(t, path)

	runner := &eventsFakeRunner{}
	c := NewEvents(Config{EventsLog: path, Run: runner.run})
	patch := eventsCollect(t, c)

	if got := eventsTexts(patch); !eventsEqual(got, "one", "two", "three") {
		t.Fatalf("events = %v, want the whole log in file order", got)
	}
	for i, e := range patch.Events {
		if e.ID != want[i].ID || !e.Time.Equal(want[i].Time) {
			t.Errorf("event %d = %+v, want %+v", i, e, want[i])
		}
	}
	if runner.count() != 0 {
		t.Errorf("collector ran %d commands (%v), want none", runner.count(), runner.calls)
	}
	if after := eventsRaw(t, path); after != raw {
		t.Error("the collector changed the event log")
	}

	// A second run of the same collector, with nothing new, returns nothing.
	if patch := eventsCollect(t, c); len(patch.Events) != 0 {
		t.Errorf("second run returned %v, want nothing", eventsTexts(patch))
	}
	// A new collector, as after a restart, reads the whole log again.
	if patch := eventsCollect(t, NewEvents(Config{EventsLog: path, Run: runner.run})); len(patch.Events) != 3 {
		t.Errorf("a fresh collector returned %v, want the whole log", eventsTexts(patch))
	}
}

func TestEventsLaterRunsReturnOnlyNewEvents(t *testing.T) {
	path := eventsLogPath(t)
	eventsAppend(t, path, "one")
	c := NewEvents(Config{EventsLog: path})

	if got := eventsTexts(eventsCollect(t, c)); !eventsEqual(got, "one") {
		t.Fatalf("first run = %v, want [one]", got)
	}
	eventsAppend(t, path, "two")
	eventsAppend(t, path, "three")
	if got := eventsTexts(eventsCollect(t, c)); !eventsEqual(got, "two", "three") {
		t.Fatalf("second run = %v, want [two three]", got)
	}
	if got := eventsTexts(eventsCollect(t, c)); len(got) != 0 {
		t.Fatalf("third run = %v, want nothing", got)
	}
}

func TestEventsSkipsMalformedLinesAndKeepsGoing(t *testing.T) {
	path := eventsLogPath(t)
	eventsAppend(t, path, "before")
	if err := os.WriteFile(path, []byte(
		`{"id":"1","type":"note","text":"before"}`+"\n"+
			"garbage\n"+
			`{"type":"note","text":"cut off`+"\n"+
			`{"type":"made-up"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	eventsAppend(t, path, "after")

	var logged bytes.Buffer
	restore := eventsCaptureLog(&logged)
	patch := eventsCollect(t, NewEvents(Config{EventsLog: path}))
	restore()

	if got := eventsTexts(patch); !eventsEqual(got, "before", "after") {
		t.Fatalf("events = %v, want [before after]", got)
	}
	if !strings.Contains(logged.String(), "skipped 3") {
		t.Errorf("log = %q, want it to report 3 skipped lines", logged.String())
	}

	// The collector stays on its offset after the garbage.
	c := NewEvents(Config{EventsLog: path})
	eventsCollect(t, c)
	eventsAppend(t, path, "later")
	if got := eventsTexts(eventsCollect(t, c)); !eventsEqual(got, "later") {
		t.Errorf("events = %v, want [later]", got)
	}
}

func TestEventsMissingLogIsAnEmptyRun(t *testing.T) {
	path := eventsLogPath(t)
	c := NewEvents(Config{EventsLog: path})
	if patch := eventsCollect(t, c); len(patch.Events) != 0 {
		t.Fatalf("missing log returned %v, want nothing", eventsTexts(patch))
	}
	// It appears later; the next run reads it from the start.
	eventsAppend(t, path, "first")
	if got := eventsTexts(eventsCollect(t, c)); !eventsEqual(got, "first") {
		t.Errorf("events = %v, want [first]", got)
	}
}

func TestEventsRestartsWhenTheLogIsReplaced(t *testing.T) {
	path := eventsLogPath(t)
	for i := 0; i < 5; i++ {
		eventsAppend(t, path, fmt.Sprintf("old %d", i))
	}
	c := NewEvents(Config{EventsLog: path})
	if got := eventsTexts(eventsCollect(t, c)); len(got) != 5 {
		t.Fatalf("first run = %v, want five old events", got)
	}

	// mcfake --reset empties the log and writes a new one.
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	eventsAppend(t, path, "fresh")
	if got := eventsTexts(eventsCollect(t, c)); !eventsEqual(got, "fresh") {
		t.Errorf("events = %v, want [fresh] after the log was replaced", got)
	}
}

func TestEventsRunsNoCommands(t *testing.T) {
	path := eventsLogPath(t)
	eventsAppend(t, path, "one")
	runner := &eventsFakeRunner{}
	c := NewEvents(Config{RepoDir: t.TempDir(), EventsLog: path, OrcaRun: "run-1", Run: runner.run})

	for i := 0; i < 3; i++ {
		eventsCollect(t, c)
	}
	if runner.count() != 0 {
		t.Errorf("collector ran %v, want no commands at all", runner.calls)
	}
}

func TestEventsReportsAnUnreadableLog(t *testing.T) {
	dir := t.TempDir()
	c := NewEvents(Config{EventsLog: dir}) // a directory is not a log
	patch, err := c.Collect(context.Background())
	if err == nil {
		t.Fatal("Collect on a directory succeeded, want an error")
	}
	if patch.Source != "events" {
		t.Errorf("patch source = %q, want events even on failure", patch.Source)
	}
}

func TestEventsRejectsAnEmptyPath(t *testing.T) {
	if _, err := NewEvents(Config{}).Collect(context.Background()); err == nil {
		t.Fatal("Collect with no log path succeeded, want an error")
	}
}

func TestEventsHonoursACancelledContext(t *testing.T) {
	path := eventsLogPath(t)
	eventsAppend(t, path, "one")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	patch, err := NewEvents(Config{EventsLog: path}).Collect(ctx)
	if err == nil {
		t.Fatal("Collect with a cancelled context succeeded, want an error")
	}
	if patch.Source != "events" {
		t.Errorf("patch source = %q, want events", patch.Source)
	}
	// The cancelled run did not consume the log.
	if got := eventsTexts(eventsCollect(t, NewEvents(Config{EventsLog: path}))); !eventsEqual(got, "one") {
		t.Errorf("events = %v, want [one]", got)
	}
}

func TestEventsKeepsItsOffsetWhenAReadFails(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read a file with mode 000")
	}
	path := eventsLogPath(t)
	eventsAppend(t, path, "one")
	c := NewEvents(Config{EventsLog: path})
	eventsCollect(t, c)
	eventsAppend(t, path, "two")

	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Collect(context.Background()); err == nil {
		t.Fatal("Collect on an unreadable log succeeded, want an error")
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := eventsTexts(eventsCollect(t, c)); !eventsEqual(got, "two") {
		t.Errorf("events = %v, want [two]: a failed run must not move the offset", got)
	}
}

func TestEventsConcurrentRunsDeliverEveryEventOnce(t *testing.T) {
	path := eventsLogPath(t)
	const total = 200
	for i := 0; i < total; i++ {
		eventsAppend(t, path, fmt.Sprintf("e%d", i))
	}
	c := NewEvents(Config{EventsLog: path})

	const readers = 8
	var wg sync.WaitGroup
	patches := make([]model.Patch, readers)
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			patch, err := c.Collect(context.Background())
			if err != nil {
				t.Errorf("Collect: %v", err)
				return
			}
			patches[i] = patch
		}(i)
	}
	wg.Wait()

	seen := map[string]bool{}
	for _, patch := range patches {
		for _, e := range patch.Events {
			if seen[e.ID] {
				t.Fatalf("event %q delivered twice", e.Text)
			}
			seen[e.ID] = true
		}
	}
	if len(seen) != total {
		t.Errorf("delivered %d events, want %d", len(seen), total)
	}
}

// ---- small utilities --------------------------------------------------------

// eventsRaw returns the content of the log.
func eventsRaw(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(raw)
}

// eventsCaptureLog sends the standard logger to w until the returned function
// is called, which puts the previous writer, flags and prefix back.
func eventsCaptureLog(w *bytes.Buffer) func() {
	out, flags, prefix := log.Writer(), log.Flags(), log.Prefix()
	log.SetOutput(w)
	log.SetFlags(0)
	log.SetPrefix("")
	return func() {
		log.SetOutput(out)
		log.SetFlags(flags)
		log.SetPrefix(prefix)
	}
}
