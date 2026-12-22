package eventlog

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/xphox2/orca-mission-control/internal/model"
)

// Several processes appending to a log whose last line was cut in half must
// not lose an event or glue two lines together. Every writer may add the
// missing newline, so blank lines can appear; they are skipped on reading.
func TestConcurrentAppendAfterAnUnfinishedLine(t *testing.T) {
	path := logPath(t)
	// A writer died halfway through a line.
	writeRaw(t, path, `{"id":"1","type":"note","text":"half`)

	const writers = 8
	const each = 10
	var wg sync.WaitGroup
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < each; i++ {
				if _, err := Append(path, model.Event{Type: model.EvNote, Text: "event"}); err != nil {
					t.Errorf("Append: %v", err)
					return
				}
			}
		}(w)
	}
	wg.Wait()

	events, next, skipped := readLog(t, path, 0)
	if len(events) != writers*each {
		t.Fatalf("read %d events, want %d", len(events), writers*each)
	}
	// Only the unfinished first line is malformed.
	if skipped != 1 {
		t.Errorf("skipped = %d, want 1 (the unfinished line)", skipped)
	}
	if size := fileSize(t, path); next != size {
		t.Errorf("next = %d, want the file size %d", next, size)
	}
}

// The log must not grow for ever: when it is too big it is rotated and the
// old lines stay on disk.
func TestAppendRotatesABigLog(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "events.jsonl")

	// A log that is already over the cap.
	big := strings.Repeat("x", int(maxLogSize)+1)
	if err := os.WriteFile(path, []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Append(path, model.Event{Type: model.EvNote, Text: "after the rotation"}); err != nil {
		t.Fatalf("Append: %v", err)
	}

	// The new log holds only the new event.
	events, _, _, err := ReadFrom(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Text != "after the rotation" {
		t.Fatalf("the new log holds %+v, want only the new event", events)
	}
	// The old lines are still on disk.
	rotated := path + ".1"
	info, err := os.Stat(rotated)
	if err != nil {
		t.Fatalf("the rotated log is missing: %v", err)
	}
	if info.Size() != int64(len(big)) {
		t.Errorf("the rotated log is %d bytes, want %d", info.Size(), len(big))
	}
}

// The rotation keeps two generations: the log that was rotated last time
// moves on to <path>.2, so a reader that is a little behind still finds the
// lines it missed.
func TestRotationKeepsTwoGenerations(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "events.jsonl")

	first := strings.Repeat("a", int(maxLogSize)+1)
	writeRaw(t, path, first)
	if _, err := Append(path, model.Event{Type: model.EvNote, Text: "after the first rotation"}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if size := fileSize(t, path+".1"); size != int64(len(first)) {
		t.Errorf("the rotated log is %d bytes, want %d", size, len(first))
	}

	// A second rotation: the log rotated last time moves on.
	second := strings.Repeat("b", int(maxLogSize)+1)
	writeRaw(t, path, second)
	if _, err := Append(path, model.Event{Type: model.EvNote, Text: "after the second rotation"}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if size := fileSize(t, path+".1"); size != int64(len(second)) {
		t.Errorf("the log rotated last is %d bytes, want %d", size, len(second))
	}
	if size := fileSize(t, path+".2"); size != int64(len(first)) {
		t.Errorf("the log rotated before that is %d bytes, want %d", size, len(first))
	}
	// The event that was appended goes into the new log, not into the log
	// that was renamed.
	events, _, _, err := ReadFrom(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Text != "after the second rotation" {
		t.Errorf("the new log holds %+v, want only the new event", events)
	}
}
