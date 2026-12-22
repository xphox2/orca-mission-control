package eventlog

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xphox2/orca-mission-control/internal/model"
)

// ---- helpers ----------------------------------------------------------------

// appendEvent appends e and fails the test if Append does.
func appendEvent(t *testing.T, path string, e model.Event) model.Event {
	t.Helper()
	stored, err := Append(path, e)
	if err != nil {
		t.Fatalf("Append(%q): %v", e.Type, err)
	}
	return stored
}

// readLog reads from offset and fails the test if ReadFrom does.
func readLog(t *testing.T, path string, offset int64) ([]model.Event, int64, int) {
	t.Helper()
	events, next, skipped, err := ReadFrom(path, offset)
	if err != nil {
		t.Fatalf("ReadFrom(%s, %d): %v", path, offset, err)
	}
	return events, next, skipped
}

// writeRaw writes content to path verbatim, bypassing Append.
func writeRaw(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func logPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "events.jsonl")
}

// fileSize returns the size of path, failing the test if it cannot be read.
func fileSize(t *testing.T, path string) int64 {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	return info.Size()
}

func isHex16(s string) bool {
	if len(s) != 16 {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func note(text string) model.Event {
	return model.Event{Type: model.EvNote, Text: text}
}

// ---- Append -----------------------------------------------------------------

func TestAppendFillsIDAndTime(t *testing.T) {
	path := logPath(t)
	before := time.Now().UTC()
	stored := appendEvent(t, path, note("hello"))
	after := time.Now().UTC()

	if !isHex16(stored.ID) {
		t.Errorf("ID = %q, want 16 hex characters", stored.ID)
	}
	if stored.Time.IsZero() {
		t.Fatal("Time was not filled in")
	}
	if stored.Time.Location() != time.UTC {
		t.Errorf("Time location = %v, want UTC", stored.Time.Location())
	}
	if stored.Time.Before(before) || stored.Time.After(after) {
		t.Errorf("Time = %v, want between %v and %v", stored.Time, before, after)
	}

	// The stored event is what ReadFrom returns.
	events, next, skipped := readLog(t, path, 0)
	if skipped != 0 {
		t.Errorf("skipped = %d, want 0", skipped)
	}
	if len(events) != 1 {
		t.Fatalf("read %d events, want 1", len(events))
	}
	if events[0].ID != stored.ID || !events[0].Time.Equal(stored.Time) || events[0].Text != "hello" {
		t.Errorf("read %+v, want %+v", events[0], stored)
	}
	if size := fileSize(t, path); next != size {
		t.Errorf("next = %d, want the file size %d", next, size)
	}
}

func TestAppendIDsAreUnique(t *testing.T) {
	path := logPath(t)
	seen := map[string]bool{}
	for i := 0; i < 200; i++ {
		stored := appendEvent(t, path, note(fmt.Sprintf("n%d", i)))
		if seen[stored.ID] {
			t.Fatalf("duplicate ID %q", stored.ID)
		}
		seen[stored.ID] = true
	}
}

func TestAppendKeepsGivenIDAndTime(t *testing.T) {
	path := logPath(t)
	when := time.Date(2026, 12, 20, 9, 30, 0, 0, time.FixedZone("CET", 3600))
	stored := appendEvent(t, path, model.Event{ID: "abc", Type: model.EvNote, Time: when})

	if stored.ID != "abc" {
		t.Errorf("ID = %q, want the given abc", stored.ID)
	}
	if !stored.Time.Equal(when) {
		t.Errorf("Time = %v, want the same instant as %v", stored.Time, when)
	}
	if stored.Time.Location() != time.UTC {
		t.Errorf("Time location = %v, want UTC", stored.Time.Location())
	}

	events, _, _ := readLog(t, path, 0)
	if len(events) != 1 || !events[0].Time.Equal(when) {
		t.Fatalf("read %+v, want one event at %v", events, when)
	}
	// The line itself says Z, not +01:00.
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"time":"2026-12-20T08:30:00Z"`) {
		t.Errorf("line = %s, want an RFC 3339 UTC timestamp", raw)
	}
}

func TestAppendValidation(t *testing.T) {
	agent := &model.AgentRef{ID: "a1", Role: "eng-tools"}
	cases := []struct {
		name string
		e    model.Event
		want string // a substring of the error, "" means Append must succeed
	}{
		{"no type", model.Event{Text: "x"}, "type is required"},
		{"unknown type", model.Event{Type: "agent.exploded"}, "unknown type"},
		{"unknown state", model.Event{Type: model.EvAgentState, State: "busy"}, "unknown state"},
		{"unknown level", model.Event{Type: model.EvBuild, Level: "fatal"}, "unknown level"},
		{"agent.start without agent", model.Event{Type: model.EvAgentStart}, "agent.id"},
		{"agent.start with empty id", model.Event{Type: model.EvAgentStart, Agent: &model.AgentRef{}}, "agent.id"},
		{"known type", model.Event{Type: model.EvNote, Text: "x"}, ""},
		{"known state", model.Event{Type: model.EvAgentDone, Agent: agent, State: model.StateDone}, ""},
		{"known level", model.Event{Type: model.EvBuild, Level: model.LevelFail}, ""},
		{"empty state and level", model.Event{Type: model.EvQuestion, Text: "?"}, ""},
		{"agent.start with id", model.Event{Type: model.EvAgentStart, Agent: agent}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := logPath(t)
			stored, err := Append(path, tc.e)
			if tc.want != "" {
				if err == nil {
					t.Fatalf("Append(%+v) succeeded, want an error about %q", tc.e, tc.want)
				}
				if !strings.Contains(err.Error(), tc.want) {
					t.Errorf("error = %v, want it to mention %q", err, tc.want)
				}
				if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
					t.Errorf("a rejected event wrote to the log (%v)", statErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Append(%+v): %v", tc.e, err)
			}
			if stored.ID == "" {
				t.Error("stored event has no ID")
			}
		})
	}
}

func TestAppendCreatesParentDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "nested", "events.jsonl")
	appendEvent(t, path, note("first"))
	events, _, _ := readLog(t, path, 0)
	if len(events) != 1 || events[0].Text != "first" {
		t.Fatalf("read %+v, want the first note", events)
	}
}

func TestAppendWritesOneLinePerEvent(t *testing.T) {
	path := logPath(t)
	texts := []string{"one", "two", "three"}
	for _, text := range texts {
		appendEvent(t, path, note(text))
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	if len(lines) != len(texts) {
		t.Fatalf("log has %d lines, want %d:\n%s", len(lines), len(texts), raw)
	}
	for i, line := range lines {
		var e model.Event
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("line %d is not one JSON object: %v (%q)", i, err, line)
		}
		if e.Text != texts[i] {
			t.Errorf("line %d text = %q, want %q", i, e.Text, texts[i])
		}
	}

	events, next, skipped := readLog(t, path, 0)
	if len(events) != 3 || skipped != 0 {
		t.Fatalf("read %d events, %d skipped; want 3 and 0", len(events), skipped)
	}
	if next != int64(len(raw)) {
		t.Errorf("next = %d, want %d", next, len(raw))
	}
}

func TestAppendKeepsEveryField(t *testing.T) {
	path := logPath(t)
	e := model.Event{
		Type:   model.EvAgentStart,
		Agent:  &model.AgentRef{ID: "a1", Role: "eng-tools", Model: "local/coder-32b", Item: "T-3", Title: "T"},
		State:  model.StateWorking,
		Level:  model.LevelInfo,
		Text:   "started\nwith a newline and a \"quote\"",
		Ref:    "https://example.invalid/pr/1",
		Tokens: 1234,
	}
	stored := appendEvent(t, path, e)
	events, _, skipped := readLog(t, path, 0)
	if skipped != 0 || len(events) != 1 {
		t.Fatalf("read %d events, %d skipped; want 1 and 0", len(events), skipped)
	}
	got := events[0]
	if got.Agent == nil {
		t.Fatal("agent lost")
	}
	if *got.Agent != *e.Agent {
		t.Errorf("agent = %+v, want %+v", *got.Agent, *e.Agent)
	}
	if got.Type != e.Type || got.State != e.State || got.Level != e.Level || got.Text != e.Text || got.Ref != e.Ref || got.Tokens != e.Tokens {
		t.Errorf("event = %+v, want %+v", got, e)
	}
	if got.ID != stored.ID {
		t.Errorf("ID = %q, want %q", got.ID, stored.ID)
	}
}

func TestAppendRejectsEmptyPath(t *testing.T) {
	if _, err := Append("", note("x")); err == nil {
		t.Fatal("Append with no path succeeded, want an error")
	}
}

func TestAppendAfterUnfinishedLine(t *testing.T) {
	path := logPath(t)
	// A writer died halfway through a line.
	writeRaw(t, path, `{"id":"1","type":"note","text":"half`)

	stored := appendEvent(t, path, note("after"))
	events, next, skipped := readLog(t, path, 0)
	if len(events) != 1 || events[0].Text != "after" {
		t.Fatalf("read %+v, want only the event appended afterwards", events)
	}
	if skipped != 1 {
		t.Errorf("skipped = %d, want 1 (the unfinished line)", skipped)
	}
	if stored.ID != events[0].ID {
		t.Errorf("stored ID %q, read ID %q", stored.ID, events[0].ID)
	}
	if size := fileSize(t, path); next != size {
		t.Errorf("next = %d, want the file size %d", next, size)
	}
}

// ---- ReadFrom ---------------------------------------------------------------

func TestReadFromOffsetReturnsOnlyNewEvents(t *testing.T) {
	path := logPath(t)
	appendEvent(t, path, note("one"))
	appendEvent(t, path, note("two"))

	events, next, skipped := readLog(t, path, 0)
	if len(events) != 2 || skipped != 0 {
		t.Fatalf("first read: %d events, %d skipped; want 2 and 0", len(events), skipped)
	}
	if events[0].Text != "one" || events[1].Text != "two" {
		t.Errorf("order = %q, %q; want oldest first", events[0].Text, events[1].Text)
	}

	appendEvent(t, path, note("three"))
	events, next2, _ := readLog(t, path, next)
	if len(events) != 1 || events[0].Text != "three" {
		t.Fatalf("second read: %+v, want only three", events)
	}
	if next2 <= next {
		t.Errorf("next did not move: %d then %d", next, next2)
	}

	// Nothing new since the last read.
	events, next3, skipped := readLog(t, path, next2)
	if len(events) != 0 || skipped != 0 || next3 != next2 {
		t.Errorf("idle read: %d events, next %d, %d skipped; want 0, %d, 0", len(events), next3, skipped, next2)
	}
}

func TestReadFromSkipsMalformedLines(t *testing.T) {
	path := logPath(t)
	appendEvent(t, path, note("before"))
	// Garbage of every shape between two good events.
	writeRaw(t, path, `{"id":"1","type":"note","text":"before"}`+"\n"+
		"this is not json\n"+
		`{"type":"note","text":"truncated`+"\n"+
		`[1,2,3]`+"\n"+
		`{"type":"nonsense"}`+"\n"+
		`{"type":"note","time":"not-a-time"}`+"\n")
	appendEvent(t, path, note("after"))

	events, next, skipped := readLog(t, path, 0)
	if len(events) != 2 {
		t.Fatalf("read %d events (%+v), want 2", len(events), events)
	}
	if events[0].Text != "before" || events[1].Text != "after" {
		t.Errorf("events = %q, %q; want before then after", events[0].Text, events[1].Text)
	}
	if skipped != 5 {
		t.Errorf("skipped = %d, want 5", skipped)
	}
	if size := fileSize(t, path); next != size {
		t.Errorf("next = %d, want the file size %d", next, size)
	}

	// A later read from that offset still sees what comes next.
	appendEvent(t, path, note("later"))
	events, _, skipped = readLog(t, path, next)
	if len(events) != 1 || events[0].Text != "later" || skipped != 0 {
		t.Errorf("after the garbage: %+v, %d skipped; want the later note and 0", events, skipped)
	}
}

func TestReadFromIgnoresBlankLines(t *testing.T) {
	path := logPath(t)
	appendEvent(t, path, note("one"))
	writeRaw(t, path, `{"id":"1","type":"note","text":"one"}`+"\n\n   \n\r\n")
	appendEvent(t, path, note("two"))

	events, next, skipped := readLog(t, path, 0)
	if len(events) != 2 {
		t.Fatalf("read %d events, want 2", len(events))
	}
	if skipped != 0 {
		t.Errorf("skipped = %d, want 0: blank lines are not malformed", skipped)
	}
	if size := fileSize(t, path); next != size {
		t.Errorf("next = %d, want the file size %d", next, size)
	}
}

func TestReadFromLeavesUnfinishedLastLine(t *testing.T) {
	path := logPath(t)
	appendEvent(t, path, note("complete"))
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	partial := `{"id":"2","type":"note","text":"still being written`
	writeRaw(t, path, string(raw)+partial)

	events, next, skipped := readLog(t, path, 0)
	if len(events) != 1 || events[0].Text != "complete" {
		t.Fatalf("read %+v, want only the complete event", events)
	}
	if skipped != 0 {
		t.Errorf("skipped = %d, want 0: an unfinished line is not malformed yet", skipped)
	}
	if next != int64(len(raw)) {
		t.Errorf("next = %d, want %d, the start of the unfinished line", next, len(raw))
	}

	// The writer finishes the line; the next call picks it up whole.
	writeRaw(t, path, string(raw)+partial+"\"}\n")
	events, next2, skipped := readLog(t, path, next)
	if len(events) != 1 || events[0].Text != "still being written" || skipped != 0 {
		t.Fatalf("second read: %+v, %d skipped; want the finished event", events, skipped)
	}
	if next2 != int64(len(raw)+len(partial)+3) {
		t.Errorf("next = %d, want the end of the file", next2)
	}
}

func TestReadFromMissingFileIsAnEmptyLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nothing-here.jsonl")
	events, next, skipped, err := ReadFrom(path, 0)
	if err != nil {
		t.Fatalf("ReadFrom on a missing file: %v", err)
	}
	if len(events) != 0 || skipped != 0 || next != 0 {
		t.Errorf("got %d events, next %d, %d skipped; want 0, 0, 0", len(events), next, skipped)
	}

	// Still fine from an offset left over from the file that used to be there.
	events, next, skipped, err = ReadFrom(path, 4096)
	if err != nil || len(events) != 0 || skipped != 0 || next != 0 {
		t.Errorf("got %d events, next %d, %d skipped, err %v; want 0, 0, 0, nil", len(events), next, skipped, err)
	}
}

func TestReadFromRestartsWhenTheFileShrank(t *testing.T) {
	path := logPath(t)
	for i := 0; i < 5; i++ {
		appendEvent(t, path, note(fmt.Sprintf("old %d", i)))
	}
	_, next, _ := readLog(t, path, 0)

	// mcfake --reset, or any other replacement of the log.
	writeRaw(t, path, "")
	appendEvent(t, path, note("fresh"))

	events, next2, skipped := readLog(t, path, next)
	if len(events) != 1 || events[0].Text != "fresh" || skipped != 0 {
		t.Fatalf("read %+v, %d skipped; want the fresh event", events, skipped)
	}
	if next2 >= next {
		t.Errorf("next = %d, want it to restart below the old offset %d", next2, next)
	}
}

func TestReadFromTolerantOffsets(t *testing.T) {
	path := logPath(t)
	appendEvent(t, path, note("one"))

	// A negative offset is read as 0.
	events, next, _ := readLog(t, path, -10)
	if len(events) != 1 || next <= 0 {
		t.Errorf("negative offset: %d events, next %d; want 1 and a positive next", len(events), next)
	}
	// An offset past the end means the file is shorter than the offset, so
	// reading restarts from the beginning.
	events, next2, skipped := readLog(t, path, next+1000)
	if len(events) != 1 || events[0].Text != "one" || skipped != 0 {
		t.Errorf("offset past the end: %+v, %d skipped; want the whole log", events, skipped)
	}
	if next2 != next {
		t.Errorf("next = %d, want %d", next2, next)
	}
}

func TestReadFromRejectsEmptyPath(t *testing.T) {
	if _, _, _, err := ReadFrom("", 0); err == nil {
		t.Fatal("ReadFrom with no path succeeded, want an error")
	}
}

func TestReadFromReportsReadErrors(t *testing.T) {
	// A directory is not a log: the open succeeds, the read does not.
	dir := t.TempDir()
	if _, _, _, err := ReadFrom(dir, 0); err == nil {
		t.Fatal("ReadFrom on a directory succeeded, want an error")
	}
}

// ---- concurrency ------------------------------------------------------------

func TestAppendFromManyGoroutines(t *testing.T) {
	path := logPath(t)
	const writers, each = 8, 50

	var wg sync.WaitGroup
	errs := make(chan error, writers*each)
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < each; i++ {
				if _, err := Append(path, note(fmt.Sprintf("w%d-%d", w, i))); err != nil {
					errs <- err
					return
				}
			}
		}(w)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("Append: %v", err)
	}

	assertWholeLog(t, path, writers*each)
}

// TestAppendHelperProcess is not a test: it is the child process started by
// TestAppendFromManyProcesses. It appends helperEvents events and returns.
func TestAppendHelperProcess(t *testing.T) {
	path := os.Getenv("MC_EVENTLOG_HELPER")
	if path == "" {
		t.Skip("helper process for TestAppendFromManyProcesses")
	}
	for i := 0; i < helperEvents; i++ {
		if _, err := Append(path, note(fmt.Sprintf("%d-%d", os.Getpid(), i))); err != nil {
			t.Fatalf("Append: %v", err)
		}
	}
}

const helperEvents = 50

// TestAppendFromManyProcesses has eight processes appending
// fifty events each leave four hundred well-formed lines.
func TestAppendFromManyProcesses(t *testing.T) {
	if os.Getenv("MC_EVENTLOG_HELPER") != "" {
		t.Skip("running as the helper process")
	}
	path := logPath(t)
	const procs = 8

	var wg sync.WaitGroup
	errs := make(chan error, procs)
	for p := 0; p < procs; p++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cmd := exec.Command(os.Args[0], "-test.run=^TestAppendHelperProcess$", "-test.v=false")
			cmd.Env = append(os.Environ(), "MC_EVENTLOG_HELPER="+path)
			if out, err := cmd.CombinedOutput(); err != nil {
				errs <- fmt.Errorf("%w: %s", err, out)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("helper process: %v", err)
	}

	assertWholeLog(t, path, procs*helperEvents)
}

// TestConcurrentAppendsLeaveNoBlankLine reads the log byte for byte: every
// line holds one event and there is not one empty line in it.
//
// An empty line means a writer thought the log ended with an unfinished line
// and added a newline the log did not need. That happens when the size of
// the log is read while another writer is in the middle of its write: the
// size of a file is published in page-sized steps, so the last byte that is
// read can be a byte in the middle of a record.
func TestConcurrentAppendsLeaveNoBlankLine(t *testing.T) {
	path := logPath(t)
	const writers, each = 8, 60

	var wg sync.WaitGroup
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < each; i++ {
				if _, err := Append(path, note(fmt.Sprintf("w%d-%d", w, i))); err != nil {
					t.Errorf("Append: %v", err)
					return
				}
			}
		}(w)
	}
	wg.Wait()

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(raw), "\n") {
		t.Fatalf("log does not end with a newline")
	}
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	if len(lines) != writers*each {
		t.Fatalf("log has %d lines, want %d", len(lines), writers*each)
	}
	for i, line := range lines {
		if strings.TrimSpace(line) == "" {
			t.Fatalf("line %d is empty: the log has a blank line", i)
		}
		var e model.Event
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("line %d is not one JSON object: %v (%q)", i, err, line)
		}
	}
}

// assertWholeLog checks that the log holds exactly want well-formed lines,
// each a distinct event.
func assertWholeLog(t *testing.T, path string, want int) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(raw), "\n") {
		t.Fatalf("log does not end with a newline")
	}
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	if len(lines) != want {
		t.Fatalf("log has %d lines, want %d", len(lines), want)
	}
	for i, line := range lines {
		var e model.Event
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("line %d is not one JSON object: %v (%q)", i, err, line)
		}
	}

	events, next, skipped := readLog(t, path, 0)
	if len(events) != want || skipped != 0 {
		t.Fatalf("read %d events, %d skipped; want %d and 0", len(events), skipped, want)
	}
	if next != int64(len(raw)) {
		t.Errorf("next = %d, want the file size %d", next, len(raw))
	}
	seen := map[string]bool{}
	for _, e := range events {
		if !isHex16(e.ID) {
			t.Errorf("event %q has ID %q, want 16 hex characters", e.Text, e.ID)
		}
		if seen[e.ID] {
			t.Fatalf("duplicate ID %q", e.ID)
		}
		seen[e.ID] = true
	}
}
