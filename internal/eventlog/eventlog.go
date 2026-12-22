// Package eventlog reads and appends the Mission Control event log, a file of
// JSON lines.
package eventlog

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/xphox2/orca-mission-control/internal/model"
)

// The values Append accepts, kept next to the model constants so that Append
// and ReadFrom agree on what a valid line of the log is.
var (
	eventTypes = map[string]bool{
		model.EvAgentStart:  true,
		model.EvAgentState:  true,
		model.EvAgentOutput: true,
		model.EvAgentDone:   true,
		model.EvQuestion:    true,
		model.EvAnswered:    true,
		model.EvNote:        true,
		model.EvBuild:       true,
		model.EvReview:      true,
		model.EvEditorLock:  true,
		model.EvEditorFree:  true,
		model.EvSpend:       true,
	}
	agentStates = map[string]bool{
		model.StateIdle:      true,
		model.StateWorking:   true,
		model.StateWaiting:   true,
		model.StateBlocked:   true,
		model.StateReviewing: true,
		model.StateDone:      true,
		model.StateFailed:    true,
	}
	levels = map[string]bool{
		model.LevelInfo: true,
		model.LevelPass: true,
		model.LevelWarn: true,
		model.LevelFail: true,
	}
)

// maxLogSize is the size at which the log is rotated. The file is renamed to
// <path>.1 and a fresh, empty log takes its place: the log the dashboard
// reads cannot grow without end, and the old lines stay on disk in the
// rotated file. Two generations are kept: the log rotated last time moves
// on to <path>.2.
const maxLogSize = 50 << 20 // 50 MB

// Append validates e, fills in ID and Time when empty, and appends it as one
// line. It must be safe when several processes append at the same time.
//
// The line is written with a single write call on a file opened with O_APPEND,
// so concurrent writers — `mc event` from several shells, a worker and the
// server — never interleave inside a line. The parent directory is created
// when it is missing. The returned event is the one that was stored: with its
// ID, its time in UTC, and nothing else changed. On error nothing is written.
//
// The whole append — the check of the last line, the rotation and the write —
// happens under an exclusive lock on the log. Without it the size of the log
// cannot be trusted while another writer is at work: Linux publishes the size
// of a file in page-sized steps while a write is in flight, so a reader can
// see a size that is smaller than the data already written and read a byte
// from the middle of a record. That byte is not a newline, and the writer
// would add a newline the log does not need.
func Append(path string, e model.Event) (model.Event, error) {
	if path == "" {
		return e, errors.New("eventlog: no path")
	}
	if err := validate(e); err != nil {
		return e, err
	}
	if e.ID == "" {
		id, err := newID()
		if err != nil {
			return e, fmt.Errorf("eventlog: id: %w", err)
		}
		e.ID = id
	}
	if e.Time.IsZero() {
		e.Time = time.Now()
	}
	e.Time = e.Time.UTC()

	line, err := json.Marshal(e)
	if err != nil {
		return e, fmt.Errorf("eventlog: encode: %w", err)
	}

	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return e, fmt.Errorf("eventlog: %w", err)
		}
	}

	buf := make([]byte, 0, len(line)+1)
	buf = append(buf, line...)
	buf = append(buf, '\n')
	if err := appendLine(path, buf); err != nil {
		return e, fmt.Errorf("eventlog: %w", err)
	}
	return e, nil
}

// appendLine writes buf as one line at the end of the log at path.
//
// The log is locked while it is written, so the size of the file is exact and
// its last byte is the last byte of the log: no other writer can be in the
// middle of a write while the check is made.
//
// A log left with an unfinished last line (a writer died mid-write, or
// somebody edited it by hand) would swallow every event appended after it.
// That line is terminated in the same single write, so this event still
// lands on a line of its own.
func appendLine(path string, buf []byte) error {
	// A rotation replaces the file, so the write is retried on the new one.
	// Five rounds are plenty: every round that rotates makes the log small.
	for round := 0; round < 5; round++ {
		f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_RDWR, 0o644)
		if err != nil {
			return err
		}
		if err := flock(f, lockExclusive); err != nil {
			f.Close()
			return fmt.Errorf("lock %s: %w", path, err)
		}
		// The log may have been rotated between the open and the lock: the
		// lock belongs to the file that was opened, and the log is the file
		// at path.
		current, err := sameFile(f, path)
		if err != nil {
			unlock(f)
			f.Close()
			return err
		}
		if !current {
			unlock(f)
			f.Close()
			continue // the log was rotated: write to the new one
		}
		// Keep the log from growing without end.
		rotated, err := rotateIfBig(f, path)
		if err != nil {
			unlock(f)
			f.Close()
			return err
		}
		if rotated {
			unlock(f)
			f.Close()
			continue // the log was rotated: write to the new one
		}
		out := buf
		if endsWithoutNewline(f) {
			out = make([]byte, 0, len(buf)+1)
			out = append(out, '\n')
			out = append(out, buf...)
		}
		_, err = f.Write(out)
		unlock(f)
		f.Close()
		if err != nil {
			return err
		}
		return nil
	}
	return errors.New("the log was rotated again and again; nothing was written")
}

// sameFile reports whether the file f is still the file at path.
func sameFile(f *os.File, path string) (bool, error) {
	held, err := f.Stat()
	if err != nil {
		return false, err
	}
	current, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	return os.SameFile(held, current), nil
}

// ReadFrom returns the events stored at or after byte offset, the offset to
// pass next time, and the number of malformed lines skipped. A missing file is
// an empty log. If the file is shorter than offset (it was replaced), reading
// restarts from the beginning.
//
// Only complete lines are read: a last line without its newline belongs to a
// writer still at work and is left for the next call, so next points at its
// first byte. A line is malformed when it is not a JSON object that decodes
// into a model.Event with a known type — the same rule Append enforces before
// writing. Malformed lines are skipped and counted; blank lines are neither
// events nor errors and are passed over silently.
//
// Events come back in file order, oldest first.
func ReadFrom(path string, offset int64) (events []model.Event, next int64, skipped int, err error) {
	if path == "" {
		return nil, offset, 0, errors.New("eventlog: no path")
	}
	if offset < 0 {
		offset = 0
	}
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, 0, 0, nil
		}
		return nil, offset, 0, fmt.Errorf("eventlog: %w", err)
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, offset, 0, fmt.Errorf("eventlog: %w", err)
	}
	size := info.Size()
	if size < offset {
		offset = 0 // the file was replaced or truncated: start again
	}

	// Bound the read by the size seen above, so a line being appended while
	// we read can never be mistaken for a complete one.
	r := bufio.NewReader(io.NewSectionReader(f, offset, size-offset))
	var consumed int64
	for {
		line, rerr := r.ReadString('\n')
		if !strings.HasSuffix(line, "\n") {
			if rerr == nil || errors.Is(rerr, io.EOF) {
				break // an unfinished last line: leave it for the next call
			}
			return events, offset + consumed, skipped, fmt.Errorf("eventlog: read %s: %w", path, rerr)
		}
		consumed += int64(len(line))

		raw := strings.TrimRight(line, "\r\n")
		if strings.TrimSpace(raw) == "" {
			continue
		}
		var e model.Event
		if uerr := json.Unmarshal([]byte(raw), &e); uerr != nil || !eventTypes[e.Type] {
			skipped++
			continue
		}
		events = append(events, e)
	}
	return events, offset + consumed, skipped, nil
}

// rotateIfBig renames the log to <path>.1 when it has grown past
// maxLogSize, so the log the dashboard reads stays small. The old file is
// kept on disk, so no line is lost.
//
// Two generations are kept: the log rotated last time moves on to <path>.2,
// so a reader that is a little behind still finds the lines it missed.
//
// The log is locked while this runs, so only one writer rotates at a time
// and no writer can end up writing into the file that was renamed.
func rotateIfBig(f *os.File, path string) (bool, error) {
	info, err := f.Stat()
	if err != nil {
		return false, err
	}
	if info.Size() < maxLogSize {
		return false, nil
	}
	older := path + ".2"
	_ = os.Remove(older)
	if err := os.Rename(path+".1", older); err != nil && !os.IsNotExist(err) {
		return false, err
	}
	if err := os.Rename(path, path+".1"); err != nil {
		if os.IsNotExist(err) {
			return false, nil // somebody else rotated it first
		}
		return false, err
	}
	return true, nil
}

// validate reports why e may not be written, or nil when it may.
func validate(e model.Event) error {
	if e.Type == "" {
		return errors.New("eventlog: type is required")
	}
	if !eventTypes[e.Type] {
		return fmt.Errorf("eventlog: unknown type %q", e.Type)
	}
	if e.State != "" && !agentStates[e.State] {
		return fmt.Errorf("eventlog: unknown state %q", e.State)
	}
	if e.Level != "" && !levels[e.Level] {
		return fmt.Errorf("eventlog: unknown level %q", e.Level)
	}
	if e.Type == model.EvAgentStart && (e.Agent == nil || e.Agent.ID == "") {
		return fmt.Errorf("eventlog: %s needs agent.id", model.EvAgentStart)
	}
	return nil
}

// newID returns 16 hexadecimal characters from the system CSPRNG.
func newID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// endsWithoutNewline reports whether the log f ends with a line that has no
// newline of its own. Any doubt answers false: at worst the log keeps one
// glued line that ReadFrom will skip.
//
// The caller holds the lock on the log, so the size is exact and the byte
// that is read is really the last byte of the log.
func endsWithoutNewline(f *os.File) bool {
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return false
	}
	var b [1]byte
	if _, err := f.ReadAt(b[:], info.Size()-1); err != nil {
		return false
	}
	return b[0] != '\n'
}
