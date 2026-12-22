// Package editorlock implements the two Mission Control locks — the
// interactive Unreal editor and the headless commandlet runs — as lock
// files with a heartbeat and a time-to-live.
//
// A lock named editor or commandlet is the file <dir>/<name>.json, where
// <dir> is DefaultDir: one folder per user, outside every checkout, because
// there is one editor however many worktrees there are. No file means free. The file
// says who holds it, since when, when it last beat, how long the silence is
// tolerated for, and what the holder is doing. A holder that goes quiet
// past its time-to-live has lost the lock: the next Acquire takes it over,
// and the holder's own Beat then fails with ErrNotHolder, so it finds out.
//
// Every read-modify-write runs under an exclusive file lock on
// <dir>/<name>.lock, and the JSON is written to a temp file in the same
// directory and renamed into place: a reader never sees half a file, and two
// agents acquiring at the same instant cannot both win. A lock file that
// does not parse is an error from every function, never "free": a corrupt
// file must not let a second agent in.
//
// The API below is the contract with `mc lock` and the locks collector.
package editorlock

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/xphox2/orca-mission-control/internal/model"
)

// The time-to-live bounds of a lock.
const (
	MinTTL = 30 * time.Second
	MaxTTL = 4 * time.Hour
)

// DirEnv is the environment variable that overrides DefaultDir. It is meant
// for tests: agents that use different folders do not see each other's lock.
const DirEnv = "MC_LOCK_DIR"

// DefaultDir is the one folder the locks live in: MC_LOCK_DIR when it is set,
// else ~/.orca-mission-control/locks. It does not depend on the checkout or on the
// working directory, so every worktree on the machine shares the same locks;
// a relative override would break that and is refused.
func DefaultDir() (string, error) {
	if dir := strings.TrimSpace(os.Getenv(DirEnv)); dir != "" {
		if !filepath.IsAbs(dir) {
			return "", fmt.Errorf("editorlock: %s must be an absolute path, not %q", DirEnv, dir)
		}
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("editorlock: no folder for the locks: %w", err)
	}
	return filepath.Join(home, ".orca-mission-control", "locks"), nil
}

// OldLock is a lock file in the folder used before 0.3.1.
type OldLock struct {
	Name  string
	Path  string // the file
	State *State // nil when Err is set
	Err   error  // the file is there but cannot be read
}

// Old looks for lock files in <repo>/mission-control/data/locks, where each
// checkout had its own before 0.3.1. Acquire, Beat and Release know nothing of
// them: `mc lock acquire` looks here first and refuses a lock that is still held
// in the old folder. dir is the folder in use now: when
// MC_LOCK_DIR points at the old folder, its locks are not old.
func Old(repoDir, dir string) (folder string, locks []OldLock) {
	folder = filepath.Join(repoDir, "mission-control", "data", "locks")
	was, err := os.Stat(folder)
	if err != nil {
		return folder, nil
	}
	if is, err := os.Stat(dir); err == nil && os.SameFile(was, is) {
		return folder, nil
	}
	for _, name := range []string{model.LockEditor, model.LockCommandlet} {
		st, err := ReadRaw(folder, name)
		if st != nil || err != nil {
			locks = append(locks, OldLock{name, lockFile(folder, name), st, err})
		}
	}
	return folder, locks
}

// State is one lock file's content.
type State struct {
	Name       string    `json:"name"`
	AgentID    string    `json:"agentId"`
	Item       string    `json:"item,omitempty"`
	Since      time.Time `json:"since"`
	Heartbeat  time.Time `json:"heartbeat"`
	TTLSeconds int       `json:"ttlSeconds"`
	Text       string    `json:"text,omitempty"`
	// Token tells two runs with the same AgentID apart. It is chosen by the
	// caller of Acquire and empty when none was given.
	Token string `json:"token,omitempty"`
}

// View is the lock as the dashboard and `mc lock status --json` show it. Scripts
// read that shape; the fields of State itself are the format of the lock file.
func (s State) View() *model.EditorLock {
	return &model.EditorLock{
		Name: s.Name, AgentID: s.AgentID, Item: s.Item, Since: s.Since,
		Heartbeat: s.Heartbeat, Expires: s.Expires(), Text: s.Text,
	}
}

// heldBy reports whether the lock belongs to the caller. A caller without a
// token is known by its agent id alone; one with a token must match it too.
func (s State) heldBy(agentID, token string) bool {
	return s.AgentID == agentID && (token == "" || s.Token == token)
}

// Expires is when the lock becomes free: the last heartbeat plus the
// time-to-live.
func (s State) Expires() time.Time {
	return s.Heartbeat.Add(time.Duration(s.TTLSeconds) * time.Second)
}

// Expired reports whether the lock is free at now. Exactly at the boundary —
// now == Expires() — the lock is expired: a heartbeat that arrives at the
// last instant is not a heartbeat.
func (s State) Expired(now time.Time) bool {
	return !now.Before(s.Expires())
}

var (
	// ErrHeld reports that somebody else holds the lock and it has not
	// expired. Acquire returns a *HeldError carrying the holder; the
	// sentinel is matched with errors.Is.
	ErrHeld = errors.New("editorlock: lock is held")
	// ErrNotHolder reports that the caller does not hold the lock: it never
	// did, it released it, or it lost it to an expiry take-over.
	ErrNotHolder = errors.New("editorlock: caller is not the holder")
)

// HeldError is the ErrHeld of one lock: it carries the holder so the caller
// can say who has to wait.
type HeldError struct {
	State State
}

func (e *HeldError) Error() string {
	return fmt.Sprintf("editorlock: %s is held by %s since %s, expires %s",
		e.State.Name, e.State.AgentID,
		e.State.Since.Format(time.RFC3339), e.State.Expires().Format(time.RFC3339))
}

// Is lets errors.Is match the ErrHeld sentinel.
func (e *HeldError) Is(target error) bool { return target == ErrHeld }

// Request is what an agent asks for.
type Request struct {
	Name, AgentID, Item, Text string
	TTL                       time.Duration
	// Token, when given, marks this run: a Beat or Release that carries it
	// fails on a lock some other run took under the same AgentID.
	Token string
	// NoRenew refuses a renewal: a lock that is held and not expired
	// gives ErrHeld even when the holder is the same AgentID. Two
	// separate runs that share an agent id — a script started twice at
	// once — must not take each other's lock; with NoRenew the second
	// run is refused like any other caller, and only a free or expired
	// lock can be taken.
	NoRenew bool
}

// Result is the outcome of an Acquire: the lock as now held by the caller,
// the expired holder that was replaced (or nil), and whether the caller
// already held it and this only refreshed it.
type Result struct {
	State    State
	TookOver *State
	Renewed  bool
}

// ValidName reports whether name is one of the two lock names. The name
// becomes part of a file path, so every function checks it: only "editor"
// and "commandlet" may reach the disk.
func ValidName(name string) bool {
	return name == model.LockEditor || name == model.LockCommandlet
}

// Acquire takes the lock, or refreshes it when the caller already holds it,
// or takes it over from a holder that expired.
//
// Free → taken, Since and Heartbeat are now. Held by the same AgentID and
// not expired → refreshed: Heartbeat is now, Since is kept, and Item, Text
// and TTL are updated when given (a zero TTL keeps the old one); Renewed is
// true. Held by another and not expired → ErrHeld carrying that holder.
// Expired — whoever held it, the same agent included → taken afresh, with
// TookOver set to the old state.
//
// NoRenew refuses the renewal: a lock that is held and not expired gives
// ErrHeld even when the holder is the same AgentID, so two runs sharing an
// agent id cannot take each other's lock. Free and expired locks behave as
// they do without it.
//
// A fresh take or a take-over needs a TTL between MinTTL and MaxTTL; a
// renewal may leave it zero to keep the old one.
func Acquire(dir string, req Request, now time.Time) (Result, error) {
	if !ValidName(req.Name) {
		return Result{}, fmt.Errorf("editorlock: unknown lock name %q", req.Name)
	}
	if req.AgentID == "" {
		return Result{}, errors.New("editorlock: agent id is required")
	}
	if req.TTL < 0 {
		return Result{}, fmt.Errorf("editorlock: ttl must not be negative, got %s", req.TTL)
	}
	if req.TTL > 0 && (req.TTL < MinTTL || req.TTL > MaxTTL) {
		return Result{}, fmt.Errorf("editorlock: ttl must be between %s and %s, got %s", MinTTL, MaxTTL, req.TTL)
	}
	now = now.UTC()

	// A zero TTL only makes sense for a renewal, where it keeps the old
	// one. Settle that here, before the lock is taken, so a fresh take or
	// a take-over asked for without a TTL is refused without leaving the
	// directory and the guard file behind. The read is advisory: the one
	// under the lock below still decides, and a lock held by another and
	// not expired falls through to the ErrHeld of that path.
	if req.TTL == 0 {
		st, err := ReadRaw(dir, req.Name)
		if err != nil {
			return Result{}, err
		}
		if st == nil || st.Expired(now) {
			return Result{}, fmt.Errorf("editorlock: ttl must be between %s and %s, got %s", MinTTL, MaxTTL, req.TTL)
		}
	}

	var res Result
	err := underLock(dir, req.Name, func(cur *State, exists bool) error {
		if exists && !cur.Expired(now) {
			if !cur.heldBy(req.AgentID, req.Token) || req.NoRenew {
				// Somebody else holds it and it has not expired: they
				// have to wait. NoRenew makes the holder itself wait
				// too: a second run sharing the agent id is a newcomer,
				// not the holder renewing.
				return &HeldError{State: *cur}
			}
			// The caller already holds it: refresh, keep Since.
			next := *cur
			next.Heartbeat = now
			if req.Item != "" {
				next.Item = req.Item
			}
			if req.Text != "" {
				next.Text = req.Text
			}
			if req.TTL > 0 {
				next.TTLSeconds = int(req.TTL.Seconds())
			}
			if err := writeLockFile(dir, req.Name, next); err != nil {
				return err
			}
			res = Result{State: next, Renewed: true}
			return nil
		}
		// A fresh take or a take-over needs its own TTL.
		if req.TTL < MinTTL || req.TTL > MaxTTL {
			return fmt.Errorf("editorlock: ttl must be between %s and %s, got %s", MinTTL, MaxTTL, req.TTL)
		}
		fresh := State{
			Name:       req.Name,
			AgentID:    req.AgentID,
			Item:       req.Item,
			Since:      now,
			Heartbeat:  now,
			TTLSeconds: int(req.TTL.Seconds()),
			Text:       req.Text,
			Token:      req.Token,
		}
		res = Result{State: fresh}
		if exists {
			old := *cur
			res.TookOver = &old
		}
		if err := writeLockFile(dir, req.Name, fresh); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return Result{}, err
	}
	return res, nil
}

// Beat refreshes the lock the caller holds. The holder and not expired →
// Heartbeat is now, and Text is replaced when a non-empty text is given.
// Anything else — no file, another holder, or the caller's own lock already
// expired — is ErrNotHolder: a holder that went silent past its
// time-to-live has lost the lock even if nobody took it yet, and must
// acquire again so that it finds out. A non-empty token must be the one the
// lock was taken with.
func Beat(dir, name, agentID, token, text string, now time.Time) (State, error) {
	if !ValidName(name) {
		return State{}, fmt.Errorf("editorlock: unknown lock name %q", name)
	}
	if agentID == "" {
		return State{}, errors.New("editorlock: agent id is required")
	}
	now = now.UTC()

	var out State
	err := underLock(dir, name, func(cur *State, exists bool) error {
		if !exists || !cur.heldBy(agentID, token) || cur.Expired(now) {
			return ErrNotHolder
		}
		next := *cur
		next.Heartbeat = now
		if text != "" {
			next.Text = text
		}
		if err := writeLockFile(dir, name, next); err != nil {
			return err
		}
		out = next
		return nil
	})
	if err != nil {
		return State{}, err
	}
	return out, nil
}

// Release gives the lock up. The holder — expired or not — gets the file
// removed and the released state back. No file, or another holder, is
// ErrNotHolder, and nothing is removed. A non-empty token must be the one the
// lock was taken with. now is accepted for symmetry with
// the other calls; releasing does not depend on the time.
func Release(dir, name, agentID, token string, now time.Time) (State, error) {
	if !ValidName(name) {
		return State{}, fmt.Errorf("editorlock: unknown lock name %q", name)
	}
	if agentID == "" {
		return State{}, errors.New("editorlock: agent id is required")
	}

	var out State
	err := underLock(dir, name, func(cur *State, exists bool) error {
		if !exists || !cur.heldBy(agentID, token) {
			return ErrNotHolder
		}
		out = *cur
		path := lockFile(dir, name)
		if err := os.Remove(path); err != nil {
			return fmt.Errorf("editorlock: remove %s: %w", path, err)
		}
		return nil
	})
	if err != nil {
		return State{}, err
	}
	return out, nil
}

// Read returns the lock as held at now, or nil when it is free or expired.
// A corrupt file is an error naming the file: a corrupt lock never reads as
// free. Read creates nothing.
func Read(dir, name string, now time.Time) (*State, error) {
	st, err := ReadRaw(dir, name)
	if err != nil || st == nil {
		return nil, err
	}
	if st.Expired(now) {
		return nil, nil
	}
	return st, nil
}

// ReadRaw returns the lock file as it is, or nil when there is no file. An
// expired lock is returned as it is, so a reader can say that it expired and
// who went silent. A corrupt file is an error naming the file. ReadRaw never
// creates the directory, the lock file or the .lock file: the collector that
// runs every two seconds must not write anything.
func ReadRaw(dir, name string) (*State, error) {
	if !ValidName(name) {
		return nil, fmt.Errorf("editorlock: unknown lock name %q", name)
	}
	st, _, err := readLockFile(dir, name)
	if err != nil {
		return nil, err
	}
	return st, nil
}

// underLock runs fn under the exclusive lock file of one lock, with the
// current lock content and whether there was one. The directory and the
// .lock file are created when missing. A corrupt lock file is an error
// before fn runs: fn never sees a corrupt lock as free.
func underLock(dir, name string, fn func(cur *State, exists bool) error) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("editorlock: %w", err)
	}
	lf, err := os.OpenFile(flockPath(dir, name), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return fmt.Errorf("editorlock: %w", err)
	}
	defer lf.Close()
	if err := flock(lf, lockExclusive); err != nil {
		return fmt.Errorf("editorlock: lock %s: %w", flockPath(dir, name), err)
	}
	defer unlock(lf)

	cur, exists, err := readLockFile(dir, name)
	if err != nil {
		return err
	}
	return fn(cur, exists)
}

// lockFile is the path of a lock's JSON file.
func lockFile(dir, name string) string { return filepath.Join(dir, name+".json") }

// flockPath is the path of the file lock guarding one lock's
// read-modify-write.
func flockPath(dir, name string) string { return filepath.Join(dir, name+".lock") }

// readLockFile reads <dir>/<name>.json. It returns the state and whether
// the file exists. A file that does not parse, or parses into something
// that is not a lock, is an error naming the file: a corrupt lock must
// never read as free.
func readLockFile(dir, name string) (*State, bool, error) {
	path := lockFile(dir, name)
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("editorlock: read %s: %w", path, err)
	}
	var st State
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, false, fmt.Errorf("editorlock: parse %s: %w", path, err)
	}
	if err := st.check(name); err != nil {
		return nil, false, fmt.Errorf("editorlock: %s is not a valid lock file: %w", path, err)
	}
	return &st, true, nil
}

// check reports what keeps a parsed file from being the lock called name.
// The times and the time-to-live matter as much as the holder: without them
// the expiry lies in the distant past, and a damaged file would read as an
// expired lock, which is free.
func (s State) check(name string) error {
	ttl := time.Duration(s.TTLSeconds) * time.Second
	switch {
	case s.Name != name:
		return fmt.Errorf("it names the lock %q, not %q", s.Name, name)
	case s.AgentID == "":
		return errors.New("it names no holder")
	case s.Since.IsZero():
		return errors.New("it has no since time")
	case s.Heartbeat.IsZero():
		return errors.New("it has no heartbeat")
	case ttl < MinTTL || ttl > MaxTTL:
		return fmt.Errorf("its ttlSeconds is %d, outside %s to %s", s.TTLSeconds, MinTTL, MaxTTL)
	}
	return nil
}

// writeLockFile writes st to <dir>/<name>.json through a temp file in the
// same directory renamed into place, so a reader never sees half a file.
func writeLockFile(dir, name string, st State) error {
	data, err := json.Marshal(st)
	if err != nil {
		return fmt.Errorf("editorlock: encode: %w", err)
	}
	tmp, err := os.CreateTemp(dir, name+".json.tmp-*")
	if err != nil {
		return fmt.Errorf("editorlock: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // a no-op once the rename succeeded
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("editorlock: write %s: %w", tmpName, err)
	}
	// CreateTemp makes 0600 files; the guard file and the rest of the data
	// directory (the event log included) are 0644, and the lock content
	// names no secret, so the modes match.
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return fmt.Errorf("editorlock: chmod %s: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("editorlock: close %s: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, lockFile(dir, name)); err != nil {
		return fmt.Errorf("editorlock: rename %s: %w", tmpName, err)
	}
	return nil
}
